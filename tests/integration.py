"""Run the built executable in isolated OS processes. Python 3.10+, no packages."""
import argparse
import concurrent.futures as futures
import hashlib
import json
import os
from pathlib import Path
import socket
import subprocess
import tempfile
import time


class Lab:
    def __init__(self, root, binary):
        self.root = root
        self.binary = binary
        self.lite = (
            Path(os.environ["BRIDGE_LITE"]).resolve()
            if os.getenv("BRIDGE_LITE")
            else None
        )
        self.server = None
        with socket.socket() as sock:
            sock.bind(("127.0.0.1", 0))
            self.address = f"127.0.0.1:{sock.getsockname()[1]}"

    def process(self, actor, *args):
        env = {**os.environ, "PAJAMA_BRIDGE_HOME": str(self.root / actor)}
        cmd = self.lite if self.lite and actor != "mac" else self.binary
        return subprocess.Popen(
            [cmd, *map(str, args)],
            env=env,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )

    def run(self, actor, *args, data=None, error=None):
        p = self.process(actor, *args)
        try:
            stdout, stderr = p.communicate(data, timeout=90)
        except subprocess.TimeoutExpired:
            p.kill()
            p.communicate()
            raise AssertionError(f"{args[0]} timed out") from None
        assert not stderr, f"unexpected stderr on {args[0]}"
        obj = json.loads(stdout)
        assert (p.returncode != 0) == bool(error) and obj.get("error") == error, (
            actor,
            args[0],
            error,
            obj.get("error"),
            p.returncode,
        )
        assert b'"Token"' not in stdout and b'"digest"' not in stdout
        if args[0] != "invite":
            assert b"pb1/" not in stdout
        return obj

    def start(self):
        self.server = self.process("mac", "serve")
        with futures.ThreadPoolExecutor(1) as pool:
            try:
                line = pool.submit(self.server.stdout.readline).result(timeout=20)
            except futures.TimeoutError:
                self.stop()
                raise
        assert line and json.loads(line).get("ready"), f"startup failed {line!r}"

    def stop(self):
        if self.server is not None:
            self.server.kill()
            _, err = self.server.communicate(timeout=15)
            assert not err, "unexpected server log"
            self.server = None

    def pair(self, actor):
        invitation = self.run("mac", "invite", "--name", actor)["invite"].encode()
        assert self.run(actor, "pair", data=invitation)["name"] == actor
        self.run("replay", "pair", data=invitation, error="invalid_invite")

    def verify_file(self, actor, row, data):
        assert row["sha256"] == hashlib.sha256(data).hexdigest()
        target = self.root / f"download{row['seq']}"
        target.mkdir()
        args = ("get", "--seq", row["seq"], "--dir", target)
        self.run(actor, *args)
        assert (target / row["file"]).read_bytes() == data
        self.run(actor, *args, error="file_exists")
        assert len(list(target.iterdir())) == 1


