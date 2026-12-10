package har

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"slices"
	"strings"

	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
)

// parseQuery parses a raw query string; bad reports a pair that didn't
// decode (ParseQuery keeps the ones that do).
func parseQuery(raw string) (q url.Values, bad bool) {
	if raw == "" {
		return nil, false
	}
	q, err := url.ParseQuery(raw)
	return q, err != nil
}

// queryIsGraphQL reports a GraphQL-over-GET request: a query document, or an
// Apollo persisted query.
// graphQLPath reports whether the last non-empty path segment is graphql,
// in any case or escaping: such an endpoint is GraphQL whatever its body.
func graphQLPath(segs []string) bool {
	for i := len(segs) - 1; i >= 0; i-- {
		if segs[i] != "" {
			s, _ := url.PathUnescape(segs[i])
			return strings.EqualFold(s, "graphql")
		}
	}
	return false
}

func queryIsGraphQL(q url.Values) bool {
	for _, v := range q["query"] {
		if graphQLDoc(v) {
			return true
		}
	}
	if q.Has("operationName") {
		for _, v := range q["extensions"] {
			if strings.Contains(v, "persistedQuery") {
				return true
			}
		}
	}
	return false
}

// queryShape turns a parsed query into name -> types-only schema. A name
// that isn't literal, or a pair that didn't decode, is dropped and counted;
// over restutil.MaxInferProps names drops them all. Names are copied, so the
// shape never pins the URL they came from.
func queryShape(q url.Values, bad bool, c *counts) (shape map[string]any) {
	if bad {
		c.dropped++
	}
	if len(q) > restutil.MaxInferProps {
		c.dropped += len(q)
		return nil
	}
	for name, vs := range q {
		if !isLiteralName(name) {
			c.dropped++
			continue
		}
		s := scalarSchema(vs[0])
		if len(vs) > 1 {
			for _, v := range vs[1:] {
				s = restutil.MergeSchema(s, scalarSchema(v))
			}
			s = map[string]any{"type": "array", "items": s}
		}
		if shape == nil {
			shape = map[string]any{}
		}
		shape[strings.Clone(name)] = s
	}
	return shape
}

// scalarSchema is the type of a query or form value: a JSON boolean or
// number gives boolean, integer or number, anything else string.
func scalarSchema(v string) map[string]any {
	switch {
	case v == "true" || v == "false":
		return map[string]any{"type": "boolean"}
	case v != "" && (v[0] == '-' || isDigit(v[0])) && isDigit(v[len(v)-1]) && json.Valid([]byte(v)):
		return restutil.InferSchema(json.Number(v), 1, nil)
	}
	return map[string]any{"type": "string"}
}

func isDigit(c byte) bool { return '0' <= c && c <= '9' }

// bodyInfo is what is known of a request body before any inference.
type bodyInfo struct {
	pd     *harPostData
	mt, ct string // media type; Content-Type (postData.mimeType, else the header)
	json   []byte // a JSON body's text, for the scanner; nil otherwise
	// valid, gql and rpc are jsonMarkers' verdict on json.
	valid, gql, rpc bool
}

// inspectBody reads a body's media type and, for JSON, scans it for the
// GraphQL and JSON-RPC markers. It never decodes the body.
func inspectBody(r *harRequest) bodyInfo {
	pd := r.PostData
	if pd == nil {
		return bodyInfo{}
	}
	bi := bodyInfo{pd: pd, ct: pd.MimeType}
	if bi.ct == "" {
		bi.ct = r.Headers.contentType
	}
	bi.mt = mediaType(bi.ct)
	switch {
	case strings.HasPrefix(bi.mt, "multipart/"):
		bi.gql = hasOperationsField(bi.ct, pd)
	case pd.Text.tooLarge || pd.Text.text == "":
	case isJSONType(bi.mt):
		bi.json = []byte(pd.Text.text)
		bi.valid, bi.gql, bi.rpc = jsonMarkers(bi.json)
	case bi.mt == restutil.CTForm:
		// A form post to a GraphQL server carries the same query field as GET.
		q, _ := url.ParseQuery(pd.Text.text)
		bi.gql = queryIsGraphQL(q)
	}
	return bi
}

