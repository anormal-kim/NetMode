package tunnel

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestIPv6UnreachableFastFailAndRecovery simulates the real-device Android
// report: on an IPv4-only Wi-Fi/mobile network apps keep trying IPv6 QUIC
// (UDP 443) and every dial fails with ENETUNREACH, filling "dial err" and the
// last_error line. After the first ENETUNREACH the engine marks IPv6
// unreachable for ipv6UnreachableTTL: further IPv6 TCP/UDP dials fail fast
// without touching the dialer or repeating last_error, AAAA queries get an
// empty NOERROR so clients fall back to IPv4 at once, IPv4 dials are never
// affected, and the suppression clears on TTL expiry, a successful IPv6 dial
// or a network change (ResetAndRace).
func TestIPv6UnreachableFastFailAndRecovery(t *testing.T) {
	ctx := context.Background()
	e := &Engine{}
	unreachableErr := &net.OpError{Op: "dial", Net: "udp", Err: syscall.ENETUNREACH}
	calls := 0
	fake := func(_ context.Context, network, addr string) (net.Conn, error) {
		calls++
		if isIPv6Host(addr) {
			return nil, unreachableErr
		}
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}

	// 1. First IPv6 dial hits ENETUNREACH: recorded once and IPv6 marked.
	if _, err := e.dialProtected(ctx, "udp", "[2001:4860:4840:400::]:443", fake); err == nil {
		t.Fatal("first IPv6 dial should fail")
	}
	if calls != 1 {
		t.Fatalf("dialer calls = %d, want 1", calls)
	}
	if !e.ipv6Suppressed() {
		t.Fatal("IPv6 should be marked unreachable after ENETUNREACH")
	}
	firstErr := e.lastErrorString()
	if !strings.Contains(firstErr, "unreachable") {
		t.Fatalf("last_error = %q, want the first unreachable message", firstErr)
	}

	// 2. Following IPv6 TCP/UDP dials fail fast: no dialer call, no error spam.
	for i := 0; i < 10; i++ {
		network := "udp"
		if i%2 == 0 {
			network = "tcp"
		}
		if _, err := e.dialProtected(ctx, network, "[2001:4860:4840:400::]:443", fake); !errors.Is(err, errIPv6Suppressed) {
			t.Fatalf("suppressed IPv6 dial %d err = %v, want errIPv6Suppressed", i, err)
		}
	}
	if calls != 1 {
		t.Fatalf("dialer calls after 10 suppressed IPv6 dials = %d, want still 1", calls)
	}
	if got := e.lastErrorString(); got != firstErr {
		t.Fatalf("last_error changed during suppression: %q -> %q", firstErr, got)
	}

	// 3. IPv4 dials are completely unaffected while IPv6 is suppressed.
	conn, err := e.dialProtected(ctx, "tcp", "93.184.216.34:443", fake)
	if err != nil || conn == nil {
		t.Fatalf("IPv4 dial while IPv6 suppressed = %v, %v; want success", conn, err)
	}
	_ = conn.Close()
	if calls != 2 {
		t.Fatalf("dialer calls after IPv4 dial = %d, want 2", calls)
	}

	// 4. DNS: AAAA gets an empty NOERROR while suppressed; A is untouched.
	qAAAA := buildDNSQuery(0x1234, "quic.example", 28)
	resp := e.suppressedAAAAResponse(qAAAA)
	if resp == nil {
		t.Fatal("AAAA query should get an empty NOERROR while IPv6 is suppressed")
	}
	if binary.BigEndian.Uint16(resp[0:2]) != 0x1234 {
		t.Fatalf("transaction ID = %#x, want 0x1234", binary.BigEndian.Uint16(resp[0:2]))
	}
	if resp[2]&0x80 == 0 || resp[3]&0x0F != 0 {
		t.Fatalf("header = %#x %#x, want QR=1 rcode NOERROR", resp[2], resp[3])
	}
	if an := binary.BigEndian.Uint16(resp[6:8]); an != 0 {
		t.Fatalf("ANCOUNT = %d, want 0", an)
	}
	if binary.BigEndian.Uint16(resp[4:6]) != 1 {
		t.Fatal("QDCOUNT must stay 1 (question echoed)")
	}
	if len(resp) != len(qAAAA) {
		t.Fatalf("response length = %d, want question-only %d", len(resp), len(qAAAA))
	}
	qA := buildDNSQuery(0x1235, "quic.example", 1)
	if got := e.suppressedAAAAResponse(qA); got != nil {
		t.Fatal("A query must never be suppressed")
	}
	if got := e.suppressedAAAAResponse(qAAAA); got == nil {
		t.Fatal("sanity: AAAA response should be present right now")
	}

	// 5. TTL expiry: suppression ends by itself and dials are attempted again.
	e.ipv6UnreachableUntil.Store(time.Now().Add(-time.Second).UnixNano())
	if e.ipv6Suppressed() {
		t.Fatal("expired suppression must not report IPv6 unreachable")
	}
	if e.suppressedAAAAResponse(qAAAA) != nil {
		t.Fatal("expired suppression must stop answering AAAA with empty NOERROR")
	}
	if _, err := e.dialProtected(ctx, "udp", "[2001:4860:4840:400::]:443", fake); err == nil {
		t.Fatal("expired suppression should try the IPv6 dial again (and fail)")
	}
	if calls != 3 || !e.ipv6Suppressed() {
		t.Fatalf("after TTL expiry calls=%d suppressed=%v, want 3/true", calls, e.ipv6Suppressed())
	}

	// 6. A successful IPv6 dial clears the suppression (real IPv6 network).
	//    The dial is attempted again once the short TTL has expired.
	e.ipv6UnreachableUntil.Store(time.Now().Add(-time.Second).UnixNano())
	working := func(_ context.Context, _, _ string) (net.Conn, error) {
		c1, c2 := net.Pipe()
		_ = c2.Close()
		return c1, nil
	}
	conn, err = e.dialProtected(ctx, "tcp", "[2606:4700:4700::1111]:443", working)
	if err != nil || conn == nil {
		t.Fatalf("working IPv6 dial = %v, %v", conn, err)
	}
	_ = conn.Close()
	if e.ipv6Suppressed() {
		t.Fatal("successful IPv6 dial must clear the suppression")
	}

	// 7. A following IPv6 failure on a working-then-broken network re-arms it,
	//    and the network-change path (ResetAndRace) clears it.
	e.markIPv6Unreachable()
	if !e.ipv6Suppressed() {
		t.Fatal("markIPv6Unreachable should set the deadline")
	}
	e.clearIPv6Suppression()
	if e.ipv6Suppressed() {
		t.Fatal("clearIPv6Suppression must lift the deadline")
	}

	// 8. Classification helpers.
	if !isNetworkUnreachable(errors.New("dial udp [2001:db8::1]:443: connect: network is unreachable")) {
		t.Fatal("string ENETUNREACH message must be recognized")
	}
	if !isNetworkUnreachable(unreachableErr) {
		t.Fatal("syscall.ENETUNREACH must be recognized through error wrapping")
	}
	if isNetworkUnreachable(errors.New("dial tcp: connection refused")) {
		t.Fatal("connection refused must not be treated as IPv6 unreachable")
	}
	if !isIPv6Host("[2001:4860:4840:400::]:443") || !isIPv6Host("2001:4860:4840:400::") {
		t.Fatal("IPv6 literal detection failed")
	}
	if isIPv6Host("8.8.8.8:443") || isIPv6Host("example.com:443") {
		t.Fatal("IPv4 or hostname must not be treated as IPv6 literal")
	}
}
