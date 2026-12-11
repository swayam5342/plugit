package har

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/protocol/graphql"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/openapi"
)

const (
	formatsDir = "../../../../../testdata/formats"
	hostileDir = "../../../../../testdata/hostile/har"
)

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	return b
}

// walked is one walkEntries callback, with req copied out.
type walked struct {
	req          string
	status       int
	mime, rtype  string
	reqInsideDoc bool
}

func walkAll(t *testing.T, data []byte) ([]walked, string, error) {
	t.Helper()
	var got []walked
	v, err := walkEntries(data, func(req []byte, status int, mime, rtype string) error {
		got = append(got, walked{string(req), status, mime, rtype, subSlice(data, req)})
		return nil
	})
	return got, v, err
}

// subSlice reports whether sub is nil or shares data's backing array.
func subSlice(data, sub []byte) bool {
	if sub == nil {
		return true
	}
	if len(sub) == 0 {
		return false
	}
	for i := range data {
		if &data[i] == &sub[0] {
			return i+len(sub) <= len(data)
		}
	}
	return false
}

func TestDetect(t *testing.T) {
	for _, tc := range []struct {
		name          string
		data          []byte
		detect, shape bool
	}{
		{"raw har", []byte(`{"log":{"version":"1.2","entries":[]}}`), true, false},
		{"chrome export", readFixture(t, formatsDir+"/har/chrome-petshop.har"), true, false},
		{"firefox export", readFixture(t, formatsDir+"/har/firefox-petshop.har"), true, false},
		{"shapes doc", []byte(`{"plugit_har_shapes":1,"templating":1,"endpoint":"https://api.example.test"}`), false, true},
		{"postman", readFixture(t, formatsDir+"/postman/pets.postman.json"), false, false},
		{"openapi", readFixture(t, formatsDir+"/openapi/openapi.json"), false, false},
		{"openapi yaml", readFixture(t, formatsDir+"/openapi/openapi.yaml"), false, false},
		{"introspection", readFixture(t, formatsDir+"/graphql-introspection/user.introspection.json"), false, false},
		{"log nested", []byte(`{"a":{"log":{}}}`), false, false},
		// Raw keys, as Scrub reads them: whichever marker comes first wins,
		// and an escaped marker is no marker.
		{"shapes first", []byte(`{"plugit_har_shapes":1,"log":{}}`), false, true},
		{"log first", []byte(`{"log":{},"plugit_har_shapes":1}`), true, false},
		{"escaped shapes key", []byte(`{"plugit\u005fhar_shapes":1}`), false, false},
		// A root log that isn't an object is no capture: the input falls
		// through to the other formats.
		{"openapi with a log string", []byte(`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},"log":"x"}`), false, false},
		{"introspection with a log string", []byte(`{"log":"x","data":{"__schema":{"queryType":{"name":"Query"},"types":[]}}}`), false, false},
		{"log array, then shapes", []byte(`{"log":[],"plugit_har_shapes":1}`), false, true},
		{"escaped log key", []byte(`{"l\u006fg":{}}`), false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Detect(tc.data); got != tc.detect {
				t.Errorf("Detect = %v, want %v", got, tc.detect)
			}
			if got := IsShapes(tc.data); got != tc.shape {
				t.Errorf("IsShapes = %v, want %v", got, tc.shape)
			}
			if got := DetectAny(tc.data); got != (tc.detect || tc.shape) {
				t.Errorf("DetectAny = %v", got)
			}
		})
	}
}

// The inputs har no longer claims are the other formats'.
func TestRootLogStringFallsThrough(t *testing.T) {
	if !openapi.IsOpenAPI([]byte(`{"openapi":"3.0.3","info":{"title":"t","version":"1"},"paths":{},"log":"x"}`)) {
		t.Error("openapi doesn't detect it")
	}
	if !graphql.DetectIntrospection([]byte(`{"log":"x","data":{"__schema":{"queryType":{"name":"Query"},"types":[]}}}`)) {
		t.Error("introspection doesn't detect it")
	}
}

