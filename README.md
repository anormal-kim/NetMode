# NetMode

[![Build](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml/badge.svg)](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)

**A mode-selectable network utility** — one dependency-free Go core with a desktop UI, for DNS-over-HTTPS, TLS ClientHello (SNI) splitting, and ECH advertisement checks.

> **v0.2** adds the complete desktop experience: a first-launch welcome screen, the sky-blue Connect screen with its signature line animation, a frosted settings menu, an in-app update dialog, a real multi-resolution Windows `.ico` embedded in the executable, and the `NetMode-Setup.exe` installer (Inno Setup).

---

## v0.2 Status

| Feature | Status | What it actually does |
|---|---|---|
| Local HTTP CONNECT proxy | ✅ Working | Relays `CONNECT host:port` tunnels on `127.0.0.1:8080` (configurable) |
| `doh` mode | ✅ Working | Resolves A/AAAA via DNS-over-HTTPS (JSON API, `application/dns-json`) and dials the resolved IP directly |
| `split` mode | ✅ Working | Reads the TLS ClientHello and splits it across multiple TCP writes — two segments cut inside the SNI hostname by default, or 3–64 even chunks |
| `ech` mode | ✅ Working | Queries HTTPS (type 65) records for the `ech` parameter (falls back to SVCB type 64), reports whether the domain advertises ECH, then connects with standard TLS |
| Desktop UI (embedded) | ✅ Working | Welcome screen, Connect screen, mode selector, live timer, frosted menu, update modal, narrow/phone layout — all compiled into the executable (`//go:embed`) |
| Signature line animation | ✅ Working | An SVG line morphs smoothly between a rounded arch (`Not connected...`) and one straight glowing line (`Connected`) that flows as moving dashes |
| App icon | ✅ Working | `installer/assets/NetMode.ico` (16/32/48/64/128/256 px) embedded in the `.exe` via `rsrc_windows_amd64.syso` and used by the installer and window |
| Launch update check | ✅ Working | Non-blocking check of the latest GitHub release on launch; styled in-app modal in GUI mode, native Windows message box in console CLI mode |
| `NetMode-Setup.exe` installer | ✅ Working | `installer/NetMode.iss` (Inno Setup 6) packages `NetMode.exe`; built by the `windows-installer` CI job |
| Android `.apk` | 🚧 Phase 2 (roadmap) | See [Roadmap](#roadmap) |

**What v0.2 does NOT do**

- It does **not** perform the encrypted ECH handshake. Go's standard library does not expose an ECH client, so `ech` mode reports whether a domain advertises ECH and connects with standard TLS.
- It does **not** proxy plain HTTP requests (`GET http://...` returns 405). It is an HTTPS `CONNECT` tunnel proxy.
- It does **not** install a system-wide VPN/tunnel adapter; apps must be pointed at the local proxy address shown on screen.
- It does **not** save browsing history or traffic logs to disk (see [Settings & Privacy](#settings--privacy)).

---

## The Desktop UI

Launching NetMode with **no arguments** (for example double-clicking `NetMode.exe` or `netmode-windows-amd64.exe`) opens the desktop window. It is rendered by the bundled web assets inside the Go binary and shown in an app-style window through the Microsoft Edge or Google Chrome that already ships with Windows — there is no Electron, no Node.js, and no extra runtime to install.

### Welcome screen (first launch only)

- Pure white screen with the line-art illustration, **`Welcome to Net. MODE`** and the deep-navy **`Let's Go`** button.
- Wide 16:9 layout: illustration centred, title bottom-left, button bottom-right.
- Narrow/phone layout: illustration, title and a wide button stacked vertically.
- `Let's Go` stores `welcome_completed: true` in the user settings file, so the welcome screen appears only once. The **Reset Welcome Screen** button in the menu brings it back (handy for testing).

### Connect screen

- Sky-blue gradient background with the small **`NET. Mode`** mark at the top-left (centred above the content on narrow screens).
- **Connect circle** — a frosted circular button containing the logo mark and a bold label: `Connect` → `Connecting…` → `Connected` (hover shows `Disconnect`). While connected it gets a mint ring, soft glow and two slow outer pulse rings.
- **Mode selector** under the circle — a frosted pill that opens a dropdown: `DoH`, `SNI Split`, `ECH`. Changing the mode while connected restarts the real proxy with the new mode.
- **Live timer** — `00:00:00` counts up from the moment the connection is live, with a pulsing mint dot.
- **The signature line** — an SVG `<path>` driven by JavaScript with a 0.62 s cubic-bezier morph:
  - Disconnected: the line rises into a rounded arch above the logo mark while the status reads **`Not connected...`**.
  - Connected: the arch flattens into one straight line; the line switches to a mint gradient and becomes a **moving dashed stream** (`stroke-dasharray` + animated `stroke-dashoffset`) with a soft mint glow. The status reads **`Connected · <mode>`** with `Local proxy · 127.0.0.1:8080` below.
- **Bottom navigation bar** — white divider with `home` (house icon) and `menu` (hamburger icon).

### Menu sheet

The `menu` button opens a frosted drawer (bottom sheet on narrow screens) with:

- **DoH server URL** (default `https://cloudflare-dns.com/dns-query`)
- **SNI split segment size** (2 = standard split inside the SNI hostname, up to 64 = finer chunks)
- **Local proxy port** with the loopback-only note: the proxy listens on `127.0.0.1` and is never exposed to the local network
- **Save changes** (validated on the client and again by the Go API)
- **Check for updates** + latest status + **Open Releases** link
- **About**: version, privacy note (no browsing logs are saved to disk), **Reset Welcome Screen**, and the GitHub repository link

### Update dialog

When a newer GitHub release exists (or after pressing **Check for updates**), a styled in-app modal shows the new version with **Download** and **Later** buttons. Download URLs are restricted to `https://github.com/anormal-kim/NetMode/…`.

### Responsive layouts

- Wide 16:9: default window size **1120×630**, scales cleanly up to 1920×1080 through responsive `clamp()` sizing.
- Narrow (`max-width: 760px`): stacks the brand, the line visualisation, status text, Connect circle, mode pill and timer above the bottom bar — designed for a phone ratio such as 390×844.

---

## Launch Modes (Windows)

| How you start it | What happens |
|---|---|
| Double-click, or run with **no arguments** | Opens the desktop UI window (the console proxy is controlled by the Connect button). No console window appears: the Windows executable is built as a GUI-subsystem program (`-H=windowsgui`). |
| Any CLI flag (`--mode`, `--check`, `--listen`, `--version`, `--help`, `--headless`, `--no-update-check`) | Runs the console CLI in the calling terminal, exactly like v0.1. |
| `--gui` | Forces the desktop UI even when other flags are present (`--no-update-check` is honoured). |
| `--headless` | Forces the console proxy without opening the desktop window (useful in scripts). |

**CLI from a terminal on Windows**: the executable is GUI-subsystem so double-clicking never flashes a console. When you run it with flags from `cmd.exe` or PowerShell, NetMode attaches to that terminal (`AttachConsole`) and prints its output there. Because Windows does not wait for GUI-subsystem programs interactively, capture output through a pipe when you need it (for example `.\NetMode.exe --version | Out-String` in PowerShell or `.\NetMode.exe --help > help.txt`).

**Desktop window lifecycle**:

- The window loads `http://127.0.0.1:<random port>/?token=<session token>` in an Edge/Chrome `--app` window (`--window-size=1120,630`).
- NetMode does **not** tie its lifetime to the browser process. If Edge or Chrome is already running, the launched process hands the URL to the existing instance and exits within a second — the server keeps running and waits for the page.
- The page sends a heartbeat every 2 seconds. Closing the window sends a goodbye beacon; NetMode waits 2.5 s for fresh heartbeats (a page reload keeps the app alive) and then shuts down, stopping the proxy. A reload does not quit the app.
- If no page heartbeat arrives within 18 s after launch, NetMode opens the address in the system default browser; if that still does not connect, it shows a native dialog with the address to open manually.

**Desktop startup errors are never silent**: failures go to stderr, to `startup.log` in the NetMode settings folder, and to a native Windows `MessageBoxW` dialog.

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
  AAAA       : 2606:4700::6812:689, 2606:4700::6812:7f9
  HTTPS      : 1 . alpn=h2 ipv4hint=104.18.6.137,104.18.7.137 ech=AEX+DQBB... ipv6hint=...
  ECH        : advertised - ech=AEX+DQBB...
               (v0.2 only checks the advertisement; it does not perform an encrypted ECH handshake)
```

---

## Launch Update Check

When the proxy or desktop starts, NetMode checks GitHub for the latest published release **in the background** (non-blocking, 3-second timeout), so startup is never delayed and offline use is unaffected.

- Request: `GET https://api.github.com/repos/anormal-kim/NetMode/releases/latest`
  - `Accept: application/vnd.github+json`
  - `User-Agent: NetMode/<version>` (for example `NetMode/v0.2.0`)
- Version comparison: semantic versioning with an optional `v` prefix (for example `v0.2.0` vs `v0.3.0`), including pre-release precedence. Non-semver tags are treated as "no update" rather than causing an error.
- If a newer release exists:
  - **Desktop UI**: the styled in-app modal appears (`Download` / `Later`).
  - **Console CLI**: the console prints a short notice with the new version and release URL, and on Windows a native message box appears (`MessageBoxW` via `user32.dll`, no extra dependencies):
    - Title: `NetMode Update Available`
    - Body: `A new version of NetMode is available (<latest>).` / `You are currently running <current>.` / `Open the download page now?`
    - Buttons: **Yes / No** (`MB_YESNO | MB_ICONINFORMATION`)
    - Choosing **Yes** opens the release page in the default browser, but only after verifying the URL starts with `https://github.com/anormal-kim/NetMode/`.
- If no release has been published yet (HTTP 404) or the network request fails or times out, the check stays completely quiet.
- The check is skipped for `--version`, `--help`, `--check`, and when `--no-update-check` is passed.
- No telemetry is sent; the only network request is this public GitHub API call.

---

## Settings & Privacy

NetMode stores only app settings, in the OS user configuration folder — never inside the program folder or the repository:

- **Windows**: `%AppData%\NetMode\config.json`
- **macOS**: `~/Library/Application Support/NetMode/config.json`
- **Linux**: `~/.config/NetMode/config.json`

`config.json` fields: `mode`, `doh_url`, `split_size`, `proxy_port`, `welcome_completed` (plus a `schema` number). If the file is missing or corrupt, NetMode falls back to safe defaults.

The same folder may contain `startup.log`, a short timestamped record of desktop startup steps and errors (capped at 64 KB). It never contains the session token, the page URL, browsing data, or proxy traffic.

- No browsing logs, visited hosts, or traffic contents are written to disk.
- The proxy logger discards per-connection lines in desktop mode.

---

## Repository Layout

```text
NetMode/
├── .github/
│   └── workflows/
│       └── build.yml          # CI: core-and-windows (fmt/vet/test + Windows .exe + Linux smoke test)
│                              #     windows-installer (builds NetMode.exe, compiles NetMode-Setup.exe)
├── core/                      # Go module: github.com/anormal-kim/NetMode/core (zero external dependencies)
│   ├── go.mod
│   ├── config.go              # Version (v0.2.0), Mode enum (doh/split/ech), config, defaults, validation
│   ├── config_test.go
│   ├── doh.go                 # DoHResolver (RFC 8484 JSON API / application/dns-json)
│   ├── doh_test.go
│   ├── split.go               # ClientHello SNI parser, split logic, SplitConn, split relay
│   ├── tls_split_test.go
│   ├── ech.go                 # ECH parameter detection in HTTPS/SVCB records (SVCB fallback)
│   ├── ech_test.go
│   ├── update.go              # GitHub latest-release check, semver comparison, release URL allow-list
│   ├── update_test.go
│   ├── proxy.go               # Local HTTP CONNECT proxy (mode-specific behaviour)
│   ├── proxy_test.go
│   ├── gui/                   # Desktop backend: embedded web assets + loopback HTTP/JSON API
│   │   ├── embed.go           # //go:embed web  (the whole frontend lives inside the .exe)
│   │   ├── store.go           # Settings persistence (config.json in the OS user config dir)
│   │   ├── server.go          # 127.0.0.1-only API, per-session token, real proxy lifecycle, update state
│   │   ├── server_test.go     # API, persistence, proxy connect/disconnect, security and asset tests
│   │   └── web/               # Frontend (100% English, no personal data)
│   │       ├── index.html     # Welcome, Connect screen, menu sheet, update modal
│   │       └── assets/
│   │           ├── styles.css               # Sky-blue theme, responsive layouts, dash-flow animation
│   │           ├── app.js                   # State sync, SVG arch<->line morph, timer, settings, updates
│   │           ├── welcome-illustration.png # Clean line-art cropped from the approved mockup
│   │           ├── logo-mark.png            # Transparent-background logo mark
│   │           ├── favicon-64.png
│   │           └── fonts/                   # Inter (SIL OFL 1.1) + license
│   └── cmd/
│       └── netmode/
│           ├── main.go                  # Entry point: no args -> desktop UI, flags -> console CLI
│           ├── main_test.go
│           ├── desktop.go               # Desktop launcher: loopback server, window, lifecycle, startup log
│           ├── desktop_test.go
│           ├── launcher_windows.go      # Edge/Chrome --app window + ShellExecuteW/rundll32/cmd fallbacks
│           ├── launcher_other.go        # xdg-open / open fallback for development on macOS and Linux
│           ├── console_windows.go       # GUI-subsystem console attach (AttachConsole + CONOUT$), UTF-8 code page
│           ├── console_other.go
│           ├── update_notify.go         # Launch update notice, URL allow-list, platform hook
│           ├── update_popup_windows.go  # Windows MessageBoxW popup + error dialog + browser launch
│           ├── update_popup_other.go    # Non-Windows no-op fallbacks
│           └── rsrc_windows_amd64.syso  # Windows resources: NetMode.ico (6 sizes) + version info
├── installer/
│   ├── NetMode.iss            # Inno Setup script -> dist\installer\NetMode-Setup.exe
│   ├── assets/
│   │   ├── NetMode.ico        # Multi-resolution Windows icon (16, 32, 48, 64, 128, 256 px)
│   │   └── netmode-icon-1024.png
│   └── tools/
│       ├── make_ico.py        # Rebuilds NetMode.ico from the 1024px source (Pillow + numpy)
│       └── make_syso.py       # Rebuilds rsrc_windows_amd64.syso from NetMode.ico (stdlib only)
├── .gitignore
├── LICENSE                    # MIT
└── README.md
```

---

## Windows Release Format & Download

**Official Windows release format: `NetMode-Setup.exe` (Inno Setup installer).** A standalone portable `.exe` distribution is **not** part of the release plan.

The installer script in `installer/NetMode.iss` provides:

- Default install path `{autopf}\NetMode` (`Program Files\NetMode`), with a per-user install option
- Start Menu shortcut and an optional Desktop shortcut (unchecked by default)
- A proper uninstaller registered in Windows "Apps & features"
- The app icon (`installer\assets\NetMode.ico`) for the installer, shortcuts and `NetMode.exe`
- Installs the GUI executable as `NetMode.exe`

**CI artifacts** (every push to `main` runs `.github/workflows/build.yml`):

1. **`core-and-windows`** (ubuntu-latest): `gofmt` check → `go vet ./...` → `go test ./...` → cross-compiles `netmode-windows-amd64.exe` (GUI subsystem, icon + desktop UI embedded) → builds a Linux binary and smoke-tests the CLI → uploads artifact **`netmode-windows-exe`** (`core/dist/netmode-windows-amd64.exe`). This is the raw executable used by the installer and for development testing.
2. **`windows-installer`** (windows-latest): builds `core\dist\NetMode.exe`, installs Inno Setup via Chocolatey, compiles `installer\NetMode.iss` with the version read from `core/config.go`, and uploads artifact **`netmode-setup-exe`** (`dist/installer/NetMode-Setup.exe`) — the download for end users.

To download: open the repository's **[Actions](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)** tab → latest **Build** run → **Artifacts** → `netmode-setup-exe`.

> Note: the executable is unsigned, so Windows SmartScreen may show an "Unknown publisher" warning until the release is code-signed.

---

## Usage on Windows

```powershell
# 1) Desktop UI (no arguments — or double-click the .exe)
.\NetMode.exe

# 2) Help and version (console CLI)
.\NetMode.exe --help
.\NetMode.exe --version

# 3) Start the local proxy in DoH mode (default 127.0.0.1:8080)
.\NetMode.exe --headless --mode doh

# 4) In another terminal, test an HTTPS request through the proxy
curl.exe -x http://127.0.0.1:8080 https://example.com

# 5) SNI split mode (2 segments by default; use --split-size 4 for finer chunks)
.\NetMode.exe --headless --mode split --split-size 2

# 6) ECH advertisement check mode
.\NetMode.exe --headless --mode ech

# 7) Run DNS/ECH diagnostics for one domain and exit
.\NetMode.exe --check example.com

# 8) Force the desktop UI from a terminal, skipping the update check
.\NetMode.exe --gui --no-update-check
```

**Using the proxy**

- In the desktop UI, press **Connect**; the status line shows the local proxy address (`127.0.0.1:8080` by default) that apps should use as their HTTPS proxy.
- In console mode, point your app's HTTPS proxy setting at the local address printed at startup.
- `curl` example: `curl.exe -x http://127.0.0.1:8080 https://example.com`
- Browsers need their own proxy setting (or a proxy extension) separate from this executable.
- In console mode press `Ctrl+C` to stop; in desktop mode close the app window (or press **Disconnect** first).

**Text encoding on Windows consoles**: CLI runs switch the attached console to UTF-8 (code page 65001) so punctuation and messages render correctly in `cmd.exe` and PowerShell.

---

## Options

| Flag | Default | Description |
|---|---|---|
| *(no arguments)* | | Opens the desktop UI window |
| `--mode <doh\|split\|ech>` | `doh` | Operating mode |
| `--listen <host:port>` | `127.0.0.1:8080` | Local HTTP CONNECT proxy address (console mode) |
| `--doh-url <url>` | `https://cloudflare-dns.com/dns-query` | DoH endpoint (RFC 8484 JSON API, `application/dns-json`) |
| `--split-size <2–64>` | `2` | Number of TCP segments for the ClientHello. `2` = standard split inside the SNI hostname; `3+` = finer even chunks |
| `--split-delay-ms <ms>` | `10` | Delay between split segments in milliseconds |
| `--check <domain>` | (none) | Print A/AAAA and HTTPS/ECH diagnostics, then exit |
| `--gui` | | Open the desktop UI window (default when started with no arguments) |
| `--headless` | | Run the console proxy without opening the desktop window |
| `--no-update-check` | (off) | Skip the GitHub latest-release check on launch |
| `--version` | | Print version |
| `--help` | | Print help |

---

## Desktop API (loopback only)

The desktop window talks to a small HTTP + JSON server compiled into the binary:

- Binds **`127.0.0.1:0`** — loopback only, on a random free port picked per launch. Nothing on the LAN can reach it.
- Every launch generates a random **per-session token** (`crypto/rand`, 192 bits, hex). The page URL carries it once (`/?token=…`), the page sends it as `X-NetMode-Token` on every API call, and the server compares it in constant time. Requests with a foreign `Host` header or a cross-origin `Origin` are rejected.
- The page is served with a strict Content-Security-Policy (`default-src 'self'`, no inline scripts) and `Referrer-Policy: no-referrer`.
- The token is never written to disk or to the startup log.

| Endpoint | Method | Purpose |
|---|---|---|
| `/api/state` | GET | Current mode, connected flag, proxy address, first-run flag, settings, update state, version |
| `/api/welcome/done` | POST | Persist `welcome_completed: true` (first-run screen shown once) |
| `/api/welcome/reset` | POST | Persist `welcome_completed: false` (menu: Reset Welcome Screen) |
| `/api/connect` | POST | Starts the **real** `core.Proxy` on `127.0.0.1:<proxy port>` with the selected mode |
| `/api/disconnect` | POST | Stops the proxy and closes the listener |
| `/api/mode` | POST | Switch mode (`doh` / `split` / `ech`); restarts the proxy if connected |
| `/api/settings` | POST | Update DoH URL, split size (2–64), proxy port (1–65535); restarts the proxy if the port changed |
| `/api/check-update` | POST | Calls `core.CheckForUpdate` and returns the update state |
| `/api/ping` / `/api/bye` | POST | Window heartbeat and goodbye beacon used for the desktop lifecycle |

---

## Building Locally

Requires **Go 1.23+**. There are no external Go dependencies (standard library only).

```bash
cd core

# Format check, static checks, unit tests
gofmt -l .
go vet ./...
go test ./... -count=1 -v

# Windows .exe (amd64) — GUI subsystem, embedded icon + desktop UI
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -H=windowsgui" \
  -o dist/netmode-windows-amd64.exe ./cmd/netmode

# Linux binary for local testing
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -o dist/netmode-linux-amd64 ./cmd/netmode
./dist/netmode-linux-amd64 --version
```

Regenerating the Windows resources (only needed when the icon changes; Python 3.9+):

```bash
python3 installer/tools/make_ico.py     # installer/assets/netmode-icon-1024.png -> installer/assets/NetMode.ico
python3 installer/tools/make_syso.py --ico installer/assets/NetMode.ico --version v0.2.0 \
  --output core/cmd/netmode/rsrc_windows_amd64.syso
```

- `make_ico.py` (Pillow + numpy) cuts the rounded tile out of its white canvas, un-mixes the anti-aliased rim, resamples to 16/32/48/64/128/256 px and writes 32-bit DIB frames (small sizes) plus PNG frames (128/256 px).
- `make_syso.py` (standard library only) writes a COFF object with an `.rsrc` section containing `RT_ICON`, `RT_GROUP_ICON` and `RT_VERSION`. Go links any `*_windows_amd64.syso` file found next to the package sources automatically — no windres or rsrc.exe needed.

Building the installer requires [Inno Setup 6](https://jrsoftware.org/isinfo.php) on Windows (or the `windows-installer` CI job):

```powershell
cd core
go build -trimpath -ldflags "-s -w -H=windowsgui" -o dist/NetMode.exe ./cmd/netmode
cd ..
iscc installer\NetMode.iss /DAppVersion=0.2.0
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
4. Report the result (cached per domain) and connect with standard TLS — v0.2 does not perform an encrypted ECH handshake

**Desktop UI**

1. `netmode` with no arguments starts the embedded loopback API server (`127.0.0.1:0`, random per-session token)
2. The page is opened in an Edge/Chrome `--app` window at 1120×630 (fallbacks: system default browser via `ShellExecuteW`, `rundll32`, `cmd /c start`)
3. The page reads `/api/state`, shows the welcome screen on first launch, and drives the Connect circle, mode pill, timer and signature line from API responses
4. **Connect** calls `/api/connect`, which builds a real `core.Proxy` from the saved settings, binds `127.0.0.1:<proxy port>` and serves it in the background; **Disconnect** cancels it
5. Closing the window (goodbye beacon + heartbeat watchdog) or pressing `Ctrl+C` stops the proxy and exits

**Launch update check**

1. A background goroutine queries `https://api.github.com/repos/anormal-kim/NetMode/releases/latest` with a 3-second timeout
2. The returned `tag_name` is compared with the running version using semantic-version precedence
3. If it is newer, the desktop UI shows the in-app modal, or the console CLI prints a notice and (on Windows) shows a `MessageBoxW` dialog offering to open the verified release URL
4. 404 (no release yet), network errors, and timeouts are silently ignored

---

## Security & Limitations

- NetMode is a **general-purpose, educational/privacy network utility**. It does not embed lists of circumvention sites or ISP-specific evasion payloads; it only implements standard DNS/TLS behaviour.
- The proxy itself has no authentication, so it binds **`127.0.0.1` (loopback) only**. The desktop UI keeps that restriction: the port field only accepts `127.0.0.1:<port>`.
- The desktop API server is bound to `127.0.0.1` on a random port and protected by a per-session random token, constant-time comparison, `Host`/`Origin` checks and a strict CSP.
- It is a local HTTP CONNECT proxy: `curl` and apps must be configured to use it. It does not transparently intercept system-wide traffic.
- It uses the DoH JSON API (`application/dns-json`). Some DoH servers do not implement this format; Cloudflare, Google, and Quad9 do.
- The update dialog only opens URLs that start with `https://github.com/anormal-kim/NetMode/`; any other URL is rejected.
- Settings and the optional startup log live in the OS user config folder; Free of secrets: the session token, page URL, and browsing data are never written to disk.

---

## Roadmap

- [x] **v0.1** — Go core with three real modes (`doh`, `split`, `ech`) + Windows console executable + non-blocking launch update check with native Windows `MessageBoxW` prompt + Inno Setup script scaffold
- [x] **v0.2** — Embedded desktop GUI (welcome screen, Connect screen with animated arch/line, frosted menu, update modal, narrow layout) + multi-size `NetMode.ico` embedded into `NetMode.exe` + `NetMode-Setup.exe` built in GitHub Actions (`windows-installer` job) + GUI-subsystem executable with zero console flash + visible startup error dialogs and `startup.log`
- [ ] **Phase 2 — Android `.apk`**
  - Android Gradle/Kotlin app (minSdk 26, targetSdk 35) that provides the same three modes by binding `core` with **`gomobile bind`**
  - Kotlin `VpnService` (`NetModeVpnService`) for VPN permission and interface wiring
  - Add an `android-apk` job to GitHub Actions that produces a debug `.apk` artifact

---

## License

[MIT](LICENSE) © 2026 anormal-kim