// hasOperationsField reports whether a multipart body has both an
// operations and a map field, as a GraphQL multipart request does.
func hasOperationsField(ct string, pd *harPostData) bool {
	var ops, mp bool
	see := func(name string) bool {
		ops = ops || strings.EqualFold(name, "operations")
		mp = mp || strings.EqualFold(name, "map")
		return ops && mp
	}
	if slices.ContainsFunc(pd.Params.list, func(p harParam) bool { return see(p.Name) }) {
		return true
	}
	if pd.Text.tooLarge || pd.Text.text == "" {
		return false
	}
	_, params, err := mime.ParseMediaType(ct)
	if err != nil || params["boundary"] == "" {
		return false
	}
	mr := multipart.NewReader(strings.NewReader(pd.Text.text), params["boundary"])
	for {
		part, err := mr.NextPart()
		if err != nil {
			return false
		}
		if see(part.FormName()) {
			return true
		}
	}
}

func isJSONType(mt string) bool { return mt == "application/json" || strings.HasSuffix(mt, "+json") }

// bodyShapeOf infers the shape of an inspected body that isn't GraphQL.
// decoded is the capture's running total of JSON bytes inferred, against
// maxDecodedBodyBytes. Values die here: only the shape is returned.
func bodyShapeOf(bi bodyInfo, c *counts, decoded *int) *bodyShape {
	pd := bi.pd
	if pd == nil {
		return nil
	}
	hasText := pd.Text.tooLarge || pd.Text.text != ""
	switch {
	case isJSONType(bi.mt):
		switch {
		case !hasText:
			return nil
		case pd.Text.tooLarge, *decoded+len(bi.json) > maxDecodedBodyBytes:
			c.tooLarge++
			return nil
		case !bi.valid:
			c.notModelled++
			return nil
		}
		*decoded += len(bi.json)
		v, ok := pruneJSON(bi.json)
		if !ok {
			c.notModelled++
			return nil
		}
		c.dropped += badKeys(v, 1)
		s := restutil.InferSchema(v, 1, isLiteralName)
		if nodes(s, 1) > maxBodyNodes {
			c.tooLarge++
			s = map[string]any{"type": "object"}
		}
		return &bodyShape{"application/json", s}
	case bi.mt == restutil.CTForm || bi.mt == restutil.CTMultipart:
		return formShape(bi.mt, bi.ct, pd, c)
	case hasText || len(pd.Params.list) > 0:
		c.notModelled++
	}
	return nil
}

// formShape shapes a form body from postData.params, or else from its text.
// Every field is a string; a file field is format binary. A field name that
// isn't literal is counted and makes the whole body a bare object, as
// InferSchema does for JSON.
func formShape(mt, ct string, pd *harPostData, c *counts) *bodyShape {
	type field struct {
		name string
		file bool
	}
	var fields []field
	switch {
	case len(pd.Params.list) > 0:
		for _, p := range pd.Params.list {
			fields = append(fields, field{p.Name, bool(p.FileName)})
		}
	case pd.Text.tooLarge:
		c.tooLarge++
		return nil
	case pd.Text.text == "":
		return nil
	case mt == restutil.CTForm:
		q, err := url.ParseQuery(pd.Text.text)
		if err != nil {
			c.dropped++
		}
		for name := range q {
			fields = append(fields, field{name, false})
		}
	default:
		_, params, err := mime.ParseMediaType(ct)
		if err != nil || params["boundary"] == "" {
			c.notModelled++
			return nil
		}
		mr := multipart.NewReader(strings.NewReader(pd.Text.text), params["boundary"])
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				c.notModelled++
				return nil
			}
			if name := part.FormName(); name != "" {
				fields = append(fields, field{name, part.FileName() != ""})
			}
		}
	}
	props := map[string]any{}
	bare := false
	for _, f := range fields {
		switch {
		case !isLiteralName(f.name):
			c.dropped++
			bare = true
		case f.file:
			props[strings.Clone(f.name)] = map[string]any{"type": "string", "format": "binary"}
		case props[f.name] == nil:
			props[strings.Clone(f.name)] = map[string]any{"type": "string"}
		}
	}
	if !bare && len(props) == 0 {
		return nil
	}
	s := map[string]any{"type": "object"}
	if !bare && len(props) <= restutil.MaxInferProps {
		s["properties"] = props
	}
	return &bodyShape{mt, s}
}

