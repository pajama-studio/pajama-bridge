use super::*;
use unicode_general_category::{GeneralCategory, get_general_category};

const MAX: u64 = 64 << 20;
fn filename(s: &str) -> bool {
    if s.is_empty()
        || s.len() > 220
        || s != s.trim()
        || s.starts_with('.')
        || s.ends_with('.')
        || s.contains(['/', '\\', '<', '>', ':', '"', '|', '?', '*'])
        || s.chars()
            .any(|c| c.is_control() || get_general_category(c) == GeneralCategory::Format)
    {
        return false;
    }
    let upper = s
        .split('.')
        .next()
        .unwrap_or("")
        .trim()
        .to_ascii_uppercase();
    if matches!(
        upper.as_str(),
        "CON" | "PRN" | "AUX" | "NUL" | "CLOCK$" | "CONIN$" | "CONOUT$"
    ) {
        return false;
    }
    if let Some(n) = upper
        .strip_prefix("COM")
        .or_else(|| upper.strip_prefix("LPT"))
    {
        if n.chars().count() == 1 && "0123456789¹²³".contains(n) {
            return false;
        }
    }
    true
}
fn validate(m: &Value) -> R<()> {
    if !valid_name(field(m, "to")?) || !identifier(field(m, "id")?) || !digest(field(m, "sha256")?)
    {
        return Err("invalid_request");
    }
    let size = number(m, "size")?;
    if size > MAX {
        return Err("too_large");
    }
    if m.get("file").is_some() {
        if !filename(field(m, "file")?) {
            return Err("unsafe_filename");
        }
    } else if size > 65536 {
        return Err("too_large");
    }
    Ok(())
}
fn decode(s: &str) -> R<Value> {
    let m =
        serde_json::from_slice(&B64.decode(s).code("invalid_request")?).code("invalid_request")?;
    validate(&m)?;
    Ok(m)
}

fn copy_hash(mut src: impl Read, mut dest: impl Write, limit: u64) -> R<(u64, String)> {
    let mut total = 0;
    let mut buf = [0u8; 65536];
    let mut hash = ring::digest::Context::new(&ring::digest::SHA256);
    loop {
        let n = src.read(&mut buf).code("read_failed")?;
        if n == 0 {
            break;
        }
        total += n as u64;
        if total > limit {
            return Err("too_large");
        }
        dest.write_all(&buf[..n]).code(IO)?;
        hash.update(&buf[..n]);
    }
    Ok((total, hex::encode(hash.finish())))
}
fn verified(src: impl Read, dest: impl Write, m: &Value) -> R<()> {
    let size = number(m, "size")?;
    let (n, hash) = copy_hash(src, dest, size)?;
    if n != size || hash != field(m, "sha256")? {
        return Err("integrity_error");
    }
    Ok(())
}
// Final path creation is atomic and cannot clobber an existing name.
fn publish(root: &Path, name: &str, header: Option<String>, data: impl Read, m: &Value) -> R<()> {
    let tmp = root.join(format!(".bridge-{}", secret()?));
    let mut f = create(&tmp)?;
    let result = (|| {
        if let Some(h) = &header {
            writeln!(f, "{h}").code(IO)?
        }
        verified(data, &mut f, m)?;
        f.sync_all().code(IO)?;
        drop(f);
        fs::hard_link(&tmp, root.join(name)).map_err(|e| {
            if e.kind() == io::ErrorKind::AlreadyExists {
                if header.is_some() {
                    "already_queued"
                } else {
                    "file_exists"
                }
            } else {
                "publish_failed"
            }
        })?;
        #[cfg(unix)]
        File::open(root).and_then(|d| d.sync_all()).code(IO)?;
        Ok(())
    })();
    let _ = fs::remove_file(tmp);
    result
}
pub fn get(v: &Value, seq: u64, root: &Path) -> R<Value> {
    if !root.is_dir() || seq == 0 {
        return Err("invalid_directory");
    }
    let q = json!({"seq":seq}).to_string();
    let r = net::request(v, "get", "", q.len() as u64, q.as_bytes())?;
    let m = decode(&r.meta)?;
    let name = field(&m, "file")?;
    let n = number(&m, "size")?;
    if r.size != Some(n) {
        return Err("bad_response");
    }
    publish(root, name, None, r.body.take(n), &m)?;
    Ok(json!({"file":name,"seq":seq,"size":n,"sha256":m["sha256"]}))
}
fn queue_name(m: &Value) -> R<String> {
    Ok(format!("{}.queue", sha(field(m, "id")?.as_bytes())))
}

