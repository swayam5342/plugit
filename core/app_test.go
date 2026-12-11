package core_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/internal/lint"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/model"
)

// The facade additions a command-line app (plugit's own cli) needs, each
// against its library behaviour.

// Decide is policy.Check for every safety, mode and override, by name.
func TestDecideMatchesPolicy(t *testing.T) {
	names := map[policy.Decision]core.Decision{policy.Allow: core.DecisionAllow, policy.Confirm: core.DecisionConfirm, policy.Deny: core.DecisionDeny}
	for _, s := range []model.Safety{model.ReadOnly, model.Write, model.Destructive} {
		for _, mode := range []policy.Mode{policy.ReadOnly, policy.ConfirmWrites, policy.Full} {
			for _, o := range []core.Policy{"", core.PolicyAllow, core.PolicyConfirm, core.PolicyDeny} {
				po, _ := policy.ParseOverride(string(o))
				want := policy.Check(s, mode, po)
				if d, why := core.Decide(s, core.Mode(mode), o); d != names[want.Decision] || why != want.Reason {
					t.Errorf("Decide(%v, %s, %q) = %q %q, want %q %q", s, mode, o, d, why, names[want.Decision], want.Reason)
				}
			}
		}
	}
	if d, _ := core.Decide(model.Write, "", ""); d != core.DecisionDeny {
		t.Errorf(`Decide with mode "" = %q, want read-only's deny`, d)
	}
	for _, bad := range []struct {
		mode core.Mode
		p    core.Policy
	}{{"yolo", ""}, {core.ModeFull, "never"}} {
		if d, why := core.Decide(model.ReadOnly, bad.mode, bad.p); d != core.DecisionDeny || why == "" {
			t.Errorf("Decide(%q, %q) = %q %q, want deny with a reason", bad.mode, bad.p, d, why)
		}
	}
}

// "" is read-only in every facade function that takes a mode: the same
// answers as ModeReadOnly, and CheckMode accepts it.
func TestEmptyModeIsReadOnlyEverywhere(t *testing.T) {
	cases := map[string]func(core.Mode) string{
		"CheckMode": func(m core.Mode) string { return fmt.Sprint(core.CheckMode(m)) },
	}
	for _, s := range []model.Safety{model.ReadOnly, model.Write, model.Destructive} {
		cases[fmt.Sprintf("ModeLists(%v)", s)] = func(m core.Mode) string { return fmt.Sprint(core.ModeLists(s, m)) }
		for _, p := range []core.Policy{"", core.PolicyAllow, core.PolicyConfirm, core.PolicyDeny} {
			cases[fmt.Sprintf("Decide(%v, %q)", s, p)] = func(m core.Mode) string {
				d, why := core.Decide(s, m, p)
				return string(d) + " " + why
			}
		}
	}
	m := load(t)
	all := core.Selection{Tools: map[model.OpKey]core.Override{}}
	for _, tl := range m.Tools {
		all.Tools[tl.Key] = core.Override{}
	}
	cases["Lint"] = func(md core.Mode) string {
		fs, ignored := core.Lint(core.LintInput{Tools: m.Tools, Selection: map[string]core.Selection{"default": all}, Mode: md})
		return fmt.Sprint(fs, ignored)
	}
	if cases["Lint"](core.ModeReadOnly) == cases["Lint"](core.ModeFull) {
		t.Fatal("Lint finds the same in read-only and full: the Lint row proves nothing")
	}
	for name, f := range cases {
		if got, want := f(""), f(core.ModeReadOnly); got != want {
			t.Errorf(`%s: "" gives %q, read-only gives %q`, name, got, want)
		}
	}
	if err := core.CheckMode(""); err != nil {
		t.Errorf(`CheckMode("") = %v, want nil (the default, read-only)`, err)
	}
}

func TestRedact(t *testing.T) {
	const secret = "test-token-123"
	in := strings.Join([]string{secret, url.QueryEscape("a b" + secret), base64.StdEncoding.EncodeToString([]byte(secret)), "test-token-456",
		"ghp_" + strings.Repeat("a", 36)}, " | ")
	got := core.Redact(in, []string{secret, "Bearer test-token-456"})
	for _, leak := range []string{secret, base64.StdEncoding.EncodeToString([]byte(secret)), "test-token-456", "ghp_"} {
		if strings.Contains(got, leak) {
			t.Errorf("Redact left %q in %q", leak, got)
		}
	}
	if core.Redact("plain text", nil) != "plain text" {
		t.Error("Redact changed text with no secret in it")
	}
}

