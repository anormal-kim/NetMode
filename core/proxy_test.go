package core

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// startTestProxy launches a Proxy on an ephemeral loopback listener.
func startTestProxy(t *testing.T, cfg Config, logs *syncBuffer) string {
	t.Helper()
	return startTestProxyWith(t, cfg, logs, nil)
}

// startTestProxyWith launches a Proxy and lets the caller adjust it (for
// example setting allowLoopback for a plain-HTTP origin on 127.0.0.1).
func startTestProxyWith(t *testing.T, cfg Config, logs *syncBuffer, configure func(*Proxy)) string {
	t.Helper()
	if logs == nil {
		logs = &syncBuffer{}
	}
	p, err := NewProxy(cfg, log.New(logs, "", 0))
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	if configure != nil {
		configure(p)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Serve(ctx, ln) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("Serve returned error: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("proxy did not shut down within 5s")
		}
	})
	return "http://" + ln.Addr().String()
}

func TestProxyModesEndToEnd(t *testing.T) {
	origin := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, "hello from origin")
	}))
	defer origin.Close()
	originURL, err := url.Parse(origin.URL)
	if err != nil {
		t.Fatalf("parse origin URL: %v", err)
	}
	_, originPort, err := net.SplitHostPort(originURL.Host)
	if err != nil {
		t.Fatalf("split origin host: %v", err)
	}

	fakeDoH := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		if name != "netmode.test" {
			return 3, nil
		}
		switch qtype {
		case TypeA:
			return 0, []DNSRecord{{Name: name, Type: TypeA, TTL: 60, Data: "127.0.0.1"}}
		case TypeAAAA:
			return 0, nil
		case TypeHTTPS:
			return 0, []DNSRecord{{Name: name, Type: TypeHTTPS, TTL: 60, Data: `1 . alpn=h2 ech="AEn+NETMODETESTCONFIG"`}}
		}
		return 0, nil
	})

	for _, mode := range []Mode{ModeDoH, ModeSplit, ModeECH} {
		t.Run(string(mode), func(t *testing.T) {
			logs := &syncBuffer{}
			cfg := DefaultConfig()
			cfg.Mode = mode
			cfg.DoHURL = fakeDoH.URL + "/dns-query"
			cfg.AutoDNS = false
			cfg.SplitSize = 2
			cfg.SplitDelay = 0

			proxyAddr := startTestProxy(t, cfg, logs)
			proxyURL, err := url.Parse(proxyAddr)
			if err != nil {
				t.Fatalf("parse proxy URL: %v", err)
			}

			client := &http.Client{
				Timeout: 8 * time.Second,
				Transport: &http.Transport{
					Proxy:             http.ProxyURL(proxyURL),
					TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
					DisableKeepAlives: true,
				},
			}
			resp, err := client.Get("https://netmode.test:" + originPort + "/hello")
			if err != nil {
				t.Fatalf("GET through %s proxy: %v\nproxy logs:\n%s", mode, err, logs.String())
			}
			body, readErr := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if readErr != nil {
				t.Fatalf("read body: %v", readErr)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("status = %d, want 200", resp.StatusCode)
			}
			if string(body) != "hello from origin" {
				t.Errorf("body = %q, want %q", body, "hello from origin")
			}
			logText := logs.String()
			if !strings.Contains(logText, "CONNECT netmode.test:"+originPort) {
				t.Errorf("proxy log missing CONNECT line:\n%s", logText)
			}
			if mode == ModeECH && !strings.Contains(logText, "ECH advertised") {
				t.Errorf("ech mode log missing ECH advertisement report:\n%s", logText)
			}
		})
	}
}

// newPlainProxyClient returns an HTTP client that sends plain http://
// requests through proxyAddr without bypassing loopback.
func newPlainProxyClient(t *testing.T, proxyAddr string) *http.Client {
	t.Helper()
	proxyURL, err := url.Parse(proxyAddr)
	if err != nil {
		t.Fatalf("parse proxy URL: %v", err)
	}
	return &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			Proxy:             http.ProxyURL(proxyURL),
			DisableKeepAlives: true,
		},
	}
}

