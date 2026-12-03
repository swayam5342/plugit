package ingest

import (
	"strings"
	"testing"
)

// An unencodable request is a programming error: canonical returns an error
// rather than give every such request the same (nil) cache key.
func TestCanonicalErrorsOnUnencodable(t *testing.T) {
	b, err := canonical(make(chan int))
	if err == nil || !strings.Contains(err.Error(), "ingest.Request") {
		t.Errorf("canonical(chan) = %q, %v; want an error naming ingest.Request", b, err)
	}
	if b != nil {
		t.Errorf("canonical(chan) returned bytes %q alongside the error", b)
	}
}
