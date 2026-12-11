package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/tui"
)

// meYAML is an OpenAPI API with an override on a fixed resource.
const meYAML = `version: 1
name: pets
source: {url: https://example.test/openapi.yaml}
endpoint: %s
network: {allow_private: true}
toolsets:
  default:
    tools:
      "GET /users/me": {name: get_me, policy: allow}
`

const meSpecV1 = `openapi: 3.0.3
info: {title: Users, version: '1'}
paths:
  /users/me:
    get:
      operationId: getMe
      responses: {'200': {description: ok}}
`

// meSpecV2 drops /users/me and adds /users/{id}: a new operation whose
// user the model picks, not the old one renamed.
const meSpecV2 = `openapi: 3.0.3
info: {title: Users, version: '2'}
paths:
  /users/{id}:
    get:
      operationId: getUser
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}}
      responses: {'200': {description: ok}}
`

const (
	aliceKey = aliceSettings
	usersKey = userSettings
)

// setupRenameAPI adds usersCapture (an override on the alice tool in
// default and in careful) and returns a newer capture of the same API in
// which three users vary, so templating turns the name into a param.
func setupRenameAPI(t *testing.T) (config.Paths, string) {
	t.Helper()
	p, _ := addUsersHAR(t)
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Toolsets["careful"] = config.Toolset{Tools: map[string]config.ToolOverride{aliceKey: {Policy: "confirm"}}}
	if err := config.SaveAPI(p, cfg); err != nil {
		t.Fatal(err)
	}
	return p, captureOf(t, "/users/alice/settings", "/users/bob/settings", "/users/carol/settings", "/health")
}

func TestSyncAdoptRekeysOverride(t *testing.T) {
	p, capture := setupRenameAPI(t)
	before := toolsetsOf(t, p)
	out := &bytes.Buffer{}
	s := syncDeps(out)
	s.spec, s.yes = capture, true
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	after := toolsetsOf(t, p)
	for name, ts := range before {
		if _, ok := after[name].Tools[aliceKey]; ok {
			t.Errorf("%s still lists the old key", name)
		}
		if got := after[name].Tools[usersKey]; !reflect.DeepEqual(got, ts.Tools[aliceKey]) {
			t.Errorf("%s: moved override = %+v, want %+v", name, got, ts.Tools[aliceKey])
		}
	}
	if want := "renamed: " + aliceKey + " → " + usersKey + " (toolsets: careful, default)"; !strings.Contains(out.String(), want) {
		t.Errorf("output missing %q:\n%s", want, out)
	}
	if strings.Contains(out.String(), "+ "+usersKey) || strings.Contains(out.String(), "- "+aliceKey) {
		t.Errorf("a renamed key is also shown as added or removed:\n%s", out)
	}
}