func TestProxyPlainHTTPGetAndPostForwardsRequest(t *testing.T) {
	type seen struct {
		method, path, query, host, body string
		proxyAuth, hopHeader, proxyConn bool
	}
	var got seen
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = seen{
			method:    r.Method,
			path:      r.URL.Path,
			query:     r.URL.RawQuery,
			host:      r.Host,
			body:      string(body),
			proxyAuth: r.Header.Get("Proxy-Authorization") != "",
			hopHeader: r.Header.Get("X-Hop-Secret") != "",
			proxyConn: r.Header.Get("Proxy-Connection") != "",
		}
		w.Header().Set("X-Origin", "reached")
		w.Header().Set("Connection", "X-Resp-Hop")
		w.Header().Set("X-Resp-Hop", "should-not-reach-client")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, "created:"+string(body))
			return
		}
		_, _ = io.WriteString(w, "hello from plain origin")
	}))
	defer origin.Close()

	cfg := DefaultConfig()
	cfg.Mode = ModeDoH
	cfg.AdBlock = false
	cfg.AutoDNS = false
	cfg.DoHURL = "https://dns.invalid/dns-query"
	proxyAddr := startTestProxyWith(t, cfg, nil, func(p *Proxy) { p.allowLoopback = true })
	client := newPlainProxyClient(t, proxyAddr)

	// GET http:// through the proxy.
	resp, err := client.Get(origin.URL + "/hello/path?x=1&y=two")
	if err != nil {
		t.Fatalf("plain GET through proxy: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET status = %d, want 200 (body %q)", resp.StatusCode, body)
	}
	if string(body) != "hello from plain origin" {
		t.Errorf("GET body = %q", body)
	}
	if resp.Header.Get("X-Origin") != "reached" || resp.Header.Get("X-Resp-Hop") != "" {
		t.Errorf("response headers leaked hop-by-hop: %v", resp.Header)
	}
	if got.method != http.MethodGet || got.path != "/hello/path" || got.query != "x=1&y=two" {
		t.Errorf("origin saw %+v, want GET /hello/path?x=1&y=two", got)
	}
	if got.host == "" {
		t.Error("origin saw an empty Host header")
	}

	// POST with a body, a proxy credential and hop-by-hop headers: the body
	// must arrive intact and the proxy-only headers must be stripped.
	req, err := http.NewRequest(http.MethodPost, origin.URL+"/submit", strings.NewReader("payload=1"))
	if err != nil {
		t.Fatalf("new POST: %v", err)
	}
	req.Header.Set("Proxy-Authorization", "Basic dXNlcjpwYXNz")
	req.Header.Set("Proxy-Connection", "keep-alive")
	req.Header.Set("Connection", "X-Hop-Secret")
	req.Header.Set("X-Hop-Secret", "leak")
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("plain POST through proxy: %v", err)
	}
	body, _ = io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || string(body) != "created:payload=1" {
		t.Fatalf("POST status = %d body = %q, want 201 created:payload=1", resp.StatusCode, body)
	}
	if got.method != http.MethodPost || got.path != "/submit" || got.body != "payload=1" {
		t.Errorf("origin saw %+v, want POST /submit body payload=1", got)
	}
	if got.proxyAuth || got.hopHeader || got.proxyConn {
		t.Errorf("proxy/hop-by-hop headers reached the origin: %+v", got)
	}
}

func TestProxyPlainHTTPBlocksAdsBeforeDial(t *testing.T) {
	var blockedQueried atomic.Bool
	fakeDoH := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		if name == "doubleclick.net" {
			blockedQueried.Store(true)
		}
		if name == "example.com" && qtype == TypeA {
			return 0, []DNSRecord{{Name: name, Type: TypeA, TTL: 60, Data: "192.0.2.1"}}
		}
		return 3, nil
	})
	cfg := DefaultConfig()
	cfg.Mode = ModeDoH
	cfg.AdBlock = true
	cfg.AutoDNS = false
	cfg.DoHURL = fakeDoH.URL + "/dns-query"
	proxyAddr := startTestProxy(t, cfg, nil)
	client := newPlainProxyClient(t, proxyAddr)

	resp, err := client.Get("http://doubleclick.net/pagead/ad.js")
	if err != nil {
		t.Fatalf("plain GET to blocked host: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("blocked status = %d, want 403", resp.StatusCode)
	}
	if !strings.Contains(string(body), "Blocked by NetMode") {
		t.Errorf("blocked body = %q", body)
	}
	if blockedQueried.Load() {
		t.Error("the blocked plain HTTP host was sent to DoH; it must be blocked before any DNS query")
	}
}

func TestProxyPlainHTTPRejectsLoopbackToAvoidProxyLoop(t *testing.T) {
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("a loopback plain HTTP target must never be contacted")
		_, _ = io.WriteString(w, "should not happen")
	}))
	defer origin.Close()
	originURL, _ := url.Parse(origin.URL)

	cfg := DefaultConfig()
	cfg.Mode = ModeDoH
	cfg.AdBlock = false
	cfg.AutoDNS = false
	cfg.DoHURL = "https://dns.invalid/dns-query"
	proxyAddr := startTestProxy(t, cfg, nil)
	proxyURL, _ := url.Parse(proxyAddr)
	client := newPlainProxyClient(t, proxyAddr)

	targets := []string{
		"http://127.0.0.1:" + originURL.Port() + "/",
		"http://localhost:" + originURL.Port() + "/",
		"http://[::1]:" + originURL.Port() + "/",
		"http://0.0.0.0:" + originURL.Port() + "/",
		"http://127.0.0.1:" + proxyURL.Port() + "/", // would loop into the proxy itself
		"http://localhost:" + proxyURL.Port() + "/api/status",
	}
	for _, target := range targets {
		resp, err := client.Get(target)
		if err != nil {
			t.Fatalf("GET %s: %v", target, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET %s status = %d, want 403 (body %q)", target, resp.StatusCode, body)
		}
		if !strings.Contains(string(body), "loopback") {
			t.Errorf("GET %s body = %q, want loopback explanation", target, body)
		}
	}
}

