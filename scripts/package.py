"""Archive an allowlist; never include a workspace, local profile or signing material."""
import argparse
from pathlib import Path
import hashlib
import os
import re
import zipfile

root = Path(__file__).resolve().parents[1]
parser = argparse.ArgumentParser()
parser.add_argument(
    "platform", choices=["Mac-Apple-Silicon", "Mac-Intel", "Windows-x64"]
)
parser.add_argument("binary", type=Path)
parser.add_argument("dest", type=Path)
parser.add_argument("--agent-preview", action="store_true")
options = parser.parse_args()
platform, binary, dest = options.platform, options.binary, options.dest
tag = os.getenv("RELEASE_TAG")
if options.agent_preview and tag:
    parser.error("Agent previews cannot be published as a release")
dest.mkdir(parents=True, exist_ok=True)
version = re.search(
    r'version\s*=\s*"([^"]+)"', (root / "internal/bridge/state.go").read_text(encoding="utf-8")
).group(1)
if f'version = "{version}"' not in (root / "lite/Cargo.toml").read_text(
    encoding="utf-8"
):
    raise ValueError("Version mismatch")
if tag and tag != "v" + version:
    raise ValueError("Tag mismatch")

win = platform == "Windows-x64"
cli = "bridge.exe" if win else "bridge"
names = [cli]
if not options.agent_preview:
    if win:
        names.extend(["bridge-lite.exe", "Pajama Bridge.exe"])
    else:
        names.extend(
            [
                "bridge-lite",
                "Pajama Bridge.app/Contents/MacOS/bridge",
                "Pajama Bridge.app/Contents/MacOS/PajamaBridge",
                "Pajama Bridge.app/Contents/Info.plist",
                "Pajama Bridge.app/Contents/Resources/Bridge.icns",
                "Pajama Bridge.app/Contents/Resources/Menu.png",
                "Pajama Bridge.app/Contents/_CodeSignature/CodeResources",
            ]
        )
documents = [
    "LICENSE",
    "PROMPT.md",
    "docs/AGENT-START.md",
    "docs/AGENTS.md",
    "docs/BUILD.md",
    "docs/CHANGELOG.md",
    "docs/CONTRIBUTING.md",
    "docs/README.md",
    "docs/RECEIVER.md",
    "docs/SECURITY.md",
    "docs/SEGMENTS.md",
    "docs/SPEC.md",
    "docs/examples/antigravity/config-fragment.json",
    "docs/examples/antigravity/hooks-fragment.json",
    "docs/examples/antigravity/mcp-fragment.json",
    "docs/examples/antigravity/sidecar.json",
    "docs/legal/NOTICE.md",
    "docs/legal/THIRD_PARTY_NOTICES.txt",
    "docs/reports/DESKTOP-CHECK.md",
    "docs/reports/FOUR-AGENTS.md",
    "docs/reports/LAN.md",
    "docs/reports/MULTI-AGENT-ACCEPTANCE.md",
    "docs/reports/PERFORMANCE.md",
    "docs/reports/RECEIVER-TESTS.md",
    "docs/reports/TESTS.md",
    "docs/reports/performance.json",
    "docs/快速上手.md",
]
if options.agent_preview:
    label = "Agent-preview"
else:
    documents.append("README.md")
    label = tag or "snapshot"
if (root / "PROMPT.md").read_bytes() not in (binary / cli).read_bytes():
    parser.error("The binary does not contain the current Agent prompt")
assets = {name: binary / name for name in names}
assets.update({name: root / name for name in documents})
archive = dest / f"Pajama-Bridge-{label}-{platform}.zip"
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
            if name in names and ("." not in path.name or name.endswith(".exe"))
            else 0o100644
        ) << 16
        z.writestr(info, data, compress_type=zipfile.ZIP_DEFLATED, compresslevel=9)
with zipfile.ZipFile(archive) as z:
    if z.testzip() or sorted(z.namelist()) != sorted(assets):
        raise ValueError("Invalid archive contents")
    for name, path in assets.items():
        if z.read(name) != path.read_bytes():
            raise ValueError(f"Archive mismatch in {name}")
print(hashlib.sha256(archive.read_bytes()).hexdigest(), archive.name)
