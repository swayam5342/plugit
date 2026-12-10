package har

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

const apiEndpoint = "https://api.example.test/v1"

func scrubOK(t *testing.T, data []byte, opts ingest.Options) []byte {
	t.Helper()
	out, _, err := Scrub(data, opts)
	if err != nil {
		t.Fatalf("Scrub: %v", err)
	}
	return out
}

func decodeOut(t *testing.T, out []byte) Shapes {
	t.Helper()
	var s Shapes
	if err := json.Unmarshal(out, &s); err != nil {
		t.Fatalf("output isn't a shapes doc: %v\n%s", err, out)
	}
	return s
}

func TestScrubSurvey(t *testing.T) {
	out, _, err := Scrub(readFixture(t, formatsDir+"/har/multi-origin.har"), ingest.Options{})
	if err != nil {
		t.Fatal(err)
	}
	s := decodeOut(t, out)
	want := []OriginRef{
		{"https://api.example.test", 9},
		{"https://collect.analytics.example.test", 2},
		{"https://app.example.test", 1},
	}
	if !slices.Equal(s.Survey, want) {
		t.Errorf("survey = %v, want %v", s.Survey, want)
	}
	// The skipped object has fixed keys ("over_limit" contains "limit").
	body, _, _ := bytes.Cut(out, []byte(`"skipped":`))
	for _, bad := range []string{"operations", "path", "users", "page", "limit", "event", "Ada"} {
		if bytes.Contains(body, []byte(bad)) {
			t.Errorf("survey contains %q: %s", bad, out)
		}
	}
	if s.Endpoint != "" || s.Skipped.Navigation != 1 || s.Skipped.Static != 1 {
		t.Errorf("endpoint %q, skipped %+v", s.Endpoint, s.Skipped)
	}
}

// The "" bucket (origins past maxSurveyOrigins) sorts last, after count desc
// then origin asc.
func TestScrubSurveyOrder(t *testing.T) {
	es := []string{get("https://zz.example.test/a"), get("https://zz.example.test/b")}
	for i := range maxSurveyOrigins + 2 {
		es = append(es, get(fmt.Sprintf("https://h%04d.example.test/a", i)))
	}
	s := decodeOut(t, scrubOK(t, harDoc(es...), ingest.Options{}))
	if len(s.Survey) != maxSurveyOrigins {
		t.Fatalf("%d origins, want %d", len(s.Survey), maxSurveyOrigins)
	}
	if s.Survey[0].Origin != "https://zz.example.test" || s.Survey[0].Count != 2 {
		t.Errorf("first = %v, want zz with 2", s.Survey[0])
	}
	if last := s.Survey[len(s.Survey)-1]; last.Origin != "" || last.Count < 2 {
		t.Errorf("last = %v, want the other bucket", last)
	}
	if !slices.IsSortedFunc(s.Survey[1:len(s.Survey)-1], func(a, b OriginRef) int { return strings.Compare(a.Origin, b.Origin) }) {
		t.Error("equal counts are not sorted by origin")
	}
}

