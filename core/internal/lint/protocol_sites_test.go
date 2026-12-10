package lint

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/curate"
	"github.com/swayam5342/plugit/core/internal/policy"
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
	"core/internal/lint/lint.go:missingDescription": {Check: checkLintMissingDescription},
	"core/internal/lint/lint.go:writeName":          {Check: checkLintWriteName},
	"core/internal/lint/lint.go:operation":          {Check: checkLintOperation},
}

// protoFixtures is one tool per protocol in the P3 table: read-only with a
// write-like name and only the builder's fallback description, so lint flags
// it (L001, L015) under every protocol. TestProtocolSites fails until a new
// protocol gets a row here.
var protoFixtures = map[model.Protocol]model.Tool{
	model.REST: {Key: "GET /pets", Name: "deletePets", Description: "GET /pets", Safety: model.ReadOnly,
		HTTP: &model.HTTPOp{Method: "GET", Path: "/pets"}},
	model.GraphQL: {Key: "query deletePets", Name: "deletePets", Description: "query deletePets", Safety: model.ReadOnly,
		GraphQL: &model.GraphQLOp{Operation: "query", Field: "deletePets"}},
	model.GRPC: {Key: "grpc acme.v1.Pets/DeletePets", Name: "deletePets", Description: "grpc acme.v1.Pets/DeletePets", Safety: model.ReadOnly,
		GRPC: &model.GRPCOp{Service: "acme.v1.Pets", Method: "DeletePets"}},
}

func TestProtocolSites(t *testing.T) {
	known := model.Protocols()
	for _, p := range known {
		if _, ok := protoFixtures[p]; !ok {
			t.Errorf("protocol %q is in the P3 table but protoFixtures has no row for it: add one, then make every protocolSites Check pass for it", p)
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

// lintFixture lints p's fixture tool as the only tool of a default toolset,
// under the default read-only policy.
func lintFixture(p model.Protocol) map[string]Finding {
	tool := protoFixtures[p]
	out := map[string]Finding{}
	in := Input{Tools: []model.Tool{tool}, Mode: policy.ReadOnly,
		Selection: map[string]curate.Selection{"default": {Tools: map[model.OpKey]curate.Override{tool.Key: {}}}}}
	for _, f := range Run(in) {
		if f.Tool == tool.Key {
			out[f.Rule] = f
		}
	}
	return out
}

// L001: the fallback description is "METHOD /path" for REST, the OpKey for
// every other protocol.
func checkLintMissingDescription(t *testing.T, p model.Protocol) {
	if _, ok := lintFixture(p)["L001"]; !ok {
		t.Errorf("%s tool %q has only the fallback description but no L001", p, protoFixtures[p].Key)
	}
}

// L015: a write-like name on a read-only tool, for every protocol (GraphQL
// checks the root field, the others the tool name).
func checkLintWriteName(t *testing.T, p model.Protocol) {
	if _, ok := lintFixture(p)["L015"]; !ok {
		t.Errorf("%s tool %q is read-only with a write-like name but no L015", p, protoFixtures[p].Key)
	}
}

// operation names the HTTP method for REST, the whole OpKey otherwise.
func checkLintOperation(t *testing.T, p model.Protocol) {
	want := string(protoFixtures[p].Key)
	if p == model.REST {
		want = protoFixtures[p].HTTP.Method
	}
	if f := lintFixture(p)["L015"]; !strings.HasPrefix(f.Message, want+" is treated") {
		t.Errorf("%s L015 message %q should name the operation as %q", p, f.Message, want)
	}
}
