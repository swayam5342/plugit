package har

import (
	"bytes"
	"encoding/json"

	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
)

// jsonMarkers scans a JSON body without decoding it. valid is false unless b
// is exactly one JSON value (nested at most maxScanDepth). gql reports a
// GraphQL body: a top-level string query that starts like a document, or an
// extensions.persistedQuery that isn't null with a string operationName; a
// batch (array) is judged by its first element. rpc reports a top-level
// string jsonrpc or method on an object body. Only those keys are read.
func jsonMarkers(b []byte) (valid, gql, rpc bool) {
	s := &scanner{b: b}
	i := s.ws(0)
	if i >= len(b) {
		return false, false, false
	}
	if end, err := s.skip(i, 0); err != nil || s.ws(end) != len(b) {
		return false, false, false
	}
	switch b[i] {
	case '{':
		gql, rpc = s.markers(i)
	case '[':
		_, _ = s.array(i, 0, func(n, v int) (int, error) {
			if n == 0 && s.b[v] == '{' {
				gql, _ = s.markers(v)
			}
			return s.skip(v, 1)
		})
	}
	return true, gql, rpc
}

// markers reads the GraphQL and JSON-RPC keys of the valid object at b[i].
// A duplicate key's last value wins, as in encoding/json.
func (s *scanner) markers(i int) (gql, rpc bool) {
	var query string
	var isQuery, opName, persisted, jsonrpc, method bool
	_, _ = s.object(i, 1, func(k []byte, v int) (int, error) {
		e, err := s.skip(v, 2)
		str := s.b[v] == '"'
		switch string(unescapeKey(k)) {
		case "query":
			isQuery, query = str, ""
			if str {
				query = s.stringPrefix(v, e)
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
					return s.skip(v, 3)
				})
			}
		case "jsonrpc":
			jsonrpc = str
		case "method":
			method = str
		}
		return e, err
	})
	return isQuery && graphQLDoc(query) || persisted && opName, jsonrpc || method
}

// stringPrefix decodes the start of the valid JSON string at b[i:end]: its
// leading blanks and commas (raw or as \n \t \r escapes) are skipped, then
// at most maxMIMEBytes raw bytes are decoded, so graphQLDoc sees the same
// start as on the whole string.
func (s *scanner) stringPrefix(i, end int) string {
	raw := s.b[i+1 : end-1]
blanks:
	for len(raw) > 0 {
		switch {
		case raw[0] == ' ' || raw[0] == ',':
			raw = raw[1:]
		case len(raw) > 1 && raw[0] == '\\' && (raw[1] == 'n' || raw[1] == 't' || raw[1] == 'r'):
			raw = raw[2:]
		default:
			break blanks
		}
	}
	raw = raw[:min(len(raw), maxMIMEBytes)]
	// A cut escape is at most 6 bytes (\uXXXX): back off until it decodes.
	for cut := 0; cut <= 6 && cut <= len(raw); cut++ {
		var out string
		q := append(append([]byte{'"'}, raw[:len(raw)-cut]...), '"')
		if json.Unmarshal(q, &out) == nil {
			return out
		}
	}
	return ""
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
