package har

import (
	"bytes"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

// allocOf is the TotalAlloc growth of fn.
func allocOf(fn func()) uint64 {
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	fn()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestDetectSkipsRootValueWithoutAlloc: detection scans a 50 MiB first root
// value byte-wise; it never copies it.
func TestDetectSkipsRootValueWithoutAlloc(t *testing.T) {
	if raceEnabled {
		t.Skip("heap accounting is not meaningful under -race")
	}
	var b bytes.Buffer
	b.WriteString(`{"x":"`)
	for b.Len() < 50<<20 {
		b.WriteString(`abcdefgh\"ijklmnop`)
	}
	b.WriteString(`","log":{"version":"1.2","entries":[]}}`)
	data := b.Bytes()
	var detect, shapes bool
	grew := allocOf(func() { detect, shapes = Detect(data), IsShapes(data) })
	if !detect || shapes {
		t.Fatalf("Detect %v, IsShapes %v; want true, false", detect, shapes)
	}
	if grew >= 1<<20 {
		t.Errorf("TotalAlloc grew %d bytes, want < 1 MiB: the root value was copied", grew)
	}
}

// itemsChains is a shapes document whose one body schema holds n
// properties, each a 10-deep items chain: about 11 objects per property.
func itemsChains(n int) []byte {
	var b strings.Builder
	b.WriteString(`{"plugit_har_shapes":1,"templating":1,"endpoint":"https://api.example.test","operations":[{"method":"POST","path":"/a","count":1,"body":{"content_type":"application/json","schema":{"type":"object","properties":{`)
	chain := strings.Repeat(`{"items":`, 10) + `{}` + strings.Repeat(`}`, 10)
	for i := range n {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `"p%d":%s`, i, chain)
	}
	b.WriteString(`}}}}],"skipped":{}}`)
	return []byte(b.String())
}

// TestDecodeShapesValueBudget: a document with more structure than any
// Scrub output can hold is refused before it is decoded: more objects than
// maxShapesObjects, or more values than maxShapesValues.
func TestDecodeShapesValueBudget(t *testing.T) {
	for name, data := range map[string][]byte{
		// About 11 objects and 12 values per property.
		"objects": itemsChains(maxShapesObjects/10 + 1),
		"values":  itemsChains(maxShapesValues / 10),
		// Arrays and commas only: one object.
		"arrays": []byte(`{"plugit_har_shapes":1,"x":[` + strings.Repeat(`[],`, maxShapesValues) + `[]]}`),
	} {
		if len(data) > maxShapesBytes {
			t.Fatalf("%s: fixture is %d bytes, over the size cap", name, len(data))
		}
		var err error
		grew := allocOf(func() { _, err = decodeShapes(data) })
		if !errors.Is(err, errShapesTooComplex) || !errors.Is(err, ingest.ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want errShapesTooComplex marked invalid", name, err)
		}
		if !raceEnabled && grew >= 1<<20 {
			t.Errorf("%s: TotalAlloc grew %d bytes, want < 1 MiB: the document was decoded", name, grew)
		}
	}
	if n := itemsChains(maxShapesObjects/10 + 1); bytes.Count(n, []byte(",")) > maxShapesValues {
		t.Error("the objects fixture is over the value budget too: it tests nothing")
	}
	// Strings may hold any number of structural bytes.
	if tooComplex([]byte(`{"a":"` + strings.Repeat(`{[,\"`, maxShapesValues) + `"}`)) {
		t.Error("structural bytes inside a string were counted")
	}
}

// binaryPaths are n distinct paths of 13 segments, each "p" or "q": no
// position has 3 literals with the rest equal, so none becomes a param.
func binaryPaths(n int) []string {
	out := make([]string, n)
	for i := range n {
		var b strings.Builder
		for bit := range 13 {
			seg := "/p"
			if i>>bit&1 == 1 {
				seg = "/q"
			}
			b.WriteString(seg)
		}
		out[i] = b.String()
	}
	return out
}

// TestScrubMaxedOutputDecodes: a Scrub output with MaxEntries operations
// that uses the whole shape budget is within the decode value budget.
func TestScrubMaxedOutputDecodes(t *testing.T) {
	per := maxKeptNodes / MaxEntries // nodes per entry: 1 query + a body
	var props []string
	for i := range per - 2 {
		props = append(props, fmt.Sprintf(`"f%d":"v"`, i))
	}
	body := "{" + strings.Join(props, ",") + "}"
	var es []string
	for _, p := range binaryPaths(MaxEntries) {
		es = append(es, post("https://api.example.test"+p+"?q=1", "application/json", body))
	}
	out, _, err := Scrub(harDoc(es...), ingest.Options{Endpoint: "https://api.example.test"})
	if err != nil {
		t.Fatal(err)
	}
	d := decodeOut(t, out)
	if len(d.Operations) != MaxEntries || d.Skipped.ShapeBudget != 0 || d.Skipped.OverLimit != 0 {
		t.Fatalf("%d operations, skipped %+v; want %d, none", len(d.Operations), d.Skipped, MaxEntries)
	}
	if tooComplex(out) {
		t.Errorf("a maxed-out Scrub output is over the object or value budget")
	}
	if _, err := decodeShapes(out); err != nil {
		t.Errorf("decodeShapes refused a Scrub output: %v", err)
	}
}

// TestScrubRefusesOversizedOutput: a snapshot that couldn't be read back is
// never produced.
func TestScrubRefusesOversizedOutput(t *testing.T) {
	out := scrubOK(t, harDoc(get(apiEndpoint+"/users")), ingest.Options{Endpoint: apiEndpoint})
	if err := fitShapes(out, len(out)); err != nil {
		t.Errorf("at the limit: %v", err)
	}
	if err := fitShapes(out, len(out)-1); !errors.Is(err, errScrubTooLarge) {
		t.Errorf("over the limit: err = %v, want errScrubTooLarge", err)
	}
}

func TestParamPatternCap(t *testing.T) {
	ps := make([]string, maxParamPatterns+1)
	for i := range ps {
		ps[i] = fmt.Sprintf("/a%d/{}", i)
	}
	if _, err := parsePatterns(ps[:maxParamPatterns]); err != nil {
		t.Errorf("%d patterns: %v", maxParamPatterns, err)
	}
	if _, err := parsePatterns(ps); !errors.Is(err, ErrParamPattern) {
		t.Errorf("%d patterns: err = %v, want ErrParamPattern", len(ps), err)
	}
}
