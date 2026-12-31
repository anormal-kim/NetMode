# NetMode for Android

Native Android app (Kotlin + AndroidX, `minSdk 26`, `targetSdk 35`) that brings NetMode's three modes — **DoH**, **SNI Split** and **ECH** — to Android phones through a `VpnService`, backed by the same dependency-free Go core (`../core`) that the Windows app uses, bound with `gomobile bind`.

The UI mirrors the desktop app: first-launch **Welcome to Net. MODE** screen, sky-blue main screen with the `NET. Mode` mark, the signature line that morphs from an arch into a flowing mint dashed line, the circular **Connect** button (with haptic feedback), the mode pill (`DoH` / `SNI Split` / `ECH`), the live `00:00:00` timer with a live latency label (`· 42 ms`), and the `home` / `menu` bottom bar over an edge-to-edge transparent system navigation bar that continues the sky-blue gradient with no white stripe. A **Light / Dark / System** theme switch keeps the sky-blue default, adds the sky-night palette, or follows the device setting. The menu is built for everyday users — Theme, updates, About and links up front, with all technical controls in one collapsed **Advanced options** section — and a silent launch-time update check (with an **Auto-check updates on launch** toggle) only speaks up when a newer version exists. A Quick Settings tile (`NetModeTileService`) and a 2×1 home screen widget (`NetModeWidgetProvider`) show and toggle the connection. Everything is in English and the app stores nothing but its own settings on the device.

---

## How it works (honest scope)

```text
App that follows the Android HTTP proxy (Chrome, WebView, OkHttp, ...)
        │  HTTP CONNECT host:443
        ▼
127.0.0.1:<port>  ── Go core (core/, via gomobile AAR) ──▶  doh | split | ech  ──▶  target
        ▲
VpnService.Builder.setHttpProxy(ProxyInfo.buildDirectProxy("127.0.0.1", port))   (Android 10 / API 29+)
+ unused /32 route into the TUN (packets are drained and discarded, never forwarded)
```

- **The VPN advertises a local HTTP proxy.** `NetModeVpnService` calls `VpnService.Builder.setHttpProxy(...)` (API 29+) so Android offers `127.0.0.1:<port>` as the HTTP proxy of the VPN network. Proxy-aware HTTP stacks — Chrome, WebView, `HttpURLConnection`, OkHttp and most SDKs — send their HTTP/HTTPS `CONNECT` requests to the Go proxy on loopback.
- **No packets are forwarded.** The TUN interface only routes an unused, reserved `/32` (`198.51.100.0/32`, RFC 5737 TEST-NET-2) and a tiny drain thread reads and discards whatever arrives there. Every other connection keeps using the underlying network directly; nothing is faked.
- **What does NOT go through NetMode:** apps that ignore the Android HTTP proxy setting — many games, raw-socket tools, custom network stacks and QUIC/HTTP-3-only traffic. System DNS is not captured either (the proxy resolves the target hostnames itself via DoH for `doh`, `split` and `ech` modes).
- **Engine sockets are protected.** Every outbound socket the Go core opens (`DoH` queries and upstream connections) is passed through a `Protector` callback into `VpnService.protect(fd)`, so the engine's own traffic always bypasses the VPN interface.
- **Modes** are exactly the Go core's modes:
  - `DoH` — resolve the hostname through DNS-over-HTTPS (JSON API) and dial the resolved IP directly.
  - `SNI Split` — split the TLS ClientHello across TCP write segments (`split size` 2–64, default 2 cuts inside the SNI hostname).
  - `ECH` — look up HTTPS/SVCB records for ECH advertisement, then connect with standard TLS (it reports the advertisement; it does not perform the encrypted ECH handshake).
