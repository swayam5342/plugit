package har

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
)

// harDoc wraps entries (JSON objects) in a HAR 1.2 log.
func harDoc(entries ...string) []byte {
	return []byte(`{"log":{"version":"1.2","creator":{"name":"test","version":"1"},"entries":[` + strings.Join(entries, ",") + `]}}`)
}

// harEntry is one entry with a JSON response; request is the request object.
func harEntry(request string) string {
	return `{"_resourceType":"fetch","request":` + request + `,"response":{"status":200,"content":{"mimeType":"application/json","text":"{}"}}}`
}

func get(url string) string { return harEntry(`{"method":"GET","url":"` + url + `","headers":[]}`) }

func post(url, mime, text string) string {
	t, _ := json.Marshal(text)
	return harEntry(`{"method":"POST","url":"` + url + `","headers":[],"postData":{"mimeType":"` + mime + `","text":` + string(t) + `}}`)
}

func mustNormalize(t *testing.T, data []byte) ([]entry, Skipped, []string) {
	t.Helper()
	es, sk, adv, err := normalize(data)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	return es, sk, adv
}

// noise.har holds one or more entries for every skip-table row; these are its
// counts. Its kept entries are the four api.example.test requests at the top.
const (
	noiseKept            = 5
	noiseIncomplete      = 2 // status 0; no response at all
	noiseNonHTTP         = 5 // data:, blob:, chrome-extension:, moz-extension:, wss:
	noiseBadURL          = 3 // no host, a broken host, a request that isn't an object
	noiseOverLimit       = 1 // 33 path segments
	noiseMethod          = 3 // TRACE, CONNECT, lower-case get
	noiseTraceSeen       = 1
	noisePreflight       = 1
	noiseNavigation      = 2 // _resourceType document; text/html from an xhr
	noiseStatic          = 6 // image; stylesheet, script and font by MIME; ping; woff by MIME
	noiseGraphQL         = 5 // query, mutation, { shorthand, persisted query, persisted query over GET
	noiseBodyNotModelled = 1 // a text/plain body
	noiseDroppedNames    = 2 // a token-like query name and a token-like form field
)

func TestNormalizeSkips(t *testing.T) {
	es, sk, adv := mustNormalize(t, readFixture(t, hostileDir+"/noise.har"))
	want := Skipped{
		Static: noiseStatic, Navigation: noiseNavigation, Preflight: noisePreflight, NonHTTP: noiseNonHTTP,
		Incomplete: noiseIncomplete, Method: noiseMethod, TraceSeen: noiseTraceSeen, GraphQL: noiseGraphQL,
		BadURL: noiseBadURL, OverLimit: noiseOverLimit, BodyNotModelled: noiseBodyNotModelled, DroppedNames: noiseDroppedNames,
	}
	if sk != want {
		t.Errorf("Skipped = %+v\nwant      %+v", sk, want)
	}
	if len(es) != noiseKept {
		t.Errorf("kept %d entries, want %d: %#v", len(es), noiseKept, es)
	}
	for _, e := range es {
		if e.origin != "https://api.example.test:443" {
			t.Errorf("kept an entry on %s", e.origin)
		}
	}
	wantGQL := fmt.Sprintf("%d GraphQL requests skipped: add the GraphQL API itself with plugit add <url> --introspect", noiseGraphQL)
	found := false
	for _, a := range adv {
		found = found || a == wantGQL
	}
	if !found {
		t.Errorf("advice %q lacks %q", adv, wantGQL)
	}
}

func TestNormalizeTypesOnly(t *testing.T) {
	es, sk, _ := mustNormalize(t, harDoc(get("https://api.example.test/v1/search?page=2&q=cats&on=true&r=1.5&id=1&id=2&neg=-3&big=1e3&nan=NaN&sp=2%20&mix=1&mix=x")))
	if len(es) != 1 || sk != (Skipped{}) {
		t.Fatalf("got %d entries, skipped %+v", len(es), sk)
	}
	str := map[string]any{"type": "string"}
	want := map[string]any{
		"page": map[string]any{"type": "integer"},
		"q":    str,
		"on":   map[string]any{"type": "boolean"},
		"r":    map[string]any{"type": "number"},
		"id":   map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
		"neg":  map[string]any{"type": "integer"},
		"big":  map[string]any{"type": "number"},
		"nan":  str,
		"sp":   str,
		"mix":  map[string]any{"type": "array", "items": map[string]any{}},
	}
	if !reflect.DeepEqual(es[0].query, want) {
		t.Errorf("query = %v\nwant    %v", es[0].query, want)
	}
	if es[0].method != "GET" || es[0].origin != "https://api.example.test:443" || !reflect.DeepEqual(es[0].segments, []string{"v1", "search"}) {
		t.Errorf("pathKey = %+v", es[0].pathKey)
	}
}

