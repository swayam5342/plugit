package har

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/origin"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
)

// ShapesVersion is the shapes document format version.
const ShapesVersion = 1

var (
	// ErrEndpointMismatch means a shapes document was scrubbed for another
	// endpoint than the one asked for, or is a survey.
	ErrEndpointMismatch = errors.New("the captured traffic was scrubbed for a different endpoint: re-run plugit sync")
	// ErrRetemplateNeedsCapture means a shapes document was templated with
	// another version or other param patterns than the ones asked for.
	ErrRetemplateNeedsCapture = errors.New("changing the templating version or param patterns needs the original capture: re-run plugit sync")
	// errEndpoint means the endpoint isn't one the scrub can pin. It never
	// echoes the endpoint: it may hold userinfo or a query value.
	errEndpoint = errors.New("har: the endpoint must be an http or https URL with a host and no userinfo, query or fragment")
)

// Shapes is the value-free document a capture is scrubbed into: what is
// saved as the snapshot, and what Build reads.
type Shapes struct {
	Version    int         `json:"plugit_har_shapes"`
	Templating int         `json:"templating"`
	Endpoint   string      `json:"endpoint,omitempty"`   // canonical endpoint; "" only in a survey
	Params     []string    `json:"params,omitempty"`     // P1 patterns applied
	Survey     []OriginRef `json:"survey,omitempty"`     // survey only
	Operations []Operation `json:"operations,omitempty"` // sorted by Path, Method
	Skipped    Skipped     `json:"skipped"`
}

// OriginRef is one surveyed origin, in canonical form (the default port
// elided), with the count of entries that survived the noise rules. Origin
// "" is the bucket that origins past maxSurveyOrigins were folded into; it
// sorts last, after count descending then origin ascending.
type OriginRef struct {
	Origin string `json:"origin"`
	Count  int    `json:"count"`
}

// Operation is one (method, path template) and the shapes seen for it.
type Operation struct {
	Method string       `json:"method"`
	Path   string       `json:"path"` // relative to Endpoint's base path, "/users/{users_id}"
	Count  int          `json:"count"`
	Query  []QueryParam `json:"query,omitempty"`
	Body   *Body        `json:"body,omitempty"`
}

// QueryParam is one query name and its types-only schema.
type QueryParam struct {
	Name   string         `json:"name"`
	Schema map[string]any `json:"schema"`
}

// Body is a request body's media type and types-only schema.
type Body struct {
	ContentType string         `json:"content_type"`
	Schema      map[string]any `json:"schema"`
}

// Scrub turns a raw HAR or a shapes document into canonical shapes bytes,
// plus advice for stderr (never part of the document).
//
// With opts.Endpoint "" a raw HAR gives a survey: origins and counts, no
// operations. Otherwise only entries on the endpoint's origin under its base
// path (a segment prefix) are kept, with paths made relative; the rest count
// in Skipped.OutsideEndpoint.
//
// A shapes document is never re-templated: a survey, another endpoint, or
// another templating version or param list is an error; otherwise it is
// re-sanitized, which is idempotent.
func Scrub(data []byte, opts ingest.Options) ([]byte, []string, error) {
	version := opts.HARTemplating
	if version == 0 {
		version = LatestTemplating
	}
	if version < 1 || version > LatestTemplating {
		return nil, nil, fmt.Errorf("templating version %d: %w", version, ErrTemplatingVersion)
	}
	if shapesMarkerFirst(data) {
		out, err := rescrub(data, opts, version)
		return out, nil, err
	}
	d := Shapes{Version: ShapesVersion, Templating: version}
	var adv []string
	if opts.Endpoint == "" {
		_, sk, a, origins, err := normalize(data, nil)
		if err != nil {
			return nil, nil, err
		}
		d.Skipped, adv = sk, a
		for o, c := range origins {
			// An origin no endpoint could pin (port 0443 or 99999, say) is
			// a bad URL, not a candidate.
			if o != "" && !canonicalOrigin(displayOrigin(o)) {
				d.Skipped.BadURL += c
				continue
			}
			d.Survey = append(d.Survey, OriginRef{displayOrigin(o), c})
		}
	} else {
		ep, err := parseEndpoint(opts.Endpoint)
		if err != nil {
			return nil, nil, err
		}
		keep := func(o string, segs []string) bool {
			return o == ep.origin && len(segs) >= len(ep.base) && slices.Equal(segs[:len(ep.base)], ep.base)
		}
		es, sk, a, _, err := normalize(data, keep)
		if err != nil {
			return nil, nil, err
		}
		keys := make([]pathKey, len(es))
		for i, e := range es {
			keys[i] = e.pathKey
			keys[i].segments = e.segments[len(ep.base):]
		}
		tpls, err := template(version, keys, opts.HARParams)
		if err != nil {
			return nil, nil, err
		}
		d.Endpoint, d.Params, d.Skipped, adv = ep.display, canonicalParams(opts.HARParams), sk, a
		d.Operations = aggregate(es, tpls, &d.Skipped)
	}
	// The fresh document goes through the same sanitize as a decoded one, so
	// a re-scrub sees a fixed point.
	if err := sanitize(&d); err != nil {
		return nil, nil, err
	}
	out, err := json.Marshal(d)
	return out, adv, err
}

// errMarker stops the root scan in shapesMarkerFirst.
var errMarker = errors.New("marker found")

