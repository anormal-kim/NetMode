# NetMode

[![Build](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml/badge.svg)](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)

**A mode-selectable network utility** — one shared Go core (standard library plus the Apache-2.0 gVisor netstack for the full-device TUN tunnel) with native **Windows** (C# / .NET 8 WPF), **Android** (Kotlin `VpnService`) and **Linux** (GTK 3 desktop app in `.deb` packages) front ends: DNS-over-HTTPS, TLS ClientHello (SNI) splitting, ECH advertisement checks, ad/tracker blocking and a full-device TUN tunnel.

**Website:** [https://netmode.dpdns.org](https://netmode.dpdns.org) — source in [`docs/`](docs/) (static HTML/CSS/JS, no trackers).

**License:** [MIT](LICENSE) · **Third-party notices:** [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) · **Version history:** [`CHANGELOG.md`](CHANGELOG.md)

## Current version

`main` is at **v0.6.1** (Android `versionCode 17`, `versionName 0.6.1`; Windows, Linux and Go core `0.6.1`), and the latest published release is [v0.6.0](https://github.com/anormal-kim/NetMode/releases/tag/v0.6.0) — v0.6.1 is not published yet. See [Releases](https://github.com/anormal-kim/NetMode/releases) for downloads and checksums. Full history: [`CHANGELOG.md`](CHANGELOG.md).

### What changed in v0.6.1

- **Honest protection self-check while disconnected** — when the VPN/tunnel is not active, encrypted DNS, SNI protection, ad/tracker blocking and tunnel scope all report FAIL and the score is `0 / 100` instead of a misleading `50 / 100` (Android, Windows and Linux in parity).
- **Android dark-mode dialogs/popups** — the protection check dialog, the ECH mode selector, and the battery, breach, bypass and update prompts now use themed cards matching the app's light/dark palette instead of bright white system dialogs/popups.
- **Email breach check dialog** — removed the duplicated daily-alert description, themed the daily alert switch to match the menu switches, and corrected the privacy note to say that only the SHA-256 hash is sent while the display email is stored on this device only when registered for daily alerts (`THIRD_PARTY_NOTICES.md` updated too).
- **NetSend wording** — the `THIS DEVICE` card shows a network-address hint instead of the bare word "Device", the Bluetooth status no longer repeats "Nearby Bluetooth", and the Direct IP examples use `192.168.0.10` instead of a personal WireGuard address.
- **Number formatting** — blocklist domain counts in Advanced options use thousands separators (`200,121 domains`), across platforms.

### What changed in v0.6.0

- **NetSend tab (`홈` — `NetSend` — `메뉴`)** on Windows, Android and Linux — send a file, or a short text/link (up to 64 KiB), to a nearby device.
- **Discovery** — LAN UDP beacon (port 53318), a **Direct IP** box (works across WireGuard VPN such as `10.8.0.2` ↔ `10.8.0.3`), and Android **Nearby Bluetooth** (BLE advertising + scanning with a dedicated NetSend UUID; permissions are requested only when the tab opens or Scan is tapped).
- **Security by default** — ephemeral X25519 ECDH → an identical 6-digit SAS PIN on both screens + AES-256-GCM session key; the receiver must tap **수락** before any file bytes or text are sent or written; 60-second timeout; strict path traversal checks, duplicate naming (`file (1).ext`) and streaming SHA-256 verification.
- **Text / link quick-send** — `글자 · 링크` mode with one-tap Copy and an Open-link button only for valid `http://`/`https://` URLs (never auto-opened).
- **Daily email breach watch (#13)** — a `자동 알림` switch in the Email breach check section: `[등록]` saves the email (hash-only over the network), checks at most once every 24 h via LeakCheck, and alerts only when the number of breaches increases. Once registered, the email row is replaced by the address and a red `[해제]` button.
- New `netmode --netsend-daemon` local service and core tests covering PIN, accept/reject/timeout, tamper detection, path safety, duplicates, truncation and breach-watch rules.

### What changed in v0.5.9

- **Linux desktop hotfix** — fixed the `netmode-gui` startup crash and Korean/Japanese tofu labels (PangoCairo + `fonts-noto-cjk`).

### What changed in v0.5.8

- **Plain `http://` works through the proxy** — non-CONNECT proxy requests are forwarded through the same DoH resolver, dialer, socket protector and ad-block filter (hop-by-hop/`Proxy-*` headers stripped; loopback targets refused with 403 to prevent proxy loops).
- **Android widget toggle hardened** — `WIDGET_TOGGLE` moved out of the exported widget provider (`APPWIDGET_UPDATE` only) into a non-exported receiver reached by an explicit immutable `PendingIntent`.
- **Proxy-mode DoH uses RFC 8484 wire format** (`application/dns-message`) for Cloudflare, Google and Quad9 alike, so real-time DNS switching competes fairly and ECH checks work on every provider; CNAME cloaking inspection and ad blocking are unchanged.
- **Windows auto-update verifies SHA-256** of the downloaded installer (GitHub asset `digest`, release-body fallback) before running it; missing checksum, mismatch or download failure deletes the file and opens the release page with a localized message.
- **Built-in Korean ad-host supplement** — `adfit.kakao.com`, `siape.veta.naver.com`, `ads-partners.coupang.com` under the Ads category, preserved across list refreshes; `naver.com`, `kakao.com`, `coupang.com` and normal subdomains are never blocked.
- **Randomized SNI split jitter reduced** from 0–2 ms to 0–249 µs (cut positions and chunk counts stay randomized).
- README slimmed; version history moved to [`CHANGELOG.md`](CHANGELOG.md).

## Platforms

| Platform | App | Package |
| --- | --- | --- |
| Windows 10/11 (x64) | WPF app (`windows-wpf/`) + `netmode-core.exe` | `NetMode-Setup.exe` (Inno Setup 6, bundles `wintun.dll` 0.14.1) |
| Android 10+ | Kotlin app (`android/`) over `gomobile bind` | `NetMode.apk` (release-signed, APK Signature Scheme v2, same key since v0.4.1) |
| Linux (amd64 / arm64) | GTK 3 app `netmode-gui` + CLI (`linux/`) | `netmode_<version>_<arch>.deb` |

All platforms report the same version, share the same Go core (`core/`) and offer English / Korean / Japanese UI strings.

## Modes

| Mode | What it does |
| --- | --- |
| `doh` | Resolves every hostname through DoH (RFC 8484 wire format) and dials the resolved IP directly; the system resolver is never used |
| `split` | Splits the TLS ClientHello across TCP segments (default 2, cut inside the SNI host name); optional randomized layout (cut points, 2–4 chunks, sub-millisecond jitter) |
| `ech` | Checks HTTPS/SVCB records for ECH advertisement and connects with standard TLS (reports the advertisement; no encrypted ECH handshake) |

The full-device **TUN tunnel** (`core/tunnel`, gVisor netstack) is the default on Android and an option on Windows (Wintun, Administrator) and Linux (`/dev/net/tun`, root or `CAP_NET_ADMIN`). Without it, NetMode runs a loopback-only HTTP/HTTPS proxy on `127.0.0.1:8080` and (on Windows) manages the per-user system proxy with a crash-recovery backup. In the tunnel, DNS (port 53) is answered by the cached DoH resolver, TCP is re-dialed through the selected mode, and non-53 UDP is relayed through protected sockets.

## Features at a glance

- **Real-time DNS switching (`AutoDNS`)** — races Cloudflare, Google and Quad9 wire-format DoH endpoints and uses the fastest responder, with failover, periodic re-racing and a live resolver readout.
- **Ad & tracker blocking** — embedded ShadowWhisperer BlockLists snapshot (Unlicense; 200,118 domains + 3 built-in Korean ad hosts = 200,121) with `Ads` / `Tracking` / `Malware & Scam` category switches, **Allowed sites** allowlist, **My Blocklist** custom denylist, deep **CNAME cloaking inspection**, in-memory **Recent blocks** log (last 100) with one-tap Allow, and validated blocklist updates (offline-safe).
- **Live stats** — in-memory counters and mini graphs (DNS queries, blocked ads, allowlist exceptions, DoH RTT samples); no visited domain or traffic log is ever written to disk.
- **Protection self-check** — one-tap 0–100 check of encrypted DNS, SNI protection, the local ad-block probe and the honest tunnel/proxy scope.
- **Email breach check** — hashes an email address locally with SHA-256 and looks up only the hash via the LeakCheck Public API (plaintext never sent in lookup requests; clickable *Powered by LeakCheck* link). Optional **daily automatic alert** checks at most once every 24 h and alerts only when the breach count increases.
- **NetSend** — encrypted local file and text/link transfer between nearby devices: LAN discovery, Direct IP (WireGuard VPN ready), Android Nearby Bluetooth, identical 6-digit SAS PIN on both screens with Accept/Reject before anything is transferred, X25519 + AES-256-GCM, path-safe saving to `Downloads/NetSend/`.
- **No accounts, no logs, no telemetry**; zero GPL/AGPL/LGPL/NC dependencies.

## Security notes

- The local proxy has no authentication, so it binds **`127.0.0.1` only**. Plain `http://` forwarding refuses loopback/unspecified targets (including the proxy itself).
- The Windows auto-updater only accepts HTTPS URLs under `https://github.com/anormal-kim/NetMode/` and only runs `NetMode-Setup.exe` after its SHA-256 matches the checksum published with the release.
- NetMode is **not a remote VPN**: it does not change your public IP address; the tunnel terminates locally on the device.
- The `ech` mode reports ECH advertisement only (standard TLS is used for the actual connection).
- `NetMode-Setup.exe` is unsigned, so SmartScreen may warn; verify the published SHA-256 after download (Windows release notes include `Get-FileHash` commands).
- Full-device TUN runtime verification on physical hardware (Android phone, Windows with `wintun.dll`, Linux kernel TUN) has been exercised on Ubuntu WSL and an Android test device; report anything unexpected on the issue tracker.

## Building locally

Requires **Go 1.26+** (plus the Apache-2.0 gVisor netstack for `core/tunnel`). See [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md).

### Go core (any OS)

```bash
cd core
gofmt -l .
go vet ./...
go test ./... -count=1

# Windows proxy engine (amd64, GUI subsystem)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H=windowsgui" \
  -o dist/netmode-core.exe ./cmd/netmode
```

### Windows WPF app and installer

```powershell
dotnet publish windows-wpf\NetMode.Wpf.csproj -c Release -r win-x64 --self-contained true `
  -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true -o windows-wpf\publish
copy core\dist\netmode-core.exe windows-wpf\publish\netmode-core.exe
iscc installer\NetMode.iss /DAppVersion=0.6.1
# Output: installer\dist\NetMode-Setup.exe
```

### Android app

Requires JDK 17, Go 1.26+, Android SDK platform 35 + build-tools 35.0.0 + NDK r27 and `gomobile`:

```bash
cd android/bind && go test ./... -count=1 && cd ..
./scripts/build-core-aar.sh        # -> android/app/libs/netmode.aar
./gradlew assembleDebug            # debug-signed APK
./gradlew assembleRelease          # signed when ANDROID_KEYSTORE_PATH / _PASSWORD / _ALIAS / ANDROID_KEY_PASSWORD are set
```

Release signing reads the keystore only from environment variables / CI secrets; no keystore or password is stored in the repository. See [`android/README.md`](android/README.md).

### Linux `.deb` packages

```bash
cd linux && ./build-deb.sh          # netmode_0.6.1_amd64.deb and netmode_0.6.1_arm64.deb
```

See [`linux/README.md`](linux/README.md).

## Repository layout

```text
NetMode/
├── core/                     # Go module: shared engine (stdlib + gVisor netstack)
│   ├── proxy.go              # local HTTP/HTTPS proxy (CONNECT + plain HTTP forwarding)
│   ├── doh.go / doh_wire.go  # RFC 8484 wire-format DoH resolver, AutoDNS race, caches
│   ├── adblock.go / cname.go / blocklist_refresh.go  # ad/tracker blocking, CNAME inspection, list updates
│   ├── split.go / ech.go     # SNI split (deterministic + randomized) and ECH advertisement check
│   ├── breach.go / stats.go / update.go / dns_cache.go / protect.go
│   ├── tunnel/               # full-device TUN engine (Wintun / Linux TUN / VpnService fd)
│   └── cmd/netmode/          # CLI, loopback control endpoint, status JSON
├── windows-wpf/              # .NET 8 WPF desktop app (Services/: SystemProxy, UpdateService + UpdateIntegrity, Localization, ...)
├── android/                  # Kotlin app + gomobile binding (android/bind/) + scripts/build-core-aar.sh
├── linux/                    # build-deb.sh, GTK 3 netmode-gui, netmode-proxy helper, systemd/desktop files
├── installer/                # Inno Setup script (NetMode.iss) + icon
├── fastlane/metadata/android/en-US/  # F-Droid metadata and changelogs
├── docs/                     # static website (index.html, styles.css, app.js, assets)
├── CHANGELOG.md · THIRD_PARTY_NOTICES.md · LICENSE · README.md
```

CI: `.github/workflows/build.yml` (`core-tests-linux`, `windows-wpf-installer`) and `.github/workflows/android-build.yml` (`android-apk`); the Linux workflow still references legacy 0.4.3 artifact file names, so Linux packages are built with `linux/build-deb.sh`.

## Documentation

- [`CHANGELOG.md`](CHANGELOG.md) — every release from v0.1 to v0.6.1.
- [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) — third-party components, licenses and attribution.
- [`android/README.md`](android/README.md) — Android architecture, honest traffic scope and build details.
- [`linux/README.md`](linux/README.md) — Linux packaging, GTK GUI and tunnel setup.
- [`docs/`](docs/) — the official website source.
