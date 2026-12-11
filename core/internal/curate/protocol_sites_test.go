package curate

import (
	"maps"
	"slices"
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
	"core/internal/curate/diff.go:Diff":             {Neutral: "field errors come only from a GraphQL manifest's compiled response_fields; other manifests have none"},
	"core/internal/curate/diff.go:differences":      {Neutral: "diffs the REST request body and the GraphQL document, the op-shape parts that exist in this build; no format produces gRPC tools, so sync never diffs one (M11 must add the GRPCOp comparison with its ingest)"},
	"core/internal/curate/diff.go:httpBody":         {Neutral: "only REST tools have a request body; the others report none"},
	"core/internal/curate/diff.go:restKeys":         {Check: checkRestKeys},
	"core/internal/curate/diff.go:retemplated":      {Neutral: "called only with the keys restKeys kept: REST tools whose key has a path"},
	"core/internal/curate/curate.go:matchesFilters": {Neutral: "a toolset's methods: filter matches a REST key's method; config.API.validateToolset refuses methods: for every protocol without MethodsFilterAllowed, so no other protocol reaches it with one set"},
}

func TestProtocolSites(t *testing.T) {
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
			for _, p := range model.Protocols() {
				t.Run(string(p), func(t *testing.T) { s.Check(t, p) })
			}
		})
	}
}

// checkRestKeys: only a REST tool pairs as a rename, even when another
// protocol's tool carries a key shaped like a REST one.
func checkRestKeys(t *testing.T, p model.Protocol) {
	op := func(path string) model.Tool {
		tl := model.Tool{Key: model.NewOpKey("GET", path)}
		switch p {
		case model.REST:
			tl.HTTP = &model.HTTPOp{Method: "GET", Path: path}
		case model.GraphQL:
			tl.GraphQL = &model.GraphQLOp{Operation: "query", Field: "user"}
		case model.GRPC:
			tl.GRPC = &model.GRPCOp{Service: "acme.v1.Users", Method: "Get"}
		default:
			t.Fatalf("no fixture for protocol %s", p)
		}
		return tl
	}
	d := Diff(&model.Manifest{Format: "har", Tools: []model.Tool{op("/users/alice")}}, &model.Manifest{Format: "har", Tools: []model.Tool{op("/users/{id}")}})
	if got, want := len(d.Renamed) == 1, p == model.REST; got != want {
		t.Errorf("%s: renamed %v", p, d.Renamed)
	}
}
