package cli

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/tui"
)

const (
	aliceFriend   = "/users/alice/friends/{}" // t on bob in /users/alice/friends/bob
	anyFriend     = "/users/{}/friends/{}"    // then t on alice
	friendsCapKey = "GET /users/{users_id}/friends/{friends_id}"
)

// toolKeys are the picker input's tool keys, sorted.
func toolKeys(in pickInput) []string {
	var out []string
	for _, t := range in.tools {
		out = append(out, string(t.Key))
	}
	slices.Sort(out)
	return out
}

// dirFiles is every file under root with its contents.
func dirFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := fs.WalkDir(os.DirFS(root), ".", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(os.DirFS(root), path)
		out[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func addEnvParams(t *testing.T, p config.Paths) []string {
	t.Helper()
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	return cfg.HAR.Params
}

// A second t on the same path gives a pattern that subsumes the first one,
// which is dropped: no literal turned into a param stays in plugit.yaml or
// the snapshot.
func TestAddHARTwoTPrunes(t *testing.T) {
	p, d, _ := addEnv(t)
	src := captureOf(t, "/users/alice/friends/bob", "/health")
	calls := 0
	d.pick = func(_ context.Context, in pickInput) (pickResult, error) {
		calls++
		switch calls {
		case 1:
			return pickResult{toolset: in.selected, mode: in.mode, harParam: aliceFriend}, nil
		case 2:
			if !slices.Contains(toolKeys(in), "GET /users/alice/friends/{friends_id}") {
				t.Errorf("after the first t: %q", toolKeys(in))
			}
			return pickResult{toolset: in.selected, mode: in.mode, harParam: anyFriend}, nil
		}
		if !slices.Contains(toolKeys(in), friendsCapKey) || !slices.Equal(in.harParams, []string{anyFriend}) {
			t.Errorf("after the second t: %q, patterns %q", toolKeys(in), in.harParams)
		}
		return pickResult{toolset: in.selected, mode: in.mode}, nil
	}
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.baseURL = usersHAREndpoint }), d); err != nil {
		t.Fatal(err)
	}
	if got := addEnvParams(t, p); !slices.Equal(got, []string{anyFriend}) {
		t.Errorf("har.params = %q, want only %s", got, anyFriend)
	}
	if hits := filesContaining(t, p.Root(), "alice"); len(hits) > 0 {
		t.Errorf("the config dir holds the literal: %q", hits)
	}
}

// The same across edit and sync: edit's two t presses (the chooser applies
// the pending pattern, so the second one includes it) leave one pattern,
// and after sync no file holds the literal.
func TestEditHARTwoTPrunes(t *testing.T) {
	p, d, _ := addEnv(t)
	src := captureOf(t, "/users/alice/friends/bob", "/health")
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.baseURL = true, usersHAREndpoint }), d); err != nil {
		t.Fatal(err)
	}
	ed, _ := editDeps(p, pickThenSave(t, aliceFriend, anyFriend))
	if err := editAPI(t.Context(), p, "pets", "", ed); err != nil {
		t.Fatal(err)
	}
	if got := addEnvParams(t, p); !slices.Equal(got, []string{anyFriend}) {
		t.Errorf("har.params = %q, want only %s", got, anyFriend)
	}
	out := &bytes.Buffer{}
	s := syncDeps(out)
	s.yes = true
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	if hits := filesContaining(t, p.Root(), "alice"); len(hits) > 0 {
		t.Errorf("the config dir holds the literal after sync: %q", hits)
	}
}

// pruneSubsumed's rule: same length, and at each position the new pattern
// equals the old one or is {}.
func TestAddHARParamPrunesSubsumed(t *testing.T) {
	for _, tc := range []struct {
		old  []string
		add  string
		want []string
	}{
		{[]string{aliceFriend}, anyFriend, []string{anyFriend}},
		{[]string{anyFriend}, aliceFriend, []string{anyFriend, aliceFriend}}, // narrower: kept as asked
		{[]string{"/users/alice/{}", "/teams/{}"}, "/users/{}/{}", []string{"/teams/{}", "/users/{}/{}"}},
		{[]string{"/users/alice/{}/"}, "/users/{}/{}", []string{"/users/alice/{}/", "/users/{}/{}"}}, // other length
		{[]string{"/a//{}"}, "/{}/{}/{}", []string{"/a//{}", "/{}/{}/{}"}},                           // {} never covers ""
	} {
		got, err := addHARParam(tc.old, tc.add)
		if err != nil || !slices.Equal(got, tc.want) {
			t.Errorf("addHARParam(%q, %q) = %q, %v; want %q", tc.old, tc.add, got, err, tc.want)
		}
	}
}

// In edit, t never writes: the patterns, selection and mode are saved
// together on s, and cancelling saves nothing.
func TestEditHARTCancelChangesNothing(t *testing.T) {
	p, _ := addUsersHAR(t)
	before := dirFiles(t, p.Root())
	calls := 0
	d, out := editDeps(p, func(_ context.Context, in pickInput) (pickResult, error) {
		calls++
		if calls == 1 {
			return pickResult{toolset: config.Toolset{Tools: map[string]config.ToolOverride{"GET /health": {}}}, mode: "full", harParam: settingsPattern}, nil
		}
		if in.mode != "full" || len(in.selected.Tools) != 1 {
			t.Errorf("reopened picker lost the session: mode %q, selection %v", in.mode, in.selected.Tools)
		}
		return pickResult{}, tui.ErrCancelled
	})
	if err := editAPI(t.Context(), p, "pets", "", d); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "nothing saved") {
		t.Errorf("output = %q", out)
	}
	if after := dirFiles(t, p.Root()); !maps.Equal(before, after) {
		t.Error("cancelling the edit after t changed files on disk")
	}
}