// shapesMarkerFirst reports whether data's root object names
// plugit_har_shapes before log (raw keys, as walkEntries reads them). It
// scans without copying a value, so a large capture or an oversized shapes
// document costs no allocation before its size is checked.
func shapesMarkerFirst(data []byte) bool {
	s := &scanner{b: ingest.TrimBOM(data)}
	i := s.ws(0)
	if i >= len(s.b) || s.b[i] != '{' {
		return false
	}
	shapes := false
	_, _ = s.object(i, 0, func(k []byte, v int) (int, error) {
		switch string(k) {
		case "plugit_har_shapes":
			shapes = true
			return v, errMarker
		case "log":
			return v, errMarker
		}
		return s.skip(v, 1)
	})
	return shapes
}

// rescrub checks a shapes document against the request, then re-encodes it.
func rescrub(data []byte, opts ingest.Options, version int) ([]byte, error) {
	d, err := decodeShapes(data)
	if err != nil {
		return nil, err
	}
	if d.Endpoint == "" || opts.Endpoint == "" {
		return nil, ErrEndpointMismatch
	}
	ep, err := parseEndpoint(opts.Endpoint)
	if err != nil {
		return nil, err
	}
	if ep.display != d.Endpoint {
		return nil, ErrEndpointMismatch
	}
	if d.Templating != version || !slices.Equal(d.Params, canonicalParams(opts.HARParams)) {
		return nil, ErrRetemplateNeedsCapture
	}
	return json.Marshal(d)
}

// aggregate merges entries on (method, template). Every merge is
// commutative and associative, so entry order never changes the result.
func aggregate(es []entry, tpls []string, sk *Skipped) []Operation {
	type agg struct {
		count  int
		query  map[string]map[string]any
		ctN    map[string]int
		bodies map[string]map[string]any
	}
	groups := map[[2]string]*agg{}
	var order [][2]string
	for i, e := range es {
		k := [2]string{e.method, tpls[i]}
		g := groups[k]
		if g == nil {
			g = &agg{query: map[string]map[string]any{}, ctN: map[string]int{}, bodies: map[string]map[string]any{}}
			groups[k] = g
			order = append(order, k)
		}
		g.count++
		for name, v := range e.query {
			s, _ := v.(map[string]any)
			if prev, seen := g.query[name]; seen {
				s = restutil.MergeSchema(prev, s)
			}
			g.query[name] = s
		}
		if b := e.body; b != nil {
			g.ctN[b.ContentType]++
			s := b.Schema
			if prev, seen := g.bodies[b.ContentType]; seen {
				s = restutil.MergeSchema(prev, s)
			}
			g.bodies[b.ContentType] = s
		}
	}
	ops := make([]Operation, 0, len(order))
	for _, k := range order {
		g := groups[k]
		op := Operation{Method: k[0], Path: k[1], Count: g.count}
		// Over the per-entry name cap, the union is dropped whole, as
		// queryShape drops an entry's names.
		if len(g.query) > restutil.MaxInferProps {
			sk.DroppedNames += len(g.query)
		} else {
			for name, s := range g.query {
				op.Query = append(op.Query, QueryParam{name, s})
			}
		}
		// The most frequent content type; ties go to the lexically first.
		best := ""
		for ct, n := range g.ctN {
			if best == "" || n > g.ctN[best] || n == g.ctN[best] && ct < best {
				best = ct
			}
		}
		if best != "" {
			op.Body = &Body{best, g.bodies[best]}
		}
		ops = append(ops, op)
	}
	return ops
}

// endpoint is a parsed endpoint: its origin.Origin form for matching, its
// escaped base-path segments, and its canonical display form.
type endpoint struct {
	origin, display string
	base            []string
}

// parseEndpoint parses a user's endpoint. The canonical form is the scheme
// and host lower-cased, the scheme's default port elided, and the escaped
// base path without trailing slashes.
func parseEndpoint(s string) (endpoint, error) {
	u, err := url.Parse(s)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" || strings.ContainsAny(s, "?#") ||
		strings.Contains(u.Hostname(), "%") {
		return endpoint{}, errEndpoint
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" || !validPort(u.Port()) {
		return endpoint{}, errEndpoint
	}
	// ASCII only: the survey shows a host in its punycode form to copy.
	for _, c := range []byte(u.Hostname()) {
		if c >= 0x80 {
			return endpoint{}, errEndpoint
		}
	}
	ep := endpoint{origin: origin.Origin(u), display: displayOrigin(origin.Origin(u))}
	if p := strings.TrimRight(u.EscapedPath(), "/"); p != "" {
		ep.display += p
		ep.base = strings.Split(strings.TrimPrefix(p, "/"), "/")
	}
	for _, seg := range ep.base {
		if dec, err := url.PathUnescape(seg); err != nil || dec == "." || dec == ".." {
			return endpoint{}, errEndpoint
		}
	}
	return ep, nil
}

// validPort accepts no port, or 1-65535 written without a leading zero.
func validPort(p string) bool {
	if p == "" {
		return true
	}
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535 && strconv.Itoa(n) == p
}

// displayOrigin turns an origin.Origin string into canonical form: the
// scheme's default port elided. "" stays "".
func displayOrigin(o string) string {
	switch {
	case strings.HasPrefix(o, "http://"):
		return strings.TrimSuffix(o, ":80")
	case strings.HasPrefix(o, "https://"):
		return strings.TrimSuffix(o, ":443")
	}
	return o
}
