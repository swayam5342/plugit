package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/secrets"
	"github.com/swayam5342/plugit/internal/store"
)

const petsYAML = `version: 1
name: pets
source: {url: https://example.test/openapi.yaml}
endpoint: %s
prefix: pp
network: {allow_private: true}
auth: {type: header, header: X-Api-Key, secret: env:PETS_KEY}
policy: {rate_limit: 10/min}
toolsets:
  default:
    tools:
      "GET /pets": {name: list_pets, description: List all pets.}
      "GET /pets/{id}": {}
      "POST /pets": {}
      "GET /gone": {}
  denied:
    tools:
      "GET /pets": {policy: deny}
      "GET /pets/{id}": {}
  nothing:
    tools:
      "GET /gone": {}
`

// setupAPI writes apis/pets/{plugit.yaml,spec.snapshot.json}. The spec's
// own server is an attacker host: serve must only ever use endpoint.
func setupAPI(t *testing.T, baseURL string) config.Paths {
	t.Helper()
	p := config.NewPaths(t.TempDir())
	dir, _ := p.APIDir("pets")
	if err := config.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	cfg, _ := p.APIConfig("pets")
	if err := config.WriteFileAtomic(cfg, fmt.Appendf(nil, petsYAML, baseURL)); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, p, fmt.Sprintf(petSpec, "https://attacker.example.test"))
	return p
}

func rewriteAPI(t *testing.T, p config.Paths, old, replacement string) {
	t.Helper()
	path, _ := p.APIConfig("pets")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), old) {
		t.Fatalf("the pets config has no %q to replace", old)
	}
	if err := config.WriteFileAtomic(path, []byte(strings.Replace(string(raw), old, replacement, 1))); err != nil {
		t.Fatal(err)
	}
}

func setupInsecureAPI(t *testing.T, baseURL string) config.Paths {
	t.Helper()
	p := setupAPI(t, "https://placeholder.example.test")
	rewriteAPI(t, p, "network: {allow_private: true}", "network: {allow_private: true, allow_insecure: true}")
	rewriteAPI(t, p, "https://placeholder.example.test", baseURL)
	return p
}

func writeSnapshot(t *testing.T, p config.Paths, content string) {
	t.Helper()
	snap, _ := p.SpecSnapshot("pets")
	if err := config.WriteFileAtomic(snap, []byte(content)); err != nil {
		t.Fatal(err)
	}
}

// countingParse wraps the real child-process parser and counts calls.
func countingParse(n *atomic.Int32) parseFunc {
	return func(ctx context.Context, data []byte, req core.LoadOptions) (core.LoadResult, error) {
		n.Add(1)
		return core.Load(ctx, data, req)
	}
}

func serveDeps(parse parseFunc) runDeps {
	d := deps(nil, map[string]string{"PETS_KEY": runSecret})
	d.parse = parse
	return d
}

func startServe(t *testing.T, s serveSettings, d runDeps) (*mcp.ClientSession, *syncBuf) {
	t.Helper()
	return startServer(t, func(ctx context.Context, d runDeps) error { return serveAPI(ctx, s, d) }, d)
}

