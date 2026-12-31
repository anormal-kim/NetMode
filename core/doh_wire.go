package core

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// dnsWireCacheKey identifies a DNS question for the wire-format cache.
type dnsWireCacheKey struct {
	host   string
	qtype  uint16
	qclass uint16
}

type dnsWireCacheEntry struct {
	msg       []byte
	expiresAt time.Time
	insertSeq uint64
}

// dnsWireCache is a small in-memory TTL cache for RFC 8484 DoH responses.
// It never touches disk and is scoped to one DoHResolver.
type dnsWireCache struct {
	mu      sync.RWMutex
	entries map[dnsWireCacheKey]dnsWireCacheEntry
	max     int
	seq     uint64
	now     func() time.Time
}

func newDNSWireCache(maxEntries int) *dnsWireCache {
	if maxEntries <= 0 {
		maxEntries = DNSCacheMaxEntries
	}
	return &dnsWireCache{
		entries: make(map[dnsWireCacheKey]dnsWireCacheEntry, 64),
		max:     maxEntries,
		now:     time.Now,
	}
}

func (c *dnsWireCache) get(key dnsWireCacheKey) ([]byte, bool) {
	now := c.now()
	c.mu.RLock()
	entry, ok := c.entries[key]
	c.mu.RUnlock()
	if !ok {
		return nil, false
	}
	if !now.Before(entry.expiresAt) {
		c.mu.Lock()
		if current, still := c.entries[key]; still && !now.Before(current.expiresAt) {
			delete(c.entries, key)
		}
		c.mu.Unlock()
		return nil, false
	}
	out := make([]byte, len(entry.msg))
	copy(out, entry.msg)
	return out, true
}

func (c *dnsWireCache) put(key dnsWireCacheKey, msg []byte, ttl time.Duration) {
	if len(msg) == 0 {
		return
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[key]; !exists && len(c.entries) >= c.max {
		for k, v := range c.entries {
			if !now.Before(v.expiresAt) {
				delete(c.entries, k)
			}
		}
		for len(c.entries) >= c.max {
			var oldestKey dnsWireCacheKey
			var oldestSeq uint64
			first := true
			for k, v := range c.entries {
				if first || v.insertSeq < oldestSeq {
					oldestKey, oldestSeq, first = k, v.insertSeq, false
				}
			}
			delete(c.entries, oldestKey)
		}
	}
	c.seq++
	copied := make([]byte, len(msg))
	copy(copied, msg)
	// Stored entries carry a zero transaction ID; the caller's query ID is
	// written back on every cache hit.
	copied[0], copied[1] = 0, 0
	c.entries[key] = dnsWireCacheEntry{
		msg:       copied,
		expiresAt: now.Add(ttl),
		insertSeq: c.seq,
	}
}

func (c *dnsWireCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[dnsWireCacheKey]dnsWireCacheEntry, 64)
}

// parseDNSName reads a possibly compressed DNS name starting at off and
// returns the lower-cased dotted name plus the offset just past the name in
// the original message.
func parseDNSName(msg []byte, off int) (string, int, bool) {
	if off < 0 || off >= len(msg) {
		return "", 0, false
	}
	var labels []string
	pos := off
	next := -1
	jumps := 0
	for {
		if pos >= len(msg) {
			return "", 0, false
		}
		length := int(msg[pos])
		if length == 0 {
			pos++
			if next < 0 {
				next = pos
			}
			break
		}
		if length&0xC0 == 0xC0 {
			if pos+1 >= len(msg) {
				return "", 0, false
			}
			ptr := int(msg[pos]&0x3F)<<8 | int(msg[pos+1])
			if next < 0 {
				next = pos + 2
			}
			if ptr >= len(msg) {
				return "", 0, false
			}
			pos = ptr
			jumps++
			if jumps > 32 {
				return "", 0, false
			}
			continue
		}
		if length&0xC0 != 0 {
			return "", 0, false
		}
		pos++
		if pos+length > len(msg) {
			return "", 0, false
		}
		labels = append(labels, strings.ToLower(string(msg[pos:pos+length])))
		pos += length
		if len(labels) > 128 {
			return "", 0, false
		}
	}
	return strings.Join(labels, "."), next, true
}

