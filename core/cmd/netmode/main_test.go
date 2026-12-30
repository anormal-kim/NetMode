package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func runCLI(args ...string) (code int, stdout, stderr string) {
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestRunVersion(t *testing.T) {
	code, out, errOut := runCLI("--version")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if strings.TrimSpace(out) != "NetMode v0.1.0" {
		t.Errorf("stdout = %q, want NetMode v0.1.0", out)
	}
	if errOut != "" {
		t.Errorf("stderr = %q, want empty", errOut)
	}
}

func TestRunHelp(t *testing.T) {
	code, out, errOut := runCLI("--help")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	for _, want := range []string{"Usage", "--mode", "--check", "--split-size", "vpn"} {
		if !strings.Contains(out, want) {
			t.Errorf("help output missing %q", want)
		}
	}
	if strings.TrimSpace(errOut) != "" {
		t.Errorf("stderr = %q, want empty", errOut)
	}
}

func TestRunRejectsBadInput(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want string
	}{
		{"invalid mode", []string{"--mode", "bogus"}, "Configuration error"},
		{"invalid split size", []string{"--mode", "split", "--split-size", "1"}, "Configuration error"},
		{"invalid listen", []string{"--listen", "127.0.0.1"}, "Configuration error"},
		{"invalid vpn endpoint", []string{"--mode", "vpn", "--vpn-endpoint", "vpn.example.com"}, "Configuration error"},
		{"invalid vpn key", []string{"--mode", "vpn", "--vpn-public-key", "not-base64"}, "Configuration error"},
		{"unknown positional argument", []string{"extra"}, "Unknown argument"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, _, errOut := runCLI(tc.args...)
			if code != 2 {
				t.Errorf("exit code = %d, want 2", code)
			}
			if !strings.Contains(errOut, tc.want) {
				t.Errorf("stderr = %q, want it to contain %q", errOut, tc.want)
			}
		})
	}
}

func TestRunVPNStatusStub(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	code, out, errOut := runCLI("--mode", "vpn", "--vpn-endpoint", "vpn.example.com:51820", "--vpn-public-key", key)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr: %s)", code, errOut)
	}
	for _, want := range []string{"WireGuard VPN", "Status       : configured", "vpn.example.com:51820", "v0.2", "v0.1"} {
		if !strings.Contains(out, want) {
			t.Errorf("vpn status output missing %q:\n%s", want, out)
		}
	}

	code, out, _ = runCLI("--mode", "vpn")
	if code != 0 {
		t.Fatalf("unconfigured vpn exit code = %d, want 0", code)
	}
	if !strings.Contains(out, "Status       : not configured") {
		t.Errorf("unconfigured vpn output missing 'not configured':\n%s", out)
	}
}

func newTestDoH(t *testing.T, handler func(name string, qtype int) (int, []map[string]any)) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get("name")
		qtype, _ := strconv.Atoi(r.URL.Query().Get("type"))
		status, answer := handler(name, qtype)
		if answer == nil {
			answer = []map[string]any{}
		}
		w.Header().Set("Content-Type", "application/dns-json")
		_ = json.NewEncoder(w).Encode(map[string]any{"Status": status, "Answer": answer})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestRunCheckWithDoH(t *testing.T) {
	srv := newTestDoH(t, func(name string, qtype int) (int, []map[string]any) {
		switch {
		case name == "ech.test" && qtype == 1:
			return 0, []map[string]any{{"name": name, "type": 1, "TTL": 60, "data": "203.0.113.10"}}
		case name == "ech.test" && qtype == 65:
			return 0, []map[string]any{{"name": name, "type": 65, "TTL": 60, "data": `1 . alpn=h2 ech="AEn+FAKECONFIG"`}}
		case name == "noech.test" && qtype == 1:
			return 0, []map[string]any{{"name": name, "type": 1, "TTL": 60, "data": "203.0.113.11"}}
		case name == "noech.test" && qtype == 65:
			return 0, []map[string]any{{"name": name, "type": 65, "TTL": 60, "data": `1 . alpn=h2`}}
		default:
			return 0, nil
		}
	})

	code, out, errOut := runCLI("--check", "ech.test", "--doh-url", srv.URL+"/dns-query")
	if code != 0 {
		t.Fatalf("check ech.test exit code = %d, stderr=%s", code, errOut)
	}
	for _, want := range []string{
		"DNS/ECH diagnostics: ech.test",
		"A          : 203.0.113.10",
		`HTTPS      : 1 . alpn=h2 ech="AEn+FAKECONFIG"`,
		"ECH        : advertised - ech=AEn+FAKECONFIG",
		"encrypted ECH handshake",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("check output missing %q:\n%s", want, out)
		}
	}

	code, out, _ = runCLI("--check", "noech.test", "--doh-url", srv.URL+"/dns-query")
	if code != 0 {
		t.Fatalf("check noech.test exit code = %d", code)
	}
	if !strings.Contains(out, "ECH        : not advertised") {
		t.Errorf("check output for no-ECH domain:\n%s", out)
	}
}

func TestRunCheckFailureReturnsNonZero(t *testing.T) {
	srv := newTestDoH(t, func(name string, qtype int) (int, []map[string]any) {
		return 3, nil // NXDOMAIN
	})
	code, out, _ := runCLI("--check", "missing.test", "--doh-url", srv.URL+"/dns-query")
	if code != 1 {
		t.Errorf("exit code = %d, want 1", code)
	}
	for _, want := range []string{"lookup failed", "NXDOMAIN"} {
		if !strings.Contains(out, want) {
			t.Errorf("failure output missing %q:\n%s", want, out)
		}
	}
}
