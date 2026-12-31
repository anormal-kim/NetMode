package tunnel

import (
	"encoding/binary"
	"net/netip"
	"testing"

	"github.com/anormal-kim/NetMode/core"
	"gvisor.dev/gvisor/pkg/tcpip"
)

func TestTunnelBlocksAdDomainDNS(t *testing.T) {
	blocker := core.NewAdBlocker(true)
	e := &Engine{blocker: blocker}

	q := buildDNSQuery(0x4321, "ads.00px.com.br", 1)
	resp, blocked := e.blockedDNSResponse(q)
	if !blocked || len(resp) < 12 {
		t.Fatalf("blockedDNSResponse(blocked domain) = %x, %v; want synthetic response", resp, blocked)
	}
	if binary.BigEndian.Uint16(resp[0:2]) != 0x4321 {
		t.Errorf("transaction ID = %#x, want 0x4321", binary.BigEndian.Uint16(resp[0:2]))
	}
	if binary.BigEndian.Uint16(resp[6:8]) != 1 {
		t.Errorf("ANCOUNT = %d, want 1", binary.BigEndian.Uint16(resp[6:8]))
	}
	if blocker.BlockedCount() != 1 {
		t.Errorf("blocked count = %d, want 1", blocker.BlockedCount())
	}

	// A safe domain passes through untouched.
	qSafe := buildDNSQuery(0x1111, "example.com", 1)
	if resp, blocked := e.blockedDNSResponse(qSafe); blocked || resp != nil {
		t.Fatalf("safe domain was blocked: %x", resp)
	}

	// With blocking off, blocked domains pass through.
	blocker.SetEnabled(false)
	if resp, blocked := e.blockedDNSResponse(q); blocked || resp != nil {
		t.Fatalf("disabled blocker still blocked: %x", resp)
	}
}

func TestTunnelAdBlockDefaultOn(t *testing.T) {
	cfg := DefaultConfig()
	if !cfg.AdBlockEnabled() {
		t.Fatal("DefaultConfig must enable ad blocking")
	}
	var zero Config
	zero.Normalize()
	if !zero.AdBlockEnabled() {
		t.Fatal("Normalize must default nil AdBlock to on")
	}
	off := false
	zero.AdBlock = &off
	if zero.AdBlockEnabled() {
		t.Fatal("explicit AdBlock=false must disable blocking")
	}
}

func TestIsUnspecifiedAddr(t *testing.T) {
	if !isUnspecifiedAddr(tcpip.AddrFrom4([4]byte{})) {
		t.Error("0.0.0.0 should be unspecified")
	}
	if !isUnspecifiedAddr(tcpip.AddrFrom16([16]byte{})) {
		t.Error(":: should be unspecified")
	}
	if isUnspecifiedAddr(tcpip.AddrFrom4(netip.MustParseAddr("10.0.0.2").As4())) {
		t.Error("10.0.0.2 must not be unspecified")
	}
}
