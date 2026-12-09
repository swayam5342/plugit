package core_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/internal/httpx"
	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/isolate"
	"github.com/swayam5342/plugit/core/internal/oauth"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/internal/protocol/graphql"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/openapi"
	"github.com/swayam5342/plugit/core/model"
)

// countEnv names a file each parse child appends a line to, so a test can
// count the children a runner started.
const countEnv = "CORE_TEST_PARSE_COUNT"

// childEnv is isolate's parse-child marker. Set in a parent, it makes every
// child parse fail with ErrNoChildHook: a parse that succeeds anyway ran in
// this process.
const childEnv = "PLUGIT_PARSE_CHILD"

// TestMain runs the hook first, as every embedder's main must: the test
// binary re-executed by Load is a parse child.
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
	b, err := os.ReadFile(filepath.Join("..", "testdata", "specs", "petstore3.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// countingRunner re-executes the test binary and counts its children.
func countingRunner(t *testing.T) (*core.ParseRunner, func() int) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "count")
	return &core.ParseRunner{Exe: os.Args[0], Env: []string{countEnv + "=" + f}}, func() int {
		b, err := os.ReadFile(f) // #nosec G304 -- the test's own temp file
		if errors.Is(err, os.ErrNotExist) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(b), "\n")
	}
}

func TestLoadUsesChildByDefault(t *testing.T) {
	data := petstore(t)
	r, count := countingRunner(t)
	m, err := core.Load(t.Context(), data, core.LoadOptions{Runner: r})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(m.Tools) == 0 || count() != 1 {
		t.Fatalf("Load parsed %d tools in %d children, want some tools in 1 child", len(m.Tools), count())
	}
	// With the marker set here, a child parse fails: LoadOptions{} (and a
	// zero ParseRunner) took the child path, not this process.
	t.Setenv(childEnv, "1")
	for name, o := range map[string]core.LoadOptions{"zero": {}, "zero runner": {Runner: &core.ParseRunner{}}} {
		if _, err := core.Load(t.Context(), data, o); !errors.Is(err, core.ErrNoChildHook) {
			t.Errorf("%s: Load = %v, want ErrNoChildHook (parsed in the child)", name, err)
		}
	}
}

func TestLoadTrustedInProcess(t *testing.T) {
	data := petstore(t)
	r, count := countingRunner(t)
	child, err := core.Load(t.Context(), data, core.LoadOptions{Runner: r, Prefix: "pets"})
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(childEnv, "1") // a child parse would fail now
	m, err := core.Load(t.Context(), data, core.LoadOptions{Trusted: true, Runner: r, Prefix: "pets"})
	if err != nil {
		t.Fatalf("trusted Load: %v", err)
	}
	if count() != 1 {
		t.Errorf("trusted Load started a child (%d children)", count()-1)
	}
	a, _ := json.Marshal(child)
	b, _ := json.Marshal(m)
	if !bytes.Equal(a, b) {
		t.Error("the in-process manifest differs from the child's")
	}
}

