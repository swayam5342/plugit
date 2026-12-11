// Package har is the HAR capture format (SPEC §3.5 P9): a browser or proxy
// capture becomes a shapes-only document, then a REST manifest. Values never
// leave this package: a header, cookie, query, body or response value, or a
// token-like path segment, is dropped or turned into a param.
//
// The package is pure (no network, filesystem, clock, env or randomness) and
// its output is deterministic. It never imports httpx, secrets or a dialer
// (T17).
package har

import (
	"errors"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

const (
	// LatestTemplating is the newest path-templating version. A shapes
	// document records the version it was templated with, and sync keeps it
	// unless the user opts in (N4).
	LatestTemplating = 1
	// varyThreshold is how many distinct literals at one position, with the
	// rest of the path equal, turn that position into a param (D4).
	varyThreshold = 3

	// MaxInputBytes caps a raw capture (N1): the walk is streaming and
	// zero-copy, so a "with content" export fits.
	MaxInputBytes = 256 << 20
	// MaxEntries caps the entries kept from one capture, in log order (P9).
	MaxEntries = 5000
	// maxBodyInfer caps a request body that is decoded to infer its shape.
	maxBodyInfer = 1 << 20
	// maxDepth caps inferred schema depth (rule 3).
	maxDepth = 12
	// jsonRPCHint is how many JSON-RPC bodies to one (origin, method, path)
	// give the JSON-RPC advice line (P5).
	jsonRPCHint = 5
)

var (
	// ErrUnsupportedHAR means the input is not a HAR 1.1 or 1.2 capture.
	ErrUnsupportedHAR = errors.New("unsupported HAR: need a HAR 1.1 or 1.2 capture with log.entries")
	// ErrTemplatingVersion means a templating version this build doesn't know.
	ErrTemplatingVersion = errors.New("this HAR templating version needs a newer plugit")
	// ErrParamPattern means a P1 param pattern is not a "/"-rooted path of
	// literal segments, empty segments (structure: a trailing or doubled
	// slash) and {}, with at least one {}.
	ErrParamPattern = errors.New("har param pattern must be a /-rooted path of literal segments, empty segments and {}, with at least one {}")
	// ErrPathTooLong means a captured path has more than 32 segments.
	ErrPathTooLong = errors.New("HAR path has too many segments")
)

// Detect reports whether data is a raw HAR capture: a JSON object whose
// root names the raw key "log", with an object value, before
// "plugit_har_shapes".
func Detect(data []byte) bool { return rootMarker(data) == "log" }

// IsShapes reports whether data is a scrubbed shapes document: a JSON object
// whose root names the raw key "plugit_har_shapes" before an object "log".
func IsShapes(data []byte) bool { return rootMarker(data) == "plugit_har_shapes" }

// DetectAny reports whether data is either: Detect || IsShapes, in one scan.
func DetectAny(data []byte) bool { return rootMarker(data) != "" }

// errMarker stops the root scan in rootMarker.
var errMarker = errors.New("marker found")

// rootMarker returns whichever of the raw root keys "log" (only with an
// object value) and "plugit_har_shapes" data's root object names first (as
// walkEntries reads keys: escapes are not decoded), or "". A root "log" that
// isn't an object is skipped, so an OpenAPI document or an introspection
// result that happens to carry one falls through to its own format. It
// scans without copying a value, so a large capture costs no allocation
// before its size is checked.
func rootMarker(data []byte) string {
	s := &scanner{b: ingest.TrimBOM(data)}
	i := s.ws(0)
	if i >= len(s.b) || s.b[i] != '{' {
		return ""
	}
	found := ""
	_, _ = s.object(i, 0, func(k []byte, v int) (int, error) {
		if string(k) == "plugit_har_shapes" || string(k) == "log" && s.b[v] == '{' {
			found = string(k)
			return v, errMarker
		}
		return s.skip(v, 1)
	})
	return found
}
