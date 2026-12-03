package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/ingest"
	"github.com/swayam5342/plugit/internal/lint"
	"github.com/swayam5342/plugit/internal/model"
	"github.com/swayam5342/plugit/internal/policy"
	"github.com/swayam5342/plugit/internal/secrets"
)

// protocolSites is every function outside internal/model and
// internal/protocol that branches on a protocol or on a tool's op shape
// (model.Tool.HTTP/GraphQL/GRPC), keyed "dir/file.go:Func" under internal/.
// internal/model's TestNoUnregisteredProtocolBranch finds those functions by
// type-checking the tree and fails on one missing here (or listed here but
// gone). TestProtocolSites runs each Check once for every protocol in the P3
// table, so a new protocol is decided at every site: served, refused with
// model.ErrProtocolUnsupported, or neutral for a stated reason. It never
// silently takes another protocol's path.
var protocolSites = map[string]struct {
	Neutral string                               // why a boolean branch is safe
	Check   func(t *testing.T, p model.Protocol) // nil only when Neutral != ""
}{
	"cli/protocol.go:resolveProto":                 {Check: checkResolveProto},
	"cli/protocol.go:describeFor":                  {Check: checkDescribeFor},
	"cli/run.go:runServe":                          {Check: checkRunServe},
	"cli/run_settings.go:selectTools":              {Check: checkSelectTools},
	"cli/serve_active.go:loadActive":               {Check: checkLoadActive},
	"cli/add.go:addAPI":                            {Neutral: "stores the parsed manifest's protocol in the new config, mapping a pre-field manifest's empty protocol to REST; any other protocol is stored as is"},
	"cli/add.go:compileResponseFields":             {Neutral: "only a GraphQL manifest has a GraphQL schema with response_fields compiled at ingest; any other manifest has nothing to check and is returned as parsed"},
	"cli/serve_active.go:checkProtocol":            {Neutral: "compares the config's protocol with the manifest's for equality (empty means REST on both sides); protocol-agnostic"},
	"cli/serve_active.go:overrideDocs":             {Neutral: "only a GraphQL manifest has override documents; any other has none to swap in (loadActive refuses an unbuilt protocol before using them)"},
	"cli/sync.go:syncAPI":                          {Neutral: "the protocol-change guard and the pre-M8 protocol fill compare and copy protocols for equality (empty means REST); protocol-agnostic"},
	"config/api_io.go:API.applyDefaults":           {Neutral: "an empty protocol is a pre-field config, which is REST; any other value is kept and judged by Validate"},
	"config/api_validate.go:API.Validate":          {Check: checkValidate},
	"config/api_validate.go:API.validateSections":  {Check: checkValidateSections},
	"config/api_validate.go:API.validateToolset":   {Check: checkValidateToolset},
	"config/api_validate.go:checkAuthType":         {Check: checkAuthType},
	"config/manifest.go:API.GraphQLResponseFields": {Neutral: "GraphQL compiles response_fields into its documents at ingest; REST applies them at serve time with jsonpick; no other protocol has an ingest in this build (M11 decides gRPC's)"},
	"config/manifest.go:API.ParseRequest":          {Neutral: "only GraphQL's parse takes selection settings and response_fields; REST's needs neither, and no format in this build parses another protocol (M11 decides gRPC's)"},
	"curate/sync.go:DiffManifests":                 {Neutral: "field errors come only from a GraphQL manifest's compiled response_fields; other manifests have none"},
	"curate/sync.go:differences":                   {Neutral: "diffs the REST request body and the GraphQL document, the op-shape parts that exist in this build; no format produces gRPC tools, so sync never diffs one (M11 must add the GRPCOp comparison with its ingest)"},
	"curate/sync.go:httpBody":                      {Neutral: "only REST tools have a request body; the others report none"},
	"curate/curate.go:matchesFilters":              {Neutral: "a toolset's methods: filter matches a REST key's method; config.API.validateToolset refuses methods: for every protocol without MethodsFilterAllowed, so no other protocol reaches it with one set"},
	"mcpserver/server.go:handler.confirm":          {Neutral: "display only: the confirmation prompt names a REST call's method and path; a non-REST key shows them empty and the tool name and safety still identify the call"},
	"naming/naming.go:AssignInOrder":               {Neutral: "falls back to method_path only when a candidate has no OperationID; GraphQL passes the root field as OperationID, and no format produces gRPC tools in this build (M11 must pass one)"},
	"tui/picker.go:describe":                       {Neutral: "the REST fallback when no Describe is wired; the cli wires protoDescribe (describeFor, checked per protocol) into every Picker"},
	"tui/picker.go:Picker.buildGroups":             {Neutral: "display order only: sorts a tag group by REST path then method; non-REST keys tie on both"},
	"tui/sync.go:SyncScreen.body":                  {Neutral: "display only: the sync review's method and path columns; a non-REST key shows them empty beside its name and description"},
	"formats/formats.go:NamesFor":                  {Neutral: "table-driven over formats.Ordered(): a protocol with no format gets no names"},
	"lint/lint.go:missingDescription":              {Check: checkLintMissingDescription},
	"lint/lint.go:writeName":                       {Check: checkLintWriteName},
	"lint/lint.go:operation":                       {Check: checkLintOperation},
	"schema/schema.go:Prepare":                     {Neutral: "only REST tools have a request body to copy and flatten into parameters"},
	"tui/detail.go:Picker.detailBody":              {Neutral: "shows a REST tool's request body content type; other protocols have no body line"},
}

