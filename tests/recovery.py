"""Interrupt a real TLS upload. Check recovery, watch reconnect and queue interop."""
import base64
import concurrent.futures
import hashlib
import json
import os
from pathlib import Path
import socket
import ssl
import sys
import tempfile
import time
from integration import Lab


def partial_upload(lab, src, data, ident):
    v = json.loads((lab.root / "mac/v1/identity.json").read_bytes())
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
    context.load_verify_locations(
        cadata=ssl.DER_cert_to_PEM_cert(base64.b64decode(v["Cert"]))
    )
    host, port = lab.address.split(":")
    meta = dict(
        id=ident,
        to="win",
        file=src.name,
        size=len(data),
        sha256=hashlib.sha256(data).hexdigest(),
    )
    enc = base64.urlsafe_b64encode(json.dumps(meta).encode()).rstrip(b"=").decode()
    s = context.wrap_socket(
        socket.create_connection((host, int(port)), timeout=5), server_hostname=host
    )
    s.sendall(
        (
            f"POST /v1/send HTTP/1.1\r\nHost: {lab.address}\r\nBridge-Device: mac\r\n"
            f"Authorization: Bearer {v['Token']}\r\nBridge-Meta: {enc}\r\n"
            f"Content-Length: {len(data)}\r\n\r\n"
        ).encode()
        + data[:65536]
    )
    return s


def interrupt(lab):
    data = os.urandom(1024 * 1024)
    src = lab.root / "中断.bin"
    src.write_bytes(data)
    s = partial_upload(lab, src, data, "retry")
    incoming = lab.root / "mac/v1/objects"
    for _ in range(60):
        if list(incoming.glob("*.blob")):
            break
        time.sleep(0.05)
    assert len(list(incoming.iterdir())) == 1
    lab.stop()
    s.close()
    lab.start()
    assert not list(incoming.iterdir())
    assert not lab.run("win", "inbox")["messages"]
    args = ("send-file", "--path", src, "--to", "win", "--id", "retry")
    row = lab.run("mac", *args)
    assert lab.run("mac", *args) == row
    assert len(list(incoming.iterdir())) == 1
    lab.verify_file("win", row, data)
    if os.name != "nt":
        output = lab.root / "links"
        output.mkdir()
        link = output / src.name
        link.symlink_to(src)
        lab.run("win", "get", "--dir", output, "--seq", row["seq"], error="file_exists")
        assert link.is_symlink() and src.read_bytes() == data
    print("PASS killed mid-upload at 65536/1048576 B, orphan recovery and safe retry")


def saturated_upload(lab):
    # A busy server may reset TLS before the sender reads the 429 response.
    data = os.urandom(1048576)
    src = lab.root / "合成.bin"
    src.write_bytes(data)
    incoming = lab.root / "mac/v1/objects"
    baseline = len(list(incoming.glob("*.blob")))
    args = ("send-file", "--id", "burst", "--path", src, "--to", "mac")
    slots = []
    try:
        for i in range(3):
            slots.append(partial_upload(lab, src, data, f"slow-{i}"))
        for _ in range(100):
            if len(list(incoming.glob("*.blob"))) == baseline + len(slots):
                break
            time.sleep(0.05)
        else:
            raise AssertionError("upload slots not occupied")
        p = lab.process("win", *args)
        time.sleep(1.05)
    finally:
        for s in slots:
            s.close()
    try:
        stdout, stderr = p.communicate(timeout=30)
    finally:
        if p.poll() is None:
            p.kill()
            p.communicate()
    assert p.returncode == 0 and not stderr, "upload failed after slots reopened"
    row = json.loads(stdout)
    assert lab.run("win", *args) == row
    assert lab.run("mac", "inbox")["messages"] == [row]
    lab.verify_file("mac", row, data)
    print("PASS 3 occupied upload slots, TLS retry, one verified 1 MiB attachment")


def watch(lab):
    cursor = lab.run("win", "history")["next"]
    p = lab.process("win", "watch", "--after", cursor, "--timeout", "1", "--sync")
    pool = concurrent.futures.ThreadPoolExecutor(1)
    try:
        time.sleep(0.4)
        lab.stop()
        lab.run("win", "send", "--queue", "--text", "queued", "--to", "mac")
        time.sleep(0.5)
        lab.start()
        row = lab.run("mac", "send", "--to", "win", "--text", "after restart")
        reports = [
            json.loads(pool.submit(p.stdout.readline).result(25)) for _ in range(2)
        ]
        assert any(r.get("messages") == [row] for r in reports)
        assert any(len(r.get("sent", [])) == 1 for r in reports)
        assert len(lab.run("mac", "inbox", "--after", cursor)["messages"]) == 1
        lab.run("mac", "revoke", "--name", "win")
        assert p.wait(10) != 0
        assert json.loads(p.stdout.readline())["error"] == "unauthorized"
        print("PASS watch reconnect, explicit auto-sync, revocation stops watcher")
    finally:
        if p.poll() is None:
            p.kill()
        pool.shutdown()
        p.communicate()


if __name__ == "__main__":
    for lite in [None, str(Path(sys.argv[2]).resolve())]:
        with tempfile.TemporaryDirectory() as root:
            lab = Lab(Path(root), Path(sys.argv[1]).resolve())
            lab.lite = lite
            try:
                lab.run("mac", "init", "--listen", lab.address)
                lab.start()
                lab.pair("win")
                interrupt(lab)
                if lite:
                    saturated_upload(lab)
                watch(lab)
            finally:
                lab.stop()
