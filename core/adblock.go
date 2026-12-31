package core

import (
	"bufio"
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/binary"
	"net"
	"net/url"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
)

// Built-in ad and tracker blocking.
//
// The domain list is a deduplicated snapshot of the ShadowWhisperer BlockLists
// Ads, Tracking, Malware and Scam lists (Unlicense / public domain,
// https://github.com/ShadowWhisperer/BlockLists). It is gzip-embedded so
// blocking works offline from the very first launch with no network delay.
// The matcher is NetMode's own MIT-licensed Go code with zero external
// dependencies: an exact map plus a parent-domain walk.

//go:embed data/blocklist.txt.gz
var embeddedBlocklistGZ []byte

// Ad blocking constants.
const (
	// AdBlockProbeDomain is a well-known advertising domain that the embedded
	// blocklist covers. The protection self-check probes it locally.
	AdBlockProbeDomain = "doubleclick.net"
	// AdBlockTTL is the TTL in seconds returned for blocked A/AAAA answers.
	AdBlockTTL = 60
	// AdBlockSinkIPv4 and AdBlockSinkIPv6 are the sinkhole addresses returned
	// for blocked A and AAAA queries.
	AdBlockSinkIPv4 = "0.0.0.0"
	AdBlockSinkIPv6 = "::"
)

var (
	blocklistOnce   sync.Once
	blocklistDomain map[string]struct{}
	blocklistErr    error
)

// loadBlocklist parses the embedded gzip blocklist once and shares the
// read-only domain set across every AdBlocker instance.
func loadBlocklist() (map[string]struct{}, error) {
	blocklistOnce.Do(func() {
		zr, err := gzip.NewReader(bytes.NewReader(embeddedBlocklistGZ))
		if err != nil {
			blocklistErr = err
			return
		}
		defer zr.Close()
		domains := make(map[string]struct{}, 200000)
		sc := bufio.NewScanner(zr)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			line := strings.ToLower(strings.TrimSpace(sc.Text()))
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			domains[line] = struct{}{}
		}
		if err := sc.Err(); err != nil {
			blocklistErr = err
			return
		}
		blocklistDomain = domains
	})
	return blocklistDomain, blocklistErr
}

// WarmBlocklist loads the embedded blocklist in the background. Callers use
// it right after construction so the first blocked lookup does not pay the
// decompression and parse cost. It never blocks.
func WarmBlocklist() {
	go func() {
		_, _ = loadBlocklist()
	}()
}

// BlocklistSize returns the number of domains in the loaded blocklist, or 0
// when the list could not be loaded.
func BlocklistSize() int {
	domains, err := loadBlocklist()
	if err != nil {
		return 0
	}
	return len(domains)
}

// BlocklistMatch reports whether host (or one of its parent domains) is in
// the embedded blocklist. It performs no network access, ignores any engine's
// on/off switch and does not touch a counter, so it is safe for a local
// self-check.
func BlocklistMatch(host string) bool {
	domains, err := loadBlocklist()
	if err != nil || len(domains) == 0 {
		return false
	}
	h := normalizeBlockHost(host)
	if h == "" || len(h) > 253 || net.ParseIP(h) != nil {
		return false
	}
	for {
		if _, ok := domains[h]; ok {
			return true
		}
		dot := strings.IndexByte(h, '.')
		if dot < 0 {
			return false
		}
		h = h[dot+1:]
		if !strings.Contains(h, ".") {
			return false
		}
	}
}

// ProbeBlocklist reports whether the embedded blocklist covers the given ad
// domain. It is a pure local lookup (no network traffic) used by the CLI's
// --adblock-probe self-check.
func ProbeBlocklist(host string) bool { return BlocklistMatch(host) }

