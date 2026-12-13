"""Real Bridge, MCP and processes. Synthetic provider protocols; no credentials."""
import json
from itertools import permutations
import os
from pathlib import Path
import re
import shutil
import sys
import tempfile
import time
from integration import Lab

SESSION = "11111111-1111-4111-8111-111111111111"
OTHER = "22222222-2222-4222-8222-222222222222"
DELAY = "--slow-approval" in sys.argv[3:]


def rows(path):
    if not path.exists():
        return []
    return [json.loads(s) for s in path.read_text().splitlines()]


def until(condition):
    for _ in range(250):
        if condition():
            return
        time.sleep(0.04)
    raise AssertionError("missing event")


class MCP:
    def __init__(self, name, *args):
        self.p = start(name, "mcp", *args)
        self.serial = 0
        self.rpc("initialize", {"protocolVersion": "2025-06-18"})
        self.p.stdin.write(b'{"jsonrpc":"2.0","method":"notifications/initialized"}\n')
        names = {v["name"] for v in self.rpc("tools/list", {})["tools"]}
        if "--desktop" in args:
            assert names == {"bridge_take", "bridge_finish"}
        else:
            assert names == {"bridge_dispatch", "bridge_collect"}

    def rpc(self, method, params):
        self.serial += 1
        req = dict(id=self.serial, jsonrpc="2.0", method=method, params=params)
        self.p.stdin.write(json.dumps(req).encode() + b"\n")
        self.p.stdin.flush()
        res = json.loads(self.p.stdout.readline())
        assert res["id"] == self.serial and "result" in res, res
        return res["result"]

    def call(self, name, error=None, **kw):
        r = self.rpc("tools/call", dict(name="bridge_" + name, arguments=kw))
        data = json.loads(r["content"][0]["text"])
        assert data.get("error") == error, (name, data)
        return data

    def close(self):
        assert self.p.communicate(timeout=10) == (b"", b"")
        assert self.p.returncode == 0


def device(name):
    return "mac" if name in ("a", "d") else "pc"


def run(name, *args, **opts):
    return lab.run(device(name), "--agent", name, *args, **opts)


def start(name, *args):
    p = lab.process(
        "unused", "--home", lab.root / device(name), "--agent", name, *args
    )
    children.append(p)
    return p


def receiver(name, *args):
    return start(name, "receiver", "--enable-routes", *args)


def stop(p):
    if p.poll() is None:
        p.kill()
    out, err = p.communicate(timeout=10)
    assert not err and not out, (out, err)


def once(name, *args):
    return run(name, "receiver", "--enable-routes", "--once", *args)


def grant(
    name, source, alias, provider, session=SESSION, timeout=8, desktop=False, **kw
):
    tools = (
        []
        if session == "manual"
        else ["--cli", paths["agentapi" if desktop else provider], "--share-output"]
    )
    if desktop:
        tools += ["--desktop"]
    return run(
        name,
        "route-add",
        "--name",
        alias,
        "--from",
        source,
        "--provider",
        provider,
        "--workspace",
        spaces[name],
        "--session",
        session,
        "--timeout",
        timeout,
        "--confirm-local-route",
        *tools,
        **kw,
    )


def send(a, b, ident, alias=None, source="alpha", text=None, **kw):
    return run(
        a,
        "dispatch",
        "--source",
        source,
        "--id",
        ident,
        "--to",
        b,
        "--route",
        alias or "from-" + a,
        "--text",
        text or ident,
        **kw,
    )


def collect(a, ident, source="alpha", status="completed", **kw):
    res = run(a, "collect", "--source", source, "--id", ident, "--timeout", 6, **kw)
    if "error" in kw:
        return res
    assert res["status"] == status, (ident, res)
    if status != "pending":
        r = res["receipt"]
        assert r["request_id"] == ident and r["events"][0]["stage"] == "stored"
        if status == "completed":
            assert r["summary"] == "ACK " + ident and r["session_ref"] and r["run_ref"]
    return res


def prepare():
    lab.run("mac", "init", "--listen", lab.address)
    lab.start()
    for name in "abcd":
        invite = lab.run("mac", "invite", "--name", name)["invite"]
        run(name, "pair", data=invite.encode())
        spaces[name] = lab.root / ("project-" + name)
        spaces[name].mkdir()
        (spaces[name] / ".test-provider").touch()
    run("a", "receiver", "--once", error="explicit_consent_required")
    run("d", "wake", "--once", error="explicit_consent_required")


def hook(name, call, event="PreToolUse", session=SESSION, root=SESSION, cwd=None, **kw):
    location = str(cwd or spaces[name])
    data = dict(
        hookEventName=event,
        artifactDirectoryPath=kw.pop(
            "surface", f"~/.gemini/antigravity/brain/{session}"
        ),
        conversationId=session,
        rootConversationId=root,
        cwd=location,
        workspacePaths=[location],
        toolCall=call,
        **kw,
    )
    return run(name, "antigravity-hook", data=json.dumps(data).encode())


