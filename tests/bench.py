"""macOS local benchmark. Real HTTPS peers, aggregate data only. Requires ps."""
import argparse
import base64
from concurrent.futures import ThreadPoolExecutor
import http.client
import json
import math
import os
from pathlib import Path
import ssl
import statistics
import subprocess
import tempfile
import threading
import time
from integration import Lab

clock = time.perf_counter
MiB = 1 << 20


def stats(times, elapsed):
    return {
        "n": len(times),
        "per_s": round(len(times) / elapsed, 1),
        "p50_ms": round(1000 * statistics.median(times), 2),
        "p95_ms": round(1000 * sorted(times)[math.ceil(len(times) * 0.95) - 1], 2),
    }


def measure(lab, serial=0):
    run = lab.run
    run("mac", "init", "--listen", lab.address)
    lab.start()
    lab.pair("win")
    lab.pair("observer")
    output = {}

    def endpoint(actor):
        v = json.loads((lab.root / actor / "v1" / "identity.json").read_bytes())
        host = json.loads((lab.root / "mac" / "v1" / "identity.json").read_bytes())
        context = ssl.SSLContext(ssl.PROTOCOL_TLS_CLIENT)
        context.load_verify_locations(
            cadata=ssl.DER_cert_to_PEM_cert(base64.b64decode(host["Cert"]))
        )
        conn = http.client.HTTPSConnection(lab.address, context=context, timeout=30)
        conn.connect()
        return conn, {"Bridge-Device": actor, "Authorization": "Bearer " + v["Token"]}

    def raw_worker(worker, n):
        conn, headers = endpoint("win")
        payload = b"m" * 128
        import hashlib

        meta = dict(
            to="mac", size=len(payload), sha256=hashlib.sha256(payload).hexdigest()
        )
        durations = []
        for i in range(n):
            meta["id"] = f"load-{worker}-{i}"
            headers["Bridge-Meta"] = (
                base64.urlsafe_b64encode(json.dumps(meta).encode())
                .rstrip(b"=")
                .decode()
            )
            t = clock()
            conn.request("POST", "/v1/send", payload, headers)
            r = conn.getresponse()
            assert r.status == 200 and json.loads(r.read())["text"].encode() == payload
            durations.append(clock() - t)
        conn.close()
        return durations

    if serial:
        start = clock()
        timings = raw_worker("serial", serial)
        return stats(timings, clock() - start)

    t = clock()
    durations = []
    for i in range(40):
        s = clock()
        run("win", "send", "--to", "mac", "--text", "m" * 128)
        durations.append(clock() - s)
    output["cli"] = stats(durations, clock() - t)
    for workers, n in [(1, 160), (8, 150)]:
        t = clock()
        with ThreadPoolExecutor(workers) as pool:
            tasks = [
                pool.submit(raw_worker, f"{workers}-{k}", n) for k in range(workers)
            ]
            times = [v for task in tasks for v in task.result()]
        output[f"https_{workers}"] = stats(times, clock() - t)

    conn, headers = endpoint("observer")
    t = clock()
    times = []
    for _ in range(60):
        s = clock()
        conn.request("POST", "/v1/inbox", b'{"limit":50}', headers)
        r = conn.getresponse()
        assert r.status == 200 and json.loads(r.read())["messages"] == []
        times.append(clock() - s)
    output["unrelated_inbox_1400"] = stats(times, clock() - t)
    conn.close()

    src = lab.root / "large.bin"
    with src.open("wb") as f:
        for _ in range(64):
            f.write(os.urandom(MiB))
    import hashlib

    def checksum(path):
        with path.open("rb") as f:
            return hashlib.file_digest(f, "sha256").hexdigest()

    expected = checksum(src)
    rss, stop = [], threading.Event()

    def sample():
        while not stop.is_set():
            value = subprocess.check_output(
                ["ps", "-o", "rss=", "-p", str(lab.server.pid)]
            )
            rss.append(int(value) / 1024)
            stop.wait(0.01)

    sampling = threading.Thread(target=sample)
    sampling.start()
    uploads, downloads = [], []
    try:
        time.sleep(0.1)
        for i in range(3):
            s = clock()
            item = run("mac", "send-file", "--to", "win", "--path", src)
            uploads.append(clock() - s)
            dest = lab.root / "win"
            s = clock()
            run("win", "get", "--seq", item["seq"], "--dir", dest)
            downloads.append(clock() - s)
            assert item["sha256"] == expected == checksum(dest / src.name)
            (dest / src.name).unlink()
    finally:
        stop.set()
        sampling.join()
    output["files"] = {
        "MiB_each": 64,
        "rounds": len(uploads),
        "upload_MiB_s": round(192 / sum(uploads), 2),
        "download_MiB_s": round(192 / sum(downloads), 2),
        "rss_samples": len(rss),
        "initial_MiB": round(rss[0], 1),
        "peak_MiB": round(max(rss), 1),
    }
    return output


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    parser.add_argument("--serial", type=int, default=0)
    args = parser.parse_args()
    with tempfile.TemporaryDirectory(prefix="bridge-perf-") as folder:
        lab = Lab(Path(folder), args.binary.resolve(strict=True))
        try:
            print(json.dumps(measure(lab, args.serial), indent=2))
        finally:
            lab.stop()
