"""macOS loopback: real stdio processes and durable TLS operations, no models."""
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from time import perf_counter_ns
import json
import math
import resource
import subprocess
import sys
import tempfile

import agents
from integration import Lab


def samples(n, fn):
    values = []
    for i in range(n):
        start = perf_counter_ns()
        fn(i)
        values.append((perf_counter_ns() - start) / 1e6)
    values.sort()
    return {
        "n": n,
        **{
            f"p{q}_ms": round(values[math.ceil(n * q / 100) - 1], 3)
            for q in (50, 95, 99)
        },
    }


def cpu():
    r = resource.getrusage(resource.RUSAGE_CHILDREN)
    return r.ru_utime + r.ru_stime


def measure(lab):
    lab.run("mac", "init", "--listen", lab.address)
    lab.start()
    peers = []
    for name in ("alice", "bob"):
        lab.run("mac", "agent-add", "--name", name)
        folder = lab.root / name
        folder.mkdir()
        peers.append(agents.Peer(name, folder))
    a, b = peers
    text = "x" * 128
    output = {}
    try:
        for peer in peers:
            peer.call("devices")
        req = a.call("request", to="bob", text=text)
        rep = b.call("reply", to="alice", seq=req["seq"], text="ready")

        def check(_):
            assert a.call("result", seq=req["seq"])["messages"] == [rep]

        output["devices"] = samples(150, lambda _: a.call("devices"))
        output["inbox"] = samples(100, lambda _: a.call("inbox", limit=1))
        output["result_1"] = samples(100, check)
        output["send"] = samples(100, lambda _: a.call("send", to="bob", text=text))
        # Independent stdio sessions on one paired address, a single recipient.
        for _ in range(7):
            peers.append(agents.Peer("bob", lab.root / "bob"))

        def fill(p):
            return [p.call("send", to="alice", text=text)["seq"] for _ in range(256)]

        with ThreadPoolExecutor(8) as pool:
            start = perf_counter_ns()
            seqs = [s for batch in pool.map(fill, peers[1:]) for s in batch]
            elapsed = (perf_counter_ns() - start) / 1e9
            assert len(set(seqs)) == 2048
            output["concurrent_per_s"] = round(len(seqs) / elapsed, 1)
        output["result_2049"] = samples(100, check)

        def roundtrip(i):
            request = a.call("request", to="bob", text=text, id=f"message-{i}")
            assert b.call("wait", after=request["seq"] - 1, timeout=1)["messages"] == [
                request
            ]
            reply = b.call("reply", to="alice", seq=request["seq"], text=str(i))
            assert a.call("result", seq=request["seq"])["messages"] == [reply]

        output["roundtrip"] = samples(80, roundtrip)
        output["server_rss_kib"] = int(
            subprocess.check_output(["ps", "-o", "rss=", "-p", str(lab.server.pid)])
        )
    finally:
        for peer in peers:
            peer.close()
        lab.stop()
    return output


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as temp:
        agents.lab = Lab(Path(temp), Path(sys.argv[1]).resolve(strict=True))
        start = cpu()
        try:
            report = measure(agents.lab)
            report["child_cpu_s"] = round(cpu() - start, 3)
            print(json.dumps(report, indent=2))
        finally:
            agents.lab.stop()
