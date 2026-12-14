#![cfg_attr(feature = "tray", windows_subsystem = "windows", allow(dead_code))]
#[cfg(any(feature = "tray", test))]
mod desktop;
#[cfg(any(feature = "tray", test))]
mod listener;
#[cfg(feature = "tray")]
#[path = "../../desktop/panel.rs"]
mod panel;
#[cfg(feature = "tray")]
mod tray;

mod files;
mod net;
mod private;

use base64::{Engine, engine::general_purpose::URL_SAFE_NO_PAD as B64};
use ring::rand::SecureRandom;
use serde_json::{Value, json};
use std::{
    collections::BTreeMap,
    fs::{self, File},
    io::{self, BufRead, BufReader, IsTerminal, Read, Seek, Write},
    path::{Path, PathBuf},
};

type R<T> = Result<T, &'static str>;
const IO: &str = "storage_error";
const ARG: &str = "invalid_arguments";
const VERSION: &str = env!("CARGO_PKG_VERSION");
trait Safe<T> {
    fn code(self, s: &'static str) -> R<T>;
}
impl<T, E> Safe<T> for Result<T, E> {
    fn code(self, s: &'static str) -> R<T> {
        self.map_err(|_| s)
    }
}
fn field<'a>(v: &'a Value, key: &str) -> R<&'a str> {
    v[key].as_str().ok_or("invalid_request")
}
fn number(v: &Value, key: &str) -> R<u64> {
    v[key].as_u64().ok_or("invalid_request")
}
fn sha(b: &[u8]) -> String {
    hex::encode(ring::digest::digest(&ring::digest::SHA256, b))
}
fn secret() -> R<String> {
    let mut b = [0u8; 32];
    ring::rand::SystemRandom::new()
        .fill(&mut b)
        .code("random_failed")?;
    Ok(hex::encode(b))
}
fn encode(m: &Value) -> String {
    B64.encode(m.to_string())
}
fn digest(s: &str) -> bool {
    s.len() == 64
        && s.bytes()
            .all(|c| c.is_ascii_hexdigit() && !c.is_ascii_uppercase())
}
fn identifier(s: &str) -> bool {
    !s.is_empty()
        && s.len() <= 80
        && s.bytes()
            .all(|c| c.is_ascii_alphanumeric() || c == b'_' || c == b'-')
}
fn valid_name(s: &str) -> bool {
    identifier(s)
        && s.len() <= 32
        && s.as_bytes()[0].is_ascii_lowercase()
        && !s.bytes().any(|c| c.is_ascii_uppercase())
}
fn create(p: &Path) -> R<File> {
    let mut options = File::options();
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.mode(0o600);
    }
    options.create_new(true).write(true).open(p).code(IO)
}

