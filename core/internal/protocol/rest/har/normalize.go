package har

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/origin"
	"github.com/swayam5342/plugit/core/internal/schema"
)

const (
	// maxHeaders and maxFormFields cap a request's headers and
	// postData.params; a request over either is OverLimit and never decoded.
	maxHeaders    = 256
	maxFormFields = 1000
	// maxBodyNodes caps one body's inferred schema, in schema maps; a larger
	// one becomes a bare object (BodyTooLarge).
	maxBodyNodes = 1000
	// maxKeptNodes is the capture-wide budget of schema maps across every
	// kept query and body; past it, entries keep only method and path.
	maxKeptNodes = 100_000
	// maxSurveyOrigins caps the survey's origins map, including the "" key
	// that the rest are folded into.
	maxSurveyOrigins = 1000
	// maxAdviceHeaders caps the distinct header names held for the advice.
	maxAdviceHeaders = 1000
	// maxPathBytes caps a request's escaped path; a longer one is OverLimit.
	maxPathBytes = 2048
	// maxDecodedBodyBytes caps the JSON body bytes one capture hands to
	// inference; past it, a body is BodyTooLarge and its entry keeps no body.
	maxDecodedBodyBytes = 32 << 20
)

// entry is one kept request as a value-free shape.
type entry struct {
	pathKey                // segments are still absolute here; Task 5 makes them relative
	query   map[string]any // name -> types-only schema; repeated name -> array
	body    *bodyShape
}

// bodyShape is a request body's media type and types-only schema.
type bodyShape struct {
	ContentType string // application/json | restutil.CTForm | restutil.CTMultipart
	Schema      map[string]any
}

// Skipped counts what normalize (and later the scrub) dropped, by reason.
// Counts only: never a value. The json keys are the shapes document's.
type Skipped struct {
	Static          int `json:"static"`
	Navigation      int `json:"navigation"`
	Preflight       int `json:"preflight"`
	NonHTTP         int `json:"non_http"`
	Incomplete      int `json:"incomplete"`
	Method          int `json:"method"`
	TraceSeen       int `json:"trace_seen"`
	GraphQL         int `json:"graphql"`
	BadURL          int `json:"bad_url"`
	OverLimit       int `json:"over_limit"`
	BodyTooLarge    int `json:"body_too_large"`
	BodyNotModelled int `json:"body_not_modelled"`
	DroppedNames    int `json:"dropped_names"`
	Tampered        int `json:"tampered"`
	OutsideEndpoint int `json:"outside_endpoint"`
	ShapeBudget     int `json:"shape_budget"`
}

// methodOptions is the CORS preflight method; a constant keeps net/http
// out of this package.
const methodOptions = "OPTIONS"

var allowedMethods = map[string]bool{
	"GET": true, "HEAD": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "OPTIONS": true,
}

var staticResourceTypes = map[string]bool{
	"image": true, "stylesheet": true, "font": true, "script": true, "media": true,
	"manifest": true, "texttrack": true, "websocket": true, "ping": true,
}

var staticMIMEs = map[string]bool{
	"application/javascript": true, "text/javascript": true, "application/x-javascript": true,
	"application/font-woff": true, "application/font-woff2": true,
}

// normalize applies the skip rules to every entry in log order.
//
// With keep == nil it is a survey: it returns no entries, only the count of
// entries that survive the noise rules per origin (at most maxSurveyOrigins
// keys, the rest folded into ""), and no shape is inferred.
//
// Otherwise it is a scrub: an entry keep rejects counts in OutsideEndpoint
// and nothing more is done with it. MaxEntries, the shape budget and the
// advice (header-name, JSON-RPC and GraphQL hints) see only kept entries.
// The origins map is nil.
func normalize(data []byte, keep func(origin string, segments []string) bool) ([]entry, Skipped, []string, map[string]int, error) {
	n := &normalizer{headers: map[string]string{}, rpc: map[string]int{}, keep: keep}
	if keep == nil {
		n.origins = map[string]int{}
	}
	if _, err := walkEntries(data, func(req []byte, status int, mime, rtype string) error {
		n.add(req, status, mime, rtype)
		return nil
	}); err != nil {
		var syn *syntaxError
		if errors.As(err, &syn) {
			err = ingest.MarkInvalid(err)
		}
		return nil, Skipped{}, nil, nil, err
	}
	return n.out, n.sk, n.advice(), n.origins, nil
}

