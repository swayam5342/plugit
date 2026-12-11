package har

import (
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

const (
	// maxScanDepth caps JSON nesting in the walker. It is above maxDepth
	// because Chrome's _initiator async stack chains nest deep; skipping is
	// recursion only, never heap.
	maxScanDepth = 512
	// maxMIMEBytes caps response.content.mimeType and _resourceType; a
	// longer string reads as "".
	maxMIMEBytes = 200
)

// syntaxError is a JSON syntax error in a capture. It names a byte offset,
// never the input.
type syntaxError struct {
	off int
	msg string
}

func (e *syntaxError) Error() string {
	return fmt.Sprintf("invalid HAR JSON at byte %d: %s", e.off, e.msg)
}

// walkEntries scans data without decoding responses: for each element of
// log.entries it yields the raw request object bytes (a sub-slice of data,
// not a copy; nil when the entry has no request object), response.status
// (0 when missing or not an integer) and response.content.mimeType, and
// _resourceType. Values it skips are scanned byte-wise, never allocated.
// The whole document is validated, and log.version checked, before the
// first callback. A duplicate key's last value wins, as in encoding/json.
func walkEntries(data []byte, fn func(req []byte, status int, respMIME, resourceType string) error) (version string, err error) {
	s := &scanner{b: ingest.TrimBOM(data)}
	i := s.ws(0)
	if i >= len(s.b) || s.b[i] != '{' {
		return "", ErrUnsupportedHAR
	}
	logAt := -1
	end, err := s.object(i, 0, func(k []byte, v int) (int, error) {
		if string(k) == "log" {
			logAt = v
		}
		return s.skip(v, 1)
	})
	if err != nil {
		return "", err
	}
	if s.ws(end) != len(s.b) {
		return "", s.fail(end, "data after the HAR object")
	}
	if logAt < 0 || s.b[logAt] != '{' {
		return "", ErrUnsupportedHAR
	}
	versionAt, entriesAt := -1, -1
	if _, err := s.object(logAt, 1, func(k []byte, v int) (int, error) {
		switch string(k) {
		case "version":
			versionAt = v
		case "entries":
			entriesAt = v
		}
		return s.skip(v, 2)
	}); err != nil {
		return "", err
	}
	version = "1.2"
	if versionAt >= 0 {
		switch raw, _ := s.skip(versionAt, 2); string(s.b[versionAt:raw]) {
		case `""`, `"1.2"`:
		case `"1.1"`:
			version = "1.1"
		default:
			return "", fmt.Errorf("log.version: %w", ErrUnsupportedHAR)
		}
	}
	if entriesAt < 0 || s.b[entriesAt] != '[' {
		return "", fmt.Errorf("log.entries: %w", ErrUnsupportedHAR)
	}
	_, err = s.array(entriesAt, 2, func(n, v int) (int, error) {
		if s.b[v] != '{' {
			return v, fmt.Errorf("log.entries[%d] is not an object: %w", n, ErrUnsupportedHAR)
		}
		return s.entry(v, fn)
	})
	return version, err
}

// entry reads one log.entries element at b[i] == '{' and calls fn.
func (s *scanner) entry(i int, fn func([]byte, int, string, string) error) (int, error) {
	var req []byte
	var status int
	var mime, rtype string
	end, err := s.object(i, 3, func(k []byte, v int) (int, error) {
		e, err := s.skip(v, 4)
		if err != nil {
			return e, err
		}
		switch string(k) {
		case "request":
			req = nil
			if s.b[v] == '{' {
				req = s.b[v:e]
			}
		case "response":
			status, mime = 0, ""
			if s.b[v] == '{' {
				status, mime = s.response(v)
			}
		case "_resourceType":
			rtype = s.shortString(v, e)
		}
		return e, nil
	})
	if err != nil {
		return end, err
	}
	return end, fn(req, status, mime, rtype)
}

// response reads status and content.mimeType from an already validated
// response object at b[i] == '{'.
func (s *scanner) response(i int) (status int, mime string) {
	_, _ = s.object(i, 4, func(k []byte, v int) (int, error) {
		e, err := s.skip(v, 5)
		switch string(k) {
		case "status":
			status = 0
			if e-v <= 9 {
				status, _ = strconv.Atoi(string(s.b[v:e]))
			}
		case "content":
			mime = ""
			if s.b[v] == '{' {
				_, _ = s.object(v, 5, func(k []byte, v int) (int, error) {
					e, err := s.skip(v, 6)
					if string(k) == "mimeType" {
						mime = s.shortString(v, e)
					}
					return e, err
				})
			}
		}
		return e, err
	})
	return status, mime
}

// shortString decodes the JSON string b[i:end], or returns "" when it isn't
// a string or is over maxMIMEBytes.
func (s *scanner) shortString(i, end int) string {
	if s.b[i] != '"' || end-i-2 > maxMIMEBytes {
		return ""
	}
	var out string
	if json.Unmarshal(s.b[i:end], &out) != nil {
		return ""
	}
	return out
}

// scanner is a JSON scanner over b that is string-, escape- and
// nesting-aware. Every method takes the offset where its token starts and
// returns the offset just past it; none allocates.
type scanner struct{ b []byte }

func (s *scanner) fail(i int, msg string) error { return &syntaxError{off: i, msg: msg} }

func (s *scanner) ws(i int) int {
	for i < len(s.b) && (s.b[i] == ' ' || s.b[i] == '\t' || s.b[i] == '\r' || s.b[i] == '\n') {
		i++
	}
	return i
}

// skip scans one value starting at or after i (leading blanks allowed).
func (s *scanner) skip(i, depth int) (int, error) {
	i = s.ws(i)
	if i >= len(s.b) {
		return i, s.fail(i, "unexpected end of input")
	}
	switch c := s.b[i]; {
	case c == '"':
		return s.str(i)
	case c == '{':
		return s.object(i, depth, nil)
	case c == '[':
		return s.array(i, depth, nil)
	case c == 't':
		return s.lit(i, "true")
	case c == 'f':
		return s.lit(i, "false")
	case c == 'n':
		return s.lit(i, "null")
	case c == '-' || '0' <= c && c <= '9':
		return s.num(i)
	}
	return i, s.fail(i, "unexpected byte")
}

// object scans the object at b[i] == '{'. fn, when set, is called with each
// raw key (no quotes, escapes left as written) and the offset of its value,
// and returns the offset past that value; nil skips every value.
func (s *scanner) object(i, depth int, fn func(key []byte, v int) (int, error)) (int, error) {
	if depth >= maxScanDepth {
		return i, s.fail(i, "nesting too deep")
	}
	i = s.ws(i + 1)
	if i < len(s.b) && s.b[i] == '}' {
		return i + 1, nil
	}
	for {
		ks := s.ws(i)
		if ks >= len(s.b) || s.b[ks] != '"' {
			return ks, s.fail(ks, "want an object key")
		}
		ke, err := s.str(ks)
		if err != nil {
			return ke, err
		}
		i = s.ws(ke)
		if i >= len(s.b) || s.b[i] != ':' {
			return i, s.fail(i, "want ':'")
		}
		i = s.ws(i + 1)
		if i >= len(s.b) {
			return i, s.fail(i, "unexpected end of input")
		}
		if fn != nil {
			i, err = fn(s.b[ks+1:ke-1], i)
		} else {
			i, err = s.skip(i, depth+1)
		}
		if err != nil {
			return i, err
		}
		if i = s.ws(i); i >= len(s.b) {
			return i, s.fail(i, "unexpected end of input")
		}
		switch s.b[i] {
		case ',':
			i++
		case '}':
			return i + 1, nil
		default:
			return i, s.fail(i, "want ',' or '}'")
		}
	}
}

// array scans the array at b[i] == '['; fn is as for object, with the
// element index.
func (s *scanner) array(i, depth int, fn func(n, v int) (int, error)) (int, error) {
	if depth >= maxScanDepth {
		return i, s.fail(i, "nesting too deep")
	}
	i = s.ws(i + 1)
	if i < len(s.b) && s.b[i] == ']' {
		return i + 1, nil
	}
	for n := 0; ; n++ {
		if i = s.ws(i); i >= len(s.b) {
			return i, s.fail(i, "unexpected end of input")
		}
		var err error
		if fn != nil {
			i, err = fn(n, i)
		} else {
			i, err = s.skip(i, depth+1)
		}
		if err != nil {
			return i, err
		}
		if i = s.ws(i); i >= len(s.b) {
			return i, s.fail(i, "unexpected end of input")
		}
		switch s.b[i] {
		case ',':
			i++
		case ']':
			return i + 1, nil
		default:
			return i, s.fail(i, "want ',' or ']'")
		}
	}
}

// str scans the string at b[i] == '"', checking every escape.
func (s *scanner) str(i int) (int, error) {
	for i++; i < len(s.b); i++ {
		switch c := s.b[i]; {
		case c == '"':
			return i + 1, nil
		case c < 0x20:
			return i, s.fail(i, "control character in string")
		case c == '\\':
			if i++; i >= len(s.b) {
				return i, s.fail(i, "unterminated string")
			}
			switch s.b[i] {
			case '"', '\\', '/', 'b', 'f', 'n', 'r', 't':
			case 'u':
				if i+5 > len(s.b) || !isHex4(s.b[i+1:i+5]) {
					return i, s.fail(i, "bad \\u escape")
				}
				i += 4
			default:
				return i, s.fail(i, "bad escape")
			}
		}
	}
	return i, s.fail(i, "unterminated string")
}

func isHex4(b []byte) bool {
	for _, c := range b {
		switch {
		case '0' <= c && c <= '9', 'a' <= c && c <= 'f', 'A' <= c && c <= 'F':
		default:
			return false
		}
	}
	return true
}

func (s *scanner) lit(i int, word string) (int, error) {
	if len(s.b)-i < len(word) || string(s.b[i:i+len(word)]) != word {
		return i, s.fail(i, "bad literal")
	}
	return i + len(word), nil
}

// num scans a number with the JSON grammar: -?(0|[1-9][0-9]*)(.[0-9]+)?([eE][+-]?[0-9]+)?
func (s *scanner) num(i int) (int, error) {
	start := i
	if s.b[i] == '-' {
		i++
	}
	switch {
	case i < len(s.b) && s.b[i] == '0':
		i++
	case i < len(s.b) && '1' <= s.b[i] && s.b[i] <= '9':
		i = s.digits(i)
	default:
		return i, s.fail(start, "bad number")
	}
	if i < len(s.b) && s.b[i] == '.' {
		if j := s.digits(i + 1); j > i+1 {
			i = j
		} else {
			return i, s.fail(start, "bad number")
		}
	}
	if i < len(s.b) && (s.b[i] == 'e' || s.b[i] == 'E') {
		i++
		if i < len(s.b) && (s.b[i] == '+' || s.b[i] == '-') {
			i++
		}
		j := s.digits(i)
		if j == i {
			return i, s.fail(start, "bad number")
		}
		i = j
	}
	return i, nil
}

func (s *scanner) digits(i int) int {
	for i < len(s.b) && '0' <= s.b[i] && s.b[i] <= '9' {
		i++
	}
	return i
}
