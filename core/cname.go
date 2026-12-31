package core

import (
	"encoding/binary"
)

// TypeCNAME is the DNS CNAME record type (RFC 1035).
const TypeCNAME = 5

// CNAMEsFromRecords returns the lower-cased CNAME targets contained in a
// JSON DoH answer, in answer order. Trailing dots and surrounding whitespace
// are removed.
func CNAMEsFromRecords(records []DNSRecord) []string {
	var out []string
	for _, rec := range records {
		if rec.Type != TypeCNAME {
			continue
		}
		target := normalizeBlockHost(rec.Data)
		if target != "" {
			out = append(out, target)
		}
	}
	return out
}

// ExtractCNAMEsFromWire returns the lower-cased CNAME targets in the answer
// section of a raw DNS wire response, in answer order. Malformed or truncated
// messages simply yield no (or fewer) targets and never panic.
func ExtractCNAMEsFromWire(msg []byte) []string {
	if len(msg) < 12 {
		return nil
	}
	qd := int(binary.BigEndian.Uint16(msg[4:6]))
	an := int(binary.BigEndian.Uint16(msg[6:8]))
	pos := 12
	for i := 0; i < qd; i++ {
		_, next, ok := parseDNSName(msg, pos)
		if !ok || next+4 > len(msg) {
			return nil
		}
		pos = next + 4
	}
	var out []string
	for i := 0; i < an; i++ {
		if pos >= len(msg) {
			break
		}
		_, next, ok := parseDNSName(msg, pos)
		if !ok || next+10 > len(msg) {
			break
		}
		rtype := binary.BigEndian.Uint16(msg[next : next+2])
		rdlen := int(binary.BigEndian.Uint16(msg[next+8 : next+10]))
		rdata := next + 10
		if rdata+rdlen > len(msg) {
			break
		}
		if rtype == TypeCNAME {
			if target, _, ok := parseDNSName(msg, rdata); ok {
				if t := normalizeBlockHost(target); t != "" {
					out = append(out, t)
				}
			}
		}
		pos = rdata + rdlen
	}
	return out
}

// cnameInspectResult describes the outcome of a deep CNAME cloaking check.
type cnameInspectResult struct {
	blocked bool
	target  string
}

// inspectCNAMEBlocking runs the deep CNAME cloaking inspection for host
// against the resolver's blocker and, when the answer is blocked, records the
// match in the blocked log (the AdBlocker does the counting and logging).
func (r *DoHResolver) inspectCNAMEBlocking(host string, targets []string) cnameInspectResult {
	b := r.AdBlocker()
	if b == nil || !b.Enabled() {
		return cnameInspectResult{}
	}
	for _, target := range targets {
		if target == "" {
			continue
		}
		if b.ShouldBlockCNAME(host, target) {
			return cnameInspectResult{blocked: true, target: target}
		}
	}
	return cnameInspectResult{}
}

// clearCaches drops every cached DNS answer (JSON and wire) so a live
// blocklist/category/allowlist change applies to names that were already
// cached.
func (r *DoHResolver) ClearCaches() {
	if r == nil {
		return
	}
	r.dnsCache().clear()
	r.dnsWireCache().clear()
}

// isListedDomain reports whether host matches the active blocker (enabled,
// not allowlisted, in an enabled category or My Blocklist) without counting.
func (r *DoHResolver) isListedDomain(host string) bool {
	b := r.AdBlocker()
	return b != nil && b.Match(host)
}