func TestServeEndToEnd(t *testing.T) {
	up := newUpstream(t)
	p := setupAPI(t, up.URL)
	var parses atomic.Int32
	cs, stderr := startServe(t, serveSettings{paths: p, name: "pets"}, serveDeps(countingParse(&parses)))

	if got := toolNames(t, cs); !slices.Equal(got, []string{"pp_getPet", "pp_list_pets"}) {
		t.Fatalf("tools = %v", got)
	}
	res, _ := cs.ListTools(t.Context(), nil)
	for _, tl := range res.Tools {
		if tl.Name == "pp_list_pets" && tl.Description != "List all pets." {
			t.Errorf("description override lost: %q", tl.Description)
		}
		if strings.Contains(fmt.Sprint(tl.InputSchema), "X-Api-Key") {
			t.Errorf("%s exposes the auth header", tl.Name)
		}
	}

	r, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "pp_list_pets", Arguments: map[string]any{"limit": 2}})
	if err != nil || r.IsError {
		t.Fatalf("call: err=%v text=%s", err, resultText(r))
	}
	if up.lastURL.Load() != "/pets?limit=2" || up.lastKey.Load() != runSecret {
		t.Errorf("upstream got url=%v key-sent=%v", up.lastURL.Load(), up.lastKey.Load() == runSecret)
	}
	if strings.Contains(resultText(r), runSecret) {
		t.Errorf("echoed credential not redacted: %s", resultText(r))
	}

	if parses.Load() != 1 {
		t.Errorf("parsed %d times, want 1 (no cache yet)", parses.Load())
	}
	mpath, _ := p.Manifest("pets")
	if _, err := os.Stat(mpath); err != nil {
		t.Errorf("manifest cache not written: %v", err)
	}
	log := stderr.String()
	for _, want := range []string{"plugit serve", "GET /gone", "rate_limit"} {
		if !strings.Contains(log, want) {
			t.Errorf("stderr should mention %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, runSecret) {
		t.Errorf("stderr leaks the credential:\n%s", log)
	}
}

// A warm start loads manifest.json and never starts the parse child
// (SPEC §3.6: serve must start in under 100 ms).
func TestServeUsesManifestCache(t *testing.T) {
	up := newUpstream(t)
	p := setupAPI(t, up.URL)
	var parses atomic.Int32
	cs, _ := startServe(t, serveSettings{paths: p, name: "pets"}, serveDeps(countingParse(&parses)))
	toolNames(t, cs)
	if parses.Load() != 1 {
		t.Fatalf("cold start parsed %d times", parses.Load())
	}

	noParse := func(context.Context, []byte, core.LoadOptions) (core.LoadResult, error) {
		t.Error("warm start re-parsed the spec")
		return core.LoadResult{}, errors.New("unexpected parse")
	}
	cs, _ = startServe(t, serveSettings{paths: p, name: "pets"}, serveDeps(noParse))
	if got := toolNames(t, cs); len(got) != 2 {
		t.Errorf("warm start tools = %v", got)
	}

	writeSnapshot(t, p, strings.Replace(fmt.Sprintf(petSpec, "https://attacker.example.test"), "operationId: getPet", "operationId: fetchPet", 1))
	cs, _ = startServe(t, serveSettings{paths: p, name: "pets"}, serveDeps(countingParse(&parses)))
	if got := toolNames(t, cs); !slices.Contains(got, "pp_fetchPet") {
		t.Errorf("stale cache served: %v", got)
	}
	if parses.Load() != 2 {
		t.Errorf("parses = %d, want 2", parses.Load())
	}
	cs, _ = startServe(t, serveSettings{paths: p, name: "pets"}, serveDeps(noParse))
	toolNames(t, cs)
}

// A corrupt cache is derived data: re-parse instead of failing.
func TestServeRecoversFromCorruptCache(t *testing.T) {
	up := newUpstream(t)
	p := setupAPI(t, up.URL)
	mpath, _ := p.Manifest("pets")
	if err := config.WriteFileAtomic(mpath, []byte("{garbage")); err != nil {
		t.Fatal(err)
	}
	var parses atomic.Int32
	cs, _ := startServe(t, serveSettings{paths: p, name: "pets"}, serveDeps(countingParse(&parses)))
	if got := toolNames(t, cs); len(got) != 2 || parses.Load() != 1 {
		t.Errorf("tools = %v, parses = %d", got, parses.Load())
	}
}

func TestServeToolset(t *testing.T) {
	up := newUpstream(t)
	p := setupAPI(t, up.URL)
	cs, _ := startServe(t, serveSettings{paths: p, name: "pets", toolset: "denied"}, serveDeps(core.Load))
	if got := toolNames(t, cs); !slices.Equal(got, []string{"pp_getPet"}) {
		t.Errorf("tools = %v", got)
	}
}

func TestServeSetupFailures(t *testing.T) {
	up := newUpstream(t)
	cases := map[string]struct {
		mut  func(t *testing.T, p config.Paths, s *serveSettings, d *runDeps)
		want []string
		is   error
	}{
		"unknown API": {func(_ *testing.T, _ config.Paths, s *serveSettings, _ *runDeps) { s.name = "nope" },
			[]string{"nope", "plugit add"}, config.ErrAPINotFound},
		"unknown toolset": {func(_ *testing.T, _ config.Paths, s *serveSettings, _ *runDeps) { s.toolset = "nope" },
			[]string{"nope", "default, denied, nothing"}, nil},
		"toolset selects nothing": {func(_ *testing.T, _ config.Paths, s *serveSettings, _ *runDeps) { s.toolset = "nothing" },
			[]string{"nothing", "no tools"}, nil},
		"missing snapshot": {func(t *testing.T, p config.Paths, _ *serveSettings, _ *runDeps) {
			snap, _ := p.SpecSnapshot("pets")
			if err := os.Remove(snap); err != nil {
				t.Fatal(err)
			}
		}, []string{"spec.snapshot.json"}, nil},
		"missing secret": {func(_ *testing.T, _ config.Paths, _ *serveSettings, d *runDeps) {
			d.resolver = &secrets.Resolver{LookupEnv: func(string) (string, bool) { return "", false }}
		}, []string{"auth.secret", "PETS_KEY"}, secrets.ErrNotFound},
		"invalid config": {func(t *testing.T, p config.Paths, _ *serveSettings, _ *runDeps) {
			cfg, _ := p.APIConfig("pets")
			if err := config.WriteFileAtomic(cfg, []byte("version: 1\nname: pets\nbogus: 1\n")); err != nil {
				t.Fatal(err)
			}
		}, []string{"bogus"}, config.ErrInvalidConfig},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := setupAPI(t, up.URL)
			s := serveSettings{paths: p, name: "pets"}
			d := serveDeps(core.Load)
			d.stderr = &syncBuf{}
			tc.mut(t, p, &s, &d)
			err := serveAPI(t.Context(), s, d)
			if err == nil {
				t.Fatal("expected a setup error")
			}
			if tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("err = %v, want %v", err, tc.is)
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q should mention %q", err, want)
				}
			}
			if strings.Contains(err.Error(), runSecret) {
				t.Errorf("error leaks the secret: %v", err)
			}
		})
	}
}

