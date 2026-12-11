package har

import (
	"encoding/json"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
)

// allocDuring runs f and returns how much TotalAlloc grew.
func allocDuring(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// liveHeapGrowth runs f on data and returns how much the live heap (after a
// GC) grew while f's result is still held. data is kept alive throughout, so
// the input itself is neither counted nor freed early.
func liveHeapGrowth(data []byte, f func() any) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	v := f()
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(v)
	runtime.KeepAlive(data)
	if after.HeapAlloc < before.HeapAlloc {
		return 0
	}
	return after.HeapAlloc - before.HeapAlloc
}

// TestNormalizeRequestDecodeBounded: a request with too many headers or form
// params is skipped as OverLimit before it is decoded, so neither the header
// names nor the Content-Type fallback scan allocate per element.
func TestNormalizeRequestDecodeBounded(t *testing.T) {
	many := strings.TrimSuffix(strings.Repeat("{},", (1<<20)/3), ",")
	for _, tc := range []struct{ name, req string }{
		{"headers", `{"method":"POST","url":"https://api.example.test/a","headers":[` + many + `],"postData":{"text":"{}"}}`},
		{"params", `{"method":"POST","url":"https://api.example.test/a","headers":[],"postData":{"mimeType":"application/x-www-form-urlencoded","params":[` + many + `]}}`},
		// encoding/json matches keys case-insensitively; so does the cap.
		{"headers in another case", `{"method":"GET","url":"https://api.example.test/a","HEADERS":[` + many + `]}`},
		{"params in another case", `{"method":"POST","url":"https://api.example.test/a","PostData":{"Params":[` + many + `]}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := harDoc(harEntry(tc.req))
			var es []entry
			var sk Skipped
			grew := allocDuring(func() { es, sk, _, _, _ = normalize(data, keepAll) })
			if len(es) != 0 || sk.OverLimit != 1 {
				t.Errorf("kept %d, OverLimit %d; want 0 and 1", len(es), sk.OverLimit)
			}
			t.Logf("TotalAlloc grew %d bytes for a %d KiB request", grew, len(tc.req)>>10)
			if !raceEnabled && grew > 256<<10 {
				t.Errorf("TotalAlloc grew %d bytes: the request was decoded", grew)
			}
		})
	}
	// At the limits, the entry is kept.
	hdrs := strings.TrimSuffix(strings.Repeat(`{"name":"a","value":"b"},`, maxHeaders), ",")
	es, sk, _ := mustNormalize(t, harDoc(harEntry(`{"method":"GET","url":"https://api.example.test/a","headers":[`+hdrs+`]}`)))
	if len(es) != 1 || sk.OverLimit != 0 {
		t.Errorf("%d headers: kept %d, OverLimit %d", maxHeaders, len(es), sk.OverLimit)
	}
}

// TestNormalizeContentTypeFallback: the Content-Type header value is found
// by the scanner, case-insensitively, and capped like the response MIME.
func TestNormalizeContentTypeFallback(t *testing.T) {
	for _, tc := range []struct {
		name, headers string
		want          *bodyShape
		sk            Skipped
	}{
		{"found", `[{"name":"X-A","value":"x"},{"value":"application/json","name":"CONTENT-TYPE"}]`,
			&bodyShape{"application/json", map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "integer"}}}}, Skipped{}},
		{"keys in another case", `[{"NAME":"content-type","Value":"application/json"}]`,
			&bodyShape{"application/json", map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "integer"}}}}, Skipped{}},
		{"missing", `[{"name":"X-A","value":"application/json"}]`, nil, Skipped{BodyNotModelled: 1}},
		{"over the cap", `[{"name":"Content-Type","value":"application/json; x=` + strings.Repeat("a", maxMIMEBytes) + `"}]`, nil, Skipped{BodyNotModelled: 1}},
		{"not a string", `[{"name":"Content-Type","value":7}]`, nil, Skipped{BodyNotModelled: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, sk, _ := mustNormalize(t, harDoc(harEntry(`{"method":"POST","url":"https://api.example.test/a","headers":`+tc.headers+`,"postData":{"text":"{\"a\":1}"}}`)))
			if len(es) != 1 || sk != tc.sk || !reflect.DeepEqual(es[0].body, tc.want) {
				t.Errorf("kept %d, skipped %+v, body %#v; want body %#v, skipped %+v", len(es), sk, es[0].body, tc.want, tc.sk)
			}
		})
	}
}

func TestNormalizeQueryNameCap(t *testing.T) {
	var q []string
	for i := range restutil.MaxInferProps + 1 {
		q = append(q, fmt.Sprintf("name%c%c=1", 'a'+i/26, 'a'+i%26))
	}
	es, sk, _ := mustNormalize(t, harDoc(get("https://api.example.test/a?"+strings.Join(q, "&"))))
	if len(es) != 1 || es[0].query != nil || sk.DroppedNames != len(q) {
		t.Errorf("query %v, DroppedNames %d; want no query and %d dropped", es[0].query, sk.DroppedNames, len(q))
	}
}

func TestNormalizeBodyNodeCap(t *testing.T) {
	// Three objects of 100 props, 4 nodes each: 1,204 nodes, over maxBodyNodes
	// though no object is over restutil.MaxInferProps.
	props := make([]string, 100)
	for i := range props {
		props[i] = fmt.Sprintf(`"p%c%c":{"a":{"b":{"c":1}}}`, 'a'+i/26, 'a'+i%26)
	}
	obj := "{" + strings.Join(props, ",") + "}"
	body := `{"x":` + obj + `,"y":` + obj + `,"z":` + obj + `}`
	es, sk, _ := mustNormalize(t, harDoc(post("https://api.example.test/a", "application/json", body)))
	if len(es) != 1 || sk.BodyTooLarge != 1 || !reflect.DeepEqual(es[0].body, &bodyShape{"application/json", map[string]any{"type": "object"}}) {
		t.Errorf("body %#v, skipped %+v; want a bare object and BodyTooLarge 1", es[0].body, sk)
	}
}

// TestNormalizeShapeBudget: across a capture, kept query and body shapes
// share maxKeptNodes; past it, entries keep only their method and path.
func TestNormalizeShapeBudget(t *testing.T) {
	if raceEnabled {
		t.Skip("a heap bound, and slow under -race; CI's race-off step runs it")
	}
	props := make([]string, 100)
	for i := range props {
		props[i] = fmt.Sprintf(`"p%c%c":{"a":{"b":{"c":1}}}`, 'a'+i/26, 'a'+i%26)
	}
	body := "{" + strings.Join(props, ",") + "}" // 401 nodes
	entries := make([]string, MaxEntries)
	for i := range entries {
		entries[i] = post(fmt.Sprintf("https://api.example.test/items/%d", i), "application/json", body)
	}
	data := harDoc(entries...)
	var es []entry
	var sk Skipped
	heap := liveHeapGrowth(data, func() any { es, sk, _, _, _ = normalize(data, keepAll); return es })
	withShape := maxKeptNodes / 401
	if len(es) != MaxEntries || sk.ShapeBudget != MaxEntries-withShape {
		t.Errorf("kept %d, ShapeBudget %d; want %d and %d", len(es), sk.ShapeBudget, MaxEntries, MaxEntries-withShape)
	}
	if es[withShape-1].body == nil || es[withShape].body != nil || es[withShape].query != nil {
		t.Errorf("entry %d should be the first without shapes", withShape)
	}
	t.Logf("live heap grew %d MiB across normalize", heap>>20)
	if heap > 100<<20 {
		t.Errorf("live heap %d MiB, want under 100 MiB", heap>>20)
	}
}

// TestNormalizeWideQueriesHeap is the reviewer's input (a): 1,000 entries,
// each with about 32 KB of distinct query names.
func TestNormalizeWideQueriesHeap(t *testing.T) {
	if raceEnabled {
		t.Skip("a heap bound, and slow under -race; CI's race-off step runs it")
	}
	entries := make([]string, 1000)
	for i := range entries {
		var q strings.Builder
		for j := 0; q.Len() < 32<<10; j++ {
			fmt.Fprintf(&q, "n%dx%d=1&", i, j)
		}
		entries[i] = get("https://api.example.test/a?" + q.String())
	}
	data := harDoc(entries...)
	var es []entry
	heap := liveHeapGrowth(data, func() any { es, _, _, _, _ = normalize(data, keepAll); return es })
	if len(es) != 1000 {
		t.Fatalf("kept %d", len(es))
	}
	t.Logf("live heap grew %d MiB across normalize", heap>>20)
	if heap > 100<<20 {
		t.Errorf("live heap %d MiB, want under 100 MiB", heap>>20)
	}
}

func TestNormalizeHeaderAdviceCap(t *testing.T) {
	var entries []string
	for i := range maxAdviceHeaders + 10 {
		entries = append(entries, harEntry(fmt.Sprintf(`{"method":"GET","url":"https://api.example.test/a","headers":[{"name":"X-H%c%c%c","value":"v"}]}`, 'a'+i/676, 'a'+i/26%26, 'a'+i%26)))
	}
	n := &normalizer{headers: map[string]string{}, rpc: map[string]int{}, keep: keepAll}
	if _, err := walkEntries(harDoc(entries...), func(req []byte, status int, mime, rtype string) error {
		n.add(req, status, mime, rtype)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(n.headers) != maxAdviceHeaders {
		t.Errorf("%d header names held, want the cap %d", len(n.headers), maxAdviceHeaders)
	}
}

func TestNormalizeQueryEdges(t *testing.T) {
	for _, tc := range []struct {
		url  string
		sk   Skipped
		kept int
	}{
		// JSON in a query param is not a GraphQL document.
		{"https://api.example.test/x?query=%7B%22name%22%3A%22rex%22%7D", Skipped{}, 1},
		{"https://api.example.test/x?query=%7B%20me%20%7D", Skipped{GraphQL: 1}, 0},
		{"https://api.example.test/x?query=%7B...F%7D", Skipped{GraphQL: 1}, 0},
		// A pair that doesn't decode is dropped and counted.
		{"https://api.example.test/x?a=%zz&b=1", Skipped{DroppedNames: 1}, 1},
	} {
		es, sk, _ := mustNormalize(t, harDoc(get(tc.url)))
		if len(es) != tc.kept || sk != tc.sk {
			t.Errorf("%s: kept %d, skipped %+v; want %d, %+v", tc.url, len(es), sk, tc.kept, tc.sk)
		}
	}
	// A form body that doesn't decode is counted the same way.
	_, sk, _ := mustNormalize(t, harDoc(post("https://api.example.test/f", "application/x-www-form-urlencoded", "a=%zz&b=1")))
	if sk.DroppedNames != 1 {
		t.Errorf("form: DroppedNames %d, want 1", sk.DroppedNames)
	}
}

// TestBadKeysStopsAtBareObjects: badKeys counts like InferSchema infers, so a
// bare object's children are never visited.
func TestBadKeysStopsAtBareObjects(t *testing.T) {
	var v any
	if err := json.Unmarshal([]byte(`{"ok":{"aB3dE5gH7jK9mN1pQ3sT":{"aB3dE5gH7jK9mN1pQ3sU":1}},"list":[{"aB3dE5gH7jK9mN1pQ3sV":1}]}`), &v); err != nil {
		t.Fatal(err)
	}
	if got := badKeys(v, 1); got != 2 {
		t.Errorf("badKeys = %d, want 2 (the nested key under a bare object isn't counted)", got)
	}
}

func TestSuggestHeaderCredentialWords(t *testing.T) {
	for _, name := range []string{"X-Jwt", "X-Bearer", "X-Credential-Id", "X-Pass-Code", "X-Otp", "X-Nonce", "X-Hmac", "X-Auth-User", "Set-Cookie", "Proxy-Foo"} {
		if suggestHeader(name, strings.ToLower(name)) {
			t.Errorf("%s suggested", name)
		}
	}
	if !suggestHeader("X-Tenant", "x-tenant") {
		t.Error("X-Tenant not suggested")
	}
}

// TestNormalizeSegmentsDoNotPinURL: kept segments and query names are copies,
// so a long query value in the URL doesn't stay live after normalize. (The
// reviewer's input had 50 KB values; 10 KB keeps the test light and still
// pins 50 MiB without the copies.)
func TestNormalizeSegmentsDoNotPinURL(t *testing.T) {
	if raceEnabled {
		t.Skip("a heap bound, and slow under -race; CI's race-off step runs it")
	}
	long := strings.Repeat("v", 10<<10)
	entries := make([]string, MaxEntries)
	for i := range entries {
		entries[i] = get(fmt.Sprintf("https://api.example.test/items/%d?q=%s&page=%s", i, long, long))
	}
	data := harDoc(entries...)
	var es []entry
	heap := liveHeapGrowth(data, func() any { es, _, _, _, _ = normalize(data, keepAll); return es })
	if len(es) != MaxEntries {
		t.Fatalf("kept %d", len(es))
	}
	t.Logf("live heap grew %d MiB across normalize", heap>>20)
	if heap > 16<<20 {
		t.Errorf("live heap %d MiB, want under 16 MiB: kept strings pin the URLs", heap>>20)
	}
}
