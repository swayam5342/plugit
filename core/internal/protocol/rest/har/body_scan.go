package har

import (
	"bytes"
	"encoding/json"

	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
)

// jsonMarkers reads a JSON body's GraphQL and JSON-RPC markers without
// decoding the body. valid is json.Valid(b): encoding/json's own check, so a
// body nested deeper than the scanner allows is still read, and padding can't
// hide a marker. gql reports a GraphQL body: a top-level string query that
// starts like a document, or an extensions.persistedQuery that isn't null
// with a string operationName; a batch (array) is judged by its first
// element. rpc reports a top-level string jsonrpc or method on an object
// body. Only those keys are read; the query string is the one value decoded.
func jsonMarkers(b []byte) (valid, gql, rpc bool) {
	if !json.Valid(b) {
		return false, false, false
	}
	s := &scanner{b: b}
	switch i := s.ws(0); b[i] {
	case '{':
		gql, rpc = s.markers(i)
	case '[':
		_, _ = s.array(i, 0, func(n, v int) (int, error) {
			if n == 0 && s.b[v] == '{' {
				gql, _ = s.markers(v)
			}
			return s.skipValid(v), nil
		})
	}
	return true, gql, rpc
}

// markers reads the GraphQL and JSON-RPC keys of the object at b[i] in a
// valid document. A duplicate key's last value wins, as in encoding/json.
func (s *scanner) markers(i int) (gql, rpc bool) {
	var query string
	var isQuery, opName, persisted, jsonrpc, method bool
	_, _ = s.object(i, 1, func(k []byte, v int) (int, error) {
		e := s.skipValid(v)
		str := s.b[v] == '"'
		switch string(unescapeKey(k)) {
		case "query":
			// The whole string, decoded: escaped blanks or comments of any
			// length before the document can't push it out of view.
			isQuery, query = str, ""
			if str {
				_ = json.Unmarshal(s.b[v:e], &query)
			}
		case "operationName":
			opName = str
		case "extensions":
			persisted = false
			if s.b[v] == '{' {
				_, _ = s.object(v, 2, func(k []byte, v int) (int, error) {
					if string(unescapeKey(k)) == "persistedQuery" {
						persisted = s.b[v] != 'n' // null is the only value starting with 'n'
					}
					return s.skipValid(v), nil
				})
			}
		case "jsonrpc":
			jsonrpc = str
		case "method":
			method = str
		}
		return e, nil
	})
	return isQuery && graphQLDoc(query) || persisted && opName, jsonrpc || method
}

// skipValid returns the end of the value at or after b[i] in a document
// json.Valid accepted. It counts brackets instead of recursing, so any depth
// encoding/json allows is fine.
func (s *scanner) skipValid(i int) int {
	i = s.ws(i)
	if i >= len(s.b) {
		return i
	}
	switch s.b[i] {
	case '"':
		e, _ := s.str(i)
		return e
	case '{', '[':
	default: // a number or literal: up to the next delimiter
		for i < len(s.b) && !isDelim(s.b[i]) {
			i++
		}
		return i
	}
	depth := 0
	for i < len(s.b) {
		switch s.b[i] {
		case '"':
			i, _ = s.str(i)
			continue
		case '{', '[':
			depth++
		case '}', ']':
			if depth--; depth == 0 {
				return i + 1
			}
		}
		i++
	}
	return i
}

func isDelim(c byte) bool {
	return c == ',' || c == '}' || c == ']' || c == ' ' || c == '\t' || c == '\r' || c == '\n'
}

// unescapeKey returns a raw object key decoded, as encoding/json compares
// it; a key without a backslash is returned as is.
func unescapeKey(k []byte) []byte {
	if bytes.IndexByte(k, '\\') < 0 {
		return k
	}
	var out string
	if json.Unmarshal(append(append([]byte{'"'}, k...), '"'), &out) != nil {
		return k
	}
	return []byte(out)
}

// pruneJSON reads b, exactly one JSON value, as the reduced value that
// InferSchema and badKeys need, so inference never decodes a whole body:
// arrays keep only their first element, strings become "", numbers keep only
// whether they are integers, objects keep at most restutil.MaxInferProps+1
// distinct keys (more makes InferSchema leave them bare anyway), and nothing
// below maxDepth is read. Values die here.
func pruneJSON(b []byte) (any, bool) {
	s := &scanner{b: b}
	v, end, err := s.prune(0, 1)
	if err != nil || s.ws(end) != len(b) {
		return nil, false
	}
	return v, true
}

func (s *scanner) prune(i, depth int) (any, int, error) {
	i = s.ws(i)
	if depth > maxDepth {
		e, err := s.skip(i, depth)
		return nil, e, err
	}
	if i >= len(s.b) {
		return nil, i, s.fail(i, "unexpected end of input")
	}
	switch c := s.b[i]; c {
	case '{':
		m := map[string]any{}
		end, err := s.object(i, depth, func(k []byte, v int) (int, error) {
			name := unescapeKey(k)
			if _, seen := m[string(name)]; !seen && len(m) > restutil.MaxInferProps {
				return s.skip(v, depth+1)
			}
			x, e, err := s.prune(v, depth+1)
			m[string(name)] = x
			return e, err
		})
		return m, end, err
	case '[':
		var first []any
		end, err := s.array(i, depth, func(n, v int) (int, error) {
			if n > 0 {
				return s.skip(v, depth+1)
			}
			x, e, err := s.prune(v, depth+1)
			first = []any{x}
			return e, err
		})
		if first == nil {
			first = []any{}
		}
		return first, end, err
	case '"':
		e, err := s.str(i)
		return "", e, err
	case 't', 'f':
		e, err := s.skip(i, depth)
		return c == 't', e, err
	case 'n':
		e, err := s.skip(i, depth)
		return nil, e, err
	}
	e, err := s.num(i)
	if err != nil {
		return nil, e, err
	}
	if bytes.ContainsAny(s.b[i:e], ".eE") {
		return json.Number("0.0"), e, nil
	}
	return json.Number("0"), e, nil
}
