package har

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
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

// keepAll is a scrub-mode filter that accepts every origin and path.
func keepAll(string, []string) bool { return true }

// keepOrigin accepts only one origin.
func keepOrigin(o string) func(string, []string) bool {
	return func(origin string, _ []string) bool { return origin == o }
}

func mustNormalize(t *testing.T, data []byte) ([]entry, Skipped, []string) {
	t.Helper()
	es, sk, adv, origins, err := normalize(data, keepAll)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if origins != nil {
		t.Errorf("scrub mode returned an origins map: %v", origins)
	}
	return es, sk, adv
}

// noise.har holds one or more entries for every skip-table row; these are its
// counts. Its kept entries are the six api.example.test requests at the top.
const (
	noiseKept            = 6
	noiseIncomplete      = 2  // status 0; no response at all
	noiseNonHTTP         = 7  // data:, blob:, chrome-extension:, moz-extension:, wss:, about:, ws:
	noiseBadURL          = 3  // no host, a broken host, a request that isn't an object
	noiseOverLimit       = 1  // 33 path segments
	noiseMethod          = 4  // TRACE, CONNECT, lower-case get and trace
	noiseTraceSeen       = 2  // TRACE and trace
	noisePreflight       = 1  //
	noiseNavigation      = 2  // _resourceType document; text/html from an xhr
	noiseStatic          = 13 // image, manifest, texttrack, media, ping; CSS, JS (3 types), fonts (3), audio, video by MIME
	noiseGraphQL         = 5  // query, mutation, { shorthand, persisted query, persisted query over GET
	noiseBodyTooLarge    = 1  // a JSON body over maxBodyInfer
	noiseBodyNotModelled = 1  // a text/plain body
	noiseDroppedNames    = 2  // a token-like query name and a token-like form field
)

var noiseSkipped = Skipped{
	Static: noiseStatic, Navigation: noiseNavigation, Preflight: noisePreflight, NonHTTP: noiseNonHTTP,
	Incomplete: noiseIncomplete, Method: noiseMethod, TraceSeen: noiseTraceSeen, GraphQL: noiseGraphQL,
	BadURL: noiseBadURL, OverLimit: noiseOverLimit, BodyTooLarge: noiseBodyTooLarge,
	BodyNotModelled: noiseBodyNotModelled, DroppedNames: noiseDroppedNames,
}

func TestNormalizeSkips(t *testing.T) {
	es, sk, adv := mustNormalize(t, readFixture(t, hostileDir+"/noise.har"))
	want := noiseSkipped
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
	// Build warns from Skipped.GraphQL: the advice doesn't repeat it.
	for _, a := range adv {
		if strings.Contains(a, "GraphQL") {
			t.Errorf("advice repeats the GraphQL warning: %q", a)
		}
	}
	if sk.GraphQL != noiseGraphQL {
		t.Errorf("GraphQL %d, want %d", sk.GraphQL, noiseGraphQL)
	}
}

