package core

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Optional list refresh for the built-in ad/tracker blocklist.
//
// The embedded ShadowWhisperer snapshot always works offline. When the user
// taps "Check for list updates" (or a throttled background check runs) the
// same Unlicense upstream lists are downloaded, validated, saved on this
// device and used for every following lookup. Any failure (offline, timeout,
// HTTP error, truncated or implausible answer) leaves the bundled snapshot in
// place untouched.

type blocklistSource struct {
	name     string
	category uint8
	url      string
}

// blocklistSources are the verified ShadowWhisperer BlockLists raw files
// (The Unlicense / public domain, https://github.com/ShadowWhisperer/BlockLists).
var blocklistSources = []blocklistSource{
	{name: "Ads", category: BlockCategoryAds, url: "https://raw.githubusercontent.com/ShadowWhisperer/BlockLists/master/RAW/Ads"},
	{name: "Tracking", category: BlockCategoryTracking, url: "https://raw.githubusercontent.com/ShadowWhisperer/BlockLists/master/RAW/Tracking"},
	{name: "Malware", category: BlockCategoryMalware, url: "https://raw.githubusercontent.com/ShadowWhisperer/BlockLists/master/RAW/Malware"},
	{name: "Scam", category: BlockCategoryMalware, url: "https://raw.githubusercontent.com/ShadowWhisperer/BlockLists/master/RAW/Scam"},
}

const (
	blocklistMaxSourceBytes = 16 << 20
	blocklistMaxTotalBytes  = 48 << 20
	blocklistMinTotal       = 100000
	blocklistMinAds         = 5000
	blocklistMinTracking    = 20000
	blocklistMinMalware     = 5000
	// DefaultBlocklistRefreshInterval is how often the optional background
	// check may re-download the lists.
	DefaultBlocklistRefreshInterval = 24 * time.Hour
)

var (
	stateDirMu       sync.RWMutex
	stateDirOverride string
)

// SetStateDir sets the folder where NetMode keeps its small recovery and
// blocklist-update files. The Android app passes its private files directory
// here; desktop builds leave it unset and use the per-user config folder.
func SetStateDir(dir string) {
	stateDirMu.Lock()
	stateDirOverride = strings.TrimSpace(dir)
	stateDirMu.Unlock()
}

// StateDir returns the folder NetMode uses for its device-local state files.
// Order: SetStateDir, the NETMODE_STATE_DIR environment variable, the user
// config folder (NetMode), then the temp folder as a last resort.
func StateDir() string {
	stateDirMu.RLock()
	override := stateDirOverride
	stateDirMu.RUnlock()
	if override != "" {
		return override
	}
	if env := strings.TrimSpace(os.Getenv("NETMODE_STATE_DIR")); env != "" {
		return env
	}
	if dir, err := os.UserConfigDir(); err == nil && dir != "" {
		return filepath.Join(dir, "NetMode")
	}
	return filepath.Join(os.TempDir(), "NetMode")
}

func blocklistCacheFile() string {
	return filepath.Join(StateDir(), "blocklist-update.txt.gz")
}

func blocklistMetaFile() string {
	return filepath.Join(StateDir(), "blocklist-update.json")
}

type blocklistMeta struct {
	UpdatedAt string `json:"updated_at"`
	Ads       int    `json:"ads"`
	Tracking  int    `json:"tracking"`
	Malware   int    `json:"malware"`
	Total     int    `json:"total"`
}