// missingAfterSync is what serve would warn about: the keys toolset ts
// lists that the saved manifest no longer has.
func missingAfterSync(t *testing.T, p config.Paths, ts string) []model.OpKey {
	t.Helper()
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	m, err := loadManifest(t.Context(), p, cfg, runDeps{parse: core.Load}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	sel, err := core.Select(m, cfg.Toolsets[ts].Selection(), "")
	if err != nil {
		t.Fatal(err)
	}
	return sel.Missing()
}

func TestSyncRekeyNeedsConfirmation(t *testing.T) {
	t.Run("text mode without --yes changes nothing", func(t *testing.T) {
		p, capture := setupRenameAPI(t)
		cfgPath, _ := p.APIConfig("pets")
		before, _ := os.ReadFile(cfgPath)
		out := &bytes.Buffer{}
		s := syncDeps(out)
		s.spec = capture
		if err := syncAPI(t.Context(), p, "pets", s); err == nil || !strings.Contains(err.Error(), "--yes also moves the toolset entries of every rename listed") {
			t.Fatalf("err = %v", err)
		}
		if after, _ := os.ReadFile(cfgPath); !bytes.Equal(before, after) || !strings.Contains(out.String(), "renamed: ") {
			t.Errorf("config changed or no rename shown:\n%s", out)
		}
	})
	t.Run("no tick keeps the old key, listed as missing", func(t *testing.T) {
		p, capture := setupRenameAPI(t)
		before := toolsetsOf(t, p)
		s := syncDeps(&bytes.Buffer{})
		s.spec = capture
		var seen tui.SyncInput
		s.review = func(_ context.Context, in tui.SyncInput) (tui.SyncChoice, error) {
			seen = in
			return tui.SyncChoice{}, nil
		}
		if err := syncAPI(t.Context(), p, "pets", s); err != nil {
			t.Fatal(err)
		}
		if want := []core.Rename{{From: aliceKey, To: usersKey}}; !slices.Equal(seen.Diff.Renamed, want) {
			t.Errorf("review saw renames %v, want %v", seen.Diff.Renamed, want)
		}
		if after := toolsetsOf(t, p); !reflect.DeepEqual(before, after) {
			t.Errorf("toolsets changed without a tick:\nbefore %+v\nafter  %+v", before, after)
		}
		if got := missingAfterSync(t, p, "default"); !slices.Equal(got, []model.OpKey{aliceKey}) {
			t.Errorf("missing = %v, want [%s]", got, aliceKey)
		}
	})
	t.Run("a tick moves it", func(t *testing.T) {
		p, capture := setupRenameAPI(t)
		before := toolsetsOf(t, p)
		s := syncDeps(&bytes.Buffer{})
		s.spec = capture
		s.review = func(_ context.Context, in tui.SyncInput) (tui.SyncChoice, error) {
			return tui.SyncChoice{Rename: in.Diff.Renamed}, nil
		}
		if err := syncAPI(t.Context(), p, "pets", s); err != nil {
			t.Fatal(err)
		}
		got := toolsetsOf(t, p)["default"].Tools
		if _, ok := got[aliceKey]; ok || !reflect.DeepEqual(got[usersKey], before["default"].Tools[aliceKey]) {
			t.Errorf("default after a ticked rename = %+v", got)
		}
		if got := missingAfterSync(t, p, "default"); len(got) != 0 {
			t.Errorf("missing = %v", got)
		}
	})
}

func TestSyncDiffTextShowsRename(t *testing.T) {
	evil := model.OpKey("GET /users/al\x1b]0;owned\aice")
	d := tui.SyncDiff{
		ManifestDiff: core.ManifestDiff{Renamed: []core.Rename{
			{From: aliceKey, To: usersKey},
			{From: evil, To: "GET /users/{users_id}/x"},
			{From: "GET /orgs/acme", To: "GET /orgs/{orgs_id}"},
		}},
		Listed:       map[model.OpKey][]string{aliceKey: {"careful", "default"}, "GET /orgs/acme": {"default"}, "GET /orgs/{orgs_id}": {"default"}},
		AutoSelected: map[model.OpKey][]string{"GET /users/{users_id}/x": {"by-tag"}},
	}
	var out bytes.Buffer
	if err := printSyncDiff(&out, "https://api.example.test", d, "", nil); err != nil {
		t.Fatal(err)
	}
	o := out.String()
	for _, want := range []string{
		"renamed: " + aliceKey + " → " + usersKey + " (toolsets: careful, default)\n",
		"renamed: GET /users/al]0;owned" + "ice → GET /users/{users_id}/x  ! served at once by by-tag (selected by tags or methods)\n",
		"renamed: GET /orgs/acme → GET /orgs/{orgs_id} (toolsets: default; default already lists GET /orgs/{orgs_id}, so its entry for GET /orgs/acme stays)\n",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q:\n%s", want, o)
		}
	}
	if strings.ContainsAny(o, "\x1b\a") {
		t.Errorf("the diff carries control characters: %q", o)
	}
}

// applyRenames moves the whole override: every field, filled by
// reflection, so a field added to ToolOverride later can't be dropped.
func TestApplyRenamesCopiesEveryOverrideField(t *testing.T) {
	var o config.ToolOverride
	ov := reflect.ValueOf(&o).Elem()
	for i := range ov.NumField() {
		f := ov.Field(i)
		switch f.Kind() {
		case reflect.String:
			f.SetString("v-" + ov.Type().Field(i).Name)
		case reflect.Slice:
			f.Set(reflect.Append(reflect.MakeSlice(f.Type(), 0, 1), reflect.ValueOf("v-"+ov.Type().Field(i).Name).Convert(f.Type().Elem())))
		default:
			t.Fatalf("ToolOverride.%s: kind %v isn't filled: teach this test it", ov.Type().Field(i).Name, f.Kind())
		}
	}
	cfg := &config.API{Toolsets: map[string]config.Toolset{"default": {Tools: map[string]config.ToolOverride{aliceKey: o}}}}
	if conflicts := applyRenames(cfg, []core.Rename{{From: aliceKey, To: usersKey}}); len(conflicts) != 0 {
		t.Errorf("conflicts = %v", conflicts)
	}
	if got := cfg.Toolsets["default"].Tools; !reflect.DeepEqual(got, map[string]config.ToolOverride{usersKey: o}) {
		t.Errorf("after rename = %+v, want only %s with %+v", got, usersKey, o)
	}
}

