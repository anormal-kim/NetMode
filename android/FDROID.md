# F-Droid readiness notes (NetMode Android, v0.5.4)

This document is an honest checklist of what F-Droid needs from `com.netmode.app`
today and what still has to happen before a merge request to
[`fdroiddata`](https://gitlab.com/fdroid/fdroiddata) is opened. It covers only the
Android app; the Windows installer is not part of F-Droid.

## Status at a glance

| Item | Status |
| --- | --- |
| License | MIT (`LICENSE` at the repository root) |
| App ID / version | `com.netmode.app`, `versionCode 10`, `versionName 0.5.4` |
| Fastlane metadata | `fastlane/metadata/android/en-US/` (title, short/full description, changelog `10.txt`, `images/icon.png` 512x512) |
| Ads / trackers / analytics | None. No ad SDK, no analytics, no crash reporter, no Firebase/Google Play services |
| Network telemetry | None. No logs are written or uploaded; settings stay in local `SharedPreferences` |
| Backups | Disabled (`allowBackup="false"`, backup and device-transfer rules exclude everything) |
| Cleartext traffic | Disabled (`usesCleartextTraffic="false"`) |
| Release tag | `v0.5.4` created (commit `49021b5`, GitHub Release published) |
| F-Droid build recipe | Not written yet (draft below) |
| Reproducible build | Not verified inside F-Droid's buildserver yet |

## Permissions and privacy

Declared in `android/app/src/main/AndroidManifest.xml`:

- `INTERNET` — the DoH queries and protected upstream sockets.
- `ACCESS_NETWORK_STATE` — read the active network's DNS servers for the HTTP
  proxy fallback path.
- `FOREGROUND_SERVICE` and `FOREGROUND_SERVICE_SPECIAL_USE` — the ongoing
  `VpnService` connection notification.
- `POST_NOTIFICATIONS` — show that notification on Android 13+.
- `BIND_VPN_SERVICE` — only as the `permission` guard on NetMode's own
  `VpnService` (`android:exported="false"`).

There is **no** `QUERY_ALL_PACKAGES`. The "Bypass apps" picker (per-app split
tunneling) only needs launchable apps, so the manifest declares a narrow
`<queries>` element for `Intent(ACTION_MAIN).addCategory(CATEGORY_LAUNCHER)`.
On Android 11+ that makes exactly those launcher activities visible to
`PackageManager.queryIntentActivities`; everything else stays hidden from the
app. No location, storage, contacts, camera, microphone or account permissions
are requested.

Anti-features: **Ads: no. Tracking: no. Telemetry: no.** One point to flag
honestly to F-Droid reviewers: the default real-time DNS switching races the
public DoH endpoints of Cloudflare, Google and Quad9
(`https://cloudflare-dns.com/dns-query`, `https://dns.google/dns-query`,
`https://dns.quad9.net/dns-query`), all contacted directly from the device
(no NetMode-operated relay). Those are third-party proprietary services, so a
`NonFreeNet` anti-feature marking is possible. The user can switch real-time
DNS switching off in Advanced options and pin any custom DoH URL instead. The
optional "GitHub release check" (on by default) contacts `api.github.com` only
to compare release tags and can be disabled in the same screen.

## Dependencies

All Android dependencies are free software and resolved from Maven Central /
Google Maven; nothing is vendored and there are no binary-only libraries:

- Kotlin standard library 2.0.21 — Apache-2.0
- `androidx.core:core-ktx` 1.15.0 and `androidx.appcompat:appcompat` 1.7.0
  (and their transitive AndroidX artifacts) — Apache-2.0
- Go core (`../core`, compiled into the app with `gomobile bind`):
  - `gvisor.dev/gvisor` (netstack) — Apache-2.0
  - `github.com/google/btree` — Apache-2.0
  - `golang.org/x/exp`, `golang.org/x/sys`, `golang.org/x/time` — BSD-3-Clause
  - `golang.zx2c4.com/wintun` — MIT (the Windows-only bindings file carries
    `//go:build windows`, so nothing from it is linked into the Android AAR)
- Build tooling only: `golang.org/x/mobile` (gomobile/gobind, BSD-3-Clause)
- Embedded data file: `core/data/blocklist.txt.gz` — a deduplicated snapshot of
  ShadowWhisperer BlockLists `Ads`, `Tracking`, `Malware` and `Scam`
  (200,118 domains, 1.36 MiB gzipped), released under **The Unlicense**
  (public domain). It is plain text data matched by NetMode's own MIT Go code
  (`core/adblock.go`); no code is taken from the list's repository.

`THIRD_PARTY_NOTICES.md` at the repository root records the full license audit
for every platform. `android/README.md` describes the architecture.

## Prebuilt binaries in the repository

- `android/app/libs/netmode.aar` and `netmode-sources.jar` are **not tracked**
  (ignored by `.gitignore` and `android/.gitignore`); they are build outputs
  produced by `android/scripts/build-core-aar.sh` or CI. F-Droid must build the
  AAR from `android/bind/` with `gomobile bind` in its `prebuild` step — no
  checked-in binary is needed for the Android build.
- `android/gradle/wrapper/gradle-wrapper.jar` is the stock Gradle 8.11.1 wrapper
  jar. F-Droid can strip it with `rm` and use its own Gradle if preferred.
- `installer/wintun/amd64/wintun.dll` is a checked-in prebuilt binary, but it
  is used only by the Windows installer (Wintun Prebuilt Binaries License, not
  GPL and not an open-source license). It is never packaged into the Android
  APK; a `scandelete`/`rm` rule for `installer/` keeps it out of the Android
  source tarball checks.
- `core/dist/` and `linux/dist/` binaries are untracked build outputs.

## How the Android build works (for the fdroiddata recipe)

The Gradle project lives in `android/` (`./gradlew --no-daemon assembleRelease`,
`applicationId com.netmode.app`, `minSdk 26`, `targetSdk 35`, AGP 8.7.3, Gradle
wrapper 8.11.1, JDK 17). Release signing reads `ANDROID_KEYSTORE_*` environment
variables only; with none set the release APK is unsigned and F-Droid signs it
with its own key. (This means the F-Droid APK has a different signature from
the GitHub release APK and cannot be installed over it; users switching between
them have to uninstall once.)

`.github/workflows/android-build.yml` in the repository shows the exact CI
steps. Draft `fdroiddata` build metadata (the `v0.5.4` git tag exists):

```yaml
Builds:
  - versionName: 0.5.4
    versionCode: 10
    commit: v0.5.4
    subdir: android
    sudo:
      - apt-get update
      - apt-get install -y --no-install-recommends golang-go openjdk-17-jdk-headless
      - export GOROOT=...  # use Go 1.26.3 (core/go.mod declares go 1.26.3)
    init:
      - go install golang.org/x/mobile/cmd/gomobile@v0.0.0-20261210021432-8278c22f72ca
    prebuild:
      - export ANDROID_NDK_HOME=$$NDK$$ ANDROID_NDK_ROOT=$$NDK$$
      - export PATH=$$GOBIN$$:$$PATH$$
      - gomobile init
      - cd ../bind && gomobile bind -target=android/arm64,android/arm -androidapi 26 -javapkg=com.netmode.core -ldflags "-s -w" -o ../app/libs/netmode.aar ./mobile
      - scandelete installer
      - scandelete core/dist
      - scandelete linux/dist
    gradle:
      - assembleRelease
    ndk: 27.0.12077973
    output: app/build/outputs/apk/release/app-release-unsigned.apk
```

(The recipe above is a starting point; F-Droid's buildserver pins the Go and
NDK toolchain its own way and will want `AutoUpdateMode: Version`,
`UpdateCheckMode: Tags ^v` and `CurrentVersionCode`/`CurrentVersion` fields.)

## Still to do before opening an `fdroiddata` MR

1. **Use the released `v0.5.4` tag** (versionCode 10) for `commit:` and update
   checks — the tag and GitHub Release already exist. Existing releases
   `v0.3.1`–`v0.5.3` remain untouched.
2. **Write and test the `fdroiddata` recipe** with the `prebuild` step above.
   `golang.org/x/mobile` is pinned to the same commit CI uses; the NDK is
   `27.0.12077973` (CI installs the same version).
3. **Verify reproducible builds** in F-Droid's buildserver. The Go core is
   compiled by `gomobile bind` (Go 1.26.3, `-trimpath -ldflags "-s -w"`); the
   native libraries inside `netmode.aar` and the unsigned APK still need a
   reproducibility check. No `isMinifyEnabled`, no resource shrinking.
4. **Strip the build artifacts F-Droid does not want in the source tarball**
   (`scandelete` entries above): `installer/` (includes the non-free
   `wintun.dll` for Windows), `core/dist/`, `linux/dist/`,
   `android/gradle/wrapper/gradle-wrapper.jar`.
5. **Decide the NonFreeNet anti-feature listing** (see above) in the metadata
   MR, and confirm that `api.github.com` update checks are acceptable.
6. **Confirm the fastlane metadata** is picked up from the repository root
   (`fastlane/metadata/android/en-US/`) and that the changelog for
   `versionCode 9` (`changelogs/9.txt`) is present.
