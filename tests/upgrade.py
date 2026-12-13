"""Exercise non-destructive upgrade from the original v1 inline attachment store."""
from pathlib import Path
import os
import sys
import tempfile
from integration import Lab


def upgrade(lab, binary):
    lab.run("mac", "init", "--listen", lab.address)
    lab.start()
    lab.pair("peer")
    item = lab.root / "旧版附件.bin"
    payload = os.urandom(1 << 20)
    item.write_bytes(payload)
    send = ("send-file", "--to", "peer", "--path", item, "--id", "oldfile")
    row = lab.run("mac", *send)
    lab.stop()
    lab.binary = binary
    lab.start()
    assert lab.run("peer", "inbox")["messages"] == [row]
    lab.verify_file("peer", row, payload)
    assert lab.run("mac", *send) == row
    reply = lab.run("peer", "send", "--to", "mac", "--text", "确认")
    lab.stop()
    lab.start()
    assert lab.run("mac", "history")["messages"] == [row, reply]
    print("PASS v1 pairing, inline file, indexes, idempotency and restart")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as folder:
        lab = Lab(Path(folder), Path(sys.argv[1]).resolve())
        try:
            upgrade(lab, Path(sys.argv[2]).resolve())
        finally:
            lab.stop()