type normalizer struct {
	keep     func(string, []string) bool
	out      []entry
	sk       Skipped
	nodes    int               // schema maps kept so far, against maxKeptNodes
	decoded  int               // JSON body bytes inferred so far, against maxDecodedBodyBytes
	origins  map[string]int    // survey only
	headers  map[string]string // lower-case name -> display name, kept entries only
	rpc      map[string]int    // path key -> JSON-RPC bodies, kept entries only
	rpcOrder []string
}

// add runs one entry through the noise rules, then the survey or the scrub.
func (n *normalizer) add(req []byte, status int, mime, rtype string) {
	e, r, rawQuery, ok := n.noise(req, status, mime, rtype)
	if !ok {
		return
	}
	q, bad := parseQuery(rawQuery)
	if n.keep == nil {
		// A survey only scans for GraphQL: no body is decoded.
		if queryIsGraphQL(q) || graphQLPath(e.segments) || inspectBody(&r).gql {
			n.sk.GraphQL++
			return
		}
		o := e.origin
		if _, seen := n.origins[o]; !seen && len(n.origins) >= maxSurveyOrigins-1 {
			o = ""
		}
		n.origins[o]++
		return
	}
	bi := inspectBody(&r)
	if queryIsGraphQL(q) || graphQLPath(e.segments) || bi.gql {
		n.sk.GraphQL++
		return
	}
	if len(n.out) >= MaxEntries {
		n.sk.OverLimit++
		return
	}
	// Inference runs only while the shape budget has room.
	var c counts
	if n.nodes >= maxKeptNodes {
		n.sk.ShapeBudget++
	} else {
		e.query = queryShape(q, bad, &c)
		e.body = bodyShapeOf(bi, &c, &n.decoded)
		if k := queryNodes(e.query) + e.body.nodes(); n.nodes+k > maxKeptNodes {
			e.query, e.body = nil, nil
			n.sk.ShapeBudget++
		} else {
			n.nodes += k
		}
	}
	n.sk.DroppedNames += c.dropped
	n.sk.BodyTooLarge += c.tooLarge
	n.sk.BodyNotModelled += c.notModelled
	n.out = append(n.out, e)
	for _, h := range r.Headers.names {
		l := strings.ToLower(h.Name)
		if _, held := n.headers[l]; (held || len(n.headers) < maxAdviceHeaders) && suggestHeader(h.Name, l) {
			n.headers[l] = textproto.CanonicalMIMEHeaderKey(l)
		}
	}
	if bi.rpc {
		k := e.origin + " " + e.method + " /" + strings.Join(e.segments, "/")
		if n.rpc[k] == 0 {
			n.rpcOrder = append(n.rpcOrder, k)
		}
		n.rpc[k]++
	}
}