// A re-template that merges a selected tool into another tool's template
// says so (it can't be renamed onto a key that already exists).
func TestAddHARMergedSelectionStatus(t *testing.T) {
	_, d, _ := addEnv(t)
	src := captureOf(t, "/users/alice/settings", "/users/42/settings", "/health")
	calls := 0
	d.pick = func(_ context.Context, in pickInput) (pickResult, error) {
		calls++
		if calls == 1 {
			if !slices.Equal(toolKeys(in), []string{"GET /health", aliceSettings, userSettings}) {
				t.Fatalf("tools = %q", toolKeys(in))
			}
			ts := config.Toolset{Tools: map[string]config.ToolOverride{aliceSettings: {}, "GET /health": {}}}
			return pickResult{toolset: ts, mode: in.mode, harParam: settingsPattern}, nil
		}
		if !strings.Contains(in.status, "1 selected tool") || !strings.Contains(in.status, "merged") {
			t.Errorf("status = %q, want the merge named", in.status)
		}
		if _, ok := in.selected.Tools[userSettings]; ok {
			t.Error("the merged template was selected without asking")
		}
		return pickResult{toolset: in.selected, mode: in.mode}, nil
	}
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.baseURL = usersHAREndpoint }), d); err != nil {
		t.Fatal(err)
	}
}

// A re-read that fails keeps the session: the picker reopens on the old
// tools with the error, cleaned, and the pattern isn't recorded.
func TestAddHARRescrubErrorKeepsSession(t *testing.T) {
	p, d, _ := addEnv(t)
	src := usersCapture(t)
	parses := 0
	d.parse = func(ctx context.Context, data []byte, req core.LoadOptions) (core.LoadResult, error) {
		parses++
		if len(req.HARParams) > 0 {
			return core.LoadResult{}, errors.New("child crashed \x1b]0;owned\a")
		}
		return core.Load(ctx, data, req)
	}
	calls := 0
	d.pick = func(_ context.Context, in pickInput) (pickResult, error) {
		calls++
		if calls == 1 {
			return pickResult{toolset: in.selected, mode: in.mode, harParam: settingsPattern}, nil
		}
		if !strings.Contains(in.status, "child crashed") || strings.ContainsAny(in.status, "\x1b\a") {
			t.Errorf("status = %q, want the cleaned error", in.status)
		}
		if !slices.Contains(toolKeys(in), aliceSettings) || len(in.harParams) != 0 || !in.dirty {
			t.Errorf("reopened picker: tools %q, patterns %q, dirty %v", toolKeys(in), in.harParams, in.dirty)
		}
		return pickResult{toolset: in.selected, mode: in.mode}, nil
	}
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.baseURL = usersHAREndpoint }), d); err != nil {
		t.Fatal(err)
	}
	if got := addEnvParams(t, p); len(got) != 0 {
		t.Errorf("har.params = %q, want none", got)
	}
}

// A stale snapshot that crashes or stalls the parse child never blocks the
// sync that replaces it: sync compares with nothing. Only the caller giving
// up (its ctx done) stops it.
func TestSyncStaleHARLoadErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		cancel bool
	}{
		{"crashed child falls back", core.ErrParserCrashed, false},
		{"child timeout falls back", core.ErrParseTimeout, false},
		{"cancelled caller is returned", context.Canceled, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, _ := addUsersHAR(t)
			ed, _ := editDeps(p, pickThenSave(t, settingsPattern))
			if err := editAPI(t.Context(), p, "pets", "", ed); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			out := &bytes.Buffer{}
			s := syncDeps(out)
			s.yes = true
			parses := 0
			s.parse = func(pctx context.Context, data []byte, req core.LoadOptions) (core.LoadResult, error) {
				parses++
				if parses == 2 { // the stale snapshot, with its own params
					if tc.cancel {
						cancel()
					}
					return core.LoadResult{}, tc.err
				}
				return core.Load(pctx, data, req)
			}
			err := syncAPI(ctx, p, "pets", s)
			if tc.cancel {
				if !errors.Is(err, context.Canceled) {
					t.Errorf("sync = %v, want the cancellation", err)
				}
				return
			}
			if err != nil || !strings.Contains(out.String(), "Synced pets") {
				t.Errorf("sync = %v\n%s, want it to fall back and finish", err, out)
			}
		})
	}
}

// A pattern that subsumes one recorded in an earlier round replaces it,
// and edit says so.
func TestEditHARTReplacesNote(t *testing.T) {
	p, d, _ := addEnv(t)
	src := captureOf(t, "/users/alice/friends/bob", "/health")
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.baseURL = true, usersHAREndpoint }), d); err != nil {
		t.Fatal(err)
	}
	ed, _ := editDeps(p, pickThenSave(t, aliceFriend))
	if err := editAPI(t.Context(), p, "pets", "", ed); err != nil {
		t.Fatal(err)
	}
	s := syncDeps(&bytes.Buffer{})
	s.yes = true
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatal(err)
	}
	ed, out := editDeps(p, pickThenSave(t, anyFriend))
	if err := editAPI(t.Context(), p, "pets", "", ed); err != nil {
		t.Fatal(err)
	}
	if want := "Recorded " + anyFriend + " in har.params (replacing " + aliceFriend + ")"; !strings.Contains(out.String(), want) {
		t.Errorf("output %q missing %q", out, want)
	}
	if got := addEnvParams(t, p); !slices.Equal(got, []string{anyFriend}) {
		t.Errorf("har.params = %q", got)
	}
}