def check_examples():
    def load(name):
        path = (
            Path(__file__).resolve().parents[1]
            / "docs"
            / "examples"
            / "antigravity"
            / (name + ".json")
        )
        return json.loads(path.read_text(encoding="utf-8"))

    side = load("sidecar")
    svc = load("mcp-fragment")["mcpServers"]["pajama_bridge"]
    assert load("config-fragment")["sidecars"]["pajama-bridge"]["enabled"]
    assert side["command"] == svc["command"]
    base = ["--agent", "win-anti"]
    assert side["args"] == base + ["receiver", "--enable-routes", "--sidecar"]
    assert svc["args"] == base + ["mcp", "--desktop"]
    for event in ("PreToolUse", "PostToolUse"):
        (matcher,) = load("hooks-fragment")["pajama-bridge"][event]
        (command,) = matcher["hooks"]
        assert command["command"].split() == [svc["command"], *base, "antigravity-hook"]
        assert re.fullmatch(matcher["matcher"], "call_mcp_tool")
        for key in ("bridge_take", "bridge_finish"):
            assert svc["tools"][key]["eager"]
            assert re.fullmatch(matcher["matcher"], "mcp_pajama_bridge_" + key)


def desktop_case():
    # A real agentapi is never invoked: the isolated user PATH contains only the fixture.
    unrelated = dict(
        id="unrelated",
        name="call_mcp_tool",
        args={"ServerName": "other", "ToolName": "test"},
    )
    assert hook("d", unrelated) == {"decision": "allow"}
    assert hook("d", unrelated, "PostToolUse") == {}
    grant("d", "a", "main", "antigravity", desktop=True, timeout=70 if DELAY else 15)
    grant("d", "a", "short", "antigravity", desktop=True, timeout=1)
    run("d", "receiver", "--enable-routes", "--once", "--sidecar")
    peer = MCP("d", "--desktop")
    p = receiver("d", "--sidecar")
    notices = api / "notifications"
    for i, ident in enumerate(["idle-7ee1", "busy-f47a", "refused-b085"]):
        index = len(rows(notices))
        req = send("a", "d", ident, "main")
        until(lambda: len(rows(notices)) == index + 1)
        cmd, target, prompt = rows(notices)[index]
        assert cmd == "send-message" and target == SESSION and ident not in prompt
        if i == 1:
            send("a", "d", "waiting-for-previous", "short")
            time.sleep(0.25)
            assert len(rows(notices)) == 2
        ticket = re.search("[0-9a-f]{64}", prompt).group()
        call = dict(
            id="take-" + ident,
            name="mcp_pajama_bridge_bridge_take",
            args={"ticket": ticket},
        )
        for fields in [
            dict(session=OTHER, root=OTHER),
            dict(session=OTHER),
            dict(cwd=spaces["c"]),
            dict(surface=f"~/.gemini/antigravity-cli/brain/{SESSION}"),
            dict(surface=f"~/.gemini/antigravity-ide/brain/{SESSION}"),
        ]:
            assert hook("d", call, **fields)["decision"] == "deny"
        assert (
            run("a", "collect", "--source", "alpha", "--id", ident)["status"]
            == "pending"
        )
        peer.call("take", ticket=ticket, error="hook_required")
        proof = hook("d", call)["overwrite"]
        if DELAY and i == 0:
            time.sleep(41)
        msg = peer.call("take", ticket=ticket, **proof)
        assert msg["seq"] == req["seq"] and msg["text"] == ident
        peer.call("take", ticket=ticket, **proof, error="invalid_ticket")
        hook("d", call, "PostToolUse")
        status = "denied" if i == 2 else "completed"
        args = dict(
            ticket=msg["ticket"],
            seq=msg["seq"],
            status=status,
            summary="ACK " + msg["text"],
        )
        finish = dict(
            id="finish-" + ident,
            name="call_mcp_tool",
            args=dict(
                ServerName="pajama_bridge",
                ToolName="bridge_finish",
                Arguments=json.dumps(args),
            ),
        )
        decision = hook("d", finish)
        if "overwrite" not in decision:
            # Capture the phase, never the hook payload or its one-use proof.
            state = run("a", "collect", "--source", "alpha", "--id", ident)
            raise AssertionError(("finish hook", i, decision.get("decision"), state["status"]))
        override = decision["overwrite"]
        authorized = json.loads(override["Arguments"])
        bad = dict(authorized, seq=msg["seq"] + 1)
        peer.call("finish", **bad, error="invalid_ticket")
        assert peer.call("finish", **authorized)["submitted"]
        hook("d", finish, "PostToolUse", session=OTHER, root=OTHER)
        assert (
            run("a", "collect", "--source", "alpha", "--id", ident)["status"]
            == "pending"
        )
        hook("d", finish, "PostToolUse")
        result = collect("a", ident, status=status)
        assert result["receipt"]["delivery"] == "desktop_hook"
        assert result["seq"] == req["seq"]
        assert send("a", "d", ident, "main")["seq"] == req["seq"]
        if i == 1:
            collect("a", "waiting-for-previous", status="timeout")
    assert len(rows(notices)) == 4
    stop(p)
    send("a", "d", "crash-before-pickup", "main")
    p = receiver("d", "--sidecar")
    until(lambda: len(rows(notices)) == 5)
    ticket = re.search("[0-9a-f]{64}", rows(notices)[4][2]).group()
    call["args"] = {"ticket": ticket}
    proof = hook("d", call)["overwrite"]
    stop(p)
    peer.call("take", ticket=ticket, **proof, error="receiver_unavailable")
    once("d", "--sidecar")
    peer.call("take", ticket=ticket, **proof, error="receiver_unavailable")
    collect("a", "crash-before-pickup", status="uncertain")
    send("a", "d", "delayed", "main")
    assert not run("d", "wake", "--enable-app-launch", "--once")["launch_requested"]
    assert (
        run("a", "collect", "--source", "alpha", "--id", "delayed")["status"]
        == "pending"
    )
    (api / "mode").write_text("missing")
    once("d", "--sidecar")
    collect("a", "delayed", status="pending_manual")
    run("d", "route-remove", "--name", "main")
    send("a", "d", "removed", "main")
    once("d", "--sidecar")
    collect("a", "removed", status="denied")
    assert len(rows(notices)) == 5
    peer.close()
    print(
        "PASS synthetic sidecar + real hooks/MCP: 2 completed, 1 refused by target, 1 timeout, 1 interrupted, 1 unavailable, 1 removed; no cross-session release"
    )