// AdBlocker is a thread-safe domain matcher with an atomic on/off switch, a
// blocked counter and a user-managed allowlist (ad-block exceptions). Each
// engine instance owns one so counters are per connection session; the domain
// set itself is shared read-only.
type AdBlocker struct {
	enabled  atomic.Bool
	count    atomic.Uint64
	allowHit atomic.Uint64

	// allowlist holds normalized exception domains. A host matches when it is
	// equal to an entry or a subdomain of one, so allowing example.com also
	// allows sub.example.com.
	allowMu sync.RWMutex
	allow   map[string]struct{}

	// stats, when set, receives live in-memory counters for the mini graph.
	stats atomic.Pointer[LiveStats]
}

// NewAdBlocker returns an ad blocker with the embedded ShadowWhisperer list
// and the given initial enabled state.
func NewAdBlocker(enabled bool) *AdBlocker {
	b := &AdBlocker{}
	b.enabled.Store(enabled)
	return b
}

// SetStats attaches an in-memory statistics collector that receives blocked
// and allowlist-bypassed counts. A nil collector detaches it.
func (b *AdBlocker) SetStats(s *LiveStats) {
	if b == nil {
		return
	}
	b.stats.Store(s)
}

// NormalizeAllowDomain turns a user-entered exception (for example
// "https://Ads.Example.com/path", "*.example.com" or "example.com:443") into
// its canonical host form ("example.com"). It returns "" when raw is not a
// usable domain name.
func NormalizeAllowDomain(raw string) string {
	s := strings.TrimSpace(strings.ToLower(raw))
	if s == "" {
		return ""
	}
	if strings.Contains(s, "://") {
		if u, err := url.Parse(s); err == nil && u.Hostname() != "" {
			s = u.Hostname()
		} else {
			return ""
		}
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndexByte(s, ':'); i >= 0 && !strings.Contains(s[:i], ":") {
		// Drop a single trailing :port, keeping bare IPv6 literals rejected below.
		if isAllDigits(s[i+1:]) {
			s = s[:i]
		}
	}
	s = strings.TrimPrefix(s, "*.")
	s = strings.TrimPrefix(s, ".")
	s = strings.Trim(s, "[]")
	s = strings.TrimRight(s, ".")
	if s == "" || len(s) > 253 {
		return ""
	}
	if net.ParseIP(s) != nil {
		return ""
	}
	if strings.Contains(s, "..") {
		return ""
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return ""
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 {
			return ""
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' && c != '_' {
				return ""
			}
		}
	}
	return s
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// ParseAllowlistCSV splits a comma or whitespace separated list of domains
// into normalized, de-duplicated exception entries (sorted). Invalid entries
// are skipped.
func ParseAllowlistCSV(raw string) []string {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ';' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	return normalizeAllowlist(fields)
}

// normalizeAllowlist normalizes entries, drops invalid ones and removes any
// entry already covered by a shorter parent entry.
func normalizeAllowlist(domains []string) []string {
	set := make(map[string]struct{}, len(domains))
	for _, d := range domains {
		if n := NormalizeAllowDomain(d); n != "" {
			set[n] = struct{}{}
		}
	}
	out := make([]string, 0, len(set))
	for d := range set {
		covered := false
		for h := parentDomain(d); h != ""; h = parentDomain(h) {
			if _, ok := set[h]; ok {
				covered = true
				break
			}
		}
		if !covered {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// parentDomain returns the next parent of a normalized host, or "" when the
// host has only one label.
func parentDomain(h string) string {
	dot := strings.IndexByte(h, '.')
	if dot < 0 || dot+1 >= len(h) || !strings.Contains(h[dot+1:], ".") {
		return ""
	}
	return h[dot+1:]
}

// SetAllowlist replaces the user's ad-block exceptions with the normalized
// form of domains. A subdomain of an allowed domain is always allowed too.
func (b *AdBlocker) SetAllowlist(domains []string) {
	if b == nil {
		return
	}
	normalized := normalizeAllowlist(domains)
	next := make(map[string]struct{}, len(normalized))
	for _, d := range normalized {
		next[d] = struct{}{}
	}
	b.allowMu.Lock()
	b.allow = next
	b.allowMu.Unlock()
}

// Allowlist returns the current ad-block exceptions (normalized, sorted).
func (b *AdBlocker) Allowlist() []string {
	if b == nil {
		return []string{}
	}
	b.allowMu.RLock()
	out := make([]string, 0, len(b.allow))
	for d := range b.allow {
		out = append(out, d)
	}
	b.allowMu.RUnlock()
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// AddAllow adds one exception domain. It returns true when the allowlist
// changed (the domain was valid and not already covered).
func (b *AdBlocker) AddAllow(domain string) bool {
	if b == nil {
		return false
	}
	n := NormalizeAllowDomain(domain)
	if n == "" {
		return false
	}
	b.allowMu.Lock()
	defer b.allowMu.Unlock()
	if b.allow == nil {
		b.allow = make(map[string]struct{})
	}
	if b.allowListedLocked(n) {
		return false
	}
	// Drop entries that the new, shorter parent entry now covers.
	for existing := range b.allow {
		if parentCovers(n, existing) {
			delete(b.allow, existing)
		}
	}
	b.allow[n] = struct{}{}
	return true
}

// RemoveAllow removes one exception domain. It returns true when an entry was
// actually removed.
func (b *AdBlocker) RemoveAllow(domain string) bool {
	if b == nil {
		return false
	}
	n := NormalizeAllowDomain(domain)
	if n == "" {
		return false
	}
	b.allowMu.Lock()
	defer b.allowMu.Unlock()
	if _, ok := b.allow[n]; !ok {
		return false
	}
	delete(b.allow, n)
	return true
}

// parentCovers reports whether allow entry parent equals host or is an
// ancestor domain of it.
func parentCovers(parent, host string) bool {
	return host == parent || strings.HasSuffix(host, "."+parent)
}

func (b *AdBlocker) allowListedLocked(host string) bool {
	if len(b.allow) == 0 {
		return false
	}
	for h := host; ; {
		if _, ok := b.allow[h]; ok {
			return true
		}
		next := strings.IndexByte(h, '.')
		if next < 0 || !strings.Contains(h[next+1:], ".") {
			return false
		}
		h = h[next+1:]
	}
}

// Allowlisted reports whether host is covered by the user's allowlist (equal
// to an entry or a subdomain of one) without touching any counter.
func (b *AdBlocker) Allowlisted(host string) bool {
	if b == nil {
		return false
	}
	h := normalizeBlockHost(host)
	if h == "" || net.ParseIP(h) != nil {
		return false
	}
	b.allowMu.RLock()
	defer b.allowMu.RUnlock()
	return b.allowListedLocked(h)
}

// AllowedByExceptionCount returns how many blocklisted requests were let
// through by the user's allowlist this session.
func (b *AdBlocker) AllowedByExceptionCount() int64 {
	if b == nil {
		return 0
	}
	return int64(b.allowHit.Load())
}

// SetEnabled switches blocking on or off atomically.
func (b *AdBlocker) SetEnabled(enabled bool) {
	if b == nil {
		return
	}
	b.enabled.Store(enabled)
}

// Enabled reports whether blocking is on.
func (b *AdBlocker) Enabled() bool {
	if b == nil {
		return false
	}
	return b.enabled.Load()
}

// BlockedCount returns how many lookups or connections this blocker has
// blocked since it was created.
func (b *AdBlocker) BlockedCount() int64 {
	if b == nil {
		return 0
	}
	return int64(b.count.Load())
}

// ResetCount sets the blocked counter back to zero.
func (b *AdBlocker) ResetCount() {
	if b == nil {
		return
	}
	b.count.Store(0)
}

// normalizeBlockHost lowercases a host name and strips trailing dots and
// brackets.
func normalizeBlockHost(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	h = strings.Trim(h, "[]")
	h = strings.TrimRight(h, ".")
	return h
}

// Match reports whether host or any of its parent domains is in the blocklist
// without touching the counter. Enabled state is still honored and user
// allowlist exceptions always win over the blocklist.
func (b *AdBlocker) Match(host string) bool {
	if b == nil || !b.enabled.Load() {
		return false
	}
	if b.Allowlisted(host) {
		return false
	}
	return BlocklistMatch(host)
}

// Probe reports whether the blocker would block host right now (enabled and
// covered by the embedded list) without changing the blocked counter.
func (b *AdBlocker) Probe(host string) bool { return b.Match(host) }

// ShouldBlock reports whether host is blocked and, when it is, increments the
// blocked counter. A host that the blocklist covers but the user allowlisted
// is let through and counted as an allowlist exception instead.
func (b *AdBlocker) ShouldBlock(host string) bool {
	if b == nil || !b.enabled.Load() {
		return false
	}
	if b.Allowlisted(host) {
		if BlocklistMatch(host) {
			b.allowHit.Add(1)
			if st := b.stats.Load(); st != nil {
				st.RecordAllowed()
			}
		}
		return false
	}
	if !BlocklistMatch(host) {
		return false
	}
	b.count.Add(1)
	if st := b.stats.Load(); st != nil {
		st.RecordBlocked()
	}
	return true
}

// blockedJSONRecords returns the synthetic JSON DoH answer for a blocked
// name: 0.0.0.0 for A, :: for AAAA with a short 60 second TTL. Other record
// types get an empty NOERROR answer so the client stops waiting without
// retry storms.
func blockedJSONRecords(name string, qtype int) []DNSRecord {
	switch qtype {
	case TypeA:
		return []DNSRecord{{Name: name, Type: TypeA, TTL: AdBlockTTL, Data: AdBlockSinkIPv4}}
	case TypeAAAA:
		return []DNSRecord{{Name: name, Type: TypeAAAA, TTL: AdBlockTTL, Data: AdBlockSinkIPv6}}
	default:
		return []DNSRecord{}
	}
}

// DNSQuestionName returns the lower-cased first question name and type of a
// raw DNS query message.
func DNSQuestionName(query []byte) (string, int, bool) {
	key, _, ok := parseDNSQuestion(query)
	if !ok {
		return "", 0, false
	}
	return key.host, int(key.qtype), true
}

// BlockedDNSResponse builds a DNS wire response for a blocked query: an A
// answer with 0.0.0.0 or an AAAA answer with :: (TTL 60), or an empty NOERROR
// answer for any other type. The query's ID and RD bit are preserved.
func BlockedDNSResponse(query []byte) []byte {
	key, qEnd, ok := parseDNSQuestion(query)
	if !ok || qEnd > len(query) || qEnd < 12 {
		return nil
	}
	var rdata []byte
	var qtype, qclass uint16 = key.qtype, key.qclass
	if qclass == 0 {
		qclass = 1 // IN
	}
	switch qtype {
	case TypeA:
		rdata = []byte{0, 0, 0, 0}
	case TypeAAAA:
		rdata = make([]byte, 16)
	default:
		rdata = nil
	}
	answerCount := uint16(0)
	if rdata != nil {
		answerCount = 1
	}
	out := make([]byte, 0, 12+(qEnd-12)+16+len(rdata))
	out = append(out, query[:12]...)
	out[2] = 0x80 | (query[2] & 0x01) // QR=1, keep RD
	out[3] = 0x80                     // RA=1, rcode NOERROR
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], answerCount)
	binary.BigEndian.PutUint16(out[8:10], 0)
	binary.BigEndian.PutUint16(out[10:12], 0)
	out = append(out, query[12:qEnd]...)
	if rdata != nil {
		// Answer name: compression pointer to the question name at offset 12.
		out = append(out, 0xC0, 0x0C)
		var fixed [10]byte
		binary.BigEndian.PutUint16(fixed[0:2], qtype)
		binary.BigEndian.PutUint16(fixed[2:4], qclass)
		binary.BigEndian.PutUint32(fixed[4:8], AdBlockTTL)
		binary.BigEndian.PutUint16(fixed[8:10], uint16(len(rdata)))
		out = append(out, fixed[:]...)
		out = append(out, rdata...)
	}
	return out
}