// RefreshResult is the JSON-serializable outcome of a list refresh.
type RefreshResult struct {
	OK        bool   `json:"ok"`
	Updated   bool   `json:"updated"`
	Source    string `json:"source"`
	Ads       int    `json:"ads"`
	Tracking  int    `json:"tracking"`
	Malware   int    `json:"malware"`
	Total     int    `json:"total"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Error     string `json:"error,omitempty"`
}

// readCachedBlocklist loads the updated snapshot saved on this device, if
// any. A missing, corrupt or implausibly small cache is ignored so the
// embedded bundle stays in use.
func readCachedBlocklist() (*blocklistData, bool) {
	metaRaw, err := os.ReadFile(blocklistMetaFile())
	if err != nil {
		return nil, false
	}
	var meta blocklistMeta
	if err := json.Unmarshal(metaRaw, &meta); err != nil || meta.UpdatedAt == "" {
		return nil, false
	}
	raw, err := os.ReadFile(blocklistCacheFile())
	if err != nil || len(raw) == 0 || len(raw) > blocklistMaxTotalBytes {
		return nil, false
	}
	data, err := parseBlocklistGzip(raw, "updated")
	if err != nil || !plausibleBlocklist(data) {
		return nil, false
	}
	// The built-in Korean ad supplement is always merged in memory, so even a
	// cached snapshot written before v0.5.8 keeps those hosts blocked.
	applyAdSupplement(data)
	data.updatedAt = meta.UpdatedAt
	return data, true
}

// plausibleBlocklist guards against truncated or wildly different upstream
// answers replacing the bundled snapshot.
func plausibleBlocklist(d *blocklistData) bool {
	if d == nil {
		return false
	}
	return d.total >= blocklistMinTotal && d.ads >= blocklistMinAds &&
		d.track >= blocklistMinTracking && d.malw >= blocklistMinMalware
}

// parseShadowWhispererList parses a raw upstream list (plain domain per line,
// "#" comments, optional hosts-file style "0.0.0.0 domain") into normalized,
// de-duplicated domains.
func parseShadowWhispererList(raw []byte) []string {
	seen := make(map[string]struct{}, 4096)
	var out []string
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "!") {
			continue
		}
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = strings.TrimSpace(line[:i])
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		candidate := fields[0]
		if len(fields) >= 2 && net.ParseIP(fields[0]) != nil {
			candidate = fields[1]
		}
		n := NormalizeAllowDomain(candidate)
		if n == "" {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	return out
}

func fetchBlocklistSource(ctx context.Context, client *http.Client, url string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/plain")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, blocklistMaxSourceBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > blocklistMaxSourceBytes {
		return nil, fmt.Errorf("list is larger than %d bytes", blocklistMaxSourceBytes)
	}
	domains := parseShadowWhispererList(raw)
	if len(domains) < blocklistMinSourceEntries {
		return nil, fmt.Errorf("list has only %d usable domains", len(domains))
	}
	return domains, nil
}

// blocklistMinSourceEntries is the smallest plausible single upstream list.
const blocklistMinSourceEntries = 1000

// gzipBlocklistText serializes a merge map deterministically (sorted by
// domain, gzip with zero mtime) so identical refreshes produce identical
// files.
func gzipBlocklistText(merged map[string]uint8) ([]byte, error) {
	domains := make([]string, 0, len(merged))
	for d := range merged {
		domains = append(domains, d)
	}
	sort.Strings(domains)
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	zw.ModTime = time.Unix(0, 0).UTC()
	zw.Header.OS = 255
	for _, d := range domains {
		if _, err := fmt.Fprintf(zw, "%d\t%s\n", merged[d], d); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeFileAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".netmode-bl-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	keep = true
	return nil
}

// RefreshBlocklists downloads the ShadowWhisperer Ads, Tracking, Malware and
// Scam lists, validates them, saves the merged snapshot on this device and
// makes it the active blocklist. Any failure returns OK=false with the
// previous (bundled or cached) list still active.
func RefreshBlocklists(ctx context.Context, client *http.Client) RefreshResult {
	status := BlocklistStatus()
	if ctx == nil {
		ctx = context.Background()
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	merged := make(map[string]uint8, 200000)
	for _, src := range blocklistSources {
		domains, err := fetchBlocklistSource(ctx, client, src.url)
		if err != nil {
			return RefreshResult{
				OK:       false,
				Source:   status.Source,
				Ads:      status.Ads,
				Tracking: status.Tracking,
				Malware:  status.Malware,
				Total:    status.Total,
				Error:    fmt.Sprintf("%s list: %v", src.name, err),
			}
		}
		for _, d := range domains {
			merged[d] |= src.category
		}
	}
	data := &blocklistData{mask: merged, source: "updated"}
	// Always merge the built-in Korean ad supplement so it survives every
	// remote list refresh and is persisted in the refreshed snapshot too.
	applyAdSupplement(data)
	data.recount()
	if !plausibleBlocklist(data) {
		return RefreshResult{
			OK:       false,
			Source:   status.Source,
			Ads:      status.Ads,
			Tracking: status.Tracking,
			Malware:  status.Malware,
			Total:    status.Total,
			Error:    "downloaded lists did not look complete; keeping the current list",
		}
	}
	gz, err := gzipBlocklistText(merged)
	if err != nil {
		return RefreshResult{OK: false, Source: status.Source, Ads: status.Ads, Tracking: status.Tracking, Malware: status.Malware, Total: status.Total, Error: err.Error()}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	data.updatedAt = now
	meta := blocklistMeta{UpdatedAt: now, Ads: data.ads, Tracking: data.track, Malware: data.malw, Total: data.total}
	metaRaw, err := json.Marshal(meta)
	if err != nil {
		return RefreshResult{OK: false, Source: status.Source, Ads: status.Ads, Tracking: status.Tracking, Malware: status.Malware, Total: status.Total, Error: err.Error()}
	}
	if err := writeFileAtomic(blocklistCacheFile(), gz, 0o644); err != nil {
		return RefreshResult{OK: false, Source: status.Source, Ads: status.Ads, Tracking: status.Tracking, Malware: status.Malware, Total: status.Total, Error: err.Error()}
	}
	if err := writeFileAtomic(blocklistMetaFile(), metaRaw, 0o644); err != nil {
		return RefreshResult{OK: false, Source: status.Source, Ads: status.Ads, Tracking: status.Tracking, Malware: status.Malware, Total: status.Total, Error: err.Error()}
	}
	// Make sure the embedded snapshot has been parsed so activeList is the
	// single source of truth from here on.
	_, _ = loadBlocklist()
	activeList.Store(data)
	return RefreshResult{
		OK:        true,
		Updated:   true,
		Source:    "updated",
		Ads:       data.ads,
		Tracking:  data.track,
		Malware:   data.malw,
		Total:     data.total,
		UpdatedAt: now,
	}
}

// MaybeRefreshBlocklists refreshes the lists only when the last successful
// update is older than minInterval (DefaultBlocklistRefreshInterval when
// zero). It is meant for a quiet background check: failures are returned but
// never disturb the active (bundled or cached) list.
func MaybeRefreshBlocklists(ctx context.Context, client *http.Client, minInterval time.Duration) RefreshResult {
	if minInterval <= 0 {
		minInterval = DefaultBlocklistRefreshInterval
	}
	if metaRaw, err := os.ReadFile(blocklistMetaFile()); err == nil {
		var meta blocklistMeta
		if json.Unmarshal(metaRaw, &meta) == nil && meta.UpdatedAt != "" {
			if t, perr := time.Parse(time.RFC3339, meta.UpdatedAt); perr == nil && time.Since(t) < minInterval {
				status := BlocklistStatus()
				return RefreshResult{
					OK:        true,
					Updated:   false,
					Source:    status.Source,
					Ads:       status.Ads,
					Tracking:  status.Tracking,
					Malware:   status.Malware,
					Total:     status.Total,
					UpdatedAt: status.UpdatedAt,
				}
			}
		}
	}
	return RefreshBlocklists(ctx, client)
}

// resetActiveBlocklistForTest restores the embedded snapshot (tests only).
func resetActiveBlocklistForTest() {
	activeList.Store(nil)
}