func TestNormalizeBodies(t *testing.T) {
	obj := func(props map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": props}
	}
	str := map[string]any{"type": "string"}
	for _, tc := range []struct {
		name  string
		entry string
		want  *bodyShape
		sk    Skipped
	}{
		{"json", post("https://api.example.test/pets", "application/json", `{"name":"rex","age":3,"tags":["a"]}`),
			&bodyShape{"application/json", obj(map[string]any{"name": str, "age": map[string]any{"type": "integer"}, "tags": map[string]any{"type": "array", "items": str}})}, Skipped{}},
		{"json suffix", post("https://api.example.test/pets", "application/vnd.api+json; charset=utf-8", `{"a":true}`),
			&bodyShape{"application/json", obj(map[string]any{"a": map[string]any{"type": "boolean"}})}, Skipped{}},
		{"json with a token key", post("https://api.example.test/pets", "application/json", `{"aB3dE5gH7jK9mN1pQ3sT":1}`),
			&bodyShape{"application/json", map[string]any{"type": "object"}}, Skipped{DroppedNames: 1}},
		{"json array", post("https://api.example.test/pets", "application/json", `[1]`),
			&bodyShape{"application/json", map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}}, Skipped{}},
		{"broken json", post("https://api.example.test/pets", "application/json", `{"a":`), nil, Skipped{BodyNotModelled: 1}},
		{"form text", post("https://api.example.test/login", restutil.CTForm, `user=a&pass=b&user=c`),
			&bodyShape{restutil.CTForm, obj(map[string]any{"user": str, "pass": str})}, Skipped{}},
		{"form params", harEntry(`{"method":"POST","url":"https://api.example.test/login","postData":{"mimeType":"application/x-www-form-urlencoded","text":"x","params":[{"name":"user","value":"a"}]}}`),
			&bodyShape{restutil.CTForm, obj(map[string]any{"user": str})}, Skipped{}},
		{"multipart params", harEntry(`{"method":"POST","url":"https://api.example.test/up","postData":{"mimeType":"multipart/form-data; boundary=zz","params":[{"name":"note","value":"n"},{"name":"file","fileName":"a.png","contentType":"image/png"}]}}`),
			&bodyShape{restutil.CTMultipart, obj(map[string]any{"note": str, "file": map[string]any{"type": "string", "format": "binary"}})}, Skipped{}},
		{"multipart text", post("https://api.example.test/up", "multipart/form-data; boundary=zz",
			"--zz\r\nContent-Disposition: form-data; name=\"note\"\r\n\r\nhello\r\n--zz\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.png\"\r\nContent-Type: image/png\r\n\r\nPNG\r\n--zz--\r\n"),
			&bodyShape{restutil.CTMultipart, obj(map[string]any{"note": str, "file": map[string]any{"type": "string", "format": "binary"}})}, Skipped{}},
		{"content type from the header", harEntry(`{"method":"POST","url":"https://api.example.test/pets","headers":[{"name":"content-type","value":"application/json"}],"postData":{"text":"{\"a\":1}"}}`),
			&bodyShape{"application/json", obj(map[string]any{"a": map[string]any{"type": "integer"}})}, Skipped{}},
		{"plain text", post("https://api.example.test/pets", "text/plain", `hello`), nil, Skipped{BodyNotModelled: 1}},
		{"empty body", post("https://api.example.test/pets", "application/json", ``), nil, Skipped{}},
		{"too large", post("https://api.example.test/pets", "application/json", `"`+strings.Repeat("a", maxBodyInfer)+`"`), nil, Skipped{BodyTooLarge: 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, sk, _ := mustNormalize(t, harDoc(tc.entry))
			if len(es) != 1 {
				t.Fatalf("kept %d entries, skipped %+v", len(es), sk)
			}
			if sk != tc.sk {
				t.Errorf("Skipped = %+v, want %+v", sk, tc.sk)
			}
			if !reflect.DeepEqual(es[0].body, tc.want) {
				t.Errorf("body = %#v\nwant   %#v", es[0].body, tc.want)
			}
		})
	}
}

