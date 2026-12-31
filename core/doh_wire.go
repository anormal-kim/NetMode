package core

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// encodeDNSQuery builds a standard DNS query message (RD=1, one question,
// class IN) for name and qtype. The transaction ID is random; RFC 8484 wire
// queries travel inside HTTPS so the ID is only used to echo it back.
func encodeDNSQuery(name string, qtype int) ([]byte, error) {
	name = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(name), "."))
	if name == "" {
		return nil, errors.New("empty DNS name")
	}
	if len(name) > 253 {
		return nil, fmt.Errorf("DNS name too long: %d bytes", len(name))
	}
	msg := make([]byte, 12, 12+len(name)+6)
	binary.BigEndian.PutUint16(msg[0:2], uint16(rand.Uint32N(1<<16)))
	binary.BigEndian.PutUint16(msg[2:4], 0x0100) // RD=1
	binary.BigEndian.PutUint16(msg[4:6], 1)      // QDCOUNT=1
	for _, label := range strings.Split(name, ".") {
		if label == "" {
			return nil, fmt.Errorf("invalid DNS name %q", name)
		}
		if len(label) > 63 {
			return nil, fmt.Errorf("DNS label too long in %q", name)
		}
		msg = append(msg, byte(len(label)))
		msg = append(msg, label...)
	}
	msg = append(msg, 0)
	msg = append(msg, byte(qtype>>8), byte(qtype), 0, 1) // QTYPE, QCLASS=IN
	return msg, nil
}

// parseWireRecords decodes the answer section of a DNS wire response into
// DNSRecord values (A, AAAA, CNAME, SVCB and HTTPS). It returns the response
// code and the records in answer order; malformed trailing records are
// ignored rather than failing the whole answer.
func parseWireRecords(msg []byte) (int, []DNSRecord, error) {
	if len(msg) < 12 {
		return 0, nil, errors.New("DNS response is shorter than the 12-byte header")
	}
	rcode := int(msg[3] & 0x0F)
	qd := int(binary.BigEndian.Uint16(msg[4:6]))
	an := int(binary.BigEndian.Uint16(msg[6:8]))
	pos := 12
	for i := 0; i < qd; i++ {
		_, next, ok := parseDNSName(msg, pos)
		if !ok || next+4 > len(msg) {
			return rcode, nil, errors.New("malformed DNS question section")
		}
		pos = next + 4
	}
	records := make([]DNSRecord, 0, an)
	for i := 0; i < an; i++ {
		owner, next, ok := parseDNSName(msg, pos)
		if !ok || next+10 > len(msg) {
			break
		}
		rtype := int(binary.BigEndian.Uint16(msg[next : next+2]))
		ttl := binary.BigEndian.Uint32(msg[next+4 : next+8])
		rdlen := int(binary.BigEndian.Uint16(msg[next+8 : next+10]))
		rdataOff := next + 10
		if rdataOff+rdlen > len(msg) {
			break
		}
		rdata := msg[rdataOff : rdataOff+rdlen]
		var data string
		switch rtype {
		case TypeA:
			if len(rdata) == 4 {
				data = net.IP(rdata).String()
			}
		case TypeAAAA:
			if len(rdata) == 16 {
				data = net.IP(rdata).String()
			}
		case TypeCNAME:
			if target, _, ok := parseDNSName(msg, rdataOff); ok {
				data = target
			}
		case TypeSVCB, TypeHTTPS:
			if text, ok := svcbWirePresentation(msg, rdataOff, rdlen); ok {
				data = text
			}
		}
		if data != "" {
			records = append(records, DNSRecord{Name: owner, Type: rtype, TTL: int(ttl), Data: data})
		}
		pos = rdataOff + rdlen
	}
	return rcode, records, nil
}

