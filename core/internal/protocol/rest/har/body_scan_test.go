package har

import (
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
)

// TestJSONMarkers: the scanner-only GraphQL and JSON-RPC checks keep the
// decoded checks' semantics.
func TestJSONMarkers(t *testing.T) {
	pad := strings.Repeat(`\n `, 150)
	for _, tc := range []struct {
		body            string
		valid, gql, rpc bool
	}{
		{`{"query":"query Me { me { id } }"}`, true, true, false},
		{`{"query":"mutation{x}"}`, true, true, false},
		{`{"query":"  { me }"}`, true, true, false},
		{`{"query":"{...F}"}`, true, true, false},
		{`{"query":"{\"a\":1}"}`, true, false, false},
		{`{"query":"queryFoo"}`, true, false, false},
		{`{"query":"query\n{me}"}`, true, true, false},
		{`{"query":"` + pad + `query Q { a }"}`, true, true, false},
		// Escaped blanks past any fixed window, comments and a BOM are ignored tokens.
		{`{"query":"` + strings.Repeat(`\u000a`, 40) + `query { me }"}`, true, true, false},
		{`{"query":"# a comment\n# another\r\n  { me }"}`, true, true, false},
		{`{"query":"#only a comment"}`, true, false, false},
		{`{"query":"\ufeffquery { a }"}`, true, true, false},
		// Nesting past the scanner's depth anywhere in the body doesn't hide it.
		{`{"query":"query { me }","pad":` + strings.Repeat("[", 600) + strings.Repeat("]", 600) + `}`, true, true, false},
		{`{"pad":` + strings.Repeat(`{"a":`, 600) + "1" + strings.Repeat("}", 600) + `,"jsonrpc":"2.0"}`, true, false, true},
		{`{"query":"query Q { a }"}`, true, true, false},
		{`{"query":5}`, true, false, false},
		{`{"query":"query { a }","query":"cats"}`, true, false, false}, // the last duplicate wins
		{`{"operationName":"Me","extensions":{"persistedQuery":{"version":1}}}`, true, true, false},
		{`{"operationName":"Me","extensions":{"persistedQuery":null}}`, true, false, false},
		{`{"operationName":1,"extensions":{"persistedQuery":{}}}`, true, false, false},
		{`{"extensions":{"persistedQuery":{}}}`, true, false, false},
		{`[{"query":"query { a }"},{"x":1}]`, true, true, false},
		{`[{"x":1},{"query":"query { a }"}]`, true, false, false},
		{`{"jsonrpc":"2.0","method":"m","id":1}`, true, false, true},
		{`{"method":"m"}`, true, false, true},
		{`{"jsonrpc":2}`, true, false, false},
		{`[{"jsonrpc":"2.0","method":"m"}]`, true, false, false}, // a batch is not judged for JSON-RPC
		{`{"nested":{"query":"query { a }","jsonrpc":"2.0"}}`, true, false, false},
		{`[0,0,0]`, true, false, false},
		{`{"a":`, false, false, false},
		{`{"a":1} x`, false, false, false},
		{``, false, false, false},
	} {
		valid, gql, rpc := jsonMarkers([]byte(tc.body))
		if valid != tc.valid || gql != tc.gql || rpc != tc.rpc {
			t.Errorf("%.60s: valid %v gql %v rpc %v; want %v %v %v", tc.body, valid, gql, rpc, tc.valid, tc.gql, tc.rpc)
		}
	}
}

// TestPruneInfersLikeDecode: InferSchema and badKeys give the same result on
// the pruned value as on the fully decoded one.
func TestPruneInfersLikeDecode(t *testing.T) {
	deep := strings.Repeat(`{"a":`, 20) + "1" + strings.Repeat("}", 20)
	for _, doc := range []string{
		`{"name":"rex","age":3,"tags":["a"],"n":null,"f":1.5,"e":1e3,"ok":true,"list":[{"x":1},{"y":"z"}]}`,
		`[1,2,3]`, `[]`, `"s"`, `-0`, `null`, `{}`,
		`{"aB3dE5gH7jK9mN1pQ3sT":{"aB3dE5gH7jK9mN1pQ3sU":1},"ok":[{"aB3dE5gH7jK9mN1pQ3sV":1}]}`,
		`{"a":1,"a":"x"}`,
		`{"query":{"kéy":1}}`,
		deep,
	} {
		want, _ := decodeJSON(doc)
		got, ok := pruneJSON([]byte(doc))
		if !ok {
			t.Errorf("%.40s: prune rejected valid JSON", doc)
			continue
		}
		if a, b := restutil.InferSchema(got, 1, isLiteralName), restutil.InferSchema(want, 1, isLiteralName); !reflect.DeepEqual(a, b) {
			t.Errorf("%.40s: pruned infers %v, decoded %v", doc, a, b)
		}
		if a, b := badKeys(got, 1), badKeys(want, 1); a != b {
			t.Errorf("%.40s: badKeys pruned %d, decoded %d", doc, a, b)
		}
	}
	// Values never survive pruning.
	got, _ := pruneJSON([]byte(`{"pw":"hunter2","list":["hunter3"],"n":12345}`))
	if s := fmt.Sprintf("%#v", got); strings.Contains(s, "hunter") || strings.Contains(s, "12345") {
		t.Errorf("pruned value keeps a value: %s", s)
	}
}