// TestNormalizeSurvey: keep == nil counts surviving entries by origin and
// keeps no shapes.
func TestNormalizeSurvey(t *testing.T) {
	es, sk, adv, origins, err := normalize(readFixture(t, hostileDir+"/noise.har"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if es != nil {
		t.Errorf("survey returned %d entries", len(es))
	}
	if want := map[string]int{"https://api.example.test:443": noiseKept}; !reflect.DeepEqual(origins, want) {
		t.Errorf("origins = %v, want %v", origins, want)
	}
	// No inference in a survey: no body or name counts.
	want := noiseSkipped
	want.BodyTooLarge, want.BodyNotModelled, want.DroppedNames = 0, 0, 0
	if sk != want {
		t.Errorf("Skipped = %+v\nwant      %+v", sk, want)
	}
	if adv != nil {
		t.Errorf("survey advice = %q, want none (Build warns from Skipped.GraphQL)", adv)
	}
}

func TestNormalizeSurveyOriginCap(t *testing.T) {
	entries := make([]string, maxSurveyOrigins+5)
	for i := range entries {
		entries[i] = get(fmt.Sprintf("https://h%d.example.test/a", i))
	}
	_, _, _, origins, err := normalize(harDoc(entries...), nil)
	if err != nil {
		t.Fatal(err)
	}
	// At most maxSurveyOrigins keys, "" included: the last 6 origins fold.
	if len(origins) != maxSurveyOrigins || origins[""] != 6 {
		t.Errorf("%d origins, other = %d; want %d keys and 6 folded into \"\"", len(origins), origins[""], maxSurveyOrigins)
	}
}

// TestNormalizeEndpointFirst: entries outside the endpoint never use up the
// entry cap or reach the advice.
func TestNormalizeEndpointFirst(t *testing.T) {
	var entries []string
	analytics := harEntry(`{"method":"POST","url":"https://metrics.example.test/collect?v=1","headers":[{"name":"X-Analytics-Site","value":"s"}],"postData":{"mimeType":"application/json","text":"{\"jsonrpc\":\"2.0\",\"method\":\"m\"}"}}`)
	for range 6000 {
		entries = append(entries, analytics)
	}
	for i := range 10 {
		entries = append(entries, harEntry(fmt.Sprintf(`{"method":"GET","url":"https://api.example.test/v1/items/%d","headers":[{"name":"X-Tenant","value":"t"}]}`, i)))
	}
	es, sk, adv, _, err := normalize(harDoc(entries...), keepOrigin("https://api.example.test:443"))
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 10 || sk.OutsideEndpoint != 6000 || sk.OverLimit != 0 {
		t.Errorf("kept %d, OutsideEndpoint %d, OverLimit %d; want 10, 6000, 0", len(es), sk.OutsideEndpoint, sk.OverLimit)
	}
	want := "requests also sent these headers: X-Tenant — if the API needs one, add it as fixed: {name: …, in: header, value: literal:…}"
	if !reflect.DeepEqual(adv, []string{want}) {
		t.Errorf("advice = %q, want [%q]", adv, want)
	}
}

// TestNormalizeGraphQLNotHidden (T18): a GraphQL request never becomes a
// REST tool with a {query: string} body, however the document is padded.
func TestNormalizeGraphQLNotHidden(t *testing.T) {
	for _, tc := range []struct{ name, entry string }{
		{"escaped blanks", post("https://api.example.test/api/q", "application/json", `{"query":"`+strings.Repeat("\\"+"u000a", 300)+`query { me }"}`)},
		{"comment first", post("https://api.example.test/api/q", "application/json", `{"query":"# fetch me\nquery { me }"}`)},
		{"deep padding", post("https://api.example.test/api/q", "application/json",
			`{"query":"query { me }","pad":`+strings.Repeat("[", 600)+strings.Repeat("]", 600)+`}`)},
		{"form", post("https://api.example.test/api/q", "application/x-www-form-urlencoded", "query=query%20%7B%20me%20%7D")},
		// A GraphQL multipart upload carries the document in an operations field.
		{"multipart params", harEntry(`{"method":"POST","url":"https://api.example.test/upload","postData":{"mimeType":"multipart/form-data; boundary=zz","params":[{"name":"operations","value":"x"},{"name":"map","value":"{}"},{"name":"0","fileName":"a.png"}]}}`)},
		{"multipart text", post("https://api.example.test/upload", "multipart/form-data; boundary=zz",
			"--zz\r\nContent-Disposition: form-data; name=\"Operations\"\r\n\r\n{}\r\n--zz\r\nContent-Disposition: form-data; name=\"map\"\r\n\r\n{}\r\n--zz--\r\n")},
		// Any request to a /graphql path is GraphQL, whatever its body.
		{"graphql path, plain text", post("https://api.example.test/v1/graphql", "text/plain", "query { me }")},
		{"graphql path, form params only", harEntry(`{"method":"POST","url":"https://api.example.test/GraphQL/","postData":{"mimeType":"application/x-www-form-urlencoded","params":[{"name":"query","value":"x"}]}}`)},
		{"graphql path, escaped", get("https://api.example.test/api/%67raphql?q=1")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, sk, _ := mustNormalize(t, harDoc(tc.entry))
			if len(es) != 0 || sk.GraphQL != 1 {
				t.Errorf("kept %d, GraphQL %d; want it skipped as GraphQL", len(es), sk.GraphQL)
			}
			if _, sk, _, _, _ := normalize(harDoc(tc.entry), nil); sk.GraphQL != 1 {
				t.Errorf("survey: GraphQL %d, want 1", sk.GraphQL)
			}
		})
	}
}

// TestNormalizeHosts: a host other than letters, digits, '.' and '-', or a
// bracketed IPv6 literal without a zone, is BadURL, so a survey never shows control or bidi
// characters and a fresh capture never trips the shapes sanitizer.
func TestNormalizeHosts(t *testing.T) {
	for _, tc := range []struct {
		url string
		bad bool
	}{
		{"https://api.example.test/a", false},
		{"https://b\xc3\xbccher.example.test/a", true},
		{"https://b%C3%BCcher.example.test/a", true},
		{"https://a%E2%80%AEb.example.test/a", true},
		{"https://a%C2%85b.example.test/a", true},
		{"https://a%25b.example.test/a", true},
		{"https://[fe80::1%25en0]:8443/a", true},
		{"https://[::1]:8443/a", false},
		{"https://API.Example.test/a", false},
		{"https://a<b>.example.test/a", true},
		{"https://my_host.example.test/a", true},
		{"https://a!b.example.test/a", true},
	} {
		for _, keep := range []func(string, []string) bool{keepAll, nil} {
			es, sk, _, origins, err := normalize(harDoc(get(tc.url)), keep)
			if err != nil {
				t.Fatal(err)
			}
			if got := sk.BadURL == 1 && len(es) == 0 && len(origins) == 0; got != tc.bad {
				t.Errorf("%q (survey %v): BadURL %d, kept %d, origins %v; want bad %v", tc.url, keep == nil, sk.BadURL, len(es), origins, tc.bad)
			}
		}
	}
}

// TestNormalizeEndpointCounters: in a scrub, an entry outside the endpoint
// counts only in OutsideEndpoint, whatever per-host rule it would also hit;
// rules that can't name a host stay global.
func TestNormalizeEndpointCounters(t *testing.T) {
	trace := harEntry(`{"method":"TRACE","url":"https://cdn.example.test/x"}`)
	img := `{"_resourceType":"image","request":{"method":"GET","url":"https://cdn.example.test/a.png"},"response":{"status":200,"content":{"mimeType":"image/png"}}}`
	pre := `{"request":{"method":"OPTIONS","url":"https://cdn.example.test/x","headers":[{"name":"Access-Control-Request-Method","value":"GET"}]},"response":{"status":204}}`
	gql := post("https://cdn.example.test/graphql", "application/json", `{"query":"query { a }"}`)
	incomplete := `{"request":{"method":"GET","url":"https://cdn.example.test/y"},"response":{"status":0}}`
	keep := func(o string, segs []string) bool {
		return o == "https://api.example.test:443" && len(segs) > 0 && segs[0] == "v1"
	}
	es, sk, adv, _, err := normalize(harDoc(trace, img, pre, gql, incomplete, get("https://api.example.test/v1/users")), keep)
	if err != nil {
		t.Fatal(err)
	}
	if want := (Skipped{OutsideEndpoint: 4, Incomplete: 1}); len(es) != 1 || sk != want {
		t.Errorf("kept %d, skipped %+v; want 1 and %+v", len(es), sk, want)
	}
	if len(adv) != 0 {
		t.Errorf("advice %q from entries outside the endpoint", adv)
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
		{"json query that is JSON, not GraphQL", post("https://api.example.test/search", "application/json", `{"query":"{\"a\":1}"}`),
			&bodyShape{"application/json", obj(map[string]any{"query": str})}, Skipped{}},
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
	// maxPathBytes counts the escaped path, leading '/' included.
	for _, tc := range []struct {
		path string
		over int
	}{
		{"/" + strings.Repeat("a", maxPathBytes-1), 0},
		{"/" + strings.Repeat("a", maxPathBytes), 1},
		{"/" + strings.Repeat("%41", maxPathBytes/3+1), 1},
	} {
		if _, sk, _ := mustNormalize(t, harDoc(get("https://api.example.test"+tc.path))); sk.OverLimit != tc.over {
			t.Errorf("%d-byte path: OverLimit %d, want %d", len(tc.path), sk.OverLimit, tc.over)
		}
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
	// Four requests to one path are below the P5 threshold of five.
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
	es, sk, adv, _, err := normalize(data, keepOrigin("https://api.example.test:443"))
	if err != nil || len(es) == 0 {
		t.Fatalf("normalize: %d entries, err %v", len(es), err)
	}
	if !slices.ContainsFunc(adv, func(a string) bool { return strings.Contains(a, "JSON-RPC") }) {
		t.Errorf("advice %q lacks the JSON-RPC hint the fixture plants", adv)
	}
	if sk.GraphQL != 2 {
		t.Errorf("GraphQL = %d, want 2 (a POST and a GET)", sk.GraphQL)
	}
	_, ssk, sadv, origins, err := normalize(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := fmt.Sprintf("%#v %#v %q %#v %#v %q", es, sk, adv, ssk, origins, sadv)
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
		if _, _, _, _, err := normalize(data[:i], keepAll); err != nil && secretToken.MatchString(err.Error()) {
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
