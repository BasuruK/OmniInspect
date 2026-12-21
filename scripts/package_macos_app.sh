#!/usr/bin/env bash
# Builds OmniTracer.app (ad-hoc signed) and the unsigned .dmg that carries it.
#
#   scripts/package_macos_app.sh <version-tag> <omniview-binary> <out-dir>
#
# Output: <out-dir>/OmniTracer.app and <out-dir>/OmniTracer-macos-arm64-<tag>.dmg
# Run on macOS (uses sips, iconutil, codesign, hdiutil). Pure-Go build, no Oracle client.
set -euo pipefail

VERSION="${1:?version tag}"
BINARY="${2:?path to omniview binary}"
OUT="${3:?output directory}"
ARCH="${PKG_ARCH:-arm64}"   # asset-name label only; the binary decides the real architecture

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
BINARY="$(cd "$(dirname "$BINARY")" && pwd)/$(basename "$BINARY")"
mkdir -p "$OUT"
OUT="$(cd "$OUT" && pwd)"
WORK="$(mktemp -d)"
trap 'rm -rf "$WORK"' EXIT

# CFBundleShortVersionString wants dotted numbers: v1.2.3-beta -> 1.2.3, "dev" -> 0.0.0.
BUNDLE_VERSION="$(printf '%s' "${VERSION#v}" | sed -E 's/^([0-9]+(\.[0-9]+){0,2}).*/\1/')"
case "$BUNDLE_VERSION" in [0-9]*) ;; *) BUNDLE_VERSION="0.0.0" ;; esac

APP="$OUT/OmniTracer.app"
DMG="$OUT/OmniTracer-macos-$ARCH-$VERSION.dmg"
rm -rf "$APP" "$DMG"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"

# --- launcher (opens Terminal on the bundled omniview) ---
( cd "$ROOT" && CGO_ENABLED=0 go build -trimpath -o "$APP/Contents/MacOS/OmniTracer" ./packaging/macos/launcher )
cp "$BINARY" "$APP/Contents/MacOS/omniview"
chmod 755 "$APP/Contents/MacOS/OmniTracer" "$APP/Contents/MacOS/omniview"

# --- Info.plist ---
sed "s/@BUNDLE_VERSION@/$BUNDLE_VERSION/g" "$ROOT/packaging/macos/Info.plist.in" > "$APP/Contents/Info.plist"
plutil -lint "$APP/Contents/Info.plist"

# --- icon: resources/icon.png -> square -> AppIcon.icns ---
( cd "$ROOT" && go run ./packaging/macos/padicon resources/icon.png "$WORK/square.png" )
SET="$WORK/AppIcon.iconset"; mkdir -p "$SET"
for s in 16 32 128 256 512; do
  sips -z $s $s "$WORK/square.png" --out "$SET/icon_${s}x${s}.png" >/dev/null
  sips -z $((s*2)) $((s*2)) "$WORK/square.png" --out "$SET/icon_${s}x${s}@2x.png" >/dev/null
done
iconutil -c icns "$SET" -o "$APP/Contents/Resources/AppIcon.icns"

# --- ad-hoc bundle signature (a bundle with none has an INVALID signature) ---
codesign -s - --force "$APP"
codesign --verify --strict --verbose=2 "$APP"

# --- disk image: the app + an Applications shortcut ---
STAGE="$WORK/stage"; mkdir -p "$STAGE"
cp -R "$APP" "$STAGE/"
ln -s /Applications "$STAGE/Applications"
hdiutil create -volname OmniTracer -srcfolder "$STAGE" -ov -format UDZO "$DMG" >/dev/null
echo "built $APP"
echo "built $DMG"
