package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit/internal/config"
)

// formatsParse records the format of every parse.
func formatsParse(got *[]string) parseFunc {
	return func(ctx context.Context, data []byte, req core.LoadOptions) (core.LoadResult, error) {
		*got = append(*got, req.Format)
		return core.Load(ctx, data, req)
	}
}

// forcedHARNote is how a forced HAR parse's error explains the format.
const forcedHARNote = "read as a HAR capture because it is over 20 MiB and named .har"

// A source over the 20 MiB spec cap got in only as a HAR (its name), so
// it is parsed as one: an OpenAPI document named .har fails fast in the HAR
// detector and never reaches the OpenAPI parser at that size. The error
// says why it was read as a HAR.
func TestLargeNonHARNamedHARIsParsedAsHAR(t *testing.T) {
	big := filepath.Join(t.TempDir(), "openapi.har")
	doc := fmt.Sprintf(`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},"x-pad":%q}`, strings.Repeat("a", 22<<20))
	if err := os.WriteFile(big, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Run("add", func(t *testing.T) {
		p, d, _ := addEnv(t)
		var formats []string
		d.parse = formatsParse(&formats)
		err := addAPI(t.Context(), addSettingsFor(big, func(s *addSettings) { s.fromRun, s.baseURL = true, harEndpoint }), d)
		if !errors.Is(err, core.ErrUnsupportedHAR) || !strings.Contains(err.Error(), forcedHARNote) {
			t.Fatalf("err = %v, want the HAR detector's ErrUnsupportedHAR, saying why", err)
		}
		for _, f := range formats {
			if f != formatHAR {
				t.Errorf("parsed with format %q, want only har", f)
			}
		}
		if _, err := os.Stat(must(p.APIDir("pets"))); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("the API dir exists: %v", err)
		}
	})
	t.Run("run", func(t *testing.T) {
		var formats []string
		d := deps(&bytes.Buffer{}, nil)
		d.parse = formatsParse(&formats)
		err := runServe(t.Context(), settings(big, func(s *runSettings) { s.baseURL = harEndpoint }), d)
		if !errors.Is(err, core.ErrUnsupportedHAR) || !strings.Contains(err.Error(), forcedHARNote) || len(formats) == 0 || formats[0] != formatHAR {
			t.Errorf("err = %v, formats %q; want ErrUnsupportedHAR from a har parse", err, formats)
		}
	})
	t.Run("sync", func(t *testing.T) {
		// A config from before source.format: no saved format to force.
		up := newUpstream(t)
		p, d, _ := addEnv(t)
		if err := addAPI(t.Context(), addSettingsFor(writeSpec(t, fmt.Sprintf(petSpec, up.URL)), func(s *addSettings) { s.fromRun, s.baseURL = true, up.URL }), d); err != nil {
			t.Fatal(err)
		}
		cfg, err := config.LoadAPI(p, "pets")
		if err != nil {
			t.Fatal(err)
		}
		cfg.Source.Format = ""
		if err := config.SaveAPI(p, cfg); err != nil {
			t.Fatal(err)
		}
		s := syncDeps(&bytes.Buffer{})
		s.spec, s.yes = big, true
		if err := syncAPI(t.Context(), p, "pets", s); !errors.Is(err, core.ErrUnsupportedHAR) || !strings.Contains(err.Error(), forcedHARNote) {
			t.Errorf("err = %v, want ErrUnsupportedHAR saying why", err)
		}
	})
}

// An explicit format wins the cap: --format openapi on a .har path keeps
// the 20 MiB spec cap.
func TestExplicitFormatWinsSpecCap(t *testing.T) {
	p, d, _ := addEnv(t)
	src := sparseFile(t, "api.har", 20<<20+1)
	err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.format = true, "openapi" }), d)
	if !errors.Is(err, core.ErrSpecTooLarge) || strings.Contains(err.Error(), "export") {
		t.Errorf("err = %v, want the 20 MiB spec size error", err)
	}
	if _, err := os.Stat(must(p.APIDir("pets"))); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the API dir exists: %v", err)
	}
}

// Every shapes document a scrub can write is readable back.
func TestSnapshotCapFitsShapes(t *testing.T) {
	if config.MaxSnapshotBytes < core.MaxHARShapesBytes || config.MaxSnapshotBytes < core.MaxSpecBytes("", "") {
		t.Errorf("MaxSnapshotBytes = %d, want at least %d and %d", config.MaxSnapshotBytes, core.MaxHARShapesBytes, core.MaxSpecBytes("", ""))
	}
}

// apiBytes reads plugit.yaml, the snapshot and the manifest of "pets".
func apiBytes(t *testing.T, p config.Paths) [][]byte {
	t.Helper()
	var out [][]byte
	for _, path := range apiFiles(t, p, "pets") {
		b, err := os.ReadFile(path) // #nosec G304 -- a test config dir
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, b)
	}
	return out
}

