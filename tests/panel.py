"""Exercise the native AppKit controller with no global config or actual notifications."""
from integration import Lab
from pathlib import Path
import tempfile
import time
import subprocess
import sys
import os

with tempfile.TemporaryDirectory(prefix="ui-test-") as tmp:
    root = Path(tmp)
    bundle = Path(sys.argv[1]).resolve()
    lab = Lab(root, bundle / "Contents/MacOS/bridge")
    p = None
    try:
        lab.run("mac", "init", "--listen", lab.address)
        lab.start()
        invite = lab.run("mac", "invite", "--name", "win")["invite"]
        app = root / "Test.app"
        subprocess.run(["ditto", bundle, app], check=True)
        subprocess.run(
            [
                "rustc",
                "--edition",
                "2024",
                "--crate-type",
                "staticlib",
                "-C",
                "panic=abort",
                "desktop/panel.rs",
                "-o",
                root / "libpanel.a",
            ],
            check=True,
        )
        binary = app / "Contents/MacOS/PajamaBridge"
        subprocess.run(
            [
                "xcrun",
                "clang",
                "-fobjc-arc",
                "-framework",
                "Cocoa",
                "-framework",
                "UserNotifications",
                "tests/panel.m",
                root / "libpanel.a",
                "-o",
                binary,
            ],
            check=True,
        )
        env = dict(
            os.environ,
            TEST_INVITE=invite,
            PAJAMA_BRIDGE_HOME=str(root / "device"),
            PAJAMA_BRIDGE_DOWNLOADS=str(root / "files"),
        )
        p = subprocess.Popen(
            [binary], stdin=subprocess.PIPE, stdout=subprocess.PIPE, env=env
        )
        assert p.stdout.readline().strip() == b"READY"
        assert lab.run("mac", "inbox")["messages"][0]["text"] == "收到，正在检查附件。"
        sent = time.perf_counter()
        for text in ["第一轮检查已完成。", "请核对附件中的数据。"]:
            lab.run("mac", "send", "--to", "win", "--text", text)
        source = root / "测试数据.bin"
        source.write_bytes(os.urandom(65537))
        lab.run("mac", "send-file", "--to", "win", "--path", source)
        p.stdin.write(b"1")
        p.stdin.flush()
        assert p.stdout.readline().strip() == b"NOTIFIED"
        print(
            f"First send to notification handler: {(time.perf_counter()-sent)*1000:.1f} ms"
        )
        assert p.stdout.readline().strip() == b"PAUSED"
        assert (root / "files" / source.name).read_bytes() == source.read_bytes()
        lab.run("mac", "send", "--to", "win", "--text", "已恢复连接")
        p.stdin.write(b"2")
        p.stdin.flush()
        assert p.stdout.readline().strip() == b"HISTORY"
        for i in range(174):
            lab.run("mac", "send", "--to", "win", "--text", f"历史消息 · 第 {i+1} 条")
        p.stdin.write(b"3")
        p.stdin.flush()
        assert p.stdout.readline().strip() == b"SCROLLED"
        lab.run("mac", "send", "--to", "win", "--text", "阅读期间的新消息")
        stdout, _ = p.communicate(b"4", timeout=30)
        assert p.returncode == 0
        print(stdout.decode().strip())
    finally:
        if p and p.poll() is None:
            p.kill()
            p.wait()
        lab.stop()
