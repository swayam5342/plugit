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
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
)

// InvokeOptions.Confirmed allows a tool the policy asks to confirm, and
// never a denied one: not in read-only mode, not with Policy "deny".
func TestInvokeConfirmedNeverOverridesDeny(t *testing.T) {
	m := load(t)
	key := model.NewOpKey("POST", "/pet")
	up, hits := upstream(t, nil)
	srv := func(mode core.Mode, pol core.Policy) *core.Server {
		sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{key: {Policy: pol}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		return newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Mode: mode, Endpoint: up.URL, Network: core.NetworkOptions{AllowPrivate: true}})
	}
	args := map[string]any{"name": "rex", "photoUrls": []any{}}
	for _, tc := range []struct {
		mode      core.Mode
		policy    core.Policy
		confirmed bool
		want      string // "" calls upstream
	}{
		{core.ModeConfirmWrites, "", false, "needs confirmation"},
		{core.ModeConfirmWrites, "", true, ""},
		{core.ModeFull, core.PolicyConfirm, false, "needs confirmation"},
		{core.ModeFull, core.PolicyConfirm, true, ""},
		{core.ModeReadOnly, "", true, "denied"},
		{"", "", true, "denied"},
		{core.ModeFull, core.PolicyDeny, true, "denied"},
		{core.ModeConfirmWrites, core.PolicyDeny, true, "denied"},
	} {
		before := hits.Load()
		r, err := srv(tc.mode, tc.policy).Invoke(t.Context(), "addPet", args, core.InvokeOptions{Confirmed: tc.confirmed})
		called := hits.Load() != before
		if tc.want == "" {
			if err != nil || !called || r == (core.CallResult{}) {
				t.Errorf("%+v: err = %v, called = %v; want the call made", tc, err, called)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) || called || r != (core.CallResult{}) {
			t.Errorf("%+v: err = %v, called = %v, result %+v; want refused (%s) before any request, with the zero CallResult", tc, err, called, r, tc.want)
		}
	}
}

// Invoke's CallResult is the zero value exactly when it refused before
// trying the call (here: invalid arguments); a call that fails on the
// network still has a CallResult, the error the model would see.
func TestInvokeZeroResultMeansNotAttempted(t *testing.T) {
	m := load(t)
	key := model.NewOpKey("POST", "/pet")
	sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{key: {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()
	srv := newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Mode: "full", Endpoint: down.URL, Network: core.NetworkOptions{AllowPrivate: true}})
	if r, err := srv.Invoke(t.Context(), "addPet", map[string]any{"bogus": 1}, core.InvokeOptions{}); err == nil || r != (core.CallResult{}) {
		t.Errorf("invalid arguments: %+v, %v; want the zero CallResult and an error", r, err)
	}
	if r, err := srv.Invoke(t.Context(), "nope", nil, core.InvokeOptions{}); err == nil || r != (core.CallResult{}) {
		t.Errorf("unknown tool: %+v, %v; want the zero CallResult and an error", r, err)
	}
	r, err := srv.Invoke(t.Context(), "addPet", map[string]any{"name": "rex", "photoUrls": []any{}}, core.InvokeOptions{})
	if err == nil || r == (core.CallResult{}) || !r.IsError {
		t.Errorf("network failure: %+v, %v; want an error CallResult and an error", r, err)
	}
}

// Trace sees each request as sent (the credential attached), with every
// secret masked: the credential header, a secret fixed value and the body.
// An argument that fails validation is reported with the secret masked too.
func TestInvokeTraceIsRedacted(t *testing.T) {
	m := load(t)
	up, _ := upstream(t, nil)
	sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{model.NewOpKey("POST", "/pet"): {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	srv := newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Mode: "full", Endpoint: up.URL, Network: core.NetworkOptions{AllowPrivate: true},
		Credentials: staticCred{Type: "header", Header: "X-Api-Key", Secret: "test-token-123"},
		Fixed:       []core.Fixed{{Name: "tenant", Value: "test-token-456", Secret: true}}})
	var got []core.TracedRequest
	res, err := srv.Invoke(t.Context(), "addPet", map[string]any{"name": "test-token-123", "photoUrls": []any{}},
		core.InvokeOptions{Trace: func(r core.TracedRequest) { got = append(got, r) }})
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
	if _, err := srv.Invoke(t.Context(), "addPet", map[string]any{"name": "rex", "photoUrls": "test-token-123"}, core.InvokeOptions{}); err == nil ||
		strings.Contains(err.Error(), "test-token-123") {
		t.Errorf("invalid arguments: err = %v, want refused with the secret masked", err)
	}
}

// countCreds counts the credentials it hands out.
type countCreds struct{ n *atomic.Int32 }

func (c countCreds) Credential(context.Context) (core.Credential, error) {
	c.n.Add(1)
	return core.Credential{Type: "header", Header: "X-Api-Key", Secret: "test-token-123"}, nil
}

