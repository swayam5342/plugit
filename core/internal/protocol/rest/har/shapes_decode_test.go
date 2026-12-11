package har

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

// A shapes document over maxShapesBytes is refused before any decode, with
// fixed text, and without allocating anything near its size.
func TestDecodeShapesTooLarge(t *testing.T) {
	for name, doc := range map[string][]byte{
		"marker first": []byte(`{"plugit_har_shapes":1,"endpoint":"` + strings.Repeat("a", 33<<20) + `"}`),
		"marker last":  []byte(`{"endpoint":"` + strings.Repeat("a", 33<<20) + `","plugit_har_shapes":1}`),
	} {
		var err error
		grew := allocDuring(func() { _, _, err = Scrub(doc, ingest.Options{Endpoint: apiEndpoint}) })
		if !errors.Is(err, errShapesTooLarge) || strings.Contains(err.Error(), "aaaa") {
			t.Errorf("%s: err = %v, want errShapesTooLarge", name, err)
		}
		if !raceEnabled && grew > 1<<20 {
			t.Errorf("%s: TotalAlloc grew %d bytes before the size check", name, grew)
		}
		if _, err := decodeShapes(doc); !errors.Is(err, errShapesTooLarge) {
			t.Errorf("%s: decodeShapes err = %v", name, err)
		}
	}
}

func TestParseEndpoint(t *testing.T) {
	for _, tc := range []struct{ in, display, origin string }{
		{"https://API.example.test:443/v1/", "https://api.example.test/v1", "https://api.example.test:443"},
		{"http://api.example.test:80", "http://api.example.test", "http://api.example.test:80"},
		{"https://api.example.test:8443/a/b", "https://api.example.test:8443/a/b", "https://api.example.test:8443"},
		{"https://api.example.test:65535", "https://api.example.test:65535", "https://api.example.test:65535"},
		{"https://xn--bcher-kva.example.test/v1", "https://xn--bcher-kva.example.test/v1", "https://xn--bcher-kva.example.test:443"},
		{"https://[::1]:443/x", "https://[::1]/x", "https://[::1]:443"},
	} {
		ep, err := parseEndpoint(tc.in)
		if err != nil || ep.display != tc.display || ep.origin != tc.origin {
			t.Errorf("%q: %+v, %v; want %q, %q", tc.in, ep, err, tc.display, tc.origin)
		}
	}
	for _, in := range []string{
		"https://bücher.example.test/v1", "https://b%C3%BCcher.example.test/v1",
		"https://api.example.test:0443/v1", "https://api.example.test:99999", "https://api.example.test:0",
		"https://api.example.test:65536", "https://api.example.test:+443",
		"https://api.example.test/v1/../admin", "https://api.example.test/./v1", "https://api.example.test/v1/%2e%2E",
		"https://a<b>.example.test", "https://a_b.example.test", "https://a!b.example.test/v1", "https://[fe80::1%25en0]",
		"https://[nothost]",
	} {
		if _, err := parseEndpoint(in); !errors.Is(err, errEndpoint) {
			t.Errorf("%q: err = %v, want errEndpoint", in, err)
		}
	}
}

// P1 params are order-free: stored sorted and deduplicated, and a re-scrub
// with them in another order succeeds.
func TestScrubParamsOrderFree(t *testing.T) {
	data := readFixture(t, formatsDir+"/har/multi-origin.har")
	a := []string{"/users/{}/orders", "/users/{}", "/users/{}"}
	b := []string{"/users/{}", "/users/{}/orders"}
	out := scrubOK(t, data, ingest.Options{Endpoint: apiEndpoint, HARParams: a})
	if !bytes.Contains(out, []byte(`"params":["/users/{}","/users/{}/orders"]`)) {
		t.Errorf("params not canonical: %s", out)
	}
	if !bytes.Equal(out, scrubOK(t, data, ingest.Options{Endpoint: apiEndpoint, HARParams: b})) {
		t.Error("param order changed a fresh scrub")
	}
	if again := scrubOK(t, out, ingest.Options{Endpoint: apiEndpoint, HARParams: b}); !bytes.Equal(again, out) {
		t.Errorf("reordered re-scrub changed the doc:\n%s\n%s", out, again)
	}
	// A hand-reordered document is put back in order, not counted.
	hand := bytes.Replace(out, []byte(`["/users/{}","/users/{}/orders"]`), []byte(`["/users/{}/orders","/users/{}"]`), 1)
	if again := scrubOK(t, hand, ingest.Options{Endpoint: apiEndpoint, HARParams: a}); !bytes.Equal(again, out) {
		t.Errorf("reordered doc:\n%s\nwant\n%s", again, out)
	}
}

