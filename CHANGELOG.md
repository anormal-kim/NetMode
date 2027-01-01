# Changelog

All notable changes to NetMode are recorded here. Version numbers follow the
shared Go core (`core.Version`), the Windows WPF app/installer, the Linux
`.deb` packages and the Android `versionName` (Android also has a monotonic
`versionCode`). Release notes for every published version are also on the
[GitHub Releases](https://github.com/anormal-kim/NetMode/releases) page.

## [0.6.1] — 2027-01-01

Real-device QA patch. Android `versionCode 17`, `versionName 0.6.1`; Windows,
Linux and Go core `0.6.1`. Zero new third-party dependencies.

### Fixed
- **Protection self-check misreporting while disconnected (Android, Windows,
  Linux)** — when the VPN/tunnel was not active, SNI protection and ad/tracker
  blocking still showed PASS (`50 / 100`). While disconnected every check now
  reports FAIL with a clear "not connected" detail and the score is `0 / 100`,
  and the Android dialog shows a disconnected notice above the item list.
- **Android dark-mode white dialogs/popups** — the protection check
  `AlertDialog` and the ECH mode `PopupMenu` (plus the battery, breach, bypass
  and update `AlertDialog`s) were bright white in dark mode. They are now
  themed cards built from the day/night color resources with readable
  contrast.
- **Email breach check duplicate text (Android, Windows)** — the daily alert
  description rendered twice under `매일 자동 알림`. It now renders once and
  the status line is used only for actual watch status (or the register hint
  when the switch is turned on before registering).
- **Outdated LeakCheck storage wording** — the privacy note now says only the
  SHA-256 hash is sent to LeakCheck, and that registering the daily alert
  saves the display email on this device only (`breachwatch.json`). Updated on
  Android, Windows, Linux and in `THIRD_PARTY_NOTICES.md` (manual lookups still
  write neither the email nor its hash to disk or logs).
- **NetSend polish** — the `THIS DEVICE` card shows a network-address hint
  instead of the bare word "Device"; Bluetooth status no longer repeats
  "Nearby Bluetooth"; Direct IP examples use the generic LAN address
  `192.168.0.10` instead of a personal WireGuard address (Android, Windows,
  Linux).
- **Number formatting** — blocklist domain counts in Advanced options use
  thousands separators (`200121개 도메인` → `200,121개 도메인`), across
  platforms.
- **Themed daily-alert switch** — the Android email breach dialog switch now
  uses the same accent/muted colors as the Menu switches.

### Changed
- Bumped version to `0.6.1` (Android `versionCode 17`).

## [0.6.0] — 2027-01-01

NetSend local transfer + daily email breach watch. Android `versionCode 16`,
`versionName 0.6.0`; Windows, Linux and Go core `0.6.0`. Zero new third-party
dependencies (Go standard library only for the protocol and crypto).

### Added
- **NetSend tab (`홈` — `NetSend` — `메뉴`)** on Windows WPF, Android and Linux
  GTK 3. Send a file or a short text/link to a nearby device:
  - **LAN UDP discovery** beacon on port 53318 (device name, OS, TCP port,
    ephemeral instance ID, protocol version) plus a **Direct IP** box for
    other subnets / WireGuard VPN addresses such as `10.8.0.3`.
  - **Android Nearby Bluetooth** (`BLUETOOTH_SCAN` with `neverForLocation`,
    `BLUETOOTH_CONNECT`, `BLUETOOTH_ADVERTISE` on API 31+; legacy Bluetooth and
    location capped at API 30) advertises/scans a dedicated NetSend BLE UUID
    carrying the device's IPv4 + TCP port. Runtime permissions are requested
    only when the NetSend tab opens or Scan is tapped; Bluetooth off/denied/
    unsupported degrades gracefully.
  - **Mandatory 6-digit SAS PIN + Accept/Reject**: ephemeral X25519 ECDH, an
    identical 6-digit PIN (`XXX XXX`) on both screens, AES-256-GCM frames with
    directional nonces, receiver `[수락]`/`[거절]` before any file bytes or text
    leave the sender or touch disk, 60-second timeout, PIN-mismatch abort.
  - Streaming SHA-256 verification, path traversal rejection, safe duplicate
    names (`file (1).ext`), progress/speed and cancel; files saved to
    `Downloads/NetSend/`.
  - **Text / link quick-send** (`글자 · 링크`, UTF-8 up to 64 KiB) with Copy and
    an explicit Open-link button only for valid `http://`/`https://` URLs
    (never auto-opened).
- **Daily automatic email breach watch (#13)** on all three OSes, built on the
  existing LeakCheck Public API lookup: stores only the SHA-256 hash (plus the
  display email on the user's device), checks at most once every 24 hours,
  alerts only when the breach count increases, and adds a `자동 알림` switch in
  the Email breach check section. The email row is replaced in place by the
  registered email with a red **`[해제]`** button and **`[등록]`** saves it;
  Android uses AlarmManager + a local notification (no new Gradle deps),
  Windows/Linux use the local NetSend daemon timer plus an in-app banner and
  notification.
- `netmode --netsend-daemon` local loopback service exposing NetSend and
  breach-watch endpoints to the desktop apps.
- Core tests for the PIN handshake, accept/reject/timeout, tamper detection,
  path sanitization, duplicate names, truncated streams, discovery beacon
  codec/malformed packets, text accept/reject, URL safety and the breach watch
  schedule/alert rules.

### Changed
- Bottom navigation on all platforms is now **Home — NetSend — Menu**.
- Bumped version to `0.6.0` (Android `versionCode 16`).

## [0.5.9] — 2027-01-01

Linux desktop hotfix. Android `versionCode 15`, `versionName 0.5.9`; Windows,
Linux and Go core `0.5.9`. Zero new third-party dependencies.

### Fixed
- **Linux `netmode-gui` startup crash** — the menu called
  `self.localized_update_status()`, a method that does not exist, so `build_menu`
  raised `AttributeError: 'NetModeWindow' object has no attribute
  'localized_update_status'` and the app closed right after launch (v0.5.8).
  The update row now starts from `self.update_status` ("Not checked yet."),
  the same string the update check keeps up to date.
- **Linux Korean / Japanese text drawn as hex boxes** — the app only rendered
  CJK text when a Korean/Japanese font happened to be installed. The `.deb`
  now recommends `fonts-noto-cjk` (plus `gir1.2-pangocairo-1.0`), the GUI sets
  a CJK fallback font stack in its CSS, and the circular **Connect** button
  label is drawn with PangoCairo (a Pango layout) instead of Cairo's toy text
  API, which has no CJK font fallback. With `fonts-noto-cjk` installed the
  Korean/Japanese labels render instead of `d5AC`-style tofu boxes.

### Changed
- **Linux docs** — `linux/README.md` install hint, WSL note and version
  examples updated (`fonts-noto-cjk`, `gir1.2-pangocairo-1.0`, `0.5.9`).

## [0.5.8] — 2026-12-31

Android `versionCode 14`, `versionName 0.5.8`; Windows, Linux and Go core
`0.5.8`. Zero new third-party dependencies.

### Fixed
- **Plain `http://` through the proxy** — Windows, Linux and Android proxy mode
  forwarded plain HTTP requests to the local proxy, which answered `405 Method
  Not Allowed`. Absolute-form `http://` requests are now forwarded through the
  same DoH resolver, Happy Eyeballs dialer, socket protector and ad-block
  filter. Hop-by-hop and `Proxy-*` headers are stripped on both legs, `Upgrade`
  requests are refused with `501`, and loopback / unspecified targets
  (including the proxy itself) are refused with `403` before dialing to prevent
  proxy loops and exposure of local-only services.
- **Android widget VPN toggle security** — `WIDGET_TOGGLE` was accepted by
  the exported `NetModeWidgetProvider`, so any other app could broadcast it
  and toggle the VPN. `WIDGET_TOGGLE` is removed from the provider's intent
  filter (the provider stays `exported="true"` only for
  `android.appwidget.action.APPWIDGET_UPDATE`, which the launcher requires)
  and is handled by the new non-exported `NetModeWidgetToggleReceiver`,
  reached only through the widget's explicit, immutable `PendingIntent`.
- **Proxy-mode DoH format** — proxy mode sent `application/dns-json` GET
  queries; Google serves JSON on `/resolve` (not `/dns-query`) and Quad9's JSON
  service was retired, so only Cloudflare could win the AutoDNS race and ECH
  HTTPS lookups were degraded. Every query (`Query`, `LookupIP`, `Probe`,
  `Prewarm`, `ResetAndRace`, AutoDNS race) now uses the standard **RFC 8484
  wire format** (`POST`, `application/dns-message`) for Cloudflare, Google and
  Quad9 alike, with A/AAAA/CNAME/SVCB/HTTPS decoding so CNAME cloaking
  inspection, ad blocking and ECH checks keep working.
- **Windows auto-updater integrity** — `NetMode-Setup.exe` was downloaded and
  launched with only a size check. The updater now reads the expected SHA-256
  from the GitHub release asset `digest` (`sha256:<hex>`) with a release-body
  checksum-line fallback, refuses to download when no checksum is published,
  verifies the written file in constant time (`FixedTimeEquals`) before
  return, and deletes it on size failure, checksum mismatch or download
  error. Every failure shows a localized EN/KO/JA message and opens the
  release page instead of running the file.

### Added
- **Built-in Korean ad-host supplement** — `adfit.kakao.com`,
  `siape.veta.naver.com` and `ads-partners.coupang.com` were missing from the
  embedded ShadowWhisperer snapshot. They are merged in memory into every
  snapshot (bundled, cached and refreshed, and persisted on refresh) under the
  **Ads** category, so the Ads switch and allowlist still control them and a
  remote list refresh can never drop them. `naver.com`, `kakao.com`,
  `coupang.com` and their normal subdomains are never blocked.

### Changed
- **Randomized SNI split delay** — the randomized split still varies cut
  positions and chunk counts (2–4 chunks for the default split size), but the
  extra random timing jitter between chunks was cut from 0–2 ms to 0–249 µs,
  removing the ~3 ms added delay per connection while keeping the configured
  split delay (default 1 ms).
- **Docs** — README slimmed to the current state; version history moved to
  this `CHANGELOG.md`.

## [0.5.7] — 2026-12-30

Privacy and polish release across the shared Go core and the Windows, Android
and Linux builds.
- **Email breach check — Powered by LeakCheck** — new entry right above
  **Advanced options** on Android, Windows and Linux (`EmailBreachDialog.kt`,
  `EmailBreachWindow.cs`, `netmode-gui`). The email is trimmed, lower-cased and
  SHA-256 hashed on the device (`core/breach.go`); only the 64-character hex
  hash is sent to the LeakCheck Public API (`https://leakcheck.io/api/public?check=<hash>`).
  Plaintext is never sent, stored or logged; every dialog shows a clickable
  **Powered by LeakCheck** link. CLI `--breach-check <email>`, loopback
  `POST /breach-check` and Android `Mobile.checkEmailBreachJSON(email)`.
- **Ad-block category lock** — Ads / Tracking / Malware & Scam switches dim
  (opacity 0.45) and lock while the master **Ad & tracker blocking** switch is
  OFF; saved category states are preserved.
- **Android battery optimization prompt** — non-blocking **Later / Allow**
  prompt on launch, once per app session, skipped when already exempt.
- EN/KO/JA strings, Android `versionCode 13` / `versionName 0.5.7`, zero new
  third-party dependencies.
- Release: [v0.5.7](https://github.com/anormal-kim/NetMode/releases/tag/v0.5.7)
  — `NetMode.apk` (release-signed), `NetMode-Setup.exe`,
  `netmode_0.5.7_amd64.deb`, `netmode_0.5.7_arm64.deb`.

## [0.5.6] — 2026-12-29

Protection and visibility release.
- **Deep CNAME cloaking inspection** — the answer's CNAME chain is followed
  and the query is blocked when any CNAME target is on the blocklist or **My
  Blocklist**; allowed sites are never blocked through their chain.
- **Recent blocks** — last 100 blocked queries in an in-memory ring buffer
  with one-tap **Allow** applied live.
- **Ads / Tracking / Malware & Scam** category switches, **My Blocklist**
  custom denylist, **Check blocklist updates** (four ShadowWhisperer Unlicense
  raw files, validated, atomic save, offline fallback, 24 h Android background
  check, CLI `--refresh-blocklist`).
- **IPv6 `ENETUNREACH` fast-fail** — 45-second unreachable window, empty AAAA
  NOERROR, IPv4 untouched.
- **Crash recovery** on Windows and Linux (`session-marker.json` + `--recover`)
  and the **Android battery optimization exemption shortcut**.
- Android `versionCode 12` / `versionName 0.5.6`.
- Release: [v0.5.6](https://github.com/anormal-kim/NetMode/releases/tag/v0.5.6).

## [0.5.5] — 2026-12-28

Visibility and control release.
- **Live stats mini graph** — in-memory ring buffers (`core/stats.go`) for DNS
  queries, blocked ads, allowlist exceptions, 24 DoH round-trip samples and 24
  five-second blocked-ad buckets; drawn natively on Android Canvas, WPF
  `DrawingContext` and Linux GTK 3 Cairo. Memory only; no browsing history is
  saved.
- **Ad-block allowlist — Allowed sites** — apex/subdomain matching, applied
  live without reconnecting through `Mobile.setAdBlockAllowlist` and the
  authenticated loopback `X-NetMode-Token` control endpoint; CLI
  `--adblock-allow`.
- EN/KO/JA strings; Android `versionCode 11` / `versionName 0.5.5`.
- Release: [v0.5.5](https://github.com/anormal-kim/NetMode/releases/tag/v0.5.5).

## [0.5.4] — 2026-12-27

Protection and reliability release.
- **Protection self-check** in the Menu (Android, Windows, Linux) — four live
  checks worth 25 points each: encrypted DNS with winner and RTT, SNI
  protection (Split / ECH), local-only ad-block probe, and honest tunnel /
  proxy scope. Scored 0–100, EN/KO/JA.
- **Auto-reconnect on network changes** — Android `NetworkCallback` (INTERNET +
  NOT_VPN, 500 ms debounce), `ResetAndRace` DNS re-race, tunnel-core restart on
  a duplicate TUN descriptor; desktop interface watchers.
- WPF fixes (squished language-step `Continue` button, translated `home` /
  `menu` tabs), unified *"You can change this anytime in Menu."* hint, core
  `ResetAndRace` / `Probe` / `ProbeBlocklist` / `ProbeAdBlock`, CLI
  `--adblock-probe`.
- Android `versionCode 10` / `versionName 0.5.4`.
- Release: [v0.5.4](https://github.com/anormal-kim/NetMode/releases/tag/v0.5.4).

## [0.5.3] — 2026-12-27

- **Built-in Ad & tracker blocking** (default ON in Advanced options) — embedded
  ShadowWhisperer BlockLists snapshot (`Ads`, `Tracking`, `Malware`, `Scam`;
  200,118 domains, Unlicense), MIT matcher in `core/adblock.go`, `0.0.0.0` /
  `::` answers with TTL 60, live **Blocked: N** counter.
- **Three speed optimizations** — TUN MTU 16,384 with pooled buffers; 4 MB
  socket buffers + `TCP_NODELAY` + GC tuning; Happy Eyeballs with an 8 ms grace
  window (revisit ~2 µs, cold ~39 ms).
- **English / Korean / Japanese** on Android, Windows WPF and Linux GTK 3 with
  a two-step onboarding (language step after *Let's Go*), desktop Advanced
  options parity (Real-time DNS switching readout, Random split pattern, Ad &
  tracker blocking) and Linux GTK 3 responsive layout.
- Android `versionCode 9` / `versionName 0.5.3`.
- Release: [v0.5.3](https://github.com/anormal-kim/NetMode/releases/tag/v0.5.3).

## [0.5.2] — 2026-12-26

- **Android Bypass apps** — per-app split tunneling (searchable picker, no
  `QUERY_ALL_PACKAGES`, narrow `<queries>` filter only).
- **Real-time DNS switching (`AutoDNS`, default ON)** — races Cloudflare,
  Google and Quad9 directly from the device with failover, periodic re-racing
  and a live resolver URL + latency readout.
- **Randomized TLS split pattern (`RandomSplit`, default ON)**,
  **stale-while-revalidate** DNS cache and **DoH prewarm** on connect.
- F-Droid metadata (`fastlane/metadata/android/en-US/`, `android/FDROID.md`).
- Android `versionCode 8` / `versionName 0.5.2`.
- Release: [v0.5.2](https://github.com/anormal-kim/NetMode/releases/tag/v0.5.2).

## [0.5.1] — 2026-12-25

- Android/Linux TUN `Stop()` hang fixed (`SetNonblock` / `O_NONBLOCK`).
- Android Private DNS probes (DoT TCP/853, DoQ UDP/853) to the virtual DNS
  address `10.0.0.2` are rejected immediately so Private DNS falls back to
  port 53 / cached DoH.
- DoH bootstrap IP fallback, Android `BestEffortProtect`, background
  persistence (`START_STICKY`, `stopWithTask="false"`, persistent
  notification), in-menu tunnel diagnostics.
- Windows bundles the official signed `wintun.dll` 0.14.1; in-app
  **Administrator Permission** dialog on Windows and Linux.
- Android `versionCode 7` / `versionName 0.5.1`.
- Release: [v0.5.1](https://github.com/anormal-kim/NetMode/releases/tag/v0.5.1).

## [0.5.0] — 2026-12-24

- **Full-device TUN tunnel** on Windows (Wintun), Android (`VpnService`
  `0.0.0.0/0` + `::/0`) and Linux (`/dev/net/tun`) built on one shared Go
  engine (`core/tunnel`, gVisor netstack, Apache-2.0): DNS answered through
  cached DoH (`10.0.0.2`), TCP re-dialed through the selected mode, other UDP
  relayed through protected sockets. Memory-only counters.
- `THIRD_PARTY_NOTICES.md` commercial-safe license audit (zero
  GPL/AGPL/LGPL/NC dependencies).
- Android `versionCode 5` / `versionName 0.5.0`.
- Release: [v0.5.0](https://github.com/anormal-kim/NetMode/releases/tag/v0.5.0).

## [0.4.4] — 2026-12-24

- Linux `.deb` packages with the native **GTK 3 desktop GUI** (`netmode-gui`):
  welcome screen, Light / Dark / System themes, Cairo signature line, three
  modes, live timer, collapsed Advanced options, GNOME proxy restore, CLI
  fallback.
- macOS support sunset after v0.4.3 (legacy `NetMode-macOS.dmg` stays in the
  v0.4.3 release).
- Android `versionCode 4` / `versionName 0.4.4`.
- Release: [v0.4.4](https://github.com/anormal-kim/NetMode/releases/tag/v0.4.4).

## [0.4.3] — 2026-12-23

- Core speed turbo: in-memory DNS TTL cache, parallel A + AAAA lookups, Happy
  Eyeballs dialing, tuned HTTP/2 DoH pool, `TCP_NODELAY`, pooled 256 KiB relay
  buffers, 1 ms default SNI split delay.
- Light / Dark / System theme on Android and Windows WPF, collapsed Advanced
  options, silent launch-time auto-update check with off toggle.
- First Linux `.deb` packages (amd64 / arm64) and the universal
  `NetMode-macOS.dmg` (ad-hoc signed).
- Android `versionCode 3` / `versionName 0.4.3`.
- Release: [v0.4.3](https://github.com/anormal-kim/NetMode/releases/tag/v0.4.3).

## [0.4.2] — 2026-12-22

- Android: seamless edge-to-edge system navigation bar, Connect haptics,
  Quick Settings tile, 2×1 home screen widget, live latency (ms) indicator,
  up-to-date/update dialogs, persistent chronometer + **Disconnect**
  notification that survives "Clear all".
- Release-signed with the same key as v0.4.1, so it installs in place.
- Android `versionCode 2` / `versionName 0.4.2`.
- Release: [v0.4.2](https://github.com/anormal-kim/NetMode/releases/tag/v0.4.2).

## [0.4.1] — 2026-12-21

- First **release-signed** Android APK (APK Signature Scheme v2, RSA 4096,
  certificate `CN=NetMode, O=NetMode, C=US`), plus a refreshed
  `NetMode-Setup.exe` from the same commit.
- Release: [v0.4.1](https://github.com/anormal-kim/NetMode/releases/tag/v0.4.1).

## [0.4.0] — 2026-12-21

- Native Android app (`android/`, Kotlin, Android 10+) built from the same Go
  core through `gomobile bind`: `VpnService` advertising NetMode's local HTTP
  proxy, matching Welcome screen, signature line, Connect circle, mode
  selector, timer and menu.
- Release: [v0.4.0](https://github.com/anormal-kim/NetMode/releases/tag/v0.4.0).

## [0.3.1] — 2026-12-20

- Hide to system tray on window close (`X` / `Alt+F4`) with a one-time balloon
  tip; single-click or double-click restores the window; tray `Exit` and
  Windows session end remain the only exits that stop the engine and restore
  the system proxy.
- Release: [v0.3.1](https://github.com/anormal-kim/NetMode/releases/tag/v0.3.1).

## [0.3.0] — 2026-12-20

- Native **C# / .NET 8 WPF** Windows desktop app (`windows-wpf/`) shipped as
  one self-contained `NetMode.exe`: onboarding, main screen, signature line
  morph + dash flow, settings drawer, system tray, safe automatic Windows
  system proxy with crash recovery, Go core process manager.
- `NetMode-Setup.exe` (Inno Setup 6) bundling `NetMode.exe` + `netmode-core.exe`;
  `windows-wpf-installer` CI job.

## [0.2.0] — 2026-12-19

- Embedded web desktop UI, embedded multi-size icon, `NetMode-Setup.exe`
  installer pipeline, launch update check.

## [0.1.0] — 2026-12-19

- Go core with three real modes (`doh`, `split`, `ech`), Windows console
  executable and launch update check.

[Unreleased]: https://github.com/anormal-kim/NetMode/compare/v0.5.7...main
[0.5.7]: https://github.com/anormal-kim/NetMode/releases/tag/v0.5.7
[0.5.6]: https://github.com/anormal-kim/NetMode/releases/tag/v0.5.6
[0.5.5]: https://github.com/anormal-kim/NetMode/releases/tag/v0.5.5
[0.5.4]: https://github.com/anormal-kim/NetMode/releases/tag/v0.5.4
[0.5.3]: https://github.com/anormal-kim/NetMode/releases/tag/v0.5.3
[0.5.2]: https://github.com/anormal-kim/NetMode/releases/tag/v0.5.2
[0.5.1]: https://github.com/anormal-kim/NetMode/releases/tag/v0.5.1
[0.5.0]: https://github.com/anormal-kim/NetMode/releases/tag/v0.5.0
[0.4.4]: https://github.com/anormal-kim/NetMode/releases/tag/v0.4.4
[0.4.3]: https://github.com/anormal-kim/NetMode/releases/tag/v0.4.3
[0.4.2]: https://github.com/anormal-kim/NetMode/releases/tag/v0.4.2
[0.4.1]: https://github.com/anormal-kim/NetMode/releases/tag/v0.4.1
[0.4.0]: https://github.com/anormal-kim/NetMode/releases/tag/v0.4.0
[0.3.1]: https://github.com/anormal-kim/NetMode/releases/tag/v0.3.1
