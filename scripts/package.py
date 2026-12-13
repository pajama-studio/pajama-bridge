"""Archive an allowlist; never include a workspace, local profile or signing material."""
from pathlib import Path
import hashlib
import os
import re
import sys
import zipfile

root = Path(__file__).resolve().parents[1]
platform = sys.argv[1]
if platform not in ("Mac-Apple-Silicon", "Mac-Intel", "Windows-x64"):
    raise ValueError("Unknown target")
binary = Path(sys.argv[2])
dest = Path(sys.argv[3])
dest.mkdir(parents=True, exist_ok=True)
version = re.search(
    r'version\s*=\s*"([^"]+)"', (root / "state.go").read_text(encoding="utf-8")
).group(1)
if f'version = "{version}"' not in (root / "lite/Cargo.toml").read_text(
    encoding="utf-8"
):
    raise ValueError("Version mismatch")
if os.getenv("RELEASE_TAG") and os.getenv("RELEASE_TAG") != "v" + version:
    raise ValueError("Tag mismatch")

win = platform == "Windows-x64"
names = (
    ["bridge.exe", "bridge-lite.exe", "Pajama Bridge.exe"]
    if win
    else [
        "bridge",
        "bridge-lite",
        "Pajama Bridge.app/Contents/MacOS/bridge",
        "Pajama Bridge.app/Contents/MacOS/PajamaBridge",
        "Pajama Bridge.app/Contents/Info.plist",
        "Pajama Bridge.app/Contents/Resources/Bridge.icns",
        "Pajama Bridge.app/Contents/Resources/Menu.png",
        "Pajama Bridge.app/Contents/_CodeSignature/CodeResources",
    ]
)
assets = {name: binary / name for name in names}
for name in [
    "README.md",
    "CHANGELOG.md",
    "CONTRIBUTING.md",
    "SECURITY.md",
    "NOTICE.md",
    "THIRD_PARTY_NOTICES.txt",
    "docs/快速上手.md",
    "docs/AGENTS.md",
    "docs/BUILD.md",
    "docs/SPEC.md",
    "docs/TESTS.md",
]:
    assets[name] = root / name
archive = dest / f"Pajama-Bridge-v{version}-{platform}.zip"
with zipfile.ZipFile(archive, "w", compression=zipfile.ZIP_DEFLATED) as z:
    for name, path in sorted(assets.items()):
        if path.is_symlink():
            raise ValueError(name)
        data = path.read_bytes()
        if any(
            marker.encode() in data
            for marker in [str(Path.home()), str(root), "/Users/", "C:\\Users\\"]
        ):
            raise ValueError(f"Private path in {name}")
        info = zipfile.ZipInfo(name, (2026, 1, 1, 0, 0, 0))
        info.create_system = 3
        info.external_attr = (
            0o100755
            if name in names and "." not in path.name or name.endswith(".exe")
            else 0o100644
        ) << 16
        z.writestr(info, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
with zipfile.ZipFile(archive) as z:
    assert not z.testzip() and set(z.namelist()) == set(assets)
    for name, path in assets.items():
        assert z.read(name) == path.read_bytes()
print(hashlib.sha256(archive.read_bytes()).hexdigest(), archive.name)