// The reflection loop in sanitize calls Int on every Skipped field.
func TestSkippedFieldsAreInts(t *testing.T) {
	typ := reflect.TypeFor[Skipped]()
	for i := range typ.NumField() {
		if f := typ.Field(i); f.Type.Kind() != reflect.Int {
			t.Errorf("Skipped.%s is %s, want int", f.Name, f.Type)
		}
	}
}

func TestDecodeShapesSurvey(t *testing.T) {
	doc := `{"plugit_har_shapes":1,"templating":1,"survey":[
		{"origin":"https://b.example.test","count":2},
		{"origin":"","count":5},
		{"origin":"https://a.example.test","count":2},
		{"origin":"https://c.example.test","count":9},
		{"origin":"https://b.example.test","count":7},
		{"origin":"https://zero.example.test","count":0},
		{"origin":"https://neg.example.test","count":-3},
		{"origin":"https://API.example.test","count":1},
		{"origin":"https://api.example.test:443","count":1},
		{"origin":"https://api.example.test/v1","count":1},
		{"origin":"https://bücher.example.test","count":1},
		{"origin":"https://api.example.test:0443","count":1},
		{"origin":"","count":1}],
		"operations":[{"method":"GET","path":"/a","count":1},{"method":"GET","path":"/b","count":1}],
		"skipped":{}}`
	d, err := decodeShapes([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := []OriginRef{{"https://c.example.test", 9}, {"https://a.example.test", 2}, {"https://b.example.test", 2}, {"", 5}}
	if !slices.Equal(d.Survey, want) {
		t.Errorf("survey = %v, want %v", d.Survey, want)
	}
	// 2 duplicates, 2 counts < 1, 5 bad origins, 2 operations.
	if d.Operations != nil || d.Skipped.Tampered != 11 {
		t.Errorf("operations %v, tampered %d; want none, 11", d.Operations, d.Skipped.Tampered)
	}
}

// The accepted D4 limit: a word-shaped segment (letters only) is a literal,
// whatever it means to the app, so it stays in the path. A secret that looks
// like a route word can't be told from one.
func TestWordShapedSegmentStaysLiteral(t *testing.T) {
	out := scrubOK(t, harDoc(get(apiEndpoint+"/items/SeCrEtPATHSEGMENT")), ingest.Options{Endpoint: apiEndpoint})
	if !bytes.Contains(out, []byte(`"path":"/items/SeCrEtPATHSEGMENT"`)) {
		t.Errorf("want the word-shaped segment kept as a literal: %s", out)
	}
}

// A captured origin no endpoint could pin is a bad URL in a fresh survey,
// never a tampered item.
func TestSurveyUnpinnableOrigin(t *testing.T) {
	out := scrubOK(t, harDoc(get("https://api.example.test:0443/a"), get("https://api.example.test:99999/a"), get("https://ok.example.test/a")), ingest.Options{})
	s := decodeOut(t, out)
	if !slices.Equal(s.Survey, []OriginRef{{"https://ok.example.test", 1}}) || s.Skipped.BadURL != 2 || s.Skipped.Tampered != 0 {
		t.Errorf("survey %v, skipped %+v", s.Survey, s.Skipped)
	}
}
