// Package har is the HAR capture format (SPEC §3.5 P9): a browser or proxy
// capture becomes a shapes-only document, then a REST manifest. Values never
// leave this package: a header, cookie, query, body or response value, or a
// token-like path segment, is dropped or turned into a param.
//
// The package is pure (no network, filesystem, clock, env or randomness) and
// its output is deterministic. It never imports httpx, secrets or a dialer
// (T17).
package har

import "errors"

const (
	// LatestTemplating is the newest path-templating version. A shapes
	// document records the version it was templated with, and sync keeps it
	// unless the user opts in (N4).
	LatestTemplating = 1
	// varyThreshold is how many distinct literals at one position, with the
	// rest of the path equal, turn that position into a param (D4).
	varyThreshold = 3
)

var (
	// ErrUnsupportedHAR means the input is not a HAR 1.1 or 1.2 capture.
	ErrUnsupportedHAR = errors.New("unsupported HAR: need a HAR 1.1 or 1.2 capture with log.entries")
	// ErrTemplatingVersion means a templating version this build doesn't know.
	ErrTemplatingVersion = errors.New("this HAR templating version needs a newer plugit")
	// ErrParamPattern means a P1 param pattern is not a "/"-rooted path of
	// literal segments and {}, with at least one {}.
	ErrParamPattern = errors.New("har param pattern must be a /-rooted path of literal segments and {}, with at least one {}")
	// ErrPathTooLong means a captured path has more than 32 segments.
	ErrPathTooLong = errors.New("HAR path has too many segments")
)