pub fn send(v: &Value, dir: &Path, args: &Args, is_file: bool, id: &str) -> R<Value> {
    let mut m = json!({"id":id,"to":args.get("to")});
    let mut data: Box<dyn Source> = if is_file {
        let path = Path::new(args.get("path"));
        let name = path
            .file_name()
            .and_then(|n| n.to_str())
            .ok_or("invalid_file")?;
        if !filename(name) {
            return Err("unsafe_filename");
        }
        let st = path.symlink_metadata().code("invalid_file")?;
        if !st.is_file() {
            return Err("invalid_file");
        }
        if st.len() > MAX {
            return Err("too_large");
        }
        let mut f = File::open(path).code("read_failed")?;
        let (n, h) = copy_hash(&mut f, io::sink(), MAX)?;
        if n != st.len() {
            return Err("file_changed");
        }
        f.rewind().code(IO)?;
        m["file"] = json!(name);
        m["size"] = json!(n);
        m["sha256"] = json!(h);
        Box::new(f)
    } else {
        let mut text = args.get("text").to_owned();
        if text == "-" && !cfg!(feature = "tray") {
            text.clear();
            io::stdin()
                .take(65537)
                .read_to_string(&mut text)
                .code("invalid_text")?;
        }
        if text.len() > 65536 {
            return Err("too_large");
        }
        if text.trim().is_empty() {
            return Err("invalid_text");
        }
        m["size"] = json!(text.len());
        m["sha256"] = json!(sha(text.as_bytes()));
        Box::new(io::Cursor::new(text.into_bytes()))
    };
    validate(&m)?;
    if args.has("queue") {
        publish(dir, &queue_name(&m)?, Some(encode(&m)), data, &m)?;
        Ok(json!({"queued":true,"id":id,"to":m["to"]}))
    } else {
        net::send(v, &m, &mut data)
    }
}
trait Source: Read + Seek {}
impl<T: Read + Seek> Source for T {}

fn sync_one(v: &Value, path: &Path, name: &str) -> R<Value> {
    if !path.symlink_metadata().code(IO)?.is_file() {
        return Err("invalid_queue");
    }
    let mut f = BufReader::new(File::open(path).code(IO)?);
    let mut line = String::new();
    f.by_ref()
        .take(4096)
        .read_line(&mut line)
        .code("invalid_queue")?;
    let m = decode(line.strip_suffix('\n').ok_or("invalid_queue")?)?;
    if queue_name(&m)? != name {
        return Err("invalid_queue");
    }
    verified(&mut f, io::sink(), &m)?;
    f.seek(io::SeekFrom::Start(line.len() as u64)).code(IO)?;
    net::send(v, &m, f)
}
pub fn sync(v: &Value, dir: &Path) -> R<Value> {
    let mut sent = vec![];
    let mut failed = json!({});
    for entry in fs::read_dir(dir).code(IO)? {
        let path = entry.code(IO)?.path();
        let name = path.file_name().and_then(|s| s.to_str()).unwrap_or("");
        if !name.ends_with(".queue") {
            continue;
        }
        match sync_one(v, &path, name) {
            Ok(item) => {
                sent.push(item["seq"].clone());
                if let Err(e) = fs::remove_file(&path) {
                    if e.kind() != io::ErrorKind::NotFound {
                        failed[name] = json!(IO)
                    }
                }
            }
            Err(e) => failed[name] = json!(e),
        }
    }
    let mut obj = json!({"sent":sent,"failed":failed});
    if failed != json!({}) {
        obj["error"] = json!("sync_incomplete")
    }
    Ok(obj)
}

#[cfg(test)]
mod test {
    use super::*;
    #[test]
    fn filenames() {
        assert!(filename("中文 01.bin"));
        for bad in [
            "..",
            "a/b",
            "a:b",
            "x.",
            "COM¹.txt",
            "NUL",
            "lPt4.zip",
            "x\u{202e}txt",
            ".env",
            "a\\b",
        ] {
            assert!(!filename(bad))
        }
    }
}
