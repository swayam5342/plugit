package har

import (
	"strings"
	"testing"
)

// refMarkers is jsonMarkers' reference: the same verdict from a full decode.
func refMarkers(body string) (valid, gql, rpc bool) {
	v, ok := decodeJSON(body)
	if !ok {
		return false, false, false
	}
	top := v
	if a, isArray := v.([]any); isArray && len(a) > 0 {
		v = a[0]
	}
	if m, isObj := v.(map[string]any); isObj {
		if q, ok := m["query"].(string); ok && graphQLDoc(q) {
			gql = true
		}
		ext, _ := m["extensions"].(map[string]any)
		_, op := m["operationName"].(string)
		gql = gql || ext["persistedQuery"] != nil && op
	}
	m, _ := top.(map[string]any)
	_, isRPC := m["jsonrpc"].(string)
	_, method := m["method"].(string)
	return true, gql, isRPC || method
}

// FuzzJSONMarkers: the scanner-only markers agree with a full decode on every
// body. An invalid body is never GraphQL or JSON-RPC by either.
func FuzzJSONMarkers(f *testing.F) {
	for _, s := range []string{
		`{"query":"` + strings.Repeat(`\u000a`, 40) + `query { me }"}`,
		`{"query":"# a comment\n{ me }"}`,
		`{"query":"#only a comment"}`,
		`{"query":"query { me }","pad":` + strings.Repeat("[", 600) + strings.Repeat("]", 600) + `}`,
		`[{"operationName":"Me","extensions":{"persistedQuery":{"version":1}}},1]`,
		`{"jsonrpc":"2.0","method":"m","params":[{"query":"query { a }"}]}`,
		`{"qu` + "\\" + `u0065ry":"mutation{x}","query":"cats"}`,
		`{"qu` + "\\" + `u0065ry":"mutation{x}"}`,
		`{"query":"{\"a\":1}"}`,
		`{"a":`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, body string) {
		valid, gql, rpc := jsonMarkers([]byte(body))
		rv, rg, rr := refMarkers(body)
		if valid != rv || gql != rg || rpc != rr {
			t.Fatalf("%q: markers valid %v gql %v rpc %v, decode says %v %v %v", body, valid, gql, rpc, rv, rg, rr)
		}
	})
}
