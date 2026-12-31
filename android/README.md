# NetMode for Android

Native Android app (Kotlin + AndroidX, `minSdk 26`, `targetSdk 35`, `versionCode 13`, `versionName 0.5.7`) that brings NetMode's three modes — **DoH**, **SNI Split** and **ECH** — to Android phones through a `VpnService`, backed by the same Go core (`../core`) that the Windows app uses, bound with `gomobile bind`.

Since **v0.5.0** the default data path is a **full-device TUN tunnel**: `NetModeVpnService` builds a real `0.0.0.0/0` (+ `::/0`) `VpnService` interface and hands its descriptor to the Go userspace engine (`core/tunnel`, gVisor Apache-2.0 netstack). DNS is answered through the cached DoH resolver (`10.0.0.2`), TCP is re-dialed through protected sockets with the selected mode, and non-53 UDP is relayed. A **Full-device tunnel** switch in **Advanced options** turns it off, and if the tunnel cannot start NetMode falls back automatically to the v0.4 system HTTP proxy mode. Since **v0.5.1** the TUN descriptor is non-blocking (`syscall.SetNonblock`) so Disconnect returns promptly, private DNS probes (DoT TCP/853, DoQ UDP/853) to the virtual DNS address `10.0.0.2` are rejected immediately so Android falls back to port 53 / cached DoH, the tunnel keeps running when the app is swiped from Recents (`stopWithTask="false"`, `START_STICKY`, persistent notification), and **Advanced options** shows a compact memory-only diagnostic line. Since **v0.5.2** **Advanced options** also holds **Bypass apps** (per-app split tunneling), the **Real-time DNS switching** switch (default ON, with a live readout of the winning resolver URL and latency in place of the DoH URL field) and the **Random split pattern** switch (default ON), and the app ships F-Droid metadata (`fastlane/metadata/android/en-US/`, `FDROID.md`). Since **v0.5.3** **Advanced options** also holds the **Ad & tracker blocking** switch (default ON, with a live **Blocked: N** counter; an embedded offline snapshot of ShadowWhisperer BlockLists — 200,118 domains, 1.36 MiB gzipped — under The Unlicense / public domain) and the **Language** picker (**System / English / Korean / Japanese**), the onboarding has a language step after **Let's Go**, and the app picks up the three core speed optimizations (TUN MTU 16,384 with pooled buffers, 4 MB socket buffers + `TCP_NODELAY` + GC tuning, Happy Eyeballs with an 8 ms grace window). Since **v0.5.6** **Advanced options** also adds the **Recent blocks** dialog (last 100 blocked queries kept in memory, one-tap **Allow**), the **Ads** / **Tracking** / **Malware & Scam** category switches, **My Blocklist**, **Check blocklist updates** (plus a throttled background check at most once every 24 hours) and the **Battery optimization exemption** shortcut, and the core adds deep **CNAME cloaking inspection** and IPv6 `ENETUNREACH` fast-fail. Since **v0.5.7** the Menu's **Email breach check** button sits directly above **Advanced options** (`EmailBreachDialog.kt` via `Mobile.checkEmailBreachJSON(email)` — the email is trimmed, lower-cased and SHA-256 hashed locally, only the 64-character hash is sent to the LeakCheck Public API, and every dialog shows a clickable **Powered by LeakCheck** link to https://leakcheck.io), the three ad-block category switches dim (opacity 0.45) and lock while **Ad & tracker blocking** is OFF (`applyCategoryLockState()`, saved category states preserved), and a non-blocking **battery optimization prompt on launch** (`maybeShowBatteryPrompt()`, **Later** / **Allow**, once per app session, skipped when already exempt or during the welcome) asks for the exemption.

The UI mirrors the desktop app: first-launch **Welcome to Net. MODE** screen, sky-blue main screen with the `NET. Mode` mark, the signature line that morphs from an arch into a flowing mint dashed line, the circular **Connect** button (with haptic feedback), the mode pill (`DoH` / `SNI Split` / `ECH`), the live `00:00:00` timer with a live latency label (`· 42 ms`), and the `home` / `menu` bottom bar over an edge-to-edge transparent system navigation bar that continues the sky-blue gradient with no white stripe. A **Light / Dark / System** theme switch keeps the sky-blue default, adds the sky-night palette, or follows the device setting. The menu is built for everyday users — Theme, updates, About and links up front, with all technical controls in one collapsed **Advanced options** section — and a silent launch-time update check (with an **Auto-check updates on launch** toggle) only speaks up when a newer version exists. A Quick Settings tile (`NetModeTileService`) and a 2×1 home screen widget (`NetModeWidgetProvider`) show and toggle the connection. The app is available in **English, Korean and Japanese** (system-language default with a manual Language picker) and stores nothing but its own settings on the device.

---

## How it works (honest scope)

```text
Path 1 (default, v0.5.0, fixed in v0.5.1, privacy in v0.5.2, ad blocking & speed in v0.5.3, CNAME inspection & categories in v0.5.6, email breach check & category lock in v0.5.7): Full-device TUN tunnel
Every app except Bypass apps (TCP, UDP, DNS) ──▶ VpnService TUN 0.0.0.0/0 + ::/0, DNS 10.0.0.2
        ──▶ core/tunnel userspace engine (via gomobile AAR)
              ├─ DNS (UDP/TCP 53) ──▶ cached DoH resolver (real-time DNS switching: fastest of Cloudflare, Google, Quad9 | doh | split | ech)
              ├─ blocked domains (Ad & tracker blocking, v0.5.3, default ON) ──▶ 0.0.0.0 / :: (TTL 60, live Blocked counter)
              ├─ port 853 to 10.0.0.2 ──▶ TCP RST immediately / UDP dropped (Private DNS falls back to 53)
              ├─ TCP ──▶ protected sockets, re-dialed with doh | split | ech
              └─ non-53 UDP (games, QUIC, voice) ──▶ protected sockets (60 s idle)
Bypass apps (v0.5.2) ──▶ addDisallowedApplication ──▶ connect directly, outside the VPN

Path 2 (fallback / switch OFF): System HTTP proxy
Apps that follow the Android HTTP proxy ──▶ 127.0.0.1:<port> Go proxy ──▶ doh | split | ech
VpnService.Builder.setHttpProxy(ProxyInfo.buildDirectProxy("127.0.0.1", port))   (Android 10 / API 29+)
+ unused /32 route into the TUN (packets are drained and discarded)
```

- **Path 1 — full-device TUN tunnel (default ON in v0.5.0, fixed in v0.5.1, privacy upgrades in v0.5.2, ad blocking & speed in v0.5.3).** `NetModeVpnService` builds a `VpnService` TUN interface with `addAddress("10.0.0.1", 24)` + `addAddress("fd00::1", 64)`, `addRoute("0.0.0.0", 0)` + `addRoute("::", 0)`, DNS `10.0.0.2`, MTU 16,384 (v0.5.3; the HTTP proxy fallback keeps 1,500) and LAN route exclusions on Android 13+ (`excludeRoute`), excludes NetMode itself with `addDisallowedApplication`, sets the TUN fd non-blocking, and passes it to the Go engine (`core/tunnel`). Every TCP/UDP flow and DNS query from every app enters the TUN — except apps on the **Bypass apps** list (v0.5.2), which are excluded with `addDisallowedApplication` in both the TUN builder and the HTTP proxy fallback builder: DNS is answered through NetMode's cached DoH resolver (filtered by the built-in blocklist when **Ad & tracker blocking** is on), TCP is re-dialed through protected sockets (with SNI split / ECH checks in those modes), non-53 UDP is relayed with idle cleanup, and TCP/853 or UDP/853 probes to the virtual DNS address `10.0.0.2` are rejected immediately (TCP RST / dropped) without dialing so Android Private DNS falls back to port 53. Port 853 to any other address is untouched. NetMode is **not a remote VPN**: the tunnel terminates locally on the device and does not change your public IP.
- **Path 2 — system HTTP proxy fallback (the v0.4 behavior).** When the **Full-device tunnel** switch is OFF, or the TUN fails to start, `NetModeVpnService` calls `VpnService.Builder.setHttpProxy(...)` (API 29+) so Android offers `127.0.0.1:<port>` as the HTTP proxy of the VPN network and routes only an unused reserved `/32` (`198.51.100.0/32`) into the TUN, drained and discarded. In this mode only proxy-aware HTTP stacks — Chrome, WebView, `HttpURLConnection`, OkHttp and most SDKs — use NetMode; apps that ignore the Android HTTP proxy setting (many games, raw-socket tools, custom network stacks and QUIC/HTTP-3-only traffic) connect directly, and system DNS is not captured. The status line says `System HTTP proxy (full-device tunnel unavailable) · 127.0.0.1:<port>` after an automatic fallback.
- **Engine sockets are protected.** Every outbound socket the Go core opens is passed through a `Protector` callback into `VpnService.protect(fd)`, so the engine's own traffic always bypasses the VPN interface. Since v0.5.1 the tunnel runs with `BestEffortProtect`: a refused `protect(fd)` is counted in diagnostics but does not abort the dial (NetMode already excludes itself with `addDisallowedApplication`).
- **Modes** are exactly the Go core's modes:
  - `DoH` — resolve the hostname through DNS-over-HTTPS (RFC 8484 wire format, `application/dns-message`) and dial the resolved IP directly.
  - `SNI Split` — split the TLS ClientHello across TCP write segments (`split size` 2–64, default 2 cuts inside the SNI hostname). Since v0.5.2 the **random split pattern** (default ON) varies the cut points inside the SNI, the chunk count (2–4 for the default split size 2) and adds only a sub-millisecond timing jitter (0–249 µs since v0.5.8) on top of the split delay while reassembling the ClientHello byte for byte; turn it off for the deterministic split.
  - `ECH` — look up HTTPS/SVCB records for ECH advertisement, then connect with standard TLS (it reports the advertisement; it does not perform the encrypted ECH handshake).
- **Android 10+ is required for either data path.** Both the TUN `VpnService` builder path and `setHttpProxy` need API 29. The app installs on Android 8.0+ (API 26) but `Connect` explains that it needs Android 10 or newer on older devices.
- **Bypass apps (per-app split tunneling, v0.5.2)** — a searchable list of launchable apps (`BypassAppsDialog.kt`; bypassed apps first, then alphabetical, optional **Show system apps**, **Clear all** / **Done**), persisted in private `SharedPreferences` (`bypassed_packages`) and applied with `addDisallowedApplication` in both tunnel builders. Changing the list while connected offers **Reconnect** to apply. The manifest declares only a narrow `<queries>` `MAIN`/`LAUNCHER` filter — **no `QUERY_ALL_PACKAGES`** permission. Apps on the list skip NetMode and connect directly.
- **Real-time DNS switching (v0.5.2, default ON)** — the **Real-time DNS switching** switch in **Advanced options** (`auto_dns_switch`) turns on `AutoDNS` in the core: it races Cloudflare, Google and Quad9 directly from the device, keeps the fastest winner, fails over on failure and re-races slowly. While ON, the DoH URL field becomes a read-only live readout (`● Live · <name> · <ms>`) refreshed every 1.5 s while connected; turn it OFF to pin the editable DoH URL (Cloudflare by default).
- **Random split pattern (v0.5.2, default ON)** — the **Random split pattern** switch in **Advanced options** (`random_split_pattern`) is wired to `Config.RandomSplit` in the core.
- **Stale-while-revalidate DNS cache and DoH prewarm (v0.5.2)** — the Go core serves expired DNS entries immediately inside a bounded grace window while one deduplicated background refresh updates them, and warms the DoH pool / pinned URL asynchronously on connect and seeds the fastest resolver and its RTT.
- **Ad & tracker blocking (v0.5.3, default ON)** — the **Ad & tracker blocking** switch in **Advanced options** (`ad_block_enabled`) is wired to `Config.AdBlock` in the core. The blocklist is an embedded offline snapshot of the ShadowWhisperer BlockLists `Ads`, `Tracking`, `Malware` and `Scam` lists (200,118 unique domains, 1.36 MiB gzipped, The Unlicense / public domain) matched by NetMode's own MIT Go engine (`core/adblock.go`): blocked `A` answers return `0.0.0.0` and blocked `AAAA` answers return `::` with TTL 60. The app shows a live **Blocked: N** counter under the switch while connected.
- **Languages (v0.5.3)** — **English, Korean and Japanese** string resources (`values`, `values-ko`, `values-ja`); `AppLocale.kt` applies the saved `app_language` preference (`system` / `en` / `ko` / `ja`) before the activity attaches, so the **Language** picker in **Advanced options** switches the interface immediately. The onboarding is two steps since v0.5.3: the Welcome screen with **Let's Go**, then the language picker.
- **Speed (v0.5.3)** — the TUN interface MTU is 16,384 with pooled relay/UDP buffers in the core; relay sockets request 4 MB buffers with `TCP_NODELAY` and keep-alive; Happy Eyeballs waits only an 8 ms grace window for the second address family (slow IPv6 keeps filling the cache in the background).
- **Protection self-check & auto-reconnect (v0.5.4)** — **Check protection** in the Menu runs a live scored check out of 100 (`ProtectionCheck.kt`: encrypted DNS / DoH with the winning resolver and RTT, SNI protection (Split / ECH) with the random split state, a local-only ad-block probe against `doubleclick.net` with zero network traffic, and the honest leak & tunnel scope — tunnel 25, proxy fallback 15, disconnected 0), localized in English / Korean / Japanese. `NetModeVpnService` watches the underlying network with `ConnectivityManager.NetworkCallback` (`NET_CAPABILITY_INTERNET` + `NET_CAPABILITY_NOT_VPN`): after a 500 ms debounce it calls `Mobile.resetAndRaceDNS()` and, if the Go tunnel socket dropped, restarts the tunnel core on a duplicated TUN descriptor while the original descriptor stays open, so the VPN interface and notification survive a Wi-Fi ↔ mobile data switch.
- **Live stats mini graph (v0.5.5)** — the **Live stats** button in the Menu and the compact summary row (`DNS N · ads N · N ms`) open `StatsDialog.kt`, which shows **Total DNS**, **Ads Blocked** and **Allowed Exceptions**, a **DNS response time (ms)** sparkline and an **Ads blocked (last 2 min)** bar chart drawn on Android `Canvas` (`StatsCharts.kt`, layout `dialog_stats.xml`). Data comes from `Mobile.getStatsJSON()` (the core's in-memory `LiveStats`: total queries, blocked ads, allowlist exceptions, last 24 DoH RTT samples, 24 five-second blocked buckets) — **kept in memory only, zero browsing history saved**, nothing on disk, reset when the session or app closes.
- **Ad-block allowlist — Allowed sites (v0.5.5)** — **Advanced options → Allowed sites (ad-block exceptions)** (`AllowlistDialog.kt`, layout `dialog_allowlist.xml`) manages exception domains through `Mobile.setAdBlockAllowlist(csv)` / `Mobile.getAdBlockAllowlist()`. Matching is normalized on the domain boundary (allowing `example.com` also allows `sub.example.com`), exceptions win over the blocklist and are counted as allowlist exceptions, and changes are pushed to the running tunnel engine **immediately with no reconnect**. The list is stored in private SharedPreferences, and all new strings are localized in English, Korean and Japanese (`values`, `values-ko`, `values-ja`).
- **Deep CNAME cloaking inspection (v0.5.6)** — the Go core follows the CNAME chain of every DNS answer it resolves and blocks the query when any CNAME target is on the blocklist or in **My Blocklist** (allowed sites are never blocked through their chain). Recent blocks shows the matched target as `host · via CNAME → target`. It inspects DNS answers only — no HTTPS interception.
- **Recent blocks log with one-tap Allow (v0.5.6)** — `BlockedLogDialog.kt` lists the last **100** blocked queries of this session, newest first, with domain, category (Ads / Tracking / Malware & Scam / My Blocklist / CNAME), CNAME target and time, fed by `Mobile.getBlockedLogJSON()` (cleared with `Mobile.clearBlockedLog()`). Each row's **Allow** button adds the domain to Allowed sites live (`Mobile.addAdBlockAllow`). The ring buffer is kept **in memory only**, never written to disk, and cleared on disconnect.
- **Blocklist categories, My Blocklist and blocklist updates (v0.5.6)** — the **Ads** / **Tracking** / **Malware & Scam** switches (`ad_block_ads`, `ad_block_tracking`, `ad_block_malware` in SharedPreferences, all on by default) call `Mobile.setAdBlockCategoriesJSON` and apply immediately (cached DNS answers are flushed). **My Blocklist** (`ad_block_custom_blocklist`) is a custom denylist with subdomain matching, applied live through `Mobile.setCustomBlocklist` / `addCustomBlock` / `removeCustomBlock`. **Check blocklist updates** calls `Mobile.refreshBlocklist()` — it downloads the four ShadowWhisperer BlockLists raw files (Unlicense), validates them and saves the merged list atomically in the app's private files directory (`Mobile.setDataDir(filesDir)`); offline or on any error the bundled 200,118-domain list keeps working. The VPN service also calls `Mobile.maybeRefreshBlocklist()` at start (at most once every 24 hours) and pushes the saved categories / My Blocklist into the core.
- **IPv6 `ENETUNREACH` fast-fail (v0.5.6, shared core)** — on IPv4-only networks a failed IPv6 dial marks IPv6 unreachable for 45 seconds; further IPv6 dials fail fast with no repeated UDP 443 dial errors, AAAA gets an empty NOERROR while active, IPv4 is untouched, and the block lifts on TTL expiry / IPv6 success / network change.
- **Battery optimization exemption shortcut (v0.5.6)** — an **Advanced options** row shows *Already unrestricted* or *Tap to allow background VPN* and opens the system exemption dialog in one tap (falling back to the battery optimization settings screen), refreshing every time the app resumes. The manifest declares the standard `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS` permission.
- **Email breach check — Powered by LeakCheck (v0.5.7)** — a new **Email breach check** button (`btnEmailBreach`, `EmailBreachDialog.kt`) sits in the Menu directly above **Advanced options**, visible without expanding it. It calls `Mobile.checkEmailBreachJSON(email)`, which trims and lower-cases the address, hashes it with **SHA-256 on the device** and sends only the 64-character hex hash to the LeakCheck Public API (`https://leakcheck.io/api/public?check=<hash>`); the plaintext address is never sent, never stored and never logged. The dialog shows *No breaches found* or the breach count with exposed fields and breached sites (up to 50), maps errors (`invalid_email`, `rate_limited`, `network`, `timeout`, `server`, `http_error`, `invalid_response`, `api_error`) to localized messages, and always shows a clickable **Powered by LeakCheck** link to `https://leakcheck.io`. Strings are in English, Korean and Japanese.
- **Ad-block category lock (v0.5.7)** — while the master **Ad & tracker blocking** switch is OFF, the **Ads** / **Tracking** / **Malware & Scam** switches dim (`alpha = 0.45f`) and are disabled, and the caption *"Turn on Ad & tracker blocking to use category settings"* (`tvBlockCategoriesLocked`) appears via `applyCategoryLockState()`. Saved category states are not modified and come back exactly as they were when the master switch is turned on again.
- **Battery optimization prompt on launch (v0.5.7)** — `maybeShowBatteryPrompt()` runs from `onResume()`: when the welcome is finished and NetMode is not yet exempt from battery optimization, a non-blocking dialog with **`Later`** (just dismisses it; the app stays fully usable) and **`Allow`** (the existing `requestBatteryExemption()` system dialog, with settings fallback) is shown at most **once per app session** (`batteryPromptHandled`), so dismissing it never loops. It uses only the standard `REQUEST_IGNORE_BATTERY_OPTIMIZATIONS` opt-in — store / F-Droid friendly — and is skipped entirely when already exempt.
- **Honest testing note.** The tunnel engine is covered by Go unit tests (`core/tunnel/tunnel_test.go`), the APK is built and signature-verified in CI, and the fallback path is the proven v0.4 code. Real-device testing on a physical Android phone found the v0.5.0 issues that v0.5.1 fixes (TUN `Stop()` hang and the Private DNS `10.0.0.2:853` dial timeout); post-fix verification on a physical device is **still in progress**.
- **Foreground service** — `NetModeVpnService` declares foreground service type `specialUse` (subtype `vpn`, with `FOREGROUND_SERVICE_SPECIAL_USE`), and shows a persistent ongoing notification (`FLAG_NO_CLEAR | FLAG_ONGOING_EVENT`, not auto-cancel) with the active mode, a live chronometer and a **Disconnect** action; if the notification is dismissed while the VPN is still connected it re-posts itself once (guarded against tight loops). Since v0.5.1 the service declares `android:stopWithTask="false"`, returns `START_STICKY` while running, and `onTaskRemoved` keeps the tunnel and notification alive when the app is swiped from Recents; a stop timeout is reported honestly as an error state instead of a false `DISCONNECTED`.
- **Quick Settings tile** — `NetModeTileService` (`BIND_QUICK_SETTINGS_TILE`, monochrome `ic_qs_netmode`) shows `Connected · <mode>` / `NetMode` with `STATE_ACTIVE` / `STATE_INACTIVE`; tapping stops the VPN when connected, starts it directly when VPN consent is already granted, or opens `MainActivity` to request consent.
- **Home screen widget** — `NetModeWidgetProvider` renders a 2×1 sky-blue pill (`res/layout/widget_netmode.xml`, `res/xml/netmode_widget_info.xml`) with the logo, `NetMode · <mode>` and `Connected` / `Tap to connect`; it is refreshed whenever the service changes state and toggles the VPN on tap (or opens the app for consent).
- **Live latency indicator** — while connected and foregrounded, the main screen probes `https://cp.cloudflare.com/generate_204` every 20 s with a 4 s timeout — through the active local proxy (`127.0.0.1:<port>`) in the HTTP proxy fallback, or directly through the tunnel when the full-device tunnel is active — shows `· <ms> ms` beside the timer and falls back to `· -- ms` on failure; probing stops immediately on disconnect or when the app is backgrounded, and nothing is logged.
- **Haptics** — the Connect / Disconnect action and mode changes trigger light tactile feedback (`HapticFeedbackConstants.CONFIRM` on API 30+, `VIRTUAL_KEY` fallback).
- **Clean cleanup** — pressing **Disconnect** (in the app, in the notification, from the tile or widget), revoking the VPN in system settings or choosing another VPN stops the Go engine, closes the TUN file descriptor, removes the notification and resets the state. Since v0.5.1 swiping the app away from Recents keeps the tunnel and its notification running until **Disconnect** or system revocation.
- **Changing mode or settings while connected** restarts the engine in place with the new settings.
- **No logs, no telemetry.** Settings live in a private `SharedPreferences` file and are excluded from cloud backup and device transfer. The only requests the app itself makes are the GitHub release check — manual via **Check for updates**, and a silent launch-time check when **Auto-check updates on launch** is on (`https://api.github.com/repos/anormal-kim/NetMode/releases/latest`, user agent `NetMode-Android/<version>`) — and the latency probe through the local proxy; a release page is only opened for `https://github.com/anormal-kim/NetMode/...` URLs.

---

## Project layout

```text
android/
├── app/                             # Android application module (namespace com.netmode.app)
│   ├── build.gradle.kts             # compileSdk 35, minSdk 26, targetSdk 35, versionCode 13, versionName 0.5.7
│   ├── proguard-rules.pro
│   └── src/main/
│       ├── AndroidManifest.xml      # INTERNET, FOREGROUND_SERVICE(_SPECIAL_USE), POST_NOTIFICATIONS, REQUEST_IGNORE_BATTERY_OPTIMIZATIONS, VpnService, Quick Settings tile, widget
│       ├── java/com/netmode/app/
│       │   ├── MainActivity.kt          # welcome, home, menu sheet, update check, timer, latency probe, haptics
│       │   ├── BypassAppsDialog.kt      # searchable per-app bypass picker (launchable apps, no QUERY_ALL_PACKAGES)
│       │   ├── AppLocale.kt             # v0.5.3 language override (System / English / Korean / Japanese)
│       │   ├── StatsDialog.kt / StatsCharts.kt # v0.5.5 Live stats dialog (Canvas sparkline + blocked-ads bar chart) from Mobile.getStatsJSON()
│       │   ├── AllowlistDialog.kt       # v0.5.5 Allowed sites dialog (Mobile.setAdBlockAllowlist / getAdBlockAllowlist, applied live)
│       │   ├── BlockedLogDialog.kt      # v0.5.6 Recent blocks dialog (last 100 blocked queries, one-tap Allow, CNAME target)
│       │   ├── EmailBreachDialog.kt     # v0.5.7 Email breach check dialog (LeakCheck, local SHA-256 hash, clickable "Powered by LeakCheck" link)
│       │   ├── ProtectionCheck.kt       # v0.5.4 one-tap Protection self-check dialog (four live checks, 0–100)
│       │   ├── NetModeVpnService.kt     # VpnService 0.0.0.0/0 TUN engine (default) + setHttpProxy fallback + persistent foreground notification
│       │   ├── NetModeTileService.kt    # Quick Settings tile
│       │   ├── NetModeWidgetProvider.kt # 2x1 home screen widget
│       │   ├── NetModeConfig.kt         # SharedPreferences settings (mode, tunnel mode, theme, DoH URL, auto DNS, random split, ad block, ad-block categories, My Blocklist, app language, bypass apps, split size/delay, port, auto-update)
│       │   ├── NetModeState.kt          # connection state shared by service and UI
│       │   ├── SignatureLineView.kt     # arch <-> flowing mint dashed line (560 x 262 geometry)
│       │   ├── ConnectButtonView.kt     # frosted circle, mint ring, pulse rings, labels
│       │   ├── SkyBackgroundView.kt     # sky-blue gradient + radial washes
│       │   └── UpdateChecker.kt         # GitHub latest-release check + semver compare
│       └── res/                     # layouts (incl. dialog_stats.xml, dialog_allowlist.xml; the v0.5.6 Recent blocks / My Blocklist and the v0.5.7 Email breach check dialogs are built in code), drawables, values / values-ko / values-ja strings, adaptive launcher icons, notification icon
├── bind/                            # Go module: gomobile binding of ../core (package mobile)
│   ├── go.mod / go.sum              # requires golang.org/x/mobile (gobind tool) + ../core via replace
│   └── mobile/mobile.go             # proxy Start / Stop / IsRunning + tunnel StartTunnel / StopTunnel / IsTunnelRunning / TunnelStats / Version / defaults + Protector + v0.5.5 GetStatsJSON / SetAdBlockAllowlist / GetAdBlockAllowlist + v0.5.6 setAdBlockCategoriesJSON / setCustomBlocklist / getBlockedLogJSON / clearBlockedLog / refreshBlocklist / maybeRefreshBlocklist / getBlocklistStatusJSON + v0.5.7 checkEmailBreachJSON
├── scripts/build-core-aar.sh        # gomobile bind -> app/libs/netmode.aar
├── gradle/wrapper/                  # Gradle 8.11.1 wrapper
└── .gitignore                       # app/libs/*.aar is generated, not checked in
```

The Go binding lives in its own module so `core/go.mod` stays scoped to the core (standard library plus the Apache-2.0 gVisor netstack used by `core/tunnel`; see [`../THIRD_PARTY_NOTICES.md`](../THIRD_PARTY_NOTICES.md)).

---

## Building

Requirements:

- JDK 17
- Go 1.26+ (the `android/bind` module declares the `gobind` tool)
- Android SDK: platform 35, build-tools 35.0.0, NDK r27 (`27.0.12077973`)
- `gomobile`, pinned to the version the project was built and tested with:

```bash
go install golang.org/x/mobile/cmd/gomobile@v0.0.0-20261210021432-8278c22f72ca
export ANDROID_HOME=/path/to/android-sdk
export ANDROID_NDK_HOME=$ANDROID_HOME/ndk/27.0.12077973
```

Steps (from the `android/` directory):

```bash
# 1. Prepare gomobile's gobind for the bind module (once)
(cd bind && gomobile init && go test ./... -count=1)

# 2. Build the Go core as an Android library (app/libs/netmode.aar)
./scripts/build-core-aar.sh

# 3. Build the APKs
./gradlew assembleDebug      # app/build/outputs/apk/debug/app-debug.apk   (debug-signed, installable)
./gradlew assembleRelease    # app/build/outputs/apk/release/app-release-unsigned.apk
                             #   (app-release.apk, signed, when ANDROID_KEYSTORE_PATH,
                             #    ANDROID_KEYSTORE_PASSWORD, ANDROID_KEY_ALIAS and
                             #    ANDROID_KEY_PASSWORD are set)
```

The debug APK is signed with the standard Android debug key and can be installed directly (`adb install` or copying it to the phone).

### Release signing

No keystore or password is stored in the repository. Release signing is read only from environment variables (`ANDROID_KEYSTORE_PATH`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`); when any of them is missing, or the keystore file does not exist, the release variant simply stays unsigned.

The `v0.4.1` release is the first **release-signed** APK, and the latest released `v0.5.7` APK (`versionCode 13`, `versionName 0.5.7`) is signed with the same release key — so v0.5.7 installs in place over v0.4.1 through v0.5.6. It is signed with **APK Signature Scheme v2** using a 4096-bit RSA key. The self-signed public certificate is:

- Distinguished Name: `CN=NetMode, O=NetMode, C=US`
- SHA-256 fingerprint: `58:06:E8:B6:AA:B5:BF:BA:92:3D:22:1A:C5:24:1D:05:6E:4A:D3:23:D0:DD:43:36:82:3A:E6:AC:7C:1A:1C:77`

You can check an APK yourself with `apksigner verify --verbose --print-certs NetMode.apk` (or a file manager that shows APK signatures). Because the earlier `v0.4.0` `NetMode.apk` was debug-signed, **uninstall it once before installing a release-signed APK (`v0.4.1` or later)** — Android refuses to update an app across a signing-certificate change. Releases from `v0.4.1` on use the same release key, so the one-time uninstall is not needed again.

### CI

`.github/workflows/android-build.yml` (distributed as `NetMode-android-workflow.yml` at the repository root of the release notes when a token cannot push workflow files) runs the same steps on `ubuntu-latest` and uploads the **`netmode-apk`** artifact:

- **When the signing secrets are configured** (`ANDROID_KEYSTORE_BASE64`, `ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`): the keystore is decoded to a temporary runner file, the release build is signed, `apksigner verify --verbose --print-certs` verifies the signature in CI, the temporary keystore is deleted, and the artifact contains:
  - `NetMode.apk` — the **release-signed**, directly installable build
  - `NetMode-debug.apk` — the debug-signed build
- **Without the signing secrets** (forks, pull requests): `NetMode.apk` is the debug-signed fallback, alongside `NetMode-release-unsigned.apk` (unsigned release build).

---

## Privacy

- No analytics, no crash reporting, no remote logging.
- Settings (`mode`, `tunnel_mode`, `theme_mode`, `doh_url`, `auto_dns_switch`, `random_split_pattern`, `ad_block_enabled`, `ad_block_ads`, `ad_block_tracking`, `ad_block_malware`, `ad_block_custom_blocklist`, `app_language`, `bypassed_packages`, `split_size`, `split_delay_ms`, `proxy_port`, `auto_update_check`, `welcome_completed`) are stored in the app's private `SharedPreferences` and excluded from backups. `tunnel_mode`, `auto_dns_switch`, `random_split_pattern` and `ad_block_enabled` default to `true` (full-device tunnel, real-time DNS switching, random split pattern, ad & tracker blocking); `app_language` defaults to `system`.
- With real-time DNS switching on (default), the device contacts the public DoH endpoints of Cloudflare, Google and Quad9 directly; no NetMode-operated relay is involved, and turning the switch off pins a single DoH URL.
- The update check runs when you press **Check for updates**, and silently at launch when **Auto-check updates on launch** is on (default); it sends nothing but the standard GitHub API request with a `NetMode-Android/<version>` user agent.
- The latency probe (`https://cp.cloudflare.com/generate_204`) goes through the active NetMode data path (the tunnel when the full-device tunnel is active, otherwise the local proxy) and sends no identifiers; its result is shown only on screen and never logged or stored.
- The tunnel engine keeps only in-memory counters (`dns_queries`, `tcp_flows`, `udp_flows`, `read_packets`, `write_packets`, `tcp_dial_errors`, `protect_rejects`), the in-memory Recent blocks ring buffer (last 100 blocked queries, cleared on disconnect) and a short in-memory `last_error`; no packets or flow logs are written to disk. A blocklist refresh (manual **Check blocklist updates** or the once-a-day background check) contacts only the four ShadowWhisperer BlockLists raw URLs on GitHub and stores the merged list in the app's private files directory.