func TestNormalizeEntryLimit(t *testing.T) {
	entries := make([]string, MaxEntries+3)
	for i := range entries {
		entries[i] = get(fmt.Sprintf("https://api.example.test/items/%d", i))
	}
	es, sk, _ := mustNormalize(t, harDoc(entries...))
	if len(es) != MaxEntries || sk.OverLimit != 3 {
		t.Errorf("kept %d, OverLimit %d; want %d and 3", len(es), sk.OverLimit, MaxEntries)
	}
	if got := es[MaxEntries-1].segments[1]; got != fmt.Sprint(MaxEntries-1) {
		t.Errorf("last kept entry is items/%s, want log order", got)
	}
}

func TestNormalizePaths(t *testing.T) {
	long := strings.Repeat("/a", maxPathSegments)
	for _, tc := range []struct {
		url  string
		want []string
	}{
		{"https://api.example.test", nil},
		{"https://api.example.test/", nil},
		{"https://api.example.test/users/", []string{"users", ""}},
		{"https://api.example.test/a//b", []string{"a", "", "b"}},
		{"https://api.example.test/%7Euser/alice%40x.com", []string{"%7Euser", "alice%40x.com"}},
		{"https://user:pw@API.Example.Test:443/x#frag", []string{"x"}},
		{"https://api.example.test" + long, strings.Split(long[1:], "/")},
	} {
		es, sk, _ := mustNormalize(t, harDoc(get(tc.url)))
		if len(es) != 1 {
			t.Errorf("%s: kept %d, skipped %+v", tc.url, len(es), sk)
			continue
		}
		if !reflect.DeepEqual(es[0].segments, tc.want) || es[0].origin != "https://api.example.test:443" {
			t.Errorf("%s: %s %q, want %q", tc.url, es[0].origin, es[0].segments, tc.want)
		}
	}
	_, sk, _ := mustNormalize(t, harDoc(get("https://api.example.test"+long+"/a")))
	if sk.OverLimit != 1 {
		t.Errorf("%d segments: OverLimit %d, want 1", maxPathSegments+1, sk.OverLimit)
	}
}

func TestJSONRPCHint(t *testing.T) {
	es, sk, adv := mustNormalize(t, readFixture(t, hostileDir+"/jsonrpc.har"))
	if len(es) != 6 || sk != (Skipped{}) {
		t.Errorf("kept %d, skipped %+v; want 6 entries kept", len(es), sk)
	}
	want := "5 requests to one path carry jsonrpc/method bodies (JSON-RPC): they become one tool whose method the model fills in"
	if !reflect.DeepEqual(adv, []string{want}) {
		t.Errorf("advice = %q, want [%q]", adv, want)
	}
	// Four requests to one path are below the P5 threshold.
	rpc := post("https://rpc.example.test/", "application/json", `{"jsonrpc":"2.0","method":"m","id":1}`)
	if _, _, adv := mustNormalize(t, harDoc(rpc, rpc, rpc, rpc)); len(adv) != 0 {
		t.Errorf("advice for 4 requests = %q", adv)
	}
}

