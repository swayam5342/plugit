package har

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

// FuzzScrubIdempotent: whenever Scrub accepts an input for a fixed
// endpoint, scrubbing its output again gives the same bytes.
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
	})
}
