package cli

import (
	"maps"
	"reflect"
	"slices"
	"testing"

	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/model"
)

func syncFixture() (old, updated *model.Manifest, cfg config.API) {
	tool := func(method, path string) model.Tool {
		return model.Tool{Key: model.NewOpKey(method, path), Name: path, Description: method + " " + path,
			Tags: []string{"pets"}, Safety: model.SafetyForMethod(method), HTTP: &model.HTTPOp{Method: method, Path: path}}
	}
	keep, changed, gone := tool("GET", "/pets"), tool("GET", "/pets/{id}"), tool("DELETE", "/pets/{id}")
	old = &model.Manifest{Endpoints: []string{"https://api.example.test/v1"}, Tools: []model.Tool{keep, changed, gone}}
	changed2 := changed
	changed2.Description = "Get one pet. Now with more words."
	updated = &model.Manifest{Endpoints: []string{"https://evil.example.test"},
		Tools: []model.Tool{keep, changed2, tool("POST", "/pets/{id}/photos")}}

	cfg = config.API{
		Endpoint: "https://api.example.test/v1",
		Toolsets: map[string]config.Toolset{
			"default": {Tools: map[string]config.ToolOverride{
				"GET /pets":         {Name: "list", Description: "List pets.", RateLimit: "5/min"},
				"GET /pets/{id}":    {Policy: "confirm"},
				"DELETE /pets/{id}": {Policy: "deny"},
			}},
			"readonly": {Tools: map[string]config.ToolOverride{"GET /pets/{id}": {}}},
		},
	}
	return old, updated, cfg
}

// The app's sync joins curate's manifest diff with the toolsets that list
// each key, and flags the toolsets that serve a new key at once.
func TestSyncDiffJoinsToolsets(t *testing.T) {
	old, updated, cfg := syncFixture()
	cfg.Toolsets["by-tag"] = config.Toolset{IncludeTags: []string{"Pets"}}
	cfg.Toolsets["gets"] = config.Toolset{Methods: []string{"GET"}}
	cfg.Toolsets["posts"] = config.Toolset{Methods: []string{"post"}}
	cfg.Toolsets["safe"] = config.Toolset{Safety: []string{"write"}} // safety alone doesn't count as auto-selecting
	cfg.Toolsets["empty"] = config.Toolset{}

	d := syncDiff(old, updated, cfg)
	if len(d.Added) != 1 || len(d.Changed) != 1 || len(d.Removed) != 1 {
		t.Fatalf("added %v changed %v removed %v", d.Added, d.Changed, d.Removed)
	}
	if got := d.Listed[d.Changed[0].Key]; !slices.Equal(got, []string{"default", "readonly"}) {
		t.Errorf("changed listed in %v", got)
	}
	if got := d.Listed[d.Removed[0].Key]; !slices.Equal(got, []string{"default"}) {
		t.Errorf("removed listed in %v", got)
	}
	if got := d.Listed[d.Added[0].Key]; len(got) != 0 {
		t.Errorf("added listed in %v", got)
	}
	if got := d.AutoSelected[d.Added[0].Key]; !slices.Equal(got, []string{"by-tag", "posts"}) {
		t.Errorf("auto-selected = %v, want [by-tag posts]", got)
	}
	if !d.ServersChanged || d.BaseURLListed {
		t.Errorf("servers: changed=%v endpoint listed=%v", d.ServersChanged, d.BaseURLListed)
	}
}

// An endpoint the new spec still lists, ignoring a trailing slash, is
// reported as listed.
func TestSyncDiffEndpointListed(t *testing.T) {
	old := &model.Manifest{Endpoints: []string{"https://api.example.test/v1/"}}
	updated := &model.Manifest{Endpoints: []string{"https://api.example.test/v1", "https://mirror.example.test"}}
	if d := syncDiff(old, updated, config.API{Endpoint: "https://api.example.test/v1/"}); !d.BaseURLListed {
		t.Error("the endpoint the new spec lists was reported missing")
	}
}

// Sync never removes or edits a toolset entry: it only adds the chosen new
// keys (SPEC M5 exit criterion: 100 % of overrides kept).
func TestAddToToolsetKeepsOverrides(t *testing.T) {
	_, _, cfg := syncFixture()
	before := map[string]config.Toolset{}
	for name, ts := range cfg.Toolsets {
		ts.Tools = maps.Clone(ts.Tools)
		before[name] = ts
	}
	addToToolset(&cfg, "default", []model.OpKey{"POST /pets/{id}/photos", "GET /pets"})
	addToToolset(&cfg, "fresh", []model.OpKey{"GET /pets"})

	if _, ok := cfg.Toolsets["default"].Tools["POST /pets/{id}/photos"]; !ok {
		t.Error("new key not added")
	}
	for name, ts := range before {
		for k, o := range ts.Tools {
			if got := cfg.Toolsets[name].Tools[k]; !reflect.DeepEqual(got, o) {
				t.Errorf("%s %s: override %+v became %+v", name, k, o, got)
			}
		}
	}
	if _, ok := cfg.Toolsets["fresh"].Tools["GET /pets"]; !ok {
		t.Error("adding to a new toolset failed")
	}
}
