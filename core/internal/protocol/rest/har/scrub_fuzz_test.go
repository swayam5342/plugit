package har

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

// scrubMarker prefixes every fuzzed value FuzzScrubNoValues plants; the
// output is checked for it in any case.
const scrubMarker = "zqV"

// FuzzScrubNoValues (T20): a fuzzed value planted as a header, cookie,
// query, JSON body or response-body value, or as a non-literal path
// segment, never reaches Scrub's output, advice or error, for a scrub or a
// survey. The scrub keeps both operations (the GET one unless its path is
// over maxPathBytes), so no placement passes by being dropped.
func FuzzScrubNoValues(f *testing.F) {
	for _, s := range []string{"", "x", "a b/c?d#e", `"}]}`, "@example.test", "%40", "..", "{}", "\x00\xff", "eyJhbGciOiJIUzI1NiJ9.e30.x", strings.Repeat("ab", 1500)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, v string) {
		planted := scrubMarker + v
		seg := url.PathEscape(planted)
		if isLiteralSegment(seg) {
			seg += "%40" // the property is for value segments; a literal is kept by design
		}
		str := func(s string) string { b, _ := json.Marshal(s); return string(b) }
		body := str(`{"note":` + str(planted) + `,"list":[` + str(planted) + `]}`)
		entry := func(method, path, postData string) string {
			return `{"_resourceType":"fetch","request":{"method":"` + method + `","url":"` + apiEndpoint + path + `?q=` + url.QueryEscape(planted) + `",` +
				`"headers":[{"name":"X-Tenant","value":` + str(planted) + `},{"name":"Cookie","value":` + str("sid="+planted) + `}],` +
				`"queryString":[{"name":"q","value":` + str(planted) + `}],"cookies":[{"name":"sid","value":` + str(planted) + `}]` + postData + `},` +
				`"response":{"status":200,"content":{"mimeType":"application/json","text":` + str(planted) + `}}}`
		}
		data := harDoc(
			entry("GET", "/items/"+seg, ""),
			entry("POST", "/items", `,"postData":{"mimeType":"application/json","text":`+body+`}`),
		)
		for _, ep := range []string{"", apiEndpoint} {
			out, adv, err := Scrub(data, ingest.Options{Endpoint: ep})
			if err != nil {
				t.Fatalf("%q: a valid capture was refused: %v", ep, err) // also keeps the property from passing vacuously
			}
			all := string(out) + strings.Join(adv, "\n")
			if strings.Contains(strings.ToLower(all), strings.ToLower(scrubMarker)) {
				t.Fatalf("%q: a planted value survived:\n%s", ep, all)
			}
			if ep == "" {
				continue
			}
			u, err := url.Parse(apiEndpoint + "/items/" + seg)
			wantGet := err == nil && len(u.EscapedPath()) <= maxPathBytes
			var get, post bool
			for _, op := range decodeOut(t, out).Operations {
				key := op.Method + " " + op.Path // string keys keep net/http out of this package
				get = get || strings.HasPrefix(key, "GET /items/{")
				post = post || key == "POST /items"
			}
			if get != wantGet || !post {
				t.Fatalf("operations GET /items/{...} %v (want %v), POST /items %v (want true):\n%s", get, wantGet, post, out)
			}
		}
	})
}
