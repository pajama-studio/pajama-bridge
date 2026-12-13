"""Real codex app-server + ephemeral, offline Responses fixture. No real account."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
import os
import re
from pathlib import Path
import subprocess
import sys
import tempfile
import threading
from integration import Lab


class Model(BaseHTTPRequestHandler):
    count = 0

    def log_message(self, *args):
        pass

    def do_POST(self):
        assert self.path == "/v1/responses"
        assert not self.headers.get("Authorization")
        data = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        last = [item for item in data["input"] if item.get("role") == "user"][-1]
        codes = re.findall(r"PB-LAB-[a-f0-9]{12}", json.dumps(last))
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        Model.count += 1
        text = "ack-" + codes[-1] if codes else "local-" + str(Model.count)
        response = dict(
            id="resp_test" + str(Model.count),
            object="response",
            created_at=1,
            status="in_progress",
            output=[],
        )
        item = dict(
            id="msg_test",
            type="message",
            role="assistant",
            status="in_progress",
            content=[],
        )

        def send(kind, **data):
            body = json.dumps(dict(type=kind, **data))
            self.wfile.write(f"event: {kind}\ndata: {body}\n\n".encode())

        send("response.created", response=response)
        send("response.output_item.added", item=item, output_index=0)
        send(
            "response.output_text.delta",
            item_id=item["id"],
            output_index=0,
            content_index=0,
            delta=text,
        )
        item.update(
            status="completed",
            content=[dict(type="output_text", text=text, annotations=[])],
        )
        send("response.output_item.done", item=item, output_index=0)
        response.update(status="completed", output=[item])
        send("response.completed", response=response)


def only_thread(codex, ws):
    # Ask the official app-server to list only this temporary test profile.
    p = subprocess.Popen(
        [codex, "app-server", "--listen", "stdio://"],
        cwd=ws,
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.DEVNULL,
    )
    try:
        for msg in [
            dict(
                method="initialize",
                id=1,
                params=dict(clientInfo=dict(name="lab", version="1")),
            ),
            dict(method="initialized", params={}),
            dict(method="thread/list", id=2, params=dict(limit=10, sourceKinds=[])),
        ]:
            p.stdin.write(json.dumps(msg).encode() + b"\n")
        p.stdin.flush()
        while True:
            line = p.stdout.readline()
            assert line
            data = json.loads(line)
            if data.get("id") == 2:
                found = [
                    v for v in data["result"]["data"] if Path(v["cwd"]).resolve() == ws
                ]
                assert len(found) == 1, len(found)
                session = found[0]["id"]
                break
    finally:
        p.stdin.close()
        p.wait(timeout=10)
    return session


def configure(profile, port):
    (profile / "config.toml").write_text(
        f"""model_provider = "local_fixture"
