package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit/internal/config"
)

const harEndpoint = "https://api.example.test/v1"

// copyCapture copies a testdata/formats/har fixture into a temp dir (sync
// tests change it there) and returns its path and bytes.
func copyCapture(t *testing.T, name string) (string, []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "formats", "har", name))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil { // #nosec G703 -- a path in the test temp dir
		t.Fatal(err)
	}
	return path, data
}

// filesContaining lists the files under root holding any of needles.
func filesContaining(t *testing.T, root string, needles ...string) []string {
	t.Helper()
	var hits []string
	dir := os.DirFS(root)
	err := fs.WalkDir(dir, ".", func(path string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		b, err := fs.ReadFile(dir, path)
		if err != nil {
			return err
		}
		for _, n := range needles {
			if bytes.Contains(b, []byte(n)) {
				hits = append(hits, path+": "+n)
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return hits
}

// addHAR adds a capture as "pets" with --from-run, pinned to endpoint.
func addHAR(t *testing.T, name, endpoint string) (config.Paths, string, []byte) {
	t.Helper()
	p, d, _ := addEnv(t)
	src, raw := copyCapture(t, name)
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.baseURL = true, endpoint }), d); err != nil {
		t.Fatal(err)
	}
	return p, src, raw
}

func snapshotShapes(t *testing.T, p config.Paths) core.HARShapes {
	t.Helper()
	snap, err := os.ReadFile(must(p.SpecSnapshot("pets")))
	if err != nil {
		t.Fatal(err)
	}
	sh, err := core.ReadHARShapes(snap)
	if err != nil {
		t.Fatalf("the saved snapshot isn't a shapes document: %v", err)
	}
	return sh
}

// add without --endpoint surveys the capture's origins, asks which to pin
// (the origin plus a base path), and re-reads the capture for it. Nothing
// about the other origins, and no survey, reaches the config dir.
func TestAddHARSurveyPersistsNothing(t *testing.T) {
	p, d, _ := addEnv(t)
	stderr := &bytes.Buffer{}
	d.stderr = stderr
	var asked []string
	d.ask = func(q string) (string, error) { asked = append(asked, q); return harEndpoint, nil }
	src, raw := copyCapture(t, "multi-origin.har")
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun = true }), d); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 1 {
		t.Errorf("asked %q, want one endpoint question", asked)
	}
	if e := stderr.String(); !strings.Contains(e, "https://api.example.test  (") || !strings.Contains(e, "requests)") ||
		!strings.Contains(e, "https://collect.analytics.example.test  (") {
		t.Errorf("stderr doesn't list the survey with counts:\n%s", e)
	}
	if hits := filesContaining(t, p.Root(), "app.example.test", "analytics", `"survey"`); len(hits) > 0 {
		t.Errorf("the config dir holds other origins or a survey: %q", hits)
	}
	if sh := snapshotShapes(t, p); sh.Endpoint != harEndpoint || len(sh.Survey) != 0 {
		t.Errorf("snapshot = %+v, want shapes for %s", sh, harEndpoint)
	}
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	if cfg.Source.SHA256 != hex.EncodeToString(sum[:]) || cfg.Source.Format != "har" || cfg.Endpoint != harEndpoint ||
		cfg.HAR == nil || cfg.HAR.Templating != core.LatestHARTemplating || len(cfg.HAR.Params) != 0 {
		t.Errorf("config = %+v (har %+v), want the raw sha256, format har, the endpoint and templating %d", cfg, cfg.HAR, core.LatestHARTemplating)
	}
	if ts := cfg.Toolsets["default"]; len(ts.Tools) == 0 {
		t.Error("no tools selected")
	}
}

// Without a terminal, a survey can't be answered: add names the origins
// (with counts) and asks for --endpoint, and writes nothing.
func TestAddHARSurveyNeedsEndpoint(t *testing.T) {
	p, d, _ := addEnv(t)
	src, _ := copyCapture(t, "multi-origin.har")
	err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun = true }), d)
	if err == nil || !strings.Contains(err.Error(), "--endpoint") || !strings.Contains(err.Error(), "https://api.example.test  (") {
		t.Fatalf("err = %v, want a --endpoint error listing the origins", err)
	}
	if _, err := os.Stat(must(p.APIDir("pets"))); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the API dir exists: %v", err)
	}
}

