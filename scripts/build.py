"""Build raw candidates with explicit targets and size/privacy gates."""
from pathlib import Path
import argparse
import os
import platform
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]


def run(*args, env=None):
    subprocess.run(args, cwd=ROOT, env=env, check=True)


def check(path, limit):
    data = path.read_bytes()
    if len(data) > limit:
        raise SystemExit(f"Size gate: {path.name}, {len(data)} > {limit}")
    markers = [str(Path.home()), str(ROOT), "/Users/", "C:\\Users\\", "D:\\a\\"]
    if any(s.encode(enc) in data for enc in ("utf-8", "utf-16-le") for s in markers):
        raise SystemExit(f"Private path in {path.name}")
    print(f"Checked {path.name}: {len(data):,} bytes", flush=True)


def build(system, arch, out):
    win = system == "windows"
    suffix = ".exe" if win else ""
    out.mkdir(exist_ok=True, parents=True)
    full = out / ("bridge" + suffix)
    lite = out / ("bridge-lite" + suffix)
    run(
        "go",
        "build",
        "-trimpath",
        "-buildvcs=false",
        "-ldflags=-s -w -buildid=",
        "-o",
        full,
        ".",
        env=dict(os.environ, GOOS=system, GOARCH=arch, CGO_ENABLED="0"),
    )
    check(full, 8_900_000)
    cross = win and platform.system() != "Windows"
    target = (
        ("x86_64-pc-windows-gnullvm" if cross else "x86_64-pc-windows-msvc")
        if win
        else ("aarch64-apple-darwin" if arch == "arm64" else "x86_64-apple-darwin")
    )
    flags = [
        f"--remap-path-prefix={Path.home()}=/build",
        f"--remap-path-prefix={ROOT}=/src",
    ]
    env = os.environ.copy()
    if cross:
        if "BRIDGE_WIN_SYSROOT" not in env:
            sys.exit(
                "Set BRIDGE_WIN_SYSROOT to the Windows gnullvm Rust standard library root."
            )
        flags.append("--sysroot=" + env["BRIDGE_WIN_SYSROOT"])
        env.update(
            CC_x86_64_pc_windows_gnullvm="x86_64-w64-mingw32-clang",
            AR_x86_64_pc_windows_gnullvm="x86_64-w64-mingw32-ar",
            CARGO_TARGET_X86_64_PC_WINDOWS_GNULLVM_LINKER="x86_64-w64-mingw32-clang",
        )
    env["CARGO_ENCODED_RUSTFLAGS"] = "\x1f".join(flags)
    cargo_out = Path(env.get("CARGO_TARGET_DIR", ROOT / "lite/target")).resolve()
    if not win:
        env["MACOSX_DEPLOYMENT_TARGET"] = "13.0"
    for tray in [False, True] if win else [False]:
        args = [
            "cargo",
            "rustc",
            "--release",
            "--locked",
            "--manifest-path",
            "lite/Cargo.toml",
            "--target",
            target,
        ]
        if tray:
            args.extend(["--features", "tray"])
        if cross:
            args.extend(
                [
                    "--",
                    "-L",
                    "native=" + env["BRIDGE_STATIC_LIBS"],
                    "-C",
                    "link-arg=-static",
                    "-C",
                    "link-arg=-Wl,--no-insert-timestamp",
                ]
            )
        run(*args, env=env)
        dest = out / "Pajama Bridge.exe" if tray else lite
        shutil.copy2(cargo_out / target / "release" / ("bridge-lite" + suffix), dest)
        check(dest, 1_650_000 if tray else 1_350_000)
        if cross:
            imports = subprocess.check_output(["llvm-objdump", "-p", dest]).decode()
            if any(
                s in imports.lower()
                for s in ["libunwind.dll", "libc++.dll", "libwinpthread"]
            ):
                sys.exit("Unexpected third-party runtime")
            if tray and "(Windows GUI)" not in imports:
                sys.exit("Missing Windows GUI subsystem")
    if not win:
        run("scripts/macos.sh", arch, full, out)
        bundle = out / "Pajama Bridge.app" / "Contents/MacOS"
        check(bundle / "PajamaBridge", 800_000)
        check(bundle / "bridge", 8_900_000)


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("os", choices=["windows", "darwin"])
    p.add_argument("arch", choices=["amd64", "arm64"])
    p.add_argument("out", type=Path)
    args = p.parse_args()
    build(args.os, args.arch, args.out.resolve())
