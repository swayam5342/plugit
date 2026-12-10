package core_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
)

// InvokeOptions.Confirmed allows a tool the policy asks to confirm, and
// never a denied one: not in read-only mode, not with Policy "deny".
func TestInvokeConfirmedNeverOverridesDeny(t *testing.T) {
	m := load(t)
	key := model.NewOpKey("POST", "/pet")
	up, hits := upstream(t, nil)
	srv := func(mode, pol string) *core.Server {
		sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{key: {Policy: pol}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		return newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Mode: mode, Endpoint: up.URL, Network: core.NetworkOptions{AllowPrivate: true}})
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
// same order, the same input schemas (fixed params hidden), the mode and
// deny filtering applied. The tools are copies.
func TestServerToolsMatchesToolsList(t *testing.T) {
	m := load(t)
	sel := core.Selection{Tools: map[model.OpKey]core.Override{}}
	for _, tl := range m.Tools {
		sel.Tools[tl.Key] = core.Override{}
	}
	sel.Tools[model.NewOpKey("GET", "/pet/{petId}")] = core.Override{Policy: "deny"}
	s, err := core.Select(m, sel, "")
	if err != nil {
		t.Fatal(err)
	}
	srv := newServer(t, core.ServerConfig{Manifest: m, Selected: s, Endpoint: "https://rest.example.test",
		Fixed: []core.Fixed{{Name: "status", In: "query", Value: "available"}}})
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
		if tl.Safety != model.ReadOnly || tl.Name == "getPetById" {
			t.Errorf("Tools has %s (%v): want only listed read-only tools", tl.Name, tl.Safety)
		}
		var a, b any
		raw, _ := json.Marshal(listed[i].InputSchema)
		if json.Unmarshal(core.InputSchema(tl, nil), &a) != nil || json.Unmarshal(raw, &b) != nil || !reflect.DeepEqual(a, b) {
			t.Errorf("%s: input schema %s, tools/list %s", tl.Name, core.InputSchema(tl, nil), raw)
		}
		if tl.Name == "findPetsByStatus" && strings.Contains(string(core.InputSchema(tl, nil)), "status") {
			t.Errorf("findPetsByStatus shows the fixed param status: %s", core.InputSchema(tl, nil))
		}
	}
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
