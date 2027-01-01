package core

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Email breach check (v0.5.7) using the LeakCheck Public API.
//
// Docs: https://docs.leakcheck.io/public-api/lookup
//
// The public API needs no authentication and is free to use, including for
// commercial projects, as long as a small "Powered by LeakCheck" link is shown.
//
// Privacy: the email address is trimmed, lower-cased and hashed with SHA-256
// on this device. Only the 64-character hex hash is sent to
// https://leakcheck.io/api/public?check=<hash>; the plaintext address is never
// sent to the API, and a manual lookup does not write the address or hash to
// disk or log it. Registering the optional daily breach watch stores the hash
// and the display email in the local breachwatch.json only.
const (
	// BreachAPIEndpoint is the LeakCheck Public API lookup endpoint.
	BreachAPIEndpoint = "https://leakcheck.io/api/public"
	// BreachAttribution is the mandatory visible attribution text.
	BreachAttribution = "Powered by LeakCheck"
	// BreachAttributionURL is the attribution link target.
	BreachAttributionURL = "https://leakcheck.io"

	defaultBreachTimeout  = 15 * time.Second
	maxBreachResponseSize = 1 << 20
)

// BreachResult error codes. The UI maps them to localized messages.
const (
	BreachErrInvalidEmail    = "invalid_email"
	BreachErrRateLimited     = "rate_limited"
	BreachErrNetwork         = "network"
	BreachErrTimeout         = "timeout"
	BreachErrServer          = "server"
	BreachErrHTTP            = "http_error"
	BreachErrInvalidResponse = "invalid_response"
	BreachErrAPI             = "api_error"
	BreachErrInvalidRequest  = "invalid_request"
)

// BreachSource is one breach (dataset) an email address appears in.
type BreachSource struct {
	Name string `json:"name"`
	Date string `json:"date"`
}

// BreachResult is the JSON-friendly outcome of an email breach lookup. It
// never contains the email address or its hash.
type BreachResult struct {
	OK             bool           `json:"ok"`
	Clean          bool           `json:"clean"`
	Found          int            `json:"found"`
	Fields         []string       `json:"fields"`
	Sources        []BreachSource `json:"sources"`
	Error          string         `json:"error,omitempty"`
	Message        string         `json:"message,omitempty"`
	Attribution    string         `json:"attribution"`
	AttributionURL string         `json:"attribution_url"`
}

func newBreachResult() BreachResult {
	return BreachResult{
		Fields:         []string{},
		Sources:        []BreachSource{},
		Attribution:    BreachAttribution,
		AttributionURL: BreachAttributionURL,
	}
}

// BreachErrorResult builds a failed BreachResult for a code/message pair.
func BreachErrorResult(code, message string) BreachResult {
	res := newBreachResult()
	res.Error = code
	res.Message = message
	return res
}

// NormalizeBreachEmail trims surrounding whitespace and lower-cases the
// address so the same mailbox always hashes to the same value.
func NormalizeBreachEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// ValidBreachEmail reports whether the normalized address looks like a plain
// email address (local@domain.tld) without whitespace.
func ValidBreachEmail(email string) bool {
	if email == "" || len(email) > 254 || strings.Count(email, "@") != 1 {
		return false
	}
	for _, r := range email {
		if r <= ' ' || r == 0x7f {
			return false
		}
	}
	at := strings.IndexByte(email, '@')
	local, domain := email[:at], email[at+1:]
	if local == "" || len(local) > 64 || strings.HasPrefix(local, ".") || strings.HasSuffix(local, ".") || strings.Contains(local, "..") {
		return false
	}
	if domain == "" || len(domain) > 253 || !strings.Contains(domain, ".") {
		return false
	}
	if strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return false
	}
	for _, label := range strings.Split(domain, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
	}
	return true
}

// HashBreachEmail returns the lower-case SHA-256 hex digest of the normalized
// email address (64 hex characters), which is what the LeakCheck Public API
// accepts in place of the plaintext address.
func HashBreachEmail(email string) string {
	sum := sha256.Sum256([]byte(NormalizeBreachEmail(email)))
	return hex.EncodeToString(sum[:])
}

var breachHTTPClient = &http.Client{Timeout: defaultBreachTimeout}

// CheckEmailBreach looks up an email address with the LeakCheck Public API.
// Only the SHA-256 hash of the trimmed, lower-cased address is sent.
func CheckEmailBreach(ctx context.Context, email string) BreachResult {
	if ctx == nil {
		ctx = context.Background()
	}
	return CheckEmailBreachWith(ctx, breachHTTPClient, BreachAPIEndpoint, email)
}

