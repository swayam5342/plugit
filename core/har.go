package core

import (
	"net/url"
	"strings"

	"github.com/swayam5342/plugit/core/internal/protocol/rest/har"
	"github.com/swayam5342/plugit/core/internal/spec"
)

// LatestHARTemplating is the newest HAR path-templating version
// (LoadOptions.HARTemplating). An app records the version a capture was
// templated with and keeps it until the user opts in to a newer one.
const LatestHARTemplating = har.LatestTemplating

// MaxHARShapesBytes is the largest HAR shapes document (LoadResult.Snapshot
// of a HAR capture) Load writes or reads: an app's snapshot store must hold
// one this size.
const MaxHARShapesBytes = har.MaxShapesBytes

// MaxSpecBytes is the FetchSpec cap (NetworkOptions.MaxSpecBytes) for a
// source: 256 MiB for a HAR capture (format "har", or with format "" a file
// path or URL path ending ".har" in any case), else the 20 MiB spec default.
// An explicit format wins over the name.
func MaxSpecBytes(source, format string) int64 {
	if format != "" {
		if format == "har" {
			return har.MaxInputBytes
		}
		return spec.DefaultMaxBytes
	}
	p := source
	if u, err := url.Parse(source); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
		p = u.Path
	}
	if strings.HasSuffix(strings.ToLower(p), ".har") {
		return har.MaxInputBytes
	}
	return spec.DefaultMaxBytes
}

// CheckHARParams checks HAR param patterns (LoadOptions.HARParams) as Load
// does: each a "/"-rooted path of literal segments, empty segments and {},
// with at least one {}. An empty segment is structure (a trailing or doubled
// slash): it matches only an empty segment, and a {} never matches one. The
// error wraps ErrHARParamPattern and names a pattern by position,
// never by value.
func CheckHARParams(params []string) error { return har.CheckParams(params) }

// HARShapes is what a HAR shapes document (LoadResult.Snapshot of a HAR
// capture) says about itself: the endpoint it was scrubbed for, or, for a
// survey (Load with no Endpoint), "" and the origins the capture reached;
// and the templating version and param patterns (canonical: sorted, no
// repeats) it was made with. Load re-reads a shapes document only with
// those same three, so an app whose config moved on can still load an old
// one to compare against.
type HARShapes struct {
	Endpoint   string
	Survey     []HAROrigin
	Templating int
	Params     []string
}

// HAROrigin is one origin a HAR survey saw, in canonical form, and how many
// requests went there. Origin "" counts the requests to the origins past the
// survey's limit; it is not an endpoint.
type HAROrigin struct {
	Origin   string
	Requests int
}

// ReadHARShapes decodes a HAR shapes document strictly, in this process: it
// is the parse child's output, and the decode is capped at
// MaxHARShapesBytes and bounded in complexity before it starts. Anything
// else, a raw capture included, is an error.
func ReadHARShapes(snapshot []byte) (HARShapes, error) {
	d, err := har.Inspect(snapshot)
	if err != nil {
		return HARShapes{}, err
	}
	out := HARShapes{Endpoint: d.Endpoint, Templating: d.Templating, Params: d.Params}
	for _, o := range d.Survey {
		out.Survey = append(out.Survey, HAROrigin{Origin: o.Origin, Requests: o.Count})
	}
	return out, nil
}