// FetchSpec reads files and fetches URLs through the hardened client: the
// private-address guard (AllowPrivate lifts it), the size cap, and no other
// URL scheme.
func TestFetchSpec(t *testing.T) {
	up, _ := upstream(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "\xEF\xBB\xBF{\"openapi\":\"3.0.3\"}")
	})
	if _, _, err := core.FetchSpec(t.Context(), up.URL, core.NetworkOptions{}); !errors.Is(err, core.ErrPrivateAddress) {
		t.Errorf("FetchSpec of a loopback URL without AllowPrivate = %v, want ErrPrivateAddress", err)
	}
	data, sum, err := core.FetchSpec(t.Context(), up.URL, core.NetworkOptions{AllowPrivate: true})
	if err != nil || string(data) != `{"openapi":"3.0.3"}` || len(sum) != 64 {
		t.Errorf("FetchSpec = %q %q %v (the BOM is dropped, the sum is of the bytes as read)", data, sum, err)
	}
	if _, _, err := core.FetchSpec(t.Context(), up.URL, core.NetworkOptions{AllowPrivate: true, MaxSpecBytes: 4}); !errors.Is(err, core.ErrSpecTooLarge) {
		t.Errorf("FetchSpec over MaxSpecBytes = %v, want ErrSpecTooLarge", err)
	}
	// MaxSpecBytes is the spec cap, up to a HAR capture's; MaxResponseBytes
	// is for API responses and doesn't cap a spec.
	if _, _, err := core.FetchSpec(t.Context(), up.URL, core.NetworkOptions{AllowPrivate: true, MaxSpecBytes: 256<<20 + 1}); err == nil {
		t.Error("FetchSpec took a MaxSpecBytes over the HAR cap")
	}
	if _, _, err := core.FetchSpec(t.Context(), up.URL, core.NetworkOptions{AllowPrivate: true, MaxSpecBytes: 256 << 20}); err != nil {
		t.Errorf("FetchSpec with MaxSpecBytes at the HAR cap: %v", err)
	}
	if _, _, err := core.FetchSpec(t.Context(), up.URL, core.NetworkOptions{AllowPrivate: true, MaxResponseBytes: 4}); err != nil {
		t.Errorf("FetchSpec applied MaxResponseBytes to the spec: %v", err)
	}
	if _, _, err := core.FetchSpec(t.Context(), up.URL, core.NetworkOptions{AllowPrivate: true, Timeout: time.Hour}); err == nil {
		t.Error("FetchSpec took a timeout over the limit")
	}
	file := filepath.Join(t.TempDir(), "spec.json")
	if err := os.WriteFile(file, []byte(`{"openapi":"3.0.3"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if data, _, err := core.FetchSpec(t.Context(), file, core.NetworkOptions{}); err != nil || len(data) == 0 {
		t.Errorf("FetchSpec(file) = %q %v", data, err)
	}
	if _, _, err := core.FetchSpec(t.Context(), "file://"+file, core.NetworkOptions{}); err == nil {
		t.Error("FetchSpec accepted a file:// URL")
	}
}

// MaxSpecBytes is SPEC P4's cap: 256 MB for a HAR capture (--format har, or
// with no format a file or URL path ending .har in any case), 20 MiB for
// anything else.
func TestMaxSpecBytes(t *testing.T) {
	const harCap, specCap = 256 << 20, 20 << 20
	for _, tc := range []struct {
		source, format string
		want           int64
	}{
		{"capture.har", "", harCap},
		{`C:\captures\Shop.HAR`, "", harCap},
		{"/captures/shop.Har", "", harCap},
		{"https://example.test/exports/shop.har?sig=x", "", harCap},
		{"https://example.test/exports/shop.json?name=x.har", "", specCap},
		{"https://example.test/shop.har#x", "", harCap},
		{"capture.json", "har", harCap},
		{"capture.json", "", specCap},
		{"openapi.yaml", "openapi", specCap},
		// An explicit format wins over the name.
		{"api.har", "openapi", specCap},
		{"https://example.test/api.HAR", "postman", specCap},
		{"capture.har.json", "", specCap},
		{"", "", specCap},
	} {
		if got := core.MaxSpecBytes(tc.source, tc.format); got != tc.want {
			t.Errorf("MaxSpecBytes(%q, %q) = %d, want %d", tc.source, tc.format, got, tc.want)
		}
	}
}

// Fetch attaches the credential only to the endpoint's origin, refuses a
// body that echoes the credential or a secret, and refuses a credential
// over plain http to a remote host.
func TestFetch(t *testing.T) {
	var auth string
	echo := ""
	up, _ := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `{"data":"`+echo+`"}`)
	})
	other := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
	}))
	t.Cleanup(other.Close)
	opts := core.FetchOptions{Endpoint: up.URL, Credentials: staticCred{Type: "bearer", Secret: "test-token-123"},
		Secrets: []string{"test-token-456"}, Network: core.NetworkOptions{AllowPrivate: true}}
	fetch := func(target string, o core.FetchOptions) (string, error) {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, target, strings.NewReader("{}"))
		res, err := core.Fetch(t.Context(), req, o)
		return string(res.Body), err
	}
	if body, err := fetch(up.URL, opts); err != nil || auth != "Bearer test-token-123" || body == "" {
		t.Errorf("Fetch to the endpoint: %q %v, Authorization %q", body, err, auth)
	}
	auth = ""
	if _, err := fetch(other.URL, opts); err == nil || auth != "" {
		t.Errorf("Fetch with a credential to another origin: %v, Authorization %q; want refused before sending", err, auth)
	}
	if _, err := fetch(other.URL, core.FetchOptions{Endpoint: up.URL, Network: opts.Network}); err != nil || auth != "" {
		t.Errorf("Fetch without a credential to another origin: %v, Authorization %q", err, auth)
	}
	for _, e := range []string{"test-token-123", "test-token-456", url.QueryEscape("test-token-456")} {
		echo = e
		if body, err := fetch(up.URL, opts); !errors.Is(err, core.ErrSecretInResponse) || body != "" {
			t.Errorf("a body echoing %q: %q %v, want ErrSecretInResponse", e, body, err)
		}
	}
	echo = ""
	if _, err := fetch(up.URL, core.FetchOptions{Endpoint: up.URL, Credentials: opts.Credentials}); !errors.Is(err, core.ErrPrivateAddress) {
		t.Errorf("Fetch to loopback without AllowPrivate = %v", err)
	}
	remote := core.FetchOptions{Endpoint: "http://api.example.test", Credentials: opts.Credentials}
	if _, err := fetch("http://api.example.test", remote); err == nil || !strings.Contains(err.Error(), "https") {
		t.Errorf("Fetch with a credential over plain http = %v, want refused", err)
	}
}

// ServeLoopback listens on loopback only and needs the token; ListenAddr
// normalizes and refuses the same addresses.
func TestServeLoopback(t *testing.T) {
	m := load(t)
	up, _ := upstream(t, nil)
	srv := newServer(t, core.ServerConfig{Manifest: m, Selected: selectAll(t, m), Endpoint: up.URL, Network: core.NetworkOptions{AllowPrivate: true}})
	for _, bad := range []string{"0.0.0.0:8931", "192.0.2.1:80", "example.test:80", ""} {
		if _, err := core.ListenAddr(bad); err == nil {
			t.Errorf("ListenAddr(%q) accepted", bad)
		}
		if err := srv.ServeLoopback(t.Context(), bad, "token-0123456789", nil); err == nil {
			t.Errorf("ServeLoopback(%q) served", bad)
		}
	}
	if a, err := core.ListenAddr("8931"); err != nil || a != "127.0.0.1:8931" {
		t.Errorf("ListenAddr(8931) = %q %v", a, err)
	}
	if err := srv.ServeLoopback(t.Context(), "127.0.0.1:0", "", nil); err == nil {
		t.Error("ServeLoopback served with no token")
	}

	const token = "token-0123456789-token-0123456789"
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() { done <- srv.ServeLoopback(t.Context(), "127.0.0.1:0", token, func(u string) { ready <- u }) }()
	var endpoint string
	select {
	case endpoint = <-ready:
	case err := <-done:
		t.Fatal(err)
	}
	for name, set := range map[string]func(*http.Request){
		"no token":    func(*http.Request) {},
		"wrong token": func(r *http.Request) { r.Header.Set("Authorization", "Bearer nope") },
		"foreign origin": func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+token)
			r.Header.Set("Origin", "https://evil.example")
		},
	} {
		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, endpoint, strings.NewReader(`{}`))
		set(req)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized && resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s: HTTP %d", name, resp.StatusCode)
		}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	cs, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: endpoint,
		HTTPClient: &http.Client{Transport: bearer(token)}}, nil)
	if err != nil {
		t.Fatalf("connecting with the token: %v", err)
	}
	if text, isErr := callText(t, cs, "getPetById", map[string]any{"petId": 1}); isErr {
		t.Errorf("call over HTTP: %s", text)
	}
	_ = cs.Close()
	_ = srv.Close()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("ServeLoopback after Close = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close didn't stop ServeLoopback")
	}
}

type bearer string

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+string(b))
	return http.DefaultTransport.RoundTrip(r)
}

func TestCheckProtocol(t *testing.T) {
	for _, p := range []model.Protocol{"", model.REST, model.GraphQL} {
		if err := core.CheckProtocol(p); err != nil {
			t.Errorf("CheckProtocol(%q) = %v", p, err)
		}
	}
	for _, p := range []model.Protocol{model.GRPC, "bogus"} {
		if err := core.CheckProtocol(p); !errors.Is(err, core.ErrProtocolUnsupported) || !strings.Contains(err.Error(), string(p)) {
			t.Errorf("CheckProtocol(%q) = %v", p, err)
		}
	}
}

func TestInsecureEndpoint(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://api.example.test":  true,
		"http://10.0.0.1/x":        true,
		"https://api.example.test": false,
		"http://localhost:8080":    false,
		"http://LOCALHOST":         false,
		"http://127.0.0.1":         false,
		"http://[::1]:9":           false,
		"::not a url":              false,
	} {
		if got := core.InsecureEndpoint(raw); got != want {
			t.Errorf("InsecureEndpoint(%q) = %v, want %v", raw, got, want)
		}
	}
}

// The device flow: StartDeviceSignIn needs flow device_code and a checked
// config; Wait polls past authorization_pending and returns the refresh
// token.
func TestDeviceSignIn(t *testing.T) {
	polls := 0
	auth, _ := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/device" {
			_, _ = io.WriteString(w, `{"device_code":"d","user_code":"AB\u001b[31mCD","verification_uri":"https://auth.example.test/activate",
				"verification_uri_complete":"javascript:alert(1)","expires_in":600,"interval":5}`)
			return
		}
		if polls++; polls < 3 {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = io.WriteString(w, `{"error":"authorization_pending"}`)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"a","token_type":"Bearer","expires_in":60,"refresh_token":"test-token-789"}`)
	})
	cfg := core.OAuthConfig{Flow: "device_code", TokenURL: auth.URL + "/token", DeviceURL: auth.URL + "/device", ClientID: "cli",
		Network: core.NetworkOptions{AllowPrivate: true}}
	for name, bad := range map[string]func(*core.OAuthConfig){
		"client_credentials": func(c *core.OAuthConfig) { c.Flow = "client_credentials"; c.DeviceURL = "" },
		"no DeviceURL":       func(c *core.OAuthConfig) { c.DeviceURL = "" },
		"no ClientID":        func(c *core.OAuthConfig) { c.ClientID = "" },
		"private":            func(c *core.OAuthConfig) { c.Network.AllowPrivate = false },
	} {
		c := cfg
		bad(&c)
		if _, err := core.StartDeviceSignIn(t.Context(), c); err == nil {
			t.Errorf("%s: StartDeviceSignIn accepted", name)
		}
	}
	dev, err := core.StartDeviceSignIn(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.ContainsRune(dev.UserCode, 0x1b) || dev.VerificationURIComplete != "" || dev.ExpiresIn != 10*time.Minute {
		t.Errorf("device = %+v, want the code cleaned and the non-http complete URI dropped", dev)
	}
	slept := 0
	refresh, err := dev.Wait(t.Context(), func(context.Context, time.Duration) error { slept++; return nil })
	if err != nil || refresh != "test-token-789" || slept != 3 {
		t.Errorf("Wait = %q, %v after %d sleeps", refresh, err, slept)
	}
}

