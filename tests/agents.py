"""Isolated MCP and CLI identities, onboarding, routing and fixed actions."""
from itertools import permutations
import json
import os
from pathlib import Path
import sys
import tempfile
import time
from concurrent.futures import ThreadPoolExecutor
from integration import Lab
from verify_matrix import check_history


class Peer:
    def __init__(self, name, folder, actor="mac"):
        self.process = lab.process(actor, "--agent", name, "mcp", "--files", folder)
        self.seq = 0
        init = self.rpc(
            "initialize",
            {
                "protocolVersion": "2025-06-18",
                "capabilities": {},
                "clientInfo": {"name": "test", "version": "1"},
            },
        )
        self.guide = init["result"]["instructions"]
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


def all_pairs():
    # Two isolated filesystem roots and four real stdio processes on one host.
    agents = {}
    guide = (Path(__file__).resolve().parents[1] / "PROMPT.md").read_text(
        encoding="utf-8"
    )
    try:
        for system, actor in [("mac", "mac"), ("win", "pc")]:
            for kind in ("codex", "anti"):
                name = system + "-" + kind
                invite = lab.run("mac", "invite", "--name", name)["invite"]
                lab.run(actor, "--agent", name, "pair", data=invite.encode())
                inbox = lab.root / name
                inbox.mkdir()
                peer = agents[name] = Peer(name, inbox, actor)
                assert peer.call("whoami")["name"] == name
                assert peer.guide.endswith(guide) and ("--agent " + name) in peer.guide
                out, err = lab.process(actor, "--agent", name, "prompt").communicate(
                    timeout=8
                )
                assert (
                    not err and out.decode() == peer.guide and invite not in peer.guide
                )
        for src, dest in permutations(agents, 2):
            a, b = agents[src], agents[dest]
            key = src + "-to-" + dest
            data = os.urandom(1048576)
            filename = key + "-校验.bin"
            (lab.root / src / filename).write_bytes(data)
            row = a.call("send_file", to=dest, file=filename, id="file-" + key)
            text = f"{key} FILE {row['seq']}"
            req = a.call("request", to=dest, id=key, text=text)
            assert a.call("request", to=dest, id=key, text=text) == req
            assert b.call("inbox", after=row["seq"] - 1)["messages"] == [row, req]
            saved = b.call("get", seq=row["seq"])
            assert (lab.root / dest / filename).read_bytes() == data
            receipt = f"{text} SHA256 {saved['sha256']}"
            rep = b.call(
                "reply", to=src, text=receipt, seq=req["seq"], id="reply-" + key
            )
            assert a.call("result", seq=req["seq"])["messages"] == [rep]
        for name, peer in agents.items():
            history = peer.call("history", limit=50)["messages"]
            assert len(check_history(history, name, lab.root / name)) == 6
            # A valid response with a mismatched request sequence must fail the audit.
            bad = [
                dict(r, reply_to=0) if r.get("kind") == "reply" else r for r in history
            ]
            try:
                check_history(bad, name, lab.root / name)
            except ValueError as err:
                assert str(err) == "wrong sequence"
            else:
                raise AssertionError("unrelated reply accepted")
    finally:
        for p in agents.values():
            p.close()
    print(
        "PASS 4 stdio peers / single prompt parity / 12 directed requests, replies and binary files / no duplicate"
    )


def generic_cli():
    """No provider, SDK, product login or MCP client on the reviewer's side."""

    def reviewer(*args, **kwargs):
        return lab.run("pc", "--agent", "reviewer", *args, **kwargs)

    reviewer("prompt", error="not_configured")
    invite = lab.run("mac", "invite", "--name", "reviewer")["invite"]
    reviewer("pair", data=invite.encode())
    lab.run("mac", "agent-add", "--name", "planner")
    folder = lab.root / "planner"
    folder.mkdir()
    planner = Peer("planner", folder)
    try:
        assert reviewer("whoami")["name"] == "reviewer"
        assert "planner" in {
            d["name"] for d in reviewer("devices")["devices"] if not d["revoked"]
        }
        req = reviewer("request", "--to", "planner", "--id", "one", "--text", "PB7")
        assert planner.call("inbox")["messages"] == [req]
        rep = planner.call("reply", to="reviewer", seq=req["seq"], id="r1", text="PB7")
        assert reviewer("result", "--seq", req["seq"], "--timeout", 1)["messages"] == [
            rep
        ]
        assert rep["from"] == "planner" and rep["reply_to"] == req["seq"]
        reviewer("ack", "--seq", rep["seq"])
        rev = planner.call("request", to="reviewer", id="two", text="PB8")
        after = reviewer("cursor")["after"]
        page = reviewer("wait", "--after", after, "--timeout", 1)
        assert page["messages"] == [rev]
        ack = reviewer(
            "reply",
            "--to",
            rev["from"],
            "--seq",
            rev["seq"],
            "--text",
            "PB8",
            "--id",
            "r2",
        )
        assert planner.call("result", seq=rev["seq"])["messages"] == [ack]
        assert reviewer("history", "--peer", "planner")["messages"] == [
            req,
            rep,
            rev,
            ack,
        ]
    finally:
        planner.close()
    print(
        "PASS provider-neutral JSON CLI <-> MCP, per-command restart, two correlated replies"
    )


def exercise():
    run = lab.run
    run("mac", "init", "--listen", lab.address)
    lab.start()
    all_pairs()
    generic_cli()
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
        error="explicit_consent_required",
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
        "--confirm-local-action",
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
