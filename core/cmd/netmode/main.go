// Command netmode is the Windows (and cross-platform) console entrypoint for
// NetMode's mode-selectable local HTTP CONNECT proxy.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/anormal-kim/NetMode/core"
)

const usageText = `NetMode v0.1.0 - 모드 선택형 네트워크 유틸리티 (로컬 HTTP CONNECT 프록시)

사용법:
  netmode [옵션]

모드 (--mode):
  doh     DoH(JSON API)로 도메인을 조회하고 확인된 IP로 직접 연결
  split   TLS ClientHello를 여러 TCP 세그먼트로 나누어 전송 (기본 2분할)
  ech     HTTPS/SVCB 레코드에서 ECH 광고 여부를 확인 (v0.1은 일반 TLS로 연결)
  vpn     WireGuard 설정 검증·상태 표시 (v0.1 스텁, 터널은 v0.2)

옵션:
  --mode string            동작 모드: doh | split | ech | vpn (기본 "doh")
  --listen string          로컬 프록시 주소 (기본 "127.0.0.1:8080")
  --doh-url string         DoH 엔드포인트 URL (기본 "https://cloudflare-dns.com/dns-query")
  --split-size int         ClientHello를 나눌 TCP 세그먼트 수, 2~64 (기본 2)
  --split-delay-ms int     세그먼트 사이 지연(ms) (기본 10)
  --check string           도메인의 DNS(A/AAAA)·HTTPS/ECH 지원만 확인하고 종료
  --vpn-endpoint string    WireGuard 엔드포인트 host:port (v0.1 설정 스텁)
  --vpn-public-key string  WireGuard 서버 공개키 base64 (v0.1 설정 스텁)
  --version                버전 출력
  --help                   이 도움말 출력

예시:
  netmode --mode doh --listen 127.0.0.1:8080
  netmode --mode split --split-size 2
  netmode --mode ech
  netmode --check example.com
  netmode --mode vpn --vpn-endpoint vpn.example.com:51820 --vpn-public-key <base64>

프록시 사용 (다른 터미널에서):
  curl -x http://127.0.0.1:8080 https://example.com
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	setupConsole()

	fs := flag.NewFlagSet("netmode", flag.ContinueOnError)
	fs.SetOutput(stderr)
	// Usage is printed explicitly below so --help goes to stdout and parse
	// errors show the full help on stderr.
	fs.Usage = func() {}

	modeFlag := fs.String("mode", string(core.ModeDoH), "")
	listenFlag := fs.String("listen", core.DefaultListen, "")
	dohURLFlag := fs.String("doh-url", core.DefaultDoHURL, "")
	splitSizeFlag := fs.Int("split-size", core.DefaultSplitSize, "")
	splitDelayFlag := fs.Int("split-delay-ms", int(core.DefaultSplitDelay/time.Millisecond), "")
	checkFlag := fs.String("check", "", "")
	vpnEndpointFlag := fs.String("vpn-endpoint", "", "")
	vpnPublicKeyFlag := fs.String("vpn-public-key", "", "")
	versionFlag := fs.Bool("version", false, "")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return 0
		}
		fmt.Fprint(stderr, usageText)
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "[NetMode] 알 수 없는 인자: %s\n\n", strings.Join(fs.Args(), " "))
		fmt.Fprint(stderr, usageText)
		return 2
	}
	if *versionFlag {
		fmt.Fprintf(stdout, "NetMode %s\n", core.Version)
		return 0
	}

	cfg := core.DefaultConfig()
	mode, err := core.ParseMode(*modeFlag)
	if err != nil {
		fmt.Fprintf(stderr, "[NetMode] 설정 오류: %v\n", err)
		return 2
	}
	cfg.Mode = mode
	cfg.Listen = *listenFlag
	cfg.DoHURL = *dohURLFlag
	cfg.SplitSize = *splitSizeFlag
	cfg.SplitDelay = time.Duration(*splitDelayFlag) * time.Millisecond
	cfg.VPN.Endpoint = strings.TrimSpace(*vpnEndpointFlag)
	cfg.VPN.PublicKey = strings.TrimSpace(*vpnPublicKeyFlag)
	cfg.Normalize()

	if err := cfg.Validate(); err != nil {
		fmt.Fprintf(stderr, "[NetMode] 설정 오류: %v\n", err)
		return 2
	}

	if domain := strings.TrimSpace(*checkFlag); domain != "" {
		return runCheck(stdout, cfg.DoHURL, domain)
	}

	if cfg.Mode == core.ModeVPN {
		return runVPNStatus(stdout, cfg)
	}

	p, err := core.NewProxy(cfg, log.New(stdout, "", 0))
	if err != nil {
		fmt.Fprintf(stderr, "[NetMode] 프록시 설정 오류: %v\n", err)
		return 2
	}

	printBanner(stdout, cfg)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	if err := p.ListenAndServe(ctx); err != nil {
		fmt.Fprintf(stderr, "[NetMode] 프록시 오류: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "")
	fmt.Fprintln(stdout, "[NetMode] 종료했습니다.")
	return 0
}

func printBanner(w io.Writer, cfg core.Config) {
	line := strings.Repeat("-", 62)
	fmt.Fprintln(w, strings.Repeat("=", 62))
	fmt.Fprintf(w, " NetMode %s - 모드 선택형 네트워크 유틸리티\n", core.Version)
	fmt.Fprintln(w, strings.Repeat("=", 62))
	fmt.Fprintf(w, "  모드        : %s\n", cfg.Mode.Label())
	fmt.Fprintf(w, "  로컬 프록시 : http://%s\n", cfg.Listen)
	fmt.Fprintf(w, "  DoH 서버    : %s\n", cfg.DoHURL)
	if cfg.Mode == core.ModeSplit {
		fmt.Fprintf(w, "  분할 설정   : %d 세그먼트 (세그먼트 사이 %dms 지연)\n", cfg.SplitSize, cfg.SplitDelay/time.Millisecond)
	}
	fmt.Fprintln(w, line)
	switch cfg.Mode {
	case core.ModeDoH:
		fmt.Fprintln(w, "  모든 도메인을 DoH로 조회한 뒤 확인된 IP로 직접 연결합니다.")
		fmt.Fprintln(w, "  (시스템 DNS를 사용하지 않습니다)")
	case core.ModeSplit:
		fmt.Fprintln(w, "  TLS ClientHello를 지정한 세그먼트 수로 나누어 전송합니다.")
		fmt.Fprintln(w, "  기본 2분할은 SNI 호스트 이름 중간에서 나뉩니다.")
	case core.ModeECH:
		fmt.Fprintln(w, "  연결 전 HTTPS/SVCB 레코드로 ECH 광고 여부를 확인해 표시합니다.")
		fmt.Fprintln(w, "  v0.1은 광고 여부만 확인하고 일반 TLS로 연결합니다.")
	}
	fmt.Fprintln(w, line)
	fmt.Fprintf(w, "[NetMode] 프록시 시작: 브라우저나 앱의 HTTPS 프록시를 http://%s 로 설정하세요.\n", cfg.Listen)
	fmt.Fprintf(w, "[NetMode] 테스트 예: curl -x http://%s https://example.com\n", cfg.Listen)
	fmt.Fprintln(w, "[NetMode] 종료: Ctrl+C")
}

func runCheck(stdout io.Writer, dohURL, domain string) int {
	resolver := core.NewDoHResolver(dohURL)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	fmt.Fprintf(stdout, "[NetMode] DNS/ECH 진단: %s\n", domain)
	fmt.Fprintf(stdout, "  DoH 서버 : %s\n", dohURL)

	failed := false
	ips, err := resolver.LookupIP(ctx, domain)
	if err != nil {
		fmt.Fprintf(stdout, "  A/AAAA   : 조회 실패 - %v\n", err)
		failed = true
	} else {
		var v4, v6 []string
		for _, ip := range ips {
			if ip.To4() != nil {
				v4 = append(v4, ip.String())
			} else {
				v6 = append(v6, ip.String())
			}
		}
		fmt.Fprintf(stdout, "  A        : %s\n", listOrNone(v4))
		fmt.Fprintf(stdout, "  AAAA     : %s\n", listOrNone(v6))
	}

	info, err := core.CheckECH(ctx, resolver, domain)
	if err != nil {
		fmt.Fprintf(stdout, "  HTTPS    : 조회 실패 - %v\n", err)
		fmt.Fprintln(stdout, "  ECH      : 확인 불가 (조회 실패)")
	} else {
		if len(info.HTTPSRecords) == 0 {
			fmt.Fprintln(stdout, "  HTTPS    : 레코드 없음")
		} else {
			for _, rec := range info.HTTPSRecords {
				fmt.Fprintf(stdout, "  HTTPS    : %s\n", rec.Data)
			}
		}
		if info.AdvertisesECH {
			fmt.Fprintf(stdout, "  ECH      : 광고됨 - ech=%s\n", info.ECHConfigList)
			fmt.Fprintln(stdout, "             (v0.1은 광고 여부만 확인하며, 실제 ECH 암호화 핸드셰이크는 하지 않습니다)")
		} else {
			fmt.Fprintln(stdout, "  ECH      : 광고 안 함 - 일반 TLS로 연결됩니다")
		}
	}

	if failed {
		return 1
	}
	return 0
}

func runVPNStatus(stdout io.Writer, cfg core.Config) int {
	tunnel := core.NewVPNTunnel(cfg.VPN)
	status := tunnel.Status()
	line := strings.Repeat("-", 62)

	fmt.Fprintln(stdout, strings.Repeat("=", 62))
	fmt.Fprintf(stdout, " NetMode %s - WireGuard VPN (v0.1 설정/상태 스텁)\n", core.Version)
	fmt.Fprintln(stdout, strings.Repeat("=", 62))
	stateText := "미설정"
	if status.Configured {
		stateText = "설정 확인됨"
	}
	fmt.Fprintf(stdout, "  상태       : %s\n", stateText)
	fmt.Fprintf(stdout, "  엔드포인트 : %s\n", orNone(status.Endpoint))
	fmt.Fprintf(stdout, "  공개키     : %s\n", orNone(status.PublicKey))
	fmt.Fprintf(stdout, "  AllowedIPs : %s\n", listOrNone(cfg.VPN.AllowedIPs))
	fmt.Fprintf(stdout, "  DNS        : %s\n", orNone(cfg.VPN.DNS))
	fmt.Fprintf(stdout, "  MTU        : %d\n", cfg.VPN.MTU)
	fmt.Fprintln(stdout, line)
	fmt.Fprintf(stdout, "  안내       : %s\n", status.Message)
	fmt.Fprintln(stdout, "  참고       : WireGuard 터널 전송(핸드셰이크·암호화)은 v0.2에서 구현됩니다.")
	return 0
}

func listOrNone(items []string) string {
	if len(items) == 0 {
		return "없음"
	}
	return strings.Join(items, ", ")
}

func orNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "미설정"
	}
	return s
}
