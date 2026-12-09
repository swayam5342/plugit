package ingest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Request is everything a parse depends on besides the source bytes. It is
// the only parse configuration that crosses the isolate child boundary, and
// the manifest cache key is derived from it, so a new field here busts the
// cache with no other change.
type Request struct {
	Format  string  `json:"format,omitempty"` // forced format; "" = detect
	Options Options `json:"options"`
}

// Canonical is r's deterministic JSON encoding: map keys sorted, and empty
// maps and slices dropped, so nil, {} and {"ts":{}} encode alike.
func (r Request) Canonical() ([]byte, error) { return canonical(r) }

// canonical errors if v can't be encoded: every Request field must be
// (TestRequestEveryFieldChangesKey), and a nil fallback would give every
// unencodable request the same cache key.
func canonical(v any) ([]byte, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("ingest.Request must be JSON-encodable: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var x any
	if err := dec.Decode(&x); err != nil {
		return nil, fmt.Errorf("ingest.Request: decoding its own JSON: %w", err)
	}
	out, err := json.Marshal(prune(x))
	if err != nil {
		return nil, fmt.Errorf("ingest.Request: re-encoding its JSON: %w", err)
	}
	return out, nil
}

// SHA256 is the hex sha256 of r.Canonical().
func (r Request) SHA256() (string, error) {
	b, err := r.Canonical()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// prune drops, recursively, every object member whose value is an empty
// object or array after pruning.
func prune(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, e := range x {
			e = prune(e)
			if isEmpty(e) {
				delete(x, k)
			} else {
				x[k] = e
			}
		}
	case []any:
		for i, e := range x {
			x[i] = prune(e)
		}
	}
	return v
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case map[string]any:
		return len(x) == 0
	case []any:
		return len(x) == 0
	}
	return false
}
