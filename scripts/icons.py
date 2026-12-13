"""Build a multi-resolution Win32 icon from the single supplied brand asset."""
import struct
import subprocess
import tempfile
from pathlib import Path

with tempfile.TemporaryDirectory() as d:
    root = Path(d)
    source = root / "trim.png"
    subprocess.run(
        ["sips", "-c", "1040", "1040", "desktop/assets/Pajama-Bridge-v2.png", "--out", source],
        check=True,
    )
    sizes = [16, 20, 24, 32, 48, 64, 128, 256]
    header = struct.pack("<HHH", 0, 1, len(sizes))
    images = b""
    for size in sizes:
        f = root / f"{size}.png"
        subprocess.run(["sips", "-Z", str(size), source, "--out", f], check=True)
        png = f.read_bytes()
        header += struct.pack(
            "<BBBBHHII",
            size % 256,
            size % 256,
            0,
            0,
            1,
            32,
            len(png),
            6 + 16 * len(sizes) + len(images),
        )
        images += png
    Path("desktop/windows/bridge.ico").write_bytes(header + images)