// protoFixtures is one tool per protocol in the P3 table, and whether this
// build serves that protocol. TestProtocolSites fails until a new protocol
// gets a row here, which forces the built-or-refused decision at every Check.
// Each tool is read-only with a write-like name and only the builder's
// fallback description, so lint flags it (L001, L015) under every protocol.
var protoFixtures = map[model.Protocol]struct {
	built bool
	tool  model.Tool
}{
	model.REST: {built: true, tool: model.Tool{Key: "GET /pets", Name: "deletePets", Description: "GET /pets", Safety: model.ReadOnly,
		HTTP: &model.HTTPOp{Method: "GET", Path: "/pets"}}},
	model.GraphQL: {built: true, tool: model.Tool{Key: "query deletePets", Name: "deletePets", Description: "query deletePets", Safety: model.ReadOnly,
		GraphQL: &model.GraphQLOp{Operation: "query", Field: "deletePets"}}},
	model.GRPC: {built: false, tool: model.Tool{Key: "grpc acme.v1.Pets/DeletePets", Name: "deletePets", Description: "grpc acme.v1.Pets/DeletePets", Safety: model.ReadOnly,
		GRPC: &model.GRPCOp{Service: "acme.v1.Pets", Method: "DeletePets"}}},
}

func TestProtocolSites(t *testing.T) {
	known := model.Protocols()
	if len(known) == 0 {
		t.Fatal("model.Protocols() is empty")
	}
	for _, p := range known {
		if _, ok := protoFixtures[p]; !ok {
			t.Errorf("protocol %q is in the P3 table but protoFixtures has no row for it: add one (built or not), then make every protocolSites Check pass for it", p)
		}
	}
	for p := range protoFixtures {
		if !slices.Contains(known, p) {
			t.Errorf("protoFixtures lists %q but the P3 table doesn't define it", p)
		}
	}
	if t.Failed() {
		return
	}
	for _, site := range slices.Sorted(maps.Keys(protocolSites)) {
		s := protocolSites[site]
		if (s.Check == nil) == (s.Neutral == "") {
			t.Errorf("%s: give it exactly one of a Check or a Neutral reason", site)
			continue
		}
		if s.Check == nil {
			continue
		}
		t.Run(site, func(t *testing.T) {
			for _, p := range known {
				t.Run(string(p), func(t *testing.T) { s.Check(t, p) })
			}
		})
	}
}

// checkRefused fails unless err is the explicit refusal of an unbuilt protocol.
func checkRefused(t *testing.T, site string, p model.Protocol, err error) {
	t.Helper()
	if !errors.Is(err, model.ErrProtocolUnsupported) || !strings.Contains(err.Error(), string(p)) || !strings.Contains(err.Error(), newerPlugit) {
		t.Errorf("%s with unbuilt protocol %q: err = %v, want model.ErrProtocolUnsupported naming it and saying it needs a newer plugit", site, p, err)
	}
}

func checkResolveProto(t *testing.T, p model.Protocol) {
	impl, err := resolveProto(p, resolvedFixed{}, mustParseURL(t, "https://api.example.test"))
	if !protoFixtures[p].built {
		checkRefused(t, "resolveProto", p, err)
		return
	}
	if err != nil {
		t.Fatalf("resolveProto(%q) should build an impl: %v", p, err)
	}
	if impl.Name() != p {
		t.Errorf("resolveProto(%q).Name() = %q", p, impl.Name())
	}
}

func checkDescribeFor(t *testing.T, p model.Protocol) {
	tool := protoFixtures[p].tool
	badge, target := describeFor(p, tool)
	if !protoFixtures[p].built {
		if badge != "" || target != string(tool.Key) {
			t.Errorf("describeFor(%q) = %q %q, want the generic %q %q", p, badge, target, "", tool.Key)
		}
		return
	}
	if badge == "" {
		t.Errorf("describeFor(%q) has no case for it: badge empty (target %q)", p, target)
	}
}