// An endpoint no captured request matches gives no tools: add refuses and
// points at the survey.
func TestAddHARNoMatch(t *testing.T) {
	p, d, _ := addEnv(t)
	src, _ := copyCapture(t, "multi-origin.har")
	err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.baseURL = true, "https://api.example.test/v9" }), d)
	if err == nil || !strings.Contains(err.Error(), "no requests in the capture matched") || !strings.Contains(err.Error(), "surveyed origins") {
		t.Fatalf("err = %v, want the no-match error", err)
	}
	if _, err := os.Stat(must(p.APIDir("pets"))); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the API dir exists: %v", err)
	}
}

// sparseFile makes a file of size bytes that costs no disk writes: the
// spec loader checks the size before reading.
func sparseFile(t *testing.T, name string, size int64) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	f, err := os.Create(path) // #nosec G304 -- a test temp file
	if err != nil {
		t.Fatal(err)
	}
	err = f.Truncate(size)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// A capture over 256 MB gets the "export without content" advice; any
// other spec over 20 MiB keeps the plain size error.
func TestAddHARCapMessage(t *testing.T) {
	const want = `the capture is over 256 MB; export it again without response content (most browsers offer "export HAR without content" or a sanitized export)`
	for _, tc := range []struct {
		name string
		size int64
		har  bool
	}{
		{"capture.HAR", 256<<20 + 1, true},
		{"openapi.json", 20<<20 + 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, d, _ := addEnv(t)
			err := addAPI(t.Context(), addSettingsFor(sparseFile(t, tc.name, tc.size), func(s *addSettings) { s.fromRun = true }), d)
			switch {
			case err == nil:
				t.Fatal("an over-cap source was accepted")
			case tc.har && err.Error() != want:
				t.Errorf("err = %q, want %q", err, want)
			case !tc.har && (!errors.Is(err, core.ErrSpecTooLarge) || strings.Contains(err.Error(), "export")):
				t.Errorf("err = %v, want the spec size error", err)
			}
			if _, err := os.Stat(must(p.APIDir("pets"))); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("the API dir exists: %v", err)
			}
		})
	}
}

// The header-name hint goes to stderr only: no file holds it.
func TestAddHARPrintsAdvice(t *testing.T) {
	p, d, _ := addEnv(t)
	stderr := &bytes.Buffer{}
	d.stderr = stderr
	src, _ := copyCapture(t, "multi-origin.har")
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.baseURL = true, harEndpoint }), d); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "hint: ") || !strings.Contains(stderr.String(), "X-Tenant") {
		t.Errorf("stderr = %q, want the header hint", stderr)
	}
	if hits := filesContaining(t, p.Root(), "X-Tenant"); len(hits) > 0 {
		t.Errorf("advice reached a file: %q", hits)
	}
}

// run needs --endpoint for a capture with several origins, and names them.
func TestRunHARMultiOriginNeedsEndpoint(t *testing.T) {
	src, _ := copyCapture(t, "multi-origin.har")
	err := runServe(t.Context(), settings(src, nil), deps(&bytes.Buffer{}, nil))
	if err == nil || !strings.Contains(err.Error(), "--endpoint") || !strings.Contains(err.Error(), "https://api.example.test  (") {
		t.Fatalf("err = %v, want a --endpoint error listing the origins", err)
	}
	err = runServe(t.Context(), settings(src, func(s *runSettings) { s.baseURL = "https://api.example.test/v9" }), deps(&bytes.Buffer{}, nil))
	if err == nil || !strings.Contains(err.Error(), "no requests in the capture matched") {
		t.Fatalf("err = %v, want the no-match error", err)
	}
}

// A capture with one API origin starts with no --endpoint, and writes
// nothing to stdout but JSON-RPC.
func TestRunHAROneOriginStarts(t *testing.T) {
	src, _ := copyCapture(t, "chrome-petshop.har")
	cs, _ := startRun(t, settings(src, nil), nil)
	if got := toolNames(t, cs); len(got) == 0 {
		t.Error("no tools")
	}
	// With a credential, the capture's origin isn't trusted with it.
	err := runServe(t.Context(), settings(src, func(s *runSettings) { s.headers = []string{"X-Api-Key=env:PETS_KEY"} }),
		deps(&bytes.Buffer{}, map[string]string{"PETS_KEY": runSecret}))
	if err == nil || !strings.Contains(err.Error(), "--endpoint") {
		t.Errorf("err = %v, want --endpoint required with a credential", err)
	}
}

// recordingParse records the templating version of every parse of a raw
// capture.
func recordingParse(got *[]int) parseFunc {
	return func(ctx context.Context, data []byte, req core.LoadOptions) (core.LoadResult, error) {
		if bytes.Contains(data, []byte(`"log"`)) {
			*got = append(*got, req.HARTemplating)
		}
		return core.Load(ctx, data, req)
	}
}

