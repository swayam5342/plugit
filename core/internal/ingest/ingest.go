// Package ingest turns source bytes into a model.Manifest by detecting the
// source format and routing to the matching Format (SPEC §3.5 P4). Detection
// runs in the isolate child, so every format gets child-process isolation
// for free (T2). This package holds only the interface, the neutral Request
// and Dispatch; the concrete format list lives in core/internal/formats.
package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/swayam5342/plugit/core/model"
)

// ErrUnsupportedFormat means no Format matched the source or the forced
// format name is unknown.
var ErrUnsupportedFormat = errors.New("unsupported spec format")

// ErrInvalidSpec means a format recognized the source but rejected it as
// malformed (a syntax error, a $ref cycle, ...), as opposed to a well-formed
// spec of a kind or version that isn't supported.
var ErrInvalidSpec = errors.New("invalid spec")

// MarkInvalid makes err match ErrInvalidSpec too, keeping its text.
func MarkInvalid(err error) error {
	if errors.Is(err, ErrInvalidSpec) {
		return err
	}
	return invalidError{err}
}

type invalidError struct{ error }

func (e invalidError) Unwrap() []error { return []error{e.error, ErrInvalidSpec} }

// Format turns source bytes of one format into a Manifest.
type Format interface {
	Name() string                                             // "openapi", "postman", …
	Protocol() model.Protocol                                 // the protocol its manifests carry
	Detect(data []byte) bool                                  // cheap and deterministic
	Parse(data []byte, opts Options) (*model.Manifest, error) // runs in the isolate child
}

// Scrubber is an optional Format capability: Scrub turns the raw input into
// a value-free document. That document is the snapshot, and Parse receives
// it instead of the raw input.
type Scrubber interface {
	Scrub(data []byte, opts Options) (scrubbed []byte, advice []string, err error)
}

// Result is a parse's outcome.
type Result struct {
	Manifest *model.Manifest
	Snapshot []byte   // what to save as source.snapshot; nil = the input as is
	Advice   []string // human hints for stderr; never persisted, never sent to the model
}

// SnapshotFor is what to save as the snapshot of input: Snapshot, or input
// when the format kept no scrubbed copy.
func (r Result) SnapshotFor(input []byte) []byte {
	if r.Snapshot != nil {
		return r.Snapshot
	}
	return input
}

// Dispatch parses data as req says: with the format named by req.Format,
// or, when it is empty, the first Format in formats whose Detect matches. Order matters: a
// more specific format comes before a fallback. The manifest's Format is
// set to the name of the format that parsed it (SPEC 3.4: which ingester
// produced it), so it is always a name --format and source.format accept.
func Dispatch(formats []Format, data []byte, req Request) (Result, error) {
	forceName, opts := req.Format, req.Options
	if forceName != "" {
		for _, f := range formats {
			if f.Name() == forceName {
				return parseWith(f, data, opts)
			}
		}
		return Result{}, fmt.Errorf("%w: unknown format %q", ErrUnsupportedFormat, forceName)
	}
	for _, f := range formats {
		if f.Detect(data) {
			return parseWith(f, data, opts)
		}
	}
	if reason := jsonSyntaxError(data); reason != nil {
		return Result{}, fmt.Errorf("%w: no format recognized the source (it starts like JSON but is not valid JSON: %w; set source.format in plugit.yaml, or pass --format NAME to plugit add or run)", ErrUnsupportedFormat, reason)
	}
	return Result{}, fmt.Errorf("%w: no format recognized the source", ErrUnsupportedFormat)
}

// jsonSyntaxError returns the JSON syntax error of data when it looks like a
// JSON object (its first byte after a BOM and whitespace is '{') but does not
// decode: a syntax error before a format's marker key hides the key from
// detection, and a YAML flow-mapping root ({openapi: 3.0.0, ...}) is not
// detected; the error says why and points at source.format and --format.
// It returns nil for anything else.
func jsonSyntaxError(data []byte) error {
	data = bytes.TrimLeft(TrimBOM(data), " \t\r\n")
	if len(data) == 0 || data[0] != '{' {
		return nil
	}
	var v struct{}
	var syn *json.SyntaxError
	if err := json.Unmarshal(data, &v); errors.As(err, &syn) {
		return syn
	}
	return nil
}

func parseWith(f Format, data []byte, opts Options) (Result, error) {
	var res Result
	if s, ok := f.(Scrubber); ok {
		scrubbed, advice, err := s.Scrub(data, opts)
		if err != nil {
			return Result{}, err
		}
		if len(scrubbed) == 0 {
			// A nil snapshot means "save the input": fail closed instead.
			return Result{}, fmt.Errorf("%s: scrubbing produced nothing", f.Name())
		}
		data, res.Snapshot, res.Advice = scrubbed, scrubbed, advice
	}
	m, err := f.Parse(data, opts)
	if err != nil {
		return Result{}, err
	}
	if m != nil {
		m.Format = f.Name()
	}
	res.Manifest = m
	return res, nil
}

var utf8BOM = []byte{0xef, 0xbb, 0xbf}

// TrimBOM drops one leading UTF-8 byte order mark from data, if present.
func TrimBOM(data []byte) []byte {
	return bytes.TrimPrefix(data, utf8BOM)
}

// JSONHasRootKey reports whether data (after a UTF-8 BOM and whitespace) is
// a JSON object with one of keys at its top level. It streams the root keys,
// skipping each value unread, and stops at the first match or the first
// syntax error. A key nested deeper never counts.
func JSONHasRootKey(data []byte, keys ...string) bool {
	dec := json.NewDecoder(bytes.NewReader(TrimBOM(data)))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return false
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return false
		}
		key, ok := tok.(string)
		if !ok {
			return false
		}
		if slices.Contains(keys, key) {
			return true
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return false
		}
	}
	return false
}
