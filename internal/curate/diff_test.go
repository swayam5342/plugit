package curate

import (
	"encoding/json"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/internal/model"
)

func keys(cs []OpChange) []model.OpKey {
	var out []model.OpKey
	for _, c := range cs {
		out = append(out, c.Key)
	}
	return out
}

func diffFixture() (old, updated *model.Manifest) {
	keep := tool("GET", "/pets", "gh_listPets", "pets")
	changed := tool("GET", "/pets/{id}", "gh_getPet", "pets")
	gone := tool("DELETE", "/pets/{id}", "gh_deletePet", "pets")
	old = &model.Manifest{Endpoints: []string{"https://api.example.test/v1"}, Tools: []model.Tool{keep, changed, gone}}

	changed2 := changed
	changed2.Description = "Get one pet. Now with more words."
	changed2.Params = []model.Param{{Name: "id", Bind: model.Binding{Upstream: "id", In: model.InPath}, Required: true, Schema: json.RawMessage(`{"type":"integer"}`)}}
	changed2.Deprecated = true
	added := tool("POST", "/pets/{id}/photos", "gh_addPhoto", "pets")
	updated = &model.Manifest{Endpoints: []string{"https://evil.example.test"}, Tools: []model.Tool{keep, changed2, added}}
	return old, updated
}

func TestDiff(t *testing.T) {
	old, updated := diffFixture()
	d := Diff(old, updated)

	if got := keys(d.Added); !slices.Equal(got, []model.OpKey{"POST /pets/{id}/photos"}) {
		t.Errorf("added = %v", got)
	}
	if got := keys(d.Removed); !slices.Equal(got, []model.OpKey{"DELETE /pets/{id}"}) {
		t.Errorf("removed = %v", got)
	}
	if got := keys(d.Changed); !slices.Equal(got, []model.OpKey{"GET /pets/{id}"}) {
		t.Fatalf("changed = %v", got)
	}
	if ch := d.Changed[0]; !slices.Equal(ch.What, []string{"description", "parameters", "deprecated"}) {
		t.Errorf("what = %v", ch.What)
	}
	if !d.ServersChanged || !slices.Equal(d.ServersAfter, []string{"https://evil.example.test"}) {
		t.Errorf("servers: changed=%v after=%v", d.ServersChanged, d.ServersAfter)
	}
	if d.Empty() {
		t.Error("diff reported empty")
	}
	if !Diff(old, old).Empty() {
		t.Error("identical manifests should give an empty diff")
	}
}

// Trailing slashes don't count as a server change.
func TestDiffServersNormalized(t *testing.T) {
	old := &model.Manifest{Endpoints: []string{"https://api.example.test/v1/"}}
	updated := &model.Manifest{Endpoints: []string{"https://api.example.test/v1", "https://mirror.example.test"}}
	if !Diff(old, updated).ServersChanged {
		t.Error("a new server didn't count as a change")
	}
	if Diff(old, &model.Manifest{Endpoints: []string{"https://api.example.test/v1"}}).ServersChanged {
		t.Error("a trailing slash counted as a change")
	}
}

// A GraphQL tool whose generated document changed (a field the server
// removed) is a change, and each toolset's response_fields that no longer
// compile against the new schema are their own diff entries, sorted.
func TestDiffGraphQLDocumentsAndFieldErrors(t *testing.T) {
	op := func(doc string) model.Tool {
		return model.Tool{Key: "query user", Name: "user", GraphQL: &model.GraphQLOp{Operation: "query", Field: "user", Document: doc}}
	}
	old := &model.Manifest{Protocol: model.GraphQL, Tools: []model.Tool{op("query PlugIt_user { user { id name } }")}}
	updated := &model.Manifest{Protocol: model.GraphQL, Tools: []model.Tool{op("query PlugIt_user { user { id } }")},
		GraphQL: &model.GraphQLSchema{OverrideErrors: map[string]map[string]string{
			"lean":    {"query user": `response_fields path "name": no field`},
			"default": {"query user": `response_fields path "name": no field`},
		}}}
	d := Diff(old, updated)
	if len(d.Changed) != 1 || !slices.Contains(d.Changed[0].What, "document") {
		t.Errorf("changed = %+v, want query user with a document change", d.Changed)
	}
	want := []FieldError{
		{Toolset: "default", Key: "query user", Err: `response_fields path "name": no field`},
		{Toolset: "lean", Key: "query user", Err: `response_fields path "name": no field`},
	}
	if !reflect.DeepEqual(d.FieldErrors, want) {
		t.Errorf("FieldErrors = %+v, want %+v", d.FieldErrors, want)
	}
	if d.Empty() {
		t.Error("a diff with field errors is not empty")
	}
}

// curate is a library package: it must not reach the app's config, directly
// or through a dependency (core-split Task 2.2).
func TestDiffIsConfigFree(t *testing.T) {
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	for dep := range strings.FieldsSeq(string(out)) {
		if dep == "github.com/swayam5342/plugit/internal/config" {
			t.Errorf("curate depends on %s", dep)
		}
	}
}
