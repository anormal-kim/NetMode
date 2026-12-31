package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHashBreachEmailNormalizesAndMatchesSHA256(t *testing.T) {
	const want = "31c5543c1734d25c7206f5fd591525d0295bec6fe84ff82f946a34fe970a1e66"
	for _, input := range []string{"example@example.com", "  Example@Example.COM \n", "\tEXAMPLE@example.com"} {
		if got := HashBreachEmail(input); got != want {
			t.Errorf("HashBreachEmail(%q) = %q, want %q", input, got, want)
		}
	}
	if got := HashBreachEmail("  Mixed@Case.EXAMPLE "); got != HashBreachEmail("mixed@case.example") {
		t.Errorf("hash is not case/space normalized: %q", got)
	}
	if got := HashBreachEmail("example@example.com"); len(got) != 64 {
		t.Errorf("hash length = %d, want 64", len(got))
	}
}

func TestValidBreachEmail(t *testing.T) {
	valid := []string{"a@b.co", "user.name+tag@sub.example.com", "x_y-z@example.org"}
	for _, email := range valid {
		if !ValidBreachEmail(email) {
			t.Errorf("ValidBreachEmail(%q) = false, want true", email)
		}
	}
	invalid := []string{"", "plain", "@example.com", "user@", "user@localhost", "a b@example.com", "a@b@c.com", "user@.example.com", "user@example..com", "user@-example.com", "user@example.com."}
	for _, email := range invalid {
		if ValidBreachEmail(email) {
			t.Errorf("ValidBreachEmail(%q) = true, want false", email)
		}
	}
}

func TestCheckEmailBreachSendsHashNotPlaintext(t *testing.T) {
	const email = "  User@Example.COM "
	wantHash := HashBreachEmail("user@example.com")
	var requests atomic.Int32
	var gotMethod, gotCheck, gotRawQuery, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		gotMethod = r.Method
		gotRawQuery = r.URL.RawQuery
		gotPath = r.URL.Path
		gotCheck = r.URL.Query().Get("check")
		// The plaintext address must never appear in the request.
		if strings.Contains(strings.ToLower(r.URL.String()), "example.com") || strings.Contains(r.URL.String(), "user") {
			t.Errorf("request leaked plaintext email in URL: %q", r.URL.String())
		}
		if r.URL.Query().Get("email") != "" {
			t.Errorf("unexpected email query param: %q", r.URL.RawQuery)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"success":true,"found":3,"fields":["username","first_name","address","username"],"sources":[{"name":"Evony.com","date":"2016-07"},{"name":"Zynga.com","date":"2019-09"}]}`))
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res := CheckEmailBreachWith(ctx, srv.Client(), srv.URL+"/api/public", email)

	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
	if gotMethod != http.MethodGet || gotPath != "/api/public" {
		t.Errorf("request = %s %s, want GET /api/public", gotMethod, gotPath)
	}
	if gotCheck != wantHash {
		t.Errorf("check param = %q, want SHA-256 %q", gotCheck, wantHash)
	}
	if len(gotCheck) != 64 {
		t.Errorf("check hash length = %d, want 64", len(gotCheck))
	}
	if strings.Contains(gotRawQuery, "User@Example") || strings.Contains(gotRawQuery, "@") {
		t.Errorf("raw query contains plaintext address: %q", gotRawQuery)
	}
	if !res.OK || res.Clean || res.Found != 3 {
		t.Fatalf("result = %+v, want OK, not clean, found 3", res)
	}
	if len(res.Fields) != 3 || res.Fields[0] != "username" || res.Fields[2] != "address" {
		t.Errorf("fields = %v, want deduplicated username/first_name/address", res.Fields)
	}
	if len(res.Sources) != 2 || res.Sources[0].Name != "Evony.com" || res.Sources[0].Date != "2016-07" || res.Sources[1].Name != "Zynga.com" {
		t.Errorf("sources = %+v", res.Sources)
	}
	if res.Attribution != "Powered by LeakCheck" || res.AttributionURL != "https://leakcheck.io" {
		t.Errorf("attribution = %q / %q", res.Attribution, res.AttributionURL)
	}
	if res.Error != "" {
		t.Errorf("unexpected error: %q", res.Error)
	}

	// The serialized result must never carry the email address or its hash.
	payload, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	text := strings.ToLower(string(payload))
	if strings.Contains(text, "user@example.com") || strings.Contains(text, wantHash) {
		t.Errorf("result JSON leaks email or hash: %s", payload)
	}
}

func TestCheckEmailBreachNotFoundIsClean(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("check"); got != HashBreachEmail("nobody@example.com") {
			t.Errorf("check = %q", got)
		}
		_, _ = w.Write([]byte(`{"success":false,"error":"Not found"}`))
	}))
	defer srv.Close()

	res := CheckEmailBreachWith(context.Background(), srv.Client(), srv.URL, "nobody@example.com")
	if !res.OK || !res.Clean || res.Found != 0 || res.Error != "" {
		t.Fatalf("result = %+v, want ok+clean+0", res)
	}
	if res.Fields == nil || res.Sources == nil {
		t.Errorf("fields/sources must serialize as empty arrays, not null: %+v", res)
	}
	payload, _ := json.Marshal(res)
	if !strings.Contains(string(payload), `"fields":[]`) || !strings.Contains(string(payload), `"sources":[]`) {
		t.Errorf("JSON = %s, want empty arrays", payload)
	}
}

func TestCheckEmailBreachRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"success":false,"error":"Too many requests"}`))
	}))
	defer srv.Close()

	res := CheckEmailBreachWith(context.Background(), srv.Client(), srv.URL, "user@example.com")
	if res.OK || res.Error != BreachErrRateLimited {
		t.Fatalf("result = %+v, want rate_limited", res)
	}
	if res.Attribution != BreachAttribution {
		t.Errorf("attribution lost on error: %+v", res)
	}
}

