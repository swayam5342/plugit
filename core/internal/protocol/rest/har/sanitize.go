package har

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
)

// errShapes is a shapes document that doesn't decode strictly. It never
// echoes the input.
var errShapes = errors.New("invalid HAR shapes document: bad syntax or an unknown field")

// maxShapesBytes caps a shapes document. Scrub writes at most MaxEntries
// operations of bounded size, far below it, and refuses to write more
// (fitShapes); a larger one is refused before any decode.
const maxShapesBytes = 32 << 20

// fitShapes refuses a Scrub output over limit, so a snapshot decodeShapes
// would refuse is never written.
func fitShapes(out []byte, limit int) error {
	if len(out) > limit {
		return errScrubTooLarge
	}
	return nil
}

var (
	errShapesTooLarge   = errors.New("HAR shapes document is over 32 MiB: re-run plugit sync")
	errScrubTooLarge    = errors.New("the scrubbed HAR shapes document would be over 32 MiB: pin a narrower endpoint")
	errShapesTooComplex = errors.New("HAR shapes document has more structure than a capture can produce: re-run plugit sync")
)

// maxShapesValues caps the '{', '[' and ',' bytes outside strings in a
// shapes document, so decoding it costs about its size, not a multiple. A
// Scrub output stays under it: each of at most maxKeptNodes schema maps
// costs at most 6 (its '{', 3 commas for type/format/properties-or-items,
// its properties map's '{', the comma before it in its parent) plus 3 for
// a query wrapper around it; each of at most MaxEntries operations at most
// 9 (its '{', 4 commas, query '[', body '{' and comma, the comma before
// it); each survey origin 3; each P1 pattern 1; the root, skipped and
// their arrays under 64.
const maxShapesValues = 9*maxKeptNodes + 9*MaxEntries + 3*maxSurveyOrigins + maxParamPatterns + 64

// maxShapesObjects caps the '{' bytes outside strings: objects cost the
// most to decode. In a Scrub output each of at most maxKeptNodes schema
// maps is one object, plus at most one properties map (its own) and one
// query wrapper (around a query's root map) per map; each operation adds its
// own object and its body's; each survey origin one; the root and skipped
// two.
const maxShapesObjects = 3*maxKeptNodes + 2*MaxEntries + maxSurveyOrigins + 64

// tooComplex reports whether data has more than maxShapesObjects '{' or
// more than maxShapesValues '{', '[' or ',' bytes outside strings. It reads
// bytes only, never allocating.
func tooComplex(data []byte) bool {
	n, objs, inStr := 0, 0, false
	for i := 0; i < len(data); i++ {
		switch c := data[i]; {
		case inStr && c == '\\':
			i++
		case c == '"':
			inStr = !inStr
		case !inStr && (c == '{' || c == '[' || c == ','):
			if c == '{' {
				objs++
			}
			if n++; n > maxShapesValues || objs > maxShapesObjects {
				return true
			}
		}
	}
	return false
}

// paramSegment is a {name} path segment as render writes it.
var paramSegment = regexp.MustCompile(`^\{[a-z][a-z0-9_]{0,63}\}$`)

// bodyTypes are the body media types normalize models.
var bodyTypes = map[string]bool{"application/json": true, restutil.CTForm: true, restutil.CTMultipart: true}

// decodeShapes decodes a shapes document, then sanitizes it. A document
// over maxShapesBytes, maxShapesObjects or maxShapesValues is refused
// before any decode. A version other than
// ShapesVersion wraps ErrUnsupportedHAR. An unknown field anywhere outside a
// schema rejects the whole document (fail closed): the format has no
// optional extensions, so one means a hand edit or a newer writer. Field
// names match case-insensitively, as encoding/json does; that is harmless,
// since the output is always re-encoded. Inside a schema, unknown keys are
// dropped by sanitize.
func decodeShapes(data []byte) (Shapes, error) {
	if len(data) > maxShapesBytes {
		return Shapes{}, ingest.MarkInvalid(errShapesTooLarge)
	}
	if tooComplex(data) {
		return Shapes{}, ingest.MarkInvalid(errShapesTooComplex)
	}
	data = ingest.TrimBOM(data)
	var v struct {
		Version *int `json:"plugit_har_shapes"`
	}
	if json.Unmarshal(data, &v) != nil {
		return Shapes{}, ingest.MarkInvalid(errShapes)
	}
	if v.Version == nil || *v.Version != ShapesVersion {
		return Shapes{}, fmt.Errorf("HAR shapes document version: %w", ErrUnsupportedHAR)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var d Shapes
	if dec.Decode(&d) != nil {
		return Shapes{}, ingest.MarkInvalid(errShapes)
	}
	if _, err := dec.Token(); err != io.EOF {
		return Shapes{}, ingest.MarkInvalid(errShapes)
	}
	if err := sanitize(&d); err != nil {
		return Shapes{}, err
	}
	return d, nil
}

// sanitize drops whatever a shapes document may not hold, counting each
// dropped item in Skipped.Tampered, and puts the rest in canonical order. It
// is a fixed point on its own output, so a re-scrub adds nothing.
//
// Caps bound the work on a hostile document: MaxEntries operations,
// restutil.MaxInferProps query params per operation, maxSurveyOrigins
// origins, and SanitizeSchema's depth and property caps.
func sanitize(d *Shapes) error {
	if d.Templating < 1 || d.Templating > LatestTemplating {
		return fmt.Errorf("templating version %d: %w", d.Templating, ErrTemplatingVersion)
	}
	if _, err := parsePatterns(d.Params); err != nil {
		return err
	}
	d.Params = canonicalParams(d.Params)
	tampered := 0
	sk := reflect.ValueOf(&d.Skipped).Elem()
	for i := range sk.NumField() {
		if f := sk.Field(i); f.Int() < 0 {
			f.SetInt(0)
			tampered++
		}
	}
	if d.Endpoint == "" {
		tampered += len(d.Operations)
		d.Operations = nil
		d.Survey = sanitizeSurvey(d.Survey, &tampered)
	} else {
		if ep, err := parseEndpoint(d.Endpoint); err != nil || ep.display != d.Endpoint {
			return ErrEndpointMismatch
		}
		tampered += len(d.Survey)
		d.Survey = nil
		d.Operations = sanitizeOps(d.Operations, &tampered)
	}
	if d.Skipped.Tampered > math.MaxInt-tampered {
		d.Skipped.Tampered = math.MaxInt
	} else {
		d.Skipped.Tampered += tampered
	}
	return nil
}

func sanitizeOps(ops []Operation, tampered *int) []Operation {
	if len(ops) > MaxEntries {
		*tampered += len(ops) - MaxEntries
		ops = ops[:MaxEntries]
	}
	var out []Operation
	for _, op := range ops {
		if !allowedMethods[op.Method] || op.Count < 1 || !validTemplate(op.Path) {
			*tampered++
			continue
		}
		op.Query = sanitizeQuery(op.Query, tampered)
		if b := op.Body; b != nil {
			if bodyTypes[b.ContentType] {
				op.Body = &Body{b.ContentType, sanitizeSchema(b.Schema, tampered)}
			} else {
				op.Body = nil
				*tampered++
			}
		}
		out = append(out, op)
	}
	slices.SortStableFunc(out, func(a, b Operation) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), strings.Compare(a.Method, b.Method))
	})
	return compactCounting(out, func(a, b Operation) bool { return a.Path == b.Path && a.Method == b.Method }, tampered)
}

