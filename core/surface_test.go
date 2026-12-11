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
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
)

type embedderCreds struct{}

func (embedderCreds) Credential(context.Context) (core.Credential, error) {
	return core.Credential{Type: "header", Header: "X-Api-Key", Param: "", Secret: "test-token-123", Token: nil, Unauthorized: nil, ExtraSecrets: nil}, nil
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
	var loaded core.LoadResult
	loaded, err = core.Load(ctx, data, core.LoadOptions{
		Format: "openapi", Prefix: "", AllowUnsafePaths: false,
		SelectionDepth: 0, MaxFields: 0, ResponseFields: nil, Endpoint: "", HARTemplating: 0, HARParams: nil,
		Trusted: false, Runner: &core.ParseRunner{Exe: "", Args: nil, Env: nil, Timeout: time.Minute, MaxOutput: 0},
	})
	if err != nil {
		t.Fatal(err)
	}
	// OpenAPI keeps no scrubbed copy and gives no hints: the snapshot to
	// save is the input itself.
	m := loaded.Manifest
	if loaded.Snapshot != nil || loaded.Advice != nil || string(loaded.SnapshotFor(data)) != string(data) {
		t.Errorf("Load = snapshot %d bytes, advice %q; SnapshotFor must be the input", len(loaded.Snapshot), loaded.Advice)
	}
	key := model.NewOpKey("GET", "/pet/{petId}")
	var sel core.Selected
	sel, err = core.Select(m, core.Selection{
		Tools: map[model.OpKey]core.Override{key: {Name: "pet", Description: "Get one pet.", Policy: core.PolicyAllow,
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
		Manifest: m, Selected: sel, Mode: core.ModeReadOnly, Endpoint: api.URL,
		Credentials: embedderCreds{},
		Fixed:       []core.Fixed{{Name: "tenant", In: "header", Value: "acme", Secret: false}},
		Network:     core.NetworkOptions{AllowPrivate: true, AllowInsecure: false, Timeout: 5 * time.Second, MaxResponseBytes: 1 << 16, MaxSpecBytes: 0},
		RateLimit:   "100/min", Recorder: rec, LogArgs: "redacted", LogPreview: true,
		Now: time.Now, Logger: nil,
	}
	var srv *core.Server
	srv, err = core.NewServer(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	var res core.CallResult
	var traced []core.TracedRequest
	trace := func(r core.TracedRequest) { traced = append(traced, r) }
	if res, err = srv.Invoke(ctx, "pet", map[string]any{"petId": 7}, core.InvokeOptions{Confirmed: false, Trace: trace}); err != nil || res.IsError ||
		!strings.Contains(res.Text, `"id": 7`) || strings.Contains(res.Text, "rex") || res.Code == "" || res.Status != http.StatusOK {
		t.Fatalf("Invoke = %+v, %v", res, err)
	}
	if len(traced) != 1 || traced[0].Method != http.MethodGet || !strings.Contains(traced[0].URL, "/pet/7") ||
		strings.Contains(traced[0].Header.Get("X-Api-Key"), "test-token-123") || traced[0].Body != nil {
		t.Errorf("Trace = %+v", traced)
	}
	if tools := srv.Tools(); len(tools) != 1 || tools[0].Name != "pet" {
		t.Errorf("Tools = %+v", tools)
	}
	var dec core.Decision
	if dec, why := core.Decide(model.Write, core.ModeConfirmWrites, ""); dec != core.DecisionConfirm || why == "" {
		t.Errorf("Decide = %q %q", dec, why)
	}
	if dec, _ = core.Decide(model.Write, core.ModeFull, core.PolicyDeny); dec != core.DecisionDeny {
		t.Errorf("Decide with PolicyDeny = %q", dec)
	}
	if dec, _ = core.Decide(model.ReadOnly, core.ModeFull, core.PolicyConfirm); dec != core.DecisionConfirm {
		t.Errorf("Decide with PolicyConfirm = %q", dec)
	}
	if dec, _ = core.Decide(model.ReadOnly, "", ""); dec != core.DecisionAllow {
		t.Errorf(`Decide in mode "" = %q`, dec)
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

	oauth := core.OAuthCredentials(core.OAuthConfig{Flow: "device_code", TokenURL: "https://auth.example.test/token", DeviceURL: "https://auth.example.test/device",
		ClientID: "client", ClientSecret: "", Scopes: nil, Store: embedderStore{}, Network: core.NetworkOptions{}, Logger: nil})
	c, err := oauth.Credential(ctx)
	if err != nil || c.Token == nil || c.Unauthorized == nil {
		t.Errorf("OAuthCredentials = %+v, %v", c, err)
	}
	c.Close()

	tool := sel.Tools()[0]
	var f core.Finding
	findings, ignored := core.Lint(core.LintInput{Tools: m.Tools, Selection: map[string]core.Selection{"default": {Tools: map[model.OpKey]core.Override{key: {}}}},
		Prefix: "", Mode: "", HasCredential: true, Endpoint: api.URL, AllowInsecure: false, Ignore: nil, Hidden: []string{"tenant"},
		Unsupported: m.Unsupported})
	if ignored != 0 {
		t.Errorf("Lint ignored %d findings with nothing ignored", ignored)
	}
	for _, f = range findings {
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
	default: // Invoke records nothing, and the server served no MCP call
	}

	for _, e := range []error{core.ErrUnsupportedFormat, core.ErrInvalidSpec, core.ErrUnsupportedSpec, core.ErrParseTimeout,
		core.ErrParserCrashed, core.ErrNoChildHook, core.ErrProtocolUnsupported, core.ErrRefreshSave,
		core.ErrPrivateAddress, core.ErrRedirectBlocked, core.ErrTooManyRedirects, core.ErrInvalidPolicy, core.ErrNoRefreshToken, model.ErrProtocolUnsupported,
		core.ErrUnsupportedHAR, core.ErrHAREndpointMismatch, core.ErrHARRetemplateNeedsCapture, core.ErrHARTemplatingVersion,
		core.ErrHARParamPattern, core.ErrHAREndpoint, core.ErrSpecTooLarge} {
		if e == nil || !errors.Is(e, e) {
			t.Errorf("sentinel %v", e)
		}
	}
	surfaceChecks(t)
	surfaceModel(t)
	surfaceApp(t, cfg)
	surfaceHAR(t)
}

// surfaceHAR is how an app adds a HAR capture: the P4 size cap, a survey
// of the capture's origins to pin one from, then the endpoint-scoped shapes
// document it saves.
func surfaceHAR(t *testing.T) {
	ctx := t.Context()
	src := filepath.Join("..", "testdata", "formats", "har", "multi-origin.har")
	data, _, err := core.FetchSpec(ctx, src, core.NetworkOptions{MaxSpecBytes: core.MaxSpecBytes(src, "har")})
	if err != nil || errors.Is(err, core.ErrSpecTooLarge) {
		t.Fatal(err)
	}
	if core.MaxHARShapesBytes < 1<<20 {
		t.Error("MaxHARShapesBytes")
	}
	if core.CheckHARParams([]string{"/users/{}"}) != nil || !errors.Is(core.CheckHARParams([]string{"/users/me"}), core.ErrHARParamPattern) {
		t.Error("CheckHARParams")
	}
	survey, err := core.Load(ctx, data, core.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var sh core.HARShapes
	if sh, err = core.ReadHARShapes(survey.Snapshot); err != nil || sh.Endpoint != "" || len(sh.Survey) == 0 {
		t.Fatalf("ReadHARShapes(survey) = %+v, %v", sh, err)
	}
	var o core.HAROrigin
	for _, o = range sh.Survey {
		if o.Origin == "" || o.Requests <= 0 {
			t.Errorf("survey origin %+v", o)
		}
	}
	scoped, err := core.Load(ctx, data, core.LoadOptions{Endpoint: "https://api.example.test/v1", HARTemplating: core.LatestHARTemplating,
		HARParams: []string{"/users/{}", "/orders/{}", "/users/{}"}})
	if err != nil {
		t.Fatal(err)
	}
	// The snapshot records the templating and params it was made with
	// (canonical: sorted, no repeats), so an app can reload a stale one.
	if sh, err = core.ReadHARShapes(scoped.Snapshot); err != nil || sh.Endpoint != "https://api.example.test/v1" || len(sh.Survey) != 0 ||
		sh.Templating != core.LatestHARTemplating || !slices.Equal(sh.Params, []string{"/orders/{}", "/users/{}"}) {
		t.Errorf("ReadHARShapes(scoped) = %+v, %v", sh, err)
	}
	if _, err := core.ReadHARShapes(data); err == nil {
		t.Error("ReadHARShapes took a raw capture")
	}
}

// surfaceApp is how a command-line app uses the rest: it fetches a spec,
// introspects with a credential, serves on loopback, signs in with the
// device flow and redacts what it shows.
func surfaceApp(t *testing.T, cfg core.ServerConfig) {
	ctx := t.Context()
	if err := core.CheckProtocol(model.REST); err != nil || !errors.Is(core.CheckProtocol(model.GRPC), core.ErrProtocolUnsupported) {
		t.Errorf("CheckProtocol: %v", err)
	}
	if !core.InsecureEndpoint("http://api.example.test") || core.InsecureEndpoint("http://127.0.0.1:8080") {
		t.Error("InsecureEndpoint")
	}
	if got := core.Redact("key test-token-123", []string{"test-token-123"}); strings.Contains(got, "test-token-123") {
		t.Errorf("Redact = %q", got)
	}
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"openapi":"3.0.3"}`)
	}))
	t.Cleanup(api.Close)
	if data, sum, err := core.FetchSpec(ctx, api.URL, core.NetworkOptions{AllowPrivate: true}); err != nil || len(data) == 0 || len(sum) != 64 {
		t.Errorf("FetchSpec = %q %q %v", data, sum, err)
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, api.URL, strings.NewReader(`{}`))
	var res core.FetchResult
	res, err := core.Fetch(ctx, req, core.FetchOptions{Endpoint: api.URL, Credentials: embedderCreds{},
		Secrets: []string{"test-token-456"}, Network: core.NetworkOptions{AllowPrivate: true}})
	if err != nil || res.Truncated || res.Status != http.StatusOK || len(res.Body) == 0 || errors.Is(err, core.ErrSecretInResponse) {
		t.Errorf("Fetch = %+v %v", res, err)
	}

	// A GraphQL toolset whose response_fields didn't compile can't be served.
	gm := &model.Manifest{Protocol: model.GraphQL, Tools: []model.Tool{{Key: "query u", Name: "u", Safety: model.ReadOnly,
		GraphQL: &model.GraphQLOp{Operation: "query", Field: "u", Document: "query PlugIt_u { u { a } }"}}},
		GraphQL: &model.GraphQLSchema{OverrideErrors: map[string]map[string]string{"ts": {"query u": `no field "b"`}}}}
	gsel, err := core.Select(gm, core.Selection{Tools: map[model.OpKey]core.Override{"query u": {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := core.NewServer(ctx, core.ServerConfig{Name: "g", Manifest: gm, Toolset: "ts", Selected: gsel,
		Endpoint: "https://api.example.test/graphql"}); !errors.Is(err, core.ErrResponseFields) || !strings.Contains(err.Error(), "query u") {
		t.Errorf("NewServer with broken response_fields: %v", err)
	}

	srv, err := core.NewServer(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Close() }()
	addr, err := core.ListenAddr(":0")
	if err != nil || !strings.HasPrefix(addr, "127.0.0.1:") {
		t.Fatalf("ListenAddr = %q %v", addr, err)
	}
	serveCtx, stop := context.WithCancel(ctx)
	ready := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		done <- srv.ServeLoopback(serveCtx, addr, "a-long-enough-local-token-000000", func(u string) { ready <- u })
	}()
	select {
	case u := <-ready:
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, u, strings.NewReader(`{}`))
		resp, err := http.DefaultClient.Do(req) // #nosec G107 -- the test's own loopback server
		if err == nil {
			_ = resp.Body.Close()
		}
		if err != nil || resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("ServeLoopback without the token: %v %v", resp, err)
		}
	case err := <-done:
		t.Fatalf("ServeLoopback: %v", err)
	}
	stop()
	if err := <-done; err != nil {
		t.Errorf("ServeLoopback after cancel: %v", err)
	}

	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/device" {
			_, _ = io.WriteString(w, `{"device_code":"d","user_code":"ABCD-EFGH","verification_uri":"https://auth.example.test/activate","expires_in":60,"interval":1}`)
			return
		}
		_, _ = io.WriteString(w, `{"access_token":"a","token_type":"Bearer","expires_in":60,"refresh_token":"test-token-789"}`)
	}))
	t.Cleanup(auth.Close)
	var dev *core.DeviceSignIn
	dev, err = core.StartDeviceSignIn(ctx, core.OAuthConfig{Flow: "device_code", TokenURL: auth.URL + "/token", DeviceURL: auth.URL + "/device",
		ClientID: "cli", Network: core.NetworkOptions{AllowPrivate: true}})
	if err != nil || dev.UserCode != "ABCD-EFGH" || dev.VerificationURI == "" || dev.VerificationURIComplete != "" || dev.ExpiresIn != time.Minute {
		t.Fatalf("StartDeviceSignIn = %+v, %v", dev, err)
	}
	if refresh, err := dev.Wait(ctx, func(context.Context, time.Duration) error { return nil }); err != nil || refresh != "test-token-789" {
		t.Errorf("Wait = %q, %v", refresh, err)
	}
}

// surfaceChecks is how an app validates its own settings file.
func surfaceChecks(t *testing.T) {
	if err := core.CheckMode("yolo"); !errors.Is(err, core.ErrInvalidPolicy) {
		t.Errorf("CheckMode = %v", err)
	}
	if core.CheckMode(core.ModeFull) != nil || core.CheckMode("") != nil || core.CheckMode(core.Mode("Full")) == nil ||
		core.CheckPolicy(core.PolicyDeny) != nil || core.CheckPolicy(core.Policy("never")) == nil {
		t.Error("CheckMode/CheckPolicy")
	}
	if core.CheckRate("5/min") != nil || core.CheckRate("lots") == nil {
		t.Error("CheckRate")
	}
	if core.CheckResponseFields([]string{"items[*].id"}) != nil || core.CheckResponseFields([]string{""}) == nil {
		t.Error("CheckResponseFields")
	}
	if !core.ValidToolName("list_pets") || core.ValidToolName(strings.Repeat("x", core.MaxNameLen+1)) {
		t.Error("ValidToolName")
	}
	if got := core.CleanText("a\x1b[31m <b>b</b>", 40); got != "a[31m b" {
		t.Errorf("CleanText = %q", got)
	}
	if !core.IsForbiddenHeader("Cookie") || core.IsForbiddenHeader("X-Api-Key") {
		t.Error("IsForbiddenHeader")
	}
	if got := core.FormatNames(model.GraphQL); len(got) != 2 {
		t.Errorf("FormatNames(graphql) = %v", got)
	}
	tool := model.Tool{Key: "GET /pets", Name: "pets", Safety: model.Write,
		Params: []model.Param{{Name: "key", Bind: model.Binding{Upstream: "key", In: model.InQuery}}}}
	if p := core.Prepare(tool, []string{"key"}); len(p.Params) != 1 || !p.Params[0].Hidden {
		t.Errorf("Prepare = %+v", p.Params)
	}
	if n := core.EstimateToolTokens(tool, nil); n <= 0 || !strings.HasPrefix(core.FormatTokens(n), "≈") {
		t.Errorf("EstimateToolTokens = %d (%s)", n, core.FormatTokens(n))
	}
	if core.ModeLists(tool.Safety, core.ModeReadOnly) || !core.ModeLists(tool.Safety, core.ModeFull) {
		t.Error("ModeLists")
	}
	if len([]rune(core.CleanText(strings.Repeat("x", 2*core.MaxDescription), core.MaxDescription))) != core.MaxDescription {
		t.Error("MaxDescription")
	}
	a, errA := core.LoadOptions{Prefix: "a"}.CacheKey()
	b, errB := core.LoadOptions{Prefix: "b"}.CacheKey()
	if errA != nil || errB != nil || a == b {
		t.Errorf("CacheKey: %q %v, %q %v", a, errA, b, errB)
	}
}

func diffParts(d core.ManifestDiff) ([]core.OpChange, []core.FieldError) {
	if d.Empty() != (len(d.Added)+len(d.Removed)+len(d.Changed)+len(d.FieldErrors)+len(d.Renamed) == 0 && !d.ServersChanged) {
		panic("ManifestDiff.Empty")
	}
	for _, r := range d.Renamed {
		_, _ = renameKeys(r)
	}
	return append(append(d.Added, d.Removed...), d.Changed...), d.FieldErrors
}

func renameKeys(r core.Rename) (from, to model.OpKey) { return r.From, r.To }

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
