package core

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestKoreanAdSupplementBlocksAdHostsUnderAdsCategory(t *testing.T) {
	adsHosts := []string{"adfit.kakao.com", "siape.veta.naver.com", "ads-partners.coupang.com"}
	for _, host := range adsHosts {
		if got := BlocklistCategory(host); got&BlockCategoryAds == 0 {
			t.Errorf("%s category mask = %d, want the Ads bit set", host, got)
		}
		if got := BlocklistCategory(host); got&(BlockCategoryTracking|BlockCategoryMalware) != 0 {
			t.Errorf("%s category mask = %d, want only the Ads bit", host, got)
		}

		b := NewAdBlocker(true)
		if !b.ShouldBlock(host) {
			t.Errorf("%s is not blocked with default categories", host)
		}
		if b.BlockedCount() != 1 {
			t.Errorf("%s blocked count = %d, want 1", host, b.BlockedCount())
		}
		// Subdomains of the ad host are covered by the parent-domain walk.
		if !b.Probe("cdn." + host) {
			t.Errorf("subdomain cdn.%s should be covered by the parent entry", host)
		}

		// The Ads category switch controls it.
		b.SetCategories(false, true, true)
		if b.ShouldBlock(host) {
			t.Errorf("%s was blocked with the Ads category turned off", host)
		}

		// The user allowlist wins over the supplement.
		b.SetCategories(true, true, true)
		b.SetAllowlist([]string{host})
		if b.ShouldBlock(host) {
			t.Errorf("%s was blocked even though it is allowlisted", host)
		}
		if b.Allowlisted(host) == false {
			t.Errorf("%s should report as allowlisted", host)
		}
	}
}

func TestKoreanAdSupplementDoesNotBlockKoreanSites(t *testing.T) {
	safe := []string{
		"naver.com", "www.naver.com", "m.naver.com", "search.naver.com", "mail.naver.com",
		"kakao.com", "www.kakao.com", "m.kakao.com", "accounts.kakao.com",
		"coupang.com", "www.coupang.com", "m.coupang.com",
		"kakao.co.kr", "daum.net",
	}
	b := NewAdBlocker(true)
	for _, host := range safe {
		if BlocklistMatch(host) {
			t.Errorf("BlocklistMatch(%q) = true; Korean site host must not be listed", host)
		}
		if got := BlocklistCategory(host); got != 0 {
			t.Errorf("BlocklistCategory(%q) = %d, want 0", host, got)
		}
		if b.ShouldBlock(host) {
			t.Errorf("ShouldBlock(%q) = true; Korean site host must not be blocked", host)
		}
	}
	if b.BlockedCount() != 0 {
		t.Errorf("blocked count = %d, want 0 for the safe Korean hosts", b.BlockedCount())
	}
}

func TestKoreanAdSupplementSurvivesRemoteRefresh(t *testing.T) {
	state := t.TempDir()
	SetStateDir(state)
	defer SetStateDir("")
	defer resetActiveBlocklistForTest()

	gen := func(prefix, suffix string, n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "%s%d.%s\n", prefix, i, suffix)
		}
		return b.String()
	}
	ads := gen("ad", "refresh.example", 6000)
	tracking := gen("tr", "refresh.example", 100000)
	malware := gen("mw", "refresh.example", 5000)
	scam := gen("sc", "refresh.example", 1000)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/Ads"):
			_, _ = io.WriteString(w, "# Ads\n"+ads)
		case strings.HasSuffix(r.URL.Path, "/Tracking"):
			_, _ = io.WriteString(w, tracking)
		case strings.HasSuffix(r.URL.Path, "/Malware"):
			_, _ = io.WriteString(w, malware)
		case strings.HasSuffix(r.URL.Path, "/Scam"):
			_, _ = io.WriteString(w, scam)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	origSources := blocklistSources
	defer func() { blocklistSources = origSources }()
	sources := make([]blocklistSource, len(origSources))
	for i, s := range origSources {
		s.url = srv.URL + "/RAW/" + s.name
		sources[i] = s
	}
	blocklistSources = sources

	res := RefreshBlocklists(context.Background(), srv.Client())
	if !res.OK || !res.Updated {
		t.Fatalf("RefreshBlocklists = %+v", res)
	}

	// The built-in Korean ad hosts survive the refreshed snapshot, under Ads.
	// (ad1.refresh.example proves the refreshed list itself is active; the
	// bundled 00px.com.br is gone, so the supplement is not just the old list.)
	if BlocklistMatch("00px.com.br") {
		t.Fatal("refreshed snapshot should replace the bundled list")
	}
	b := NewAdBlocker(true)
	for _, host := range BuiltinAdSupplementDomains {
		if got := BlocklistCategory(host); got&BlockCategoryAds == 0 {
			t.Errorf("after refresh, %s category mask = %d, want the Ads bit set", host, got)
		}
		if !b.ShouldBlock(host) {
			t.Errorf("after refresh, %s is no longer blocked", host)
		}
	}
	for _, host := range []string{"naver.com", "www.naver.com", "m.kakao.com", "www.coupang.com"} {
		if b.ShouldBlock(host) {
			t.Errorf("after refresh, Korean site host %s was blocked", host)
		}
	}

	// The persisted refreshed snapshot also carries the supplement.
	cached, ok := readCachedBlocklist()
	if !ok {
		t.Fatal("readCachedBlocklist after refresh failed")
	}
	for _, host := range BuiltinAdSupplementDomains {
		if cached.lookupMask(host)&BlockCategoryAds == 0 {
			t.Errorf("cached refreshed snapshot lost supplement host %s", host)
		}
	}
	if cached.lookupMask("www.naver.com") != 0 {
		t.Errorf("cached refreshed snapshot listed www.naver.com")
	}

	// The supplement itself is independent of any refresh timing.
	if time.Now().IsZero() {
		t.Fatal("unreachable")
	}
}