// readServer serves the Petstore's getPetById from a fake upstream.
func readServer(t *testing.T, cred core.CredentialSource) (*core.Server, *atomic.Int32) {
	t.Helper()
	m := load(t)
	up, hits := upstream(t, nil)
	sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{model.NewOpKey("GET", "/pet/{petId}"): {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	return newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Endpoint: up.URL, Credentials: cred,
		Network: core.NetworkOptions{AllowPrivate: true, AllowInsecure: true}}), hits
}

// A server's calls reuse its credential: the source is asked once, by
// NewServer, however many calls follow.
func TestServerInvokeReusesCredential(t *testing.T) {
	var n atomic.Int32
	srv, hits := readServer(t, countCreds{&n})
	for range 2 {
		if r, err := srv.Invoke(t.Context(), "getPetById", map[string]any{"petId": 1}, core.InvokeOptions{}); err != nil || r.IsError {
			t.Fatalf("Invoke = %+v, %v", r, err)
		}
	}
	if n.Load() != 1 || hits.Load() != 2 {
		t.Errorf("%d credential fetches for %d calls, want 1 for 2", n.Load(), hits.Load())
	}
}

// A closed server refuses calls (it doesn't panic) and sends nothing.
func TestServerInvokeAfterClose(t *testing.T) {
	srv, hits := readServer(t, nil)
	if err := srv.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := srv.Invoke(t.Context(), "getPetById", map[string]any{"petId": 1}, core.InvokeOptions{})
	if err == nil || r != (core.CallResult{}) || hits.Load() != 0 {
		t.Errorf("Invoke after Close = %+v, %v (%d upstream hits); want refused before any request", r, err, hits.Load())
	}
}

// Calls on one server may run at once (run with -race).
func TestServerInvokeConcurrent(t *testing.T) {
	var n atomic.Int32
	srv, hits := readServer(t, countCreds{&n})
	const calls = 16
	var wg sync.WaitGroup
	for i := range calls {
		wg.Go(func() {
			if r, err := srv.Invoke(t.Context(), "getPetById", map[string]any{"petId": i}, core.InvokeOptions{Trace: func(core.TracedRequest) {}}); err != nil || r.IsError {
				t.Errorf("Invoke %d = %+v, %v", i, r, err)
			}
		})
	}
	wg.Wait()
	if hits.Load() != calls || n.Load() != 1 {
		t.Errorf("%d upstream hits, %d credential fetches; want %d and 1", hits.Load(), n.Load(), calls)
	}
}

