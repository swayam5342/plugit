package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/internal/config"
)

// hostileValues are the secrets.har values the SeCrEt marker doesn't
// cover: query, form, page-title, path-token (JWT, base64url session ID,
// ghp_, email with @ and %40), base64 response and serverIPAddress values.
var hostileValues = []string{
	"test-secret-q", "test-secret-qtoken", "test-secret-form-password", "test-secret-page@example.test",
	"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJ0ZXN0LXNlY3JldC1qd3QifQ.dGVzdC1zZWNyZXQtand0LXNpZ25hdHVyZQ",
	"dGVzdC1zZWNyZXQtc2Vzc2lvbi03S3E5_x-Y", "ghp_testsecret0000000000000000000000fake",
	"test-secret-alice@example.test", "test-secret-bob%40example.test", "test-secret-bob@example.test",
	"test-secret-resp-b64", "eyJ0b2tlbiI6InRlc3Qtc2VjcmV0LXJlc3AtYjY0In0=", "192.0.2.1",
}

// plantedSecrets lists every value planted in secrets.har (each SeCrEt
// marker, plus hostileValues), in raw, query-escaped, base64-std and
// base64-url forms.
func plantedSecrets(t *testing.T, raw []byte) []string {
	t.Helper()
	vals := slices.Concat(regexp.MustCompile(`SeCrEt[A-Za-z0-9]*`).FindAllString(string(raw), -1), hostileValues)
	if len(vals) < 50 {
		t.Fatalf("only %d planted values", len(vals))
	}
	var out []string
	for _, v := range vals {
		out = append(out, v, url.QueryEscape(v), base64.RawStdEncoding.EncodeToString([]byte(v)), base64.RawURLEncoding.EncodeToString([]byte(v)))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// leaked lists the secrets text holds.
func leaked(text string, secrets []string) []string {
	var hits []string
	for _, s := range secrets {
		if strings.Contains(text, s) {
			hits = append(hits, s)
		}
	}
	return hits
}

// hostileCapture copies testdata/hostile/har/secrets.har into a temp dir.
func hostileCapture(t *testing.T) (string, []byte) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "..", "testdata", "hostile", "har", "secrets.har"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "secrets.har")
	if err := os.WriteFile(path, raw, 0o600); err != nil { // #nosec G703 -- a path in the test temp dir
		t.Fatal(err)
	}
	return path, raw
}

// addSyncSecrets adds secrets.har pinned to harEndpoint, then syncs a
// changed copy, and returns the config paths and everything add and sync
// printed. The temp dirs exist before add runs.
func addSyncSecrets(t *testing.T, before func()) (config.Paths, string, string) {
	t.Helper()
	p, d, out := addEnv(t)
	stderr := &bytes.Buffer{}
	d.stderr = stderr
	src, raw := hostileCapture(t)
	before()
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.baseURL = true, harEndpoint }), d); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, append(slices.Clone(raw), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	sout := &bytes.Buffer{}
	s := syncDeps(sout)
	serr := &bytes.Buffer{}
	s.stderr, s.yes, s.addNew = serr, true, true
	if err := syncAPI(t.Context(), p, "pets", s); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stderr.String(), "hint: ") {
		t.Errorf("add printed no advice: %q", stderr)
	}
	return p, src, out.String() + stderr.String() + sout.String() + serr.String()
}

// TestHARNoValuesAnywhere (T20, Review Focus 1): no value planted in
// secrets.har, in any form, reaches the config dir, add's or sync's output
// or advice, run's tools/list or log, or the error for a truncated capture.
func TestHARNoValuesAnywhere(t *testing.T) {
	p, src, printed := addSyncSecrets(t, func() {})
	raw, err := os.ReadFile(src) // #nosec G304 -- the test's own temp copy
	if err != nil {
		t.Fatal(err)
	}
	secrets := plantedSecrets(t, raw)
	if hits := leaked(printed, secrets); len(hits) > 0 {
		t.Errorf("add or sync printed %q:\n%s", hits, printed)
	}
	if hits := filesContaining(t, p.Root(), secrets...); len(hits) > 0 {
		t.Errorf("the config dir holds %q", hits)
	}

	cs, stderr := startRun(t, settings(src, func(s *runSettings) { s.baseURL = harEndpoint }), nil)
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(list), "{sessions_id}") || !strings.Contains(string(list), "{users_id}") {
		t.Errorf("tools/list lacks the path-token params: %s", list)
	}
	if hits := leaked(string(list)+stderr.String(), secrets); len(hits) > 0 {
		t.Errorf("run leaked %q:\n%s\n%s", hits, list, stderr)
	}

	// Truncated copies, cut inside each new value: the error names no input.
	for _, v := range hostileValues {
		i := bytes.Index(raw, []byte(v))
		if i < 0 {
			continue // test-secret-resp-b64 is planted only encoded
		}
		cut := filepath.Join(t.TempDir(), "cut.har")
		if err := os.WriteFile(cut, raw[:i+len(v)/2+1], 0o600); err != nil { // #nosec G703 -- a path in the test temp dir
			t.Fatal(err)
		}
		_, d, _ := addEnv(t)
		stderr := &bytes.Buffer{}
		d.stderr = stderr
		err := addAPI(t.Context(), addSettingsFor(cut, func(s *addSettings) { s.fromRun, s.baseURL = true, harEndpoint }), d)
		if err == nil {
			t.Fatalf("a capture cut inside %s was accepted", v)
		}
		if hits := leaked(err.Error()+stderr.String(), secrets); len(hits) > 0 {
			t.Errorf("cut inside %s: error leaks %q: %v", v, hits, err)
		}
	}
}

// tempEntries lists the names directly in dir.
func tempEntries(t *testing.T, dir string) map[string]bool {
	t.Helper()
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, e := range es {
		names[e.Name()] = true
	}
	return names
}

// TestHARRawNeverOnDisk (T20, P9 "PlugIt never writes the raw HAR to
// disk"): after add and sync, no config file is a capture, and nothing new
// in the temp dir holds a planted value.
func TestHARRawNeverOnDisk(t *testing.T) {
	tmp := os.TempDir()
	var before map[string]bool
	p, src, _ := addSyncSecrets(t, func() { before = tempEntries(t, tmp) })
	seen := map[string]bool{}
	for _, h := range filesContaining(t, p.Root(), `"log"`, `"entries"`) {
		path, _, _ := strings.Cut(h, ": ")
		if seen[path] {
			t.Errorf("%s holds a capture", path)
		}
		seen[path] = true
	}
	raw, err := os.ReadFile(src) // #nosec G304 -- the test's own temp copy
	if err != nil {
		t.Fatal(err)
	}
	secrets := plantedSecrets(t, raw)
	// Other packages' tests share the temp dir, so only a planted value
	// counts, not any new file.
	for name := range tempEntries(t, tmp) {
		if before[name] {
			continue
		}
		root := filepath.Join(tmp, name)
		_ = filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return nil // gone or unreadable: another process's file
			}
			b, err := os.ReadFile(path) // #nosec G304,G122 -- a file under the temp dir, read only
			if err == nil && len(leaked(string(b), secrets)) > 0 {
				t.Errorf("%s holds raw capture values", path)
			}
			return nil
		})
	}
}
