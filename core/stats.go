package core

import (
	"sync"
	"sync/atomic"
	"time"
)

// Live statistics kept entirely in memory for the Live Stats mini graph.
//
// Nothing here is ever written to disk and no visited domain name is stored:
// only running counters, a short ring of recent DoH round-trip times (ms) and
// a short ring of per-interval blocked counts. Closing the session (or the
// app) drops everything.
const (
	// StatsRTTSamples is how many recent DoH round-trip samples are kept for
	// the RTT sparkline.
	StatsRTTSamples = 24
	// StatsBlockedBuckets is how many recent intervals are kept for the
	// blocked-ads mini bar chart.
	StatsBlockedBuckets = 24
	// StatsBucketInterval is the length of one blocked-ads bar interval.
	StatsBucketInterval = 5 * time.Second
)

// StatsSnapshot is the JSON-serializable view of LiveStats. All counters are
// session-scoped and exist only in memory.
type StatsSnapshot struct {
	TotalQueries       uint64  `json:"total_queries"`
	BlockedAds         uint64  `json:"blocked_ads"`
	AllowedByException uint64  `json:"allowed_by_exception"`
	RTTSamplesMs       []int64 `json:"rtt_samples_ms"`
	BlockedSamples     []int64 `json:"blocked_samples"`
	BucketMs           int64   `json:"bucket_ms"`
	MaxSamples         int     `json:"max_samples"`
	MemoryOnly         bool    `json:"memory_only"`
}

// LiveStats is a lock-light, thread-safe in-memory statistics collector. A
// nil *LiveStats is valid and every method is a no-op.
type LiveStats struct {
	total   atomic.Uint64
	blocked atomic.Uint64
	allowed atomic.Uint64

	mu     sync.Mutex
	rtts   []int64
	slots  [StatsBlockedBuckets]int64
	lastID int64
	primed bool

	// now returns the current time; tests replace it to drive the buckets.
	now func() time.Time
}

// NewLiveStats returns an empty in-memory statistics collector.
func NewLiveStats() *LiveStats {
	return &LiveStats{now: time.Now}
}

// EmptyStatsSnapshot returns a zero-valued snapshot with well-formed (empty or
// zero-filled) arrays, used when no session is running.
func EmptyStatsSnapshot() StatsSnapshot {
	return StatsSnapshot{
		RTTSamplesMs:   []int64{},
		BlockedSamples: make([]int64, StatsBlockedBuckets),
		BucketMs:       StatsBucketInterval.Milliseconds(),
		MaxSamples:     StatsRTTSamples,
		MemoryOnly:     true,
	}
}

func (s *LiveStats) clock() time.Time {
	if s != nil && s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *LiveStats) bucketID(t time.Time) int64 {
	return t.UnixNano() / int64(StatsBucketInterval)
}

// advance rolls the blocked-ads ring forward to bucket id, zeroing every slot
// that was skipped so idle intervals show up as empty bars.
func (s *LiveStats) advance(id int64) {
	if !s.primed {
		s.primed = true
		s.lastID = id
		s.slots = [StatsBlockedBuckets]int64{}
		return
	}
	if id <= s.lastID {
		return
	}
	steps := id - s.lastID
	if steps >= StatsBlockedBuckets {
		s.slots = [StatsBlockedBuckets]int64{}
	} else {
		for k := int64(1); k <= steps; k++ {
			s.slots[(s.lastID+k)%StatsBlockedBuckets] = 0
		}
	}
	s.lastID = id
}

// RecordQuery counts one DNS query handled by the session.
func (s *LiveStats) RecordQuery() {
	if s == nil {
		return
	}
	s.total.Add(1)
}

// RecordBlocked counts one ad/tracker request blocked.
func (s *LiveStats) RecordBlocked() {
	if s == nil {
		return
	}
	s.blocked.Add(1)
	s.mu.Lock()
	s.advance(s.bucketID(s.clock()))
	s.slots[s.lastID%StatsBlockedBuckets]++
	s.mu.Unlock()
}

// RecordAllowed counts one request that the blocklist would have blocked but
// the user's allowlist let through.
func (s *LiveStats) RecordAllowed() {
	if s == nil {
		return
	}
	s.allowed.Add(1)
}

// RecordRTT appends one DoH round-trip sample in milliseconds (oldest samples
// drop off once StatsRTTSamples are stored).
func (s *LiveStats) RecordRTT(d time.Duration) {
	if s == nil || d < 0 {
		return
	}
	ms := int64((d + time.Millisecond/2) / time.Millisecond)
	if ms < 0 {
		ms = 0
	}
	s.mu.Lock()
	s.rtts = append(s.rtts, ms)
	if len(s.rtts) > StatsRTTSamples {
		s.rtts = append([]int64(nil), s.rtts[len(s.rtts)-StatsRTTSamples:]...)
	}
	s.mu.Unlock()
}

// Snapshot returns the current in-memory statistics with arrays ordered
// oldest-to-newest.
func (s *LiveStats) Snapshot() StatsSnapshot {
	if s == nil {
		return EmptyStatsSnapshot()
	}
	snap := StatsSnapshot{
		TotalQueries:       s.total.Load(),
		BlockedAds:         s.blocked.Load(),
		AllowedByException: s.allowed.Load(),
		RTTSamplesMs:       []int64{},
		BlockedSamples:     make([]int64, StatsBlockedBuckets),
		BucketMs:           StatsBucketInterval.Milliseconds(),
		MaxSamples:         StatsRTTSamples,
		MemoryOnly:         true,
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.rtts) > 0 {
		snap.RTTSamplesMs = append(snap.RTTSamplesMs, s.rtts...)
	}
	id := s.bucketID(s.clock())
	s.advance(id)
	for i := 0; i < StatsBlockedBuckets; i++ {
		slot := s.lastID - int64(StatsBlockedBuckets-1-i)
		snap.BlockedSamples[i] = s.slots[((slot%StatsBlockedBuckets)+StatsBlockedBuckets)%StatsBlockedBuckets]
	}
	return snap
}