- **Android 10+ is required for the tunnel.** `VpnService.Builder.setHttpProxy` exists from API 29. The app installs on Android 8.0+ (API 26) but `Connect` explains that it needs Android 10 or newer on older devices.
- **Foreground service** — `NetModeVpnService` declares foreground service type `specialUse` (subtype `vpn`, with `FOREGROUND_SERVICE_SPECIAL_USE`), and shows a persistent ongoing notification (`FLAG_NO_CLEAR | FLAG_ONGOING_EVENT`, not auto-cancel) with the active mode, a live chronometer and a **Disconnect** action; if the notification is dismissed while the VPN is still connected it re-posts itself once (guarded against tight loops).
- **Quick Settings tile** — `NetModeTileService` (`BIND_QUICK_SETTINGS_TILE`, monochrome `ic_qs_netmode`) shows `Connected · <mode>` / `NetMode` with `STATE_ACTIVE` / `STATE_INACTIVE`; tapping stops the VPN when connected, starts it directly when VPN consent is already granted, or opens `MainActivity` to request consent.
- **Home screen widget** — `NetModeWidgetProvider` renders a 2×1 sky-blue pill (`res/layout/widget_netmode.xml`, `res/xml/netmode_widget_info.xml`) with the logo, `NetMode · <mode>` and `Connected` / `Tap to connect`; it is refreshed whenever the service changes state and toggles the VPN on tap (or opens the app for consent).
- **Live latency indicator** — while connected and foregrounded, the main screen probes `https://cp.cloudflare.com/generate_204` through the active local proxy (`127.0.0.1:<port>`) every 20 s with a 4 s timeout, shows `· <ms> ms` beside the timer and falls back to `· -- ms` on failure; probing stops immediately on disconnect or when the app is backgrounded, and nothing is logged.
- **Haptics** — the Connect / Disconnect action and mode changes trigger light tactile feedback (`HapticFeedbackConstants.CONFIRM` on API 30+, `VIRTUAL_KEY` fallback).
- **Clean cleanup** — pressing **Disconnect** (in the app, in the notification, from the tile or widget), revoking the VPN in system settings, choosing another VPN, or swiping the app away from Recents stops the Go engine, closes the TUN file descriptor, removes the notification and resets the state.
- **Changing mode or settings while connected** restarts the engine in place with the new settings.
- **No logs, no telemetry.** Settings live in a private `SharedPreferences` file and are excluded from cloud backup and device transfer. The only requests the app itself makes are the GitHub release check — manual via **Check for updates**, and a silent launch-time check when **Auto-check updates on launch** is on (`https://api.github.com/repos/anormal-kim/NetMode/releases/latest`, user agent `NetMode-Android/<version>`) — and the latency probe through the local proxy; a release page is only opened for `https://github.com/anormal-kim/NetMode/...` URLs.

---

## Project layout

```text
android/
├── app/                             # Android application module (namespace com.netmode.app)
│   ├── build.gradle.kts             # compileSdk 35, minSdk 26, targetSdk 35, versionCode 4, versionName 0.4.4
│   ├── proguard-rules.pro
│   └── src/main/
│       ├── AndroidManifest.xml      # INTERNET, FOREGROUND_SERVICE(_SPECIAL_USE), POST_NOTIFICATIONS, VpnService, Quick Settings tile, widget
│       ├── java/com/netmode/app/
│       │   ├── MainActivity.kt          # welcome, home, menu sheet, update check, timer, latency probe, haptics
│       │   ├── NetModeVpnService.kt     # VpnService + Go engine + persistent foreground notification
│       │   ├── NetModeTileService.kt    # Quick Settings tile
│       │   ├── NetModeWidgetProvider.kt # 2x1 home screen widget
│       │   ├── NetModeConfig.kt         # SharedPreferences settings (mode, theme, DoH URL, split size/delay, port, auto-update)
│       │   ├── NetModeState.kt          # connection state shared by service and UI
│       │   ├── SignatureLineView.kt     # arch <-> flowing mint dashed line (560 x 262 geometry)
│       │   ├── ConnectButtonView.kt     # frosted circle, mint ring, pulse rings, labels
│       │   ├── SkyBackgroundView.kt     # sky-blue gradient + radial washes
│       │   └── UpdateChecker.kt         # GitHub latest-release check + semver compare
│       └── res/                     # layouts, drawables, adaptive launcher icons, notification icon
├── bind/                            # Go module: gomobile binding of ../core (package mobile)
│   ├── go.mod / go.sum              # requires golang.org/x/mobile (gobind tool) + ../core via replace
│   └── mobile/mobile.go             # Start / Stop / IsRunning / Version / defaults + Protector
├── scripts/build-core-aar.sh        # gomobile bind -> app/libs/netmode.aar
├── gradle/wrapper/                  # Gradle 8.11.1 wrapper
└── .gitignore                       # app/libs/*.aar is generated, not checked in
```

The Go binding lives in its own module so `core/go.mod` stays dependency-free (stdlib only).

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

The `v0.4.1` release is the first **release-signed** APK, and the latest released `v0.4.4` APK (`versionCode 4`, `versionName 0.4.4`) is signed with the same release key — so v0.4.4 installs in place over v0.4.1, v0.4.2 or v0.4.3. It is signed with **APK Signature Scheme v2** using a 4096-bit RSA key. The self-signed public certificate is:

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
- Settings (`mode`, `theme_mode`, `doh_url`, `split_size`, `split_delay_ms`, `proxy_port`, `auto_update_check`, `welcome_completed`) are stored in the app's private `SharedPreferences` and excluded from backups.
- The update check runs when you press **Check for updates**, and silently at launch when **Auto-check updates on launch** is on (default); it sends nothing but the standard GitHub API request with a `NetMode-Android/<version>` user agent.
- The latency probe (`https://cp.cloudflare.com/generate_204`) goes through the active local NetMode proxy and sends no identifiers; its result is shown only on screen and never logged or stored.
