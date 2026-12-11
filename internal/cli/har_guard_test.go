package cli

import (
	"bytes"
	"context"
	"os"
	"strings"
	"testing"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
)

// lostSnapshotParse is core.Load with a bug that drops the scrubbed
// snapshot: SnapshotFor then falls back to the raw capture.
func lostSnapshotParse(ctx context.Context, data []byte, req core.LoadOptions) (core.LoadResult, error) {
	res, err := core.Load(ctx, data, req)
	res.Snapshot = nil
	return res, err
}

// A raw capture never reaches disk, even when the scrubbed snapshot is lost:
// add and sync refuse to save a HAR snapshot that isn't an endpoint-scoped
// shapes document.
func TestHARSnapshotGuard(t *testing.T) {
	t.Run("add", func(t *testing.T) {
		p, d, _ := addEnv(t)
		d.parse = lostSnapshotParse
		src, _ := copyCapture(t, "multi-origin.har")
		err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.baseURL = true, harEndpoint }), d)
		if err == nil || !strings.Contains(err.Error(), "shapes") {
			t.Fatalf("err = %v, want the snapshot refused", err)
		}
		if _, err := os.Stat(must(p.APIDir("pets"))); err == nil {
			if hits := filesContaining(t, p.Root(), `"log"`, "acme"); len(hits) > 0 {
				t.Errorf("the raw capture reached disk: %q", hits)
			}
		}
		if _, err := config.LoadAPI(p, "pets"); err == nil {
			t.Error("plugit.yaml was saved")
		}
	})
	t.Run("sync", func(t *testing.T) {
		p, src, raw := addHAR(t, "multi-origin.har", harEndpoint)
		before, err := os.ReadFile(must(p.SpecSnapshot("pets")))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(src, append(bytes.Clone(raw), '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		s := syncDeps(&bytes.Buffer{})
		s.parse, s.yes = lostSnapshotParse, true
		if err := syncAPI(t.Context(), p, "pets", s); err == nil || !strings.Contains(err.Error(), "shapes") {
			t.Fatalf("err = %v, want the snapshot refused", err)
		}
		after, err := os.ReadFile(must(p.SpecSnapshot("pets")))
		if err != nil || !bytes.Equal(after, before) {
			t.Errorf("the snapshot changed (%v)", err)
		}
		if hits := filesContaining(t, p.Root(), `"log"`, "acme"); len(hits) > 0 {
			t.Errorf("the raw capture reached disk: %q", hits)
		}
	})
}

// checkSnapshot passes only an endpoint-scoped shapes document for a HAR
// API, and anything for other formats.
func TestCheckSnapshot(t *testing.T) {
	ctx := t.Context()
	_, raw := copyCapture(t, "multi-origin.har")
	survey, err := core.Load(ctx, raw, core.LoadOptions{})
	if err != nil {
		t.Fatal(err)
	}
	scoped, err := core.Load(ctx, raw, core.LoadOptions{Endpoint: harEndpoint})
	if err != nil {
		t.Fatal(err)
	}
	harCfg := &config.API{Source: config.Source{Format: "har"}}
	harM := &model.Manifest{Format: "har"}
	for _, tc := range []struct {
		name     string
		cfg      *config.API
		m        *model.Manifest
		snapshot []byte
		ok       bool
	}{
		{"scoped shapes", harCfg, harM, scoped.Snapshot, true},
		{"raw capture", harCfg, harM, raw, false},
		{"survey", harCfg, harM, survey.Snapshot, false},
		{"nil", harCfg, harM, nil, false},
		{"garbage", harCfg, harM, []byte("{"), false},
		{"format from the manifest only", &config.API{}, harM, raw, false},
		{"format from the config only", harCfg, &model.Manifest{}, raw, false},
		{"openapi", &config.API{Source: config.Source{Format: "openapi"}}, &model.Manifest{Format: "openapi"}, []byte("openapi: 3.0.3"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkSnapshot(tc.cfg, tc.m, tc.snapshot); (err == nil) != tc.ok {
				t.Errorf("checkSnapshot = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}