func TestHeaderNameAdvice(t *testing.T) {
	hdrs := `[{"name":"X-Tenant","value":"tenant-VALUE"},{"name":"x-client-version","value":"VALUE-9"},
	{"name":"Authorization","value":"Bearer VALUE"},{"name":"X-Api-Key","value":"VALUE"},{"name":"Cookie","value":"a=VALUE"},
	{"name":"sec-ch-ua","value":"VALUE"},{"name":"X-CSRF-Token","value":"VALUE"},{"name":":authority","value":"VALUE"},
	{"name":"Accept-Language","value":"VALUE"},{"name":"If-None-Match","value":"VALUE"},{"name":"X-Forwarded-For","value":"VALUE"},
	{"name":"X-Session-Id","value":"VALUE"},{"name":"x-aB3dE5gH7jK9mN1pQ3sT","value":"VALUE"},{"name":"X-Requested-With","value":"VALUE"}]`
	kept := harEntry(`{"method":"GET","url":"https://api.example.test/a","headers":` + hdrs + `}`)
	// A skipped entry's headers are not suggested.
	skipped := `{"_resourceType":"image","request":{"method":"GET","url":"https://cdn.example.test/a.png","headers":[{"name":"X-Cdn-Edge","value":"VALUE"}]},"response":{"status":200,"content":{"mimeType":"image/png"}}}`
	_, _, adv := mustNormalize(t, harDoc(kept, skipped))
	want := "requests also sent these headers: X-Client-Version, X-Tenant — if the API needs one, add it as fixed: {name: …, in: header, value: literal:…}"
	if !reflect.DeepEqual(adv, []string{want}) {
		t.Errorf("advice = %q\nwant     [%q]", adv, want)
	}
	if strings.Contains(strings.Join(adv, "\n"), "VALUE") {
		t.Error("a header value reached the advice")
	}
	// At most 10 names, sorted.
	var many []string
	for c := 'a'; c <= 'l'; c++ {
		many = append(many, fmt.Sprintf(`{"name":"X-H%c","value":"v"}`, c))
	}
	_, _, adv = mustNormalize(t, harDoc(harEntry(`{"method":"GET","url":"https://api.example.test/a","headers":[`+strings.Join(many, ",")+`]}`)))
	if len(adv) != 1 || !strings.Contains(adv[0], "X-Ha, X-Hb,") || !strings.Contains(adv[0], "X-Hj —") || strings.Contains(adv[0], "X-Hk") {
		t.Errorf("advice = %q, want the first 10 sorted names", adv)
	}
}

// secretToken matches every planted value in secrets.har.
var secretToken = regexp.MustCompile(`SeCrEt[A-Za-z0-9]*`)

// TestNormalizeNoValues (T20): no header, cookie, query, body, response or
// userinfo value from the capture survives normalize, in the entries, the
// counts, the advice or an error.
func TestNormalizeNoValues(t *testing.T) {
	data := readFixture(t, hostileDir+"/secrets.har")
	planted := secretToken.FindAllString(string(data), -1)
	if len(planted) < 15 {
		t.Fatalf("only %d planted secrets found", len(planted))
	}
	es, sk, adv, err := normalize(data)
	if err != nil || len(es) == 0 {
		t.Fatalf("normalize: %d entries, err %v", len(es), err)
	}
	out := fmt.Sprintf("%#v %#v %q", es, sk, adv)
	for _, e := range es {
		out += fmt.Sprintf(" %#v", e.body) // %#v of es prints only the pointer
	}
	for _, s := range planted {
		// A path segment that is a value is still in pathKey.segments here;
		// Task 5's templating turns it into a param, and Task 10's
		// TestHARNoValuesAnywhere pins that end to end.
		if strings.Contains(s, "PATH") {
			continue
		}
		if strings.Contains(out, s) {
			t.Errorf("%s survived normalize", s)
		}
	}
	// Broken copies of the capture: an error never echoes the input.
	for i := 0; i < len(data); i += 97 {
		if _, _, _, err := normalize(data[:i]); err != nil && secretToken.MatchString(err.Error()) {
			t.Errorf("truncated at %d: error echoes a value: %v", i, err)
		}
	}
}

func TestNormalizeBrowserExports(t *testing.T) {
	for _, tc := range []struct {
		file string
		want []string
	}{
		{"chrome-petshop.har", []string{
			"GET /api/v3/pet/findByStatus", "GET /api/v3/pet/10", "GET /api/v3/pet/11", "POST /api/v3/pet", "GET /api/v3/store/inventory",
		}},
		{"firefox-petshop.har", []string{
			"PUT /api/v3/pet", "GET /api/v3/store/inventory", "DELETE /api/v3/pet/12", "POST /api/v3/pet/10", "POST /api/v3/pet/10/uploadImage",
		}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			es, _, _ := mustNormalize(t, readFixture(t, formatsDir+"/har/"+tc.file))
			var got []string
			for _, e := range es {
				if e.origin != "https://petstore.example.test:443" {
					t.Errorf("kept an entry on %s", e.origin)
				}
				got = append(got, e.method+" /"+strings.Join(e.segments, "/"))
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("kept %q\nwant %q", got, tc.want)
			}
		})
	}
}
