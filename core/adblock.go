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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Built-in ad, tracker and malware/scam blocking (v0.5.6).
//
// The domain lists are a deduplicated snapshot of the ShadowWhisperer
// BlockLists Ads, Tracking, Malware and Scam lists (Unlicense / public
// domain, https://github.com/ShadowWhisperer/BlockLists). The snapshot is
// gzip-embedded so blocking works offline from the very first launch with no
// network delay. Scam domains share the Malware/Scam category, giving three
// individually toggleable categories: Ads, Tracking and Malware/Scam.
//
// The matcher, the CNAME cloaking inspector, the blocked-query ring buffer
// and the optional list refresher are NetMode's own MIT-licensed Go code
// with zero external dependencies. The CNAME cloaking inspection follows the
// same idea as 0xERR0R/blocky (Apache-2.0) and the recent-blocked log with
// one-tap allow follows the idea of pommee/goaway (MIT); no third-party
// source code is vendored.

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
	// BlockedLogCapacity is how many recent blocked queries are kept in the
	// in-memory ring buffer (newest entries replace the oldest).
	BlockedLogCapacity = 100
)

// BuiltinAdSupplementDomains is a small built-in supplement of Korean ad
// hosts that the ShadowWhisperer snapshot does not cover (v0.5.8). Each entry
// is merged in memory into every blocklist snapshot (bundled, cached and
// refreshed) under the Ads category, so the Ads category switch and the
// allowlist still control it and a remote list refresh can never drop it.
// Only exact ad-serving hosts are listed: naver.com, kakao.com, coupang.com
// and their normal subdomains must never be blocked.
var BuiltinAdSupplementDomains = []string{
	"adfit.kakao.com",
	"siape.veta.naver.com",
	"ads-partners.coupang.com",
}

// applyAdSupplement merges BuiltinAdSupplementDomains into d under the Ads
// category and refreshes the per-category counts. It reports whether the
// snapshot changed. It is idempotent and must run before the snapshot is
// published (shared read-only afterwards).
func applyAdSupplement(d *blocklistData) bool {
	if d == nil || d.mask == nil {
		return false
	}
	changed := false
	for _, dom := range BuiltinAdSupplementDomains {
		h := normalizeBlockHost(dom)
		if h == "" || net.ParseIP(h) != nil {
			continue
		}
		if d.mask[h]&BlockCategoryAds == 0 {
			d.mask[h] |= BlockCategoryAds
			changed = true
		}
	}
	if changed {
		d.recount()
	}
	return changed
}

// Blocklist category bits stored in the embedded/cached list snapshot.
const (
	// BlockCategoryAds covers the ShadowWhisperer Ads list.
	BlockCategoryAds uint8 = 1 << 0
	// BlockCategoryTracking covers the ShadowWhisperer Tracking list.
	BlockCategoryTracking uint8 = 1 << 1
	// BlockCategoryMalware covers the ShadowWhisperer Malware and Scam lists.
	BlockCategoryMalware uint8 = 1 << 2
	// BlockCategoryAll enables every built-in category.
	BlockCategoryAll uint8 = BlockCategoryAds | BlockCategoryTracking | BlockCategoryMalware
)

// Block sources recorded in the blocked-query log.
const (
	// BlockSourceList means the domain matched a built-in category list.
	BlockSourceList = "list"
	// BlockSourceMyBlocklist means the domain matched My Blocklist (custom).
	BlockSourceMyBlocklist = "my_blocklist"
	// BlockSourceCNAME means a CNAME target in the upstream answer matched a
	// blocklist while the queried name itself looked harmless.
	BlockSourceCNAME = "cname"
)

// BlockedEntry is one in-memory record of a blocked query. Nothing in the
// ring buffer is ever written to disk.
type BlockedEntry struct {
	TimeMs      int64  `json:"time_ms"`
	Domain      string `json:"domain"`
	Category    string `json:"category"`               // ads, tracking, malware or custom
	Source      string `json:"source"`                 // list, my_blocklist or cname
	CNAMETarget string `json:"cname_target,omitempty"` // CNAME target that matched, if any
}

