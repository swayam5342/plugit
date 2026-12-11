package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"testing"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit/internal/config"
)

const adviceMarker = "X-Advice-Marker-7f3a"

// scrubbingParse is core.Load as a format with the Scrubber capability
// would answer: a scrubbed snapshot and a hint.
func scrubbingParse(ctx context.Context, data []byte, req core.LoadOptions) (core.LoadResult, error) {
	res, err := core.Load(ctx, data, req)
	if !bytes.HasPrefix(data, []byte("# scrubbed\n")) {
		data = append([]byte("# scrubbed\n"), data...)
	}
	res.Snapshot, res.Advice = data, []string{"add fixed: " + adviceMarker + " literal:…"}
	return res, err
}

// add and sync print the advice to stderr and save the scrubbed snapshot,
// and no advice text reaches any file under the config dir. source.sha256
// stays the raw input's hash, so sync still notices a new one.
func TestAdviceNeverPersisted(t *testing.T) {
	up := newUpstream(t)
	p, d, _ := addEnv(t)
	stderr := &bytes.Buffer{}
	d.parse, d.stderr = scrubbingParse, stderr
	raw := fmt.Sprintf(petSpec, up.URL)
	if err := addAPI(t.Context(), addSettingsFor(writeSpec(t, raw), func(s *addSettings) {
		s.fromRun, s.baseURL, s.allowPrivate = true, up.URL, true
	}), d); err != nil {
		t.Fatal(err)
	}
	check := func(step, raw string) {
		t.Helper()
		if !strings.Contains(stderr.String(), "hint: add fixed: "+adviceMarker) {
			t.Errorf("%s: stderr = %q, want the hint", step, stderr)
		}
		snap, err := os.ReadFile(must(p.SpecSnapshot("pets")))
		if err != nil || !bytes.HasPrefix(snap, []byte("# scrubbed\n")) {
			t.Errorf("%s: snapshot = %.40q, %v; want the scrubbed copy", step, snap, err)
		}
		cfg, err := config.LoadAPI(p, "pets")
		if sum := sha256.Sum256([]byte(raw)); err != nil || cfg.Source.SHA256 != hex.EncodeToString(sum[:]) {
			t.Errorf("%s: source.sha256 = %q, %v; want the raw input's", step, cfg.Source.SHA256, err)
		}
		dir := os.DirFS(p.Root())
		if err := fs.WalkDir(dir, ".", func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			if b, _ := fs.ReadFile(dir, path); bytes.Contains(b, []byte(adviceMarker)) {
				t.Errorf("%s: %s holds advice text", step, path)
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	check("add", raw)

	stderr.Reset()
	s := syncDeps(&bytes.Buffer{})
	s.parse, s.stderr = scrubbingParse, stderr
	s.spec, s.yes = writeSpec(t, petSpecV2), true
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatal(err)
	}
	check("sync", petSpecV2)
}
