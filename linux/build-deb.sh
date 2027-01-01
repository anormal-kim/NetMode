#!/usr/bin/env bash
# Builds NetMode Debian/Ubuntu .deb packages (amd64 and arm64) from the Go core,
# the native GTK 3 desktop GUI and the GNOME proxy helper.
#
# Usage:
#   linux/build-deb.sh             # builds both netmode_<version>_amd64.deb and arm64
#   linux/build-deb.sh amd64       # builds only one architecture
#
# Requirements: Go, dpkg-deb, gzip. No network access is needed.
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd)"
VERSION="${NETMODE_VERSION:-0.6.0}"
DIST="$ROOT/linux/dist"
WORK="$DIST/work"

ARCHES=("amd64" "arm64")
if [ "$#" -gt 0 ]; then
  ARCHES=("$@")
fi

go_arch() {
  case "$1" in
    amd64) echo "amd64" ;;
    arm64) echo "arm64" ;;
    *) echo "unsupported arch: $1" >&2; exit 2 ;;
  esac
}

mkdir -p "$DIST"

if command -v python3 >/dev/null 2>&1; then
  echo "==> Syntax-checking the GTK 3 desktop app"
  python3 - <<'PY' "$ROOT/linux/netmode-gui"
import sys

path = sys.argv[1]
with open(path, "r", encoding="utf-8") as handle:
    compile(handle.read(), path, "exec")
PY
fi

for ARCH in "${ARCHES[@]}"; do
  GOARCH="$(go_arch "$ARCH")"
  PKG="$WORK/netmode_${VERSION}_${ARCH}"
  echo "==> Building netmode ${VERSION} for ${ARCH}"
  rm -rf "$PKG"
  mkdir -p "$PKG/DEBIAN" \
           "$PKG/usr/local/bin" \
           "$PKG/usr/lib/systemd/user" \
           "$PKG/usr/share/applications" \
           "$PKG/usr/share/netmode/assets" \
           "$PKG/usr/share/icons/hicolor/256x256/apps" \
           "$PKG/usr/share/doc/netmode"

  (
    cd "$ROOT/core"
    CGO_ENABLED=0 GOOS=linux GOARCH="$GOARCH" go build -trimpath -ldflags "-s -w" \
      -o "$PKG/usr/local/bin/netmode" ./cmd/netmode
  )
  chmod 0755 "$PKG/usr/local/bin/netmode"

  install -m 0755 "$ROOT/linux/netmode-gui" "$PKG/usr/local/bin/netmode-gui"
  install -m 0755 "$ROOT/linux/netmode-proxy" "$PKG/usr/local/bin/netmode-proxy"
  install -m 0644 "$ROOT/linux/netmode.service" "$PKG/usr/lib/systemd/user/netmode.service"
  install -m 0644 "$ROOT/linux/netmode.desktop" "$PKG/usr/share/applications/netmode.desktop"
  install -m 0644 "$ROOT/docs/assets/icon-256.png" "$PKG/usr/share/icons/hicolor/256x256/apps/netmode.png"
  install -m 0644 "$ROOT/docs/assets/welcome-illustration.png" "$PKG/usr/share/netmode/assets/welcome-illustration.png"
  install -m 0644 "$ROOT/docs/assets/logo-mark.png" "$PKG/usr/share/netmode/assets/logo-mark.png"
  install -m 0644 "$ROOT/docs/assets/icon-256.png" "$PKG/usr/share/netmode/assets/icon-256.png"
  install -m 0644 "$ROOT/linux/README.md" "$PKG/usr/share/doc/netmode/README.md"

  SIZE_KB="$(du -sk "$PKG" | awk '{print $1}')"
  cat > "$PKG/DEBIAN/control" <<EOF
Package: netmode
Version: ${VERSION}
Section: net
Priority: optional
Architecture: ${ARCH}
Maintainer: anormal-kim <https://github.com/anormal-kim/NetMode>
Installed-Size: ${SIZE_KB}
Depends: libc6
Recommends: python3, python3-gi, python3-gi-cairo, gir1.2-gtk-3.0, gir1.2-pangocairo-1.0, python3-cairo, iproute2, fonts-noto-cjk
Homepage: https://github.com/anormal-kim/NetMode
Description: Local DNS-over-HTTPS, TLS privacy proxy and full-device tunnel
 NetMode runs a loopback-only HTTP CONNECT proxy on 127.0.0.1:8080 and can
 also route all device traffic through a full-device TUN tunnel (--tunnel,
 needs root or CAP_NET_ADMIN) with three modes: doh (DNS-over-HTTPS), split
 (SNI ClientHello splitting) and ech (HTTPS/SVCB ECH advertisement check).
 This package installs the netmode CLI, the native GTK 3 desktop app
 (netmode-gui), a systemd user service template (netmode.service), a GNOME
 proxy toggle helper (netmode-proxy), a desktop entry and icons.
EOF
  chmod 0644 "$PKG/DEBIAN/control"

  OUT="$DIST/netmode_${VERSION}_${ARCH}.deb"
  dpkg-deb --build --root-owner-group "$PKG" "$OUT" >/dev/null
  echo "Built $OUT ($(stat -c%s "$OUT" 2>/dev/null || stat -f%z "$OUT") bytes)"
done

echo "Done. Packages in $DIST"
