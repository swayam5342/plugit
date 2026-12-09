package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
)

// countEnv names a file each parse child appends a line to, so a test can
// count the children a runner started.
const countEnv = "GATEWAY_TEST_PARSE_COUNT"

// TestMain runs the hook first, as main does: Load re-executes the test
// binary as the parse child.
func TestMain(m *testing.M) {
	if core.IsParseChild() {
		if f := os.Getenv(countEnv); f != "" {
			if fh, err := os.OpenFile(f, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil { // #nosec G304 G703 -- the test's own temp file
				_, _ = fh.WriteString("child\n")
				_ = fh.Close()
			}
		}
		os.Exit(core.RunParseChild())
	}
	os.Exit(m.Run())
}

func petstore(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "specs", "petstore3.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// fakeAPI is a tenant's upstream: it keeps each request's Authorization.
type fakeAPI struct {
	*httptest.Server
	mu    sync.Mutex
	auths []string
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeAPI) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.auths)
}

type bearer string

func (b bearer) Credential(context.Context) (core.Credential, error) {
	return core.Credential{Type: "bearer", Secret: string(b)}, nil
}

type records struct {
	mu  sync.Mutex
	got []core.CallRecord
}

func (r *records) Record(c core.CallRecord) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, c)
}

// outcomes is "api/tool/outcome" per record.
func (r *records) outcomes() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, c := range r.got {
		out = append(out, c.API+"/"+c.Tool+"/"+c.Outcome)
	}
	return out
}

func tenant(t *testing.T, api *fakeAPI, token, rate string, rec core.Recorder, runner *core.ParseRunner) TenantConfig {
	t.Helper()
	return TenantConfig{
		Spec: petstore(t),
		Load: core.LoadOptions{Runner: runner},
		Select: core.Selection{Tools: map[model.OpKey]core.Override{
			"GET /pet/{petId}": {}, "DELETE /store/order/{orderId}": {},
		}},
		Server: core.ServerConfig{
			Mode: "confirm-writes", Endpoint: api.URL, Credentials: bearer(token),
			RateLimit: rate, Recorder: rec, Network: core.NetworkOptions{AllowPrivate: true},
		},
	}
}

func newGateway(t *testing.T, tenants map[string]TenantConfig) *httptest.Server {
	t.Helper()
	g, err := New(t.Context(), tenants)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { _ = g.Close() })
	ts := httptest.NewServer(g)
	t.Cleanup(ts.Close)
	return ts
}

// connect opens an MCP session at url whose user accepts every
// confirmation; asked counts the confirmations this session was asked for.
func connect(t *testing.T, url string, asked *atomic.Int32) *mcp.ClientSession {
	t.Helper()
	opts := &mcp.ClientOptions{
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked.Add(1)
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm": true}}, nil
		},
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, opts).
		Connect(t.Context(), &mcp.StreamableClientTransport{Endpoint: url}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, p *mcp.CallToolParams) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(t.Context(), p)
	if err != nil {
		t.Fatalf("CallTool %s: %v", p.Name, err)
	}
	return res
}

