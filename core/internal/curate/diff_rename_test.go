package curate

import (
	"cmp"
	"slices"
	"testing"

	"github.com/swayam5342/plugit/core/model"
)

// manifestOf is a HAR manifest: renames are a HAR re-template (SPEC P3/N4).
func manifestOf(ts ...model.Tool) *model.Manifest { return &model.Manifest{Format: "har", Tools: ts} }

func TestRenamesLiteralToParam(t *testing.T) {
	keep := tool("GET", "/pets", "pets")
	old := manifestOf(keep, tool("GET", "/users/alice", "a"), tool("GET", "/users/alice/settings", "s"))
	updated := manifestOf(keep, tool("GET", "/users/{users_id}", "a"), tool("GET", "/users/{users_id}/settings", "s"))
	d := Diff(old, updated)
	want := []Rename{
		{From: "GET /users/alice", To: "GET /users/{users_id}"},
		{From: "GET /users/alice/settings", To: "GET /users/{users_id}/settings"},
	}
	if !slices.Equal(d.Renamed, want) {
		t.Errorf("renamed = %v, want %v", d.Renamed, want)
	}
	if len(d.Added) != 0 || len(d.Removed) != 0 {
		t.Errorf("renamed keys left in added %v / removed %v", keys(d.Added), keys(d.Removed))
	}
	if d.Empty() {
		t.Error("a diff with only renames is Empty")
	}
}

// A param renamed by a newer templating version ({id} → {users_id}) pairs:
// the new segment is a param.
func TestRenamesParamToParam(t *testing.T) {
	d := Diff(manifestOf(tool("GET", "/users/{id}", "a")), manifestOf(tool("GET", "/users/{users_id}", "a")))
	if want := []Rename{{From: "GET /users/{id}", To: "GET /users/{users_id}"}}; !slices.Equal(d.Renamed, want) {
		t.Errorf("renamed = %v, want %v", d.Renamed, want)
	}
}

func TestRenamesAmbiguousStaysAddRemove(t *testing.T) {
	for name, c := range map[string]struct{ old, updated []model.Tool }{
		"two old to one new": {
			old:     []model.Tool{tool("GET", "/users/alice", "a"), tool("GET", "/users/bob", "b")},
			updated: []model.Tool{tool("GET", "/users/{users_id}", "u")},
		},
		"one old to two new": {
			old:     []model.Tool{tool("GET", "/a/b", "a")},
			updated: []model.Tool{tool("GET", "/a/{x}", "x"), tool("GET", "/{y}/b", "y")},
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := Diff(manifestOf(c.old...), manifestOf(c.updated...))
			if len(d.Renamed) != 0 {
				t.Errorf("ambiguous pairing renamed %v", d.Renamed)
			}
			if len(d.Removed) != len(c.old) || len(d.Added) != len(c.updated) {
				t.Errorf("removed %v, added %v", keys(d.Removed), keys(d.Added))
			}
		})
	}
}

func TestRenamesNeedSameMethod(t *testing.T) {
	d := Diff(manifestOf(tool("GET", "/users/alice", "a")), manifestOf(tool("POST", "/users/{users_id}", "a")))
	if len(d.Renamed) != 0 || len(d.Removed) != 1 || len(d.Added) != 1 {
		t.Errorf("renamed %v, removed %v, added %v", d.Renamed, keys(d.Removed), keys(d.Added))
	}
}

func TestRenamesNeedMatchingSegments(t *testing.T) {
	for name, c := range map[string][2]string{
		"different segment count":    {"/users/alice", "/users/{users_id}/settings"},
		"literal to another literal": {"/users/alice", "/users/bob"},
		"param to literal":           {"/users/{id}", "/users/me"},
		"partly templated segment":   {"/files/a.json", "/files/{name}.json"},
		"empty trailing segment":     {"/users/", "/users/{id}"},
		"root":                       {"/", "/{x}"},
		"empty middle segment":       {"/a//b", "/a/{x}/b"},
	} {
		t.Run(name, func(t *testing.T) {
			d := Diff(manifestOf(tool("GET", c[0], "a")), manifestOf(tool("GET", c[1], "a")))
			if len(d.Renamed) != 0 {
				t.Errorf("%s → %s renamed", c[0], c[1])
			}
		})
	}
}

// Renames are REST-only: GraphQL keys have no path to template.
func TestRenamesRESTOnly(t *testing.T) {
	q := func(field string) model.Tool {
		return model.Tool{Key: model.OpKey("query " + field), GraphQL: &model.GraphQLOp{Operation: "query", Field: field}}
	}
	if d := Diff(manifestOf(q("user")), manifestOf(q("viewer"))); len(d.Renamed) != 0 {
		t.Errorf("GraphQL renamed %v", d.Renamed)
	}
}

func TestRenamesDeterministic(t *testing.T) {
	old := []model.Tool{tool("GET", "/u/alice", "a"), tool("GET", "/o/acme/repos", "b"), tool("DELETE", "/t/1x", "c"), tool("GET", "/z/q", "d")}
	updated := []model.Tool{tool("GET", "/u/{u_id}", "a"), tool("GET", "/o/{o_id}/repos", "b"), tool("DELETE", "/t/{t_id}", "c"), tool("GET", "/z/{z_id}", "d")}
	want := Diff(manifestOf(old...), manifestOf(updated...)).Renamed
	if len(want) != 4 || !slices.IsSortedFunc(want, func(a, b Rename) int { return cmp.Compare(a.From, b.From) }) {
		t.Fatalf("renamed = %v, want 4 sorted by From", want)
	}
	// Every rotation of the old list against the reversed and rotated new
	// list: map order and input order must not matter.
	slices.Reverse(updated)
	for range len(old) {
		old = append(old[1:], old[0])
		updated = append(updated[1:], updated[0])
		if got := Diff(manifestOf(old...), manifestOf(updated...)).Renamed; !slices.Equal(got, want) {
			t.Fatalf("shuffled input renamed %v, want %v", got, want)
		}
	}
}

// Only a HAR re-template is a rename: an OpenAPI spec that drops /users/me
// and adds /users/{id} replaced a fixed resource with one the model picks,
// so its override must not follow.
func TestRenamesHAROnly(t *testing.T) {
	for name, formats := range map[string][2]string{
		"openapi":        {"openapi", "openapi"},
		"postman":        {"postman", "postman"},
		"openapi to har": {"openapi", "har"},
		"har to openapi": {"har", "openapi"},
	} {
		t.Run(name, func(t *testing.T) {
			old := &model.Manifest{Format: formats[0], Tools: []model.Tool{tool("GET", "/users/me", "me")}}
			updated := &model.Manifest{Format: formats[1], Tools: []model.Tool{tool("GET", "/users/{id}", "u")}}
			d := Diff(old, updated)
			if len(d.Renamed) != 0 || !slices.Equal(keys(d.Removed), []model.OpKey{"GET /users/me"}) || !slices.Equal(keys(d.Added), []model.OpKey{"GET /users/{id}"}) {
				t.Errorf("renamed %v, removed %v, added %v", d.Renamed, keys(d.Removed), keys(d.Added))
			}
		})
	}
}
