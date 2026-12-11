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

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/tui"
)

const usersYAML = `version: 1
name: pets
source: {url: https://example.test/openapi.yaml}
endpoint: %s
network: {allow_private: true}
toolsets:
  default:
    tools:
      "GET /users/alice": {name: get_alice, description: Fetch Alice., policy: deny, rate_limit: 1/min}
  careful:
    tools:
      "GET /users/alice": {policy: confirm}
`

const usersSpecV1 = `openapi: 3.0.3
info: {title: Users, version: '1'}
paths:
  /users/alice:
    get:
      operationId: getAlice
      responses: {'200': {description: ok}}
`

// usersSpecV2 is the capture re-templated: /users/alice became a param.
const usersSpecV2 = `openapi: 3.0.3
info: {title: Users, version: '2'}
paths:
  /users/{users_id}:
    get:
      operationId: getUser
      parameters:
        - {name: users_id, in: path, required: true, schema: {type: string}}
      responses: {'200': {description: ok}}
`

const (
	aliceKey = "GET /users/alice"
	usersKey = "GET /users/{users_id}"
)

func setupRenameAPI(t *testing.T) config.Paths {
	t.Helper()
	p := setupAPI(t, "https://api.example.test")
	cfgPath, _ := p.APIConfig("pets")
	if err := config.WriteFileAtomic(cfgPath, fmt.Appendf(nil, usersYAML, "https://api.example.test")); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, p, usersSpecV1)
	return p
}

func TestSyncAdoptRekeysOverride(t *testing.T) {
	p := setupRenameAPI(t)
	before := toolsetsOf(t, p)
	out := &bytes.Buffer{}
	s := syncDeps(out)
	s.spec, s.yes = writeSpec(t, usersSpecV2), true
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
	if want := "renamed: GET /users/alice → GET /users/{users_id} (toolsets: careful, default)"; !strings.Contains(out.String(), want) {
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
		p := setupRenameAPI(t)
		cfgPath, _ := p.APIConfig("pets")
		before, _ := os.ReadFile(cfgPath)
		out := &bytes.Buffer{}
		s := syncDeps(out)
		s.spec = writeSpec(t, usersSpecV2)
		if err := syncAPI(t.Context(), p, "pets", s); err == nil || !strings.Contains(err.Error(), "--yes") {
			t.Fatalf("err = %v", err)
		}
		if after, _ := os.ReadFile(cfgPath); !bytes.Equal(before, after) || !strings.Contains(out.String(), "renamed: ") {
			t.Errorf("config changed or no rename shown:\n%s", out)
		}
	})
	t.Run("no tick keeps the old key, listed as missing", func(t *testing.T) {
		p := setupRenameAPI(t)
		before := toolsetsOf(t, p)
		s := syncDeps(&bytes.Buffer{})
		s.spec = writeSpec(t, usersSpecV2)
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
		p := setupRenameAPI(t)
		before := toolsetsOf(t, p)
		s := syncDeps(&bytes.Buffer{})
		s.spec = writeSpec(t, usersSpecV2)
		s.review = func(_ context.Context, in tui.SyncInput) (tui.SyncChoice, error) {
			return tui.SyncChoice{Rename: in.Diff.Renamed}, nil
		}
		if err := syncAPI(t.Context(), p, "pets", s); err != nil {
			t.Fatal(err)
		}
		if got := toolsetsOf(t, p)["default"].Tools; !reflect.DeepEqual(got, map[string]config.ToolOverride{usersKey: before["default"].Tools[aliceKey]}) {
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
		Listed: map[model.OpKey][]string{aliceKey: {"careful", "default"}, "GET /orgs/acme": {"default"}, "GET /orgs/{orgs_id}": {"default"}},
	}
	var out bytes.Buffer
	if err := printSyncDiff(&out, "https://api.example.test", d, "", nil); err != nil {
		t.Fatal(err)
	}
	o := out.String()
	for _, want := range []string{
		"renamed: GET /users/alice → GET /users/{users_id} (toolsets: careful, default)\n",
		"renamed: GET /users/al]0;owned" + "ice → GET /users/{users_id}/x\n",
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
	if got := cfg.Toolsets["unused"]; got.Tools != nil {
		t.Errorf("a toolset without the key gained entries: %+v", got)
	}
}
