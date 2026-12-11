package core

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/curate"
	"github.com/swayam5342/plugit/core/internal/formats"
	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/jsonpick"
	"github.com/swayam5342/plugit/core/internal/naming"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/internal/schema"
	"github.com/swayam5342/plugit/core/internal/tokens"
	"github.com/swayam5342/plugit/core/model"
)

// errText is err's message, or "" for nil.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// The setting checks an app validates its config with are the library's:
// the same verdicts and the same messages (config's errors pin them), and
// policy errors stay errors.Is ErrInvalidPolicy.
func TestSettingChecksMatchLibrary(t *testing.T) {
	for _, s := range []string{"read-only", "confirm-writes", "full", "yolo", "Read-Only"} { // "": TestEmptyModeIsReadOnlyEverywhere
		_, want := policy.ParseMode(s)
		if got := CheckMode(Mode(s)); errText(got) != errText(want) || (got != nil && !errors.Is(got, ErrInvalidPolicy)) {
			t.Errorf("CheckMode(%q) = %v, want %v", s, got, want)
		}
	}
	for _, s := range []string{"", "allow", "confirm", "deny", "never"} {
		_, want := policy.ParseOverride(s)
		if got := CheckPolicy(Policy(s)); errText(got) != errText(want) || (got != nil && !errors.Is(got, ErrInvalidPolicy)) {
			t.Errorf("CheckPolicy(%q) = %v, want %v", s, got, want)
		}
	}
	for _, s := range []string{"", "5/min", "1/sec", "3/hour", "0/min", "lots", "-1/min", "99999999999999999999/min"} {
		_, want := policy.ParseRate(s)
		if got := CheckRate(s); errText(got) != errText(want) {
			t.Errorf("CheckRate(%q) = %v, want %v", s, got, want)
		}
	}
	many := make([]string, jsonpick.MaxPaths+1)
	for i := range many {
		many[i] = fmt.Sprintf("f%d", i)
	}
	for _, f := range [][]string{nil, {"id"}, {"items[*].id", "name"}, {""}, {"a..b"}, {"id", "id"}, many} {
		_, want := jsonpick.Parse(f)
		if got := CheckResponseFields(f); errText(got) != errText(want) {
			t.Errorf("CheckResponseFields(%q) = %v, want %v", f, got, want)
		}
	}
	for _, s := range []string{"", "ok_name-1", "has space", "dot.name", string(make([]byte, MaxNameLen)), "x" + string(make([]byte, MaxNameLen))} {
		if got, want := ValidToolName(s), naming.ValidToolName(s); got != want {
			t.Errorf("ValidToolName(%q) = %v, want %v", s, got, want)
		}
	}
	if !ValidToolName(strings.Repeat("x", MaxNameLen)) || ValidToolName(strings.Repeat("x", MaxNameLen+1)) {
		t.Errorf("ValidToolName: %d characters must pass and %d fail", MaxNameLen, MaxNameLen+1)
	}
	if MaxNameLen != naming.MaxNameLen {
		t.Error("MaxNameLen drifted from naming's")
	}
	for _, s := range []string{"plain", "a\x1b[31mred\x00", "bidi\u202eevil", "long long long long", ""} {
		for _, n := range []int{0, 5, 40} {
			if got, want := CleanText(s, n), naming.CleanText(s, n); got != want {
				t.Errorf("CleanText(%q, %d) = %q, want %q", s, n, got, want)
			}
		}
	}
	for _, h := range []string{"Authorization", "cookie", "Host", "Proxy-Authorization", "X-Forwarded-For", "Content-Length", "X-Api-Key", "Accept"} {
		if got, want := IsForbiddenHeader(h), schema.IsForbiddenHeader(h); got != want {
			t.Errorf("IsForbiddenHeader(%q) = %v, want %v", h, got, want)
		}
	}
	for _, p := range []model.Protocol{model.REST, model.GraphQL, model.GRPC, "soap"} {
		if got, want := FormatNames(p), formats.NamesFor(p); !slices.Equal(got, want) {
			t.Errorf("FormatNames(%q) = %v, want %v", p, got, want)
		}
	}
}

// CacheKey is the parse request's key: equal to the library's for the same
// request (cache files on disk are named by it), and blind to Trusted and
// Runner, which change where the parse runs, not its result.
func TestLoadOptionsCacheKey(t *testing.T) {
	o := LoadOptions{Format: "graphql-sdl", Prefix: "gh", AllowUnsafePaths: true, SelectionDepth: 3, MaxFields: 50,
		ResponseFields: map[string]map[string][]string{"default": {"query user": {"id"}}}, Endpoint: "https://api.example.test/graphql",
		HARTemplating: 1, HARParams: []string{"/users/{}"}}
	want, err := ingest.Request{Format: o.Format, Options: ingest.Options{Prefix: o.Prefix, AllowUnsafePaths: true,
		SelectionDepth: 3, MaxFields: 50, ResponseFields: o.ResponseFields, Endpoint: o.Endpoint,
		HARTemplating: 1, HARParams: o.HARParams}}.SHA256()
	if err != nil {
		t.Fatal(err)
	}
	got, err := o.CacheKey()
	if err != nil || got != want {
		t.Fatalf("CacheKey = %q, %v; want %q", got, err, want)
	}
	o.Trusted, o.Runner = true, &ParseRunner{Exe: "x"}
	if again, _ := o.CacheKey(); again != want {
		t.Error("Trusted or Runner changed the cache key")
	}
	o.Prefix = "other"
	if other, _ := o.CacheKey(); other == want {
		t.Error("a different prefix kept the cache key")
	}
}