// noise applies the skip rules that need no shape, in table order. It
// returns the entry's path key, its decoded request and its raw query.
// In a scrub the endpoint filter runs as soon as the origin and path are
// known, so the per-host rules after it count only the endpoint's entries;
// the rules before it can't name a host and stay global.
func (n *normalizer) noise(req []byte, status int, mime, rtype string) (e entry, r harRequest, rawQuery string, ok bool) {
	if status <= 0 {
		n.sk.Incomplete++
		return e, r, "", false
	}
	if req == nil || json.Unmarshal(req, &r) != nil {
		n.sk.BadURL++
		return e, r, "", false
	}
	if r.Headers.over || r.PostData != nil && r.PostData.Params.over {
		n.sk.OverLimit++
		return e, r, "", false
	}
	u, err := url.Parse(r.URL)
	if err != nil {
		n.sk.BadURL++
		return e, r, "", false
	}
	if s := strings.ToLower(u.Scheme); s != "http" && s != "https" {
		n.sk.NonHTTP++
		return e, r, "", false
	}
	// A non-ASCII or %-escaped host (IDN, IPv6 zone) would put control or
	// bidi characters in a survey and a shapes document.
	if h := u.Hostname(); u.Opaque != "" || h == "" || strings.IndexFunc(h, func(c rune) bool {
		return c >= utf8.RuneSelf || c == '%'
	}) >= 0 {
		n.sk.BadURL++
		return e, r, "", false
	}
	ep := u.EscapedPath()
	p := strings.TrimPrefix(ep, "/")
	// The caps are on the absolute path, before the endpoint's base path is
	// known: conservative, since the relative path is never longer.
	if len(ep) > maxPathBytes || strings.Count(p, "/") >= maxPathSegments {
		n.sk.OverLimit++
		return e, r, "", false
	}
	e.pathKey = pathKey{origin: origin.Origin(u), method: r.Method}
	if p != "" {
		// A copy: the segments must not pin the whole URL string.
		e.segments = strings.Split(strings.Clone(p), "/")
	}
	if n.keep != nil && !n.keep(e.origin, e.segments) {
		n.sk.OutsideEndpoint++
		return e, r, "", false
	}
	// Exact match: HTTP methods are case-sensitive (RFC 9110 §9.1), and a
	// browser sends a non-standard spelling as written. Any spelling of
	// TRACE still gets the rule-5 warning.
	if !allowedMethods[r.Method] {
		n.sk.Method++
		if strings.EqualFold(r.Method, "TRACE") {
			n.sk.TraceSeen++
		}
		return e, r, "", false
	}
	if r.Method == methodOptions && slices.ContainsFunc(r.Headers.names, func(h harName) bool {
		return strings.EqualFold(h.Name, "Access-Control-Request-Method")
	}) {
		n.sk.Preflight++
		return e, r, "", false
	}
	mt := mediaType(mime)
	if rtype == "document" || mt == "text/html" {
		n.sk.Navigation++
		return e, r, "", false
	}
	if staticResourceTypes[rtype] || staticMIMEs[mt] || mt == "text/css" ||
		hasAnyPrefix(mt, "image/", "font/", "audio/", "video/") {
		n.sk.Static++
		return e, r, "", false
	}
	return e, r, u.RawQuery, true
}

// counts are one entry's contributions to Skipped, added only if it's kept.
type counts struct {
	dropped, tooLarge, notModelled int
}

func (n *normalizer) advice() []string {
	var adv []string
	if len(n.headers) > 0 {
		names := slices.Sorted(maps.Values(n.headers))
		if len(names) > 10 {
			names = names[:10]
		}
		adv = append(adv, "requests also sent these headers: "+strings.Join(names, ", ")+
			" — if the API needs one, add it as fixed: {name: …, in: header, value: literal:…}")
	}
	for _, k := range n.rpcOrder {
		if c := n.rpc[k]; c >= jsonRPCHint {
			adv = append(adv, fmt.Sprintf("%d requests to one path carry jsonrpc/method bodies (JSON-RPC): they become one tool whose method the model fills in", c))
		}
	}
	if n.sk.GraphQL > 0 {
		adv = append(adv, fmt.Sprintf("%d GraphQL requests skipped: add the GraphQL API itself with plugit add <url> --introspect", n.sk.GraphQL))
	}
	return adv
}

// standardHeaders are sent by every client and never worth pinning (D3).
var standardHeaders = map[string]bool{
	"user-agent": true, "referer": true, "origin": true, "host": true, "connection": true,
	"content-type": true, "content-length": true, "cache-control": true, "pragma": true, "dnt": true,
	"te": true, "upgrade-insecure-requests": true, "range": true, "priority": true, "x-requested-with": true,
}

// credentialWords mark a header that may carry a credential: it is never
// suggested, whatever its value.
var credentialWords = []string{
	"auth", "token", "key", "secret", "session", "cookie", "csrf", "xsrf", "signature", "password",
	"jwt", "bearer", "credential", "pass", "otp", "nonce", "hmac",
}

// suggestHeader reports whether a header name seen on a kept entry is worth
// suggesting as a fixed header (D3): a literal name that is neither standard
// nor a credential (rule 6, Set-Cookie, or a credential-like word).
func suggestHeader(name, lower string) bool {
	switch {
	case !isLiteralName(name), standardHeaders[lower], hasAnyPrefix(lower, "accept", "if-", "sec-"),
		schema.IsForbiddenHeader(lower), lower == "set-cookie":
		return false
	}
	for _, w := range credentialWords {
		if strings.Contains(lower, w) {
			return false
		}
	}
	return true
}

// mediaType is a Content-Type's media type, lower-case, without parameters.
func mediaType(ct string) string {
	mt, _, _ := strings.Cut(ct, ";")
	return strings.ToLower(strings.TrimSpace(mt))
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	return slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(s, p) })
}