func TestProxyPlainHTTPOriginFormAndUnsupportedScheme(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Mode = ModeDoH
	cfg.AdBlock = false
	cfg.AutoDNS = false
	cfg.DoHURL = "https://dns.invalid/dns-query"
	proxyAddr := startTestProxy(t, cfg, nil)

	// Opening the proxy address directly sends an origin-form request, which
	// is not a proxy request.
	resp, err := http.Get(proxyAddr + "/status")
	if err != nil {
		t.Fatalf("direct GET: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("origin-form status = %d, want 400 (body %q)", resp.StatusCode, body)
	}

	if _, err := http.NewRequest(http.MethodGet, "http://example.test/", nil); err != nil {
		t.Fatalf("new request: %v", err)
	}
	if got := errLoopbackTarget.Error(); !strings.Contains(got, "loopback") {
		t.Errorf("errLoopbackTarget text = %q", got)
	}
	for _, host := range []string{"localhost", "sub.localhost", "127.0.0.1", "[::1]", "0.0.0.0", "::"} {
		if !isLoopbackHostName(host) {
			t.Errorf("isLoopbackHostName(%q) = false, want true", host)
		}
	}
	for _, host := range []string{"example.com", "8.8.8.8", "2001:db8::1"} {
		if isLoopbackHostName(host) {
			t.Errorf("isLoopbackHostName(%q) = true, want false", host)
		}
	}
}

func TestProxyPlainHTTPUnknownHostReturnsBadGateway(t *testing.T) {
	fakeDoH := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		return 3, nil // NXDOMAIN
	})
	logs := &syncBuffer{}
	cfg := DefaultConfig()
	cfg.Mode = ModeDoH
	cfg.AdBlock = false
	cfg.AutoDNS = false
	cfg.DoHURL = fakeDoH.URL + "/dns-query"
	proxyAddr := startTestProxy(t, cfg, logs)
	client := newPlainProxyClient(t, proxyAddr)

	resp, err := client.Get("http://missing.test/")
	if err != nil {
		t.Fatalf("GET unresolvable plain HTTP host: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadGateway {
		t.Errorf("status = %d, want 502 (body %q)", resp.StatusCode, body)
	}
	if !strings.Contains(logs.String(), "GET missing.test:80 failed") {
		t.Errorf("proxy log missing plain HTTP failure:\n%s", logs.String())
	}
}

func TestProxyPlainHTTPUpgradeRejected(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Mode = ModeDoH
	cfg.AdBlock = false
	cfg.AutoDNS = false
	cfg.DoHURL = "https://dns.invalid/dns-query"
	proxyAddr := startTestProxyWith(t, cfg, nil, func(p *Proxy) { p.allowLoopback = true })
	client := newPlainProxyClient(t, proxyAddr)

	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:1/ws", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("GET Upgrade through proxy: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotImplemented {
		t.Errorf("Upgrade status = %d, want 501", resp.StatusCode)
	}
}

func TestProxyUnknownDomainReturnsBadGateway(t *testing.T) {
	fakeDoH := newFakeDoHServer(t, func(name string, qtype int) (int, []DNSRecord) {
		return 3, nil // NXDOMAIN
	})
	logs := &syncBuffer{}
	cfg := DefaultConfig()
	cfg.Mode = ModeDoH
	cfg.DoHURL = fakeDoH.URL + "/dns-query"
	cfg.AutoDNS = false

	proxyAddr := startTestProxy(t, cfg, logs)
	proxyURL, _ := url.Parse(proxyAddr)
	client := &http.Client{
		Timeout: 8 * time.Second,
		Transport: &http.Transport{
			Proxy:             http.ProxyURL(proxyURL),
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true},
			DisableKeepAlives: true,
		},
	}
	resp, err := client.Get("https://missing.test:443/")
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("expected an error for an unresolvable domain")
	}
	if !strings.Contains(logs.String(), "connection failed") {
		t.Errorf("proxy log missing connection failure:\n%s", logs.String())
	}
}

func TestNewProxyRejectsInvalidConfig(t *testing.T) {
	cfg := DefaultConfig()
	cfg.SplitSize = 1
	if _, err := NewProxy(cfg, nil); err == nil {
		t.Fatal("expected NewProxy to reject split size 1")
	}

	cfg = DefaultConfig()
	cfg.Mode = ModeSplit
	cfg.SplitSize = 4
	cfg.DoHURL = "https://dns.example/dns-query"
	p, err := NewProxy(cfg, nil)
	if err != nil {
		t.Fatalf("NewProxy: %v", err)
	}
	if p.Config().SplitSize != 4 {
		t.Errorf("proxy config split size = %d, want 4", p.Config().SplitSize)
	}
}