// A toolset that already lists the new key keeps both entries untouched,
// and the conflict is reported.
func TestApplyRenamesKeepsExistingTarget(t *testing.T) {
	old, existing := config.ToolOverride{Description: "old"}, config.ToolOverride{Description: "already here"}
	other := config.Toolset{Tools: map[string]config.ToolOverride{aliceKey: old}}
	cfg := &config.API{Toolsets: map[string]config.Toolset{
		"default": {Tools: map[string]config.ToolOverride{aliceKey: old, usersKey: existing}},
		"other":   other,
		"unused":  {IncludeTags: []string{"x"}},
	}}
	conflicts := applyRenames(cfg, []core.Rename{{From: aliceKey, To: usersKey}})
	if len(conflicts) != 1 || !strings.Contains(conflicts[0], "default") {
		t.Errorf("conflicts = %v", conflicts)
	}
	if got := cfg.Toolsets["default"].Tools; !reflect.DeepEqual(got, map[string]config.ToolOverride{aliceKey: old, usersKey: existing}) {
		t.Errorf("default = %+v", got)
	}
	if got := cfg.Toolsets["other"].Tools; !reflect.DeepEqual(got, map[string]config.ToolOverride{usersKey: old}) {
		t.Errorf("other = %+v", got)
	}
	if !reflect.DeepEqual(other.Tools, map[string]config.ToolOverride{aliceKey: old}) {
		t.Errorf("the caller's map changed: %+v", other.Tools)
	}
	if got := cfg.Toolsets["unused"]; got.Tools != nil {
		t.Errorf("a toolset without the key gained entries: %+v", got)
	}
}

// An OpenAPI spec that drops /users/me and adds /users/{id} is a removal
// and an addition, even with --yes: the allow override on the fixed
// resource never moves to a user the model picks.
func TestSyncOpenAPIIsNeverARename(t *testing.T) {
	p := setupAPI(t, "https://api.example.test")
	cfgPath, _ := p.APIConfig("pets")
	if err := config.WriteFileAtomic(cfgPath, fmt.Appendf(nil, meYAML, "https://api.example.test")); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, p, meSpecV1)
	before := toolsetsOf(t, p)
	out := &bytes.Buffer{}
	s := syncDeps(out)
	s.spec, s.yes = writeSpec(t, meSpecV2), true
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	o := out.String()
	if strings.Contains(o, "renamed: ") || !strings.Contains(o, "+ GET /users/{id}") || !strings.Contains(o, "- GET /users/me") {
		t.Errorf("want a removal and an addition, no rename:\n%s", o)
	}
	if after := toolsetsOf(t, p); !reflect.DeepEqual(before, after) {
		t.Errorf("toolsets changed:\nbefore %+v\nafter  %+v", before, after)
	}
}

// A toolset that selects by tags serves a renamed tool's new key at once,
// as it would an added one: syncDiff flags it.
func TestSyncDiffFlagsAutoServedRename(t *testing.T) {
	tl := func(path string) model.Tool {
		return model.Tool{Key: model.NewOpKey("GET", path), Tags: []string{"users"}, Safety: model.ReadOnly, HTTP: &model.HTTPOp{Method: "GET", Path: path}}
	}
	old := &model.Manifest{Format: formatHAR, Tools: []model.Tool{tl("/users/alice")}}
	updated := &model.Manifest{Format: formatHAR, Tools: []model.Tool{tl("/users/{users_id}")}}
	cfg := config.API{Toolsets: map[string]config.Toolset{"by-tag": {IncludeTags: []string{"users"}}, "listed": {Tools: map[string]config.ToolOverride{"GET /other": {}}}}}
	d := syncDiff(old, updated, cfg)
	if len(d.Renamed) != 1 || !slices.Equal(d.AutoSelected["GET /users/{users_id}"], []string{"by-tag"}) {
		t.Errorf("renamed %v, auto-selected %v", d.Renamed, d.AutoSelected)
	}
}
