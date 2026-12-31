package core

import (
	"sync"
	"time"
)

// DNS cache tuning. The cache lives in memory only (no disk persistence) and
// is scoped to one DoHResolver instance.
const (
	// DNSCacheMinTTL is the shortest time a cached answer is kept, even when
	// the record's own TTL is smaller or zero.
	DNSCacheMinTTL = 15 * time.Second
	// DNSCacheMaxTTL caps how long an answer with a very long TTL is kept.
	DNSCacheMaxTTL = 300 * time.Second
	// DNSCacheMaxEntries bounds the cache size. When full, expired entries
	// are swept first and then the oldest entry is evicted.
	DNSCacheMaxEntries = 2048
	// DNSCacheStaleMinGrace and DNSCacheStaleMaxGrace bound the
	// stale-while-revalidate window: an expired answer stays in memory for
	// up to twice its TTL (at least 30 seconds, at most 10 minutes) so a
	// stale hit can be answered immediately while a single background
	// refresh updates the entry.
	DNSCacheStaleMinGrace = 30 * time.Second
	DNSCacheStaleMaxGrace = 10 * time.Minute
)

type dnsCacheKey struct {
	host  string
	qtype int
}

type dnsCacheEntry struct {
	records    []DNSRecord
	expiresAt  time.Time
	staleUntil time.Time
	insertSeq  uint64
}

// dnsCache is a small thread-safe TTL cache for DNS answers with a
// stale-while-revalidate grace window.
type dnsCache struct {
	mu        sync.RWMutex
	entries   map[dnsCacheKey]dnsCacheEntry
	max       int
	seq       uint64
	now       func() time.Time
	hits      uint64
	staleHits uint64
	misses    uint64
	evictions uint64
}

func newDNSCache(maxEntries int) *dnsCache {
	if maxEntries <= 0 {
		maxEntries = DNSCacheMaxEntries
	}
	return &dnsCache{
		entries: make(map[dnsCacheKey]dnsCacheEntry, 64),
		max:     maxEntries,
		now:     time.Now,
	}
}

// clampDNSCacheTTL keeps cached answers fresh enough to notice changes while
// still removing the per-connection lookup cost.
func clampDNSCacheTTL(ttl time.Duration) time.Duration {
	if ttl < DNSCacheMinTTL {
		return DNSCacheMinTTL
	}
	if ttl > DNSCacheMaxTTL {
		return DNSCacheMaxTTL
	}
	return ttl
}

// staleGraceForTTL returns how long an expired answer may still be served
// while a background refresh runs: twice the answer TTL, clamped between
// DNSCacheStaleMinGrace and DNSCacheStaleMaxGrace.
func staleGraceForTTL(ttl time.Duration) time.Duration {
	grace := 2 * ttl
	if grace < DNSCacheStaleMinGrace {
		return DNSCacheStaleMinGrace
	}
	if grace > DNSCacheStaleMaxGrace {
		return DNSCacheStaleMaxGrace
	}
	return grace
}

// recordsTTL returns the smallest record TTL in the answer, clamped to the
// cache's minimum/maximum bounds.
func recordsTTL(records []DNSRecord) time.Duration {
	minTTL := time.Duration(-1)
	for _, rec := range records {
		ttl := time.Duration(rec.TTL) * time.Second
		if minTTL < 0 || ttl < minTTL {
			minTTL = ttl
		}
	}
	if minTTL < 0 {
		minTTL = DNSCacheMinTTL
	}
	return clampDNSCacheTTL(minTTL)
}

// getState returns the cached records together with whether the entry is
// fresh (inside its TTL) or stale (expired but still inside the
// stale-while-revalidate grace window). Entries past the grace window are
// dropped and reported as a miss.
func (c *dnsCache) getState(host string, qtype int) (records []DNSRecord, fresh, stale, ok bool) {
	key := dnsCacheKey{host: host, qtype: qtype}
	now := c.now()
	c.mu.RLock()
	entry, found := c.entries[key]
	c.mu.RUnlock()
	if !found {
		c.mu.Lock()
		c.misses++
		c.mu.Unlock()
		return nil, false, false, false
	}
	if now.Before(entry.expiresAt) {
		c.mu.Lock()
		c.hits++
		c.mu.Unlock()
		return cloneDNSRecords(entry.records), true, false, true
	}
	if now.Before(entry.staleUntil) {
		c.mu.Lock()
		c.staleHits++
		c.mu.Unlock()
		return cloneDNSRecords(entry.records), false, true, true
	}
	c.mu.Lock()
	if current, still := c.entries[key]; still && !now.Before(current.staleUntil) {
		delete(c.entries, key)
	}
	c.misses++
	c.mu.Unlock()
	return nil, false, false, false
}

// get returns a copy of the cached records for host/qtype when the entry is
// still fresh. Expired entries inside the stale grace window are not returned
// here; use getState to observe them.
func (c *dnsCache) get(host string, qtype int) ([]DNSRecord, bool) {
	records, fresh, _, ok := c.getState(host, qtype)
	if !ok || !fresh {
		return nil, false
	}
	return records, true
}

// put stores records for host/qtype with the answer's clamped TTL and keeps
// them for the stale-while-revalidate grace window after the TTL expires.
func (c *dnsCache) put(host string, qtype int, records []DNSRecord) {
	if len(records) == 0 {
		return
	}
	now := c.now()
	ttl := recordsTTL(records)
	expiresAt := now.Add(ttl)
	key := dnsCacheKey{host: host, qtype: qtype}

	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; !exists && len(c.entries) >= c.max {
		// Sweep entries past their stale grace window first.
		for k, v := range c.entries {
			if !now.Before(v.staleUntil) {
				delete(c.entries, k)
			}
		}
		// Still full: evict the oldest inserted entry.
		for len(c.entries) >= c.max {
			var oldestKey dnsCacheKey
			var oldestSeq uint64
			first := true
			for k, v := range c.entries {
				if first || v.insertSeq < oldestSeq {
					oldestKey, oldestSeq, first = k, v.insertSeq, false
				}
			}
			delete(c.entries, oldestKey)
			c.evictions++
		}
	}
	c.seq++
	c.entries[key] = dnsCacheEntry{
		records:    cloneDNSRecords(records),
		expiresAt:  expiresAt,
		staleUntil: expiresAt.Add(staleGraceForTTL(ttl)),
		insertSeq:  c.seq,
	}
}

// len reports the number of entries currently stored.
func (c *dnsCache) len() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return len(c.entries)
}

// clear removes every entry.
func (c *dnsCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[dnsCacheKey]dnsCacheEntry, 64)
}

func cloneDNSRecords(records []DNSRecord) []DNSRecord {
	out := make([]DNSRecord, len(records))
	copy(out, records)
	return out
}
