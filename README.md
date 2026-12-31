# NetMode

[![Build](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml/badge.svg)](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)

**A mode-selectable network utility** — one shared Go core (standard library plus the Apache-2.0 gVisor netstack for the full-device TUN tunnel) with native Windows, Android and Linux apps (a C# / .NET 8 WPF desktop app, a Kotlin Android app, and a GTK 3 Linux desktop app in `.deb` packages), for DNS-over-HTTPS, TLS ClientHello (SNI) splitting, and ECH advertisement checks.

**Website:** [https://netmode.dpdns.org](https://netmode.dpdns.org) — source in [`docs/`](docs/) (static HTML/CSS/JS, no trackers).

> **v0.3** replaces the v0.2 browser-hosted UI with a native **C# / .NET 8 WPF** Windows desktop app (`windows-wpf/`) that ships as one self-contained `NetMode.exe`, adds a **safe automatic Windows System Proxy** (with crash recovery), a **system tray icon**, and bundles the Go proxy engine `netmode-core.exe` inside `NetMode-Setup.exe`.
>
> **v0.4.0 (Android)** adds a native Android app (`android/`, Kotlin, Android 10+) built from the very same Go core through `gomobile bind` — a `VpnService` that advertises NetMode's local HTTP proxy to Android, with the same Welcome screen, signature line, Connect circle, mode selector, timer and menu. See [The Android App](#the-android-app-vpnservice--go-core).
>
> **v0.4.1** ships the first **release-signed** Android APK: `NetMode.apk` is signed with APK Signature Scheme v2 (RSA 4096, certificate `CN=NetMode, O=NetMode, C=US`, SHA-256 fingerprint `58:06:E8:B6:AA:B5:BF:BA:92:3D:22:1A:C5:24:1D:05:6E:4A:D3:23:D0:DD:43:36:82:3A:E6:AC:7C:1A:1C:77`). If you installed the debug-signed v0.4.0 APK, uninstall it once before installing a release-signed APK — Android does not update across a different signing key.
>
> **v0.4.2 (Android)** is a release-signed Android update (`versionCode 2`, `versionName 0.4.2`) signed with the same release key as v0.4.1, so it installs in place over v0.4.1. It adds the seamless sky-blue edge-to-edge system navigation bar, haptic feedback on Connect, a **Quick Settings tile**, a **2×1 home screen widget**, a live **latency (ms) indicator** beside the timer, an up-to-date/update dialog for the GitHub release check, and a persistent chronometer + **Disconnect** foreground notification that survives "Clear all" while the VPN is connected. `NetMode-Setup.exe` is unchanged in core behavior (the same v0.3.1+ WPF app), rebuilt from the same commit.

> **v0.4.3** brought a faster `core/` (in-memory DNS TTL cache, parallel A + AAAA DoH lookups, Happy Eyeballs dialing, tuned HTTP/2 DoH connection pool, TCP_NODELAY, pooled 256 KiB relay buffers and a 1 ms default SNI split delay), a **Light / Dark / System** theme across Android and Windows WPF, a cleaner everyday-user menu with a collapsed **Advanced options** section, a silent launch-time auto-update check on Windows and Android (with an off toggle), the first **Linux `.deb`** packages (amd64 / arm64) and the first **macOS disk image** (`NetMode-macOS.dmg`, universal, ad-hoc signed).

> **v0.4.4** focuses on **Windows, Android and Linux**. The Linux `.deb` packages now ship a **native GTK 3 desktop GUI** (`netmode-gui`: welcome screen, Light / Dark / System themes, animated Cairo signature line, the three modes, live timer with milliseconds, collapsed **Advanced options** and GNOME proxy restore, with the CLI fallback preserved), and every platform reports `0.4.4` (Android `versionCode 4`, `versionName 0.4.4`). **macOS support is sunset after v0.4.3** — the legacy `NetMode-macOS.dmg` stays in the v0.4.3 release and is no longer updated.

> **v0.5.0** adds a **full-device TUN tunnel** to all three platforms — **Windows (Wintun), Android (`VpnService` `0.0.0.0/0` + `::/0`), and Linux (`/dev/net/tun`)** — built on one shared Go engine (`core/tunnel`, gVisor netstack, Apache-2.0). DNS (UDP/TCP port 53) is answered through the cached DoH resolver (`10.0.0.2`), TCP flows are re-dialed through the selected mode (DoH dial, SNI Split on TCP 443, ECH advertisement check), and other UDP (games, QUIC, voice) is relayed through protected sockets. Counters are memory-only and nothing is logged or written to disk. Every platform reports `0.5.0` (Android `versionCode 5`, `versionName 0.5.0`), and a new `THIRD_PARTY_NOTICES.md` records the **commercial-safe** license audit — **zero GPL/AGPL/LGPL/NC dependencies**. **Honest testing note:** real-device TUN runtime verification (a physical Android phone, Windows with `wintun.dll`, and a Linux kernel TUN interface) is still pending; every build passes CI and the HTTP proxy fallback stays available.

> **v0.5.1** is a reliability and real-device fix release for the full-device TUN tunnel: the Android/Linux TUN `Stop()` hang is fixed (`SetNonblock` / `O_NONBLOCK`); Android Private DNS probes (DoT TCP/853, DoQ UDP/853) sent to the virtual DNS address `10.0.0.2` are rejected immediately (TCP RST / dropped) so Private DNS falls back to port 53 / cached DoH while port 853 to other addresses stays untouched; adds DoH bootstrap IP fallback, Android `BestEffortProtect`, background persistence (`START_STICKY`, `stopWithTask="false"`, persistent notification) and an in-menu tunnel diagnostics readout; Windows now bundles the official signed `wintun.dll` 0.14.1 and both Windows and Linux show an in-app **Administrator Permission** dialog (`Browser only` / `Allow (full protection)`). Every platform reports `0.5.1` (Android `versionCode 7`, `versionName 0.5.1`).

> **v0.5.2** is a privacy and speed release across the shared Go core and the Windows, Android and Linux builds: Android **Bypass apps** (per-app split tunneling without `QUERY_ALL_PACKAGES`), **real-time DNS switching** (`AutoDNS`, default ON — races Cloudflare, Google and Quad9 directly from the device with failover and periodic re-racing, plus a live resolver URL + latency readout on Android), a **randomized TLS split pattern** (`RandomSplit`, default ON), a **stale-while-revalidate** DNS cache, **DoH prewarm** on connect, and F-Droid metadata (`fastlane/metadata/android/en-US/`, `android/FDROID.md`). Windows and Linux enable AutoDNS and RandomSplit by default in the core (desktop UI toggles followed in v0.5.3). Every platform reports `0.5.2` (Android `versionCode 8`, `versionName 0.5.2`).

> **v0.5.3** builds on v0.5.2 with **built-in Ad & tracker blocking** (default ON in Advanced options everywhere; embedded deduplicated ShadowWhisperer `Ads`, `Tracking`, `Malware` and `Scam` snapshot — 200,118 domains, 1.36 MiB gzipped — under the **Unlicense / public domain**, matched by NetMode's own MIT Go engine via `core/adblock.go`, returning `0.0.0.0` / `::` with TTL 60 and counting live blocked hits on Android, Windows and Linux), **three speed optimizations** (16 KiB TUN MTU, pooled relay/UDP buffers, 4 MB socket buffers + `TCP_NODELAY` + GC tuning, and Happy Eyeballs / fast IPv4+IPv6 racing with an 8 ms grace window that cuts the slow-IPv6 revisit from ~30.4 ms to ~2 µs and first visit from ~61 ms to ~39 ms), **English / Korean / Japanese** across Android, Windows WPF and Linux GTK 3 (system-language default plus manual selection, an Apple-style two-step onboarding with a language step after *Let's Go*), **Real-time DNS switching** (default ON, live winner URL + `● Live · Provider · N ms`) and **Random split pattern** toggles on Windows and Linux matching Android, plus responsive scaling for the Linux GTK 3 window. Every platform reports `0.5.3` (Android `versionCode 9`, `versionName 0.5.3`).

> **v0.5.4** is a protection and reliability release across the shared Go core and the Windows, Android and Linux builds: a **one-tap Protection self-check** in the Menu on Android, Windows and Linux (four live checks worth 25 points each — encrypted DNS / DoH with the winning resolver and RTT, SNI protection (Split / ECH), a local-only ad-block probe, and the honest tunnel / proxy scope — scored 0–100, in **English, Korean and Japanese**), **automatic reconnect when the underlying network changes** (Android `ConnectivityManager` `NetworkCallback` on INTERNET + NOT_VPN with a 500 ms debounce, `ResetAndRace` re-racing Cloudflare / Google / Quad9 from scratch, and a tunnel-core restart on a duplicate of the same TUN descriptor that keeps the VPN interface and notification alive; desktop cores watch interface changes and re-race immediately; a transient dial retry in the DoH race), and **Windows WPF fixes** (the squished language-step `Continue` button via the `NavyCtaStyle` padding, translated bottom `home` / `menu` tabs, and the Protection check dialog) — plus the unified language-step hint **"You can change this anytime in Menu."** on all three platforms, core `ResetAndRace` / `Probe` / `ProbeBlocklist` / `ProbeAdBlock`, a `--adblock-probe <domain>` CLI flag and a richer `[NetMode] STATUS` line (`mode`, `random_split`, `ad_block`, `ad_block_probe`). Every platform reports `0.5.4` (Android `versionCode 10`, `versionName 0.5.4`). The ShadowWhisperer blocklist (Unlicense, 200,118 domains) and the v0.5.3 Happy Eyeballs speed engine are unchanged.

> **v0.5.5** is a visibility and control release across the shared Go core and the Windows, Android and Linux builds: a **Live stats mini graph** (in-memory ring buffers in `core/stats.go` for total DNS queries, blocked ads, allowlist exceptions, the last **24** DoH round-trip samples and **24** five-second blocked-ads buckets, drawn natively with Android Canvas, Windows WPF `DrawingContext` and Linux GTK 3 Cairo, a compact `DNS N · ads N · N ms` summary row on the main screen, and the note **"Kept in memory only · zero browsing history saved"** — no visited domain is stored, nothing is written to disk) and an **ad-block allowlist** (**Allowed sites** — normalized apex / subdomain matching so allowing `example.com` also allows `sub.example.com`; exceptions win over the blocklist and are counted as allowlist exceptions; applied to the running engine **immediately with zero reconnect** via `Mobile.setAdBlockAllowlist` on Android and an authenticated loopback `X-NetMode-Token` control endpoint on Windows and Linux; also `--adblock-allow` and the `ad_block_allowlist` status field; persisted locally in SharedPreferences / `config.json`), with full **English, Korean and Japanese** UI strings on all three platforms. Every platform reports `0.5.5` (Android `versionCode 11`, `versionName 0.5.5`). The ShadowWhisperer blocklist (Unlicense, 200,118 domains) and the speed engine are unchanged.

> **v0.5.6** is a protection and visibility release across the shared Go core and the Windows, Android and Linux builds: **deep CNAME cloaking inspection** (the DNS answer's CNAME chain is followed and the query is blocked when any CNAME target is on the blocklist or **My Blocklist** — wire and JSON DoH paths, proxy and TUN engine; allowed sites are never blocked through their chain), a **Recent blocks** log (last **100** blocked queries in an in-memory ring buffer — domain, category, CNAME target, time — with **one-tap Allow** that adds the domain to Allowed sites and applies live with no reconnect), **three blocklist category switches** (**Ads** / **Tracking** / **Malware & Scam**, all on by default), **My Blocklist** (custom denylist, `ad_block_blocklist`), **Check blocklist updates** (the same four ShadowWhisperer BlockLists raw files, Unlicense, validated and saved atomically; offline or on any error the bundled 200,118-domain list keeps working; Android also checks at most once every 24 hours in the background; CLI `--refresh-blocklist`), **IPv6 `ENETUNREACH` fast-fail** (a failed IPv6 dial marks IPv6 unreachable for **45 seconds**: further IPv6 TCP/UDP dials fail fast with no repeated UDP 443 dial errors, AAAA gets an empty NOERROR while active, IPv4 is untouched, and the block lifts on TTL expiry / IPv6 success / network change), **crash recovery** on Windows and Linux (`session-marker.json` + new CLI `--recover`; WPF and Linux GTK 3 run it automatically), and an **Android battery optimization exemption shortcut** (`REQUEST_IGNORE_BATTERY_OPTIMIZATIONS` + one-tap system dialog in Advanced options), all with full **English, Korean and Japanese** strings. Every platform reports `0.5.6` (Android `versionCode 12`, `versionName 0.5.6`, same release key as v0.4.1–v0.5.5). Zero new dependencies and zero GPL/AGPL/LGPL/NC content; the ShadowWhisperer blocklist (Unlicense, 200,118 domains), the speed engine and the pinned default Cloudflare DoH server are unchanged.

> **v0.5.7 (latest release)** is a privacy and polish release across the shared Go core and the Windows, Android and Linux builds: an **Email breach check** (a new entry right above **Advanced options** on Android, Windows and Linux) that trims and lower-cases the address, hashes it with **SHA-256 on the device** (`core/breach.go`) and sends only the 64-character hex hash to the **LeakCheck Public API** (`https://leakcheck.io/api/public?check=<hash>`) — the plaintext email is never sent to the API, never written to disk and never logged, and every dialog shows a clickable **Powered by LeakCheck** link (`https://leakcheck.io`, `EmailBreachDialog.kt` / `EmailBreachWindow.cs` / `netmode-gui`); **ad-block category switches that dim (opacity 0.45) and lock** while the master **Ad & tracker blocking** switch is OFF (saved category states are preserved and come back when it is switched on again); and an **Android non-blocking battery optimization prompt on launch** (`Later` / `Allow`, once per app session, store / F-Droid friendly). Zero new third-party dependencies; Android `versionCode 13` / `versionName 0.5.7`; all new strings in English, Korean and Japanese.

## Latest Release — v0.5.7

[Release page](https://github.com/anormal-kim/NetMode/releases/tag/v0.5.7) · [Website](https://netmode.dpdns.org)

| Platform | Asset | Size | SHA-256 |
| --- | --- | --- | --- |
| Android 10+ (release-signed, versionCode `13`, versionName `0.5.7`) | `NetMode.apk` | 26,884,028 bytes (25.64 MiB) | `a03e42f4ff6241be17a37db95db2e43f49bdbc620b3d8e0a66f6bda1efffaea0` |
| Windows 10/11 (x64, bundled `wintun.dll` 0.14.1) | `NetMode-Setup.exe` | 52,769,027 bytes (50.32 MiB) | `7ff82040d4e6941b3f7bb61bad6db40317d982cfe3aef2fc46f57187c7d8d015` |
| Linux amd64 (Debian / Ubuntu, native GTK 3 GUI + TUN) | `netmode_0.5.7_amd64.deb` | 5,095,340 bytes (4.86 MiB) | `808d9963267f12540acb23a2a2f2593aa39a5ec0e8714a8377110e1ef6357592` |
| Linux arm64 (Debian / Ubuntu, native GTK 3 GUI + TUN) | `netmode_0.5.7_arm64.deb` | 4,663,432 bytes (4.45 MiB) | `9fee19862754ee61205f990ead6344bfa31bf32a9e2cf936294366ed2cea9cc7` |

`NetMode.apk` is signed with **APK Signature Scheme v2** — certificate DN `CN=NetMode, O=NetMode, C=US`, SHA-256 fingerprint `58:06:E8:B6:AA:B5:BF:BA:92:3D:22:1A:C5:24:1D:05:6E:4A:D3:23:D0:DD:43:36:82:3A:E6:AC:7C:1A:1C:77`. It uses the same release key as v0.4.1 through v0.5.6, so v0.5.7 installs in place over any of them (only the debug-signed v0.4.0 APK needs a one-time uninstall). `NetMode-Setup.exe` reports `0.5.7` everywhere (installer, manifest, About screen and update check) and bundles the official signed `wintun.dll` 0.14.1. The Linux packages are built from the same source with `linux/build-deb.sh` (see [`linux/README.md`](linux/README.md)) and include the native GTK 3 desktop app `netmode-gui` with the tunnel switch, the Administrator Permission dialog, the localized UI, the Protection self-check, the Live stats dialog, the Allowed sites editor, the Recent blocks dialog, the category switches, My Blocklist, the blocklist update check, the Email breach check dialog, the category lock/dimming, startup crash recovery and the responsive layout.

### v0.5.7 highlights

- **Email breach check — Powered by LeakCheck (Android, Windows, Linux)** — a new **Email breach check** entry sits in the menu **directly above Advanced options** (visible without expanding Advanced options) on all three platforms and opens a dialog where you enter an email address and press **Check**. The address is trimmed, lower-cased and hashed with **SHA-256 on the device** (`core/breach.go`); only the 64-character hex hash is sent with a plain HTTPS `GET` to **`https://leakcheck.io/api/public?check=<hash>`** — the plaintext address is never sent to the API, never written to disk, never logged, and never included in the result JSON. The dialog shows *No breaches found* or the breach count with exposed fields and breached sites (up to 50 shown), and maps errors (`invalid_email`, `rate_limited`, `network`, `timeout`, `server`, `http_error`, `invalid_response`, `api_error`) to localized messages. Every dialog shows a clickable **`Powered by LeakCheck`** link to **`https://leakcheck.io`**, as the LeakCheck Public API terms require (free, no authentication, commercial use allowed with the attribution link). The same lookup is available from the CLI (`netmode --breach-check <email>`, one JSON line, exit 0 / 1), the authenticated loopback control endpoint (`POST /breach-check`, existing `X-NetMode-Token`, email only in the loopback request body) and the Android binding (`Mobile.checkEmailBreachJSON(email)`). **No LeakCheck code, library, SDK or data is bundled or linked** — only the Go standard library (`crypto/sha256`, `net/http`) — and `THIRD_PARTY_NOTICES.md` documents the LeakCheck Public API, endpoint, terms and privacy.
- **Ad-block category switches lock when the master switch is OFF (Android, Windows, Linux)** — while **Ad & tracker blocking** is OFF, the **Ads** / **Tracking** / **Malware & Scam** category switches are **dimmed (opacity 0.45) and disabled**, and a helper caption appears: *"Turn on Ad & tracker blocking to use category settings"* (`applyCategoryLockState()` on Android, `UpdateCategoryToggleLock()` on WPF, `update_category_lock_state()` on Linux). **Saved category states are preserved** — turning the master switch back ON restores exactly the category choices you had before; nothing is overwritten while locked.
- **Android battery optimization prompt on launch** — when the app comes to the foreground (after the first-run welcome is finished) and NetMode is **not yet exempt** from battery optimization, a small **non-blocking** dialog asks whether to allow unrestricted background running so the background VPN is not killed — with **`Later`** (just dismisses it; the app stays fully usable) and **`Allow`** (the existing system exemption dialog, falling back to the battery optimization settings screen). Shown **once per app session** (`batteryPromptHandled`, so `Later` never loops on resume), skipped when already exempt, and using only the standard `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS` opt-in dialog — store / F-Droid friendly.
- **Full English / Korean / Japanese UI strings** — the Email breach check dialog, privacy note, category-lock caption and battery prompt are localized in English, Korean and Japanese on Android, Windows WPF and Linux GTK 3 (`Powered by LeakCheck` stays in English as a brand string).
- **Same engine, blocking and privacy model as v0.5.6** — the three modes (`doh`, `split`, `ech`), the pinned default DoH server (`https://cloudflare-dns.com/dns-query`), the embedded **ShadowWhisperer BlockLists** snapshot (200,118 domains, **Unlicense / public domain**), deep CNAME cloaking inspection, the Recent blocks log, category switches, My Blocklist, blocklist updates, Live stats, Allowed sites, IPv6 fast-fail, crash recovery and the Protection self-check are unchanged.
- **Zero new third-party dependencies and zero GPL / AGPL / LGPL / NC content** — NetMode remains MIT-licensed; the only third-party service contact added is the LeakCheck Public API lookup the user starts explicitly.
- **Version bump to `0.5.7`** — Android `versionCode 13` / `versionName 0.5.7` (release-signed, same key as v0.4.1–v0.5.6), Windows WPF app and installer (`AppVersion 0.5.7`), the Go core (`NetMode v0.5.7`), `netmode-gui` (`v0.5.7`) and the fastlane changelog `13.txt`.
- **Previous releases retained** — v0.5.6's deep CNAME cloaking inspection, Recent blocks log with one-tap Allow, Ads / Tracking / Malware & Scam category switches with My Blocklist and validated blocklist updates, IPv6 ENETUNREACH fast-fail, Windows / Linux crash recovery and Android battery exemption shortcut; v0.5.5's Live stats mini graph and Allowed sites allowlist; v0.5.4's Protection self-check (0–100), auto-reconnect on network switches and Windows WPF fixes; v0.5.3's built-in ad & tracker blocking, three speed optimizations, three-language UI and desktop Advanced options parity; v0.5.2's Android Bypass apps, real-time DNS switching, randomized split pattern, SWR DNS cache and DoH prewarm; v0.5.1's reliability fixes and bundled `wintun.dll` 0.14.1; v0.5.0's shared TUN tunnel engine; and the v0.4.x Windows / Android / Linux apps.
- **Default DoH unchanged** — `https://cloudflare-dns.com/dns-query` when real-time DNS switching is off; the three modes (`doh`, `split`, `ech`) are unchanged. No WireGuard / remote VPN server mode, no accounts, no logs, no telemetry.

---

## v0.3 Status

| Feature | Status | What it actually does |
|---|---|---|
| Native WPF desktop app | ✅ Working | `windows-wpf/NetMode.Wpf.csproj` (`net8.0-windows`, WPF/XAML, `UseWindowsForms` only for the tray `NotifyIcon`), published self-contained (`win-x64`) so no .NET install is required |
| Onboarding screen | ✅ Working | First-launch white screen with the bundled illustration, `Welcome to Net. MODE` and the deep-navy `Let's Go` button; persisted in `%AppData%\NetMode\config.json` |
| Main screen | ✅ Working | Sky-blue gradient, `NET. Mode` mark, circular Connect button with mint glow + pulse rings when connected, live `00:00:00` timer, mode dropdown (DoH / SNI Split / ECH), responsive wide ↔ narrow layout |
| Signature line animation | ✅ Working | Native WPF `Path` + `StreamGeometry`: morphs in 0.62 s from a rounded arch (`Not connected...`) into a flat glowing mint dashed line that flows left-to-right (`StrokeDashArray` + animated `StrokeDashOffset`) |
| Menu / settings drawer | ✅ Working | DoH URL, SNI split size (2–64), local proxy port (`127.0.0.1:<port>`), **System Proxy auto-toggle** (default ON), `Start minimized to tray`, `Check for updates`, `Reset Welcome Screen`, version, privacy notice, honest note on driver-level scope |
| System tray icon | ✅ Working | `NotifyIcon` with `Open NetMode`, `Connect / Disconnect`, `Exit`; closing the window hides to the tray and keeps the proxy running; `Exit` always stops `netmode-core.exe` and restores the original Windows proxy |
| Safe Windows system proxy | ✅ Working | Snapshots `ProxyEnable`, `ProxyServer`, `ProxyOverride` under `HKCU\...\Internet Settings`, writes a crash-recovery backup, applies `127.0.0.1:<port>` and notifies WinINET (`InternetSetOptionW`) — see [System Proxy](#safe-windows-system-proxy) |
| Go proxy engine | ✅ Working | `core/` unchanged in behaviour (only `core.Version` bumped to `v0.3.1`): local HTTP CONNECT proxy on `127.0.0.1` with `doh`, `split`, `ech` modes |
| Go core supervisor | ✅ Working | `NetMode.exe` launches `netmode-core.exe` from its own folder, waits until `127.0.0.1:<port>` is listening, reports crashes, and kills the engine on Disconnect / Exit |
| Update check | ✅ Working | `Check for updates` calls `https://api.github.com/repos/anormal-kim/NetMode/releases/latest`; when a newer release exists a native Yes/No dialog offers to open the release page — only URLs under `https://github.com/anormal-kim/NetMode/` are ever opened |
| `NetMode-Setup.exe` installer | ✅ Working | `installer/NetMode.iss` (Inno Setup 6) packages `NetMode.exe` + `netmode-core.exe` + `NetMode.ico`; built by the `windows-wpf-installer` CI job |
| Android app (`.apk`) | ✅ Working (v0.5.7, release-signed, Android 10+) | `android/` — Kotlin app + `VpnService` that runs a real `0.0.0.0/0` (+ `::/0`) TUN interface in its default full-device tunnel mode, or falls back to advertising `127.0.0.1:<port>` as the system HTTP proxy (API 29+); since v0.5.2 **Bypass apps** (per-app split tunneling) exclude chosen apps from the VPN, **real-time DNS switching** picks the fastest of Cloudflare / Google / Quad9 by default the **random split pattern** varies the ClientHello split, and since v0.5.3 **Ad & tracker blocking** filters DNS answers (default ON, live **Blocked: N** counter) in an English / Korean / Japanese interface with a two-step onboarding, since v0.5.4 the Protection self-check and network-switch auto-reconnect, since v0.5.5 the Live stats mini graph and ad-block allowlist (Allowed sites), and since v0.5.6 deep CNAME cloaking inspection, the Recent blocks log with one-tap Allow, Ads / Tracking / Malware & Scam category switches, My Blocklist, blocklist updates and the battery optimization exemption shortcut, and since v0.5.7 the Email breach check (local SHA-256 hash, Powered by LeakCheck) right above Advanced options, category switches that dim and lock when the master switch is off, and the non-blocking battery optimization prompt on launch (Later / Allow) — all backed by the Go core bound with `gomobile bind`; see [The Android App](#the-android-app-vpnservice--go-core) |
| Full-device TUN tunnel (`core/tunnel`) | ✅ Working (v0.5.7; CI unit tests pass; post-fix real-device verification in progress) | One shared Go engine over gVisor's Apache-2.0 netstack: DNS (UDP/TCP 53) via cached DoH, TCP re-dialed with the chosen mode, non-53 UDP relayed, port 853 probes to the virtual DNS address rejected immediately; since v0.5.2 real-time DNS switching (`AutoDNS`, default ON: races Cloudflare / Google / Quad9), randomized split (`RandomSplit`, default ON), stale-while-revalidate DNS cache and DoH prewarm; since v0.5.3 built-in Ad & tracker blocking (embedded ShadowWhisperer snapshot, Unlicense), TUN MTU 16,384 with pooled buffers, 4 MB socket buffers + `TCP_NODELAY` + GC tuning and Happy Eyeballs with an 8 ms grace window; memory-only Live stats counters (v0.5.5 in-memory ring buffers for DNS totals, blocked ads, allowlist exceptions, RTT samples and five-second blocked buckets) and the thread-safe ad-block allowlist (apex / subdomain matching, applied live); since v0.5.6 deep CNAME cloaking inspection, the in-memory Recent blocks ring buffer (last 100), Ads / Tracking / Malware & Scam category switches, My Blocklist, validated offline-resilient blocklist refreshes, IPv6 ENETUNREACH fast-fail (45-second unreachable window, empty AAAA NOERROR, IPv4 untouched) and session-marker crash recovery (`--recover`). Wired to Android `VpnService` `0.0.0.0/0` (non-blocking TUN fd, background keep-alive, in-menu diagnostics), Linux `/dev/net/tun` (`--tunnel`, `O_NONBLOCK`, `SO_MARK`, `resolv.conf` backup/restore, crash recovery) and Windows Wintun (bundled `wintun.dll` 0.14.1 + Administrator Permission dialog, automatic fallback to System HTTP Proxy) |
| Commercial-safe licenses | ✅ Working (v0.5.7) | [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) — every third-party component with license and attribution, including the v0.5.7 **LeakCheck Public API** entry (a third-party lookup service, no code bundled); **no GPL, AGPL, LGPL or non-commercial (NC) dependencies** |

**What v0.3 does NOT do (honest scope)**

- **It is not a remote VPN service and not a kernel driver.** It does not change your public IP address or connect you to a VPN server. Since **v0.5.0** NetMode can run a **full-device TUN tunnel** in user space: on Windows through **Wintun** (since v0.5.1 the official signed `wintun.dll` 0.14.1 is bundled, and NetMode asks with the in-app Administrator Permission dialog before running as Administrator), on Android through `VpnService` `0.0.0.0/0` (default ON, with port 853 Private DNS probes rejected immediately since v0.5.1), and on Linux through `/dev/net/tun` (`--tunnel`, needs root or `CAP_NET_ADMIN`). Without those prerequisites NetMode stays in the system HTTP proxy mode described below. **Post-fix real-device TUN verification is still in progress** (CI unit tests pass, v0.5.1 addresses the real-device Android Private DNS and TUN Stop() findings, and the fallback paths were exercised on real Ubuntu WSL). In the system HTTP proxy mode the automatic proxy covers **browsers and apps that respect the Windows system proxy (WinINET)** — Chrome, Edge, Discord, VS Code, Electron apps, and anything else that reads the Windows Internet Settings. Games, consoles, UWP network stacks and apps that ignore the system proxy will **not** go through NetMode in that mode.
- It does **not** perform the encrypted ECH handshake. Go's standard library does not expose an ECH client, so `ech` mode reports whether a domain advertises ECH and connects with standard TLS.
- It does **not** proxy plain HTTP requests (`GET http://...` returns 405). It is an HTTPS `CONNECT` tunnel proxy.
- It does **not** save browsing history or traffic logs to disk.
- It does **not** change or delete your existing proxy settings on uninstall — the Windows proxy is restored whenever NetMode disconnects or exits (see below).

**What the Android app does NOT do (honest scope)**

- **Since v0.5.0 the default mode is a full-device TUN tunnel, not just a proxy.** `NetModeVpnService` builds a real `0.0.0.0/0` (+ `::/0`) `VpnService` TUN interface and hands its descriptor to the Go userspace engine (`core/tunnel`): every TCP/UDP flow from every app enters the TUN, DNS is answered through cached DoH (`10.0.0.2`), TCP is re-dialed through protected sockets (with SNI split / ECH checks in those modes) and non-53 UDP is relayed with idle cleanup.
- **System HTTP proxy fallback remains.** Turn the **Full-device tunnel** switch OFF in **Advanced options** (or let the tunnel fail to start) and NetMode uses the v0.4 path: `VpnService.Builder.setHttpProxy` advertises `127.0.0.1:<port>` and routes only an unused reserved `/32` into the TUN. In that fallback, apps that **ignore the Android HTTP proxy setting** — many games, raw-socket tools, custom stacks and QUIC/HTTP-3-only traffic — connect directly, and system DNS is not captured.
- **Post-fix real-device TUN verification is still in progress.** The engine is covered by Go unit tests (`core/tunnel/tunnel_test.go`) and the APK passes CI; v0.5.1 fixes the issues found on a real Android phone (TUN Stop() hang and the Private DNS port 853 dial timeout) and rejects port 853 probes to `10.0.0.2` immediately so Private DNS falls back to port 53 / cached DoH.
- It needs **Android 10 (API 29) or newer** for either VPN data path. The app still installs on Android 8.0+ (API 26) and says so when you press Connect on an older device.
- Like the Windows build, `ech` mode only **reports** ECH advertisement and connects with standard TLS. NetMode is **not a remote VPN**: it does not change your public IP address — the tunnel terminates locally on your device.

---

## Architecture (v0.3)

```text
┌──────────────────────────────┐        ┌──────────────────────────────┐
│  NetMode.exe (WPF, .NET 8)   │        │  netmode-core.exe (Go)       │
│  window, tray icon, settings │──spawns│  local HTTP CONNECT proxy    │
│  system proxy apply/restore  │──waits─▶│  127.0.0.1:<port>            │
└──────────────┬───────────────┘  TCP   │  --mode doh|split|ech        │
               │ HKCU\...\Internet Settings (snapshot → apply → restore) │
               ▼                        └──────────────────────────────┘
     Windows system proxy  ──▶  browsers / WinINET apps  ──▶  NetMode local proxy  ──▶  target
```

- `NetMode.exe` is the only process the user launches. It owns the UI, the tray icon, the settings file and the Windows system proxy.
- On **Connect** it starts `netmode-core.exe` (next to `NetMode.exe`, `CreateNoWindow`, `--no-update-check`) and waits until `127.0.0.1:<port>` is listening. If the port is already in use or the engine exits early, the error (including the engine's last message) is shown as a toast and the app stays disconnected.
- On **Disconnect / Exit / unhandled exception / Windows session end** it kills the engine and restores the original proxy values.
- If Windows was shut down hard or `NetMode.exe` was killed in Task Manager while connected, the **next launch** sees `%AppData%\NetMode\proxy-backup.json` and restores the original proxy automatically (and clears any orphaned `netmode-core.exe` from the same install folder).

---

## The Desktop App (native WPF)

### Onboarding screen (first launch only)

- Pure white screen with the bundled line-art illustration (`Assets/welcome-illustration.png`), **`Welcome to Net. MODE`** and the deep-navy **`Let's Go`** button.
- Wide layout: illustration centred, title bottom-left, button bottom-right. Narrow layout: illustration, title and a wide button stacked vertically.
- `Let's Go` stores `welcome_completed: true` in `%AppData%\NetMode\config.json`. **Reset Welcome Screen** in the menu brings it back. Since v0.5.3 the onboarding is two steps: after the clean English Welcome screen and **Let's Go**, a second step lets you pick the language (**English / Korean / Japanese**).

### Main screen

- Sky-blue gradient background (`#B5DCFF` → `#A8D6FF` → `#8EC5FA` with two soft radial washes) and the **`NET. Mode`** logo mark at the top-left (centred on narrow windows).
- **Connect circle** — frosted circular button with the logo mark and a bold label: `Connect` → `Connecting...` → `Connected` (hover shows `Disconnect`). While connected it gets a mint ring, soft glow and two slow outer pulse rings.
- **Mode selector** below the circle — frosted pill that opens a dropdown: `DoH`, `SNI Split`, `ECH`. Changing the mode while connected restarts `netmode-core.exe` with the new mode.
- **Live timer** — `00:00:00` counting up from the moment the connection is live, with a pulsing mint dot.
- **The signature line** — a native WPF `Path` (`StreamGeometry`) animated by a 0.62 s cubic-bezier `(0.65, 0, 0.35, 1)` morph:
  - Disconnected: rises into a rounded arch above the logo mark, status **`Not connected...`**, gentle breathing glow.
  - Connecting: flattens into a mint-soft dashed stream.
  - Connected: one straight line with a white→mint→white gradient, glowing mint dashed flow (`15 17` dash pattern, `StrokeDashOffset` loop every 0.82 s); status **`Connected · <mode>`** with `Local proxy · 127.0.0.1:<port>` below (and `· System proxy on` when active).
- **Bottom navigation bar** — white divider with `home` and `menu` buttons.

### Menu drawer

The `menu` button (or `menu` in the tray, or the drawer's close button / `Esc` / clicking the scrim) opens a frosted right-side drawer; the main screen behind it is blurred natively with a WPF `BlurEffect`. The drawer is laid out for everyday users — technical controls sit in one collapsed section:

- **Appearance** — theme chips **Light / Dark / System** (`Light` keeps the classic sky-blue look, `Dark` uses the sky-night palette, `System` follows Windows).
- **Updates** — `Auto-check updates on launch` toggle (default ON; a silent launch-time check that only prompts when a newer version exists, with **Update now** / **Later**), `Check for updates`, status line, `Open Releases`.
- **About** — version `v0.5.7` (read dynamically from the assembly), privacy note (no logs), `Reset Welcome Screen`, `GitHub repository`.
- **Advanced options** (collapsed by default, closed until clicked) — the **Full-device tunnel (Wintun)** toggle (default ON; routes all apps, games and QUIC through the NetMode TUN engine with DoH DNS `10.0.0.2` when running as Administrator with `wintun.dll` next to `NetMode.exe`, and falls back to System HTTP Proxy mode otherwise), custom DoH server URL, SNI split size (stepper `−` / `+`, 2–64), split delay in ms (0–1000, default 1), local proxy port (`127.0.0.1 : <port>`), the **System Proxy toggle** (`Apply to all browsers & supported apps`, default ON) with an explanation of what it changes, loopback-only and scope notes, **Save changes**, and `Start minimized to tray`.

- **Protection self-check (v0.5.4)** — the Menu's **PROTECTION** card opens a live check scored out of **100** with four items worth 25 points each (Encrypted DNS (DoH) with winner + RTT, SNI protection (Split / ECH), a purely local ad-block probe, and the honest leak & tunnel scope) with PASS / WARN / FAIL badges, an honest ad-block note and Close / Re-check, localized in English / Korean / Japanese. The language-step hint now reads **"You can change this anytime in Menu."** on all three platforms, and the bottom **home** / **menu** tabs follow the selected language (v0.5.4).
- **Live stats & Allowed sites (v0.5.5)** — the **Live stats** button and compact summary row (`DNS N · ads N · N ms`) open the WPF **Live stats** dialog (`StatsWindow.cs`): Total DNS, Ads Blocked, Allowed Exceptions, a DNS response-time sparkline drawn with WPF `DrawingContext`, an Ads blocked (last 2 min) bar chart and the note **"Kept in memory only · zero browsing history saved"**. **Advanced options → Allowed sites (ad-block exceptions)** opens the **Allowed sites** window (`AllowlistWindow.cs`), which reads and updates the running core's allowlist through the authenticated loopback control endpoint (`X-NetMode-Token`) so exceptions apply immediately with no reconnect and persist in `config.json`.
- **Recent blocks, categories, My Blocklist & crash recovery (v0.5.6)** — the **Recent blocks** window (`BlockedLogWindow.cs`) lists the last 100 blocked queries (domain, category, CNAME target, time) from the control endpoint with a one-tap **Allow** button that adds the domain to Allowed sites live. Advanced options adds the **Ads** / **Tracking** / **Malware & Scam** category switches, the **My Blocklist** editor (`ConfigService` / `AppConfig.cs`, applied live) and **Check blocklist updates** (atomic list refresh, bundled list kept offline). On startup, disconnect, exit and error the app also runs `netmode-core --recover` with the session marker so leftover Wintun routes and DNS are cleaned up after a crash.
- **Email breach check & category lock (v0.5.7)** — the Menu shows an **Email breach check** card (`EmailBreachWindow.cs`) directly above **Advanced options**: it hashes the email locally with SHA-256 and shows the LeakCheck result or a localized error, with a clickable **Powered by LeakCheck** link to `https://leakcheck.io`. While **Ad & tracker blocking** is OFF, the **Ads** / **Tracking** / **Malware & Scam** category toggles dim (opacity 0.45) and lock with the caption *"Turn on Ad & tracker blocking to use category settings"*; saved category states come back unchanged when the master switch is turned on again (`UpdateCategoryToggleLock()`).
- **Language, DNS switching, split and ad blocking (v0.5.3)** — Advanced options also holds the **Language** picker (`System` / `English` / `Korean` / `Japanese`), the **Real-time DNS switching** toggle (default ON) with the live `● Live · <provider> · <N> ms` readout and winning URL (OFF restores the editable DoH URL, Cloudflare by default), the **Random split pattern** toggle (default ON) and the **Ad & tracker blocking** toggle (default ON) with the live **Blocked: N** counter. Live state comes from the `[NetMode] STATUS {json}` stdout line the core prints once per second.

Settings are validated in the UI (DoH URL must be `https://` or `http://` with a host; split size 2–64; split delay 0–1000; port 1–65535). Saving while connected restarts the engine with the new settings and re-applies the system proxy if it is on. All settings persist in `%AppData%\NetMode\config.json` (v0.3/v0.4 files load unchanged).

### System tray

- Tray icon from `NetMode.ico` (embedded as a WPF `Resource`, with a fallback to the executable icon).
- Context menu: **Open NetMode**, **Connect / Disconnect** (label follows state), **Exit**.
- Single-click or double-click opens the window. Closing the window (`X` or `Alt+F4`) hides it to the system tray and keeps `netmode-core.exe` and the Windows system proxy running; the first hide shows a one-time balloon tip (`NetMode is still running in the system tray. Right-click the icon and choose Exit to quit.`). **Exit** in the tray menu is the only way to quit — it stops the engine, restores the original system proxy and removes the tray icon. With `Start minimized to tray`, the window simply is not shown at launch.
- Single instance: launching `NetMode.exe` again shows the window of the running instance.

### Window chrome and responsiveness

- Borderless `WindowChrome` window, default **1120×630** (16:9), resizable, minimum 420×560; drag anywhere on the background to move, double-click to maximise, `Esc` closes the menu.
- Wide (`≥ 780 px`): controls left, signature line right. Narrow (`< 780 px`): brand centred, line visualisation and status on top, Connect circle, mode pill and timer stacked below.
- All UI strings, code, comments and commits are in English.

---

## The Android App (VpnService + Go core)

Native Android app in `android/` (Kotlin + AndroidX, `minSdk 26`, `targetSdk 35`, `versionCode 13`, `versionName 0.5.7`), backed by the same Go core through **`gomobile bind`** (`android/bind/` → `netmode.aar`, ABIs `arm64-v8a` and `armeabi-v7a`).

- **Release signing** — the `v0.4.1` `NetMode.apk` was the first release-signed Android build, and the latest `v0.5.7` `NetMode.apk` (`versionCode 13`, `versionName 0.5.7`) is signed with the same release key, so v0.5.7 installs in place over v0.4.1 through v0.5.6. It is signed with **APK Signature Scheme v2** using a 4096-bit RSA key; the self-signed certificate has DN `CN=NetMode, O=NetMode, C=US` and SHA-256 fingerprint `58:06:E8:B6:AA:B5:BF:BA:92:3D:22:1A:C5:24:1D:05:6E:4A:D3:23:D0:DD:43:36:82:3A:E6:AC:7C:1A:1C:77`. The release signing material is never stored in the repository — CI reads it from the `ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS` and `ANDROID_KEY_PASSWORD` secrets (see [Android build](#android-build-githubactionsandroid-buildyml)). Uninstall the debug-signed `v0.4.0` APK once before installing any release-signed APK.
- **Full-device TUN tunnel (v0.5.0, default ON; v0.5.1 fixes; v0.5.2 Bypass apps; v0.5.3 ad blocking & speed; v0.5.4 auto-reconnect on network switches; v0.5.5 Live stats & ad-block allowlist; v0.5.6 CNAME cloaking inspection, Recent blocks, categories, IPv6 fast-fail, battery exemption; v0.5.7 Email breach check, category lock, launch battery prompt)** — `NetModeVpnService` builds a real **`0.0.0.0/0` (+ `::/0`) TUN interface** with DNS `10.0.0.2` and hands its non-blocking file descriptor to the Go engine (`core/tunnel`, via the gomobile binding). Every TCP/UDP flow from every app enters the TUN; DNS is answered through the cached DoH resolver (and filtered by the built-in blocklist when **Ad & tracker blocking** is on, v0.5.3), TCP is re-dialed through protected sockets (with SNI split / ECH checks in those modes), and non-53 UDP is relayed with idle cleanup. Port 853 probes (DoT/DoQ) to the virtual DNS address are rejected immediately so Android Private DNS falls back to port 53. The service uses `stopWithTask="false"`, `START_STICKY` and a persistent notification so the tunnel survives swiping the app away, and **Advanced options** shows a compact memory-only tunnel diagnostic readout. NetMode excludes itself from the VPN, calls `VpnService.protect` on every outbound socket (best-effort since v0.5.1), and excludes LAN routes where Android 13+ allows it. Apps on the **Bypass apps** list (v0.5.2) are excluded with `addDisallowedApplication` in both the TUN and proxy fallback builders — the list is searchable (optional system apps, Clear all / Done) and stored in private SharedPreferences; the picker only uses a `<queries>` launcher filter, so no `QUERY_ALL_PACKAGES` permission is requested. A **Full-device tunnel** switch in **Advanced options** turns it off, and if the tunnel cannot start NetMode falls back automatically to the local HTTP proxy on `127.0.0.1:<port>` and says so in the status line. Since v0.5.6 the core blocks hidden CNAME trackers (deep CNAME cloaking inspection), keeps the last 100 blocked queries in an in-memory Recent blocks log with one-tap Allow, honors the Ads / Tracking / Malware & Scam category switches and My Blocklist (with validated blocklist refreshes checked at most once every 24 hours in the background), fails IPv6 dials fast on IPv4-only networks (ENETUNREACH, 45 s), and the service pushes the current config to the core at start. Since v0.5.7 the Menu shows the **Email breach check** button right above **Advanced options** (`EmailBreachDialog.kt`, `Mobile.checkEmailBreachJSON`), the three category switches dim and lock while the master ad-block switch is off (`applyCategoryLockState()`), and `maybeShowBatteryPrompt()` shows a non-blocking **Later / Allow** battery optimization prompt once per app session on launch when NetMode is not yet exempt.

- **Same look, mobile layout** — first-launch **`Welcome to Net. MODE`** screen with the bundled illustration and the navy **`Let's Go`** button, followed since v0.5.3 by a language step (**English / Korean / Japanese**) (stored in private `SharedPreferences`, **Reset Welcome Screen** in the menu brings it back); sky-blue main screen with the **`NET. Mode`** mark, the signature line that morphs in 0.62 s from a rounded arch into a flowing mint dashed line, the circular **Connect** button with mint ring and pulse rings (plus haptic feedback on tap), the mode pill (`DoH` / `SNI Split` / `ECH`), the **`Connected · <mode>`** status with `Local proxy · 127.0.0.1:<port>`, the live `00:00:00` timer with a live latency label (`00:00:12 · 42 ms`, falling back to `-- ms`), and the frosted `home` / `menu` bottom bar above an edge-to-edge transparent system navigation bar that shows the sky-blue gradient with no white stripe. The **Light / Dark / System** theme switch swaps the sky-blue palette for the sky-night one (`#0D1B2A` → `#13263A`, mint `#2CE59B`, text `#E8F1FA`) and adjusts the system bar icons; Light stays the default.
- **Quick Settings tile & home screen widget** — `NetModeTileService` shows `Connected · <mode>` / `NetMode` / `Off` with an active/inactive tile state, and `NetModeWidgetProvider` renders a 2×1 sky-blue pill widget with the logo, mode and connection state. Both toggle the VPN directly when consent is already granted (disconnect when connected, start when not) and open the app to request consent otherwise.
- **Live latency probe** — while connected and foregrounded, the app measures one round trip through the active local proxy (`127.0.0.1:<port>`) to `https://cp.cloudflare.com/generate_204` every 20 s (4 s timeout, no logging or tracking) and shows it beside the timer; probing stops immediately when disconnected or backgrounded.
- **Menu sheet** — everyday-user layout: **Theme** (Light / Dark / System), **Check protection** (v0.5.4 one-tap Protection self-check dialog), **Live stats** (v0.5.5 in-memory mini graph dialog with the `DNS N · ads N · N ms` summary row; `StatsDialog.kt` / `StatsCharts.kt` draw the sparkline and bar chart on Android Canvas, fed by `Mobile.getStatsJSON()`), **Auto-check updates on launch** toggle (default ON; silent launch-time check that only prompts when a newer version exists, with **Update** / **Later**), **Check for updates** (GitHub latest release; shows an up-to-date dialog or an update dialog with **Open Download**, and only `https://github.com/anormal-kim/NetMode/...` URLs are ever opened), **Open Releases**, version + honest scope note, **Reset Welcome Screen**, GitHub repository link — and one collapsed **Advanced options** section holding the **Full-device tunnel** switch (default ON), the **Bypass apps** picker (v0.5.2), the default mode, the **Real-time DNS switching** switch (v0.5.2, default ON — while ON the DoH field is a read-only live readout of the winning resolver URL and latency; OFF restores the editable DoH URL, Cloudflare by default), the **Random split pattern** switch (v0.5.2, default ON), the **Ad & tracker blocking** switch (v0.5.3, default ON, live **Blocked: N** counter), the **Allowed sites (ad-block exceptions)** list (v0.5.5 — `AllowlistDialog.kt`, applied live through `Mobile.setAdBlockAllowlist` with no reconnect, persisted in private SharedPreferences), the **Recent blocks** dialog (v0.5.6 — `BlockedLogDialog.kt`, last 100 blocked queries, one-tap Allow), the **Ads** / **Tracking** / **Malware & Scam** category switches, **My Blocklist** and **Check blocklist updates** (v0.5.6), the **Battery optimization exemption** row (v0.5.6 — status, one-tap system dialog, `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`), the **Email breach check** button right above Advanced options and the category lock/dimming (v0.5.7 — `EmailBreachDialog.kt`, `Mobile.checkEmailBreachJSON`), the **Language** picker (v0.5.3 — System / English / Korean / Japanese), SNI split pieces (stepper 2–64), split delay in ms (0–1000, default 1), local proxy port (1024–65535) and **Save changes**. Saving while connected restarts the engine with the new settings.
- **How the VPN is wired (v0.5.0)** — in the default full-device tunnel mode `NetModeVpnService` builds a `VpnService` TUN with `addAddress` / `addRoute("0.0.0.0", 0)` / `addRoute("::", 0)`, DNS `10.0.0.2`, MTU and LAN exclusions (Android 13+), then hands the descriptor to the Go engine. In the system HTTP proxy fallback it calls `VpnService.Builder.setHttpProxy(ProxyInfo.buildDirectProxy("127.0.0.1", port))` (API 29+) and adds an unused reserved `/32` route (`198.51.100.0/32`) whose traffic a drain thread reads and discards, and starts the Go proxy on `127.0.0.1:<port>` in the selected mode. The engine's own sockets go through a `Protector` callback into `VpnService.protect(fd)` so they always bypass the VPN.
- **Foreground service** — `foregroundServiceType="specialUse"` (subtype `vpn`) with the `FOREGROUND_SERVICE_SPECIAL_USE` permission; the persistent ongoing notification (`FLAG_NO_CLEAR | FLAG_ONGOING_EVENT`, not auto-cancel) shows the mode, a live chronometer and a **Disconnect** action, and re-posts itself if dismissed while the VPN is still connected.
- **Clean cleanup** — **Disconnect**, revoking the VPN, switching to another VPN, or swiping the app away from Recents stops the Go engine, closes the TUN descriptor and removes the notification.
- **Privacy** — no logs, no telemetry; settings stay in private `SharedPreferences` and are excluded from backup and device transfer. The latency probe sends no identifiers and is never logged.
- **Traffic that goes through NetMode** — in the default full-device tunnel (v0.5.0) every app's TCP, UDP and DNS flows go through the TUN engine. With the **Full-device tunnel** switch turned off (system HTTP proxy fallback), only apps that follow the Android system HTTP proxy (Chrome, WebView, `HttpURLConnection`, OkHttp and most SDKs) are covered, and apps that ignore it (many games, raw-socket tools, QUIC/HTTP-3-only traffic) bypass NetMode (see the honest-scope notes under [v0.3 Status](#v03-status)).

See [`android/README.md`](android/README.md) for the build steps.

---

## Safe Windows System Proxy

Implemented in `windows-wpf/Services/SystemProxyService.cs`. The default toggle is **ON**.

**Before changing anything** (on Connect):

1. Read the current values of `HKCU\Software\Microsoft\Windows\CurrentVersion\Internet Settings`: `ProxyEnable` (DWORD), `ProxyServer` (string), `ProxyOverride` (string) — including whether each value existed at all.
2. Persist that snapshot to **`%AppData%\NetMode\proxy-backup.json`** *before* touching the registry, so even a hard crash cannot lose the original settings.
3. Set `ProxyEnable = 1`, `ProxyServer = 127.0.0.1:<port>`, `ProxyOverride = <local>;localhost;127.*;10.*;172.16.*;192.168.*`.
4. Call WinINET `InternetSetOptionW(0, INTERNET_OPTION_SETTINGS_CHANGED (39), ...)` and `InternetSetOptionW(0, INTERNET_OPTION_REFRESH (37), ...)` so Chrome, Edge, Discord, VS Code, Electron apps and other WinINET readers pick the change up immediately.

**Restore** puts the exact original values back (or deletes a value that did not exist before) and notifies WinINET again. It runs on:

- **Disconnect** (button, tray, mode/setting restart),
- **App exit** (tray `Exit`, Windows session end, `Application.OnExit`),
- **Unhandled exceptions** (`AppDomain.CurrentDomain.UnhandledException` and `DispatcherUnhandledException`),
- **SessionEnding** (Windows shutdown / logoff),
- **Next app launch** when `%AppData%\NetMode\proxy-backup.json` still exists (crash recovery),
- and before applying a new port if a stale backup is still present.

**Safety rules**

- Restore only writes the original values back if the current `ProxyServer` is still the one NetMode wrote (`127.0.0.1:<port>`). If you changed the Windows proxy yourself in the meantime, your newer setting is left untouched and only the backup file is removed.
- Restore is idempotent and best-effort: if a write fails, the backup file is kept so a later attempt or the next launch can retry.
- If the backup file is unreadable, the registry is not modified; the stale file is dropped.
- Turning the toggle OFF means NetMode never touches the Windows proxy at all — you can still use `127.0.0.1:<port>` manually (for example with `curl` or a browser proxy extension).
- Uninstalling removes only the program files in `{app}`; settings and the proxy backup stay in `%AppData%\NetMode`. Close NetMode from the tray before uninstalling so the proxy is restored first.

---

## The 3 Modes (Go core, `core/`)

| Mode | One-line description | Example |
|---|---|---|
| `doh` | Every target hostname is resolved through DoH and dialed directly by IP (the system resolver is never used) | `netmode-core.exe --mode doh` |
| `split` | Splits the TLS ClientHello across multiple TCP segments (default two-segment split cuts inside the SNI hostname) | `netmode-core.exe --mode split --split-size 2` |
| `ech` | Before connecting, checks HTTPS/SVCB records for ECH advertisement and connects with standard TLS | `netmode-core.exe --mode ech` |

`netmode-core.exe` is the Go proxy engine (`core/cmd/netmode`), built with `-H=windowsgui`. It supports the console CLI (`--mode`, `--listen`, `--doh-url`, `--split-size`, `--split-delay-ms`, `--check <domain>`, `--no-update-check`, `--version`, `--help`); the v0.2 `--headless` and `--gui` flags are still accepted as harmless compatibility options (the desktop UI is now the WPF `NetMode.exe`, so `--gui` no longer opens a browser window). Started without arguments it prints usage and exits. The WPF app launches it with:

```text
netmode-core.exe --mode <doh|split|ech> --listen 127.0.0.1:<port> --doh-url <url> --split-size <n> --no-update-check
```

---

## Settings & Privacy

NetMode stores only app data in the OS user configuration folder — never inside the program folder or the repository:

- `%AppData%\NetMode\config.json` — `schema`, `mode`, `doh_url`, `split_size`, `split_delay_ms`, `proxy_port`, `theme_mode`, `auto_update_check`, `welcome_completed`, `tunnel_enabled`, `system_proxy_enabled`, `start_minimized` (older files load unchanged; `tunnel_enabled`, `system_proxy_enabled` and `auto_update_check` default to `true`, `theme_mode` to `light`, `split_delay_ms` to `1` when missing). Missing or corrupt files fall back to safe defaults.
- `%AppData%\NetMode\proxy-backup.json` — exists only while NetMode owns the Windows system proxy (the original `ProxyEnable` / `ProxyServer` / `ProxyOverride` snapshot).
- On Linux, the TUN tunnel (`--tunnel`) writes a crash-recovery snapshot (`/run` as root, otherwise a per-user `0700` temp directory) holding the original default routes and `/etc/resolv.conf` backup, and removes it after restoring on disconnect, `SIGINT`/`SIGTERM`, or the next launch after a crash.
- The `core/tunnel` engine keeps only in-memory counters (`dns_queries`, `tcp_flows`, `udp_flows`) — no packets, hosts or flows are logged or written to disk.

- No browsing logs, visited hosts, or traffic contents are written to disk.
- No telemetry. The only network requests the app itself makes are the GitHub Releases API calls for **Check for updates** and the silent launch-time check when `auto_update_check` is on (the Go core's own `--no-update-check` flag is passed so the engine does not call GitHub on its own).
- The update check bypasses the system proxy (`UseProxy = false`), and update prompts will only open or download `https://github.com/anormal-kim/NetMode/...` URLs.

---

## Repository Layout

```text
NetMode/
├── .github/
│   └── workflows/
│       ├── build.yml                # CI: core-tests-linux (fmt/vet/test) + windows-wpf-installer (WPF publish + Inno Setup)
│       └── android-build.yml        # CI: gomobile bind + Android Gradle build -> netmode-apk artifact (see NetMode-android-workflow.yml)
├── core/                            # Go module: github.com/anormal-kim/NetMode/core (stdlib + gVisor netstack for the TUN engine)
│   ├── go.mod
│   ├── config.go                    # Version (v0.5.7), Mode enum (doh/split/ech), defaults (AutoDNS, RandomSplit & AdBlock ON, all three ad-block categories ON), validation (+ optional Protect hook)
│   ├── dns_cache.go                 # in-memory DNS TTL cache (A/AAAA, 15-300 s clamp, 2048 entries, stale-while-revalidate grace window)
│   ├── adblock.go / adblock_test.go # v0.5.3 built-in Ad & tracker blocking (MIT matcher: exact map + parent-domain walk, 0.0.0.0 / :: sinkhole, TTL 60, live counter) + v0.5.5 thread-safe allowlist (apex / subdomain matching) + v0.5.6 category switches (Ads / Tracking / Malware & Scam), My Blocklist, in-memory blocked-query ring buffer (last 100) and CNAME cloaking inspection (core/cname.go, adblock_v056_test.go)
│   ├── blocklist_refresh.go         # v0.5.6 blocklist refresh: ShadowWhisperer Ads / Tracking / Malware / Scam raw files (Unlicense), min-entry validation, atomic save, offline fallback, 24 h throttle
│   ├── breach.go / breach_test.go   # v0.5.7 Email breach check: LeakCheck Public API lookup with a local SHA-256 hash only (plaintext never sent, never stored or logged), error codes, attribution constants
│   ├── stats.go / allowlist_stats_test.go # v0.5.5 Live stats collector (in-memory ring buffers: DNS total, blocked ads, allowlist exceptions, 24 RTT samples, 24 five-second blocked buckets; never written to disk) and allowlist tests
│   ├── data/blocklist.txt.gz        # embedded ShadowWhisperer BlockLists snapshot (Ads, Tracking, Malware, Scam — 200,118 domains, 1.36 MiB gzip, Unlicense)
│   ├── doh.go / doh_wire.go         # DoH resolver (JSON + wire-format DNS used by the TUN engine's DNS interception) with AutoDNS racing and DoH prewarm (v0.5.2)
│   ├── split.go / ech.go            # SNI split (incl. SplitHelloRandomized, v0.5.2) and ECH advertisement check
│   ├── proxy.go                     # local HTTP CONNECT proxy
│   ├── protect.go                   # socket protector adapter for Config.Protect (used by the Android app and the tunnels)
│   ├── update.go                    # GitHub release check, semver comparison, URL allow-list
│   ├── tunnel/                      # v0.5.7 full-device userspace TUN engine (gVisor Apache-2.0 netstack)
│   │   ├── engine.go / config.go / dnspacket.go / device.go / errors.go  # netstack, DNS interception, TCP re-dial, UDP relay, counters
│   │   ├── lintun_linux.go          # Linux /dev/net/tun, policy rules, SO_MARK, resolv.conf backup/restore, crash recovery
│   │   ├── wintun_windows.go        # Windows Wintun adapter through golang.zx2c4.com/wintun (wintun.dll 0.14.1 bundled by the installer since v0.5.1)
│   │   ├── recovery.go / recovery_linux.go / recovery_windows.go / recovery_other.go # v0.5.6 session marker (session-marker.json) + --recover state restore
│   │   ├── ipv6_test.go             # v0.5.6 IPv6 ENETUNREACH fast-fail tests (45 s window, empty AAAA NOERROR, IPv4 untouched)
│   │   └── tunnel_test.go           # unit tests for the tunnel engine and DNS packet handling
│   └── cmd/netmode/                 # Go entry point -> netmode-core.exe
│       ├── main.go                  # console CLI proxy (--mode/--listen/--doh-url/--split-size/--no-update-check/--tunnel/--check/--breach-check/--version/--help/--recover/--refresh-blocklist), --adblock-allow, stats and ad_block_categories / ad_block_blocklist in STATUS JSON
│       ├── control.go / control_test.go # v0.5.5 authenticated loopback control endpoint (127.0.0.1, X-NetMode-Token): POST/GET /allowlist, GET /stats, [NetMode] CONTROL line + v0.5.6 categories, My Blocklist, blocked log and blocklist refresh endpoints + v0.5.7 POST /breach-check (token-authenticated, email only in the loopback request body)
│       ├── tunnel_linux.go / tunnel_windows.go / tunnel_other.go / tunnel_common.go  # --tunnel platform entry points with HTTP proxy fallback
│       ├── console_windows.go / console_other.go  # attach to the parent console on Windows (no-op elsewhere)
│       ├── update_notify.go         # console update notice + platform update prompt hook
│       ├── update_popup_windows.go / update_popup_other.go  # native Windows update dialog (no-op elsewhere)
│       └── rsrc_windows_amd64.syso  # embedded Windows icon + version resource
├── windows-wpf/                     # v0.5.7 native WPF desktop app (C# / .NET 8)
│   ├── NetMode.Wpf.csproj           # net8.0-windows, UseWPF, UseWindowsForms (NotifyIcon), ApplicationIcon, Version 0.5.7
│   ├── app.manifest                 # PerMonitorV2 DPI awareness, Windows 10/11 supportedOS
│   ├── AssemblyInfo.cs
│   ├── App.xaml / App.xaml.cs       # single instance, crash recovery, unhandled exception + SessionEnding cleanup
│   ├── MainWindow.xaml / .cs        # onboarding, main view, signature line, menu drawer, toast, layout
│   ├── Themes/Theme.xaml            # palette, button/textbox/toggle styles
│   ├── Models/AppConfig.cs          # config.json model
│   ├── Services/
│   │   ├── ConfigService.cs         # %AppData%\NetMode\config.json load/save/normalize
│   │   ├── SystemProxyService.cs    # snapshot -> backup -> HKCU Internet Settings -> WinINET notify -> restore
│   │   ├── CoreProcessService.cs    # spawn/stop netmode-core.exe, wait for 127.0.0.1:<port>, crash messages
│   │   ├── TrayService.cs           # NotifyIcon + context menu
│   │   ├── UpdateService.cs         # GitHub Releases check, semver, URL allow-list, installer download
│   │   ├── Localization.cs          # v0.5.5 English / Korean / Japanese strings (system-language default + Language picker; v0.5.6 Recent blocks / categories / My Blocklist / battery & recovery strings; v0.5.7 Email breach check / category lock strings)
│   │   ├── ProtectionCheckService.cs # v0.5.4 Protection self-check scoring (four live checks, 25 points each)
│   │   └── ThemeService.cs          # Light / Dark / System theme palette swapping
│   ├── UpdatePromptWindow.cs        # friendly "Update now" / "Later" launch-time prompt
│   ├── ProtectionCheckWindow.cs     # v0.5.4 Protection self-check dialog (score, PASS / WARN / FAIL badges, Close / Re-check)
│   ├── StatsWindow.cs               # v0.5.5 Live stats dialog (counters, WPF DrawingContext sparkline + bar chart, memory-only note)
│   ├── AllowlistWindow.cs           # v0.5.5 Allowed sites editor (ad-block exceptions, applied live via loopback control endpoint)
│   ├── BlockedLogWindow.cs          # v0.5.6 Recent blocks dialog (last 100 blocked queries, one-tap Allow)
│   ├── EmailBreachWindow.cs         # v0.5.7 Email breach check dialog (LeakCheck, local SHA-256 hash, clickable "Powered by LeakCheck" link)
│   ├── Models/AdBlockAllowlist.cs   # v0.5.5 allowlist model (domain validation, persistence helpers) + v0.5.6 ad-block categories in AppConfig.cs
│   └── Assets/                      # welcome-illustration.png, logo-mark.png, NetMode.ico (WPF Resource, bundled in NetMode.exe)
├── installer/
│   ├── NetMode.iss                  # Inno Setup script -> installer\dist\NetMode-Setup.exe
│   └── assets/NetMode.ico           # multi-resolution icon (16-256 px), also embedded in NetMode.exe
├── android/                         # v0.5.7 native Android app (Kotlin + AndroidX, Android 10+)
│   ├── app/                         # com.netmode.app: MainActivity, NetModeVpnService (TUN + proxy fallback), tile, widget, views, resources, adaptive icons
│   │   └── src/main/java/com/netmode/app/
│   │       ├── MainActivity.kt          # welcome, home, menu sheet, tunnel switch, DNS/split switches, update check, timer, latency probe, haptics
│   │       ├── BypassAppsDialog.kt      # v0.5.2 searchable per-app bypass picker (launchable apps, no QUERY_ALL_PACKAGES)
│   │       ├── AppLocale.kt             # v0.5.3 language override (System / English / Korean / Japanese)
│   │       ├── ProtectionCheck.kt       # v0.5.4 one-tap Protection self-check dialog (four live checks, 0–100)
│   │       ├── StatsDialog.kt / StatsCharts.kt # v0.5.5 Live stats dialog (Canvas sparkline + blocked-ads bar chart) fed by Mobile.getStatsJSON()
│   │       ├── AllowlistDialog.kt       # v0.5.5 Allowed sites dialog (Mobile.setAdBlockAllowlist / getAdBlockAllowlist, applied live)
│   │       ├── BlockedLogDialog.kt      # v0.5.6 Recent blocks dialog (last 100 blocked queries, one-tap Allow, CNAME target)
│   │       ├── EmailBreachDialog.kt     # v0.5.7 Email breach check dialog (LeakCheck, local SHA-256 hash, clickable "Powered by LeakCheck" link)
│   │       ├── NetModeVpnService.kt     # VpnService 0.0.0.0/0 TUN engine (default) + setHttpProxy fallback + foreground notification
│   │       ├── NetModeTileService.kt    # Quick Settings tile
│   │       ├── NetModeWidgetProvider.kt # 2x1 home screen widget
│   │       ├── NetModeConfig.kt / NetModeState.kt
│   │       ├── SignatureLineView.kt / ConnectButtonView.kt / SkyBackgroundView.kt
│   │       └── UpdateChecker.kt
│   ├── bind/                        # Go module binding ../core with gomobile (package mobile: tunnel start/stop, proxy start/stop, Protector, v0.5.5 GetStatsJSON / SetAdBlockAllowlist / GetAdBlockAllowlist; v0.5.6 blocklist categories, My Blocklist, blocked log and blocklist refresh bindings; v0.5.7 checkEmailBreachJSON)
│   ├── scripts/build-core-aar.sh    # gomobile bind -> app/libs/netmode.aar (not checked in)
│   └── README.md                    # Android architecture, honest scope and build steps
├── linux/                           # v0.5.7 Debian/Ubuntu packaging + native GTK 3 desktop GUI (build-deb.sh -> netmode_0.5.7_{amd64,arm64}.deb)
├── fastlane/metadata/android/en-US/ # F-Droid metadata (title, short/full description, changelog 13, 512x512 icon) — v0.5.7
├── docs/                            # Official website (https://netmode.dpdns.org) — static HTML/CSS/JS, no trackers
│   ├── index.html                   # Single-page site: hero, download cards (Windows + Android + Linux), tunnel highlights, modes, FAQ
│   ├── styles.css / app.js          # Styles and GitHub Releases lookup (no dependencies, no cookies)
│   └── assets/                      # Icons, illustrations, OG card, self-hosted Inter font
├── THIRD_PARTY_NOTICES.md           # v0.5.7 third-party license notices (commercial-safe audit, zero GPL/AGPL/LGPL/NC; ShadowWhisperer blocklist Unlicense; LeakCheck Public API entry)
├── .gitignore
├── LICENSE                          # MIT
└── README.md
```

---

## CI (GitHub Actions, `windows-latest` + `ubuntu-latest`)

`.github/workflows/build.yml` has two jobs:

1. **`core-tests-linux`** (`ubuntu-latest`): `gofmt -l .` check → `go vet ./...` → `go test ./... -count=1 -v` → Linux binary smoke test (`--version`, `--help`).
2. **`windows-wpf-installer`** (`windows-latest`, needs job 1):
   - Set up Go + .NET 8 SDK
   - `go build -trimpath -ldflags "-s -w -H=windowsgui" -o dist/netmode-core.exe ./cmd/netmode` (in `core/`)
   - `dotnet publish windows-wpf/NetMode.Wpf.csproj -c Release -r win-x64 --self-contained true -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true -o windows-wpf/publish`
   - Verify `windows-wpf/publish/NetMode.exe` exists and copy `netmode-core.exe` next to it
   - `choco install innosetup -y --no-progress`
   - Compile with `ISCC.exe installer\NetMode.iss /DAppVersion=<version from core/config.go>` → **`installer/dist/NetMode-Setup.exe`**
   - Upload artifact **`netmode-setup-exe`** (`retention-days: 30`)

> If your GitHub token cannot push workflow files (the `workflow` scope is not granted), commit everything else and add `.github/workflows/build.yml` through the GitHub web UI (or apply the identical copy distributed with the release notes as `NetMode-build-workflow.yml`).

Download: repository **[Actions](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)** → latest **Build** run → **Artifacts** → `netmode-setup-exe`.

> The Windows executables are unsigned, so Windows SmartScreen may show an "Unknown publisher" warning until a code-signing certificate is configured.

### Android build (`.github/workflows/android-build.yml`)

A separate workflow (`android-build.yml`, `ubuntu-latest`) keeps the Windows pipeline untouched. It runs `go test ./...` on `android/bind`, builds the Go core with `gomobile bind -target=android/arm64,android/arm` into `android/app/libs/netmode.aar`, then runs `./gradlew assembleDebug assembleRelease` and uploads the **`netmode-apk`** artifact.

- **With signing secrets configured** (`ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`): the keystore is decoded to a temporary runner file, `assembleRelease` signs with it, `apksigner verify --verbose --print-certs` verifies the signature, the temporary keystore is removed, and the artifact contains **`NetMode.apk`** (release-signed, directly installable) and `NetMode-debug.apk` (debug-signed).
- **Without signing secrets** (forks, pull requests): the release stays unsigned and the artifact contains a debug-signed `NetMode.apk` plus `NetMode-release-unsigned.apk`.

The public signing certificate of the release APKs (`v0.4.1` and later, including the latest `v0.5.7`) is `CN=NetMode, O=NetMode, C=US` (RSA 4096, APK Signature Scheme v2), SHA-256 fingerprint `58:06:E8:B6:AA:B5:BF:BA:92:3D:22:1A:C5:24:1D:05:6E:4A:D3:23:D0:DD:43:36:82:3A:E6:AC:7C:1A:1C:77`. No keystore or password is stored in the repository — only the CI secrets listed above.

Because tokens without the `workflow` scope cannot push files under `.github/workflows/`, the same file is distributed as **`NetMode-android-workflow.yml`**; add it as `.github/workflows/android-build.yml` through the GitHub web UI (Add file → Create new file → paste → Commit) to enable Android CI.

Download: repository **[Actions](https://github.com/anormal-kim/NetMode/actions)** → latest **Android** run → **Artifacts** → `netmode-apk`.

### Linux build (`.github/workflows/linux-build.yml`)

- **Linux** (`ubuntu-latest`): runs `linux/build-deb.sh` to build the `.deb` packages (Go CLI engine, native GTK 3 desktop app `netmode-gui`, GNOME `netmode-proxy` helper, systemd user service, desktop entry and icons), verifies them with `dpkg-deb --info` / `--contents`, smoke-tests the packaged CLI, and uploads the packages and `.tar.gz` archives. The workflow file still references the older `0.4.3` file names and was not edited for v0.5.0, v0.5.1, v0.5.2, v0.5.3, v0.5.4, v0.5.5, v0.5.6 or v0.5.7 (the release token lacks the `workflows` scope), so the v0.5.1, v0.5.2, v0.5.3, v0.5.4, v0.5.5, v0.5.6 and v0.5.7 packages were built locally.
- The release packages `netmode_0.5.7_amd64.deb` and `netmode_0.5.7_arm64.deb` were built from the v0.5.7 source (commit `72e43ef6877b805a3633906f28521aada6302bb6`) with `linux/build-deb.sh` and verified with `dpkg-deb -f` (Version `0.5.7`), a CLI smoke test (`netmode --version` -> `NetMode v0.5.7`, `--help` lists `--breach-check`, `--adblock-probe doubleclick.net` -> the 200,118-domain embedded blocklist, `--breach-check "not an email"` -> `invalid_email` JSON + exit 1) and `netmode-gui` `py_compile`.
- macOS support was sunset after `v0.4.3`; the `macos/` folder and the macOS app were removed from `main` for `v0.4.4` onwards.

---

## Building Locally

### 1. Go core (works on any OS)

Requires **Go 1.26+** (standard library plus the Apache-2.0 gVisor netstack for `core/tunnel`, and `golang.org/x/sys` for the TUN assets; see [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md)).

```bash
cd core
gofmt -l .
go vet ./...
go test ./... -count=1 -v

# Windows proxy engine (amd64, GUI subsystem, embedded icon + version resource)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H=windowsgui" \
  -o dist/netmode-core.exe ./cmd/netmode
```

### 2. WPF app (Windows + .NET 8 SDK)

```powershell
dotnet publish windows-wpf\NetMode.Wpf.csproj -c Release -r win-x64 --self-contained true `
  -p:PublishSingleFile=true -p:IncludeNativeLibrariesForSelfExtract=true -o windows-wpf\publish

# The proxy engine must sit next to NetMode.exe
copy core\dist\netmode-core.exe windows-wpf\publish\netmode-core.exe

# Run it
.\windows-wpf\publish\NetMode.exe
```

For a quick debug build during development: `dotnet build windows-wpf\NetMode.Wpf.csproj -c Debug -r win-x64` (copy `netmode-core.exe` into the output folder next to `NetMode.exe`).

### 3. Installer (Windows + Inno Setup 6)

```powershell
iscc installer\NetMode.iss /DAppVersion=0.5.7
# Output: installer\dist\NetMode-Setup.exe
```

### 4. Android app (`.apk`)

Requires **JDK 17**, **Go 1.26+**, Android SDK platform 35 + build-tools 35.0.0 + **NDK r27** (`27.0.12077973`) and `gomobile`:

```bash
go install golang.org/x/mobile/cmd/gomobile@v0.0.0-20261210021432-8278c22f72ca
export ANDROID_HOME=/path/to/android-sdk
export ANDROID_NDK_HOME=$ANDROID_HOME/ndk/27.0.12077973

cd android/bind && gomobile init && go test ./... -count=1 && cd ..
./scripts/build-core-aar.sh          # -> android/app/libs/netmode.aar (arm64-v8a + armeabi-v7a)
./gradlew assembleDebug             # -> app/build/outputs/apk/debug/app-debug.apk (debug-signed, installable)
./gradlew assembleRelease           # -> app/build/outputs/apk/release/app-release-unsigned.apk
                                    #    (app-release.apk, signed, when ANDROID_KEYSTORE_PATH / ANDROID_KEYSTORE_PASSWORD / ANDROID_KEY_ALIAS / ANDROID_KEY_PASSWORD are set)
```

See [`android/README.md`](android/README.md) for details, release signing and the honest traffic-routing scope.

---

## How It Works

**Connect (v0.5.7 full-device tunnel, the default)**

1. On **Android**, `NetModeVpnService` builds a `0.0.0.0/0` (+ `::/0`) TUN interface with DNS `10.0.0.2` and hands the descriptor to the Go engine; every TCP/UDP flow and DNS query from every app is handled, except apps on the **Bypass apps** list (v0.5.2), which connect directly.
2. On **Linux** (`--tunnel`, enabled by default in the GUI's Advanced options), `netmode` opens `/dev/net/tun`, saves a crash-recovery snapshot (original routes + `/etc/resolv.conf`), applies policy rules and marks its own sockets with `SO_MARK` so they stay on the physical interface. Without root / `CAP_NET_ADMIN` it falls back to the HTTP proxy mode.
3. On **Windows**, the WPF app asks with the in-app **Administrator Permission** dialog (**Browser only** / **Allow (full protection)**) and starts `netmode-core.exe --tunnel` when it is running as Administrator and `wintun.dll` 0.14.1 sits next to the executable (bundled by the installer since v0.5.1); otherwise it automatically falls back to the System HTTP Proxy mode, with the status line noting that the full-device tunnel is unavailable (and a toast if the tunnel fails after the prerequisites were met).
4. In the tunnel, DNS (UDP/TCP port 53) is answered by the cached DoH resolver — with real-time DNS switching racing Cloudflare / Google / Quad9 by default, stale-while-revalidate and DoH prewarm since v0.5.2, and built-in Ad & tracker blocking since v0.5.3 (blocked domains answer `0.0.0.0` / `::` with TTL 60, live **Blocked: N** counter) — TCP flows are re-dialed with the selected mode (DoH / SNI Split with the randomized pattern by default since v0.5.2 / ECH check), other UDP is relayed through protected sockets, and DNS-over-TLS/QUIC probes to the virtual DNS address port 853 are rejected immediately (TCP RST / dropped) so Android Private DNS falls back to port 53. Since v0.5.4 a network switch re-races DoH from scratch and restarts the tunnel core on the live VPN interface if its socket dropped, and the Menu's Protection self-check reports live DNS, SNI, ad-block and tunnel-scope status out of 100. Since v0.5.5 the Live stats dialog reads in-memory counters (no domain names stored, nothing on disk) and Allowed sites applies ad-block exceptions to the running engine immediately without reconnecting. Since v0.5.6 the DNS answer's CNAME chain is inspected too (hidden tracker CNAMEs are blocked, allowed sites are never blocked through their chain), the last 100 blocked queries are kept in an in-memory Recent blocks log with one-tap Allow, Ads / Tracking / Malware & Scam category switches, My Blocklist and validated blocklist refreshes apply live, IPv6 dials fail fast on IPv4-only networks (ENETUNREACH, 45 s), and a session marker plus `--recover` restores Linux routes / `resolv.conf` and Windows Wintun routes and DNS after a crash. Since v0.5.7 the Menu's **Email breach check** (right above Advanced options) hashes an email address locally with SHA-256 and looks up only that hash through the LeakCheck Public API (plaintext never sent, stored or logged), the ad-block category switches dim and lock while the master switch is off, and Android asks once per session on launch (Later / Allow) for the battery optimization exemption. Only in-memory counters are kept.

**Connect (System Proxy mode, the fallback and pre-v0.5 default)**

1. `NetMode.exe` checks that `127.0.0.1:<port>` is free and starts `netmode-core.exe` with the selected mode; it waits up to 8 s for the port to be listening.
2. It snapshots the current Windows proxy values into memory and `proxy-backup.json`, then writes `ProxyEnable=1`, `ProxyServer=127.0.0.1:<port>`, `ProxyOverride=<local>;localhost;127.*;10.*;172.16.*;192.168.*` and calls `InternetSetOptionW` (39, 37).
3. Browsers and WinINET apps now send HTTPS `CONNECT` requests to the local Go proxy, which applies the chosen mode (DoH resolution, ClientHello splitting, or ECH advertisement check) and relays the tunnel.

**Disconnect**

1. `netmode-core.exe` is killed (process tree, 3 s wait).
2. The original `ProxyEnable` / `ProxyServer` / `ProxyOverride` values are written back and WinINET is notified; `proxy-backup.json` is deleted.

**Signature line**

`MainWindow.xaml.cs` computes the same `560 × 262` path as the v0.2 SVG (`M`/`L`/`C` with a 0.5523 circle constant) on every animation tick, interpolating a `lift` factor between `1` (arch, 152 px high) and `0` (flat baseline) with a cubic-bezier solver. Connected state switches the stroke to the mint gradient, applies the `15 17` dash pattern and runs a repeating `StrokeDashOffset` animation on both the line and its blurred glow.

---

## Security & Limitations

- NetMode is a **general-purpose, educational/privacy network utility**. It does not embed lists of circumvention sites or ISP-specific evasion payloads; it only implements standard DNS/TLS behaviour.
- The proxy has no authentication, so it binds **`127.0.0.1` (loopback) only**. The port field only accepts `127.0.0.1:<port>`.
- The system HTTP proxy covers WinINET-aware apps only (see [What v0.3 does NOT do](#what-v03-does-not-do-honest-scope)). Since v0.5.0 the optional full-device TUN tunnel (Windows Wintun, Android `VpnService` `0.0.0.0/0`, Linux `/dev/net/tun`) covers every flow in user space, but it needs its platform prerequisites and post-fix real-device TUN verification is still in progress.
- **Licenses (v0.5.7)** — NetMode is MIT-licensed and its dependencies are commercial-safe: [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) lists every third-party component (gVisor and `google/btree` Apache-2.0, Go `x/*` BSD-3-Clause, `golang.zx2c4.com/wintun` MIT, .NET 8 runtime MIT, ShadowWhisperer BlockLists **Unlicense / public domain**) and records **zero GPL, AGPL, LGPL or non-commercial (NC) dependencies**. Since v0.5.3 the built-in ad blocklist is an embedded snapshot of ShadowWhisperer BlockLists under The Unlicense; copyleft or non-commercial lists (AdGuard DNS filter GPL-3.0, HaGeZi GPL-3.0, OISD, StevenBlack/hosts with CC BY-NC-SA components) were deliberately excluded; v0.5.6's runtime blocklist refresh uses only the same four ShadowWhisperer Unlicense raw URLs and adds **zero new dependencies**. Since v0.5.1 the installer bundles the exact, unmodified official signed `wintun.dll` 0.14.1 with its license text (`WINTUN_LICENSE.txt`); the Wintun Prebuilt Binaries License is reproduced in the notices. v0.5.7 adds the **LeakCheck Public API** (a third-party lookup service, `https://leakcheck.io`) as an optional Email breach check destination: only the local SHA-256 hash of the address is sent, no LeakCheck code, library, SDK or data is bundled or linked, and the Go standard library (`crypto/sha256`, `net/http`) handles the request.
- Registry writes are per-user (`HKCU`), so no administrator rights are needed to use NetMode (the installer itself offers a per-user install).
- The update dialog only opens URLs under `https://github.com/anormal-kim/NetMode/`; any other URL is rejected.
- If `NetMode.exe` is killed hard while connected, the Windows proxy stays pointed at `127.0.0.1:<port>` until the next launch of NetMode (which restores it automatically) or until you clear it in Windows Settings → Network & Internet → Proxy.

---

## Roadmap

- [x] **v0.1** — Go core with three real modes (`doh`, `split`, `ech`) + Windows console executable + launch update check
- [x] **v0.2** — Embedded web desktop UI, embedded multi-size icon, `NetMode-Setup.exe` installer pipeline
- [x] **v0.3** — Native C# / .NET 8 WPF app (`windows-wpf/`) with onboarding, Connect screen, signature line morph + dash flow, settings drawer, system tray, safe automatic Windows system proxy with crash recovery, Go core process manager, `NetMode-Setup.exe` bundling `NetMode.exe` + `netmode-core.exe`, `windows-wpf-installer` CI job
- [x] **v0.3.1** — Hide to system tray on window close (`X` / `Alt+F4`) with a one-time balloon tip; single-click or double-click on the tray icon restores the window; tray `Exit` and Windows session end remain the only exits that stop the engine and restore the system proxy
- [x] **v0.4.0 (Android)** — native Kotlin app (`android/`) for Android 10+: `NetModeVpnService` (`VpnService` + `setHttpProxy`, Android 14+ `specialUse` foreground service) + the same Go core bound with **`gomobile bind`**, matching mobile UI (Welcome screen, signature line, Connect circle, mode pill, timer, menu sheet with settings, update check and Reset Welcome Screen), build workflow `android-build.yml`
- [x] **v0.4.1** — first **release-signed** Android APK (APK Signature Scheme v2, RSA 4096, certificate `CN=NetMode, O=NetMode, C=US`), plus a refreshed `NetMode-Setup.exe` from the same `main` commit
- [x] **v0.4.2 (Android)** — released as the latest `v0.4.2` GitHub release (release-signed `NetMode.apk` + refreshed `NetMode-Setup.exe` from the same commit): seamless edge-to-edge sky-blue navigation bar, Connect haptics, Quick Settings tile, 2×1 home screen widget, live latency (ms) indicator through the local proxy, up-to-date/update dialogs, and a persistent chronometer + Disconnect notification with clear-all protection
- [x] **v0.4.3** — released as the `v0.4.3` GitHub release (`NetMode.apk` versionCode 3, `NetMode-Setup.exe` 0.4.3, `NetMode-macOS.dmg` universal, `netmode_0.4.3_amd64.deb`, `netmode_0.4.3_arm64.deb`): core speed turbo (DNS TTL cache, parallel A + AAAA, Happy Eyeballs, tuned HTTP/2 pool, pooled 256 KiB buffers, 1 ms split delay), Light / Dark / System themes, launch-time auto-update check with off toggle, collapsed Advanced options, Windows version sync fix, Linux `.deb` packages, and the universal macOS disk image (`NetMode-macOS.dmg`, ad-hoc signed)
- [x] **v0.4.4** — released as the `v0.4.4` GitHub release for three platforms (Windows, Android, Linux): Linux `.deb` packages with a native **GTK 3 desktop GUI** (`netmode-gui`), version `0.4.4` on every platform, release-signed Android APK (`versionCode 4`, `versionName 0.4.4`), and macOS support sunset after v0.4.3 (legacy `NetMode-macOS.dmg` preserved in the v0.4.3 release)
- [x] **v0.5.0** — released as the `v0.5.0` GitHub release: full-device **TUN tunnel** engine (`core/tunnel`, gVisor Apache-2.0) shared by all three platforms — Android `VpnService` `0.0.0.0/0` TUN mode (default ON, automatic HTTP proxy fallback, `versionCode 5`, `versionName 0.5.0`, same release key), Linux `/dev/net/tun` `--tunnel` with `SO_MARK` loop avoidance, `/etc/resolv.conf` backup/restore and crash recovery plus the real-WSL `connect()`/`disconnect()` shadowing fix, Windows Wintun tunnel (optional official signed `wintun.dll` + Administrator, automatic fallback to System HTTP Proxy), and the commercial-safe `THIRD_PARTY_NOTICES.md` (zero GPL/AGPL/LGPL/NC). Real-device TUN runtime verification is still pending
- [x] **v0.5.1** — released as the `v0.5.1` GitHub release: Android/Linux TUN `Stop()` hang fixed (`SetNonblock` / `O_NONBLOCK`), Android Private DNS port 853 (DoT/DoQ) to the virtual DNS IP `10.0.0.2` rejected immediately with a TCP RST / dropped, DoH bootstrap IP fallback, Android `BestEffortProtect`, background persistence (`START_STICKY`, `stopWithTask="false"`, persistent notification), in-menu tunnel diagnostics, bundled official signed `wintun.dll` 0.14.1, and the in-app Administrator Permission dialog on Windows and Linux (`versionCode 7`, `versionName 0.5.1`, same release key)
- [x] **v0.5.2** — released as the `v0.5.2` GitHub release: Android **Bypass apps** (per-app split tunneling without `QUERY_ALL_PACKAGES`), **real-time DNS switching** (`AutoDNS`, default ON, races Cloudflare / Google / Quad9 directly from the device, live resolver URL + latency readout on Android), **randomized TLS split pattern** (`RandomSplit`, default ON), **stale-while-revalidate** DNS cache, **DoH prewarm** on connect, F-Droid metadata (`fastlane/metadata/android/en-US/`) and `android/FDROID.md`; Windows and Linux enable AutoDNS and RandomSplit by default in the core (desktop UI toggles followed in v0.5.3) (`versionCode 8`, `versionName 0.5.2`, same release key)
- [x] **v0.5.3** — released as the `v0.5.3` GitHub release: built-in **Ad & tracker blocking** (default ON in Advanced options on Android, Windows and Linux; embedded offline ShadowWhisperer BlockLists snapshot — 200,118 domains, 1.36 MiB gzip, Unlicense — matched by NetMode's MIT `core/adblock.go`, `0.0.0.0` / `::` TTL 60, live **Blocked: N** counter), **three speed optimizations** (TUN MTU 16,384 + pooled buffers, 4 MB socket buffers + `TCP_NODELAY` + GC tuning, Happy Eyeballs 8 ms grace window: revisit 30.37 ms → 0.002 ms, cold 61.1 ms → 38.9 ms), **English · Korean · Japanese** on all three platforms with a two-step onboarding and Language picker, **desktop Advanced options parity** (Real-time DNS switching with `● Live` readout, Random split pattern, Ad & tracker blocking) and the Linux GTK 3 responsive layout (`versionCode 9`, `versionName 0.5.3`, same release key)
- [x] **v0.4+ tunneling (shipped in v0.5.0)** — full-device coverage for games and non-proxy-aware apps arrived as the userspace gVisor TUN tunnel instead of a kernel-mode WFP driver
- [x] **v0.5.4** — released as the `v0.5.4` GitHub release: one-tap **Protection self-check** in the Menu (0–100, four live checks worth 25 points each — DoH, SNI Split / ECH, local ad-block probe, honest tunnel / proxy scope — EN/KO/JA on Android, Windows and Linux), **auto-reconnect on network switches** (Android `NetworkCallback` NOT_VPN + 500 ms debounce, `ResetAndRace` DNS re-race, tunnel-core restart on a duplicated TUN descriptor keeping the VPN interface; desktop interface-change watcher), Windows WPF CTA & nav fixes (squished Continue button, translated `home` / `menu` tabs), unified **"You can change this anytime in Menu."** hint, core `ResetAndRace` / `Probe` / `ProbeBlocklist` / `ProbeAdBlock`, CLI `--adblock-probe` and richer `STATUS` JSON (`versionCode 10`, `versionName 0.5.4`, same release key)
- [x] **v0.5.5** — released as the `v0.5.5` GitHub release: **Live stats mini graph** (in-memory DNS / ads / allowlist counters, DNS response-time sparkline and blocked-ads bar chart on Android Canvas, Windows WPF `DrawingContext` and Linux GTK 3 Cairo; `DNS · ads · ms` summary row; zero browsing history saved) and **ad-block allowlist — Allowed sites** (apex / subdomain matching, applied live with no reconnect through `Mobile.setAdBlockAllowlist` and the authenticated loopback `X-NetMode-Token` control endpoint, `--adblock-allow`, `ad_block_allowlist`), full EN/KO/JA strings on all three platforms (`versionCode 11`, `versionName 0.5.5`, same release key)
- [x] **v0.5.7** — released as the latest `v0.5.7` GitHub release: **Email breach check** (menu entry right above Advanced options on Android, Windows and Linux; email trimmed, lower-cased and SHA-256 hashed locally in `core/breach.go`; only the 64-character hash sent to the LeakCheck Public API; plaintext never sent, stored or logged; clickable **Powered by LeakCheck** link to https://leakcheck.io in every dialog; CLI `--breach-check`, loopback `POST /breach-check`, Android `Mobile.checkEmailBreachJSON`), **ad-block category lock** (Ads / Tracking / Malware & Scam switches dim to opacity 0.45 and lock while the master Ad & tracker blocking switch is OFF, preserving saved states), **Android non-blocking battery optimization prompt on launch** (Later / Allow, once per app session), EN/KO/JA strings, zero new third-party dependencies (`versionCode 13`, `versionName 0.5.7`, same release key as v0.4.1–v0.5.6)
- [x] **v0.5.6** — released as the `v0.5.6` GitHub release: **deep CNAME cloaking inspection** (CNAME chain followed, hidden tracker targets blocked, allowed sites never blocked through their chain, wire + JSON DoH paths), **Recent blocks** log (last 100 in memory, one-tap Allow applied live), **Ads / Tracking / Malware & Scam** category switches, **My Blocklist** custom denylist, **Check blocklist updates** (four ShadowWhisperer Unlicense raw files, validated, atomic, offline fallback, 24 h Android background check, `--refresh-blocklist`), **IPv6 ENETUNREACH fast-fail** (45 s unreachable window, empty AAAA NOERROR, IPv4 untouched), **crash recovery** on Windows and Linux (`session-marker.json` + `--recover`, run automatically by WPF and GTK 3), **Android battery optimization exemption shortcut** (`REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`), EN/KO/JA strings, zero new dependencies (`versionCode 12`, `versionName 0.5.6`, same release key)
- [ ] **Later** — post-fix real-device TUN verification and tuning (physical Android device, Windows with `wintun.dll`, Linux kernel TUN), optional WireGuard remote-tunnel mode (deferred; not part of v0.5.7)
---

## License

[MIT](LICENSE) © 2026 anormal-kim

Third-party components and their licenses are listed in [`THIRD_PARTY_NOTICES.md`](THIRD_PARTY_NOTICES.md) (commercial-safe: no GPL, AGPL, LGPL or non-commercial dependencies).