struct Args(BTreeMap<String, String>);
impl Args {
    fn parse(args: impl Iterator<Item = String>, allowed: &str) -> R<Self> {
        let mut values = BTreeMap::new();
        let mut args = args.fuse();
        while let Some(arg) = args.next() {
            let key = arg.strip_prefix("--").ok_or(ARG)?;
            if !allowed.split_whitespace().any(|k| k == key) {
                return Err(ARG);
            }
            let value = if matches!(key, "queue" | "sync") {
                String::new()
            } else {
                args.next().ok_or(ARG)?
            };
            if values.insert(key.to_string(), value).is_some() {
                return Err(ARG);
            }
        }
        Ok(Args(values))
    }
    fn get(&self, k: &str) -> &str {
        self.0.get(k).map(String::as_str).unwrap_or("")
    }
    fn has(&self, k: &str) -> bool {
        self.0.contains_key(k)
    }
    fn num(&self, k: &str, default: u64) -> R<u64> {
        if self.has(k) {
            self.get(k).parse().code(ARG)
        } else {
            Ok(default)
        }
    }
}
fn watch(v: &Value, dir: &Path, mut query: Value, sync: bool) -> R<Value> {
    let mut backoff = 1;
    loop {
        if sync {
            let report = files::sync(v, dir)?;
            if report.get("error").is_some() || report["sent"] != json!([]) {
                println!("{report}")
            }
        }
        match net::call(v, "wait", &query) {
            Ok(batch) => {
                backoff = 1;
                if batch["messages"]
                    .as_array()
                    .ok_or("bad_response")?
                    .is_empty()
                {
                    continue;
                }
                query["after"] = json!(number(&batch, "next")?);
                writeln!(io::stdout(), "{batch}").code("output_closed")?;
            }
            Err("network_error" | "busy" | "bad_response") => {
                std::thread::sleep(std::time::Duration::from_secs(backoff));
                backoff = (backoff * 2).min(15);
            }
            Err(e) => return Err(e),
        }
    }
}
fn run() -> R<Value> {
    let mut argv = std::env::args().skip(1);
    let cmd = argv.next().unwrap_or_default();
    let op = cmd.as_str();
    let flags = match op {
        "" | "help" | "--help" => {
            return Ok(
                json!({"version":VERSION,"client":"lite","commands":["pair (stdin)","whoami","devices","send --to NAME --text TEXT|- [--id ID] [--queue]","send-file --to NAME --path FILE [--id ID] [--queue]","get --seq N --dir DIR","inbox|history|wait|watch [--after N] [--limit N] [--peer NAME]","history --before SEQ [--limit N]","watch [--sync]","sync","self-test"]}),
            );
        }
        "version" | "--version" => return Ok(json!({"version":VERSION,"client":"lite"})),
        "self-test" => return check(),
        "pair" | "whoami" | "devices" | "sync" => "",
        "send" => "to text id queue",
        "send-file" => "to path id queue",
        "inbox" => "after limit peer",
        "history" => "after before limit peer",
        "wait" => "after limit peer timeout",
        "watch" => "after limit peer timeout sync",
        "get" => "seq dir",
        "revoke" | "invite" => return Err("forbidden"),
        _ => return Err("invalid_command"),
    };
    let args = Args::parse(argv, flags)?;
    let dir = private::home()?;
    let v = if op == "pair" {
        private::pair(&dir)?
    } else {
        private::read(&dir)?
    };
    match op {
        "pair" | "whoami" => {
            Ok(json!({"address":v["Address"],"name":v["Name"],"host":v.get("Key").is_some()}))
        }
        "send" | "send-file" => {
            let id = if args.has("id") {
                args.get("id").to_owned()
            } else {
                secret()?[..32].into()
            };
            if !identifier(&id) {
                return Err("invalid_request");
            }
            match files::send(&v, &dir, &args, op == "send-file", &id) {
                Ok(item) => Ok(item),
                Err(e) => Ok(json!({"id":id,"error":e})),
            }
        }
        "get" => files::get(&v, args.num("seq", 0)?, Path::new(args.get("dir"))),
        "sync" => files::sync(&v, &dir),
        "devices" => net::call(&v, op, &json!({})),
        _ => {
            let timeout = args.num("timeout", if op == "watch" { 10 } else { 30 })?;
            if op == "watch" && timeout == 0 {
                return Err("invalid_query");
            }
            let q = json!({"before":args.num("before",0)?,"after":args.num("after",0)?,"limit":args.num("limit",50)?,"peer":args.get("peer"),"timeout":timeout});
            if op == "watch" {
                watch(&v, &dir, q, args.has("sync"))
            } else {
                net::call(&v, op, &q)
            }
        }
    }
}

fn check() -> R<Value> {
    let path = std::env::temp_dir().join(format!("bridge-check-{}", secret()?));
    private::directory(&path, true)?;
    let result = (|| {
        let file = path.join("测试.bin");
        let random = secret()?;
        create(&file)?.write_all(random.as_bytes()).code(IO)?;
        fs::hard_link(&file, path.join("copy")).code(IO)?;
        if sha(&fs::read(path.join("copy")).code(IO)?) != sha(random.as_bytes()) {
            return Err("integrity_error");
        }
        Ok(
            json!({"ok":true,"version":VERSION,"client":"lite","scope":"local storage, randomness, SHA-256"}),
        )
    })();
    fs::remove_dir_all(&path).code(IO)?;
    result
}
#[cfg(not(feature = "tray"))]
fn main() {
    let out = run().unwrap_or_else(|e| json!({"error":e}));
    let failed = out.get("error").is_some();
    if writeln!(io::stdout(), "{out}").is_err() || failed {
        std::process::exit(1)
    }
}

#[cfg(feature = "tray")]
fn main() {
    tray::start()
}