// fixtureParse returns a manifest of protocol p holding p's fixture tool, as
// if the isolate child had parsed it.
func fixtureParse(p model.Protocol) parseFunc {
	return func(context.Context, []byte, ingest.Request) (*model.Manifest, error) {
		return &model.Manifest{Protocol: p, Title: "pets", Endpoints: []string{"https://api.example.test"},
			Tools: []model.Tool{protoFixtures[p].tool}}, nil
	}
}

// countingKeyring and countingResolver resolve every secret to a fake token
// and count each env or keyring lookup.
type countingKeyring struct{ n *int }

func (k countingKeyring) Get(string, string) (string, error) { *k.n++; return "test-token-123", nil }

func countingResolver(n *int) *secrets.Resolver {
	return &secrets.Resolver{
		LookupEnv: func(string) (string, bool) { *n++; return "test-token-123", true },
		Keyring:   countingKeyring{n},
	}
}

// runServe credentials: GraphQL picks a credential header, REST sends the
// headers as fixed ones. An unbuilt protocol is refused before any secret is
// resolved (no keyring prompt, no missing-secret error first).
func checkRunServe(t *testing.T, p model.Protocol) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel() // a built protocol gets as far as serving and stops at once
	st, _ := mcp.NewInMemoryTransports()
	stderr := &syncBuf{}
	d := deps(st, stderr, nil)
	lookups := 0
	d.resolver = countingResolver(&lookups)
	d.parse = fixtureParse(p)
	err := runServe(ctx, settings(writeSpec(t, "{}"), func(s *runSettings) {
		s.baseURL = "https://api.example.test"
		s.headers = []string{"X-Api-Key=env:PETS_KEY"}
	}), d)
	if !protoFixtures[p].built {
		checkRefused(t, "runServe", p, err)
		if lookups != 0 {
			t.Errorf("runServe resolved %d secrets before refusing unbuilt protocol %q", lookups, p)
		}
		return
	}
	if !strings.Contains(stderr.String(), "plugit run serving") {
		t.Errorf("runServe with built protocol %q never started serving: %v (stderr %q)", p, err, stderr.String())
	}
	// Keeps the unbuilt protocol's zero-lookups check from passing vacuously.
	if lookups == 0 {
		t.Errorf("runServe with built protocol %q resolved no secret through the counting resolver: is it wired?", p)
	}
}

func checkLoadActive(t *testing.T, p model.Protocol) {
	paths := config.NewPaths(t.TempDir())
	dir, _ := paths.APIDir("pets")
	if err := config.EnsureDir(dir); err != nil {
		t.Fatal(err)
	}
	cfgPath, _ := paths.APIConfig("pets")
	if err := config.WriteFileAtomic(cfgPath, siteYAML(p, "bearer, secret: env:PETS_KEY", "", protoFixtures[p].tool.Key)); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, paths, "{}")
	d := deps(nil, io.Discard, nil)
	lookups := 0
	d.resolver = countingResolver(&lookups)
	d.parse = fixtureParse(p)
	a, err := loadActive(t.Context(), serveSettings{paths: paths, name: "pets"}, d, slog.New(slog.DiscardHandler))
	if !protoFixtures[p].built {
		checkRefused(t, "loadActive", p, err)
		if lookups != 0 {
			t.Errorf("loadActive resolved %d secrets before refusing unbuilt protocol %q", lookups, p)
		}
		return
	}
	if err != nil {
		t.Fatalf("loadActive with built protocol %q: %v", p, err)
	}
	if a.proto.Name() != p || len(a.tools) != 1 {
		t.Errorf("loadActive(%q) serves %q with %d tools, want %q with 1", p, a.proto.Name(), len(a.tools), p)
	}
	if lookups == 0 {
		t.Errorf("loadActive with built protocol %q resolved no secret through the counting resolver: is it wired?", p)
	}
}

// siteYAML is a minimal valid plugit.yaml for protocol p (when every argument
// suits p) listing keys in its default toolset; extra is more top-level YAML.
func siteYAML(p model.Protocol, authType, extra string, keys ...model.OpKey) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "version: 1\nname: pets\nprotocol: %s\nsource: {url: https://example.test/spec}\nendpoint: https://api.example.test\nauth: {type: %s}\n%s\ntoolsets:\n  default:\n    tools:\n", p, authType, extra)
	for _, k := range keys {
		fmt.Fprintf(&b, "      %q: {}\n", k)
	}
	return []byte(b.String())
}

func checkValidate(t *testing.T, p model.Protocol) {
	key := protoFixtures[p].tool.Key
	if _, err := config.ParseAPI(siteYAML(p, "none", "", key)); err != nil {
		t.Errorf("a minimal %s config should validate: %v", p, err)
	}
	next := p + "-next" // a protocol from a newer plugit
	_, err := config.ParseAPI(siteYAML(next, "none", "", key))
	if err == nil || !strings.Contains(err.Error(), string(next)) || !strings.Contains(err.Error(), "needs a newer plugit") {
		t.Errorf("protocol %q should be refused as needing a newer plugit, got %v", next, err)
	}
}

