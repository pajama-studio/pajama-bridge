use super::*;
use std::net::{Shutdown, TcpStream};
use std::sync::Mutex;

// The listener only hints that the foreground worker should refresh. It
// never writes the cursor or calls the UI. Disconnect cancels its socket.
static LISTENER: Mutex<(bool, Option<TcpStream>)> = Mutex::new((false, None));

pub fn register_wait(socket: &TcpStream) -> R<()> {
    let mut listener = LISTENER.lock().map_err(|_| IO)?;
    if !listener.0 {
        return Err("cancelled");
    }
    listener.1 = Some(socket.try_clone().code(IO)?);
    Ok(())
}

#[unsafe(no_mangle)]
pub extern "C" fn bridge_listening(enabled: i32) {
    if let Ok(mut listener) = LISTENER.lock() {
        listener.0 = enabled != 0;
        if !listener.0
            && let Some(socket) = listener.1.take()
        {
            let _ = socket.shutdown(Shutdown::Both);
        }
    }
}

fn wait_for_inbox() -> R<()> {
    let dir = private::home()?;
    let v = private::read(&dir)?;
    let after = number(&desktop::load(&dir)?, "after")?;
    let q = json!({"after":after,"limit":1,"timeout":15});
    net::call(&v, "wait", &q)?;
    Ok(())
}

#[unsafe(no_mangle)]
pub extern "C" fn bridge_wait() -> i32 {
    let ready = wait_for_inbox().is_ok();
    bridge_listening(0);
    i32::from(ready)
}

#[test]
fn disconnect_interrupts_only_the_listener() {
    use std::net::TcpListener;
    use std::time::Duration;

    let server = TcpListener::bind("127.0.0.1:0").unwrap();
    let client = TcpStream::connect(server.local_addr().unwrap()).unwrap();
    let (mut peer, _) = server.accept().unwrap();
    peer.set_read_timeout(Some(Duration::from_secs(2))).unwrap();
    assert_eq!(register_wait(&client), Err("cancelled"));
    bridge_listening(1);
    register_wait(&client).unwrap();
    bridge_listening(0);
    assert_eq!(peer.read(&mut [0]).unwrap(), 0);
    assert_eq!(register_wait(&client), Err("cancelled"));
}