func TestScrubKeepsOnlyEndpoint(t *testing.T) {
	out, adv, err := Scrub(readFixture(t, formatsDir+"/har/multi-origin.har"), ingest.Options{Endpoint: "https://API.example.test:443/v1/"})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"app.example.test", "analytics", `"path":"/v1`, "legacy", "features", "event"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("output contains %q: %s", bad, out)
		}
	}
	s := decodeOut(t, out)
	if s.Endpoint != apiEndpoint {
		t.Errorf("Endpoint = %q, want %q", s.Endpoint, apiEndpoint)
	}
	// The app's page, script and config fetch, /v10/legacy and the two
	// analytics POSTs: the endpoint filter runs before the per-host rules, so
	// the page and script count here, not as navigation or static.
	if s.Skipped.OutsideEndpoint != 6 || s.Skipped.Navigation != 0 || s.Skipped.Static != 0 {
		t.Errorf("skipped %+v, want outside_endpoint 6, navigation 0, static 0", s.Skipped)
	}
	var got []string
	for _, op := range s.Operations {
		got = append(got, op.Method+" "+op.Path)
	}
	want := []string{"GET /users", "POST /users", "DELETE /users/{users_id}", "GET /users/{users_id}", "GET /users/{users_id}/orders"}
	if !slices.Equal(got, want) {
		t.Errorf("operations %q\nwant %q", got, want)
	}
	// GET /users: 2 entries; page is integer ∪ number = number; names sorted.
	q := s.Operations[0]
	if q.Count != 2 || len(q.Query) != 3 || q.Query[0].Name != "limit" || q.Query[1].Name != "page" || q.Query[1].Schema["type"] != "number" || q.Query[2].Name != "sort" {
		t.Errorf("GET /users = %+v", q)
	}
	p := s.Operations[1]
	if p.Count != 2 || p.Body == nil || p.Body.ContentType != "application/json" {
		t.Fatalf("POST /users = %+v", p)
	}
	props, _ := p.Body.Schema["properties"].(map[string]any)
	for _, k := range []string{"name", "age", "tags", "email"} {
		if props[k] == nil {
			t.Errorf("merged body lacks %q: %v", k, p.Body.Schema)
		}
	}
	if s.Skipped.Tampered != 0 {
		t.Errorf("a fresh capture counted Tampered = %d", s.Skipped.Tampered)
	}
	if !slices.ContainsFunc(adv, func(a string) bool { return strings.Contains(a, "X-Tenant") }) {
		t.Errorf("advice %q lacks the header hint", adv)
	}
	if bytes.Contains(out, []byte("X-Tenant")) || bytes.HasSuffix(out, []byte("\n")) {
		t.Error("advice leaked into the doc, or the doc ends in a newline")
	}
}

func TestScrubBadEndpoint(t *testing.T) {
	data := readFixture(t, formatsDir+"/har/multi-origin.har")
	for _, ep := range []string{
		"ftp://api.example.test/v1", "https://u:SeCrEtPW@api.example.test/v1", "https://api.example.test/v1?k=SeCrEtQ",
		"https://api.example.test/v1#SeCrEtF", "https://api.example.test/v1?", "/v1", "https:opaque", "::",
	} {
		_, _, err := Scrub(data, ingest.Options{Endpoint: ep})
		if err == nil {
			t.Errorf("%q: no error", ep)
		} else if strings.Contains(err.Error(), "SeCrEt") {
			t.Errorf("%q: error echoes a value: %v", ep, err)
		}
	}
}

func TestScrubIdempotent(t *testing.T) {
	for _, tc := range []struct{ file, endpoint string }{
		{"chrome-petshop.har", "https://petstore.example.test/api/v3"},
		{"firefox-petshop.har", "https://petstore.example.test/api/v3"},
		{"multi-origin.har", apiEndpoint},
		{"shapes-min.json", apiEndpoint},
	} {
		t.Run(tc.file, func(t *testing.T) {
			opts := ingest.Options{Endpoint: tc.endpoint}
			once := scrubOK(t, readFixture(t, formatsDir+"/har/"+tc.file), opts)
			if len(decodeOut(t, once).Operations) == 0 {
				t.Fatalf("no operations: %s", once)
			}
			if twice := scrubOK(t, once, opts); !bytes.Equal(once, twice) {
				t.Errorf("not idempotent:\n%s\n%s", once, twice)
			}
		})
	}
	// shapes-min.json is already canonical.
	minDoc := bytes.TrimSpace(readFixture(t, formatsDir+"/har/shapes-min.json"))
	if out := scrubOK(t, minDoc, ingest.Options{Endpoint: apiEndpoint}); !bytes.Equal(out, minDoc) {
		t.Errorf("shapes-min.json isn't canonical:\n%s\n%s", minDoc, out)
	}
}

func TestScrubCanonical(t *testing.T) {
	for _, tc := range []struct{ file, endpoint string }{
		{"multi-origin.har", apiEndpoint},
		{"multi-origin.har", ""},
		{"chrome-petshop.har", "https://petstore.example.test/api/v3"},
	} {
		data := readFixture(t, formatsDir+"/har/"+tc.file)
		var doc struct {
			Log struct {
				Entries []json.RawMessage `json:"entries"`
			} `json:"log"`
		}
		if err := json.Unmarshal(data, &doc); err != nil {
			t.Fatal(err)
		}
		slices.Reverse(doc.Log.Entries)
		es := make([]string, len(doc.Log.Entries))
		for i, e := range doc.Log.Entries {
			es[i] = string(e)
		}
		opts := ingest.Options{Endpoint: tc.endpoint}
		if a, b := scrubOK(t, data, opts), scrubOK(t, harDoc(es...), opts); !bytes.Equal(a, b) {
			t.Errorf("%s %q: entry order changed the output:\n%s\n%s", tc.file, tc.endpoint, a, b)
		}
	}
}

