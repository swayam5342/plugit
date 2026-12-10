package har

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
	"github.com/swayam5342/plugit/core/internal/schema"
	"github.com/swayam5342/plugit/core/model"
)

// degradedDetail is every HAR tool's one schema-degraded issue (L012).
const degradedDetail = "captured traffic: parameters inferred from types only; nothing is known to be required"

// errNotCanonical is a shapes document whose endpoint or a survey origin
// isn't in canonical form. It never echoes either.
var errNotCanonical = errors.New("invalid HAR shapes document: an endpoint or origin is not in canonical form")

// Build turns a shapes document (Scrub's output) into a manifest. A survey
// gives no tools: its origins become the candidate endpoints, untrusted like
// every source's (T3). Otherwise each operation becomes one tool under the
// document's endpoint, its only candidate. Warnings carry counts only.
func Build(shapes []byte, opts restutil.Options) (*model.Manifest, error) {
	d, err := decodeShapes(shapes)
	if err != nil {
		return nil, err
	}
	if err := checkCanonical(d); err != nil {
		return nil, err
	}
	b := &restutil.Builder{Opts: opts}
	b.M.Format = "har"
	b.M.SpecVersion = fmt.Sprintf("har-shapes-%d/templating-%d", d.Version, d.Templating)
	b.M.Title = "Captured API"
	if d.Endpoint == "" {
		for _, r := range d.Survey {
			if r.Origin != "" {
				b.M.Endpoints = append(b.M.Endpoints, r.Origin)
			}
		}
	} else {
		u, _ := url.Parse(d.Endpoint) // checkCanonical parsed it
		b.M.Title += " (" + u.Host + ")"
		b.M.Endpoints = []string{d.Endpoint}
	}
	for _, w := range skippedWarnings(d.Skipped) {
		b.Warn(w)
	}
	for _, op := range d.Operations {
		addOp(b, op)
	}
	return b.Finish(), nil
}

// checkCanonical re-checks what Build takes from the document: the endpoint
// and every survey origin in canonical form. sanitize enforces both
// already; this keeps Build safe if that ever changes.
func checkCanonical(d Shapes) error {
	if d.Endpoint != "" {
		if ep, err := parseEndpoint(d.Endpoint); err != nil || ep.display != d.Endpoint {
			return ingest.MarkInvalid(errNotCanonical)
		}
	}
	for _, r := range d.Survey {
		if r.Origin != "" && !canonicalOrigin(r.Origin) {
			return ingest.MarkInvalid(errNotCanonical)
		}
	}
	return nil
}

// addOp adds one operation's tool: path params required strings, query
// params optional, the body as JSON or through FormBody.
func addOp(b *restutil.Builder, op Operation) {
	var tags []string
	segs := strings.Split(strings.TrimPrefix(op.Path, "/"), "/")
	for _, s := range segs {
		if s != "" && !strings.HasPrefix(s, "{") {
			tags = []string{s}
			break
		}
	}
	t := b.NewTool(op.Method, op.Path, "", "", tags, false)
	c := &restutil.Collector{}
	for _, s := range segs {
		if name, ok := strings.CutPrefix(s, "{"); ok {
			b.AddParam(t, c, strings.TrimSuffix(name, "}"), "path", true, "", json.RawMessage(`{"type":"string"}`))
		}
	}
	for _, q := range op.Query {
		b.AddParam(t, c, q.Name, "query", false, "", schema.MustJSON(q.Schema))
	}
	if body := op.Body; body != nil {
		raw := schema.MustJSON(body.Schema)
		if body.ContentType == "application/json" {
			t.HTTP.Body = &model.Body{ContentType: body.ContentType, Schema: raw}
		} else {
			t.HTTP.Body = restutil.FormBody(c, body.ContentType, raw, nil, false)
		}
	}
	c.Issue(model.IssueSchemaDegraded, degradedDetail)
	t.Issues = c.Issues()
	b.AddOp(t, "")
}

// skippedWarnings turns the skip counts into warnings: counts only, never a
// name, a path or a host.
func skippedWarnings(sk Skipped) []string {
	var w []string
	add := func(n int, format string) {
		if n > 0 {
			w = append(w, fmt.Sprintf(format, n))
		}
	}
	add(sk.TraceSeen, "%d TRACE requests skipped: TRACE echoes request credentials back") // rule 5
	add(sk.Method-sk.TraceSeen, "%d requests with a method plugit doesn't serve skipped")
	add(sk.OverLimit, "%d requests over a limit skipped (only the first "+fmt.Sprint(MaxEntries)+
		" entries are read; very long paths and huge header or form lists are skipped)")
	add(sk.Static+sk.Navigation+sk.Preflight+sk.Incomplete+sk.NonHTTP,
		"%d static, page, preflight, incomplete or non-HTTP requests skipped (not API calls)")
	add(sk.GraphQL, "%d GraphQL requests skipped: add the GraphQL API with plugit add URL --introspect")
	add(sk.BadURL, "%d requests with an unusable URL skipped")
	add(sk.OutsideEndpoint, "%d requests outside the endpoint skipped")
	add(sk.DroppedNames, "%d query, body or form names that look like values dropped")
	add(sk.BodyTooLarge, "%d request bodies too large to model")
	add(sk.BodyNotModelled, "%d request bodies plugit couldn't model (not JSON, form or multipart, or malformed)")
	add(sk.ShapeBudget, "%d requests kept only their method and path (the capture's shape budget ran out)")
	add(sk.Tampered, "%d items of the shapes document were invalid and dropped: re-run plugit sync")
	return w
}
