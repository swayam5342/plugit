package core_test

// This file is an embedder: it uses every export of core and core/model
// and imports nothing else of plugit (TestSurfaceCoversEveryExport checks
// both). Keep it self-contained: it is type-checked alone.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
)

type embedderCreds struct{}

func (embedderCreds) Credential(context.Context) (core.Credential, error) {
	return core.Credential{Type: "header", Header: "X-Api-Key", Param: "", Secret: "test-token-123", Token: nil, Unauthorized: nil, Extra: nil}, nil
}

type embedderStore struct{}

func (embedderStore) Refresh(_ context.Context, fn func(current string) (string, error)) error {
	_, err := fn("")
	return err
}

type embedderRecorder struct{ got chan core.CallRecord }

func (r embedderRecorder) Record(c core.CallRecord) {
	select {
	case r.got <- c:
	default:
	}
}

var (
	_ core.CredentialSource = embedderCreds{}
	_ core.RefreshStore     = embedderStore{}
	_ core.Recorder         = embedderRecorder{}
)

// embedderMain is how an embedder's main starts (not run here: it would
// read this test's stdin).
func embedderMain() {
	if core.IsParseChild() {
		os.Exit(core.RunParseChild())
	}
}

func TestSurface(t *testing.T) {
	_ = embedderMain
	ctx := t.Context()
	data, err := os.ReadFile(filepath.Join("..", "testdata", "specs", "petstore3.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := core.Load(ctx, data, core.LoadOptions{
		Format: "openapi", Prefix: "", AllowUnsafePaths: false,
		SelectionDepth: 0, MaxFields: 0, ResponseFields: nil, Endpoint: "",
		Trusted: false, Runner: &core.ParseRunner{Exe: "", Args: nil, Env: nil, Timeout: time.Minute, MaxOutput: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	key := model.NewOpKey("GET", "/pet/{petId}")
	var sel core.Selected
	sel, err = core.Select(m, core.Selection{
		Tools: map[model.OpKey]core.Override{key: {Name: "pet", Description: "Get one pet.", Policy: "allow",
			RateLimit: "10/min", ResponseFields: []string{"id"}, LintIgnore: []string{"L017"}}},
		IncludeTags: nil, Methods: nil, Safety: nil,
	}, "")
	if err != nil || len(sel.Tools()) != 1 || len(sel.Missing()) != 0 {
		t.Fatalf("Select = %d tools, %d missing, %v", len(sel.Tools()), len(sel.Missing()), err)
	}

	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Api-Key") != "test-token-123" {
			http.Error(w, "no key", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":7,"name":"rex"}`)
	}))
	t.Cleanup(api.Close)
	rec := embedderRecorder{got: make(chan core.CallRecord, 1)}
	cfg := core.ServerConfig{
		Name: "pets", Version: "1.0.0", API: "pets", Toolset: "default",
		Manifest: m, Selected: sel, Mode: "read-only", Endpoint: api.URL,
		Credentials: embedderCreds{},
		Fixed:       []core.Fixed{{Name: "tenant", In: "header", Value: "acme", Secret: false}},
		Network:     core.NetworkOptions{AllowPrivate: true, AllowInsecure: false, Timeout: 5 * time.Second, MaxResponseBytes: 1 << 16},
		RateLimit:   "100/min", Recorder: rec, LogArgs: "redacted", LogPreview: true,
		Now: time.Now, Logger: nil,
	}
	var res core.Result
	if res, err = core.Invoke(ctx, cfg, "pet", map[string]any{"petId": 7}); err != nil || res.IsError || !strings.Contains(res.Text, `"id": 7`) || strings.Contains(res.Text, "rex") || res.Code == "" {
		t.Fatalf("Invoke = %+v, %v", res, err)
	}

	var srv *core.Server
	srv, err = core.NewServer(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if srv.Handler() == nil {
		t.Error("no Handler")
	}
	if err := srv.ServeStdio(ctx, strings.NewReader(""), io.Discard); err != nil && !errors.Is(err, io.EOF) {
		t.Logf("ServeStdio on an empty stream: %v", err)
	}
	if err := srv.Close(); err != nil {
		t.Error(err)
	}

	oauth := core.OAuthCredentials(core.OAuthConfig{Flow: "device_code", TokenURL: "https://auth.example.test/token", DeviceURL: "",
		ClientID: "client", ClientSecret: "", Scopes: nil, Store: embedderStore{}, Network: core.NetworkOptions{}, Logger: nil})
	if c, err := oauth.Credential(ctx); err != nil || c.Token == nil || c.Unauthorized == nil {
		t.Errorf("OAuthCredentials = %+v, %v", c, err)
	}

	tool := sel.Tools()[0]
	var f core.Finding
	for _, f = range core.Lint(core.LintInput{Tools: m.Tools, Selection: map[string]core.Selection{"default": {Tools: map[model.OpKey]core.Override{key: {}}}},
		Prefix: "", Mode: "", HasCredential: true, Endpoint: api.URL, AllowInsecure: false, Ignore: nil, Hidden: []string{"tenant"},
		Unsupported: m.Unsupported}) {
		if f.Rule == "" || f.Severity == "" || f.Message == "" {
			t.Errorf("a finding without rule, severity or message: %+v", f)
		}
		_, _, _ = f.Toolset, f.Tool, f.Name
	}
	if core.EstimateTokens(sel, []string{"tenant"}) <= 0 || len(core.InputSchema(tool, nil)) == 0 {
		t.Error("no token estimate or input schema")
	}
	if badge, target := core.Describe(tool); badge != "GET" || target != "/pet/{petId}" {
		t.Errorf("Describe = %q %q", badge, target)
	}
	d := core.Diff(m, m)
	changes, fieldErrs := diffParts(d)
	if len(changes) != 0 || len(fieldErrs) != 0 || d.ServersChanged || len(d.ServersBefore) != len(d.ServersAfter) {
		t.Errorf("a manifest differs from itself: %+v", d)
	}
	for _, c := range changes {
		_, _, _, _ = c.Key, c.Old, c.New, c.What
	}
	for _, fe := range fieldErrs {
		_, _, _ = fe.Toolset, fe.Key, fe.Err
	}
	select {
	case c := <-rec.got:
		_, _, _, _, _, _, _, _, _, _, _, _ = c.Time, c.API, c.Toolset, c.Tool, c.Op, c.Outcome, c.Code, c.Duration, c.Bytes, c.Args, c.Preview, c.Error
	default: // Invoke records nothing, and the server served no call
	}

	for _, e := range []error{core.ErrUnsupportedFormat, core.ErrInvalidSpec, core.ErrUnsupportedSpec, core.ErrParseTimeout,
		core.ErrParserCrashed, core.ErrNoChildHook, core.ErrProtocolUnsupported, core.ErrRefreshSave,
		core.ErrPrivateAddress, core.ErrRedirectBlocked, core.ErrTooManyRedirects, model.ErrProtocolUnsupported} {
		if e == nil || !errors.Is(e, e) {
			t.Errorf("sentinel %v", e)
		}
	}
	surfaceModel(t)
}

func diffParts(d core.ManifestDiff) ([]core.OpChange, []core.FieldError) {
	return append(append(d.Added, d.Removed...), d.Changed...), d.FieldErrors
}

// surfaceModel uses every export of core/model.
func surfaceModel(t *testing.T) {
	for _, p := range model.Protocols() {
		_, _, _, _ = model.KnownProtocol(p), model.ConfigSection(p), model.MethodsFilterAllowed(p), model.AuthTypes(p)
		_, _, _ = model.AuthTypeAllowed(p, "bearer"), model.BindingAllowed(p, "query"), model.FixedInAllowed(p, "header")
		_ = model.KeyValid(p, model.NewOpKey("GET", "/pets"))
	}
	var protos = []model.Protocol{model.REST, model.GraphQL, model.GRPC}
	var safeties = []model.Safety{model.ReadOnly, model.Write, model.Destructive, model.SafetyForMethod("GET")}
	if s, ok := model.ParseSafety("write"); !ok || s != model.Write {
		t.Error("ParseSafety")
	}
	if s, _ := model.GraphQLSafety("mutation", "deleteUser"); s != model.Destructive {
		t.Errorf("GraphQLSafety = %v", s)
	}
	locs := []model.Location{model.InPath, model.InQuery, model.InHeader, model.InCookie, model.InBody, model.InBodyRoot,
		model.InVariable, model.InField, model.InMetadata}
	if l, ok := model.ParseLocation("query"); !ok || l != model.InQuery {
		t.Error("ParseLocation")
	}
	kinds := []model.IssueKind{model.IssueSchemaDegraded, model.IssueBodyNested, model.IssueUnsupported, model.IssueHiddenText, model.IssueSelectionTruncated}
	unsupported := []string{model.UnsupportedSubscription, model.UnsupportedInvalidDocument}
	_, _, _, _, _ = protos, safeties, locs, kinds, unsupported
	_, _ = model.DeleteVerb("removePet"), model.IdempotentForMethod("PUT")
	m := model.Manifest{
		Protocol: model.REST,
		Tools: []model.Tool{{
			Key: "GET /pets", Name: "pets", Safety: model.ReadOnly,
			Params: []model.Param{{Name: "id", Bind: model.Binding{In: model.InQuery}}},
			Issues: []model.Issue{{Kind: model.IssueHiddenText}},
			HTTP:   &model.HTTPOp{Method: "GET", Path: "/pets", Body: &model.Body{Encoding: map[string]model.Encoding{"a": {}}}},
		}, {Key: "query pets", GraphQL: &model.GraphQLOp{}}, {Key: "grpc a.v1.S/M", GRPC: &model.GRPCOp{}}},
		GraphQL:     &model.GraphQLSchema{},
		GRPC:        &model.GRPCSchema{},
		Unsupported: []model.UnsupportedOp{{}},
	}
	_ = m
}
