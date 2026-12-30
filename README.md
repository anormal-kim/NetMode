# NetMode

[![Build](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml/badge.svg)](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)

**A mode-selectable network utility** — one dependency-free Go core and a Windows console `.exe` for DNS-over-HTTPS, TLS ClientHello (SNI) splitting, ECH advertisement checks, and a WireGuard configuration stub.

> v0.1 focuses on the Go core (`core/`) and the Windows console executable (`cmd/netmode/`). The Windows GUI/tray and the Android `.apk` are planned for later phases — see the [Roadmap](#roadmap).

---

## v0.1 Status (what is real, what is a stub)

| Feature | v0.1 status | What it actually does |
|---|---|---|
| Local HTTP CONNECT proxy | ✅ Working | Relays `CONNECT host:port` tunnels on `127.0.0.1:8080` (configurable) |
| `doh` mode | ✅ Working | Resolves A/AAAA via DNS-over-HTTPS (JSON API, `application/dns-json`) and dials the resolved IP directly |
| `split` mode | ✅ Working | Reads the TLS ClientHello and splits it across multiple TCP writes — two segments cut inside the SNI hostname by default, or 3–64 even chunks |
| `ech` mode | ✅ Advertisement check only | Queries HTTPS (type 65) records for the `ech` parameter (falls back to SVCB type 64), reports the result to the console, then relays as **normal TLS** |
| `vpn` mode | 🧩 Configuration/status stub | Validates and displays a user-supplied WireGuard configuration (endpoint, public key, allowed IPs, MTU). **No tunnel, handshake, or encryption is performed** |
| Windows GUI / tray | ❌ Not yet | v0.1 is console-only (GUI design is still being decided) |
| Android `.apk` | 🚧 Phase 2 (roadmap) | See [Roadmap](#roadmap) |

**What v0.1 does NOT do**

- It does **not** perform the encrypted ECH handshake. Go's standard library does not expose an ECH client, so v0.1 only reports whether a domain advertises ECH and connects with regular TLS.
- It does **not** open a WireGuard tunnel. `vpn` mode is configuration validation and status reporting only.
- It does **not** proxy plain HTTP requests (`GET http://...` returns 405). It is an HTTPS `CONNECT` tunnel proxy.

---

## The 4 Modes

| Mode | One-line description | Example |
|---|---|---|
| `doh` | Every target hostname is resolved through DoH and dialed directly by IP (the system resolver is never used) | `netmode --mode doh` |
| `split` | Splits the TLS ClientHello across multiple TCP segments (the default two-segment split cuts inside the SNI hostname) | `netmode --mode split --split-size 2` |
| `ech` | Before connecting, checks HTTPS/SVCB records for ECH advertisement and prints the result (v0.1 then connects with normal TLS) | `netmode --mode ech` |
| `vpn` | Validates and reports a user-supplied WireGuard configuration (v0.1 configuration/status stub) | `netmode --mode vpn --vpn-endpoint vpn.example.com:51820 --vpn-public-key <base64>` |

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

## Repository Layout

```text
NetMode/
├── .github/
│   └── workflows/
│       └── build.yml          # CI: core-and-windows (format, vet, tests, Windows .exe build, artifact upload)
├── core/                      # Go module: github.com/anormal-kim/NetMode/core (zero external dependencies)
│   ├── go.mod
│   ├── config.go              # Mode enum (doh/split/ech/vpn), config, defaults, validation
│   ├── config_test.go
│   ├── doh.go                 # DoHResolver (RFC 8484 JSON API / application/dns-json)
│   ├── doh_test.go
│   ├── split.go               # ClientHello SNI parser, split logic, SplitConn, split relay
│   ├── tls_split_test.go
│   ├── ech.go                 # ECH parameter detection in HTTPS/SVCB records (SVCB fallback)
│   ├── ech_test.go
│   ├── vpn.go                 # WireGuard config schema + status stub (tunnel planned for v0.2)
│   ├── proxy.go               # Local HTTP CONNECT proxy (mode-specific behaviour)
│   ├── proxy_test.go
│   └── cmd/
│       └── netmode/
│           ├── main.go             # Console CLI (Windows .exe entrypoint)
│           ├── main_test.go
│           ├── console_windows.go  # Sets the Windows console to UTF-8 (code page 65001)
│           └── console_other.go
├── .gitignore
├── LICENSE                    # MIT
└── README.md
```

---

## Download (GitHub Actions artifact)

Builds run automatically on GitHub Actions, and the resulting `.exe` is published as a **workflow artifact**.

1. Open the repository's **[Actions](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)** tab
2. Click the latest **Build** run
3. Download **`netmode-windows-exe`** from the **Artifacts** section (a zip file)
4. Unzip it to get **`netmode-windows-amd64.exe`** — a single standalone executable, no installer needed

Every push to `main` runs the `core-and-windows` job:

- `gofmt` check → `go vet ./...` → `go test ./...` → cross-compile the Windows `.exe` → smoke-test the CLI with a Linux build → upload the `netmode-windows-exe` artifact

> Note: v0.1 is an unsigned open-source executable, so Windows SmartScreen may show an "Unknown publisher" warning. Choose "More info → Run anyway".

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

# 7) Validate / display a WireGuard configuration (v0.1 stub — no tunnel is opened)
.\netmode-windows-amd64.exe --mode vpn --vpn-endpoint vpn.example.com:51820 --vpn-public-key <base64-public-key>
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
| `--mode <doh\|split\|ech\|vpn>` | `doh` | Operating mode |
| `--listen <host:port>` | `127.0.0.1:8080` | Local HTTP CONNECT proxy address |
| `--doh-url <url>` | `https://cloudflare-dns.com/dns-query` | DoH endpoint (RFC 8484 JSON API, `application/dns-json`) |
| `--split-size <2–64>` | `2` | Number of TCP segments for the ClientHello. `2` = standard split inside the SNI hostname; `3+` = finer even chunks |
| `--split-delay-ms <ms>` | `10` | Delay between split segments in milliseconds |
| `--check <domain>` | (none) | Print A/AAAA and HTTPS/ECH diagnostics, then exit |
| `--vpn-endpoint <host:port>` | (none) | WireGuard endpoint (v0.1 configuration/status stub) |
| `--vpn-public-key <base64>` | (none) | WireGuard server public key (base64-encoded 32 bytes) |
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
4. Print the result to the console (cached per domain) and connect with normal TLS — v0.1 does not do an encrypted ECH handshake

**`vpn` mode**

- Validates endpoint (`host:port`), public key (base64, 32 bytes), allowed IPs (CIDR), and MTU, then prints the status.
- Does not open a tunnel; `VPNTunnel.Start` returns `ErrVPNNotImplemented`. The actual WireGuard tunnel is planned for v0.2.

---

## Security & Limitations

- NetMode is a **general-purpose, educational/privacy network utility**. It does not embed lists of circumvention sites or ISP-specific evasion payloads; it only implements standard DNS/TLS behaviour.
- The v0.1 proxy has no authentication, so binding it to **`127.0.0.1` (localhost) only** is recommended.
- It is a local HTTP CONNECT proxy: `curl` and apps must be configured to use it. It does not transparently intercept system-wide traffic.
- It uses the DoH JSON API (`application/dns-json`). Some DoH servers do not implement this format; Cloudflare, Google, and Quad9 do.

---

## Roadmap

- [x] **v0.1** — Go core (DoH / SNI split / ECH advertisement check / VPN config stub) + Windows console `.exe` + GitHub Actions CI (`core-and-windows`, `netmode-windows-exe` artifact)
- [ ] **v0.2**
  - WireGuard tunnel integration: UDP handshake and encrypted transport using a user-supplied configuration (for example, connecting to a self-hosted server such as an AWS `t4g.nano`)
  - Windows tray / GUI (once the design is settled)
  - Evaluate real ECH handshake support (if it is out of reach for the Go standard library, consider a dedicated library)
- [ ] **Phase 2 — Android `.apk`**
  - Android Gradle/Kotlin app (minSdk 26, targetSdk 35) that provides the same four modes by binding `core` with **`gomobile bind`**
  - Kotlin `VpnService` (`NetModeVpnService`) for VPN permission and interface wiring
  - Add an `android-apk` job to GitHub Actions that produces a debug `.apk` artifact

---

## License

[MIT](LICENSE) © 2026 anormal-kim
