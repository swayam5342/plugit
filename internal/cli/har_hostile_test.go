package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/internal/config"
)

// syncJWT is a path token only the synced copy of the capture holds.
const syncJWT = "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJ0ZXN0LXNlY3JldC1zeW5jLWp3dCJ9.dGVzdC1zZWNyZXQtand0LXNpZ25hdHVyZQ"

// syncEntry is the request sync's copy adds: a new path, with new values.
const syncEntry = `{"_resourceType":"fetch","request":{"method":"GET","url":"https://api.example.test/v1/orders/` + syncJWT +
	`/lines?k=test-secret-sync","headers":[],"queryString":[{"name":"k","value":"test-secret-sync"}],"cookies":[]},` +
	`"response":{"status":200,"content":{"mimeType":"application/json","text":"{}"}}},`

// hostileValues are the secrets.har values the SeCrEt marker doesn't
// cover: query, form, page-title, path-token (JWT, base64url session ID,
// ghp_, email with @ and %40), base64 response and serverIPAddress values,
// and the values syncEntry adds.
var hostileValues = []string{
	"test-secret-q", "test-secret-qtoken", "test-secret-form-password", "test-secret-page@example.test",
	"eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9.eyJzdWIiOiJ0ZXN0LXNlY3JldC1qd3QifQ.dGVzdC1zZWNyZXQtand0LXNpZ25hdHVyZQ",
	"dGVzdC1zZWNyZXQtc2Vzc2lvbi03S3E5_x-Y", "ghp_testsecret0000000000000000000000fake",
	"test-secret-alice", "test-secret-bob", "test-secret-bob%40example.test",
	"test-secret-resp-b64", "eyJ0b2tlbiI6InRlc3Qtc2VjcmV0LXJlc3AtYjY0In0=", "192.0.2.1",
	syncJWT, "test-secret-sync",
}

// tokenParams are the params secrets.har's path tokens become, one each by
// the literal rule (each is captured once, under its own literal), plus
// the synced one.
var tokenParams = []string{"/jwt/{jwt_id}", "/sid/{sid_id}/refresh", "/gh/{gh_id}/repos", "/mail/{mail_id}/inbox", "/mailenc/{mailenc_id}/outbox", "/orders/{orders_id}/lines"}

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

// addSyncSecrets points TMPDIR, TMP and TEMP at a fresh dir, adds
// secrets.har pinned to harEndpoint, then syncs a copy with syncEntry added.
// It returns the config paths, the capture, the temp dir, and everything add
// and sync printed.
func addSyncSecrets(t *testing.T) (p config.Paths, src, tmp string, printed string) {
	t.Helper()
	p, d, out := addEnv(t)
	stderr := &bytes.Buffer{}
	d.stderr = stderr
	src, raw := hostileCapture(t)
	tmp = t.TempDir()
	for _, k := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(k, tmp)
	}
	if err := addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun, s.baseURL = true, harEndpoint }), d); err != nil {
		t.Fatal(err)
	}
	synced := bytes.Replace(raw, []byte(`"entries":[`), []byte(`"entries":[`+syncEntry), 1)
	if err := os.WriteFile(src, synced, 0o600); err != nil {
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
	if !strings.Contains(sout.String(), "1 added") {
		t.Errorf("sync didn't add the new request's tool:\n%s", sout)
	}
	return p, src, tmp, out.String() + stderr.String() + sout.String() + serr.String()
}

// TestHARNoValuesAnywhere (T20, Review Focus 1): no value planted in
// secrets.har, in any form, reaches the config dir, add's survey, add's or
// sync's output or advice, run's tools/list or log, or the error for a
// truncated capture.
func TestHARNoValuesAnywhere(t *testing.T) {
	p, src, _, printed := addSyncSecrets(t)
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

	// The survey: add with no --endpoint (and no terminal) lists origins.
	_, d, out := addEnv(t)
	stderr := &bytes.Buffer{}
	d.stderr = stderr
	err = addAPI(t.Context(), addSettingsFor(src, func(s *addSettings) { s.fromRun = true }), d)
	if err == nil || !strings.Contains(err.Error(), "--endpoint") {
		t.Fatalf("survey: err = %v, want the origins listed", err)
	}
	if hits := leaked(err.Error()+out.String()+stderr.String(), secrets); len(hits) > 0 {
		t.Errorf("the survey leaked %q: %v\n%s%s", hits, err, out, stderr)
	}

	// mode full, so the write tools (the POST bodies) are listed too.
	cs, logs := startRun(t, settings(src, func(s *runSettings) { s.baseURL, s.mode = harEndpoint, "full" }), nil)
	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	list, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range append(tokenParams, `"password"`) {
		if !strings.Contains(string(list), p) {
			t.Errorf("tools/list lacks %s: %s", p, list)
		}
	}
	if hits := leaked(string(list)+logs.String(), secrets); len(hits) > 0 {
		t.Errorf("run leaked %q:\n%s\n%s", hits, list, logs)
	}

	// Truncated copies, cut inside and right after each new value: the
	// error names no input.
	for _, v := range hostileValues {
		i := bytes.Index(raw, []byte(v))
		if i < 0 {
			continue // test-secret-resp-b64 is planted only encoded
		}
		for _, n := range []int{i + len(v)/2 + 1, i + len(v) + 1} {
			cut := filepath.Join(t.TempDir(), "cut.har")
			if err := os.WriteFile(cut, raw[:n], 0o600); err != nil { // #nosec G703 -- a path in the test temp dir
				t.Fatal(err)
			}
			_, d, _ := addEnv(t)
			stderr := &bytes.Buffer{}
			d.stderr = stderr
			err := addAPI(t.Context(), addSettingsFor(cut, func(s *addSettings) { s.fromRun, s.baseURL = true, harEndpoint }), d)
			if err == nil {
				t.Fatalf("a capture cut at %d (in or after %s) was accepted", n, v)
			}
			if hits := leaked(err.Error()+stderr.String(), secrets); len(hits) > 0 {
				t.Errorf("cut at %d (in or after %s): error leaks %q: %v", n, v, hits, err)
			}
		}
	}
}

// TestHARRawNeverOnDisk (T20, P9 "PlugIt never writes the raw HAR to
// disk"): after add and sync, no config file is a capture, and the temp dir
// the process was given holds no planted value. The isolate child runs
// with a minimal environment (no TMPDIR), so the temp-dir check covers this
// process only.
func TestHARRawNeverOnDisk(t *testing.T) {
	p, src, tmp, _ := addSyncSecrets(t)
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
	if hits := filesContaining(t, tmp, plantedSecrets(t, raw)...); len(hits) > 0 {
		t.Errorf("the temp dir holds raw capture values: %q", hits)
	}
}
