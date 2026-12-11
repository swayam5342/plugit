package har

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
)

// fuzzMarker is planted in query, header and body values; it must never
// reach normalize's output.
const fuzzMarker = "ZqXmArK"

// FuzzWalkEntries:
//   - the walker never panics or hangs, and every request it yields is an
//     object that is a sub-slice of the input;
//   - it accepts a document only if it is valid JSON, and valid JSON nested at
//     most maxScanDepth deep never gives a syntax error;
//   - any error wraps ErrUnsupportedHAR or is a scan (syntax) error;
//   - normalize never panics, and a value planted in a query, a header or a
//     body (around the fuzzed text v) never reaches its output.
func FuzzWalkEntries(f *testing.F) {
	for _, s := range []string{
		`{"log":{"version":"1.2","entries":[{"request":{"method":"GET","url":"https://api.example.test/v1/pets?limit=1"},"response":{"status":200,"content":{"mimeType":"application/json","text":"{\"a\":1}"}}}]}}`,
		`{"log":{"entries":[{"_resourceType":"xhr","request":{"method":"POST","url":"https://api.example.test/rpc","postData":{"mimeType":"application/json","text":"{\"jsonrpc\":\"2.0\",\"method\":\"m\"}"}},"response":{"status":200}}]}}`,
		`{"log":{"entries":[{"request":{"method":"POST","url":"https://api.example.test/f","postData":{"mimeType":"multipart/form-data; boundary=b","params":[{"name":"file","fileName":"a.png"}]}},"response":{"status":201}}]}}`,
		"\xef\xbb\xbf{\"log\":{\"entries\":[{\"a\":\"\\u00e9\\\"\\\\\\/\"}],\"version\":\"1.1\"}}",
		`{"log":{"entries":[[[[[[[[[[[[[[]]]]]]]]]]]]]]}}`,
		`{"log":{"entries":[{"request":{"a":1},"request":{"method":"GET","url":"http://x.example.test/"}}]},"log":{"entries":[]}}`,
		`{"log":{"entries":[{"request":{"url":"`,
		`{"log":{"version":"2.0","entries":[]}}`,
		`{"log":{"entries":[1,"x",null]}}`,
		`{"log":{"entries":[{"response":{"status":-1e9,"content":{"mimeType":7}}}]}}`,
		`{"log":{"entries":[{"request":{"method":"POST","url":"https://a.example.test/","headers":[{"name":"content-type","value":"application/json"}],"postData":{"text":"{}"}},"response":{"status":200}}]}}`,
	} {
		f.Add([]byte(s), "v")
	}
	f.Add([]byte(`{}`), `"}],\u0000{`)
	f.Add([]byte(`{}`), `{"a":[1,{"b":1.5}],"a":"x","cd":[true,null],"q":{"query":"query { a }"}}`)
	f.Fuzz(func(t *testing.T, data []byte, v string) {
		_, err := walkEntries(data, func(req []byte, _ int, _, _ string) error {
			if req != nil && (!subSlice(data, req) || req[0] != '{' || req[len(req)-1] != '}') {
				t.Fatalf("request %q is not an object sub-slice of the input", req)
			}
			return nil
		})
		doc := ingest.TrimBOM(data)
		var syn *syntaxError
		switch valid := json.Valid(doc); {
		case err == nil && !valid:
			t.Fatalf("walker accepted invalid JSON %q", data)
		case errors.As(err, &syn) && valid && nesting(doc) <= maxScanDepth:
			t.Fatalf("valid JSON %q gave a syntax error: %v", data, err)
		case err != nil && syn == nil && !errors.Is(err, ErrUnsupportedHAR):
			t.Fatalf("%q: err %v is neither ErrUnsupportedHAR nor a scan error", data, err)
		}
		_, _, _, _, _ = normalize(data, keepAll)
		_, _, _, _, _ = normalize(data, nil)

		planted := fuzzMarker + v + fuzzMarker
		val, _ := json.Marshal(planted)
		body, _ := json.Marshal(map[string]any{"note": planted, "list": []string{planted}})
		text, _ := json.Marshal(string(body))
		form, _ := json.Marshal("note=" + url.QueryEscape(planted))
		req := func(ct, text string) string {
			return harEntry(`{"method":"POST","url":"https://api.example.test/a?q=` + url.QueryEscape(planted) +
				`","headers":[{"name":"X-Tenant","value":` + string(val) + `},{"name":"Content-Type","value":"` + ct + `"}],"postData":{"text":` + text + `}}`)
		}
		es, sk, adv, origins, err := normalize(harDoc(req("application/json", string(text)), req(restutil.CTForm, string(form))), keepAll)
		out := fmt.Sprintf("%#v %#v %q %v %v", es, sk, adv, origins, err)
		for _, e := range es {
			out += fmt.Sprintf(" %#v", e.body)
		}
		if strings.Contains(out, fuzzMarker) {
			t.Fatalf("a planted value reached normalize's output: %s", out)
		}

		// Inference on the pruned body equals inference on the full decode.
		if full, ok := decodeJSON(v); ok {
			if pruned, ok := pruneJSON([]byte(v)); ok {
				a, b := restutil.InferSchema(pruned, 1, isLiteralName), restutil.InferSchema(full, 1, isLiteralName)
				if !reflect.DeepEqual(a, b) {
					t.Fatalf("%q: pruned infers %v, decoded %v", v, a, b)
				}
			}
		}
	})
}

// nesting is the deepest object/array nesting in valid JSON doc.
func nesting(doc []byte) int {
	dec := json.NewDecoder(bytes.NewReader(doc))
	depth, deepest := 0, 0
	for {
		tok, err := dec.Token()
		if err != nil {
			return deepest
		}
		switch tok {
		case json.Delim('{'), json.Delim('['):
			depth++
			deepest = max(deepest, depth)
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
	}
}
