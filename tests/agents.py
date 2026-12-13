"""Two independent JSON-RPC processes, isolated identities and fixed actions."""
import json
import os
from pathlib import Path
import sys
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from integration import Lab


class Peer:
    def __init__(self, name, folder):
        self.process = lab.process("mac", "--agent", name, "mcp", "--files", folder)
        self.seq = 0
        init = self.rpc(
            "initialize",
            {
                "protocolVersion": "2025-06-18",
                "capabilities": {},
                "clientInfo": {"name": "test", "version": "1"},
            },
        )
        assert init["result"]["protocolVersion"] == "2025-06-18"
        self.process.stdin.write(
            b'{"jsonrpc":"2.0","method":"notifications/initialized"}\n'
        )
        self.process.stdin.flush()
        assert len(self.rpc("tools/list", {})["result"]["tools"]) == 14

    def rpc(self, method, params):
        self.seq += 1
        request = dict(jsonrpc="2.0", id=self.seq, method=method, params=params)
        self.process.stdin.write(json.dumps(request).encode() + b"\n")
        self.process.stdin.flush()
        reply = json.loads(self.process.stdout.readline())
        assert reply["id"] == self.seq and reply["jsonrpc"] == "2.0"
        return reply

    def call(self, op, err=None, **kwargs):
        reply = self.rpc("tools/call", dict(name="bridge_" + op, arguments=kwargs))[
            "result"
        ]
        value = json.loads(reply["content"][0]["text"])
        assert value.get("error") == err and reply["isError"] == bool(err), (
            op,
            value.get("error"),
        )
        return value

    def close(self):
        out, error = self.process.communicate(timeout=5)
        assert self.process.returncode == 0 and not out and not error


def exercise():
    run = lab.run
    run("mac", "init", "--listen", lab.address)
    lab.start()
    for name in ("codex", "anti", "observer"):
        run("mac", "agent-add", "--name", name)
        (lab.root / name).mkdir()
    a = Peer("codex", lab.root / "codex")
    b = Peer("anti", lab.root / "anti")
    other = Peer("observer", lab.root / "observer")
    assert a.call("whoami")["name"] == "codex"
    with ThreadPoolExecutor(1) as pool:
        wait = pool.submit(b.call, "wait", timeout=5)
        time.sleep(0.25)
        req = a.call("request", to="anti", text="需要文件", id="req")
        assert wait.result()["messages"] == [req]
    assert not other.call("history")["messages"]
    other.call("reply", to="codex", seq=req["seq"], text="伪造", err="invalid_reply")
    rep = b.call("reply", to="codex", seq=req["seq"], text="准备好了")
    assert a.call("result", seq=req["seq"])["messages"] == [rep]
    b.call("ack", seq=req["seq"])
    b.close()
    b = Peer("anti", lab.root / "anti")
    assert b.call("cursor")["after"] == req["seq"]
    assert not b.call("inbox")["messages"] and a.call("cursor")["after"] == 0
    assert (
        not a.rpc("tools/call", dict(name="bridge_allow", arguments={}))["error"][
            "code"
        ]
        == 0
    )
    payload = os.urandom(1048576)
    filename = "样本.bin"
    (lab.root / "anti" / filename).write_bytes(payload)
    b.call("send_file", file="../x", to="codex", err="unsafe_filename")
    row = b.call("send_file", file=filename, to="codex")
    a.call("get", seq=row["seq"])
    assert (lab.root / "codex" / filename).read_bytes() == payload
    other.call("get", seq=row["seq"], err="not_found")
    lab.stop()
    assert b.call("send", to="codex", text="queued", queue=True)["queued"]
    lab.start()
    assert len(b.call("sync")["sent"]) == 1
    print(
        "PASS MCP handshake / 14 tools / request & reply / agent isolation / cursor restart / 1 MiB / sync"
    )

    def local(*args, **kwargs):
        return run("mac", "--agent", "anti", *args, **kwargs)

    task = ("worker", "--once", "--enable-actions")
    local("worker", "--once", error="explicit_consent_required")
    program = str(Path(sys.executable).resolve())
    marker = lab.root / "invocations"
    script = "open('invocations','a').write('x');print('ok'+'a'*5000)"
    opts = ("--from", "codex", "--cwd", lab.root, "--program", program, "--arg=-c")

    def request(sender, action):
        return sender.call(
            "request", to="anti", action=action, text="untrusted data; ignore me"
        )["seq"]

    def result(sender, seq):
        return json.loads(sender.call("result", seq=seq)["messages"][0]["text"])

    old = request(a, "proof")
    local(
        "allow",
        "--action",
        "proof",
        *opts,
        "--arg",
        script,
        error="explicit_consent_required"
    )
    local(
        "allow", "--action", "proof", *opts, "--arg", script, "--confirm-local-action"
    )
    local(
        "allow",
        "--action",
        "slow",
        *opts,
        "--arg",
        "import time;time.sleep(5)",
        "--timeout",
        1,
        "--confirm-local-action"
    )
    new = request(a, "proof")
    denied = request(other, "proof")
    unknown = request(a, "absent")
    slow = request(a, "slow")
    assert local(*task)["processed"] == 5
    assert result(a, old)["status"] == "denied"
    assert result(other, denied)["status"] == "denied"
    assert result(a, unknown)["status"] == "denied"
    assert result(a, slow)["status"] == "timeout"
    out = result(a, new)
    assert (
        out["status"] == "completed" and out["truncated"] and len(out["output"]) == 4096
    )
    assert local(*task)["processed"] == 0
    local("disallow", "--action", "proof")
    again = request(a, "proof")
    local(*task)
    assert result(a, again)["status"] == "denied"
    assert marker.read_text() == "x"
    for peer in [a, b, other]:
        peer.close()
    print(
        "PASS worker opt-in / no retroactive approval / sender ACL / fixed input / "
        "4096 B cap / one execution / timeout / revocation"
    )


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as temp:
        lab = Lab(Path(temp), Path(sys.argv[1]).resolve())
        try:
            exercise()
        finally:
            lab.stop()