model = "gpt-5"
check_for_update_on_startup = false
[analytics]
enabled = false
[model_providers.local_fixture]
name = "Local fixture"
base_url = "http://127.0.0.1:{port}/v1"
wire_api = "responses"
requires_openai_auth = false
request_max_retries = 0
stream_max_retries = 0
"""
    )


def check(root, bridge, codex, port):
    profile = root / "profile"
    profile.mkdir()
    ws = root / "workspace"
    ws.mkdir()
    os.environ.update(HOME=str(root), CODEX_HOME=str(profile), USERPROFILE=str(root))
    lab = Lab(root, bridge)

    def run(*args):
        return lab.run("mac", "--agent", "local-agent", *args)

    def test(name, session):
        run(
            "route-add",
            "--name",
            name,
            "--from",
            "local-peer",
            "--workspace",
            ws,
            "--cli",
            codex,
            "--provider",
            "codex",
            "--session",
            session,
            "--timeout",
            20,
            "--confirm-local-route",
            "--share-output",
        )
        args = ("mac", "--agent", "local-peer")
        lab.run(
            *args,
            "dispatch",
            "--source",
            "local",
            "--to",
            "local-agent",
            "--id",
            name,
            "--route",
            name,
            "--text",
            "respond with a single word, no tools",
        )
        run("receiver", "--enable-routes", "--once")
        result = lab.run(*args, "collect", "--source", "local", "--id", name)["receipt"]
        print(
            name,
            result["status"],
            result.get("error_code"),
            result.get("delivery"),
            flush=True,
        )
        return result

    try:
        lab.run("mac", "init", "--listen", lab.address)
        lab.start()
        for name in ["local-agent", "local-peer"]:
            lab.run("mac", "agent-add", "--name", name)
        assert test("no-login", "new")["error_code"] == "login_required"
        configure(profile, port)
        before = Model.count
        first = test("independent", "new")
        assert first["status"] == "completed" and first["summary"] == "local-" + str(
            before + 1
        )
        session = only_thread(codex, ws)
        second = test("resume", session)
        assert second["status"] == "completed" and second["summary"] == "local-" + str(
            before + 2
        )
        assert (
            second["session_ref"] == first["session_ref"]
            and second["run_ref"] != first["run_ref"]
        )
        assert Model.count == before + 2
        print("PASS same thread, different turns; offline model endpoint")
    finally:
        lab.stop()


def duplex(root, bridge, codices, port):
    """Two native Codex profiles. Bridge is the only peer-to-peer transport."""
    lab = Lab(root, bridge)
    ids = {name: "bootstrap" for name in codices}
    threads = {}
    before = Model.count

    def local(name):
        base = root / ("user-" + name)
        profile = base / "profile"
        ws = base / "workspace"
        os.environ.update(
            HOME=str(base), CODEX_HOME=str(profile), USERPROFILE=str(base)
        )
        if not profile.exists():
            profile.mkdir(parents=True)
            ws.mkdir()
            configure(profile, port)
        return ws

    def call(name, *args, **kw):
        local(name)
        return lab.run(name, "--agent", name, *args, **kw)

    def roundtrip(sender, recipient, alias, session):
        ws = local(recipient)
        call(
            recipient,
            "route-add",
            "--name",
            alias,
            "--from",
            sender,
            "--provider",
            "codex",
            "--workspace",
            ws,
            "--cli",
            codices[recipient],
            "--session",
            session,
            "--confirm-local-route",
            "--share-output",
            "--timeout",
            30,
        )
        code = "PB-LAB-" + os.urandom(6).hex()
        req = call(
            sender,
            "dispatch",
            "--source",
            ids[sender],
            "--to",
            recipient,
            "--route",
            alias,
            "--id",
            code,
            "--text",
            code,
        )
        assert req["status"] == "pending"
        call(recipient, "receiver", "--enable-routes", "--once")
        call(sender, "collect", "--source", "other", "--id", code, error="wrong_source")
        result = call(sender, "collect", "--source", ids[sender], "--id", code)
        receipt = result["receipt"]
        assert result["status"] == "completed" and result["seq"] == req["seq"]
        assert receipt["summary"] == "ack-" + code
        assert receipt["delivery"] == (
            "independent_task" if session == "new" else "codex_thread"
        )
        if session != "new":
            assert only_thread(codices[recipient], local(recipient)) == ids[recipient]
        print(
            sender,
            "->",
            recipient,
            receipt["delivery"],
            "seq",
            req["seq"],
            "reply",
            result["reply_seq"],
        )
        return receipt

    try:
        local("mac")
        lab.run("mac", "init", "--listen", lab.address)
        lab.start()
        for name in codices:
            invite = lab.run("mac", "invite", "--name", name)["invite"]
            call(name, "pair", data=invite.encode())
        for a, b in (("a", "b"), ("b", "a")):
            threads[b] = roundtrip(a, b, "boot", "new")
            ids[b] = only_thread(codices[b], local(b))
        assert ids["a"] != ids["b"]
        for a, b in (("a", "b"), ("b", "a")):
            resumed = roundtrip(a, b, "again", ids[b])
            assert resumed["session_ref"] == threads[b]["session_ref"]
            assert resumed["run_ref"] != threads[b]["run_ref"]
        assert Model.count == before + 4
        print(
            "PASS two native local profiles, 4 verified echoes, 2 thread resumes; explicit source collection"
        )
    finally:
        lab.stop()


if __name__ == "__main__":
    paths = [Path(x).resolve() for x in sys.argv[1:]]
    server = ThreadingHTTPServer(("127.0.0.1", 0), Model)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    keep = {
        k: v
        for k, v in os.environ.items()
        if k.upper() in {"SYSTEMROOT", "WINDIR", "TEMP", "TMP", "TMPDIR"}
    }
    os.environ.clear()
    os.environ.update(keep, PATH=os.defpath)
    try:
        assert len(paths) >= 2, "provide bridge and at least one native codex CLI"
        for binary in paths[1:]:
            with tempfile.TemporaryDirectory() as tmp:
                check(Path(tmp).resolve(), paths[0], binary, server.server_port)
        if len(paths) == 3:
            with tempfile.TemporaryDirectory() as tmp:
                duplex(
                    Path(tmp).resolve(),
                    paths[0],
                    {"a": paths[1], "b": paths[2]},
                    server.server_port,
                )
    finally:
        server.shutdown()
        server.server_close()
