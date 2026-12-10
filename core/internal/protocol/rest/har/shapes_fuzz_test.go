package har

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

// FuzzScrubIdempotent, for a fixed endpoint:
//   - whenever Scrub accepts an input, scrubbing its output again gives the
//     same bytes;
//   - a fresh scrub or survey of a raw capture never counts anything as
//     tampered;
//   - reversing a capture's entries never changes the output. This holds only
//     below MaxEntries and the shape and decode budgets (maxKeptNodes,
//     maxDecodedBodyBytes): past one, which entries are kept depends on order.
func FuzzScrubIdempotent(f *testing.F) {
	for _, p := range []string{
		formatsDir + "/har/multi-origin.har",
		formatsDir + "/har/shapes-min.json",
		hostileDir + "/shapes-tampered.json",
		formatsDir + "/har/chrome-petshop.har",
	} {
		b, err := os.ReadFile(filepath.Clean(p))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add(harDoc(get("https://api.example.test/v1/a/1?x=1"), post("https://api.example.test/v1/a", "application/json", `{"k":[1,{"z":true}]}`)))
	opts := ingest.Options{Endpoint: apiEndpoint}
	f.Fuzz(func(t *testing.T, data []byte) {
		once, _, err := Scrub(data, opts)
		if err != nil {
			return
		}
		twice, _, err := Scrub(once, opts)
		if err != nil {
			t.Fatalf("re-scrub failed: %v\n%s", err, once)
		}
		if !bytes.Equal(once, twice) {
			t.Fatalf("not idempotent:\n%s\n%s", once, twice)
		}
		if IsShapes(data) {
			return
		}
		var d Shapes
		if err := json.Unmarshal(once, &d); err != nil || d.Skipped.Tampered != 0 {
			t.Fatalf("a fresh scrub counted tampered (err %v):\n%s", err, once)
		}
		if sv, _, err := Scrub(data, ingest.Options{}); err == nil {
			if err := json.Unmarshal(sv, &d); err != nil || d.Skipped.Tampered != 0 {
				t.Fatalf("a fresh survey counted tampered (err %v):\n%s", err, sv)
			}
		}
		plain, reversed, ok := reorderEntries(data)
		if !ok {
			return
		}
		// Re-encoding the root and log objects may change how their keys
		// read (escapes, duplicates), so compare against the unreordered
		// re-encoding, and only when that scrubs the same.
		if p, _, err := Scrub(plain, opts); err != nil || !bytes.Equal(p, once) {
			return
		}
		if r, _, err := Scrub(reversed, opts); err != nil || !bytes.Equal(r, once) {
			t.Fatalf("entry order changed the output (err %v):\n%s\n%s", err, once, r)
		}
	})
}

// reorderEntries re-encodes a capture as is and with log.entries reversed.
func reorderEntries(data []byte) (plain, reversed []byte, ok bool) {
	var root, log map[string]json.RawMessage
	var entries []json.RawMessage
	if json.Unmarshal(data, &root) != nil || json.Unmarshal(root["log"], &log) != nil ||
		json.Unmarshal(log["entries"], &entries) != nil || len(entries) < 2 {
		return nil, nil, false
	}
	enc := func(es []json.RawMessage) []byte {
		l := maps.Clone(log)
		l["entries"], _ = json.Marshal(es)
		r := maps.Clone(root)
		r["log"], _ = json.Marshal(l)
		b, _ := json.Marshal(r)
		return b
	}
	plain = enc(entries)
	slices.Reverse(entries)
	return plain, enc(entries), true
}