// AdBlockCategories selects which built-in blocklist categories are active.
// The zero value leaves every category off; DefaultAdBlockCategories turns
// all three on.
type AdBlockCategories struct {
	Ads      bool `json:"ads"`
	Tracking bool `json:"tracking"`
	Malware  bool `json:"malware"`
}

// DefaultAdBlockCategories returns Ads, Tracking and Malware/Scam all on.
func DefaultAdBlockCategories() AdBlockCategories {
	return AdBlockCategories{Ads: true, Tracking: true, Malware: true}
}

// Mask returns the category bit mask selected by c.
func (c AdBlockCategories) Mask() uint8 {
	var m uint8
	if c.Ads {
		m |= BlockCategoryAds
	}
	if c.Tracking {
		m |= BlockCategoryTracking
	}
	if c.Malware {
		m |= BlockCategoryMalware
	}
	return m
}

// BlocklistSummary describes the active blocklist snapshot (embedded bundle
// or an updated list saved on this device).
type BlocklistSummary struct {
	Source    string `json:"source"` // "bundled" or "updated"
	Ads       int    `json:"ads"`
	Tracking  int    `json:"tracking"`
	Malware   int    `json:"malware"`
	Total     int    `json:"total"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// blocklistData is one parsed immutable snapshot of the domain lists. mask
// maps a domain to the OR of the category bits whose lists contain it.
type blocklistData struct {
	mask   map[string]uint8
	ads    int
	track  int
	malw   int
	total  int
	source string
	// updatedAt is the RFC3339 timestamp of a refreshed snapshot, empty for
	// the embedded bundle.
	updatedAt string
}

var (
	blocklistOnce sync.Once
	embeddedList  *blocklistData
	blocklistErr  error

	// activeList, when set, overlays the embedded bundle with a validated
	// updated snapshot (loaded from the on-device cache or after a refresh).
	activeList atomic.Pointer[blocklistData]
)

// loadBlocklist parses the embedded gzip blocklist once and shares the
// read-only snapshot across every AdBlocker instance. A valid updated
// snapshot saved on this device, when present, is used instead; a missing,
// corrupt or offline cache always falls back to the embedded bundle.
func loadBlocklist() (*blocklistData, error) {
	blocklistOnce.Do(func() {
		embeddedList, blocklistErr = parseBlocklistGzip(embeddedBlocklistGZ, "bundled")
		if embeddedList != nil {
			applyAdSupplement(embeddedList)
		}
		if data, ok := readCachedBlocklist(); ok {
			activeList.Store(data)
		}
	})
	if data := activeList.Load(); data != nil {
		return data, nil
	}
	return embeddedList, blocklistErr
}

// parseBlocklistGzip decodes a gzipped list snapshot. Each line is either
// "mask<TAB>domain" (mask 1=Ads, 2=Tracking, 4=Malware/Scam) or a legacy
// plain domain line (enabled in every category).
func parseBlocklistGzip(raw []byte, source string) (*blocklistData, error) {
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	data := &blocklistData{
		mask:   make(map[string]uint8, 200000),
		source: source,
	}
	sc := bufio.NewScanner(zr)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		mask := BlockCategoryAll
		host := line
		if i := strings.IndexByte(line, '\t'); i >= 0 {
			parsed, perr := strconv.Atoi(strings.TrimSpace(line[:i]))
			if perr != nil || parsed <= 0 || parsed > int(BlockCategoryAll) {
				continue
			}
			mask = uint8(parsed)
			host = line[i+1:]
		}
		h := normalizeBlockHost(host)
		if h == "" || len(h) > 253 || net.ParseIP(h) != nil || strings.ContainsAny(h, " /") {
			continue
		}
		data.mask[h] |= mask
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	data.recount()
	if data.total == 0 {
		return nil, errEmptyBlocklist
	}
	return data, nil
}

var errEmptyBlocklist = &blocklistError{"blocklist snapshot contained no usable domains"}

type blocklistError struct{ msg string }

func (e *blocklistError) Error() string { return e.msg }

// recount fills the per-category domain counts from the mask map.
func (d *blocklistData) recount() {
	d.ads, d.track, d.malw, d.total = 0, 0, 0, len(d.mask)
	for _, m := range d.mask {
		if m&BlockCategoryAds != 0 {
			d.ads++
		}
		if m&BlockCategoryTracking != 0 {
			d.track++
		}
		if m&BlockCategoryMalware != 0 {
			d.malw++
		}
	}
}

// lookupMask walks host and its parent domains and returns the OR of the
// category bits of every match (0 when nothing matches).
func (d *blocklistData) lookupMask(host string) uint8 {
	if d == nil || len(d.mask) == 0 {
		return 0
	}
	h := normalizeBlockHost(host)
	if h == "" || len(h) > 253 || net.ParseIP(h) != nil {
		return 0
	}
	var out uint8
	for {
		if m, ok := d.mask[h]; ok {
			out |= m
		}
		dot := strings.IndexByte(h, '.')
		if dot < 0 {
			return out
		}
		h = h[dot+1:]
		if !strings.Contains(h, ".") {
			if m, ok := d.mask[h]; ok {
				out |= m
			}
			return out
		}
	}
}

// WarmBlocklist loads the embedded blocklist in the background. Callers use
// it right after construction so the first blocked lookup does not pay the
// decompression and parse cost. It never blocks.
func WarmBlocklist() {
	go func() {
		_, _ = loadBlocklist()
	}()
}

// BlocklistSize returns the number of domains in the active blocklist, or 0
// when the list could not be loaded.
func BlocklistSize() int {
	data, err := loadBlocklist()
	if err != nil || data == nil {
		return 0
	}
	return data.total
}

// BlocklistMatch reports whether host (or one of its parent domains) is in
// the active blocklist. It performs no network access, ignores any engine's
// on/off switch and does not touch a counter, so it is safe for a local
// self-check.
func BlocklistMatch(host string) bool {
	data, err := loadBlocklist()
	if err != nil || data == nil {
		return false
	}
	return data.lookupMask(host) != 0
}

// BlocklistCategory returns the category bits matching host (0 when the
// host is not listed).
func BlocklistCategory(host string) uint8 {
	data, err := loadBlocklist()
	if err != nil || data == nil {
		return 0
	}
	return data.lookupMask(host)
}

// BlocklistStatus describes the active blocklist snapshot and its per-category
// domain counts.
func BlocklistStatus() BlocklistSummary {
	data, err := loadBlocklist()
	if err != nil || data == nil {
		return BlocklistSummary{Source: "bundled"}
	}
	return BlocklistSummary{
		Source:    data.source,
		Ads:       data.ads,
		Tracking:  data.track,
		Malware:   data.malw,
		Total:     data.total,
		UpdatedAt: data.updatedAt,
	}
}

// ProbeBlocklist reports whether the embedded blocklist covers the given ad
// domain. It is a pure local lookup (no network traffic) used by the CLI's
// --adblock-probe self-check.
func ProbeBlocklist(host string) bool { return BlocklistMatch(host) }

// AdBlocker is a thread-safe domain matcher with an atomic on/off switch, a
// blocked counter, a user-managed allowlist (ad-block exceptions), a user
// managed custom denylist ("My Blocklist"), per-category toggles and an
// in-memory ring buffer of the most recent blocked queries. Each engine
// instance owns one so counters and the log are per connection session; the
// domain snapshots themselves are shared read-only.
type AdBlocker struct {
	enabled  atomic.Bool
	ads      atomic.Bool
	tracking atomic.Bool
	malware  atomic.Bool
	count    atomic.Uint64
	allowHit atomic.Uint64

	// allowlist holds normalized exception domains. A host matches when it is
	// equal to an entry or a subdomain of one, so allowing example.com also
	// allows sub.example.com.
	allowMu sync.RWMutex
	allow   map[string]struct{}

	// blocklist holds the normalized domains of "My Blocklist" (custom user
	// denylist). It matches on domain boundaries exactly like the allowlist.
	blockMu sync.RWMutex
	block   map[string]struct{}

	// logMu guards the fixed-size ring buffer of recent blocked queries.
	logMu    sync.Mutex
	logRing  [BlockedLogCapacity]BlockedEntry
	logNext  int
	logCount int

	// now returns the current time; tests may replace it.
	now func() time.Time

	// stats, when set, receives live in-memory counters for the mini graph.
	stats atomic.Pointer[LiveStats]
}

// NewAdBlocker returns an ad blocker with the embedded ShadowWhisperer list,
// every built-in category enabled and the given initial enabled state.
func NewAdBlocker(enabled bool) *AdBlocker {
	b := &AdBlocker{now: time.Now}
	b.enabled.Store(enabled)
	b.ads.Store(true)
	b.tracking.Store(true)
	b.malware.Store(true)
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

// NormalizeDomainList normalizes a list of domains (allowlist or My
// Blocklist): invalid entries are dropped, duplicates removed and entries
// already covered by a shorter parent entry omitted. Sorted.
func NormalizeDomainList(domains []string) []string { return normalizeAllowlist(domains) }

// ParseAllowlistCSV splits a comma or whitespace separated list of domains
// into normalized, de-duplicated entries (sorted). Invalid entries are
// skipped. It is used for both the Allowed sites allowlist and My Blocklist.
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

// --- My Blocklist (custom user denylist) -----------------------------------

// SetCustomBlocklist replaces the user's custom denylist ("My Blocklist")
// with the normalized form of domains. A subdomain of a listed domain is
// blocked too.
func (b *AdBlocker) SetCustomBlocklist(domains []string) {
	if b == nil {
		return
	}
	normalized := normalizeAllowlist(domains)
	next := make(map[string]struct{}, len(normalized))
	for _, d := range normalized {
		next[d] = struct{}{}
	}
	b.blockMu.Lock()
	b.block = next
	b.blockMu.Unlock()
}

// CustomBlocklist returns the current custom denylist (normalized, sorted).
func (b *AdBlocker) CustomBlocklist() []string {
	if b == nil {
		return []string{}
	}
	b.blockMu.RLock()
	out := make([]string, 0, len(b.block))
	for d := range b.block {
		out = append(out, d)
	}
	b.blockMu.RUnlock()
	sort.Strings(out)
	if out == nil {
		out = []string{}
	}
	return out
}

// AddBlock adds one domain to My Blocklist. It returns true when the list
// changed.
func (b *AdBlocker) AddBlock(domain string) bool {
	if b == nil {
		return false
	}
	n := NormalizeAllowDomain(domain)
	if n == "" {
		return false
	}
	b.blockMu.Lock()
	defer b.blockMu.Unlock()
	if b.block == nil {
		b.block = make(map[string]struct{})
	}
	if b.blockListedLocked(n) {
		return false
	}
	for existing := range b.block {
		if parentCovers(n, existing) {
			delete(b.block, existing)
		}
	}
	b.block[n] = struct{}{}
	return true
}

// RemoveBlock removes one domain from My Blocklist. It returns true when an
// entry was actually removed.
func (b *AdBlocker) RemoveBlock(domain string) bool {
	if b == nil {
		return false
	}
	n := NormalizeAllowDomain(domain)
	if n == "" {
		return false
	}
	b.blockMu.Lock()
	defer b.blockMu.Unlock()
	if _, ok := b.block[n]; !ok {
		return false
	}
	delete(b.block, n)
	return true
}

func (b *AdBlocker) blockListedLocked(host string) bool {
	if len(b.block) == 0 {
		return false
	}
	for h := host; ; {
		if _, ok := b.block[h]; ok {
			return true
		}
		next := strings.IndexByte(h, '.')
		if next < 0 || !strings.Contains(h[next+1:], ".") {
			return false
		}
		h = h[next+1:]
	}
}

// CustomBlocked reports whether host is covered by My Blocklist without
// touching any counter.
func (b *AdBlocker) CustomBlocked(host string) bool {
	if b == nil {
		return false
	}
	h := normalizeBlockHost(host)
	if h == "" || net.ParseIP(h) != nil {
		return false
	}
	b.blockMu.RLock()
	defer b.blockMu.RUnlock()
	return b.blockListedLocked(h)
}

// --- Categories -------------------------------------------------------------

// SetCategories switches the built-in Ad, Tracking and Malware/Scam categories
// on or off. A domain is blocked when any category that contains it is on.
func (b *AdBlocker) SetCategories(ads, tracking, malware bool) {
	if b == nil {
		return
	}
	b.ads.Store(ads)
	b.tracking.Store(tracking)
	b.malware.Store(malware)
}

// SetCategoryConfig applies an AdBlockCategories value.
func (b *AdBlocker) SetCategoryConfig(c AdBlockCategories) {
	if b == nil {
		return
	}
	b.SetCategories(c.Ads, c.Tracking, c.Malware)
}

// Categories returns the current category switch states.
func (b *AdBlocker) Categories() AdBlockCategories {
	if b == nil {
		return AdBlockCategories{}
	}
	return AdBlockCategories{Ads: b.ads.Load(), Tracking: b.tracking.Load(), Malware: b.malware.Load()}
}

// categoryName returns the display/JSON name of a matched category bit and
// whether one of the enabled categories matched mask. When a domain sits in
// several enabled lists, Ads wins over Tracking, which wins over Malware/Scam.
func (b *AdBlocker) categoryName(mask uint8) (string, bool) {
	if mask&BlockCategoryAds != 0 && b.ads.Load() {
		return "ads", true
	}
	if mask&BlockCategoryTracking != 0 && b.tracking.Load() {
		return "tracking", true
	}
	if mask&BlockCategoryMalware != 0 && b.malware.Load() {
		return "malware", true
	}
	return "", false
}

// --- Blocked-query ring buffer ---------------------------------------------

func (b *AdBlocker) nowMs() int64 {
	if b != nil && b.now != nil {
		return b.now().UnixMilli()
	}
	return time.Now().UnixMilli()
}

// logBlocked appends one entry to the in-memory ring buffer.
func (b *AdBlocker) logBlocked(domain, category, source, cname string) {
	if b == nil {
		return
	}
	entry := BlockedEntry{
		TimeMs:      b.nowMs(),
		Domain:      domain,
		Category:    category,
		Source:      source,
		CNAMETarget: cname,
	}
	b.logMu.Lock()
	b.logRing[b.logNext] = entry
	b.logNext = (b.logNext + 1) % BlockedLogCapacity
	if b.logCount < BlockedLogCapacity {
		b.logCount++
	}
	b.logMu.Unlock()
}

// BlockedLog returns up to the last 100 blocked queries, newest first, from
// memory only. The slice is a copy the caller may modify.
func (b *AdBlocker) BlockedLog() []BlockedEntry {
	out := []BlockedEntry{}
	if b == nil {
		return out
	}
	b.logMu.Lock()
	defer b.logMu.Unlock()
	out = make([]BlockedEntry, 0, b.logCount)
	for i := 0; i < b.logCount; i++ {
		idx := (b.logNext - 1 - i + BlockedLogCapacity*2) % BlockedLogCapacity
		out = append(out, b.logRing[idx])
	}
	return out
}

// ClearBlockedLog empties the in-memory blocked-query ring buffer.
func (b *AdBlocker) ClearBlockedLog() {
	if b == nil {
		return
	}
	b.logMu.Lock()
	b.logRing = [BlockedLogCapacity]BlockedEntry{}
	b.logNext = 0
	b.logCount = 0
	b.logMu.Unlock()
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

// listedCategory reports whether host is covered by My Blocklist or by an
// enabled built-in category, ignoring the allowlist and the master switch.
func (b *AdBlocker) listedCategory(host string) (category, source string, listed bool) {
	if b.CustomBlocked(host) {
		return "custom", BlockSourceMyBlocklist, true
	}
	data, err := loadBlocklist()
	if err != nil || data == nil {
		return "", "", false
	}
	if name, ok := b.categoryName(data.lookupMask(host)); ok {
		return name, BlockSourceList, true
	}
	return "", "", false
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
	_, _, listed := b.listedCategory(host)
	return listed
}

// Probe reports whether the blocker would block host right now (enabled and
// covered by the embedded list) without changing the blocked counter.
func (b *AdBlocker) Probe(host string) bool { return b.Match(host) }

// ShouldBlock reports whether host is blocked and, when it is, increments the
// blocked counter and records the entry in the blocked log. A host that a
// list covers but the user allowlisted is let through and counted as an
// allowlist exception instead.
func (b *AdBlocker) ShouldBlock(host string) bool {
	if b == nil || !b.enabled.Load() {
		return false
	}
	h := normalizeBlockHost(host)
	if h == "" || net.ParseIP(h) != nil {
		return false
	}
	category, source, listed := b.listedCategory(h)
	if !listed {
		return false
	}
	if b.Allowlisted(h) {
		b.allowHit.Add(1)
		if st := b.stats.Load(); st != nil {
			st.RecordAllowed()
		}
		return false
	}
	b.count.Add(1)
	if st := b.stats.Load(); st != nil {
		st.RecordBlocked()
	}
	b.logBlocked(h, category, source, "")
	return true
}

// ShouldBlockCNAME inspects a CNAME target discovered in the upstream answer
// for host (deep CNAME cloaking inspection). When the target matches My
// Blocklist or an enabled built-in category and is not allowlisted, the
// original query is blocked, counted and recorded with the target it resolved
// to. An allowlisted host is never blocked through its CNAME chain.
func (b *AdBlocker) ShouldBlockCNAME(host, target string) bool {
	if b == nil || !b.enabled.Load() {
		return false
	}
	h := normalizeBlockHost(host)
	t := normalizeBlockHost(target)
	if h == "" || t == "" || net.ParseIP(t) != nil {
		return false
	}
	if b.Allowlisted(h) || b.Allowlisted(t) {
		return false
	}
	category, _, listed := b.listedCategory(t)
	if !listed {
		return false
	}
	b.count.Add(1)
	if st := b.stats.Load(); st != nil {
		st.RecordBlocked()
	}
	b.logBlocked(h, category, BlockSourceCNAME, t)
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

// EmptyNoErrorResponse builds a minimal DNS wire response with rcode NOERROR
// and no answer records. It is used for AAAA queries while IPv6 is temporarily
// marked unreachable on the current network so clients fall back to IPv4 at
// once. The query's ID, RD bit and question are preserved.
func EmptyNoErrorResponse(query []byte) []byte {
	_, qEnd, ok := parseDNSQuestion(query)
	if !ok || qEnd > len(query) || qEnd < 12 {
		return nil
	}
	out := make([]byte, 0, qEnd)
	out = append(out, query[:12]...)
	out[2] = 0x80 | (query[2] & 0x01) // QR=1, keep RD
	out[3] = 0x80                     // RA=1, rcode NOERROR
	binary.BigEndian.PutUint16(out[4:6], 1)
	binary.BigEndian.PutUint16(out[6:8], 0)
	binary.BigEndian.PutUint16(out[8:10], 0)
	binary.BigEndian.PutUint16(out[10:12], 0)
	out = append(out, query[12:qEnd]...)
	return out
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
