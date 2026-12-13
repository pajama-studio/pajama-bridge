"""Read-only local audit for the isolated four-agent exercise. No model calls."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess

PEERS = ("mac-codex", "mac-anti", "win-codex", "win-anti")


def require(check, message):
    if not check:
        raise ValueError(message)


def verify(rows, source, target, folder):
    sent = [r for r in rows if r["from"] == source and r["to"] == target]
    files = [r for r in sent if r.get("file")]
    tasks = [r for r in sent if r.get("kind") == "request"]
    replies = [
        r
        for r in rows
        if r["from"] == target and r["to"] == source and r.get("kind") == "reply"
    ]
    require(
        len(files) == len(tasks) == len(replies) == 1, "missing or duplicate record"
    )
    f, req, ack = files[0], tasks[0], replies[0]
    require(
        f["seq"] < req["seq"] < ack["seq"] and ack["reply_to"] == req["seq"],
        "wrong sequence",
    )
    name = f["file"]
    require(
        re.search(r"[\u3400-\u9fff]", name) and not re.search(r"[:/\\]", name),
        "invalid fixture name",
    )
    path = folder / name
    require(
        path.is_file()
        and not path.is_symlink()
        and path.stat().st_size == f["size"] == 1048576,
        "bad fixture",
    )
    digest = hashlib.sha256(path.read_bytes()).hexdigest()
    require(digest == f["sha256"], "file hash mismatch")
    match = re.fullmatch(r"([A-Za-z0-9_-]+) FILE (\d+)", req["text"])
    require(match and int(match[2]) == f["seq"], "request references wrong file")
    require(
        ack["text"] == req["text"] + " SHA256 " + digest, "wrong challenge or digest"
    )
    return (source, target, f["seq"], req["seq"], ack["seq"], digest)


def audit(binary, agent, folder):
    require(
        bool(os.environ.get("PAJAMA_BRIDGE_HOME")), "set an isolated PAJAMA_BRIDGE_HOME"
    )
    result = subprocess.run(
        [binary, "--agent", agent, "history", "--limit", "100"],
        capture_output=True,
        check=True,
        timeout=20,
    )
    return check_history(json.loads(result.stdout)["messages"], agent, folder)


def check_history(rows, agent, folder):
    require(
        len(rows) == 18 and len({r["seq"] for r in rows}) == 18,
        "expected 18 unique records",
    )
    routes = [
        verify(rows, src, dst, folder)
        for peer in PEERS
        if peer != agent
        for src, dst in ((agent, peer), (peer, agent))
    ]
    require(len({r[-1] for r in routes}) == 6, "reused fixture")
    require(
        len({r["text"].split()[0] for r in rows if r.get("kind") == "request"}) == 6,
        "reused challenge",
    )
    return routes


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=Path)
    parser.add_argument("agent", choices=PEERS)
    parser.add_argument(
        "folder", type=Path, help="single exchange folder for the six test files"
    )
    args = parser.parse_args()
    print(json.dumps(audit(args.binary.resolve(), args.agent, args.folder)))