// svcbWirePresentation formats an SVCB / HTTPS RDATA field as presentation
// text (priority, target and SvcParams such as alpn=... and ech="...") so the
// existing ECH parser and DNSRecord callers keep working unchanged.
func svcbWirePresentation(msg []byte, off, rdlen int) (string, bool) {
	if rdlen < 3 || off+rdlen > len(msg) {
		return "", false
	}
	rdata := msg[off : off+rdlen]
	priority := binary.BigEndian.Uint16(rdata[0:2])
	target, next, ok := parseDNSName(rdata, 2)
	if !ok {
		return "", false
	}
	if target == "" {
		target = "."
	}
	parts := []string{strconv.Itoa(int(priority)), target}
	for next+4 <= len(rdata) {
		key := binary.BigEndian.Uint16(rdata[next : next+2])
		l := int(binary.BigEndian.Uint16(rdata[next+2 : next+4]))
		next += 4
		if next+l > len(rdata) {
			break
		}
		val := rdata[next : next+l]
		next += l
		switch key {
		case 1: // alpn: length-prefixed protocol list
			var items []string
			for i := 0; i < len(val); {
				n := int(val[i])
				i++
				if n == 0 || i+n > len(val) {
					break
				}
				items = append(items, string(val[i:i+n]))
				i += n
			}
			if len(items) > 0 {
				parts = append(parts, "alpn="+strings.Join(items, ","))
			}
		case 2:
			parts = append(parts, "no-default-alpn")
		case 3:
			if len(val) == 2 {
				parts = append(parts, "port="+strconv.Itoa(int(binary.BigEndian.Uint16(val))))
			}
		case 4:
			if len(val) > 0 && len(val)%4 == 0 {
				ips := make([]string, 0, len(val)/4)
				for i := 0; i+4 <= len(val); i += 4 {
					ips = append(ips, net.IP(val[i:i+4]).String())
				}
				parts = append(parts, "ipv4hint="+strings.Join(ips, ","))
			}
		case 5: // ech: base64-encoded ECHConfigList
			parts = append(parts, `ech="`+base64.StdEncoding.EncodeToString(val)+`"`)
		case 6:
			if len(val) > 0 && len(val)%16 == 0 {
				ips := make([]string, 0, len(val)/16)
				for i := 0; i+16 <= len(val); i += 16 {
					ips = append(ips, net.IP(val[i:i+16]).String())
				}
				parts = append(parts, "ipv6hint="+strings.Join(ips, ","))
			}
		default:
			parts = append(parts, fmt.Sprintf("key%d=%s", key, base64.StdEncoding.EncodeToString(val)))
		}
	}
	return strings.Join(parts, " "), true
}

// dnsWireCacheKey identifies a DNS question for the wire-format cache.
type dnsWireCacheKey struct {
	host   string
	qtype  uint16
	qclass uint16
}

type dnsWireCacheEntry struct {
	msg        []byte
	expiresAt  time.Time
	staleUntil time.Time
	insertSeq  uint64
}