// parseDNSQuestion extracts the first question of a DNS message and returns
// the offset just past it.
func parseDNSQuestion(msg []byte) (dnsWireCacheKey, int, bool) {
	var key dnsWireCacheKey
	if len(msg) < 12 {
		return key, 0, false
	}
	qdcount := binary.BigEndian.Uint16(msg[4:6])
	if qdcount == 0 {
		return key, 0, false
	}
	name, off, ok := parseDNSName(msg, 12)
	if !ok || off+4 > len(msg) {
		return key, 0, false
	}
	key = dnsWireCacheKey{
		host:   name,
		qtype:  binary.BigEndian.Uint16(msg[off : off+2]),
		qclass: binary.BigEndian.Uint16(msg[off+2 : off+4]),
	}
	return key, off + 4, true
}

// dnsResponseMinTTL returns the smallest TTL among the answer records of a
// successful DNS response, clamped to the cache bounds.
func dnsResponseMinTTL(msg []byte, questionEnd int) (time.Duration, bool) {
	if len(msg) < 12 {
		return 0, false
	}
	if msg[3]&0x0F != 0 {
		return 0, false
	}
	ancount := int(binary.BigEndian.Uint16(msg[6:8]))
	if ancount == 0 {
		return 0, false
	}
	pos := questionEnd
	minTTL := int64(-1)
	for i := 0; i < ancount; i++ {
		if pos >= len(msg) {
			break
		}
		_, next, ok := parseDNSName(msg, pos)
		if !ok || next+10 > len(msg) {
			break
		}
		ttl := binary.BigEndian.Uint32(msg[next+4 : next+8])
		rdlen := int(binary.BigEndian.Uint16(msg[next+8 : next+10]))
		next += 10
		if next+rdlen > len(msg) {
			break
		}
		if minTTL < 0 || int64(ttl) < minTTL {
			minTTL = int64(ttl)
		}
		pos = next + rdlen
	}
	if minTTL < 0 {
		return 0, false
	}
	return clampDNSCacheTTL(time.Duration(minTTL) * time.Second), true
}

// QueryWire resolves a raw DNS query using the RFC 8484 application/dns-message
// wire format. It uses the resolver's HTTP client (including the socket
// protector) and the same in-memory TTL cache bounds as Query. Successful
// answers are cached; nothing is written to disk or logged.
func (r *DoHResolver) QueryWire(ctx context.Context, query []byte) ([]byte, error) {
	if len(query) < 12 {
		return nil, errors.New("dns query is shorter than the 12-byte header")
	}
	key, _, keyOK := parseDNSQuestion(query)
	cache := r.dnsWireCache()
	if keyOK {
		if cached, ok := cache.get(key); ok && len(cached) >= 12 {
			cached[0] = query[0]
			cached[1] = query[1]
			return cached, nil
		}
	}

	endpoint, err := url.Parse(r.Endpoint)
	if err != nil {
		return nil, fmt.Errorf("invalid DoH URL: %w", err)
	}
	// RFC 8484 POST carries the query in the body, so drop any GET parameters.
	endpoint.RawQuery = ""
	endpoint.Fragment = ""

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), bytes.NewReader(query))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")

	client := r.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("DoH wire query: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	if err != nil {
		return nil, fmt.Errorf("read DoH wire response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("DoH server returned HTTP %d", resp.StatusCode)
	}
	if len(body) < 12 {
		return nil, errors.New("DoH wire response is shorter than the 12-byte header")
	}

	out := make([]byte, len(body))
	copy(out, body)
	out[0] = query[0]
	out[1] = query[1]

	if keyOK {
		if _, respQEnd, ok := parseDNSQuestion(body); ok {
			if ttl, fresh := dnsResponseMinTTL(body, respQEnd); fresh {
				cache.put(key, body, ttl)
			}
		}
	}
	return out, nil
}
