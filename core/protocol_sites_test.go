package core

import (
	"context"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/model"
)

// protocolSites is every function in this package that branches on a
// protocol or on a tool's op shape, keyed "dir/file.go:Func" from the module
// root (internal/archtest's TestNoUnregisteredProtocolBranch keeps it
// complete). TestProtocolSites runs each Check for every protocol in the P3
// table; an entry without one says why its branch is neutral.
var protocolSites = map[string]struct {
	Neutral string                               // why a boolean branch is safe
	Check   func(t *testing.T, p model.Protocol) // nil only when Neutral != ""
}{
	"core/protocol.go:resolveProto": {Check: checkResolveProto},
	"core/protocol.go:Describe":     {Check: checkDescribe},
	"core/server.go:build":          {Check: checkBuild},
	"core/invoke.go:listedJSON":     {Neutral: "only a REST tool has a request body to drop when every body field is hidden; a tool of any other protocol has no HTTP op and keeps its params as they are"},
	"core/server.go:overrideDocs":   {Neutral: "only a GraphQL manifest has response-field documents compiled at Load; any other has none to swap in (build refuses an unbuilt protocol before it runs)"},
	"core/server.go:serveTools":     {Neutral: "a GraphQL tool gets its compiled document and no result picker; every other tool gets the REST picker (build refuses an unbuilt protocol before it runs)"},
}

// protoFixtures is one tool per protocol in the P3 table, and whether this
// build serves it. TestProtocolSites fails until a new protocol gets a row.
var protoFixtures = map[model.Protocol]struct {
	built bool
	tool  model.Tool
}{
	model.REST: {built: true, tool: model.Tool{Key: "GET /pets", Name: "pets", Safety: model.ReadOnly,
		HTTP: &model.HTTPOp{Method: "GET", Path: "/pets"}}},
	model.GraphQL: {built: true, tool: model.Tool{Key: "query pets", Name: "pets", Safety: model.ReadOnly,
		GraphQL: &model.GraphQLOp{Operation: "query", Field: "pets", Document: "query pets { pets { id } }"}}},
	model.GRPC: {built: false, tool: model.Tool{Key: "grpc acme.v1.Pets/List", Name: "pets", Safety: model.ReadOnly,
		GRPC: &model.GRPCOp{Service: "acme.v1.Pets", Method: "List"}}},
}

func TestProtocolSites(t *testing.T) {
	known := model.Protocols()
	for _, p := range known {
		if _, ok := protoFixtures[p]; !ok {
			t.Errorf("protocol %q is in the P3 table but protoFixtures has no row for it", p)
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

func checkRefused(t *testing.T, site string, p model.Protocol, err error) {
	t.Helper()
	if !errors.Is(err, model.ErrProtocolUnsupported) || !strings.Contains(err.Error(), string(p)) || !strings.Contains(err.Error(), "newer version") {
		t.Errorf("%s with unbuilt protocol %q: err = %v, want ErrProtocolUnsupported naming it and a newer version", site, p, err)
	}
}

func checkResolveProto(t *testing.T, p model.Protocol) {
	endpoint, _ := parseEndpoint("https://api.example.test", "endpoint")
	impl, err := resolveProto(p, nil, endpoint, "")
	if !protoFixtures[p].built {
		checkRefused(t, "resolveProto", p, err)
		return
	}
	if err != nil || impl.Name() != p {
		t.Fatalf("resolveProto(%q) = %v, %v; want its impl", p, impl, err)
	}
	// A fixed param with no location takes the protocol's default; one in
	// another protocol's location is refused.
	if _, err := resolveProto(p, []Fixed{{Name: "k", Value: "v"}}, endpoint, ""); err != nil {
		t.Errorf("resolveProto(%q) with a default-location fixed param: %v", p, err)
	}
	for _, q := range model.Protocols() {
		for _, in := range []string{"query", "header", "cookie", "variable", "field", "metadata"} {
			if model.FixedInAllowed(p, in) || !model.FixedInAllowed(q, in) {
				continue
			}
			if _, err := resolveProto(p, []Fixed{{Name: "k", In: in, Value: "v"}}, endpoint, ""); err == nil {
				t.Errorf("resolveProto(%q) accepted a fixed param in %q, a %s location", p, in, q)
			}
		}
	}
}

func checkDescribe(t *testing.T, p model.Protocol) {
	tool := protoFixtures[p].tool
	badge, target := Describe(tool)
	if !protoFixtures[p].built {
		if badge != "" || target != string(tool.Key) {
			t.Errorf("Describe(%q tool) = %q %q, want no badge and the key", p, badge, target)
		}
		return
	}
	if badge == "" || target == "" {
		t.Errorf("Describe(%q tool) = %q %q, want its badge and target", p, badge, target)
	}
}

type countingSource struct{ n *int }

func (c countingSource) Credential(context.Context) (Credential, error) {
	*c.n++
	return Credential{Type: "bearer", Secret: "test-token-123"}, nil
}

// build serves a built protocol; an unbuilt one is refused before the
// credential source is called.
func checkBuild(t *testing.T, p model.Protocol) {
	tool := protoFixtures[p].tool
	m := &model.Manifest{Protocol: p, Tools: []model.Tool{tool}}
	sel, err := Select(m, Selection{Tools: map[model.OpKey]Override{tool.Key: {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	mc, _, err := build(t.Context(), ServerConfig{Manifest: m, Selected: sel, Endpoint: "https://api.example.test", Credentials: countingSource{&calls}})
	if !protoFixtures[p].built {
		checkRefused(t, "build", p, err)
		if calls != 0 {
			t.Errorf("build called the credential source before refusing unbuilt protocol %q", p)
		}
		return
	}
	if err != nil {
		t.Fatalf("build(%q): %v", p, err)
	}
	if mc.Proto.Name() != p || len(mc.Tools) != 1 || calls != 1 {
		t.Errorf("build(%q) serves %q with %d tools after %d credential calls, want %q, 1 and 1", p, mc.Proto.Name(), len(mc.Tools), calls, p)
	}
}