// dnsWireCache is a small in-memory TTL cache for RFC 8484 DoH responses with
// a stale-while-revalidate grace window. It never touches disk and is scoped
// to one DoHResolver.
type dnsWireCache struct {
	mu        sync.RWMutex
	entries   map[dnsWireCacheKey]dnsWireCacheEntry
	max       int
	seq       uint64
	now       func() time.Time
	staleHits uint64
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

// getState returns the cached wire response together with whether it is
// fresh (inside its TTL) or stale (expired but still inside the
// stale-while-revalidate grace window).
func (c *dnsWireCache) getState(key dnsWireCacheKey) (msg []byte, fresh, stale, ok bool) {
	now := c.now()
	c.mu.RLock()
	entry, found := c.entries[key]
	c.mu.RUnlock()
	if !found {
		return nil, false, false, false
	}
	if now.Before(entry.expiresAt) {
		out := make([]byte, len(entry.msg))
		copy(out, entry.msg)
		return out, true, false, true
	}
	if now.Before(entry.staleUntil) {
		c.mu.Lock()
		c.staleHits++
		c.mu.Unlock()
		out := make([]byte, len(entry.msg))
		copy(out, entry.msg)
		return out, false, true, true
	}
	c.mu.Lock()
	if current, still := c.entries[key]; still && !now.Before(current.staleUntil) {
		delete(c.entries, key)
	}
	c.mu.Unlock()
	return nil, false, false, false
}

// get returns a fresh cached wire response (expired entries inside the stale
// grace window are not returned here).
func (c *dnsWireCache) get(key dnsWireCacheKey) ([]byte, bool) {
	msg, fresh, _, ok := c.getState(key)
	if !ok || !fresh {
		return nil, false
	}
	return msg, true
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
			if !now.Before(v.staleUntil) {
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
	expiresAt := now.Add(ttl)
	c.entries[key] = dnsWireCacheEntry{
		msg:        copied,
		expiresAt:  expiresAt,
		staleUntil: expiresAt.Add(staleGraceForTTL(ttl)),
		insertSeq:  c.seq,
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

// queryWireOnce performs one RFC 8484 wire-format DoH POST against endpoint.
func (r *DoHResolver) queryWireOnce(ctx context.Context, client *http.Client, endpoint string, query []byte) ([]byte, time.Duration, error) {
	eu, err := url.Parse(endpoint)
	if err != nil {
		return nil, 0, fmt.Errorf("invalid DoH URL: %w", err)
	}
	// RFC 8484 POST carries the query in the body, so drop any GET parameters.
	eu.RawQuery = ""
	eu.Fragment = ""

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, eu.String(), bytes.NewReader(query))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/dns-message")
	req.Header.Set("Accept", "application/dns-message")

	if client == nil {
		client = http.DefaultClient
	}
	started := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return nil, time.Since(started), fmt.Errorf("DoH wire query: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 65536))
	rtt := time.Since(started)
	if err != nil {
		return nil, rtt, fmt.Errorf("read DoH wire response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, rtt, fmt.Errorf("DoH server returned HTTP %d", resp.StatusCode)
	}
	if len(body) < 12 {
		return nil, rtt, errors.New("DoH wire response is shorter than the 12-byte header")
	}
	return body, rtt, nil
}

type dohWireRaceResult struct {
	server DoHServer
	body   []byte
	rtt    time.Duration
	err    error
}

// raceWire fires every resolver in the pool in parallel for a wire query and
// returns the first NOERROR response, cancelling the losers.
func (r *DoHResolver) raceWire(ctx context.Context, query []byte) ([]byte, error) {
	servers := r.autoPool()
	if len(servers) == 0 {
		body, rtt, err := r.queryWireOnce(ctx, r.httpClient(), r.Endpoint, query)
		if err == nil {
			r.noteManualRTT(rtt)
		}
		return body, err
	}

	raceCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan dohWireRaceResult, len(servers))
	for _, srv := range servers {
		srv := srv
		go func() {
			body, rtt, err := r.queryWireOnce(raceCtx, r.clientForAuto(srv.URL), srv.URL, query)
			results <- dohWireRaceResult{server: srv, body: body, rtt: rtt, err: err}
		}()
	}

	var firstNegative []byte
	var negServer DoHServer
	var negRTT time.Duration
	var lastErr error
	for pending := len(servers); pending > 0; pending-- {
		select {
		case res := <-results:
			if res.err == nil {
				if len(res.body) >= 12 && res.body[3]&0x0F == 0 {
					r.noteActive(res.server, res.rtt)
					return res.body, nil
				}
				if firstNegative == nil {
					firstNegative = append([]byte(nil), res.body...)
					negServer = res.server
					negRTT = res.rtt
				}
				continue
			}
			lastErr = res.err
		case <-ctx.Done():
			if lastErr == nil {
				lastErr = ctx.Err()
			}
			return nil, lastErr
		}
	}
	if firstNegative != nil {
		r.noteActive(negServer, negRTT)
		return firstNegative, nil
	}
	if lastErr == nil {
		lastErr = errors.New("no DoH resolver answered")
	}
	return nil, fmt.Errorf("all DoH resolvers failed: %w", lastErr)
}

// queryNetworkWire performs a wire DoH query without touching the cache,
// using real-time DNS switching when enabled.
func (r *DoHResolver) queryNetworkWire(ctx context.Context, query []byte) ([]byte, error) {
	if !r.AutoDNSEnabled() {
		body, rtt, err := r.queryWireOnce(ctx, r.httpClient(), r.Endpoint, query)
		if err == nil {
			r.noteManualRTT(rtt)
		}
		return body, err
	}
	if active, ok := r.currentAuto(); ok {
		body, rtt, err := r.queryWireOnce(ctx, r.clientForAuto(active.URL), active.URL, query)
		if err == nil {
			r.noteActiveRTT(rtt)
			r.maybeMarkSlow(rtt)
			return body, nil
		}
		// The active resolver failed: fall through and re-race right now.
	}
	return r.raceWire(ctx, query)
}

func (r *DoHResolver) storeWireCache(cache *dnsWireCache, key dnsWireCacheKey, body []byte) {
	if _, respQEnd, ok := parseDNSQuestion(body); ok {
		if ttl, fresh := dnsResponseMinTTL(body, respQEnd); fresh {
			cache.put(key, body, ttl)
		}
	}
}

// refreshWire triggers a single deduplicated background refresh for a stale
// cached wire answer (stale-while-revalidate).
func (r *DoHResolver) refreshWire(query []byte, key dnsWireCacheKey) {
	q := append([]byte(nil), query...)
	r.refreshMu.Lock()
	if r.refreshWireSet == nil {
		r.refreshWireSet = make(map[dnsWireCacheKey]bool)
	}
	if r.refreshWireSet[key] {
		r.refreshMu.Unlock()
		return
	}
	r.refreshWireSet[key] = true
	r.refreshMu.Unlock()

	go func() {
		defer func() {
			r.refreshMu.Lock()
			delete(r.refreshWireSet, key)
			r.refreshMu.Unlock()
		}()
		ctx, cancel := context.WithTimeout(context.Background(), autoDNSRequestTimeout)
		defer cancel()
		body, err := r.queryNetworkWire(ctx, q)
		if err == nil && len(body) >= 12 && !r.inspectCNAMEBlocking(key.host, ExtractCNAMEsFromWire(body)).blocked {
			r.storeWireCache(r.dnsWireCache(), key, body)
		}
	}()
}

// QueryWire resolves a raw DNS query using the RFC 8484 application/dns-message
// wire format. It uses the resolver's HTTP client (including the socket
// protector) and the same in-memory TTL cache bounds as Query. Fresh answers
// are served from memory; an expired answer inside the stale-while-revalidate
// grace window is returned immediately while one background refresh updates
// it. Nothing is written to disk or logged.
func (r *DoHResolver) QueryWire(ctx context.Context, query []byte) ([]byte, error) {
	if len(query) < 12 {
		return nil, errors.New("dns query is shorter than the 12-byte header")
	}
	key, _, keyOK := parseDNSQuestion(query)
	if keyOK {
		r.noteQuery()
		if r.isBlockedName(key.host) {
			if resp := BlockedDNSResponse(query); resp != nil {
				return resp, nil
			}
		}
	}
	cache := r.dnsWireCache()
	if keyOK {
		cached, fresh, stale, ok := cache.getState(key)
		if ok && len(cached) >= 12 {
			cached[0] = query[0]
			cached[1] = query[1]
			if fresh {
				if r.inspectCNAMEBlocking(key.host, ExtractCNAMEsFromWire(cached)).blocked {
					if resp := BlockedDNSResponse(query); resp != nil {
						return resp, nil
					}
				}
				return cached, nil
			}
			if stale {
				if r.inspectCNAMEBlocking(key.host, ExtractCNAMEsFromWire(cached)).blocked {
					if resp := BlockedDNSResponse(query); resp != nil {
						return resp, nil
					}
				}
				r.refreshWire(query, key)
				return cached, nil
			}
		}
	}

	body, err := r.queryNetworkWire(ctx, query)
	if err != nil {
		return nil, err
	}
	if keyOK && r.inspectCNAMEBlocking(key.host, ExtractCNAMEsFromWire(body)).blocked {
		if resp := BlockedDNSResponse(query); resp != nil {
			return resp, nil
		}
	}
	out := make([]byte, len(body))
	copy(out, body)
	out[0] = query[0]
	out[1] = query[1]
	if keyOK {
		r.storeWireCache(cache, key, body)
	}
	return out, nil
}