func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// Two tenants on one gateway share nothing: each upstream sees only its own
// token, each rate limit is its own, each tenant's confirmations go to its
// own session, and each Recorder gets only its own calls.
func TestGatewayTenantsIsolated(t *testing.T) {
	apiA, apiB := newFakeAPI(t), newFakeAPI(t)
	recA, recB := &records{}, &records{}
	ts := newGateway(t, map[string]TenantConfig{
		"a": tenant(t, apiA, "test-token-a", "2/min", recA, nil),
		"b": tenant(t, apiB, "test-token-b", "5/min", recB, nil),
	})
	var askedA, askedB atomic.Int32
	a, b := connect(t, ts.URL+"/a/mcp", &askedA), connect(t, ts.URL+"/b/mcp", &askedB)
	getPet := func(id int) *mcp.CallToolParams {
		return &mcp.CallToolParams{Name: "getPetById", Arguments: map[string]any{"petId": id}}
	}
	deleteOrder := func(id int) *mcp.CallToolParams {
		return &mcp.CallToolParams{Name: "deleteOrder", Arguments: map[string]any{"orderId": id}}
	}

	// A spends its 2/min: a confirmed write and a read; the next is refused.
	for _, p := range []*mcp.CallToolParams{deleteOrder(1), getPet(1)} {
		if res := call(t, a, p); res.IsError {
			t.Fatalf("A %s: %s", p.Name, text(res))
		}
	}
	if res := call(t, a, getPet(1)); !res.IsError || !strings.Contains(text(res), "rate limit") {
		t.Errorf("A's third call wasn't rate limited: %s", text(res))
	}
	// B's 5/min is untouched by A's, and is B's own: the sixth is refused.
	for _, p := range []*mcp.CallToolParams{getPet(2), getPet(2), getPet(2), getPet(2), deleteOrder(2)} {
		if res := call(t, b, p); res.IsError {
			t.Fatalf("B %s after A's budget ran out: %s", p.Name, text(res))
		}
	}
	if res := call(t, b, getPet(2)); !res.IsError || !strings.Contains(text(res), "rate limit") {
		t.Errorf("B's sixth call wasn't rate limited: %s", text(res))
	}

	if askedA.Load() != 1 || askedB.Load() != 1 {
		t.Errorf("confirmations asked: A %d, B %d; want 1 each, to its own session", askedA.Load(), askedB.Load())
	}
	if got := apiA.seen(); !slices.Equal(got, []string{"Bearer test-token-a", "Bearer test-token-a"}) {
		t.Errorf("A's upstream saw %q", got)
	}
	if got := apiB.seen(); len(got) != 5 || slices.ContainsFunc(got, func(s string) bool { return s != "Bearer test-token-b" }) {
		t.Errorf("B's upstream saw %q", got)
	}
	if got, want := recA.outcomes(), []string{"a/deleteOrder/ok", "a/getPetById/ok", "a/getPetById/rate_limited"}; !slices.Equal(got, want) {
		t.Errorf("A's recorder got %q, want %q", got, want)
	}
	wantB := []string{"b/getPetById/ok", "b/getPetById/ok", "b/getPetById/ok", "b/getPetById/ok", "b/deleteOrder/ok", "b/getPetById/rate_limited"}
	if got := recB.outcomes(); !slices.Equal(got, wantB) {
		t.Errorf("B's recorder got %q, want %q", got, wantB)
	}
}

// Only /{tenant}/mcp, exactly, reaches a tenant.
func TestGatewayRouting(t *testing.T) {
	ts := newGateway(t, map[string]TenantConfig{"a": tenant(t, newFakeAPI(t), "test-token-a", "", nil, nil)})
	for _, p := range []string{"/ab/mcp", "/b/mcp", "/a/mcp/", "/a/mcpx", "/a", "/a%2Fmcp", "/A/mcp"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL+p, strings.NewReader("{}"))
		if err != nil {
			t.Fatal(err)
		}
		res, err := ts.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: status %d, want 404", p, res.StatusCode)
		}
	}
}

// Every tenant's spec is parsed in the parse child, never in the gateway.
func TestGatewayLoadsThroughChild(t *testing.T) {
	count := filepath.Join(t.TempDir(), "count")
	runner := &core.ParseRunner{Exe: os.Args[0], Env: []string{countEnv + "=" + count}}
	api := newFakeAPI(t)
	newGateway(t, map[string]TenantConfig{
		"a": tenant(t, api, "test-token-a", "", nil, runner),
		"b": tenant(t, api, "test-token-b", "", nil, runner),
		"c": tenant(t, api, "test-token-c", "", nil, runner),
	})
	b, err := os.ReadFile(count) // #nosec G304 -- the test's own temp file
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(b), "\n"); n != 3 {
		t.Errorf("%d parse children for 3 tenants", n)
	}
}

// A tenant name is one URL path segment; anything else is refused.
func TestGatewayRefusesBadTenantName(t *testing.T) {
	api := newFakeAPI(t)
	for _, name := range []string{"", ".", "..", "a/b", "A", "a b", "a%2f"} {
		if _, err := New(t.Context(), map[string]TenantConfig{name: tenant(t, api, "test-token-a", "", nil, nil)}); err == nil {
			t.Errorf("New accepted tenant name %q", name)
		}
	}
}
