package har

import (
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/url"
	"strings"

	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
)

// queryShape turns a raw query string into name -> types-only schema. A
// name that isn't literal, or a pair that doesn't decode, is dropped and
// counted; over restutil.MaxInferProps names drops them all. gql reports a
// GraphQL-over-GET request (a query document, or an Apollo persisted
// query). With infer false it only reports gql.
func queryShape(raw string, c *counts, infer bool) (shape map[string]any, gql bool) {
	if raw == "" {
		return nil, false
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		c.dropped++ // ParseQuery keeps the pairs that decode
	}
	for _, v := range q["query"] {
		if graphQLDoc(v) {
			return nil, true
		}
	}
	if q.Has("operationName") {
		for _, v := range q["extensions"] {
			if strings.Contains(v, "persistedQuery") {
				return nil, true
			}
		}
	}
	if !infer {
		return nil, false
	}
	if len(q) > restutil.MaxInferProps {
		c.dropped += len(q)
		return nil, false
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
		shape[name] = s
	}
	return shape, false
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

// bodyOf shapes a request body. rpc reports a JSON-RPC body (a top-level
// string jsonrpc or method), gql a GraphQL one. With infer false it only
// reports gql. Values die here: only the shape is returned. The Content-Type
// header is the fallback when postData has no mimeType.
func bodyOf(r *harRequest, c *counts, infer bool) (b *bodyShape, rpc, gql bool) {
	pd := r.PostData
	if pd == nil {
		return nil, false, false
	}
	ct := pd.MimeType
	if ct == "" {
		ct = r.Headers.contentType
	}
	hasText := pd.Text.tooLarge || pd.Text.text != ""
	switch mt := mediaType(ct); {
	case mt == "application/json" || strings.HasSuffix(mt, "+json"):
		switch {
		case !hasText:
			return nil, false, false
		case pd.Text.tooLarge:
			c.tooLarge++
			return nil, false, false
		}
		v, ok := decodeJSON(pd.Text.text)
		if !ok {
			c.notModelled++
			return nil, false, false
		}
		if isGraphQL(v) {
			return nil, false, true
		}
		if !infer {
			return nil, false, false
		}
		c.dropped += badKeys(v, 1)
		s := restutil.InferSchema(v, 1, isLiteralName)
		if nodes(s, 1) > maxBodyNodes {
			c.tooLarge++
			s = map[string]any{"type": "object"}
		}
		return &bodyShape{"application/json", s}, isJSONRPC(v), false
	case !infer:
	case mt == restutil.CTForm || mt == restutil.CTMultipart:
		return formShape(mt, ct, pd, c), false, false
	case hasText || len(pd.Params.list) > 0:
		c.notModelled++
	}
	return nil, false, false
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
			props[f.name] = map[string]any{"type": "string", "format": "binary"}
		case props[f.name] == nil:
			props[f.name] = map[string]any{"type": "string"}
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

// decodeJSON decodes exactly one JSON value, numbers as json.Number.
func decodeJSON(text string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

// isGraphQL reports a GraphQL-over-HTTP body: a query document, or an
// Apollo persisted query with an operationName. A batch is judged by its
// first element.
func isGraphQL(v any) bool {
	if a, ok := v.([]any); ok && len(a) > 0 {
		v = a[0]
	}
	m, ok := v.(map[string]any)
	if !ok {
		return false
	}
	if q, ok := m["query"].(string); ok && graphQLDoc(q) {
		return true
	}
	ext, _ := m["extensions"].(map[string]any)
	_, op := m["operationName"].(string)
	return ext["persistedQuery"] != nil && op
}

// graphQLDoc reports whether q starts like a GraphQL document: '{' then
// (after blanks) a name or a '...' spread, or an operation or fragment
// keyword followed by a non-name byte. JSON text ('{"a":1}') is not one.
func graphQLDoc(q string) bool {
	q = strings.TrimLeft(q, " \t\r\n,")
	if rest, ok := strings.CutPrefix(q, "{"); ok {
		rest = strings.TrimLeft(rest, " \t\r\n,")
		return rest != "" && (rest[0] == '.' || rest[0] == '_' || isNameByte(rest[0]) && !isDigit(rest[0]))
	}
	for _, kw := range []string{"query", "mutation", "subscription", "fragment"} {
		if rest, ok := strings.CutPrefix(q, kw); ok && (rest == "" || !isNameByte(rest[0])) {
			return true
		}
	}
	return false
}

func isNameByte(c byte) bool {
	return c == '_' || isDigit(c) || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// isJSONRPC reports a body with a top-level string jsonrpc or method (P5).
func isJSONRPC(v any) bool {
	m, _ := v.(map[string]any)
	_, rpc := m["jsonrpc"].(string)
	_, method := m["method"].(string)
	return rpc || method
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
