//! Notification checkpoints belong to the desktop, independent of Agent cursors.
use super::*;
pub fn checkpoint(dir: &Path, state: &Value) -> R<()> {
    let tmp = dir.join(format!(".desktop-{}", secret()?));
    let mut f = create(&tmp)?;
    let result = (|| {
        f.write_all(state.to_string().as_bytes()).code(IO)?;
        f.sync_all().code(IO)?;
        drop(f);
        fs::rename(&tmp, dir.join("desktop.json")).code(IO)
    })();
    if result.is_err() {
        let _ = fs::remove_file(tmp);
    }
    result
}
pub fn load(dir: &Path) -> R<Value> {
    match fs::read(dir.join("desktop.json")) {
        Ok(bytes) => serde_json::from_slice(&bytes).code("invalid_config"),
        Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(json!({})),
        Err(_) => Err(IO),
    }
}
pub fn advance(s: &mut Value, rows: &[Value]) -> R<usize> {
    let cursor = s["after"].as_u64();
    let mut added = 0;
    let mut high = cursor.unwrap_or(0);
    for row in rows {
        let seq = number(row, "seq")?;
        if seq > high {
            high = seq;
            if cursor.is_some() {
                added += 1
            }
        }
    }
    s["after"] = json!(high);
    s["unread"] = json!(
        s["unread"]
            .as_u64()
            .unwrap_or(0)
            .saturating_add(added as u64)
    );
    Ok(if s["muted"] == true { 0 } else { added })
}
#[test]
fn offline_gaps_muting_and_restart() {
    let dir = std::env::temp_dir().join(secret().unwrap());
    fs::create_dir(&dir).unwrap();
    let mut s = load(&dir).unwrap();
    let rows = |a: &[u64]| a.iter().map(|n| json!({"seq":n})).collect::<Vec<_>>();
    assert_eq!(advance(&mut s, &rows(&[1, 5])).unwrap(), 0);
    assert_eq!(advance(&mut s, &rows(&[5, 9, 10, 11])).unwrap(), 3);
    checkpoint(&dir, &s).unwrap();
    let mut next = load(&dir).unwrap();
    assert_eq!(advance(&mut next, &rows(&[9, 10, 11])).unwrap(), 0);
    next["muted"] = json!(true);
    assert_eq!(advance(&mut next, &rows(&[15, 18])).unwrap(), 0);
    assert_eq!(next["unread"], 5);
    next["unread"] = json!(0);
    checkpoint(&dir, &next).unwrap();
    assert_eq!(load(&dir).unwrap()["unread"], 0);
    fs::remove_dir_all(dir).unwrap();
}
