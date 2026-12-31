# NetMode for macOS

A native SwiftUI macOS app (macOS 13 Ventura or newer) that bundles the same
Go proxy engine in `core/` used on Windows, Android and Linux. It speaks the
same three modes — `doh`, `split`, `ech` — and keeps the same defaults:

- Default mode: `doh` (DNS-over-HTTPS)
- Default DoH endpoint: `https://cloudflare-dns.com/dns-query`
- Default local proxy: `127.0.0.1:8080`
- Default SNI split: 2 pieces, 1 ms delay

## What it does

- **Connect / Disconnect** starts and stops the bundled `netmode-core` proxy on
  `127.0.0.1:<port>`.
- **System proxy**: while connected, NetMode sets the macOS HTTP and HTTPS
  proxies on every enabled network service with `networksetup`
  (`-setwebproxy`, `-setsecurewebproxy`, then `-setwebproxystate on` and
  `-setsecurewebproxystate on`). Before changing anything it saves the original
  settings to `~/Library/Application Support/NetMode/proxy-backup.json`.
  Disconnecting, quitting cleanly, or the next launch after a crash restores
  the original proxy settings from that backup file and deletes it.
- **Menu bar**: a shield icon lives in the menu bar with Connect / Disconnect,
  a mode submenu and Quit (which restores the proxy first).
- **Theme**: Light (classic sky blue, default), Dark (sky-night navy-slate with
  a soft mint accent) and System (follows macOS appearance).
- **Updates**: a silent launch-time check ~1.5 s after opening (toggle
  `Auto-check updates on launch`, default on). It only prompts when a newer
  GitHub release exists, offering **Update now** (opens the allowlisted release
  page) or **Later**. Manual **Check for updates** lives in the menu.
- **Advanced options** in the menu are collapsed by default and hold the DoH
  server URL, SNI split pieces, split delay, local port, system proxy toggle
  and the scope note.
- **No logs, no telemetry.** Settings live in
  `~/Library/Application Support/NetMode/config.json`.

### Honest scope

Like the Windows build, macOS system proxy settings cover browsers and apps
that honour the system HTTP/HTTPS proxy (Safari, WebKit, most CLI tools that
read the system proxy, many Cocoa apps). Apps that ignore the system proxy
(games, raw-socket tools, QUIC-only clients) connect directly.

## Building

Requirements on macOS: Xcode Command Line Tools (`swiftc`, `sips`, `iconutil`,
`lipo`, `codesign`) and Go 1.23+ (the app builds the core for both
`darwin/arm64` and `darwin/amd64`).

```bash
./macos/build-app.sh          # -> macos/dist/NetMode.app
./macos/build-app.sh --dmg    # -> macos/dist/NetMode-macOS.dmg
```

Output layout inside `NetMode.app/Contents/MacOS/`:

- `NetMode` — universal SwiftUI app binary
- `netmode-core` — universal Go proxy engine

## Ad-hoc signing — first launch

No paid Apple Developer ID ($99/year) is used, so the app is **ad-hoc signed
only** and is not notarized. macOS Gatekeeper will warn the first time:

1. Right-click `NetMode.app` → **Open** → **Open** again, or
2. Run once in Terminal:

   ```bash
   xattr -cr /Applications/NetMode.app
   ```

After that it opens normally. No keystore, certificate or password is stored in
this repository.

## Uninstall

```bash
# Quit NetMode from the menu bar first so the system proxy is restored.
rm -rf /Applications/NetMode.app
rm -rf "$HOME/Library/Application Support/NetMode"
```

If NetMode was force-quit while connected, delete the leftover proxy settings
by running the app once (it restores them from `proxy-backup.json` on launch)
or by turning the HTTP/HTTPS proxies off in System Settings → Network.