func TestCheckEmailBreachNetworkError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	url := srv.URL
	srv.Close() // connection refused

	res := CheckEmailBreachWith(context.Background(), &http.Client{Timeout: time.Second}, url, "user@example.com")
	if res.OK || res.Error != BreachErrNetwork {
		t.Fatalf("result = %+v, want network", res)
	}
}

func TestCheckEmailBreachTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
	}))
	defer func() {
		close(release)
		srv.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	defer cancel()
	res := CheckEmailBreachWith(ctx, srv.Client(), srv.URL, "user@example.com")
	if res.OK || res.Error != BreachErrTimeout {
		t.Fatalf("result = %+v, want timeout", res)
	}
}

func TestCheckEmailBreachInvalidEmailSkipsNetwork(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
	}))
	defer srv.Close()

	for _, email := range []string{"", "   ", "not-an-email", "user@localhost", "a b@example.com"} {
		res := CheckEmailBreachWith(context.Background(), srv.Client(), srv.URL, email)
		if res.OK || res.Error != BreachErrInvalidEmail {
			t.Errorf("email %q: result = %+v, want invalid_email", email, res)
		}
	}
	if requests.Load() != 0 {
		t.Errorf("invalid emails reached the server %d times", requests.Load())
	}
}

func TestCheckEmailBreachAPIErrorAndBadResponses(t *testing.T) {
	cases := []struct {
		name       string
		status     int
		body       string
		wantError  string
		wantOK     bool
		wantClean  bool
		wantFound  int
		wantSource int
	}{
		{name: "api error", status: 200, body: `{"success":false,"error":"Invalid characters"}`, wantError: BreachErrAPI},
		{name: "server error", status: 503, body: `oops`, wantError: BreachErrServer},
		{name: "bad request", status: 400, body: `bad`, wantError: BreachErrHTTP},
		{name: "invalid json", status: 200, body: `<html>no</html>`, wantError: BreachErrInvalidResponse},
		{name: "success zero", status: 200, body: `{"success":true,"found":0}`, wantOK: true, wantClean: true},
		{name: "success found without fields", status: 200, body: `{"success":true,"found":1,"sources":[{"name":"SomeSite","date":"2020-01"}]}`, wantOK: true, wantFound: 1, wantSource: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			res := CheckEmailBreachWith(context.Background(), srv.Client(), srv.URL, "user@example.com")
			if res.Error != tc.wantError {
				t.Errorf("error = %q, want %q", res.Error, tc.wantError)
			}
			if res.OK != tc.wantOK || res.Clean != tc.wantClean || res.Found != tc.wantFound || len(res.Sources) != tc.wantSource {
				t.Errorf("result = %+v", res)
			}
			if res.Fields == nil || res.Sources == nil {
				t.Errorf("fields/sources must not be nil: %+v", res)
			}
		})
	}
}

func TestCheckEmailBreachErrorResultHelper(t *testing.T) {
	res := BreachErrorResult(BreachErrInvalidRequest, "Invalid request.")
	if res.OK || res.Error != BreachErrInvalidRequest || res.Message != "Invalid request." {
		t.Fatalf("result = %+v", res)
	}
	if res.Attribution != BreachAttribution || res.AttributionURL != BreachAttributionURL || res.Fields == nil || res.Sources == nil {
		t.Fatalf("helper result missing defaults: %+v", res)
	}
}

func TestCheckEmailBreachHashMatchesStdlib(t *testing.T) {
	sum := sha256.Sum256([]byte("lower@example.com"))
	if got := HashBreachEmail("  LOWER@EXAMPLE.COM "); got != hex.EncodeToString(sum[:]) {
		t.Errorf("hash mismatch: %q", got)
	}
}