def exercise(lab, count):
    run, root = lab.run, lab.root
    run("mac", "init", "--listen", "0.0.0.0:1234", error="invalid_address_or_name")
    run("mac", "init", "--listen", lab.address)
    run("mac", "init", error="already_configured")
    lab.start()
    run("mac", "serve", error="already_running")
    invite = run("mac", "invite", "--name", "win")["invite"].split("/")
    invite[3] = "0" * 64
    run("win", "pair", data="/".join(invite).encode(), error="untrusted_server")
    lab.pair("win")
    lab.pair("third")
    assert len(run("win", "devices")["devices"]) == 3
    run("win", "invite", "--name", "guest", error="forbidden")
    run("win", "revoke", "--name", "mac", error="forbidden")
    run("mac", "revoke", "--name", "mac", error="cannot_revoke_host")
    run("win", "send", "--to", "nobody", "--text", "x", error="unknown_device")
    run(
        "win",
        "send",
        "--to",
        "mac",
        "--text",
        "-",
        data=b"x" * 65537,
        error="too_large",
    )
    run("win", "send", "--to", "mac", "--text", "-", data=b"\xff", error="invalid_text")
    run("win", "send", "--to", "mac", "--text", "  ", error="invalid_text")
    run("mac", "inbox", "--limit", 101, error="invalid_query")
    run("mac", "wait", "--timeout", 121, error="invalid_query")
    print(
        "PASS isolated identities / TLS pin / replay / permissions / input checks",
        flush=True,
    )

    hello = "你好，Windows 👋\nsecond line"
    original = ("send", "--to", "win", "--id", "request1", "--text", hello)
    row = run("mac", *original)
    assert row["seq"] == 1 and row["text"] == hello
    assert run("mac", *original) == row
    run("mac", *original[:-1], "edited", error="id_conflict")
    assert run("win", "inbox")["messages"] == [row]
    assert run("mac", "inbox")["messages"] == []
    assert run("win", "wait", "--after", 1, "--timeout", 1) == {
        "next": 1,
        "messages": [],
    }
    with futures.ThreadPoolExecutor(1) as pool:
        wait = pool.submit(run, "mac", "wait", "--timeout", 10, "--peer", "win")
        time.sleep(0.3)
        assert not wait.done()
        reply = run("win", "send", "--to", "mac", "--text", "-", data="收到".encode())
        assert wait.result(6)["messages"] == [reply]
    assert run("win", "history", "--peer", "mac")["messages"] == [row, reply]
    print("PASS bidirectional messages / long poll / timeout / idempotency", flush=True)

    data = os.urandom(1024 * 1024 + 17)
    src = root / "中文 文件.bin"
    src.write_bytes(data)
    upload = ("send-file", "--path", src, "--to", "win", "--id", "file1")
    file_row = run("mac", *upload)
    assert run("mac", *upload) == file_row
    run("third", "get", "--seq", file_row["seq"], "--dir", root, error="not_found")
    assert not run("third", "history")["messages"]
    empty = root / "empty.txt"
    empty.touch()
    lab.verify_file("mac", run("win", "send-file", "--path", empty, "--to", "mac"), b"")
    too_big = root / "too-big.bin"
    with too_big.open("wb") as f:
        f.truncate((64 << 20) + 1)
    run("mac", "send-file", "--path", too_big, "--to", "win", error="too_large")
    run(
        "mac",
        "send-file",
        "--path",
        root / ".hidden",
        "--to",
        "win",
        error="unsafe_filename",
    )

    lab.stop()
    assert run("win", "whoami")["name"] == "win"
    run("win", "inbox", error="network_error")
    queued = ("send", "--to", "mac", "--text", "offline", "--id", "queued1")
    run("win", *queued, error="network_error")
    assert run("win", *queued, "--queue")["queued"]
    run("win", *queued, "--queue", error="already_queued")
    run("win", "send-file", "--to", "mac", "--path", src, "--queue")
    src.write_bytes(b"changed after enqueue")
    assert len(run("win", "sync", error="sync_incomplete")["failed"]) == 2
    lab.start()
    assert run("mac", *original) == row
    lab.verify_file("win", file_row, data)
    assert len(run("win", "sync")["sent"]) == 2
    assert run("win", "sync")["sent"] == []
    after = run("mac", "inbox", "--after", 4)["messages"]
    assert len(after) == 2
    assert run("win", *queued) in after
    lab.verify_file("mac", next(x for x in after if "file" in x), data)
    print(
        "PASS binary / UTF-8 names / empty / collision / hard restart / offline snapshots",
        flush=True,
    )

    def transfer(i):
        sender, target = ("mac", "win") if i % 2 == 0 else ("win", "mac")
        if i % 4 in (0, 1):
            content = os.urandom(262144 + i + 1)
            source = root / f"并发 {i}.dat"
            source.write_bytes(content)
            item = run(sender, "send-file", "--to", target, "--path", source)
            lab.verify_file(target, item, content)
            return item
        return run(sender, "send", "--to", target, "--text", f"消息 {i}")

    with futures.ThreadPoolExecutor(8) as pool:
        rows = list(pool.map(transfer, range(count)))
        duplicates = list(
            pool.map(
                lambda _: run(
                    "mac", "send", "--to", "win", "--id", "concurrent", "--text", "once"
                ),
                range(12),
            )
        )
    assert all(item == duplicates[0] for item in duplicates)
    rows.append(duplicates[0])
    rows.sort(key=lambda item: item["seq"])
    assert [m["seq"] for m in rows] == list(range(7, count + 8))
    for actor in ("win", "mac"):
        cursor, seen = 6, []
        while True:
            page = run(actor, "history", "--after", cursor, "--limit", 7)
            if not page["messages"]:
                break
            assert page["next"] > cursor
            cursor = page["next"]
            seen.extend(page["messages"])
        assert rows == seen
        # Seek back from an exclusive (possibly missing) boundary. Combine
        # both cursors so that no record outside the range can leak in.
        before = cursor + 10
        seen = []
        while True:
            page = run(actor, "history", "--before", before, "--after", 6, "--limit", 7)
            assert page["before"] == before
            batch = page["messages"]
            if not batch:
                break
            assert 6 < batch[0]["seq"] <= batch[-1]["seq"] < before
            before = batch[0]["seq"]
            seen[:0] = batch
        assert rows == seen
        assert not run(actor, "history", "--before", 1)["messages"]
    print(
        f"PASS {count} concurrent sends, {sum('file' in r for r in rows)} files, "
        "8 workers, 12 same-ID races, pagination",
        flush=True,
    )

    with futures.ThreadPoolExecutor(1) as pool:
        waiting = pool.submit(
            run, "win", "wait", "--after", cursor, "--timeout", 10, error="unauthorized"
        )
        time.sleep(0.35)
        assert not waiting.done()
        run("mac", "revoke", "--name", "win")
        waiting.result(6)
    lab.stop()
    lab.start()
    for _ in range(16 if lab.lite else 1):
        run("win", "inbox", error="unauthorized")
    run("win", "send", "--to", "mac", "--text", "x", error="unauthorized")
    run("mac", "invite", "--name", "win", error="name_taken")
    run("mac", "send", "--to", "win", "--text", "x", error="unknown_device")
    print(
        "PASS active wait revoked / durable revocation / device-name tombstone",
        flush=True,
    )


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    parser.add_argument("--count", type=int, default=32)
    args = parser.parse_args()
    start = time.monotonic()
    with tempfile.TemporaryDirectory(prefix="bridge-test-") as folder:
        lab = Lab(Path(folder), args.binary.resolve(strict=True))
        try:
            exercise(lab, args.count)
        finally:
            lab.stop()
    print(f"PASS real processes in {time.monotonic()-start:.2f}s")
