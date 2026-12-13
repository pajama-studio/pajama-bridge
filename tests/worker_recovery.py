"""Exercise durable action receipts when the mailbox stops mid-operation."""
from pathlib import Path
import json
import sys
import tempfile
import time

from integration import Lab


def until(predicate, seconds=10):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        if predicate():
            return
        time.sleep(0.05)
    raise AssertionError("timed out waiting for checkpoint")


def exercise(lab, once):
    lab.run("mac", "init", "--listen", lab.address)
    lab.start()
    for name in ("sender", "runner"):
        lab.run("mac", "agent-add", "--name", name)

    def sender(*cmd):
        return lab.run("mac", "--agent", "sender", *cmd)

    runner = ("--agent", "runner")
    script = """from pathlib import Path
import time
with open("runs", "ab") as out:
    out.write(b"x")
while not Path("resume").exists():
    time.sleep(.03)
print("segment done")
Path("finished").touch()
"""
    lab.run(
        "mac",
        *runner,
        "allow",
        "--action",
        "segment",
        "--from",
        "sender",
        "--program",
        Path(sys.executable).resolve(),
        "--cwd",
        lab.root,
        "--arg=-c",
        "--arg",
        script,
        "--timeout",
        20,
        "--confirm-local-action",
    )
    request = ("request", "--action", "segment", "--to", "runner", "--text", "fixed")
    first = sender(*request, "--id", "piece-1")
    worker = (*runner, "worker", "--enable-actions")
    proc = lab.process("mac", *worker, *(["--once"] if once else []))
    try:
        runs = lab.root / "runs"
        until(lambda: runs.exists() and runs.read_bytes() == b"x")
        lab.stop()
        (lab.root / "resume").touch()
        until(lambda: (lab.root / "finished").exists())
        if once:
            stdout, _ = proc.communicate(timeout=10)
            assert (
                proc.returncode != 0 and json.loads(stdout)["error"] == "network_error"
            )
        else:
            time.sleep(1)
            assert proc.poll() is None, "daemon exited during receipt outage"
        lab.start()
        assert sender(*request, "--id", "piece-1") == first
        second = sender(*request, "--id", "piece-2")
        if once:
            assert lab.run("mac", *worker, "--once")["processed"] == 2
        for req in (first, second):
            replies = sender("result", "--seq", req["seq"], "--timeout", 10)["messages"]
            assert len(replies) == 1 and replies[0]["reply_to"] == req["seq"]
            assert replies[0]["from"] == "runner"
            result = json.loads(replies[0]["text"])
            assert (
                result["status"] == "completed"
                and result["output"].strip() == "segment done"
            )
        assert runs.read_bytes() == b"xx"
    finally:
        if proc.poll() is None:
            proc.kill()
        proc.communicate(timeout=5)
    # A SIGKILL immediately after the second reply may precede the page cursor
    # commit. Redelivery of journaled replies must remain idempotent.
    replayed = lab.run("mac", *worker, "--once")["processed"]
    assert 0 <= replayed <= (0 if once else 2)
    assert lab.run("mac", *worker, "--once")["processed"] == 0
    assert runs.read_bytes() == b"xx"
    assert len(sender("history")["messages"]) == 4
    print(
        "PASS",
        "explicit restart" if once else "daemon reconnect",
        "two segments, one duplicate retry, two invocations, two correlated replies",
    )


if __name__ == "__main__":
    for once in (True, False):
        with tempfile.TemporaryDirectory() as folder:
            lab = Lab(Path(folder), Path(sys.argv[1]).resolve())
            try:
                exercise(lab, once)
            finally:
                lab.stop()
