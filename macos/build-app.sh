#!/usr/bin/env bash
# Builds NetMode.app (macOS 13+) with a universal Go core binary and,
# optionally, packages NetMode-macOS.dmg.
#
# Usage (on macOS with Xcode command line tools):
#   macos/build-app.sh            # builds macos/dist/NetMode.app
#   macos/build-app.sh --dmg      # also builds macos/dist/NetMode-macOS.dmg
#
# The app is ad-hoc signed ("-"), not signed with an Apple Developer ID and
# not notarized. On first launch, right-click -> Open, or run once:
#   xattr -cr /Applications/NetMode.app
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DIST="$ROOT/macos/dist"
BUILD="$DIST/build"
APP="$DIST/NetMode.app"
MAKE_DMG=0
if [ "${1:-}" = "--dmg" ]; then
  MAKE_DMG=1
fi

rm -rf "$APP" "$BUILD"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources" "$BUILD"

echo "==> Building Go core for darwin/arm64 and darwin/amd64"
(
  cd "$ROOT/core"
  CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags "-s -w" -o "$BUILD/netmode-core-arm64" ./cmd/netmode
  CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o "$BUILD/netmode-core-amd64" ./cmd/netmode
)
lipo -create "$BUILD/netmode-core-arm64" "$BUILD/netmode-core-amd64" -output "$APP/Contents/MacOS/netmode-core"
chmod +x "$APP/Contents/MacOS/netmode-core"

echo "==> Compiling SwiftUI app (universal)"
for ARCH in arm64 x86_64; do
  swiftc -O -parse-as-library \
    -target "${ARCH}-apple-macos13.0" \
    -framework SwiftUI -framework AppKit -framework Combine \
    -o "$BUILD/NetMode-${ARCH}" \
    "$ROOT"/macos/Sources/*.swift
done
lipo -create "$BUILD/NetMode-arm64" "$BUILD/NetMode-x86_64" -output "$APP/Contents/MacOS/NetMode"
chmod +x "$APP/Contents/MacOS/NetMode"

echo "==> Info.plist"
cp "$ROOT/macos/Info.plist" "$APP/Contents/Info.plist"

echo "==> Brand assets"
for ASSET in welcome-illustration.png logo-mark.png; do
  if [ -f "$ROOT/docs/assets/$ASSET" ]; then
    cp "$ROOT/docs/assets/$ASSET" "$APP/Contents/Resources/$ASSET"
  else
    echo "warning: missing docs/assets/$ASSET" >&2
  fi
done

echo "==> App icon"
ICON_SRC="$ROOT/docs/assets/icon-256.png"
if [ -f "$ICON_SRC" ]; then
  ICONSET="$BUILD/AppIcon.iconset"
  mkdir -p "$ICONSET"
  for SIZE in 16 32 128 256; do
    DOUBLE=$((SIZE * 2))
    sips -z "$SIZE" "$SIZE" "$ICON_SRC" --out "$ICONSET/icon_${SIZE}x${SIZE}.png" >/dev/null
    sips -z "$DOUBLE" "$DOUBLE" "$ICON_SRC" --out "$ICONSET/icon_${SIZE}x${SIZE}@2x.png" >/dev/null
  done
  sips -z 512 512 "$ICON_SRC" --out "$ICONSET/icon_512x512.png" >/dev/null
  iconutil -c icns "$ICONSET" -o "$APP/Contents/Resources/AppIcon.icns"
fi

echo "==> Ad-hoc code signature"
codesign --force --deep --sign - "$APP" >/dev/null 2>&1 || echo "codesign skipped (not available)"

if [ "$MAKE_DMG" = "1" ]; then
  echo "==> Packaging NetMode-macOS.dmg"
  hdiutil create -volname "NetMode" -srcfolder "$APP" -ov -format UDZO "$DIST/NetMode-macOS.dmg"
fi

echo "Built $APP"