// CheckHARParams is the check the HAR scrub applies to param patterns: an
// app validates its config with it before any parse, so the two never
// disagree. Errors wrap ErrHARParamPattern and never echo a pattern.
func TestCheckHARParams(t *testing.T) {
	many := make([]string, 257)
	for i := range many {
		many[i] = "/a/{}"
	}
	for _, tc := range []struct {
		params []string
		ok     bool
	}{
		{nil, true},
		{[]string{"/users/{}"}, true},
		{[]string{"/users/{}/settings", "/{}"}, true},
		{[]string{"users/{}"}, false},
		{[]string{"/"}, false},
		{[]string{"/users/me"}, false},
		{[]string{"/users/{id}"}, false},
		{[]string{"/users//{}"}, true}, // an empty segment is structure
		{[]string{"/teams/{}/"}, true},
		{[]string{"//"}, false},
		{[]string{"/users/alice@x.test/{}"}, false},
		{[]string{"/users/{}", "/secret-0123456789abcdef0123456789abcdef/{}"}, false},
		{many, false},
	} {
		err := CheckHARParams(tc.params)
		if (err == nil) != tc.ok || (err != nil && !errors.Is(err, ErrHARParamPattern)) {
			t.Errorf("CheckHARParams(%q) = %v, want ok=%v", tc.params, err, tc.ok)
		}
		if err != nil && (strings.Contains(err.Error(), "alice") || strings.Contains(err.Error(), "0123456789abcdef")) {
			t.Errorf("CheckHARParams echoes a pattern: %v", err)
		}
	}
}

// The TUI's per-tool numbers are the library's: a tool's prepared form, its
// token estimate (EstimateTokens is their sum) and the display format; and
// a mode lists what the server lists ("" is read-only).
func TestToolDisplayMatchesLibrary(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "testdata", "specs", "petstore3.json"))
	if err != nil {
		t.Fatal(err)
	}
	mRes, err := Load(t.Context(), data, LoadOptions{Trusted: true})
	m := mRes.Manifest
	if err != nil {
		t.Fatal(err)
	}
	sel, err := Select(m, Selection{Safety: []string{"read-only", "write", "destructive"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	hidden := []string{"api_key", "name"} // a header and a body field of the Petstore
	sum := 0
	for _, tl := range sel.Tools() {
		want := schema.Prepare(tl, schema.Options{Fixed: hidden})
		if got := Prepare(tl, hidden); !reflect.DeepEqual(got, want) {
			t.Errorf("Prepare(%s) differs from schema.Prepare", tl.Key)
		}
		n := EstimateToolTokens(tl, hidden)
		if n != tokens.Tool(want) {
			t.Errorf("EstimateToolTokens(%s) = %d, want %d", tl.Key, n, tokens.Tool(want))
		}
		sum += n
	}
	if got := EstimateTokens(sel, hidden); got != sum || sum == 0 {
		t.Errorf("EstimateTokens = %d, want the sum %d", got, sum)
	}
	for _, n := range []int{0, 999, 1000, 9949, 9950, 123456} {
		if got, want := FormatTokens(n), tokens.Format(n); got != want {
			t.Errorf("FormatTokens(%d) = %q, want %q", n, got, want)
		}
	}
	for _, s := range []model.Safety{model.ReadOnly, model.Write, model.Destructive} {
		for _, mode := range []string{"read-only", "confirm-writes", "full", "yolo"} {
			if got, want := ModeLists(s, Mode(mode)), policy.Lists(s, policy.Mode(mode)); got != want {
				t.Errorf("ModeLists(%v, %q) = %v, want %v", s, mode, got, want)
			}
		}
		if ModeLists(s, "") != ModeLists(s, ModeReadOnly) {
			t.Errorf("ModeLists(%v, \"\") isn't read-only's", s)
		}
	}
	if MaxDescription != naming.DefaultMaxDescription {
		t.Error("MaxDescription drifted from naming's")
	}
}

// A diff is Empty exactly when curate's is: nothing added, removed or
// changed, the same servers, and no response-field errors.
func TestManifestDiffEmpty(t *testing.T) {
	a := &model.Manifest{Tools: []model.Tool{{Key: "GET /a", Name: "a"}}}
	b := &model.Manifest{Tools: []model.Tool{{Key: "GET /a", Name: "a"}, {Key: "GET /b", Name: "b"}}}
	for _, pair := range [][2]*model.Manifest{{a, a}, {a, b}, {b, a}, {&model.Manifest{}, &model.Manifest{}}} {
		if got, want := Diff(pair[0], pair[1]).Empty(), curate.Diff(pair[0], pair[1]).Empty(); got != want {
			t.Errorf("Empty() = %v, want %v", got, want)
		}
	}
	if !Diff(a, a).Empty() || Diff(a, b).Empty() || (ManifestDiff{ServersChanged: true}).Empty() || (ManifestDiff{FieldErrors: []FieldError{{}}}).Empty() {
		t.Error("Empty")
	}
}

// SnapshotFor saves the scrubbed copy when the format made one, else the
// input as is.
func TestLoadResultSnapshotFor(t *testing.T) {
	in := []byte("raw input")
	if got := (LoadResult{}).SnapshotFor(in); string(got) != "raw input" {
		t.Errorf("no snapshot: SnapshotFor = %q, want the input", got)
	}
	if got := (LoadResult{Snapshot: []byte("shapes")}).SnapshotFor(in); string(got) != "shapes" {
		t.Errorf("a snapshot: SnapshotFor = %q, want it", got)
	}
}