def exercise():
    check_examples()
    prepare()
    desktop_case()
    if "--desktop-only" in sys.argv[3:]:
        return
    # Two isolated profile roots; these are not operating-system or account claims.
    provider = {"a": "codex", "b": "codex", "c": "antigravity", "d": "antigravity"}
    for source, to in permutations(provider, 2):
        grant(to, source, "from-" + source, provider[to])
    for a, b in permutations(provider, 2):
        ident = a + "-to-" + b
        req = send(a, b, ident)
        once(b)
        res = collect(a, ident)
        assert res["seq"] == req["seq"] and res["to"] == b
        assert res["receipt"]["delivery"] == (
            "antigravity_cli" if provider[b] == "antigravity" else "codex_thread"
        )
    print("PASS 12/12 directed routes, isolated profiles, CLI fixtures cold-started")
    bmode = spaces["b"] / "mode"
    calls = spaces["b"] / "received"
    bmode.write_text("slow")
    pb, pc = receiver("b"), receiver("c")
    one = MCP("a", "--source", "studio")
    other = MCP("a", "--source", "studio-2")
    first = one.call("dispatch", to="b", route="from-a", id="first", text="first")
    one.call("dispatch", to="c", route="from-a", id="second", text="second")
    other.call("dispatch", to="b", route="from-a", id="third", text="third")
    one.close()
    other.call("collect", id="first", error="wrong_source")
    one = MCP("a", "--source", "studio")
    second = one.call("collect", id="second", timeout=5)
    original = one.call("collect", id="first", timeout=5)
    third = other.call("collect", id="third", timeout=5)
    assert second["reply_seq"] < original["reply_seq"] < third["reply_seq"]
    for i, x in zip(("first", "second", "third"), (original, second, third)):
        assert x["receipt"]["summary"] == "ACK " + i and x["id"] == i
    assert original["seq"] == first["seq"]
    other.close()
    one.close()
    stop(pb)
    stop(pc)
    print(
        "PASS 3 concurrent outstanding requests, C before B, 2 origin sessions, MCP restart"
    )
    bmode.write_text("")
    lab.stop()
    send("a", "b", "offline", error="network_error")
    assert "offline" not in rows(calls)
    lab.start()
    send("a", "b", "offline")
    send("a", "b", "offline")
    send("a", "b", "offline", text="modified", error="id_conflict")
    once("b")
    once("b")
    collect("a", "offline")
    assert rows(calls).count("offline") == 1
    send("a", "missing", "bad", error="unknown_device")
    send("a", "b", "wrong-alias", "from-c")
    send("a", "b", "unknown", "not-registered")
    once("b")
    for x in ["wrong-alias", "unknown"]:
        collect("a", x, status="denied")
    print(
        "PASS unavailable mailbox, no fallback, recovery, conflict, unknown device, denied sender"
    )
    for mode, status in [
        ("login", "pending_manual"),
        ("workspace", "denied"),
        ("missing", "pending_manual"),
        ("wrong", "denied"),
        ("approval", "uncertain"),
        ("exit", "uncertain"),
    ]:
        bmode.write_text(mode)
        send("a", "b", mode)
        once("b")
        collect("a", mode, status=status)
        if mode not in ["approval", "exit"]:
            assert mode not in rows(calls)
    bmode.write_text("active")
    launches = spaces["b"] / "launch"
    before = len(rows(launches))
    send("a", "b", "busy")
    p = receiver("b")
    until(lambda: len(rows(launches)) > before)
    time.sleep(0.55)
    assert "busy" not in rows(calls)
    bmode.write_text("")
    collect("a", "busy")
    stop(p)
    assert rows(calls).count("busy") == 1
    bmode.write_text("slow")
    send("a", "b", "lost-reply")
    p = receiver("b")
    until(lambda: "lost-reply" in rows(calls))
    lab.stop()
    time.sleep(1.5)
    stop(p)
    lab.start()
    once("b")
    collect("a", "lost-reply")
    assert rows(calls).count("lost-reply") == 1
    print(
        "PASS active thread deferred, mailbox interrupted during turn, durable reply without re-execution"
    )
    bmode.write_text("stall")
    grant("b", "a", "short", "codex", timeout=1)
    send("a", "b", "timeout", "short")
    once("b")
    collect("a", "timeout", status="timeout")
    send("a", "b", "interrupted")
    p = receiver("b")
    until(lambda: "interrupted" in rows(calls))
    stop(p)
    bmode.write_text("")
    once("b")
    collect("a", "interrupted", status="uncertain")
    assert rows(calls).count("interrupted") == 1
    grant("b", "a", "separate", "codex", session="new")
    send("a", "b", "standalone", "separate")
    once("b")
    assert collect("a", "standalone")["receipt"]["delivery"] == "independent_task"
    grant("b", "a", "manual", "codex", session="manual")
    send("a", "b", "pickup-only", "manual")
    once("b")
    assert (
        collect("a", "pickup-only", status="pending_manual")["receipt"]["delivery"]
        == "manual"
    )
    assert "pickup-only" not in rows(calls)
    print(
        "PASS login, mismatched workspace/session, approval, EOF, timeout, crash no rerun, separate task, manual"
    )
    send("a", "b", "before-grant", "future")
    grant("b", "a", "future", "codex")
    once("b")
    collect("a", "before-grant", status="denied")
    assert "before-grant" not in rows(calls)
    send("a", "c", "modified-program")
    with paths["antigravity"].open("ab") as f:
        f.write(b"modified")
    once("c")
    changed = collect("a", "modified-program", status="denied")
    assert changed["receipt"]["error_code"] == "cli_changed"
    print("PASS pre-authorization history not executed, modified local binary denied")
    send("a", "b", "revoked")
    lab.run("mac", "revoke", "--name", "a")
    once("b")
    assert "revoked" not in rows(calls)
    print("PASS sender revoked before delivery")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory(prefix="pb-routes-") as tmp:
        children = []
        paths = {}
        spaces = {}
        root = Path(tmp).resolve()
        os.environ.pop("BRIDGE_LITE", None)
        lab = Lab(root, Path(sys.argv[1]).resolve())
        api = root / "sidecar"
        api.mkdir()
        (api / ".test-provider").touch()
        for key, tool in [
            ("codex", "codex"),
            ("antigravity", "agy"),
            ("agentapi", "agentapi"),
        ]:
            paths[key] = api / (tool + (".exe" if os.name == "nt" else ""))
            shutil.copy2(sys.argv[2], paths[key])
        if os.name == "nt":
            native = api / "Google App" / "resources" / "bin" / "language_server.exe"
            native.parent.mkdir(parents=True)
            paths["agentapi"].rename(native)
            paths["agentapi"] = api / "agentapi.bat"
            paths["agentapi"].write_text(
                f'@echo off\n"{native}" agentapi %*\n', encoding="utf-8"
            )
        keep = {
            k: v
            for k, v in os.environ.items()
            if k.upper() in {"SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR"}
        }
        os.environ.clear()
        os.environ.update(
            keep,
            PATH=str(api),
            HOME=str(root),
            USERPROFILE=str(root),
            ANTIGRAVITY_EXECUTABLE_DATA_DIR=str(api),
        )
        try:
            exercise()
        finally:
            for p in children:
                if p.poll() is None:
                    p.kill()
                    p.communicate()
            lab.stop()