// Tools is the server's tools/list as model.Tools: the same names in the
// same order, the same input schemas (re-prepared with no hidden names, as
// an embedder would), the mode and deny filtering applied, and never a
// fixed param, even one that was a tool's only body field. The tools are
// copies.
func TestServerToolsMatchesToolsList(t *testing.T) {
	m := load(t)
	sel := core.Selection{Tools: map[model.OpKey]core.Override{}}
	for _, tl := range m.Tools {
		sel.Tools[tl.Key] = core.Override{}
	}
	sel.Tools[model.NewOpKey("GET", "/pet/{petId}")] = core.Override{Policy: "deny"}
	pets, err := core.Select(m, sel, "")
	if err != nil {
		t.Fatal(err)
	}
	keys := model.Tool{Key: "POST /keys", Name: "getKeysOnly", Safety: model.Write, HTTP: &model.HTTPOp{Method: "POST", Path: "/keys",
		Body: &model.Body{ContentType: "application/json", Required: true,
			Schema: json.RawMessage(`{"type":"object","properties":{"api_key":{"type":"string"}},"required":["api_key"]}`)}}}
	km := &model.Manifest{Protocol: model.REST, Tools: []model.Tool{keys}}
	ksel, err := core.Select(km, core.Selection{Tools: map[model.OpKey]core.Override{keys.Key: {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		cfg  core.ServerConfig
	}{
		{"petstore read-only", core.ServerConfig{Manifest: m, Selected: pets, Fixed: []core.Fixed{{Name: "status", In: "query", Value: "available"}}}},
		{"only body field fixed", core.ServerConfig{Manifest: km, Selected: ksel, Mode: "full",
			Fixed: []core.Fixed{{Name: "api_key", Value: "test-token-123", Secret: true}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.cfg.Endpoint = "https://rest.example.test"
			srv := newServer(t, tc.cfg)
			cs, _ := connect(t, srv)
			listed := listTools(t, cs)
			tools := srv.Tools()
			if len(tools) == 0 || len(tools) != len(listed) {
				t.Fatalf("Tools = %d tools, tools/list %d", len(tools), len(listed))
			}
			for i, tl := range tools {
				if tl.Name != listed[i].Name {
					t.Errorf("tool %d: Tools %s, tools/list %s", i, tl.Name, listed[i].Name)
					continue
				}
				if tl.Name == "getPetById" || (tc.cfg.Mode == "" && tl.Safety != model.ReadOnly) {
					t.Errorf("Tools has %s (%v): want only listed tools", tl.Name, tl.Safety)
				}
				var a, b any
				raw, _ := json.Marshal(listed[i].InputSchema)
				if json.Unmarshal(core.InputSchema(tl, nil), &a) != nil || json.Unmarshal(raw, &b) != nil || !reflect.DeepEqual(a, b) {
					t.Errorf("%s: input schema %s, tools/list %s", tl.Name, core.InputSchema(tl, nil), raw)
				}
				var props struct{ Properties map[string]any }
				_ = json.Unmarshal(core.InputSchema(tl, nil), &props)
				for _, f := range tc.cfg.Fixed {
					if _, ok := props.Properties[f.Name]; ok {
						t.Errorf("%s shows the fixed param %s: %s", tl.Name, f.Name, core.InputSchema(tl, nil))
					}
				}
			}
		})
	}

	srv := newServer(t, core.ServerConfig{Manifest: m, Selected: pets, Endpoint: "https://rest.example.test"})
	tools := srv.Tools()
	i := slices.IndexFunc(tools, func(tl model.Tool) bool { return len(tl.Params) > 0 })
	if i < 0 {
		t.Fatal("no listed tool has params")
	}
	tools[i].Name = "changed"
	tools[i].Params[0].Name = "changed"
	if again := srv.Tools(); again[i].Name == "changed" || again[i].Params[0].Name == "changed" {
		t.Error("Tools returned the server's own tools, not copies")
	}
}

// Close cancels a call in flight: Invoke returns an error matching
// context.Canceled.
func TestServerInvokeCancelledByClose(t *testing.T) {
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	defer close(release)
	m := load(t)
	up, _ := upstream(t, func(_ http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	})
	sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{model.NewOpKey("GET", "/pet/{petId}"): {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	srv := newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Endpoint: up.URL, Network: core.NetworkOptions{AllowPrivate: true}})
	done := make(chan error, 1)
	go func() {
		_, err := srv.Invoke(t.Context(), "getPetById", map[string]any{"petId": 1}, core.InvokeOptions{})
		done <- err
	}()
	<-entered
	_ = srv.Close()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Invoke after Close mid-call: err = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Invoke did not return after Close")
	}
}

// A server's OAuth token is reused across Invoke calls; a 401 drops it, so
// the next call fetches a new one and the one after reuses that.
func TestServerInvokeReusesOAuthToken(t *testing.T) {
	var fetches atomic.Int32
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := fetches.Add(1)
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":"test-token-%d","token_type":"Bearer","expires_in":3600}`, n)
	}))
	t.Cleanup(auth.Close)
	var calls atomic.Int32
	m := load(t)
	up, _ := upstream(t, func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, "expired", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":1}`)
	})
	sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{model.NewOpKey("GET", "/pet/{petId}"): {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	net := core.NetworkOptions{AllowPrivate: true}
	srv := newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Endpoint: up.URL, Network: net,
		Credentials: core.OAuthCredentials(core.OAuthConfig{Flow: "client_credentials", TokenURL: auth.URL + "/token",
			ClientID: "c", ClientSecret: "test-secret-123", Network: net})})
	var got []int32
	for range 3 {
		_, _ = srv.Invoke(t.Context(), "getPetById", map[string]any{"petId": 1}, core.InvokeOptions{})
		got = append(got, fetches.Load())
	}
	if !slices.Equal(got, []int32{1, 2, 2}) || calls.Load() != 3 {
		t.Errorf("token fetches after each call = %v (%d upstream calls), want [1 2 2] (3)", got, calls.Load())
	}
}

// The OAuth client secret reaches redaction only through
// Credential.ExtraSecrets: an upstream echoing it (raw, percent-encoded or
// base64) is masked in a tool call's result and error, and a Fetch body
// carrying it is refused, as introspection must be.
func TestOAuthClientSecretStillRedacted(t *testing.T) {
	const secret = "test-secret/123+abc"
	forms := []string{secret, url.QueryEscape(secret), base64.StdEncoding.EncodeToString([]byte(secret))}
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"test-token-123","token_type":"Bearer","expires_in":3600}`)
	}))
	t.Cleanup(auth.Close)
	echo := ""
	up, _ := upstream(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "bad client "+echo, http.StatusInternalServerError)
	})
	net := core.NetworkOptions{AllowPrivate: true}
	creds := core.OAuthCredentials(core.OAuthConfig{Flow: "client_credentials", TokenURL: auth.URL + "/token",
		ClientID: "c", ClientSecret: secret, Network: net})
	m := load(t)
	sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{model.NewOpKey("GET", "/pet/{petId}"): {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	srv := newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Endpoint: up.URL, Network: net, Credentials: creds})
	for _, f := range forms {
		echo = f
		res, err := srv.Invoke(t.Context(), "getPetById", map[string]any{"petId": 1}, core.InvokeOptions{})
		text := res.Text
		if err != nil {
			text += " " + err.Error()
		}
		if !strings.Contains(text, "bad client") || strings.Contains(text, f) {
			t.Errorf("Invoke with an upstream echoing %q: %q, want it masked", f, text)
		}

		req, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, up.URL, strings.NewReader("{}"))
		if got, err := core.Fetch(t.Context(), req, core.FetchOptions{Endpoint: up.URL, Credentials: creds, Network: net}); !errors.Is(err, core.ErrSecretInResponse) || got.Body != nil {
			t.Errorf("Fetch of a body echoing %q: %q %v, want ErrSecretInResponse", f, got.Body, err)
		}
	}
}
