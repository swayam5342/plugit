package ingest

import (
	"fmt"
	"strings"
	"testing"
)

// An unencodable request is a programming error: canonical panics rather
// than give every such request the same (nil) cache key.
func TestCanonicalPanicsOnUnencodable(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(fmt.Sprint(r), "ingest.Request") {
			t.Errorf("recovered %v, want a panic naming ingest.Request", r)
		}
	}()
	canonical(make(chan int))
}