func checkValidateSections(t *testing.T, p model.Protocol) {
	_, err := config.ParseAPI(siteYAML(p, "none", "graphql: {selection_depth: 3}", protoFixtures[p].tool.Key))
	if p == model.GraphQL {
		if err != nil {
			t.Errorf("a graphql: section should be allowed with protocol graphql: %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "only allowed with protocol: graphql") {
		t.Errorf("a graphql: section with protocol %s should be refused, got %v", p, err)
	}
}

func checkValidateToolset(t *testing.T, p model.Protocol) {
	for other, f := range protoFixtures {
		if other == p {
			continue
		}
		_, err := config.ParseAPI(siteYAML(p, "none", "", f.tool.Key))
		if err == nil || !strings.Contains(err.Error(), "not a valid "+string(p)+" tool key") {
			t.Errorf("a %s key %q in a %s config should be refused, got %v", other, f.tool.Key, p, err)
		}
	}
}

func checkAuthType(t *testing.T, p model.Protocol) {
	key := protoFixtures[p].tool.Key
	for _, q := range model.Protocols() {
		for _, at := range model.AuthTypes(q) {
			if slices.Contains(model.AuthTypes(p), at) {
				continue
			}
			_, err := config.ParseAPI(siteYAML(p, at, "", key))
			if want := fmt.Sprintf("%q isn't available for protocol %q", at, p); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("auth.type %s with protocol %s: err = %v, want %q", at, p, err, want)
			}
		}
	}
	if _, err := config.ParseAPI(siteYAML(p, "future-auth", "", key)); err == nil || !strings.Contains(err.Error(), "needs a newer plugit") {
		t.Errorf("an unknown auth.type with protocol %s should need a newer plugit, got %v", p, err)
	}
}

// lintFixture lints p's fixture tool as the only tool of a default toolset.
func lintFixture(t *testing.T, p model.Protocol) map[string]lint.Finding {
	t.Helper()
	tool := protoFixtures[p].tool
	cfg, err := config.ParseAPI(siteYAML(p, "none", "", tool.Key))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]lint.Finding{}
	for _, f := range lint.Run(lint.Input{API: *cfg, Tools: []model.Tool{tool}}) {
		if f.Tool == tool.Key {
			out[f.Rule] = f
		}
	}
	return out
}

// L001: the fallback description is "METHOD /path" for REST, the OpKey for
// every other protocol.
func checkLintMissingDescription(t *testing.T, p model.Protocol) {
	if _, ok := lintFixture(t, p)["L001"]; !ok {
		t.Errorf("%s tool %q has only the fallback description but no L001", p, protoFixtures[p].tool.Key)
	}
}

// L015: a write-like name on a read-only tool, for every protocol (GraphQL
// checks the root field, the others the tool name).
func checkLintWriteName(t *testing.T, p model.Protocol) {
	if _, ok := lintFixture(t, p)["L015"]; !ok {
		t.Errorf("%s tool %q is read-only with a write-like name but no L015", p, protoFixtures[p].tool.Key)
	}
}

// operation names the HTTP method for REST, the whole OpKey otherwise.
func checkLintOperation(t *testing.T, p model.Protocol) {
	want := string(protoFixtures[p].tool.Key)
	if p == model.REST {
		want = protoFixtures[p].tool.HTTP.Method
	}
	if f := lintFixture(t, p)["L015"]; !strings.HasPrefix(f.Message, want+" is treated") {
		t.Errorf("%s L015 message %q should name the operation as %q", p, f.Message, want)
	}
}

// --methods and --paths match a REST key's method and path; any other
// protocol's key has neither, so they're refused there rather than silently
// selecting nothing (mirroring config's methods: refusal).
func checkSelectTools(t *testing.T, p model.Protocol) {
	all := []model.Tool{protoFixtures[p].tool}
	if got, err := selectTools(all, p, policy.ReadOnly, nil, nil, nil); err != nil || len(got) != 1 {
		t.Errorf("selectTools(%q) with no filter = %d tools, %v; want 1", p, len(got), err)
	}
	for flag, f := range map[string][2][]string{"--methods": {{"GET"}, nil}, "--paths": {nil, {"/pets"}}} {
		got, err := selectTools(all, p, policy.ReadOnly, nil, f[0], f[1])
		if model.MethodsFilterAllowed(p) {
			if err != nil || len(got) != 1 {
				t.Errorf("selectTools(%q) %s = %d tools, %v; want 1", p, flag, len(got), err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), flag) || !strings.Contains(err.Error(), string(p)) {
			t.Errorf("selectTools(%q) %s: err = %v, want a refusal naming %s and the protocol", p, flag, err, flag)
		}
	}
}