// load parses the pinned Petstore in process (trusted pinned input).
func load(t *testing.T) *model.Manifest {
	t.Helper()
	m, err := core.Load(t.Context(), petstore(t), core.LoadOptions{Trusted: true})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// selectAll lists every key of m.
func selectAll(t *testing.T, m *model.Manifest) core.Selected {
	t.Helper()
	sel := core.Selection{Tools: map[model.OpKey]core.Override{}}
	for _, tl := range m.Tools {
		sel.Tools[tl.Key] = core.Override{}
	}
	s, err := core.Select(m, sel, "")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// upstream is a fake API on loopback that counts its requests.
func upstream(t *testing.T, h http.HandlerFunc) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	if h == nil {
		h = func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{"id":1}`)
		}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { n.Add(1); h(w, r) }))
	t.Cleanup(srv.Close)
	return srv, &n
}

type staticCred core.Credential

func (c staticCred) Credential(context.Context) (core.Credential, error) {
	return core.Credential(c), nil
}

func newServer(t *testing.T, cfg core.ServerConfig) *core.Server {
	t.Helper()
	srv, err := core.NewServer(t.Context(), cfg)
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv
}

// connect serves srv on a pipe pair and connects an MCP client to it.
func connect(t *testing.T, srv *core.Server) (*mcp.ClientSession, <-chan error) {
	t.Helper()
	ctx := t.Context()
	cr, sw := io.Pipe()
	sr, cw := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- srv.ServeStdio(ctx, sr, sw) }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil).
		Connect(ctx, &mcp.IOTransport{Reader: cr, Writer: cw}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close(); _ = sw.Close() })
	return cs, done
}

func listTools(t *testing.T, cs *mcp.ClientSession) []*mcp.Tool {
	t.Helper()
	var all []*mcp.Tool
	params := &mcp.ListToolsParams{}
	for {
		page, err := cs.ListTools(t.Context(), params)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, page.Tools...)
		if page.NextCursor == "" {
			return all
		}
		params = &mcp.ListToolsParams{Cursor: page.NextCursor}
	}
}

func callText(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("CallTool %s: %v", name, err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

func TestNewServerSafeDefaults(t *testing.T) {
	m := load(t)
	sel := selectAll(t, m)
	api, hits := upstream(t, nil)

	t.Run("read-only and private refused", func(t *testing.T) {
		cs, _ := connect(t, newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Endpoint: api.URL}))
		for _, tl := range listTools(t, cs) {
			if !tl.Annotations.ReadOnlyHint {
				t.Errorf("zero Mode lists write tool %s", tl.Name)
			}
		}
		text, isErr := callText(t, cs, "getPetById", map[string]any{"petId": 1})
		if !isErr || !strings.Contains(text, "blocked") || hits.Load() != 0 {
			t.Errorf("call to a loopback endpoint = %q (isError %v, %d upstream hits), want blocked before any request", text, isErr, hits.Load())
		}
	})
	t.Run("AllowPrivate reaches it", func(t *testing.T) {
		cs, _ := connect(t, newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Endpoint: api.URL,
			Network: core.NetworkOptions{AllowPrivate: true}}))
		if text, isErr := callText(t, cs, "getPetById", map[string]any{"petId": 1}); isErr || hits.Load() != 1 {
			t.Errorf("with AllowPrivate: %q (isError %v, %d hits)", text, isErr, hits.Load())
		}
	})
	t.Run("credentials over plain http refused", func(t *testing.T) {
		for name, cfg := range map[string]core.ServerConfig{
			"credential":   {Credentials: staticCred{Type: "bearer", Secret: "test-token-123"}},
			"secret fixed": {Fixed: []core.Fixed{{Name: "key", Value: "test-token-123", Secret: true}}},
		} {
			cfg.Manifest, cfg.Selected, cfg.Endpoint = m, sel, "http://api.example.test"
			_, err := core.NewServer(t.Context(), cfg)
			if err == nil || !strings.Contains(err.Error(), "https") || strings.Contains(err.Error(), "test-token-123") {
				t.Errorf("%s over http: err = %v, want a refusal asking for https (and no secret)", name, err)
			}
			cfg.Network.AllowInsecure = true
			srv, err := core.NewServer(t.Context(), cfg)
			if err != nil {
				t.Errorf("%s over http with AllowInsecure: %v", name, err)
				continue
			}
			_ = srv.Close()
		}
	})
}

func TestServeStdioToolsListMatchesGolden(t *testing.T) {
	m := load(t)
	cs, _ := connect(t, newServer(t, core.ServerConfig{
		Name: "plugit-golden", Version: "test", Manifest: m, Selected: selectAll(t, m),
		Mode: "full", Endpoint: "https://rest.example.test",
	}))
	got, err := json.Marshal(listTools(t, cs))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("..", "testdata", "golden", "toolslist", "petstore3.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("the facade's Petstore tools/list differs from testdata/golden/toolslist/petstore3.json")
	}
}

// Q2: Handler is the bare Streamable HTTP endpoint. Authentication, TLS and
// any origin policy are the embedder's: a request from any Origin, with no
// Authorization, is served. (The go-sdk's own DNS-rebinding check, which
// refuses a non-loopback Host on a loopback listener, stays on: it is a safe
// default the facade doesn't turn off.)
func TestHandlerHasNoLoopbackGuard(t *testing.T) {
	m := load(t)
	srv := newServer(t, core.ServerConfig{Manifest: m, Selected: selectAll(t, m), Endpoint: "https://rest.example.test"})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	body := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"c","version":"1"}}}`
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, ts.URL, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Errorf("status %d (%s), want 200: Handler has no network policy of its own", resp.StatusCode, b)
	}
}

func TestServerCloseStopsBackgroundWork(t *testing.T) {
	m := load(t)
	sel := selectAll(t, m)
	api, _ := upstream(t, nil)
	settle := func() int {
		runtime.GC()
		return runtime.NumGoroutine()
	}
	waitBaseline := func(t *testing.T, base int) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for settle() > base {
			if time.Now().After(deadline) {
				buf := make([]byte, 1<<20)
				t.Fatalf("%d goroutines, baseline %d:\n%s", runtime.NumGoroutine(), base, buf[:runtime.Stack(buf, true)])
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	// An OAuth credential: its token client's connections must close too.
	tokens, tokenHits := upstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"test-token-123","token_type":"bearer","expires_in":3600}`)
	})
	net := core.NetworkOptions{AllowPrivate: true}
	cfg := core.ServerConfig{Manifest: m, Selected: sel, Endpoint: api.URL, Network: net,
		Credentials: core.OAuthCredentials(core.OAuthConfig{Flow: "client_credentials", TokenURL: tokens.URL + "/token",
			ClientID: "c", ClientSecret: "test-secret-123", Network: net})}

	for _, stop := range []string{"Close", "cancel"} {
		t.Run(stop, func(t *testing.T) {
			base := settle()
			ctx, cancel := context.WithCancel(t.Context())
			srv, err := core.NewServer(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			cs, done := connect(t, srv)
			before := tokenHits.Load()
			if text, isErr := callText(t, cs, "getPetById", map[string]any{"petId": 1}); isErr || tokenHits.Load() != before+1 {
				t.Fatalf("call: %s (token requests %d)", text, tokenHits.Load()-before)
			}
			if stop == "Close" {
				if err := srv.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				cancel()
			}
			select {
			case err := <-done:
				t.Logf("ServeStdio returned %v", err)
			case <-time.After(10 * time.Second):
				t.Fatal("ServeStdio did not return after " + stop)
			}
			if err := srv.Close(); err != nil {
				t.Errorf("a second Close: %v", err)
			}
			if err := srv.ServeStdio(t.Context(), strings.NewReader(""), io.Discard); err == nil {
				t.Error("ServeStdio after stop: want an error")
			}
			rec := httptest.NewRecorder()
			srv.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/", strings.NewReader("{}")))
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("Handler after stop: status %d, want 503", rec.Code)
			}
			_ = cs.Close()
			cancel()
			waitBaseline(t, base)
		})
	}
}

// refusingStore fails every refresh as a save failure, without a grant.
type refusingStore struct{}

func (refusingStore) Refresh(context.Context, func(string) (string, error)) error {
	return fmt.Errorf("%w: disk full", core.ErrRefreshSave)
}

func TestFacadeErrorsMatchInternal(t *testing.T) {
	ctx := t.Context()
	data := petstore(t)
	m := load(t)
	sel := selectAll(t, m)
	invoke := func(endpoint string, net core.NetworkOptions, cred core.CredentialSource) error {
		_, err := core.Invoke(ctx, core.ServerConfig{Manifest: m, Selected: sel, Endpoint: endpoint, Network: net, Credentials: cred},
			"getPetById", map[string]any{"petId": 1}, core.InvokeOptions{})
		return err
	}
	plain, _ := upstream(t, nil)
	other, _ := upstream(t, nil)
	away, _ := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+r.URL.Path, http.StatusFound) // #nosec G710 -- a fake upstream redirecting on purpose
	})
	loop, _ := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, r.URL.Path, http.StatusFound) // #nosec G710 -- a fake upstream redirecting on purpose
	})
	invalid := "openapi: 3.0.3\ninfo: {title: t, version: '1'}\npaths:\n  /e:\n    post:\n      requestBody:\n        content:\n          application/json: 5\n      responses: {}\n"
	grpc := &model.Manifest{Protocol: model.GRPC, Tools: []model.Tool{{Key: "grpc a.v1.S/M", Name: "m", GRPC: &model.GRPCOp{Service: "a.v1.S", Method: "M"}}}}

	for _, tc := range []struct {
		name          string
		public, inner error
		err           func() error
	}{
		{"unsupported format", core.ErrUnsupportedFormat, ingest.ErrUnsupportedFormat, func() error {
			_, err := core.Load(ctx, data, core.LoadOptions{Format: "nope"})
			return err
		}},
		{"invalid spec", core.ErrInvalidSpec, openapi.ErrInvalidSpec, func() error {
			_, err := core.Load(ctx, []byte(invalid), core.LoadOptions{})
			return err
		}},
		{"unsupported spec (REST)", core.ErrUnsupportedSpec, openapi.ErrUnsupportedSpec, func() error {
			_, err := core.Load(ctx, []byte(`{"openapi":"4.0.0","info":{"title":"t","version":"1"},"paths":{}}`), core.LoadOptions{})
			return err
		}},
		{"unsupported spec (GraphQL)", core.ErrUnsupportedSpec, graphql.ErrUnsupportedSpec, func() error {
			_, err := core.Load(ctx, []byte("type {"), core.LoadOptions{Format: "graphql-sdl"})
			return err
		}},
		{"parse timeout", core.ErrParseTimeout, isolate.ErrParseTimeout, func() error {
			_, err := core.Load(ctx, data, core.LoadOptions{Runner: &core.ParseRunner{Timeout: time.Nanosecond}})
			return err
		}},
		{"parser crashed", core.ErrParserCrashed, isolate.ErrParserCrashed, func() error {
			_, err := core.Load(ctx, data, core.LoadOptions{Runner: &core.ParseRunner{MaxOutput: 8}})
			return err
		}},
		{"no child hook", core.ErrNoChildHook, isolate.ErrNoChildHook, func() error {
			// The test binary without the hook's argument runs no test and
			// prints PASS: a host that skipped the hook.
			_, err := core.Load(ctx, data, core.LoadOptions{Runner: &core.ParseRunner{Exe: os.Args[0], Args: []string{"-test.run=^$"}}})
			return err
		}},
		{"protocol unsupported", core.ErrProtocolUnsupported, model.ErrProtocolUnsupported, func() error {
			s, err := core.Select(grpc, core.Selection{Tools: map[model.OpKey]core.Override{"grpc a.v1.S/M": {}}}, "")
			if err != nil {
				return err
			}
			_, err = core.NewServer(ctx, core.ServerConfig{Manifest: grpc, Selected: s, Endpoint: "https://api.example.test"})
			return err
		}},
		{"refresh save", core.ErrRefreshSave, oauth.ErrRefreshSave, func() error {
			return invoke("https://api.example.test", core.NetworkOptions{},
				core.OAuthCredentials(core.OAuthConfig{Flow: "device_code", TokenURL: "https://auth.example.test/token", DeviceURL: "https://auth.example.test/device", ClientID: "c", Store: refusingStore{}}))
		}},
		{"no refresh token", core.ErrNoRefreshToken, oauth.ErrNoRefreshToken, func() error {
			return invoke("https://api.example.test", core.NetworkOptions{},
				core.OAuthCredentials(core.OAuthConfig{Flow: "device_code", TokenURL: "https://auth.example.test/token", DeviceURL: "https://auth.example.test/device", ClientID: "c"}))
		}},
		{"invalid policy", core.ErrInvalidPolicy, policy.ErrInvalid, func() error { return core.CheckMode("yolo") }},
		{"private address", core.ErrPrivateAddress, httpx.ErrBlockedAddress, func() error {
			return invoke(plain.URL, core.NetworkOptions{}, nil)
		}},
		{"redirect blocked", core.ErrRedirectBlocked, httpx.ErrRedirectBlocked, func() error {
			return invoke(away.URL, core.NetworkOptions{AllowPrivate: true}, nil)
		}},
		{"too many redirects", core.ErrTooManyRedirects, httpx.ErrTooManyRedirects, func() error {
			return invoke(loop.URL, core.NetworkOptions{AllowPrivate: true}, nil)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.err()
			if !errors.Is(err, tc.public) || !errors.Is(err, tc.inner) {
				t.Errorf("err = %v, want errors.Is the public %q and the internal %q", err, tc.public, tc.inner)
			}
		})
	}
}
