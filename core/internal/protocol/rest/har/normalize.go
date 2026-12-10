package har

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strings"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/origin"
	"github.com/swayam5342/plugit/core/internal/schema"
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
// Counts only: never a value.
type Skipped struct {
	Static, Navigation, Preflight, NonHTTP, Incomplete, Method, TraceSeen, GraphQL,
	BadURL, OverLimit, BodyTooLarge, BodyNotModelled, DroppedNames, Tampered, OutsideEndpoint int
}

// harRequest is all normalize decodes of a request: header names (never
// values), and postData with its text bounded and its params' values
// skipped.
type harRequest struct {
	Method   string       `json:"method"`
	URL      string       `json:"url"`
	Headers  []harName    `json:"headers"`
	PostData *harPostData `json:"postData"`
}

type harName struct {
	Name string `json:"name"`
}

type harPostData struct {
	MimeType string      `json:"mimeType"`
	Text     boundedText `json:"text"`
	Params   []harParam  `json:"params"`
}

type harParam struct {
	Name     string   `json:"name"`
	FileName presence `json:"fileName"`
}

// boundedText is postData.text, decoded only when its raw JSON is within
// maxBodyInfer (plus the quotes); a longer one is never materialized.
type boundedText struct {
	text     string
	tooLarge bool
}

func (t *boundedText) UnmarshalJSON(raw []byte) error {
	if len(raw) > maxBodyInfer+2 {
		t.tooLarge = true
		return nil
	}
	return json.Unmarshal(raw, &t.text)
}

// presence records that a field is set (not null) without keeping its value.
type presence bool

func (p *presence) UnmarshalJSON(raw []byte) error {
	*p = string(raw) != "null"
	return nil
}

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

// normalize returns value-free entries in log order, skip counts and advice
// (header-name, JSON-RPC and GraphQL hints).
func normalize(data []byte) ([]entry, Skipped, []string, error) {
	n := &normalizer{headers: map[string]string{}, rpc: map[string]int{}}
	if _, err := walkEntries(data, func(req []byte, status int, mime, rtype string) error {
		n.add(req, status, mime, rtype)
		return nil
	}); err != nil {
		var syn *syntaxError
		if errors.As(err, &syn) {
			err = ingest.MarkInvalid(err)
		}
		return nil, Skipped{}, nil, err
	}
	return n.out, n.sk, n.advice(), nil
}

type normalizer struct {
	out      []entry
	sk       Skipped
	headers  map[string]string // lower-case name -> display name, kept entries only
	rpc      map[string]int    // path key -> JSON-RPC bodies, kept entries only
	rpcOrder []string
}

// add applies the skip rules, in table order, to one entry.
func (n *normalizer) add(req []byte, status int, mime, rtype string) {
	if status <= 0 {
		n.sk.Incomplete++
		return
	}
	var r harRequest
	if req == nil || json.Unmarshal(req, &r) != nil {
		n.sk.BadURL++
		return
	}
	u, err := url.Parse(r.URL)
	if err != nil {
		n.sk.BadURL++
		return
	}
	if s := strings.ToLower(u.Scheme); s != "http" && s != "https" {
		n.sk.NonHTTP++
		return
	}
	if u.Opaque != "" || u.Hostname() == "" {
		n.sk.BadURL++
		return
	}
	p := strings.TrimPrefix(u.EscapedPath(), "/")
	if strings.Count(p, "/") >= maxPathSegments {
		n.sk.OverLimit++
		return
	}
	// Exact match: HTTP methods are case-sensitive (RFC 9110 §9.1), and a
	// browser sends a non-standard spelling as written.
	if !allowedMethods[r.Method] {
		n.sk.Method++
		if r.Method == http.MethodTrace {
			n.sk.TraceSeen++
		}
		return
	}
	if r.Method == http.MethodOptions && slices.ContainsFunc(r.Headers, func(h harName) bool {
		return strings.EqualFold(h.Name, "Access-Control-Request-Method")
	}) {
		n.sk.Preflight++
		return
	}
	mt := mediaType(mime)
	if rtype == "document" || mt == "text/html" {
		n.sk.Navigation++
		return
	}
	if staticResourceTypes[rtype] || staticMIMEs[mt] || mt == "text/css" ||
		hasAnyPrefix(mt, "image/", "font/", "audio/", "video/") {
		n.sk.Static++
		return
	}
	e := entry{pathKey: pathKey{origin: origin.Origin(u), method: r.Method}}
	if p != "" {
		e.segments = strings.Split(p, "/")
	}
	var c counts
	var gql bool
	e.query, gql = queryShape(u.RawQuery, &c)
	if !gql {
		var rpc bool
		e.body, rpc, gql = bodyOf(req, &r, &c)
		c.rpc = rpc
	}
	if gql {
		n.sk.GraphQL++
		return
	}
	if len(n.out) >= MaxEntries {
		n.sk.OverLimit++
		return
	}
	n.sk.DroppedNames += c.dropped
	n.sk.BodyTooLarge += c.tooLarge
	n.sk.BodyNotModelled += c.notModelled
	n.out = append(n.out, e)
	for _, h := range r.Headers {
		if l := strings.ToLower(h.Name); suggestHeader(h.Name, l) {
			n.headers[l] = textproto.CanonicalMIMEHeaderKey(l)
		}
	}
	if c.rpc {
		k := e.origin + " " + e.method + " /" + strings.Join(e.segments, "/")
		if n.rpc[k] == 0 {
			n.rpcOrder = append(n.rpcOrder, k)
		}
		n.rpc[k]++
	}
}

// counts are one entry's contributions to Skipped, added only if it's kept.
type counts struct {
	dropped, tooLarge, notModelled int
	rpc                            bool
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
var credentialWords = []string{"auth", "token", "key", "secret", "session", "cookie", "csrf", "xsrf", "signature", "password"}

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
