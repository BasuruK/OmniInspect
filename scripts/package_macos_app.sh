#!/usr/bin/env bash
# Assembles OmniTracer.app (ad-hoc signed) and the unsigned .dmg that carries it.
#
#   scripts/package_macos_app.sh <tag> <omniview> <instantclient_dir> <libodpi.dylib> <out-dir>
#
# The bundle keeps the exact layout the binary already resolves its libraries by
# (rpaths @executable_path, .../third_party/odpi/lib, .../instantclient_23_7), just
# rooted at Contents/MacOS, so no rpath or install name of the binary changes:
#
#   Contents/MacOS/OmniTracer                       launcher (shell script)
#   Contents/MacOS/omniview                         the program
#   Contents/MacOS/third_party/odpi/lib/libodpi.dylib
#   Contents/MacOS/instantclient_23_7/*.dylib*      Oracle client, symlinks kept
#
# AppIcon.icns is committed; it was made from resources/icon.png (padded to a square,
# sips for the sizes, iconutil for the .icns).
set -euo pipefail

TAG="${1:?tag}"; BIN="${2:?omniview binary}"; IC="${3:?instantclient dir}"; ODPI="${4:?libodpi.dylib}"; OUT="${5:?out dir}"
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
mkdir -p "$OUT"; OUT="$(cd "$OUT" && pwd)"
APP="$OUT/OmniTracer.app"; DMG="$OUT/OmniTracer-macos-arm64-$TAG.dmg"
MACOS="$APP/Contents/MacOS"
rm -rf "$APP" "$DMG"; mkdir -p "$MACOS/third_party/odpi/lib" "$MACOS/instantclient_23_7" "$APP/Contents/Resources"

cp "$BIN" "$MACOS/omniview"
cp "$ODPI" "$MACOS/third_party/odpi/lib/libodpi.dylib"
# Oracle client: real files and the versioned-name symlinks (cp -a); the SDK is build-only.
cp -a "$IC"/*.dylib* "$MACOS/instantclient_23_7/"
# libodpi references the client by @rpath; point it at the bundled copy (same fix the tarball had).
for n in libclntsh.dylib libclntsh.dylib.23.1; do
  install_name_tool -change "@rpath/$n" "@executable_path/instantclient_23_7/$n" "$MACOS/third_party/odpi/lib/libodpi.dylib" 2>/dev/null || true
done

# Launcher: a script, not a compiled program. It is one line, needs no toolchain in CI,
# and Terminal is opened through LaunchServices (`open`), which needs no Automation prompt.
cat > "$MACOS/OmniTracer" <<'LAUNCH'
#!/bin/sh
exec /usr/bin/open -a Terminal "$(dirname "$0")/omniview"
LAUNCH
chmod 755 "$MACOS/OmniTracer" "$MACOS/omniview"

# CFBundleShortVersionString wants dotted numbers: v1.2.3-beta -> 1.2.3, "dev" -> 0.0.0.
V="$(printf '%s' "${TAG#v}" | sed -E 's/^([0-9]+(\.[0-9]+){0,2}).*/\1/')"; case "$V" in [0-9]*) ;; *) V=0.0.0 ;; esac
sed "s/@BUNDLE_VERSION@/$V/g" "$ROOT/packaging/macos/Info.plist.in" > "$APP/Contents/Info.plist"
plutil -lint "$APP/Contents/Info.plist"
cp "$ROOT/packaging/macos/AppIcon.icns" "$APP/Contents/Resources/AppIcon.icns"

# Report each nested library's signature. Oracle's own signature is kept when it is
# still valid; only a library whose signature is broken (e.g. by install_name_tool) is
# re-signed ad hoc, since arm64 refuses to load an invalid one.
while IFS= read -r lib; do
  if codesign --verify "$lib" 2>/dev/null; then
    echo "signature ok:    ${lib#$APP/} ($(codesign -dv "$lib" 2>&1 | grep -m1 '^Authority=' || echo 'ad hoc / no authority'))"
  else
    echo "re-signing ad hoc: ${lib#$APP/}"; codesign -s - --force "$lib"
  fi
done < <(find "$MACOS/third_party" "$MACOS/instantclient_23_7" -type f -name '*.dylib*')

# Ad-hoc bundle signature: a bundle with none has an INVALID signature, not "unsigned".
codesign -s - --force "$APP"
codesign --verify --strict --verbose=2 "$APP"

STAGE="$(mktemp -d)"; trap 'rm -rf "$STAGE"' EXIT
cp -a "$APP" "$STAGE/"; ln -s /Applications "$STAGE/Applications"
hdiutil create -volname OmniTracer -srcfolder "$STAGE" -ov -format UDZO "$DMG" >/dev/null
echo "built $APP"; echo "built $DMG"
