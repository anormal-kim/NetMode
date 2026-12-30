# NetMode

[![Build](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml/badge.svg)](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)

**모드 선택형 네트워크 유틸리티** — 하나의 Go 코어와 Windows 콘솔 `.exe`로 DoH, TLS ClientHello(SNI) 분할, ECH 광고 확인, WireGuard 설정 스텁을 다룹니다.

> 한국어 본문 아래에 짧은 [English summary](#english-summary)가 있습니다.

---

## v0.1 현재 상태 (정직한 범위)

v0.1은 **Go 코어(`core/`) + Windows 콘솔 `.exe`(`cmd/netmode`) + GitHub Actions 빌드**까지입니다.

| 기능 | v0.1 상태 | 실제로 하는 일 |
|---|---|---|
| 로컬 HTTP CONNECT 프록시 | ✅ 실제 동작 | `127.0.0.1:8080`(변경 가능)에서 `CONNECT host:port` 터널을 릴레이 |
| `doh` 모드 | ✅ 실제 동작 | DoH(JSON API, `application/dns-json`)로 A/AAAA를 조회하고 확인된 IP로 직접 연결 |
| `split` 모드 | ✅ 실제 동작 | TLS ClientHello를 읽어 SNI 호스트 이름 중간(기본 2분할) 또는 3~64 세그먼트로 나누어 전송 |
| `ech` 모드 | ✅ 광고 확인 (핸드셰이크는 아님) | HTTPS(type 65) 레코드의 `ech` 파라미터를 조회(실패 시 SVCB type 64 폴백)해 콘솔에 표시한 뒤 **일반 TLS로 연결** |
| `vpn` 모드 | 🧩 설정/상태 스텁 | WireGuard 엔드포인트·공개키·AllowedIPs·MTU 검증과 상태 출력만. **실제 터널(핸드셰이크·암호화)은 없음** |
| Windows GUI/트레이 | ❌ 아직 없음 | v0.1은 콘솔 CLI 전용 (GUI 디자인은 별도 진행 중) |
| Android `.apk` | 🚧 Phase 2 (로드맵) | 아래 [로드맵](#로드맵) 참고 |

**v0.1이 하지 않는 것**

- ECH **암호화 클라이언트 핸드셰이크**는 하지 않습니다. Go 표준 라이브러리만으로는 지원되지 않아 v0.1은 "이 도메인이 ECH를 광고하는지"만 확인하고 일반 TLS로 연결합니다.
- WireGuard **UDP 터널 전송**은 없습니다. `vpn` 모드는 설정 스키마 검증과 상태 표시만 합니다.
- 평문 HTTP 프록시 요청(`GET http://...`)은 지원하지 않습니다(405). HTTPS용 `CONNECT` 터널 전용입니다.

---

## 4가지 모드

| 모드 | 한 줄 설명 | 실행 예 |
|---|---|---|
| `doh` | 모든 대상 도메인을 DoH로 조회한 뒤 확인된 IP로 직접 연결 (시스템 DNS 미사용) | `netmode --mode doh` |
| `split` | TLS ClientHello를 여러 TCP 세그먼트로 분할 전송 (기본 2분할은 SNI 호스트 이름 중간에서 분할) | `netmode --mode split --split-size 2` |
| `ech` | 연결 전 HTTPS/SVCB 레코드로 ECH 광고 여부를 확인해 콘솔에 표시 (v0.1은 일반 TLS 연결) | `netmode --mode ech` |
| `vpn` | 사용자 제공 WireGuard 설정을 검증·표시 (v0.1 설정/상태 스텁) | `netmode --mode vpn --vpn-endpoint vpn.example.com:51820 --vpn-public-key <base64>` |

추가로 `--check <도메인>`을 주면 프록시를 띄우지 않고 DNS(A/AAAA)와 HTTPS/ECH 지원만 진단하고 종료합니다.

```text
> netmode --check crypto.cloudflare.com
[NetMode] DNS/ECH 진단: crypto.cloudflare.com
  DoH 서버 : https://cloudflare-dns.com/dns-query
  A        : 104.18.6.137, 104.18.7.137
  AAAA     : 2606:4700::6812:689, 2606:4700::6812:789
  HTTPS    : 1 . alpn=h2 ipv4hint=104.18.6.137,104.18.7.137 ech=AEX+DQBB... ipv6hint=...
  ECH      : 광고됨 - ech=AEX+DQBB...
             (v0.1은 광고 여부만 확인하며, 실제 ECH 암호화 핸드셰이크는 하지 않습니다)
```

---

## 저장소 구조

```text
NetMode/
├── .github/
│   └── workflows/
│       └── build.yml          # CI: core-and-windows (테스트 + Windows .exe 빌드 + 아티팩트 업로드)
├── core/                      # Go 모듈: github.com/anormal-kim/NetMode/core (*의존성 0 — 표준 라이브러리만*)
│   ├── go.mod
│   ├── config.go              # 모드 enum(doh/split/ech/vpn), 설정, 기본값, 검증
│   ├── config_test.go
│   ├── doh.go                 # DoHResolver (RFC 8484 JSON API / application/dns-json)
│   ├── doh_test.go
│   ├── split.go               # ClientHello SNI 파서, 분할 로직, SplitConn, 분할 릴레이
│   ├── tls_split_test.go
│   ├── ech.go                 # HTTPS/SVCB 레코드에서 ech 파라미터 탐지 (SVCB 폴백)
│   ├── ech_test.go
│   ├── vpn.go                 # WireGuard 설정 스키마 + 상태 스텁 (v0.2에서 터널 구현 예정)
│   ├── proxy.go               # 로컬 HTTP CONNECT 프록시 (모드별 동작)
│   ├── proxy_test.go
│   └── cmd/
│       └── netmode/
│           ├── main.go             # 콘솔 CLI (Windows .exe 진입점)
│           ├── main_test.go
│           ├── console_windows.go  # Windows 콘솔 코드페이지 UTF-8(65001) 설정
│           └── console_other.go
├── .gitignore
├── LICENSE                    # MIT
└── README.md
```

---

## 다운로드 (GitHub Actions 산출물)

빌드는 GitHub Actions에서 자동으로 돌고, 결과 `.exe`는 **Actions → Artifacts**에 올라갑니다.

1. 저장소의 **[Actions](https://github.com/anormal-kim/NetMode/actions/workflows/build.yml)** 탭으로 이동
2. 최신 **Build** 실행을 클릭
3. 페이지 아래 **Artifacts**에서 **`netmode-windows-exe`** 다운로드 (zip)
4. 압축을 풀면 **`netmode-windows-amd64.exe`** (단일 실행 파일, 별도 설치 불필요)

`main`에 푸시할 때마다 `core-and-windows` 잡이 실행됩니다:

- `gofmt` 검사 → `go vet ./...` → `go test ./...` → Windows `.exe` 크로스 컴파일 → Linux 바이너리로 CLI 스모크 테스트 → `netmode-windows-exe` 아티팩트 업로드

> 참고: v0.1은 아직 코드 서명이 없는 오픈소스 실행 파일이라 Windows SmartScreen이 "알 수 없는 게시자" 경고를 띄울 수 있습니다. "추가 정보 → 실행"을 선택하면 됩니다.

---

## Windows에서 사용하기

```powershell
# 1) 도움말 · 버전
.\netmode-windows-amd64.exe --help
.\netmode-windows-amd64.exe --version

# 2) DoH 모드로 로컬 프록시 시작 (기본 127.0.0.1:8080)
.\netmode-windows-amd64.exe --mode doh

# 3) 다른 터미널에서 프록시를 거쳐 HTTPS 요청 테스트
curl.exe -x http://127.0.0.1:8080 https://example.com

# 4) SNI 분할 모드 (기본 2 세그먼트, 더 잘게 쪼개려면 --split-size 4 등)
.\netmode-windows-amd64.exe --mode split --split-size 2

# 5) ECH 광고 확인 모드
.\netmode-windows-amd64.exe --mode ech

# 6) 특정 도메인 DNS/ECH 진단만 하고 종료
.\netmode-windows-amd64.exe --check example.com

# 7) WireGuard 설정 검증/상태 표시 (v0.1은 스텁 — 터널은 열지 않음)
.\netmode-windows-amd64.exe --mode vpn --vpn-endpoint vpn.example.com:51820 --vpn-public-key <base64-공개키>
```

**프록시 사용**

- 콘솔에 표시되는 로컬 주소(기본 `http://127.0.0.1:8080`)를 HTTPS 프록시로 설정하면 됩니다.
- `curl` 예: `curl.exe -x http://127.0.0.1:8080 https://example.com`
- 브라우저는 실행 파일과 별개로 프록시 설정(또는 프록시 확장)이 필요합니다.
- 종료는 콘솔에서 `Ctrl+C`.

**Windows 콘솔 한글 표시**: 실행 파일이 시작할 때 콘솔 코드페이지를 UTF-8(65001)로 바꾸므로 cmd.exe·PowerShell에서 한글 상태 메시지가 깨지지 않습니다.

---

## 옵션

| 옵션 | 기본값 | 설명 |
|---|---|---|
| `--mode <doh\|split\|ech\|vpn>` | `doh` | 동작 모드 |
| `--listen <host:port>` | `127.0.0.1:8080` | 로컬 HTTP CONNECT 프록시 주소 |
| `--doh-url <url>` | `https://cloudflare-dns.com/dns-query` | DoH 엔드포인트 (RFC 8484 JSON API, `application/dns-json`) |
| `--split-size <2~64>` | `2` | ClientHello를 나눌 TCP 세그먼트 수. `2` = 표준 2분할(SNI 중간 분할), `3` 이상 = 균등 세분할 |
| `--split-delay-ms <ms>` | `10` | 분할 세그먼트 사이 지연(밀리초) |
| `--check <도메인>` | (없음) | A/AAAA·HTTPS/ECH 진단만 출력하고 종료 |
| `--vpn-endpoint <host:port>` | (없음) | WireGuard 엔드포인트 (v0.1 설정/상태 스텁) |
| `--vpn-public-key <base64>` | (없음) | WireGuard 서버 공개키 (base64로 인코딩된 32바이트) |
| `--version` | | 버전 출력 |
| `--help` | | 도움말 출력 |

---

## 로컬 빌드 & 테스트

Go **1.23+**가 필요합니다. 외부 Go 의존성은 없습니다(표준 라이브러리만 사용).

```bash
cd core

# 포맷 검사 · 정적 검사 · 단위 테스트
gofmt -l .
go vet ./...
go test ./... -count=1 -v

# Windows .exe (amd64) 크로스 컴파일
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" \
  -o dist/netmode-windows-amd64.exe ./cmd/netmode

# 로컬 테스트용 Linux 바이너리
GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath \
  -o dist/netmode-linux-amd64 ./cmd/netmode
./dist/netmode-linux-amd64 --version
```

---

## 동작 원리 (간단히)

**`doh` 모드**

```text
클라이언트 --CONNECT host:port--> NetMode --DoH(JSON) A/AAAA--> IP --TCP 직접 연결--> 대상
                                  (시스템 DNS 사용 안 함)
```

**`split` 모드**

1. 대상 도메인을 DoH로 조회해 IP로 TCP 연결
2. 클라이언트가 보낸 첫 TLS 레코드(ClientHello)를 읽어 SNI 호스트 이름을 파싱
3. 기본 2분할: SNI 호스트 이름 중간에서 두 조각으로 나눠 두 번의 TCP `write`로 전송(사이에 지연)
4. `--split-size N`(3~64): ClientHello를 N개의 균등 조각으로 나눠 전송
5. 나머지 데이터는 그대로 릴레이. TLS가 아닌 스트림은 분할하지 않고 통과

**`ech` 모드**

1. 대상 도메인의 HTTPS(type 65) 레코드를 DoH로 조회
2. 레코드 데이터에서 `ech="..."`(또는 따옴표 없는 `ech=...`) 파라미터를 탐지
3. HTTPS 조회가 실패하면 SVCB(type 64)로 폴백
4. 결과를 콘솔에 표시하고(도메인별 캐시) 일반 TLS로 연결 (v0.1은 ECH 암호화 핸드셰이크 없음)

**`vpn` 모드**

- 엔드포인트(`host:port`), 공개키(base64 32바이트), AllowedIPs(CIDR), MTU를 검증하고 상태를 출력합니다.
- 터널을 열지 않으며, `VPNTunnel.Start`는 `ErrVPNNotImplemented`를 반환합니다. (v0.2에서 WireGuard 터널 구현 예정)

---

## 안전 / 한계

- NetMode는 **교육·개인정보 보호 목적의 일반 네트워크 유틸리티**입니다. 특정 우회 사이트 목록이나 통신사별 회피 페이로드를 내장하지 않으며, 표준 DNS/TLS 동작만 다룹니다.
- v0.1 프록시에는 인증이 없으므로 **`127.0.0.1`(로컬) 바인딩만 권장**합니다.
- 로컬 HTTP CONNECT 프록시이므로 `curl`·앱 설정으로 직접 프록시를 지정해야 합니다. 시스템 전체 트래픽을 자동으로 가로채지 않습니다.
- DoH JSON API(`application/dns-json`)를 사용합니다. 일부 DoH 서버는 이 형식을 지원하지 않을 수 있습니다(Cloudflare·Google·Quad9 등은 지원).

---

## 로드맵

- [x] **v0.1** — Go 코어(DoH / SNI 분할 / ECH 광고 확인 / VPN 설정 스텁) + Windows 콘솔 `.exe` + GitHub Actions CI(`core-and-windows`, `netmode-windows-exe` 아티팩트)
- [ ] **v0.2**
  - WireGuard 터널 통합: 사용자 제공 설정으로 UDP 핸드셰이크·암호화 터널 구현 (예: AWS `t4g.nano` 같은 자가 호스팅 서버 연결)
  - Windows 트레이/GUI (디자인 확정 후)
  - ECH 암호화 핸드셰이크 지원 검토 (Go 표준 라이브러리 범위 밖이면 별도 라이브러리 검토)
- [ ] **Phase 2 — Android `.apk`**
  - Android Gradle/Kotlin 앱(minSdk 26, targetSdk 35)에 **`gomobile bind`**로 `core`를 바인딩해 같은 4가지 모드를 제공
  - Kotlin `VpnService`(`NetModeVpnService`)로 VPN 권한·인터페이스 연동
  - GitHub Actions에 `android-apk` 잡을 추가해 debug `.apk` 아티팩트 생성

---

## 라이선스

[MIT](LICENSE) © 2026 anormal-kim

---

## English summary

**NetMode** is a mode-selectable network utility: a dependency-free Go core plus a Windows console `.exe` that runs a local HTTP CONNECT proxy with four modes:

- **`doh`** — resolves every CONNECT target via DNS-over-HTTPS (JSON API, `application/dns-json`) and dials the resolved IP directly.
- **`split`** — splits each TLS ClientHello across multiple TCP writes (default: two segments cut inside the SNI hostname; `--split-size 3..64` for finer chunks).
- **`ech`** — checks HTTPS (type 65) records for the `ech` SvcParam (with SVCB type 64 fallback) and reports whether the domain advertises ECH, then relays as normal TLS. **v0.1 does not perform the encrypted ECH handshake.**
- **`vpn`** — validates and reports a user-supplied WireGuard configuration (endpoint, public key, allowed IPs, MTU). **v0.1 is a configuration/status stub only; no tunnel is opened.**

Also included: `--check <domain>` DNS/ECH diagnostics, comprehensive unit tests (`go test ./...`), and a GitHub Actions workflow (`core-and-windows`) that tests the code and publishes the `netmode-windows-amd64.exe` build as the `netmode-windows-exe` artifact.

The Windows GUI/tray and the Android `.apk` (via `gomobile bind` + Kotlin `VpnService`) are planned for later phases. Licensed under MIT.