// CheckEmailBreachWith is CheckEmailBreach with an explicit API endpoint and
// HTTP client (used by tests against an httptest.Server).
func CheckEmailBreachWith(ctx context.Context, client *http.Client, apiEndpoint, email string) BreachResult {
	if ctx == nil {
		ctx = context.Background()
	}
	normalized := NormalizeBreachEmail(email)
	if !ValidBreachEmail(normalized) {
		res := newBreachResult()
		res.Error = BreachErrInvalidEmail
		res.Message = "Enter a valid email address."
		return res
	}
	return CheckBreachHashWith(ctx, client, apiEndpoint, HashBreachEmail(normalized))
}

// CheckBreachHashWith looks up an already-hashed lowercase email (the
// 64-character SHA-256 hex digest) with the LeakCheck Public API. The daily
// breach watch stores only this hash and passes it straight here, so the
// plaintext address is never needed for a scheduled check.
func CheckBreachHashWith(ctx context.Context, client *http.Client, apiEndpoint, hash string) BreachResult {
	if ctx == nil {
		ctx = context.Background()
	}
	res := newBreachResult()
	if len(hash) != 64 {
		res.Error = BreachErrInvalidEmail
		res.Message = "Enter a valid email address."
		return res
	}
	for _, r := range hash {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			res.Error = BreachErrInvalidEmail
			res.Message = "Enter a valid email address."
			return res
		}
	}
	if client == nil {
		client = breachHTTPClient
	}

	endpoint, err := url.Parse(apiEndpoint)
	if err != nil {
		res.Error = BreachErrNetwork
		res.Message = "Could not reach LeakCheck."
		return res
	}
	query := endpoint.Query()
	query.Set("check", hash)
	endpoint.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		res.Error = BreachErrNetwork
		res.Message = "Could not reach LeakCheck."
		return res
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "NetMode/"+strings.TrimPrefix(Version, "v"))

	resp, err := client.Do(req)
	if err != nil {
		if isBreachTimeout(ctx, err) {
			res.Error = BreachErrTimeout
			res.Message = "The request to LeakCheck timed out."
		} else {
			res.Error = BreachErrNetwork
			res.Message = "Could not reach LeakCheck. Check your connection and try again."
		}
		return res
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusTooManyRequests:
		res.Error = BreachErrRateLimited
		res.Message = "Too many requests. Wait a moment and try again."
		return res
	case resp.StatusCode >= 500:
		res.Error = BreachErrServer
		res.Message = "LeakCheck is having trouble right now. Try again later."
		return res
	case resp.StatusCode != http.StatusOK:
		res.Error = BreachErrHTTP
		res.Message = "LeakCheck returned an unexpected response."
		return res
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBreachResponseSize+1))
	if err != nil {
		if isBreachTimeout(ctx, err) {
			res.Error = BreachErrTimeout
			res.Message = "The request to LeakCheck timed out."
		} else {
			res.Error = BreachErrNetwork
			res.Message = "Could not read the LeakCheck response."
		}
		return res
	}
	if len(body) > maxBreachResponseSize {
		res.Error = BreachErrInvalidResponse
		res.Message = "LeakCheck returned an unexpected response."
		return res
	}

	var raw struct {
		Success bool           `json:"success"`
		Found   int            `json:"found"`
		Fields  []string       `json:"fields"`
		Sources []BreachSource `json:"sources"`
		Error   string         `json:"error"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		res.Error = BreachErrInvalidResponse
		res.Message = "LeakCheck returned an unexpected response."
		return res
	}

	if !raw.Success {
		apiError := strings.TrimSpace(raw.Error)
		if strings.EqualFold(apiError, "Not found") {
			// No breaches: the address is not in the LeakCheck dataset.
			res.OK = true
			res.Clean = true
			res.Found = 0
			return res
		}
		res.Error = BreachErrAPI
		if apiError == "" {
			apiError = "LeakCheck could not process this lookup."
		}
		if len(apiError) > 200 {
			apiError = apiError[:200]
		}
		res.Message = apiError
		return res
	}

	res.OK = true
	res.Found = raw.Found
	if res.Found < 0 {
		res.Found = 0
	}
	seenFields := map[string]bool{}
	for _, field := range raw.Fields {
		name := strings.TrimSpace(field)
		if name == "" || seenFields[name] {
			continue
		}
		seenFields[name] = true
		res.Fields = append(res.Fields, name)
	}
	for _, source := range raw.Sources {
		name := strings.TrimSpace(source.Name)
		if name == "" {
			continue
		}
		res.Sources = append(res.Sources, BreachSource{Name: name, Date: strings.TrimSpace(source.Date)})
	}
	if res.Found == 0 && len(res.Sources) == 0 {
		res.Clean = true
	}
	return res
}

func isBreachTimeout(ctx context.Context, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return true
	}
	return false
}
