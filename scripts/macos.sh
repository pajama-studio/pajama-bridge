#!/bin/sh
# Usage: scripts/macos.sh arm64|amd64 path/to/bridge output-folder
set -eu
arch=arm64
if test "$1" = amd64; then arch=x86_64; fi
app="$3/Pajama Bridge.app"
tmp=$(mktemp -d)
trap 'python3 -c "import shutil,sys;shutil.rmtree(sys.argv[1])" "$tmp"' EXIT
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp desktop/macos/Info.plist "$app/Contents/"
cp "$2" "$app/Contents/MacOS/bridge"
target=aarch64-apple-darwin
if test "$arch" = x86_64; then target=x86_64-apple-darwin; fi
rustc --edition 2024 --target "$target" --remap-path-prefix="$HOME=/build" -C opt-level=z -C panic=abort --crate-type staticlib desktop/panel.rs -o "$tmp/panel.a"
compile(){
 xcrun clang -arch "$1" -Os -Werror -fobjc-arc -mmacosx-version-min=13.0 -framework Cocoa -framework UserNotifications desktop/macos/App.m "$tmp/panel.a" -Wl,-dead_strip -o "$2"
}
compile "$arch" "$app/Contents/MacOS/PajamaBridge"
xcrun strip -x "$app/Contents/MacOS/PajamaBridge"
mkdir -p "$tmp/Bridge.iconset"
sips -c 1040 1040 desktop/assets/Pajama-Bridge-v2.png --out "$tmp/icon.png" >/dev/null
sips -Z 66 "$tmp/icon.png" --out "$app/Contents/Resources/Menu.png" >/dev/null
for s in 16 32 64 128 256 512; do
 sips -Z "$s" "$tmp/icon.png" --out "$tmp/Bridge.iconset/icon_${s}x${s}.png" >/dev/null
 sips -Z "$((2*s))" "$tmp/icon.png" --out "$tmp/Bridge.iconset/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil --convert icns "$tmp/Bridge.iconset" --output "$app/Contents/Resources/Bridge.icns"
codesign --force -s - --timestamp=none "$app/Contents/MacOS/bridge"
codesign --force -s - --timestamp=none "$app"
codesign --verify --deep --strict "$app"