// A snapshot over the read cap is refused before anything is written: the
// API's files stay byte-identical, so serve keeps working.
func TestSyncRefusesOversizeSnapshot(t *testing.T) {
	up := newUpstream(t)
	p, d, _ := addEnv(t)
	if err := addAPI(t.Context(), addSettingsFor(writeSpec(t, fmt.Sprintf(petSpec, up.URL)), func(s *addSettings) { s.fromRun, s.baseURL = true, up.URL }), d); err != nil {
		t.Fatal(err)
	}
	before := apiBytes(t, p)
	s := syncDeps(&bytes.Buffer{})
	s.spec, s.yes, s.info = writeSpec(t, petSpecV2), true, d.info // the same build: the manifest cache stays valid
	s.parse = func(ctx context.Context, data []byte, req core.LoadOptions) (core.LoadResult, error) {
		res, err := core.Load(ctx, data, req)
		res.Snapshot = make([]byte, config.MaxSnapshotBytes+1)
		return res, err
	}
	if err := syncAPI(t.Context(), p, "pets", s); err == nil || !strings.Contains(err.Error(), "snapshot") {
		t.Fatalf("err = %v, want the oversize snapshot refused", err)
	}
	for i, b := range apiBytes(t, p) {
		if !bytes.Equal(b, before[i]) {
			t.Errorf("file %d changed", i)
		}
	}
}

// A config from before source.format existed, synced to a HAR capture,
// records the format and a har section together: the result is valid and
// serves.
func TestSyncPreM8ConfigToHAR(t *testing.T) {
	up := newUpstream(t)
	p, d, _ := addEnv(t)
	if err := addAPI(t.Context(), addSettingsFor(writeSpec(t, fmt.Sprintf(petSpec, up.URL)), func(s *addSettings) { s.fromRun, s.baseURL = true, harEndpoint }), d); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Source.Format = ""
	if err := config.SaveAPI(p, cfg); err != nil {
		t.Fatal(err)
	}
	src, _ := copyCapture(t, "multi-origin.har")
	s := syncDeps(&bytes.Buffer{})
	s.spec, s.yes, s.addNew = src, true, true
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatal(err)
	}
	if cfg, err = config.LoadAPI(p, "pets"); err != nil || cfg.Source.Format != formatHAR || cfg.HAR == nil || cfg.HAR.Templating != core.LatestHARTemplating {
		t.Fatalf("config after sync = %+v, %v; want format har with templating %d", cfg, err, core.LatestHARTemplating)
	}
	if _, err := loadPets(t.Context(), p, core.Load); err != nil {
		t.Errorf("serve after sync: %v", err)
	}
}

// --yes never prompts: one origin is pinned, several need --endpoint.
func TestAddHARYesNeverPrompts(t *testing.T) {
	for _, tc := range []struct {
		capture string
		ok      bool
	}{{"chrome-petshop.har", true}, {"multi-origin.har", false}} {
		t.Run(tc.capture, func(t *testing.T) {
			p, d, _ := addEnv(t)
			d.ask = func(string) (string, error) { t.Error("prompted with --yes"); return "", errors.New("no") }
			src, _ := copyCapture(t, tc.capture)
			err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.yes = true, true }), d)
			if tc.ok {
				if err != nil {
					t.Fatal(err)
				}
				if sh := snapshotShapes(t, p); sh.Endpoint != "https://petstore.example.test" {
					t.Errorf("pinned %q", sh.Endpoint)
				}
			} else if err == nil || !strings.Contains(err.Error(), "--endpoint") {
				t.Errorf("err = %v, want the origins listed", err)
			}
		})
	}
}

// run refuses a credential with no --endpoint for a HAR source before it
// parses anything: the capture's origins are never trusted with it.
func TestRunHARCredentialNeedsEndpointFirst(t *testing.T) {
	src, _ := copyCapture(t, "chrome-petshop.har")
	var parses atomic.Int32
	d := deps(&bytes.Buffer{}, map[string]string{"PETS_KEY": runSecret})
	d.parse = countingParse(&parses)
	err := runServe(t.Context(), settings(src, func(s *runSettings) { s.headers = []string{"X-Api-Key=env:PETS_KEY"} }), d)
	if err == nil || !strings.Contains(err.Error(), "--endpoint") || parses.Load() != 0 {
		t.Errorf("err = %v after %d parses, want --endpoint required before any parse", err, parses.Load())
	}
}

// add with --endpoint parses a capture once: the saved config's request is
// the one it used, so the manifest isn't parsed again for the cache key.
func TestAddHARParsesOnce(t *testing.T) {
	_, d, _ := addEnv(t)
	var parses atomic.Int32
	d.parse = countingParse(&parses)
	src, _ := copyCapture(t, "multi-origin.har")
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.baseURL = true, harEndpoint }), d); err != nil {
		t.Fatal(err)
	}
	if n := parses.Load(); n != 1 {
		t.Errorf("parsed %d times, want 1", n)
	}
}