// arrayBodies is the reviewer's CPU input: count JSON bodies of [0,0,...],
// each just under maxBodyInfer.
func arrayBodies(count int) (data []byte, bodyLen int) {
	body := "[" + strings.Repeat("0,", (maxBodyInfer-16)/2) + "0]"
	entries := make([]string, count)
	for i := range entries {
		entries[i] = post("https://api.example.test/import", "application/json", body)
	}
	return harDoc(entries...), len(body)
}

// TestNormalizeBodyCPU: 64 MiB of [0,0,...] bodies finish quickly in both
// modes; scrub decodes at most maxDecodedBodyBytes of them.
func TestNormalizeBodyCPU(t *testing.T) {
	if raceEnabled {
		t.Skip("a wall-clock bound, slow under -race; CI's race-off step runs it")
	}
	data, bodyLen := arrayBodies(64)
	for _, tc := range []struct {
		name string
		keep func(string, []string) bool
	}{{"survey", nil}, {"scrub", keepAll}} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			es, sk, _, _, err := normalize(data, tc.keep)
			took := time.Since(start)
			t.Logf("%s: %d MiB in %v", tc.name, len(data)>>20, took)
			if err != nil {
				t.Fatal(err)
			}
			if tc.keep != nil {
				decoded := maxDecodedBodyBytes / bodyLen
				if len(es) != 64 || sk.BodyTooLarge != 64-decoded {
					t.Errorf("kept %d, BodyTooLarge %d; want 64 and %d", len(es), sk.BodyTooLarge, 64-decoded)
				}
				if es[decoded-1].body == nil || es[decoded].body != nil {
					t.Errorf("entry %d should be the first past the decoded-body budget", decoded)
				}
			}
			if took > 3*time.Second {
				t.Errorf("took %v, want under 3s", took)
			}
		})
	}
}

// decodeJSON decodes exactly one JSON value, numbers as json.Number: the full
// decode that pruneJSON must infer like.
func decodeJSON(text string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

// TestMultipartNeedsOperationsAndMap: a GraphQL multipart request carries
// both an operations and a map field; one alone is an ordinary form.
func TestMultipartNeedsOperationsAndMap(t *testing.T) {
	for _, tc := range []struct {
		name, entry string
		gql         bool
	}{
		{"params, both", harEntry(`{"method":"POST","url":"https://api.example.test/up","postData":{"mimeType":"multipart/form-data; boundary=zz","params":[{"name":"operations","value":"x"},{"name":"MAP","value":"{}"}]}}`), true},
		{"params, operations only", harEntry(`{"method":"POST","url":"https://api.example.test/up","postData":{"mimeType":"multipart/form-data; boundary=zz","params":[{"name":"operations","value":"x"}]}}`), false},
		{"params, map only", harEntry(`{"method":"POST","url":"https://api.example.test/up","postData":{"mimeType":"multipart/form-data; boundary=zz","params":[{"name":"map","value":"x"}]}}`), false},
		{"text, operations only", post("https://api.example.test/up", "multipart/form-data; boundary=zz",
			"--zz\r\nContent-Disposition: form-data; name=\"operations\"\r\n\r\n{}\r\n--zz--\r\n"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			es, sk, _ := mustNormalize(t, harDoc(tc.entry))
			if gql := sk.GraphQL == 1; gql != tc.gql || (len(es) == 1) == tc.gql {
				t.Errorf("kept %d, GraphQL %d; want GraphQL %v", len(es), sk.GraphQL, tc.gql)
			}
		})
	}
}
