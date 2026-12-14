use super::*;
unsafe extern "C" {
    fn tray_main();
    fn tray_item(kind: i32, text: *const u16, n: u64);
}
pub fn start() {
    unsafe { tray_main() }
}
fn item(kind: i32, text: &str, n: u64) {
    let w: Vec<u16> = text.replace('\0', "�").encode_utf16().chain([0]).collect();
    unsafe { tray_item(kind, w.as_ptr(), n) }
}
fn folder() -> R<PathBuf> {
    let dir = if let Some(p) = std::env::var_os("PAJAMA_BRIDGE_DOWNLOADS") {
        PathBuf::from(p)
    } else {
        PathBuf::from(std::env::var_os("USERPROFILE").ok_or(IO)?).join("Downloads/Pajama Bridge")
    };
    if !dir.is_absolute() {
        return Err("invalid_directory");
    }
    fs::create_dir_all(&dir).code(IO)?;
    Ok(dir)
}
fn run_job(job: i32, a: String, b: String, seq: u64) -> R<()> {
    let dir = private::home()?;
    if job == 9 {
        item(9, &folder()?.to_string_lossy(), 0);
        return Ok(());
    }
    let v = if job == 2 {
        private::enroll(&dir, &a)?
    } else {
        private::read(&dir)?
    };
    item(10, "", 1);
    let name = field(&v, "Name")?;
    // Scrolling is read-only. Never advance the notification cursor here.
    if job == 10 || job == 11 {
        let query = if job == 10 {
            json!({"limit":50, "before":seq})
        } else {
            json!({"limit":50, "after":seq})
        };
        return history(&v, name, query);
    }
    let mut s = desktop::load(&dir)?;
    match job {
        2 => {
            s = json!({"after":0});
            desktop::checkpoint(&dir, &s)?;
        }
        3 | 4 => {
            let file = job == 4;
            let mut args = Args(BTreeMap::new());
            args.0.insert("to".into(), a);
            args.0.insert(if file { "path" } else { "text" }.into(), b);
            let id = secret()?;
            match files::send(&v, &dir, &args, file, &id) {
                Ok(sent) => item(7, &format!("已投递至信箱   #{}", number(&sent, "seq")?), 1),
                Err("network_error" | "busy" | "bad_response") => {
                    args.0.insert("queue".into(), String::new());
                    files::send(&v, &dir, &args, file, &id)?;
                    item(
                        7,
                        "暂未确认投递，已在本机排队。恢复连接后选择「补发队列」。",
                        1,
                    );
                    return Ok(());
                }
                Err(e) => return Err(e),
            }
        }
        5 => {
            files::get(&v, seq, &folder()?)?;
            item(7, "校验通过，已保存至收件文件夹", 0);
            return Ok(());
        }
        6 => {
            s["muted"] = json!(s["muted"] != true);
            desktop::checkpoint(&dir, &s)?;
        }
        7 => {
            s["unread"] = json!(0);
            desktop::checkpoint(&dir, &s)?;
        }
        8 => {
            let r = files::sync(&v, &dir)?;
            if r.get("error").is_some() {
                return Err("sync_incomplete");
            }
            item(7, "队列补发完成", 0);
        }
        _ => {}
    }
    item(13, "", u64::from(s["muted"] == true));
    item(6, "", s["unread"].as_u64().unwrap_or(0));
    let first = s.get("after").is_none();
    let page = net::call(
        &v,
        "inbox",
        &json!({"limit":100,"after":s["after"].as_u64().unwrap_or(0),"latest":first}),
    )?;
    let rows = page["messages"].as_array().ok_or("bad_response")?;
    let prev = s.clone();
    let notify = desktop::advance(&mut s, rows)?;
    if s != prev {
        desktop::checkpoint(&dir, &s)?
    }
    item(6, "", number(&s, "unread")?);
    if notify > 0 {
        let last = rows.last().ok_or("bad_response")?;
        let sender = field(last, "from")?;
        let text = if notify > 1 {
            format!("收到 {notify} 条新记录，点击查看收件箱")
        } else if last["file"].is_string() {
            format!("{sender} 发来一个文件，点击查看")
        } else {
            format!("{sender} 发来一条消息，点击查看")
        };
        item(5, &text, number(last, "seq")?)
    }
    item(
        1,
        &format!("已连接    {name}    ·    {}", field(&v, "Address")?),
        0,
    );
    if job == 0 && rows.is_empty() {
        return Ok(());
    }
    let list = net::call(&v, "devices", &json!({}))?;
    let mut labels = vec![];
    for dev in list["devices"].as_array().ok_or("bad_response")? {
        let peer = field(dev, "name")?;
        let suffix = if dev["revoked"] == true {
            "（已撤销）"
        } else if dev["admin"] == true {
            "（主机）"
        } else if peer == name {
            "（本机）"
        } else {
            ""
        };
        labels.push(format!("{peer}{suffix}"));
        if peer != name && dev["revoked"] == false {
            item(2, peer, 0)
        }
    }
    history(&v, name, json!({"limit":50,"latest":true}))?;
    item(11, &labels.join("   ·   "), 0);
    Ok(())
}

fn history(v: &Value, name: &str, query: Value) -> R<()> {
    let history = net::call(v, "history", &query)?;
    for row in history["messages"]
        .as_array()
        .ok_or("bad_response")?
        .iter()
        .rev()
    {
        let seq = number(row, "seq")?;
        let from = field(row, "from")?;
        let to = field(row, "to")?;
        let val = if let Some(file) = row["file"].as_str() {
            if to == name {
                item(4, file, seq)
            }
            format!("文件  {file}   ({} B)", number(row, "size")?)
        } else {
            field(row, "text")?.to_owned()
        };
        item(
            3,
            &format!(
                "#{seq}   {from} → {to}    {}\r\n{}\r\n\r\n",
                field(row, "at")?.get(..16).unwrap_or(""),
                val.replace('\n', "\r\n")
            ),
            seq,
        );
    }
    Ok(())
}
fn localized(e: &str) -> &str {
    match e {
        "upgrade_host" => "请更新信箱主机以查看更早的消息",
        "not_configured" => "尚未配对，请粘贴 Mac 生成的邀请",
        "invalid_invite" => "邀请无效、过期或已使用，请在主机重新生成",
        "untrusted_server" => "证书不匹配，请核对邀请与系统时间",
        "network_error" => "暂时无法连接，请检查局域网和主机状态",
        "unauthorized" => "凭据已失效，请联系主机所有者",
        "file_exists" => "收件夹已有同名文件，请移走旧文件后再保存",
        "too_large" => "超过限制（文件 64 MiB，文字 64 KiB）",
        "insecure_home" => "设备目录权限异常，已停止连接",
        "sync_incomplete" => "仍有未投递项目，已保留在本机",
        _ => "操作未完成，请检查输入和磁盘空间",
    }
}
// Only our local UI calls this boundary with the lengths of its own UTF-16 buffers.
#[unsafe(no_mangle)]
pub unsafe extern "C" fn bridge_job(
    job: i32,
    a: *const u16,
    alen: usize,
    b: *const u16,
    blen: usize,
    n: u64,
) {
    let a = String::from_utf16_lossy(unsafe { std::slice::from_raw_parts(a, alen) });
    let b = String::from_utf16_lossy(unsafe { std::slice::from_raw_parts(b, blen) });
    if let Err(e) = run_job(job, a, b, n) {
        item(if e == "not_configured" { 12 } else { 8 }, localized(e), 0)
    }
}