// sync parses the new capture with the stored har.templating, never the
// latest by default; --retemplate moves to the latest and saves it. (There
// is one templating version, so this pins the plumbing: the request carries
// the stored value explicitly.)
func TestSyncKeepsTemplating(t *testing.T) {
	p, src, raw := addHAR(t, "multi-origin.har", harEndpoint)
	var got []int
	s := syncDeps(&bytes.Buffer{})
	s.parse, s.yes = recordingParse(&got), true
	if err := os.WriteFile(src, append(slices.Clone(raw), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []int{1}) {
		t.Errorf("sync parsed with templating %v, want the stored [1]", got)
	}
	got = nil
	s.retemplate = true
	if err := os.WriteFile(src, append(slices.Clone(raw), '\n', '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []int{core.LatestHARTemplating}) || cfg.HAR.Templating != core.LatestHARTemplating {
		t.Errorf("--retemplate parsed with %v and saved %d, want %d", got, cfg.HAR.Templating, core.LatestHARTemplating)
	}
	if sh := snapshotShapes(t, p); sh.Endpoint != harEndpoint {
		t.Errorf("snapshot endpoint = %q", sh.Endpoint)
	}

	// --retemplate is for HAR captures only.
	up := newUpstream(t)
	p2, d, _ := addEnv(t)
	if err := addAPI(t.Context(), addSettingsFor(writeSpec(t, fmt.Sprintf(petSpec, up.URL)), func(s *addSettings) { s.fromRun, s.baseURL = true, up.URL }), d); err != nil {
		t.Fatal(err)
	}
	s.spec = writeSpec(t, petSpecV2)
	if err := syncAPI(t.Context(), p2, "pets", s); err == nil || !strings.Contains(err.Error(), "--retemplate") {
		t.Errorf("--retemplate on an OpenAPI API: err = %v, want refused", err)
	}
}

func loadPets(ctx context.Context, p config.Paths, parse parseFunc) (*active, error) {
	d := deps(&bytes.Buffer{}, nil)
	d.parse = parse
	return loadActive(ctx, serveSettings{paths: p, name: "pets"}, d, slog.New(slog.DiscardHandler))
}

func activeNames(a *active) []string {
	var names []string
	for _, t := range a.server.Selected.Tools() {
		names = append(names, t.Name)
	}
	slices.Sort(names)
	return names
}

// A changed endpoint in plugit.yaml no longer matches the shapes snapshot:
// serve refuses with "re-run plugit sync", and sync (which re-reads the
// capture, unchanged or not) fixes it.
func TestServeHAREndpointChanged(t *testing.T) {
	p, _, _ := addHAR(t, "multi-origin.har", harEndpoint)
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Endpoint = "https://api.example.test"
	if err := config.SaveAPI(p, cfg); err != nil {
		t.Fatal(err)
	}
	const want = "pets: the saved capture doesn't match plugit.yaml (endpoint or templating changed); re-run plugit sync pets"
	if _, err := loadPets(t.Context(), p, core.Load); err == nil || err.Error() != want || !errors.Is(err, core.ErrHAREndpointMismatch) {
		t.Fatalf("serve err = %v, want %q", err, want)
	}
	s := syncDeps(&bytes.Buffer{})
	s.yes, s.addNew = true, true
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatal(err)
	}
	a, err := loadPets(t.Context(), p, core.Load)
	if err != nil {
		t.Fatalf("serve after sync: %v", err)
	}
	if len(activeNames(a)) == 0 || snapshotShapes(t, p).Endpoint != "https://api.example.test" {
		t.Errorf("after sync: tools %v, snapshot %+v", activeNames(a), snapshotShapes(t, p))
	}
}

// manifest.json is derived: without it, serve re-parses the shapes snapshot
// in the child and lists the same tools.
func TestServeHARStaleCacheReparse(t *testing.T) {
	p, _, _ := addHAR(t, "multi-origin.har", harEndpoint)
	a, err := loadPets(t.Context(), p, core.Load)
	if err != nil {
		t.Fatal(err)
	}
	want := activeNames(a)
	if err := os.Remove(must(p.Manifest("pets"))); err != nil {
		t.Fatal(err)
	}
	var parses atomic.Int32
	if a, err = loadPets(t.Context(), p, countingParse(&parses)); err != nil {
		t.Fatal(err)
	}
	if got := activeNames(a); !slices.Equal(got, want) || len(want) == 0 || parses.Load() != 1 {
		t.Errorf("tools = %v after %d parses, want %v after 1", got, parses.Load(), want)
	}
}