func TestScrubEndpointMismatch(t *testing.T) {
	data := readFixture(t, formatsDir+"/har/multi-origin.har")
	shapes := scrubOK(t, data, ingest.Options{Endpoint: apiEndpoint})
	survey := scrubOK(t, data, ingest.Options{})
	for name, tc := range map[string]struct {
		doc []byte
		ep  string
	}{
		"other host":     {shapes, "https://app.example.test/v1"},
		"other path":     {shapes, "https://api.example.test/v2"},
		"other port":     {shapes, "https://api.example.test:8443/v1"},
		"no endpoint":    {shapes, ""},
		"survey":         {survey, apiEndpoint},
		"survey, no ep":  {survey, ""},
		"same, port 443": {shapes, "https://api.example.test:443/v1"},
	} {
		_, _, err := Scrub(tc.doc, ingest.Options{Endpoint: tc.ep})
		if name == "same, port 443" {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		if !errors.Is(err, ErrEndpointMismatch) || !strings.Contains(err.Error(), "re-run plugit sync") {
			t.Errorf("%s: err = %v, want ErrEndpointMismatch", name, err)
		}
	}
}

func TestScrubRetemplateNeedsCapture(t *testing.T) {
	data := readFixture(t, formatsDir+"/har/multi-origin.har")
	shapes := scrubOK(t, data, ingest.Options{Endpoint: apiEndpoint, HARParams: []string{"/users/{}/orders"}})
	if !bytes.Contains(shapes, []byte(`"params":["/users/{}/orders"]`)) {
		t.Errorf("params not recorded: %s", shapes)
	}
	for _, p := range [][]string{nil, {"/users/{}"}} {
		if _, _, err := Scrub(shapes, ingest.Options{Endpoint: apiEndpoint, HARParams: p}); !errors.Is(err, ErrRetemplateNeedsCapture) {
			t.Errorf("params %q: err = %v, want ErrRetemplateNeedsCapture", p, err)
		}
	}
	if _, _, err := Scrub(shapes, ingest.Options{Endpoint: apiEndpoint, HARParams: []string{"/users/{}/orders"}, HARTemplating: LatestTemplating}); err != nil {
		t.Errorf("same params and explicit latest version: %v", err)
	}
	if _, _, err := Scrub(shapes, ingest.Options{Endpoint: apiEndpoint, HARTemplating: LatestTemplating + 1}); !errors.Is(err, ErrTemplatingVersion) {
		t.Errorf("unknown version: err = %v", err)
	}
}

func TestDecodeShapesSanitizes(t *testing.T) {
	data := readFixture(t, hostileDir+"/shapes-tampered.json")
	out, _, err := Scrub(data, ingest.Options{Endpoint: apiEndpoint})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{`"value"`, `"example"`, `"enum"`, `"default"`, `"const"`, "alice@x.com", "a b", "SeCrEt", "TRACE", "x-note", "survey"} {
		if bytes.Contains(out, []byte(bad)) {
			t.Errorf("output contains %q: %s", bad, out)
		}
	}
	s := decodeOut(t, out)
	if s.Skipped.Tampered < 10 || s.Skipped.Static != 0 {
		t.Errorf("skipped = %+v, want Tampered counted and no negative count", s.Skipped)
	}
	var got []string
	for _, op := range s.Operations {
		got = append(got, op.Method+" "+op.Path)
	}
	if want := []string{"GET /users", "POST /users", "PUT /users/{users_id}"}; !slices.Equal(got, want) {
		t.Errorf("operations %q, want %q", got, want)
	}
	if s.Operations[2].Body != nil {
		t.Error("an unmodelled body content type survived")
	}
	// Re-scrubbing the sanitized doc adds nothing.
	if again := scrubOK(t, out, ingest.Options{Endpoint: apiEndpoint}); !bytes.Equal(again, out) {
		t.Errorf("re-scrub changed the doc:\n%s\n%s", out, again)
	}

	// An unknown field, at any struct level, rejects the whole document,
	// without echoing it.
	minDoc := string(readFixture(t, formatsDir+"/har/shapes-min.json"))
	for name, doc := range map[string]string{
		"top level": strings.Replace(minDoc, `"templating":1`, `"templating":1,"SeCrEtKEY":1`, 1),
		"operation": strings.Replace(minDoc, `"count":3`, `"count":3,"value":"SeCrEtVAL"`, 1),
		"query":     strings.Replace(minDoc, `"name":"page"`, `"name":"page","value":"SeCrEtVAL"`, 1),
		"skipped":   strings.Replace(minDoc, `"outside_endpoint":4`, `"outside_endpoint":4,"SeCrEtCOUNT":1`, 1),
		"trailing":  minDoc + `{"SeCrEt":1}`,
		"syntax":    minDoc[:len(minDoc)/2],
	} {
		if doc == minDoc {
			t.Fatalf("%s: replacement missed", name)
		}
		_, err := decodeShapes([]byte(doc))
		if err == nil || !errors.Is(err, ingest.ErrInvalidSpec) || strings.Contains(err.Error(), "SeCrEt") {
			t.Errorf("%s: err = %v, want an invalid-spec error that echoes nothing", name, err)
		}
	}
}

func TestDecodeShapesUnknownVersion(t *testing.T) {
	for _, doc := range []string{
		`{"plugit_har_shapes":2,"templating":1,"skipped":{}}`,
		`{"plugit_har_shapes":0,"skipped":{}}`,
		`{"plugit_har_shapes":2,"something_new":true}`,
		`{"templating":1}`,
	} {
		if _, err := decodeShapes([]byte(doc)); !errors.Is(err, ErrUnsupportedHAR) {
			t.Errorf("%s: err = %v, want ErrUnsupportedHAR", doc, err)
		}
	}
	if _, err := decodeShapes([]byte(`{"plugit_har_shapes":1,"templating":9,"skipped":{}}`)); !errors.Is(err, ErrTemplatingVersion) {
		t.Errorf("templating 9: err = %v", err)
	}
}

// TestScrubNoValues (T20): no planted value in secrets.har reaches a survey
// or a scrub; the one in a path segment becomes a param.
func TestScrubNoValues(t *testing.T) {
	data := readFixture(t, hostileDir+"/secrets.har")
	for _, ep := range []string{"", apiEndpoint, "https://api.example.test"} {
		out, adv, err := Scrub(data, ingest.Options{Endpoint: ep})
		if err != nil {
			t.Fatalf("%q: %v", ep, err)
		}
		all := string(out) + strings.Join(adv, "\n")
		if m := secretToken.FindString(all); m != "" {
			t.Errorf("%q: %s survived:\n%s", ep, m, all)
		}
		if ep == apiEndpoint && !strings.Contains(string(out), `"path":"/items/{items_id}"`) {
			t.Errorf("the value path segment didn't become a param: %s", out)
		}
	}
}

// TestSkippedJSONTags: every Skipped count has a snake_case key in the shapes
// document, like the document's other keys.
func TestSkippedJSONTags(t *testing.T) {
	snake := regexp.MustCompile(`^[a-z]+(_[a-z]+)*$`)
	typ := reflect.TypeFor[Skipped]()
	seen := map[string]bool{}
	for i := range typ.NumField() {
		f := typ.Field(i)
		tag := f.Tag.Get("json")
		if !snake.MatchString(tag) || seen[tag] {
			t.Errorf("Skipped.%s has json tag %q, want a unique snake_case key", f.Name, tag)
		}
		seen[tag] = true
	}
	b, err := json.Marshal(Skipped{OutsideEndpoint: 4, BodyTooLarge: 1, ShapeBudget: 2, NonHTTP: 3})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{`"outside_endpoint":4`, `"body_too_large":1`, `"shape_budget":2`, `"non_http":3`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("%s lacks %s", b, k)
		}
	}
}
