package core

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

// newLatencyDoHServer serves A/AAAA answers after a fixed simulated RTT so
// benchmarks see the same timing as a real DoH endpoint.
func newLatencyDoHServer(rtt time.Duration) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		query, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
		key, _, ok := parseDNSQuestion(query)
		if !ok {
			http.Error(w, "bad question", http.StatusBadRequest)
			return
		}
		time.Sleep(rtt)
		answer := []DNSRecord{}
		switch int(key.qtype) {
		case TypeA:
			answer = []DNSRecord{{Name: key.host, Type: TypeA, TTL: 60, Data: "203.0.113.10"}}
		case TypeAAAA:
			answer = []DNSRecord{{Name: key.host, Type: TypeAAAA, TTL: 60, Data: "2001:db8::1"}}
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(dnsWireResponse(query, 0, answer))
	}))
}

// BenchmarkLookupCold measures a full A + AAAA lookup on a fresh resolver
// (empty DNS cache) against a DoH server with 30 ms simulated RTT.
func BenchmarkLookupCold(b *testing.B) {
	srv := newLatencyDoHServer(30 * time.Millisecond)
	defer srv.Close()
	endpoint := srv.URL + "/dns-query"
	ctx := context.Background()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		r := NewDoHResolver(endpoint)
		ips, err := r.LookupIP(ctx, fmt.Sprintf("host%d.example.test", i%50))
		if err != nil {
			b.Fatalf("LookupIP: %v", err)
		}
		if len(ips) != 2 {
			b.Fatalf("got %d IPs, want 2", len(ips))
		}
	}
}

// BenchmarkLookupWarm measures repeat lookups of the same host on one
// resolver, where the in-memory DNS cache can serve the answer.
func BenchmarkLookupWarm(b *testing.B) {
	srv := newLatencyDoHServer(30 * time.Millisecond)
	defer srv.Close()
	r := NewDoHResolver(srv.URL + "/dns-query")
	ctx := context.Background()
	if _, err := r.LookupIP(ctx, "warm.example.test"); err != nil {
		b.Fatalf("prime LookupIP: %v", err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ips, err := r.LookupIP(ctx, "warm.example.test")
		if err != nil {
			b.Fatalf("LookupIP: %v", err)
		}
		if len(ips) != 2 {
			b.Fatalf("got %d IPs, want 2", len(ips))
		}
	}
}

// BenchmarkSNISplitHello measures the pure CPU cost of splitting a TLS
// ClientHello inside the SNI host name.
func BenchmarkSNISplitHello(b *testing.B) {
	hello := buildTestClientHello("www.example.com")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		chunks := SplitHello(hello, 2)
		if len(chunks) != 2 {
			b.Fatal("expected 2 chunks")
		}
	}
}

// buildTestClientHello returns a minimal valid TLS 1.2 ClientHello record
// carrying an SNI extension for host.
func buildTestClientHello(host string) []byte {
	sniName := make([]byte, 0, 3+len(host))
	sniName = append(sniName, 0x00) // host_name
	sniName = append(sniName, byte(len(host)>>8), byte(len(host)))
	sniName = append(sniName, host...)
	sniData := make([]byte, 0, 2+len(sniName))
	sniData = append(sniData, byte(len(sniName)>>8), byte(len(sniName)))
	sniData = append(sniData, sniName...)

	ext := make([]byte, 0, 4+len(sniData))
	ext = append(ext, 0x00, 0x00) // server_name
	ext = append(ext, byte(len(sniData)>>8), byte(len(sniData)))
	ext = append(ext, sniData...)

	body := make([]byte, 0, 64+len(ext))
	body = append(body, 0x03, 0x03)                        // legacy_version
	body = append(body, make([]byte, 32)...)               // random
	body = append(body, 0x00)                              // session_id length
	body = append(body, 0x00, 0x02, 0x13, 0x01)            // cipher_suites
	body = append(body, 0x01, 0x00)                        // compression_methods
	body = append(body, byte(len(ext)>>8), byte(len(ext))) // extensions length
	body = append(body, ext...)

	handshake := make([]byte, 0, 4+len(body))
	handshake = append(handshake, 0x01, byte(len(body)>>16), byte(len(body)>>8), byte(len(body)))
	handshake = append(handshake, body...)

	record := make([]byte, 0, 5+len(handshake))
	record = append(record, 0x16, 0x03, 0x01, byte(len(handshake)>>8), byte(len(handshake)))
	record = append(record, handshake...)
	return record
}

// sinkConn discards everything written to it so split timing measures the
// segment writes and the configured inter-segment delay only.
type sinkConn struct {
	net.Conn
	writes int
}

func (c *sinkConn) Write(p []byte) (int, error) {
	c.writes++
	return len(p), nil
}

// BenchmarkSplitConnDefaultDelay measures the per-connection ClientHello
// split including the default inter-segment delay.
func BenchmarkSplitConnDefaultDelay(b *testing.B) {
	hello := buildTestClientHello("www.example.com")
	opts := SplitOptions{Segments: DefaultSplitSize, Delay: DefaultSplitDelay}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		sc := NewSplitConn(&sinkConn{}, opts)
		if _, err := sc.Write(hello); err != nil {
			b.Fatalf("Write: %v", err)
		}
	}
}

// BenchmarkBulkRelay pushes 8 MiB through the CONNECT proxy to a loopback
// echo server and reads it back, reporting throughput in MB/s.
func BenchmarkBulkRelay(b *testing.B) {
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatalf("listen echo: %v", err)
	}
	defer echoLn.Close()
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				_, _ = io.Copy(conn, conn)
				_ = conn.Close()
			}(c)
		}
	}()

	cfg := DefaultConfig()
	cfg.Mode = ModeDoH
	cfg.DoHURL = "http://127.0.0.1:1/dns-query"
	cfg.AutoDNS = false
	proxy, err := NewProxy(cfg, nil)
	if err != nil {
		b.Fatalf("NewProxy: %v", err)
	}
	proxyLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		b.Fatalf("listen proxy: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = proxy.Serve(ctx, proxyLn) }()
	defer proxyLn.Close()

	const total = 8 << 20 // 8 MiB each way
	payload := make([]byte, 64<<10)
	for i := range payload {
		payload[i] = byte(i)
	}

	b.SetBytes(2 * total)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		conn, err := net.Dial("tcp", proxyLn.Addr().String())
		if err != nil {
			b.Fatalf("dial proxy: %v", err)
		}
		// CONNECT to a literal IP so no DoH lookup is needed.
		fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", echoLn.Addr().String(), echoLn.Addr().String())
		br := bufio.NewReader(conn)
		resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
		if err != nil {
			b.Fatalf("read CONNECT response: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			b.Fatalf("CONNECT status = %d", resp.StatusCode)
		}

		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			remaining := total
			for remaining > 0 {
				n := len(payload)
				if n > remaining {
					n = remaining
				}
				if _, err := conn.Write(payload[:n]); err != nil {
					return
				}
				remaining -= n
			}
		}()

		buf := make([]byte, 64<<10)
		remaining := total
		for remaining > 0 {
			if len(buf) > remaining {
				buf = buf[:remaining]
			}
			n, err := io.ReadFull(br, buf)
			if err != nil {
				b.Fatalf("read echo: %v", err)
			}
			remaining -= n
		}
		wg.Wait()
		_ = conn.Close()
	}
}
