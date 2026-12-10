package har

import (
	"encoding/json"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

// FuzzWalkEntries: the walker never panics or hangs, every request it yields
// is an object that is a sub-slice of the input, and a capture it accepts is
// valid JSON. normalize never panics on the same input.
func FuzzWalkEntries(f *testing.F) {
	f.Add([]byte(`{"log":{"version":"1.2","entries":[{"request":{"method":"GET","url":"https://api.example.test/v1/pets?limit=1"},"response":{"status":200,"content":{"mimeType":"application/json","text":"{\"a\":1}"}}}]}}`))
	f.Add([]byte(`{"log":{"entries":[{"_resourceType":"xhr","request":{"method":"POST","url":"https://api.example.test/rpc","postData":{"mimeType":"application/json","text":"{\"jsonrpc\":\"2.0\",\"method\":\"m\"}"}},"response":{"status":200}}]}}`))
	f.Add([]byte(`{"log":{"entries":[{"request":{"method":"POST","url":"https://api.example.test/f","postData":{"mimeType":"multipart/form-data; boundary=b","params":[{"name":"file","fileName":"a.png"}]}},"response":{"status":201}}]}}`))
	f.Add([]byte("\xef\xbb\xbf{\"log\":{\"entries\":[{\"a\":\"\\u00e9\\\"\\\\\\/\"}],\"version\":\"1.1\"}}"))
	f.Add([]byte(`{"log":{"entries":[[[[[[[[[[[[[[]]]]]]]]]]]]]]}}`))
	f.Add([]byte(`{"log":{"entries":[{"request":{"a":1},"request":{"method":"GET","url":"http://x.example.test/"}}]},"log":{"entries":[]}}`))
	f.Add([]byte(`{"log":{"entries":[{"request":{"url":"`))
	f.Add([]byte(`{"log":{"version":"2.0","entries":[]}}`))
	f.Add([]byte(`{"log":{"entries":[1,"x",null]}}`))
	f.Add([]byte(`{"log":{"entries":[{"response":{"status":-1e9,"content":{"mimeType":7}}}]}}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, err := walkEntries(data, func(req []byte, _ int, _, _ string) error {
			if req != nil && (!subSlice(data, req) || req[0] != '{' || req[len(req)-1] != '}') {
				t.Fatalf("request %q is not an object sub-slice of the input", req)
			}
			return nil
		})
		if err == nil && !json.Valid(ingest.TrimBOM(data)) {
			t.Fatalf("walker accepted invalid JSON %q", data)
		}
		_, _, _, _ = normalize(data)
	})
}
