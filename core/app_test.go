package core_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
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

// InvokeOptions.Confirmed allows a tool the policy asks to confirm, and
// never a denied one: not in read-only mode, not with Policy "deny".
func TestInvokeConfirmedNeverOverridesDeny(t *testing.T) {
	m := load(t)
	key := model.NewOpKey("POST", "/pet")
	up, hits := upstream(t, nil)
	cfg := func(mode, pol string) core.ServerConfig {
		sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{key: {Policy: pol}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		return core.ServerConfig{Manifest: m, Selected: sel, Mode: mode, Endpoint: up.URL, Network: core.NetworkOptions{AllowPrivate: true}}
	}
	args := map[string]any{"name": "rex", "photoUrls": []any{}}
	for _, tc := range []struct {
		mode, policy string
		confirmed    bool
		want         string // "" calls upstream
	}{
		{"confirm-writes", "", false, "needs confirmation"},
		{"confirm-writes", "", true, ""},
		{"full", "confirm", false, "needs confirmation"},
		{"full", "confirm", true, ""},
		{"read-only", "", true, "denied"},
		{"full", "deny", true, "denied"},
		{"confirm-writes", "deny", true, "denied"},
	} {
		before := hits.Load()
		r, err := core.Invoke(t.Context(), cfg(tc.mode, tc.policy), "addPet", args, core.InvokeOptions{Confirmed: tc.confirmed})
		called := hits.Load() != before
		if tc.want == "" {
			if err != nil || !called || r == (core.Result{}) {
				t.Errorf("%+v: err = %v, called = %v; want the call made", tc, err, called)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) || called || r != (core.Result{}) {
			t.Errorf("%+v: err = %v, called = %v, result %+v; want refused (%s) before any request, with the zero Result", tc, err, called, r, tc.want)
		}
	}
}

// Invoke's Result is the zero value exactly when it refused before trying
// the call (here: invalid arguments); a call that fails on the network
// still has a Result, the error the model would see.
func TestInvokeZeroResultMeansNotAttempted(t *testing.T) {
	m := load(t)
	key := model.NewOpKey("POST", "/pet")
	sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{key: {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	cfg := core.ServerConfig{Manifest: m, Selected: sel, Mode: "full", Endpoint: down.URL, Network: core.NetworkOptions{AllowPrivate: true}}
	if r, err := core.Invoke(t.Context(), cfg, "addPet", map[string]any{"bogus": 1}, core.InvokeOptions{}); err == nil || r != (core.Result{}) {
		t.Errorf("invalid arguments: %+v, %v; want the zero Result and an error", r, err)
	}
	r, err := core.Invoke(t.Context(), cfg, "addPet", map[string]any{"name": "rex", "photoUrls": []any{}}, core.InvokeOptions{})
	if err == nil || r == (core.Result{}) || !r.IsError {
		t.Errorf("network failure: %+v, %v; want an error Result and an error", r, err)
	}
}

// Trace sees each request as sent (the credential attached), with every
// secret masked: the credential header, a secret fixed value and the body.
func TestInvokeTraceIsRedacted(t *testing.T) {
	m := load(t)
	up, _ := upstream(t, nil)
	sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{model.NewOpKey("POST", "/pet"): {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.ServerConfig{Manifest: m, Selected: sel, Mode: "full", Endpoint: up.URL, Network: core.NetworkOptions{AllowPrivate: true},
		Credentials: staticCred{Type: "header", Header: "X-Api-Key", Secret: "test-token-123"},
		Fixed:       []core.Fixed{{Name: "tenant", Value: "test-token-456", Secret: true}}}
	var got []core.Request
	res, err := core.Invoke(t.Context(), cfg, "addPet", map[string]any{"name": "test-token-123", "photoUrls": []any{}},
		core.InvokeOptions{Trace: func(r core.Request) { got = append(got, r) }})
	if err != nil || res.Status != http.StatusOK {
		t.Fatalf("Invoke = %+v, %v", res, err)
	}
	if len(got) != 1 {
		t.Fatalf("Trace saw %d requests, want 1", len(got))
	}
	r := got[0]
	all := r.Method + r.URL + string(r.Body)
	for k, v := range r.Header {
		all += k + strings.Join(v, ",")
	}
	if r.Method != http.MethodPost || r.Header.Get("X-Api-Key") == "" || len(r.Body) == 0 {
		t.Errorf("Trace = %+v", r)
	}
	for _, secret := range []string{"test-token-123", "test-token-456"} {
		if strings.Contains(all, secret) {
			t.Errorf("Trace shows %s: %+v", secret, r)
		}
	}
}

// Decide is policy.Check for every safety, mode and override, by name.
func TestDecideMatchesPolicy(t *testing.T) {
	names := map[policy.Decision]string{policy.Allow: "allow", policy.Confirm: "confirm", policy.Deny: "deny"}
	for _, s := range []model.Safety{model.ReadOnly, model.Write, model.Destructive} {
		for _, mode := range []policy.Mode{policy.ReadOnly, policy.ConfirmWrites, policy.Full} {
			for _, o := range []string{"", "allow", "confirm", "deny"} {
				po, _ := policy.ParseOverride(o)
				want := policy.Check(s, mode, po)
				if d, why := core.Decide(s, string(mode), o); d != names[want.Decision] || why != want.Reason {
					t.Errorf("Decide(%v, %s, %q) = %q %q, want %q %q", s, mode, o, d, why, names[want.Decision], want.Reason)
				}
			}
		}
	}
	if d, _ := core.Decide(model.Write, "", ""); d != "deny" {
		t.Errorf(`Decide with mode "" = %q, want read-only's deny`, d)
	}
	for _, bad := range [][2]string{{"yolo", ""}, {"full", "never"}} {
		if d, why := core.Decide(model.ReadOnly, bad[0], bad[1]); d != "deny" || why == "" {
			t.Errorf("Decide(%q, %q) = %q %q, want deny with a reason", bad[0], bad[1], d, why)
		}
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
	if _, _, err := core.FetchSpec(t.Context(), up.URL, core.NetworkOptions{AllowPrivate: true, MaxResponseBytes: 4}); err == nil {
		t.Error("FetchSpec ignored MaxResponseBytes")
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
		body, _, _, err := core.Fetch(t.Context(), req, o)
		return string(body), err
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
