# NetMode

[![Build](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml/badge.svg)](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)

**A mode-selectable network utility** — one dependency-free Go core and a Windows console executable for DNS-over-HTTPS, TLS ClientHello (SNI) splitting, and ECH advertisement checks.

> v0.1 focuses on the Go core (`core/`) and the Windows console executable (`cmd/netmode/`). The Windows GUI/tray and the official `NetMode-Setup.exe` installer are planned for the next phase — see the [Roadmap](#roadmap).

---

## v0.1 Status

NetMode v0.1 ships **three real modes** and no stubs.

| Feature | v0.1 status | What it actually does |
|---|---|---|
| Local HTTP CONNECT proxy | ✅ Working | Relays `CONNECT host:port` tunnels on `127.0.0.1:8080` (configurable) |
| `doh` mode | ✅ Working | Resolves A/AAAA via DNS-over-HTTPS (JSON API, `application/dns-json`) and dials the resolved IP directly |
| `split` mode | ✅ Working | Reads the TLS ClientHello and splits it across multiple TCP writes — two segments cut inside the SNI hostname by default, or 3–64 even chunks |
| `ech` mode | ✅ Working | Queries HTTPS (type 65) records for the `ech` parameter (falls back to SVCB type 64), reports whether the domain advertises ECH, then connects with standard TLS |
| Launch update check | ✅ Working | Non-blocking check of the latest GitHub release on launch; shows a console notice and a native Windows message box if a newer version exists |
| `NetMode-Setup.exe` installer | 🚧 Scaffold ready | Inno Setup script at `installer/NetMode.iss`; packages the final GUI build once the Windows GUI and `.ico` icon are ready |
| Windows GUI / tray | ❌ Not yet | v0.1 is console-only (GUI design is still being decided) |
| Android `.apk` | 🚧 Phase 2 (roadmap) | See [Roadmap](#roadmap) |

**What v0.1 does NOT do**

- It does **not** perform the encrypted ECH handshake. Go's standard library does not expose an ECH client, so `ech` mode reports whether a domain advertises ECH and connects with standard TLS.
- It does **not** proxy plain HTTP requests (`GET http://...` returns 405). It is an HTTPS `CONNECT` tunnel proxy.
- It does **not** include a GUI yet; v0.1 is a console application.

---

## The 3 Modes

| Mode | One-line description | Example |
|---|---|---|
| `doh` | Every target hostname is resolved through DoH and dialed directly by IP (the system resolver is never used) | `netmode --mode doh` |
| `split` | Splits the TLS ClientHello across multiple TCP segments (the default two-segment split cuts inside the SNI hostname) | `netmode --mode split --split-size 2` |
| `ech` | Before connecting, checks HTTPS/SVCB records for ECH advertisement, prints the result, and connects with standard TLS | `netmode --mode ech` |

### Diagnostics: `--check <domain>`

Passing `--check <domain>` skips the proxy and prints A/AAAA records, the HTTPS/SVCB record, and whether the domain advertises ECH, then exits.

```text
> netmode --check crypto.cloudflare.com
[NetMode] DNS/ECH diagnostics: crypto.cloudflare.com
  DoH server : https://cloudflare-dns.com/dns-query
  A          : 104.18.6.137, 104.18.7.137
  AAAA       : 2606:4700::6812:689, 2606:4700::6812:789
  HTTPS      : 1 . alpn=h2 ipv4hint=104.18.6.137,104.18.7.137 ech=AEX+DQBB... ipv6hint=...
  ECH        : advertised - ech=AEX+DQBB...
               (v0.1 only checks the advertisement; it does not perform an encrypted ECH handshake)
```

---

## Launch Update Check

When the proxy starts, NetMode checks GitHub for the latest published release **in the background** (non-blocking, 3-second timeout), so proxy startup is never delayed and offline use is unaffected.

- Request: `GET https://api.github.com/repos/anormal-kim/NetMode/releases/latest`
  - `Accept: application/vnd.github+json`
  - `User-Agent: NetMode/<version>` (for example `NetMode/v0.1.0`)
- Version comparison: semantic versioning with an optional `v` prefix (for example `v0.1.0` vs `v0.2.0`), including pre-release precedence. Non-semver tags are treated as "no update" rather than causing an error.
- If a newer release exists:
  - The console prints a short notice with the new version and release URL.
  - On Windows, a native message box appears (`MessageBoxW` via `user32.dll`, no extra dependencies):
    - Title: `NetMode Update Available`
    - Body: `A new version of NetMode is available (<latest>).` / `You are currently running <current>.` / `Open the download page now?`
    - Buttons: **Yes / No** (`MB_YESNO | MB_ICONINFORMATION`)
    - Choosing **Yes** opens the release page in the default browser, but only after verifying the URL starts with `https://github.com/anormal-kim/NetMode/`. The page is opened through `rundll32 url.dll,FileProtocolHandler <url>`.
  - On non-Windows platforms the console notice is the fallback and no dialog is shown.
- If no release has been published yet (HTTP 404) or the network request fails or times out, the check stays completely quiet.
- The check runs only when the proxy starts. It is skipped for `--version`, `--help`, `--check`, and when `--no-update-check` is passed.
- No telemetry is sent; the only network request is this public GitHub API call.

---

## Repository Layout

```text
NetMode/
├── .github/
│   └── workflows/
│       └── build.yml          # CI: core-and-windows (format, vet, tests, Windows .exe build, artifact upload)
├── core/                      # Go module: github.com/anormal-kim/NetMode/core (zero external dependencies)
│   ├── go.mod
│   ├── config.go              # Mode enum (doh/split/ech), config, defaults, validation
│   ├── config_test.go
│   ├── doh.go                 # DoHResolver (RFC 8484 JSON API / application/dns-json)
│   ├── doh_test.go
│   ├── split.go               # ClientHello SNI parser, split logic, SplitConn, split relay
│   ├── tls_split_test.go
│   ├── ech.go                 # ECH parameter detection in HTTPS/SVCB records (SVCB fallback)
│   ├── ech_test.go
│   ├── update.go              # GitHub latest-release check and semantic-version comparison
│   ├── update_test.go         # Offline tests using httptest
│   ├── proxy.go               # Local HTTP CONNECT proxy (mode-specific behaviour)
│   ├── proxy_test.go
│   └── cmd/
│       └── netmode/
│           ├── main.go                  # Console CLI (Windows .exe entrypoint)
│           ├── main_test.go
│           ├── update_notify.go         # Launch update notice, URL allow-list, platform hook
│           ├── update_popup_windows.go  # Windows MessageBoxW popup + browser launch
│           ├── update_popup_other.go    # Non-Windows no-op fallback
│           ├── console_windows.go       # Sets the Windows console to UTF-8 (code page 65001)
│           └── console_other.go
├── installer/
│   └── NetMode.iss            # Inno Setup script scaffold for NetMode-Setup.exe
├── .gitignore
├── LICENSE                    # MIT
└── README.md
```

---

## Windows Release Format & Download

**Official Windows release format: `NetMode-Setup.exe` (Inno Setup installer).**

The installer script in `installer/NetMode.iss` provides:

- Default install path `{autopf}\NetMode` (`Program Files\NetMode`), with a per-user install option
- Start Menu shortcut and an optional Desktop shortcut (unchecked by default)
- A proper uninstaller registered in Windows "Apps & features"
- Clear TODO markers for where the app icon (`installer/assets/NetMode.ico`) and the final GUI executable plug in

The installer will be built automatically once the Windows GUI and `.ico` icon are ready (`iscc installer\NetMode.iss /DAppVersion=...` produces `dist\installer\NetMode-Setup.exe`). A standalone portable `.exe` distribution is **not** part of the release plan.

**Current CI artifact (raw binary, pre-installer)**

Until the installer pipeline is wired up, every push to `main` still builds and uploads the raw executable `netmode-windows-amd64.exe` as the workflow artifact `netmode-windows-exe`. This is the raw binary input for the installer and for development testing, not the final user-facing download.

1. Open the repository's **[Actions](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)** tab
2. Click the latest **Build** run
3. Download **`netmode-windows-exe`** from the **Artifacts** section
4. The `core-and-windows` job runs: `gofmt` check → `go vet ./...` → `go test ./...` → cross-compile the Windows `.exe` → smoke-test the CLI with a Linux build → upload the artifact

> Note: the current console executable is unsigned, so Windows SmartScreen may show an "Unknown publisher" warning until the installer release is code-signed.

---

## Usage on Windows

```powershell
# 1) Help and version
.\netmode-windows-amd64.exe --help
.\netmode-windows-amd64.exe --version

# 2) Start the local proxy in DoH mode (default 127.0.0.1:8080)
.\netmode-windows-amd64.exe --mode doh

# 3) In another terminal, test an HTTPS request through the proxy
curl.exe -x http://127.0.0.1:8080 https://example.com

# 4) SNI split mode (2 segments by default; use --split-size 4 for finer chunks)
.\netmode-windows-amd64.exe --mode split --split-size 2

# 5) ECH advertisement check mode
.\netmode-windows-amd64.exe --mode ech

# 6) Run DNS/ECH diagnostics for one domain and exit
.\netmode-windows-amd64.exe --check example.com

# 7) Start without the GitHub release check
.\netmode-windows-amd64.exe --mode doh --no-update-check
```

**Using the proxy**

- Point your app's HTTPS proxy setting at the local address printed at startup (default `http://127.0.0.1:8080`).
- `curl` example: `curl.exe -x http://127.0.0.1:8080 https://example.com`
- Browsers need their own proxy setting (or a proxy extension) separate from this executable.
- Press `Ctrl+C` in the console to stop.

**Text encoding on Windows consoles**: on startup the executable switches the console to UTF-8 (code page 65001) so box-drawing and punctuation characters render correctly in `cmd.exe` and PowerShell.

---

## Options

| Flag | Default | Description |
|---|---|---|
| `--mode <doh\|split\|ech>` | `doh` | Operating mode |
| `--listen <host:port>` | `127.0.0.1:8080` | Local HTTP CONNECT proxy address |
| `--doh-url <url>` | `https://cloudflare-dns.com/dns-query` | DoH endpoint (RFC 8484 JSON API, `application/dns-json`) |
| `--split-size <2–64>` | `2` | Number of TCP segments for the ClientHello. `2` = standard split inside the SNI hostname; `3+` = finer even chunks |
| `--split-delay-ms <ms>` | `10` | Delay between split segments in milliseconds |
| `--check <domain>` | (none) | Print A/AAAA and HTTPS/ECH diagnostics, then exit |
| `--no-update-check` | (off) | Skip the GitHub latest-release check on launch |
| `--version` | | Print version |
| `--help` | | Print help |

---

## Building Locally

Requires **Go 1.23+**. There are no external Go dependencies (standard library only).

```bash
cd core

# Format check, static checks, unit tests
gofmt -l .
go vet ./...
go test ./... -count=1 -v

# Cross-compile the Windows .exe (amd64)
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" \
  -o dist/netmode-windows-amd64.exe ./cmd/netmode

# Linux binary for local testing
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -o dist/netmode-linux-amd64 ./cmd/netmode
./dist/netmode-linux-amd64 --version
```

Building the installer (once the GUI build and `.ico` icon are in place) requires [Inno Setup 6](https://jrsoftware.org/isinfo.php):

```powershell
iscc installer\NetMode.iss /DAppVersion=0.1.0
# Output: dist\installer\NetMode-Setup.exe
```

---

## How It Works

**`doh` mode**

```text
client --CONNECT host:port--> NetMode --DoH(JSON) A/AAAA--> IP --direct TCP--> target
                                       (system DNS is never used)
```

**`split` mode**

1. Resolve the target hostname via DoH and open a TCP connection to a resolved IP
2. Read the client's first TLS record (the ClientHello) and parse the SNI hostname
3. Default two-segment split: cut in the middle of the SNI hostname and send the two halves as two separate TCP writes (with a short delay between them)
4. `--split-size N` (3–64): divide the ClientHello into N evenly sized chunks and send them as separate writes
5. Relay the rest of the stream unchanged. Non-TLS streams pass through without splitting

**`ech` mode**

1. Query the target domain's HTTPS (type 65) record via DoH
2. Look for the `ech="..."` (or unquoted `ech=...`) parameter in the record data
3. If the HTTPS query fails, fall back to SVCB (type 64)
4. Print the result to the console (cached per domain) and connect with standard TLS — v0.1 does not perform an encrypted ECH handshake

**Launch update check**

1. When the proxy starts, a background goroutine queries `https://api.github.com/repos/anormal-kim/NetMode/releases/latest` with a 3-second timeout
2. The returned `tag_name` is compared with the running version using semantic-version precedence
3. If it is newer, a console notice is printed and (on Windows) a `MessageBoxW` dialog offers to open the verified release URL in the default browser
4. 404 (no release yet), network errors, and timeouts are silently ignored

---

## Security & Limitations

- NetMode is a **general-purpose, educational/privacy network utility**. It does not embed lists of circumvention sites or ISP-specific evasion payloads; it only implements standard DNS/TLS behaviour.
- The v0.1 proxy has no authentication, so binding it to **`127.0.0.1` (localhost) only** is recommended.
- It is a local HTTP CONNECT proxy: `curl` and apps must be configured to use it. It does not transparently intercept system-wide traffic.
- It uses the DoH JSON API (`application/dns-json`). Some DoH servers do not implement this format; Cloudflare, Google, and Quad9 do.
- The update dialog only opens URLs that start with `https://github.com/anormal-kim/NetMode/`; any other URL is rejected.

---

## Roadmap

- [x] **v0.1** — Go core with three real modes (`doh`, `split`, `ech`) + Windows console executable + non-blocking launch update check with native Windows `MessageBoxW` prompt + Inno Setup script scaffold (`installer/NetMode.iss`) + GitHub Actions CI (`core-and-windows`)
- [ ] **v0.2**
  - Windows GUI / tray application (once the design is settled) and app icon (`NetMode.ico`)
  - Wire the final GUI build into `installer/NetMode.iss` and build **`NetMode-Setup.exe`** (Inno Setup installer) in GitHub Actions as the official Windows release artifact
  - Evaluate real ECH handshake support (if it is out of reach for the Go standard library, consider a dedicated library)
- [ ] **Phase 2 — Android `.apk`**
  - Android Gradle/Kotlin app (minSdk 26, targetSdk 35) that provides the same three modes by binding `core` with **`gomobile bind`**
  - Kotlin `VpnService` (`NetModeVpnService`) for VPN permission and interface wiring
  - Add an `android-apk` job to GitHub Actions that produces a debug `.apk` artifact

---

## License

[MIT](LICENSE) © 2026 anormal-kim