func sanitizeQuery(q []QueryParam, tampered *int) []QueryParam {
	if len(q) > restutil.MaxInferProps {
		*tampered += len(q) - restutil.MaxInferProps
		q = q[:restutil.MaxInferProps]
	}
	var out []QueryParam
	for _, p := range q {
		if !isLiteralName(p.Name) {
			*tampered++
			continue
		}
		out = append(out, QueryParam{p.Name, sanitizeSchema(p.Schema, tampered)})
	}
	slices.SortStableFunc(out, func(a, b QueryParam) int { return strings.Compare(a.Name, b.Name) })
	return compactCounting(out, func(a, b QueryParam) bool { return a.Name == b.Name }, tampered)
}

// sanitizeSurvey keeps canonical origins (and the "" bucket) with a count of
// at least 1, once each, sorted by count descending, then origin, "" last.
func sanitizeSurvey(s []OriginRef, tampered *int) []OriginRef {
	if len(s) > maxSurveyOrigins {
		*tampered += len(s) - maxSurveyOrigins
		s = s[:maxSurveyOrigins]
	}
	var out []OriginRef
	seen := map[string]bool{}
	for _, r := range s {
		if r.Count < 1 || seen[r.Origin] || r.Origin != "" && !canonicalOrigin(r.Origin) {
			*tampered++
			continue
		}
		seen[r.Origin] = true
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b OriginRef) int {
		if (a.Origin == "") != (b.Origin == "") {
			if a.Origin == "" {
				return 1
			}
			return -1
		}
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Origin, b.Origin))
	})
	return out
}

// compactCounting drops each element equal to the one kept before it,
// counting it as tampered.
func compactCounting[T any](s []T, eq func(a, b T) bool, tampered *int) []T {
	var out []T
	for _, x := range s {
		if len(out) > 0 && eq(out[len(out)-1], x) {
			*tampered++
			continue
		}
		out = append(out, x)
	}
	return out
}

// sanitizeSchema keeps only a schema's types (restutil.SanitizeSchema, with
// the D4 rule on property names), counting a changed schema as tampered.
func sanitizeSchema(s map[string]any, tampered *int) map[string]any {
	out := restutil.SanitizeSchema(s, 1, isLiteralName)
	if !reflect.DeepEqual(s, out) && (len(s) > 0 || len(out) > 0) {
		*tampered++
	}
	return out
}

// validTemplate reports whether p is a path render could write: "/"-rooted,
// within the path caps, each segment empty, a literal, or a {name} used once.
func validTemplate(p string) bool {
	rest, ok := strings.CutPrefix(p, "/")
	if !ok || len(p) > maxPathBytes {
		return false
	}
	segs := strings.Split(rest, "/")
	if len(segs) > maxPathSegments {
		return false
	}
	seen := map[string]bool{}
	for _, s := range segs {
		switch {
		case s == "" || isLiteralSegment(s):
		case paramSegment.MatchString(s) && !seen[s]:
			seen[s] = true
		default:
			return false
		}
	}
	return true
}

// canonicalOrigin reports whether o is an origin in canonical form, with no
// path.
func canonicalOrigin(o string) bool {
	ep, err := parseEndpoint(o)
	return err == nil && ep.base == nil && ep.display == o
}

// canonicalParams is a sorted, deduplicated copy of P1 patterns: their order
// never changes templating, so it never makes a re-scrub fail.
func canonicalParams(p []string) []string {
	if len(p) == 0 {
		return nil
	}
	return slices.Compact(slices.Sorted(slices.Values(p)))
}