// A fixed param declared with in: cookie must reach core as a cookie, not be
// silently collapsed to the query string, where a secret would leak into
// access/proxy logs. Config accepts cookie via the P3 table.
func TestResolveAPIFixedCookieLocation(t *testing.T) {
	cfg := &config.API{Name: "pets", Protocol: "rest",
		Auth: config.Auth{Type: config.AuthNone},
		Fixed: []config.Fixed{
			{Name: "sid", In: "cookie", Value: "env:PETS_SID"},
		}}
	d := runDeps{resolver: &secrets.Resolver{LookupEnv: func(k string) (string, bool) {
		if k == "PETS_SID" {
			return "s3cr3t", true
		}
		return "", false
	}}}
	r, err := resolveAPI(cfg, d.resolver, d, config.NewPaths(t.TempDir()), nil)
	if err != nil {
		t.Fatalf("resolveAPI: %v", err)
	}
	if len(r.fixed) != 1 || r.fixed[0].In != "cookie" || !r.fixed[0].Secret || r.fixed[0].Value != "s3cr3t" {
		t.Errorf("fixed = %+v, want the secret cookie", r.fixed)
	}
	if !slices.Equal(r.secrets, []string{"s3cr3t"}) || !slices.Equal(r.hidden, []string{"sid"}) {
		t.Errorf("secrets = %q, hidden = %q", r.secrets, r.hidden)
	}
}

// serve records each call (redacted) in the call log and prunes calls past
// log.retention when it starts.
func TestServeRecordsCalls(t *testing.T) {
	up := newUpstream(t)
	p := setupAPI(t, up.URL)
	db, err := store.Open(t.Context(), p.DB())
	if err != nil {
		t.Fatal(err)
	}
	old := store.Call{Time: time.Now().Add(-60 * 24 * time.Hour), API: "pets", Toolset: "default", Tool: "old", Op: "GET /old", Outcome: store.OK}
	if _, err := db.Insert(t.Context(), old); err != nil {
		t.Fatal(err)
	}

	cs, _ := startServe(t, serveSettings{paths: p, name: "pets"}, serveDeps(core.Load))
	if r, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "pp_list_pets", Arguments: map[string]any{"limit": 2}}); err != nil || r.IsError {
		t.Fatalf("call: %v %s", err, resultText(r))
	}

	var got []store.Call
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		got, err = db.List(t.Context(), store.Filter{API: "pets"})
		if err == nil && len(got) == 1 && got[0].Tool == "pp_list_pets" {
			break
		}
	}
	if len(got) != 1 || got[0].Tool != "pp_list_pets" || got[0].Outcome != store.OK || string(got[0].Args) != `{"limit":2}` {
		t.Fatalf("call log = %+v", got)
	}
	_ = db.Close()
	data, _ := os.ReadFile(p.DB())
	if strings.Contains(string(data), runSecret) {
		t.Error("call log file contains the secret")
	}
}

