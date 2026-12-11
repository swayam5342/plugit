package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit/internal/config"
)

const (
	usersHAREndpoint = "https://api.example.test"
	aliceSettings    = "GET /users/alice/settings"
	userSettings     = "GET /users/{users_id}/settings"
	settingsPattern  = "/users/{}/settings"
)

// usersCapture is a capture where one user's name is a path literal.
func usersCapture(t *testing.T) string {
	t.Helper()
	return captureOf(t, "/users/alice/settings", "/health")
}

// captureOf is a capture of GET requests to usersHAREndpoint's paths.
func captureOf(t *testing.T, paths ...string) string {
	t.Helper()
	entry := func(path string) string {
		return fmt.Sprintf(`{"_resourceType":"xhr","request":{"method":"GET","url":"https://api.example.test%s","httpVersion":"http/2.0","headers":[{"name":"accept","value":"application/json"}],"queryString":[],"cookies":[],"headersSize":-1,"bodySize":0},"response":{"status":200,"statusText":"","httpVersion":"http/2.0","headers":[],"cookies":[],"content":{"size":2,"mimeType":"application/json","text":"{}"},"redirectURL":"","headersSize":-1,"bodySize":-1},"startedDateTime":"2026-01-01T00:00:02.000Z","time":20,"timings":{"send":0,"wait":19,"receive":1}}`, path)
	}
	entries := make([]string, len(paths))
	for i, p := range paths {
		entries[i] = entry(p)
	}
	har := `{"log":{"version":"1.2","creator":{"name":"test","version":"1"},"entries":[` + strings.Join(entries, ",") + `]}}`
	path := filepath.Join(t.TempDir(), "users.har")
	if err := os.WriteFile(path, []byte(har), 0o600); err != nil { // #nosec G703 -- a path in the test temp dir
		t.Fatal(err)
	}
	return path
}

// privateTemp points this process's os.TempDir() at a fresh directory for
// the rest of the test, and returns it. (The isolate child runs with a
// minimal environment, so it never sees these variables; it reads its input
// from stdin.)
func privateTemp(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "tmp")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(k, dir)
	}
	if os.TempDir() != dir {
		t.Fatalf("os.TempDir() = %s, want %s", os.TempDir(), dir)
	}
	return dir
}

// In add, t re-reads the in-memory capture with the new pattern: the
// picker reopens on the renamed tool with its selection and override, and
// the literal reaches no file (the config dir, or any temp file).
func TestAddHARTKeyRescrubs(t *testing.T) {
	p, d, _ := addEnv(t)
	src := usersCapture(t)
	tmp := privateTemp(t)
	calls := 0
	d.pick = func(_ context.Context, in pickInput) (pickResult, error) {
		calls++
		if in.format != "har" {
			t.Errorf("picker format = %q, want har", in.format)
		}
		if calls == 1 {
			ts := config.Toolset{Tools: map[string]config.ToolOverride{aliceSettings: {Description: "Settings."}, "GET /health": {}}}
			return pickResult{toolset: ts, mode: "confirm-writes", harParam: settingsPattern}, nil
		}
		keys := slices.Sorted(func(yield func(string) bool) {
			for _, tl := range in.tools {
				if !yield(string(tl.Key)) {
					return
				}
			}
		})
		if !slices.Equal(keys, []string{"GET /health", userSettings}) {
			t.Errorf("reopened picker tools = %q", keys)
		}
		if o, ok := in.selected.Tools[userSettings]; !ok || o.Description != "Settings." || len(in.selected.Tools) != 2 {
			t.Errorf("selection didn't follow the rename: %+v", in.selected.Tools)
		}
		if in.mode != "confirm-writes" || in.status == "" || !in.dirty {
			t.Errorf("reopened picker: mode %q, status %q, dirty %v", in.mode, in.status, in.dirty)
		}
		return pickResult{toolset: in.selected, mode: in.mode}, nil
	}
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.baseURL = usersHAREndpoint }), d); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("picker ran %d times, want 2", calls)
	}
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.HAR.Params, []string{settingsPattern}) {
		t.Errorf("har.params = %q", cfg.HAR.Params)
	}
	if o, ok := cfg.Toolsets["default"].Tools[userSettings]; !ok || o.Description != "Settings." {
		t.Errorf("toolset = %+v", cfg.Toolsets["default"].Tools)
	}
	if hits := filesContaining(t, p.Root(), "alice"); len(hits) > 0 {
		t.Errorf("the config dir holds the literal: %q", hits)
	}
	if hits := filesContaining(t, tmp, "alice"); len(hits) > 0 {
		t.Errorf("a temp file holds the literal: %q", hits)
	}
	// The saved manifest is the one cfg names: serve starts without a parse.
	if _, err := loadManifest(t.Context(), p, cfg, runDeps{parse: failParse, info: d.info}, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Errorf("serve would re-parse: %v", err)
	}
}