func TestWalkEntries(t *testing.T) {
	data := []byte("\xef\xbb\xbf" + `{"log":{"entries":[
	 {"_resourceType":"fetch","request":{"method":"GET","url":"https://a.example.test/x"},
	  "response":{"status":200,"content":{"mimeType":"application/json; charset=utf-8","text":"{\"q\\\"\\\\\\u0041\":[{]}"}}},
	 {"response":{"status":0},"request":{"method":"POST","url":"u","postData":{"text":"\"}]"}}},
	 {"request":[1],"response":{"status":"200","content":[]}},
	 {"request":{"a":1},"request":{"method":"PUT","url":"v"},"response":{"status":201},"response":{"status":204,"content":{"mimeType":"text/plain"}}}
	],"version":"1.1"},"other":{"x":[1,2,{"y":null}]}}`)
	got, v, err := walkAll(t, data)
	if err != nil {
		t.Fatalf("walkEntries: %v", err)
	}
	if v != "1.1" {
		t.Errorf("version = %q, want 1.1", v)
	}
	want := []walked{
		{`{"method":"GET","url":"https://a.example.test/x"}`, 200, "application/json; charset=utf-8", "fetch", true},
		{`{"method":"POST","url":"u","postData":{"text":"\"}]"}}`, 0, "", "", true},
		{"", 0, "", "", true}, // a request that isn't an object, a status that isn't a number
		{`{"method":"PUT","url":"v"}`, 204, "text/plain", "", true}, // duplicate keys: the last wins
	}
	if len(got) != len(want) {
		t.Fatalf("got %d entries %+v, want %d", len(got), got, len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("entry %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestWalkVersion(t *testing.T) {
	for _, tc := range []struct{ doc, want string }{
		{`{"log":{"entries":[]}}`, "1.2"},
		{`{"log":{"version":"","entries":[]}}`, "1.2"},
		{`{"log":{"version":"1.2","entries":[]}}`, "1.2"},
		{`{"log":{"entries":[],"version":"1.1"}}`, "1.1"},
	} {
		if _, v, err := walkAll(t, []byte(tc.doc)); err != nil || v != tc.want {
			t.Errorf("%s: version %q, err %v; want %q", tc.doc, v, err, tc.want)
		}
	}
}

func TestUnsupportedVersion(t *testing.T) {
	for _, doc := range []string{
		`{"log":{"version":"2.0","entries":[{"request":{},"response":{"status":200}}]}}`,
		`{"log":{"version":1.2,"entries":[]}}`,
		`{"log":{"version":"1.3","entries":[]}}`,
	} {
		calls := 0
		_, err := walkEntries([]byte(doc), func([]byte, int, string, string) error { calls++; return nil })
		if !errors.Is(err, ErrUnsupportedHAR) {
			t.Errorf("%s: err = %v, want ErrUnsupportedHAR", doc, err)
		}
		if calls != 0 {
			t.Errorf("%s: %d entries walked before the version check", doc, calls)
		}
		if _, _, _, _, err := normalize([]byte(doc), keepAll); !errors.Is(err, ErrUnsupportedHAR) {
			t.Errorf("normalize(%s): err = %v, want ErrUnsupportedHAR", doc, err)
		}
	}
}

// TestWalkRejects: hostile or broken input fails cleanly, never echoing a
// byte of the input in the error.
func TestWalkRejects(t *testing.T) {
	deep := `{"log":{"entries":[{"x":` + strings.Repeat("[", maxScanDepth+10) + strings.Repeat("]", maxScanDepth+10) + `}]}}`
	for _, tc := range []struct {
		name, doc   string
		unsupported bool
	}{
		{"empty", ``, true},
		{"array root", `[{"log":{}}]`, true},
		{"no log", `{"logs":{"entries":[]}}`, true},
		{"log not object", `{"log":[]}`, true},
		{"no entries", `{"log":{"version":"1.2"}}`, true},
		{"entries not array", `{"log":{"entries":{}}}`, true},
		{"entry not object", `{"log":{"entries":[{"request":{}},"SECRETVALUE"]}}`, true},
		{"truncated", `{"log":{"entries":[{"request":{"url":"SECRETVALUE`, false},
		{"truncated escape", `{"log":{"entries":[{"a":"SECRETVALUE\`, false},
		{"bad escape", `{"log":{"entries":[{"a":"SECRETVALUE\x"}]}}`, false},
		{"bad unicode escape", `{"log":{"entries":[{"a":"SECRETVALUE\u12G4"}]}}`, false},
		{"short unicode escape", `{"log":{"entries":[{"a":"SECRETVALUE\u12`, false},
		{"control char", "{\"log\":{\"entries\":[{\"a\":\"SECRETVALUE\n\"}]}}", false},
		{"bare word", `{"log":{"entries":[{"a":SECRETVALUE}]}}`, false},
		{"bad literal", `{"log":{"entries":[{"a":tru}]}}`, false},
		{"missing colon", `{"log":{"entries":[{"SECRETVALUE" 1}]}}`, false},
		{"trailing data", `{"log":{"entries":[]}} SECRETVALUE`, false},
		{"mismatched brackets", `{"log":{"entries":[{"a":[1}]}}`, false},
		{"trailing comma", `{"log":{"entries":[{"a":1,}]}}`, false},
		{"too deep", deep, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := walkAll(t, []byte(tc.doc))
			if err == nil {
				t.Fatal("walkEntries accepted it")
			}
			if tc.unsupported && !errors.Is(err, ErrUnsupportedHAR) {
				t.Errorf("err = %v, want ErrUnsupportedHAR", err)
			}
			if strings.Contains(err.Error(), "SECRETVALUE") {
				t.Errorf("error echoes the input: %v", err)
			}
		})
	}
}

// TestWalkDeepInitiator: Chrome's _initiator async stack chains nest far
// deeper than maxDepth; 500 levels are accepted.
func TestWalkDeepInitiator(t *testing.T) {
	chain := strings.Repeat(`{"parent":`, 500) + `{}` + strings.Repeat(`}`, 500)
	got, _, err := walkAll(t, []byte(`{"log":{"entries":[{"_initiator":`+chain+`,"request":{"method":"GET","url":"https://a.example.test/"},"response":{"status":200}}]}}`))
	if err != nil || len(got) != 1 || got[0].status != 200 {
		t.Errorf("got %+v, err %v", got, err)
	}
}

func TestWalkCallbackError(t *testing.T) {
	stop := errors.New("stop")
	calls := 0
	_, err := walkEntries([]byte(`{"log":{"entries":[{},{}]}}`), func([]byte, int, string, string) error { calls++; return stop })
	if !errors.Is(err, stop) || calls != 1 {
		t.Errorf("err = %v after %d calls, want stop after 1", err, calls)
	}
}

func TestWalkCapsShortStrings(t *testing.T) {
	long := strings.Repeat("a", maxMIMEBytes+1)
	got, _, err := walkAll(t, []byte(`{"log":{"entries":[{"_resourceType":"`+long+`","response":{"status":200,"content":{"mimeType":"`+long+`"}}}]}}`))
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, err %v", got, err)
	}
	if got[0].mime != "" || got[0].rtype != "" {
		t.Errorf("over-long strings kept: mime %d bytes, resource type %d bytes", len(got[0].mime), len(got[0].rtype))
	}
}

// TestWalkSkipsResponseTextWithoutAlloc (N1, Review Focus 3): a 50 MiB
// response body is scanned, never allocated.
func TestWalkSkipsResponseTextWithoutAlloc(t *testing.T) {
	if raceEnabled {
		t.Skip("heap accounting is not meaningful under -race")
	}
	var b bytes.Buffer
	b.WriteString(`{"log":{"version":"1.2","entries":[{"_resourceType":"fetch","request":{"method":"GET","url":"https://api.example.test/v1/pets?limit=10","headers":[{"name":"X-Tenant","value":"t1"}]},"response":{"status":200,"content":{"mimeType":"application/json","text":"`)
	chunk := []byte(`{\"id\":1,\"name\":\"rex\\u0041\"},`)
	for b.Len() < 50<<20 {
		b.Write(chunk)
	}
	b.WriteString(`"}}}]}}`)
	data := b.Bytes()
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	entries, _, _, _, err := normalize(data, keepAll)
	runtime.ReadMemStats(&after)
	if err != nil || len(entries) != 1 {
		t.Fatalf("normalize: %d entries, err %v", len(entries), err)
	}
	grew := after.TotalAlloc - before.TotalAlloc
	t.Logf("TotalAlloc grew %d bytes for a %d MiB capture", grew, len(data)>>20)
	if grew >= 4<<20 {
		t.Errorf("TotalAlloc grew %d bytes, want < 4 MiB: the response body was allocated", grew)
	}
}