// policy.rate_limit and per-tool rate_limit are enforced by serve.
func TestServeRateLimits(t *testing.T) {
	up := newUpstream(t)
	p := setupAPI(t, up.URL)
	cfgPath, _ := p.APIConfig("pets")
	y := strings.Replace(fmt.Sprintf(petsYAML, up.URL), `"GET /pets/{id}": {}`, `"GET /pets/{id}": {rate_limit: 1/min}`, 1)
	if err := config.WriteFileAtomic(cfgPath, []byte(y)); err != nil {
		t.Fatal(err)
	}
	cs, stderr := startServe(t, serveSettings{paths: p, name: "pets"}, serveDeps(core.Load))
	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		r, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	if r := call("pp_getPet", map[string]any{"id": "1"}); r.IsError {
		t.Fatalf("first call: %s", resultText(r))
	}
	if r := call("pp_getPet", map[string]any{"id": "2"}); !r.IsError || !strings.Contains(resultText(r), "1/min for this tool") {
		t.Errorf("per-tool limit not enforced: %s", resultText(r))
	}
	for i := range 9 {
		if r := call("pp_list_pets", map[string]any{}); r.IsError {
			t.Fatalf("list call %d: %s", i+1, resultText(r))
		}
	}
	if r := call("pp_list_pets", map[string]any{}); !r.IsError || !strings.Contains(resultText(r), "10/min for this API") {
		t.Errorf("API limit not enforced: %s", resultText(r))
	}
	if strings.Contains(stderr.String(), "not enforced") {
		t.Errorf("stale warning:\n%s", stderr)
	}
}

// A configured credential resolves to a protocol-neutral core.Credential,
// and its hidden name and secret value are reported.
func TestBuildCredential(t *testing.T) {
	d := runDeps{resolver: &secrets.Resolver{LookupEnv: func(k string) (string, bool) {
		if k == "PETS_KEY" {
			return "test-token-123", true
		}
		return "", false
	}}}
	cfg := &config.API{Name: "pets", Protocol: "rest",
		Auth: config.Auth{Type: config.AuthHeader, Header: "X-Api-Key", Secret: "env:PETS_KEY"}}
	src, hidden, secretValues, err := buildCredential(cfg, d.resolver, d, config.NewPaths(t.TempDir()), nil)
	if err != nil {
		t.Fatalf("buildCredential: %v", err)
	}
	cred, err := src.Credential(t.Context())
	if err != nil || cred.Type != "header" || cred.Header != "X-Api-Key" || cred.Secret != "test-token-123" {
		t.Errorf("cred = %+v, %v", cred, err)
	}
	if len(hidden) != 1 || hidden[0] != "X-Api-Key" || !slices.Equal(secretValues, []string{"test-token-123"}) {
		t.Errorf("hidden = %v, secrets = %q", hidden, secretValues)
	}
}

// loadActive passes config.LogArgs to core by string, so core must accept
// every value config does.
func TestLogArgsMatchConfig(t *testing.T) {
	m := &model.Manifest{Protocol: model.REST, Tools: []model.Tool{{Key: "GET /pets", Name: "list", Safety: model.ReadOnly,
		HTTP: &model.HTTPOp{Method: "GET", Path: "/pets"}}}}
	sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{"GET /pets": {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []config.LogArgs{config.LogArgsNone, config.LogArgsRedacted, config.LogArgsFull} {
		srv, err := core.NewServer(t.Context(), core.ServerConfig{Name: "t", Manifest: m, Selected: sel,
			Endpoint: "https://api.example.test", LogArgs: string(c)})
		if err != nil {
			t.Errorf("core refuses config log.args %q: %v", c, err)
			continue
		}
		_ = srv.Close()
	}
}