// graphQLDoc reports whether q starts like a GraphQL document: after the
// ignored tokens, '{' then a name or a '...' spread, or an operation or
// fragment keyword followed by a non-name byte. JSON text ('{"a":1}') is not
// one.
func graphQLDoc(q string) bool {
	q = skipIgnored(q)
	if rest, ok := strings.CutPrefix(q, "{"); ok {
		rest = skipIgnored(rest)
		return rest != "" && (rest[0] == '.' || rest[0] == '_' || isNameByte(rest[0]) && !isDigit(rest[0]))
	}
	for _, kw := range []string{"query", "mutation", "subscription", "fragment"} {
		if rest, ok := strings.CutPrefix(q, kw); ok && (rest == "" || !isNameByte(rest[0])) {
			return true
		}
	}
	return false
}

// utf8BOM is a byte order mark, which GraphQL ignores like a blank.
const utf8BOM = "\xef\xbb\xbf"

// skipIgnored drops GraphQL's leading ignored tokens: blanks, line ends,
// commas, byte order marks and # comments.
func skipIgnored(q string) string {
	for {
		q = strings.TrimLeft(q, " \t\r\n,")
		switch {
		case strings.HasPrefix(q, utf8BOM):
			q = q[len(utf8BOM):]
		case strings.HasPrefix(q, "#"):
			i := strings.IndexAny(q, "\r\n")
			if i < 0 {
				return ""
			}
			q = q[i:]
		default:
			return q
		}
	}
}

func isNameByte(c byte) bool {
	return c == '_' || isDigit(c) || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// badKeys counts object keys in v that aren't literal names, visiting what
// InferSchema infers: to maxDepth, arrays by their first element, and never
// below an object InferSchema leaves bare (a rejected key or too many).
func badKeys(v any, depth int) int {
	if depth > maxDepth {
		return 0
	}
	n := 0
	switch x := v.(type) {
	case map[string]any:
		for k := range x {
			if !isLiteralName(k) {
				n++
			}
		}
		if n > 0 || len(x) > restutil.MaxInferProps {
			return n
		}
		for _, e := range x {
			n += badKeys(e, depth+1)
		}
	case []any:
		if len(x) > 0 {
			n = badKeys(x[0], depth+1)
		}
	}
	return n
}

// nodes counts the schema maps in s: s itself, its properties and items.
func nodes(s map[string]any, depth int) int {
	if s == nil || depth > maxDepth+1 {
		return 0
	}
	n := 1
	if p, ok := s["properties"].(map[string]any); ok {
		for _, v := range p {
			m, _ := v.(map[string]any)
			n += nodes(m, depth+1)
		}
	}
	if it, ok := s["items"].(map[string]any); ok {
		n += nodes(it, depth+1)
	}
	return n
}

// queryNodes counts the schema maps of a query shape.
func queryNodes(q map[string]any) int {
	n := 0
	for _, v := range q {
		m, _ := v.(map[string]any)
		n += nodes(m, 1)
	}
	return n
}

// nodes counts the schema maps of a body shape; 0 for none.
func (b *bodyShape) nodes() int {
	if b == nil {
		return 0
	}
	return nodes(b.Schema, 1)
}
