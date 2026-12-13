"""Offline preflight of reachable blobs and release ZIP entries. Never print matching data."""
import argparse
from pathlib import Path
import re
import subprocess
import zipfile

MARKERS = {
    "home": rb"(?:/Users/|/home/|[a-zA-Z]:\\Users\\)[a-zA-Z0-9_.-]+[/\\]",
    "private-key": rb"-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----",
    "service-token": rb"(?:gh[pousr]_|github_pat_|xox[baprs]-|sk-(?:proj-)?)[a-zA-Z0-9_-]{20,}",
    "invitation": rb"pb1/[^\s]{3,70}/[^\s]{1,40}/[a-f0-9]{64}/[a-f0-9]{64}",
    "secret-json": rb'"(?:Token|Key)"\s*:\s*"[a-zA-Z0-9+/=_-]{32,}"',
    "private-ip": rb"(?<![\d.])(?:192\.168|172\.(?:1[6-9]|2\d|3[01])|10\.\d{1,3})\.\d{1,3}\.\d{1,3}(?![\d.])",
}
BLOCK = re.compile(
    r"(?i)(?:^|/)(?:identity\.json|\.env(?:\..*)?|.*\.(?:db|pem|p12|key|blob|queue))$"
)
hits = []


def inspect(label, data):
    for name, marker in MARKERS.items():
        if re.search(marker, data):
            hits.append((label, name))
    if BLOCK.search(label):
        hits.append((label, "state-file"))


def git(*args):
    return subprocess.check_output(["git", *args])


def check(ref, archives):
    count = 0
    objects = git("rev-list", "--objects", ref).splitlines()
    with subprocess.Popen(
        ["git", "cat-file", "--batch"], stdin=subprocess.PIPE, stdout=subprocess.PIPE
    ) as cat:
        for row in objects:
            oid, _, name = row.partition(b" ")
            if not name:
                continue
            cat.stdin.write(oid + b"\n")
            cat.stdin.flush()
            _, kind, size = cat.stdout.readline().split()
            data = cat.stdout.read(int(size))
            if cat.stdout.read(1) != b"\n":
                raise ValueError("Unexpected git response")
            if kind == b"blob":
                inspect(oid[:9].decode() + "/" + name.decode(errors="replace"), data)
                count += 1
        cat.stdin.close()
    inspect("commit-metadata", git("log", "--format=fuller", ref))
    print(f"Checked {count} blobs plus commit metadata")
    for path in archives:
        with zipfile.ZipFile(path) as z:
            for name in z.namelist():
                inspect(path.name + "/" + name, z.read(name))
            print(f"Checked {path.name} ({len(z.namelist())} entries)")
    for label, marker in hits:
        print(label, marker)
    if hits:
        raise SystemExit("Review findings before sharing.")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("ref")
    parser.add_argument("archives", nargs="*", type=Path)
    options = parser.parse_args()
    check(options.ref, options.archives)