// Lint counts what Ignore hides, as lint.RunCounting does, and a Finding
// encodes to JSON as lint's does (plugit lint --json).
func TestLintIgnoredAndJSON(t *testing.T) {
	m := load(t)
	sel := map[string]core.Selection{"default": {Tools: map[model.OpKey]core.Override{}}}
	for _, tl := range m.Tools {
		sel["default"].Tools[tl.Key] = core.Override{}
	}
	in := core.LintInput{Tools: m.Tools, Selection: sel, Mode: "full", Endpoint: "http://api.example.test", HasCredential: true, AllowInsecure: true}
	all, none := core.Lint(in)
	if none != 0 || len(all) == 0 {
		t.Fatalf("Lint = %d findings, %d ignored", len(all), none)
	}
	in.Ignore = []string{all[len(all)-1].Rule}
	kept, ignored := core.Lint(in)
	if ignored == 0 || len(kept)+ignored != len(all) {
		t.Errorf("ignoring %s: %d kept + %d ignored, want %d", in.Ignore[0], len(kept), ignored, len(all))
	}
	f := lint.Finding{Rule: "L001", Severity: lint.Warn, Toolset: "default", Tool: "GET /pets", Name: "pets", Message: "m"}
	want, _ := json.Marshal([]lint.Finding{f, {Rule: "L011", Severity: lint.Error, Message: "m"}})
	got, _ := json.Marshal([]core.Finding{{Rule: "L001", Severity: "warn", Toolset: "default", Tool: "GET /pets", Name: "pets", Message: "m"},
		{Rule: "L011", Severity: "error", Message: "m"}})
	if string(got) != string(want) {
		t.Errorf("Finding JSON = %s, want lint's %s", got, want)
	}
}