// failParse is a parser that must not run.
func failParse(context.Context, []byte, core.LoadOptions) (core.LoadResult, error) {
	return core.LoadResult{}, errors.New("parsed again")
}

// addHARParam dedupes, validates and caps the recorded patterns.
func TestAddHARParamDedupe(t *testing.T) {
	params, err := addHARParam([]string{settingsPattern}, settingsPattern)
	if err != nil || !slices.Equal(params, []string{settingsPattern}) {
		t.Errorf("addHARParam dup = %q, %v", params, err)
	}
	if _, err := addHARParam(nil, "/users/alice"); err == nil {
		t.Error("addHARParam took a pattern with no {}")
	}
	full := make([]string, config.MaxHARParams)
	for i := range full {
		full[i] = fmt.Sprintf("/p%d/{}", i)
	}
	if _, err := addHARParam(full, settingsPattern); err == nil {
		t.Error("addHARParam went past config.MaxHARParams")
	}
}

// addUsersHAR adds usersCapture as "pets", selecting every tool, with an
// override on the alice tool.
func addUsersHAR(t *testing.T) (config.Paths, addDeps) {
	t.Helper()
	p, d, _ := addEnv(t)
	src := usersCapture(t)
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.baseURL = true, usersHAREndpoint }), d); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Toolsets["default"].Tools[aliceSettings] = config.ToolOverride{Name: "user_settings", Description: "Settings."}
	if err := config.SaveAPI(p, cfg); err != nil {
		t.Fatal(err)
	}
	return p, d
}

// pickThenSave is a fake picker that presses t once for each pattern, then
// saves the selection it was given. It checks each reopened picker carries
// the pending patterns, a status and unsaved work.
func pickThenSave(t *testing.T, patterns ...string) func(context.Context, pickInput) (pickResult, error) {
	calls := 0
	return func(_ context.Context, in pickInput) (pickResult, error) {
		t.Helper()
		if in.format != "har" {
			t.Errorf("picker format = %q", in.format)
		}
		if calls > 0 && (!in.dirty || in.status == "" || len(in.harParams) == 0) {
			t.Errorf("reopened picker: dirty %v, status %q, patterns %q", in.dirty, in.status, in.harParams)
		}
		calls++
		if calls <= len(patterns) {
			return pickResult{toolset: in.selected, mode: in.mode, harParam: patterns[calls-1]}, nil
		}
		return pickResult{toolset: in.selected, mode: in.mode}, nil
	}
}

// In edit there is no capture to re-read: t records the pattern, saved
// with s, and it applies at the next sync. Until then serve refuses the
// stale snapshot.
func TestEditHARTKeyNeedsSync(t *testing.T) {
	p, _ := addUsersHAR(t)
	d, out := editDeps(p, pickThenSave(t, settingsPattern))
	if err := editAPI(t.Context(), p, "pets", "", d); err != nil {
		t.Fatal(err)
	}
	if want := "applies at the next plugit sync pets (it re-reads the capture)"; !strings.Contains(out.String(), want) {
		t.Errorf("output %q missing %q", out, want)
	}
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(cfg.HAR.Params, []string{settingsPattern}) {
		t.Errorf("har.params = %q", cfg.HAR.Params)
	}
	_, err = loadManifest(t.Context(), p, cfg, runDeps{parse: d.parse, info: d.info}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "re-run plugit sync pets") {
		t.Errorf("serve after the edit: %v, want the re-run sync message", err)
	}
}

// After an edit adds a pattern, sync compares against the stale snapshot
// loaded with its own templating and params, so the re-templated tool is a
// rename and --yes moves its override.
func TestSyncAfterEditHARParamRenames(t *testing.T) {
	p, _ := addUsersHAR(t)
	d, _ := editDeps(p, pickThenSave(t, settingsPattern))
	if err := editAPI(t.Context(), p, "pets", "", d); err != nil {
		t.Fatal(err)
	}
	out := &bytes.Buffer{}
	s := syncDeps(out)
	s.yes = true
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	if want := "renamed: " + aliceSettings + " → " + userSettings; !strings.Contains(out.String(), want) {
		t.Errorf("output missing %q:\n%s", want, out)
	}
	ts := toolsetsOf(t, p)["default"]
	if _, ok := ts.Tools[aliceSettings]; ok {
		t.Error("the override stayed on the old key")
	}
	if o := ts.Tools[userSettings]; o.Name != "user_settings" || o.Description != "Settings." {
		t.Errorf("moved override = %+v", o)
	}
	if hits := filesContaining(t, p.Root(), "alice"); len(hits) > 0 {
		t.Errorf("the config dir still holds the literal: %q", hits)
	}
}
