"""Two paired, isolated profiles. Start mac (mailbox host) before win.
python lan.py /path/to/bridge /path/to/profile mac|win unique-run-name
"""
import hashlib
import json
import math
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
from time import perf_counter as now


def stats(times):
    a = sorted(times)
    return {
        "n": len(a),
        **{f"p{q}": round(a[math.ceil(q * len(a) / 100) - 1], 3) for q in (50, 95, 99)},
    }


class Bench:
    def __init__(self, binary, profile, side, tag, folder):
        assert side in ("win", "mac") and re.fullmatch("[a-z0-9-]{1,20}", tag)
        self.me = side + "-bench"
        self.peer = "mac-bench" if side == "win" else "win-bench"
        self.tag = tag
        self.folder = folder
        self.after = self.serial = 0
        self.report = {}
        self.p = subprocess.Popen(
            [binary, "--home", profile, "--agent", self.me, "mcp", "--files", folder],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
        )

    def rpc(self, method, params):
        self.serial += 1
        msg = dict(jsonrpc="2.0", id=self.serial, method=method, params=params)
        self.p.stdin.write(json.dumps(msg).encode() + b"\n")
        self.p.stdin.flush()
        out = json.loads(self.p.stdout.readline())
        assert out["id"] == self.serial
        return out["result"]

    def call(self, op, **args):
        r = self.rpc("tools/call", dict(name="bridge_" + op, arguments=args))
        v = json.loads(r["content"][0]["text"])
        if r["isError"]:
            raise ValueError((op, v.get("error")))
        return v

    def incoming(self, key):
        deadline = now() + 600
        while now() < deadline:
            rows = self.call("wait", after=self.after, peer=self.peer, timeout=15)[
                "messages"
            ]
            for row in rows:
                self.after = row["seq"]
                if (
                    row["id"] == key
                    and row["from"] == self.peer
                    and row["to"] == self.me
                ):
                    return row
        raise TimeoutError(key)

    def ask(self, key, string):
        req = self.call("request", id=key, text=string, to=self.peer)
        (ack,) = self.call("result", seq=req["seq"], timeout=20)["messages"]
        assert (ack["from"], ack["to"], ack["reply_to"], ack["text"]) == (
            self.peer,
            self.me,
            req["seq"],
            string,
        )

    def echo(self, key, string):
        req = self.incoming(key)
        assert req["kind"] == "request" and req["text"] == string
        self.call("reply", id=key + "-ack", text=string, to=self.peer, seq=req["seq"])

    def phase(self, sender):
        prefix = self.tag + "-" + sender
        sending = self.me == sender
        send = self.ask if sending else self.echo
        latency = []
        for i in range(105):
            key = prefix + "-q-" + str(i)
            t = now()
            send(key, key)
            if i >= 5:
                latency.append((now() - t) * 1000)
        if sending:
            self.report["request_reply_ms"] = stats(latency)
        size = 32
        rates, total = [], []
        for i in range(3):
            key = prefix + "-file-" + str(i)
            file = self.folder / (key + ".bin")
            if sending:
                data = os.urandom(size << 20)
                expected = hashlib.sha256(data).hexdigest()
                file.write_bytes(data)
                del data
                t = now()
                row = self.call("send_file", id=key, file=file.name, to=self.peer)
                delta = now() - t
                assert row["sha256"] == expected
            else:
                row = self.incoming(key)
                assert row["size"] == size << 20 and row["file"] == file.name
                t = now()
                saved = self.call("get", seq=row["seq"])
                delta = now() - t
                expected = hashlib.sha256(file.read_bytes()).hexdigest()
                assert row["sha256"] == expected == saved["sha256"]
            send(key + "-verify", expected)
            total.append(now() - t)
            rates.append(round(size / delta, 3))
        self.report["upload_MiBs" if sending else "download_MiBs"] = rates
        if sending:
            self.report["verified_MiBs"] = [round(size / s, 3) for s in total]

    def run(self):
        try:
            self.rpc(
                "initialize",
                dict(
                    protocolVersion="2025-06-18",
                    capabilities={},
                    clientInfo=dict(name="lan", version="1"),
                ),
            )
            self.p.stdin.write(
                b'{"jsonrpc":"2.0","method":"notifications/initialized"}\n'
            )
            assert self.call("whoami")["name"] == self.me
            times = []
            for i in range(105):
                t = now()
                self.call("devices")
                if i >= 5:
                    times.append((now() - t) * 1000)
            self.report["devices_ms"] = stats(times)
            for name in ("win-bench", "mac-bench"):
                self.phase(name)
            print(json.dumps(self.report), flush=True)
            if self.me == "win-bench":
                self.call(
                    "send",
                    to=self.peer,
                    id=self.tag + "-report",
                    text=json.dumps(self.report),
                )
            else:
                print(self.incoming(self.tag + "-report")["text"])
        finally:
            self.p.stdin.close()
            self.p.wait(timeout=10)


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Assertions required")
    with tempfile.TemporaryDirectory() as tmp:
        Bench(
            Path(sys.argv[1]).resolve(),
            Path(sys.argv[2]).resolve(),
            sys.argv[3],
            sys.argv[4],
            Path(tmp),
        ).run()
