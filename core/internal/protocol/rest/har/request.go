package har

import (
	"bytes"
	"encoding/json"
)

// harRequest is all normalize decodes of a request. Header names are
// decoded, never a header value: the Content-Type value, the only one used,
// is read by the scanner and capped at maxMIMEBytes. postData.text is
// bounded and params' values are skipped. The headers and params arrays are
// counted by the scanner before any element is decoded, so an oversized one
// costs nothing (encoding/json matches keys case-insensitively, so the count
// lives in the types, not in a key lookup).
type harRequest struct {
	Method   string       `json:"method"`
	URL      string       `json:"url"`
	Headers  harHeaders   `json:"headers"`
	PostData *harPostData `json:"postData"`
}

type harName struct {
	Name string `json:"name"`
}

// harHeaders is request.headers: the names, and the Content-Type value.
type harHeaders struct {
	names       []harName
	contentType string // "" when missing, not a string or over maxMIMEBytes
	over        bool   // more than maxHeaders: nothing was decoded
}

func (h *harHeaders) UnmarshalJSON(raw []byte) error {
	*h = harHeaders{}
	s := &scanner{b: raw}
	if raw[0] != '[' {
		return json.Unmarshal(raw, &h.names) // null, or a type error
	}
	if h.over = s.count(0) > maxHeaders; h.over {
		return nil
	}
	h.contentType = s.contentType()
	return json.Unmarshal(raw, &h.names)
}

type harPostData struct {
	MimeType string      `json:"mimeType"`
	Text     boundedText `json:"text"`
	Params   harParams   `json:"params"`
}

type harParam struct {
	Name     string   `json:"name"`
	FileName presence `json:"fileName"`
}

// harParams is postData.params, decoded only up to maxFormFields elements.
type harParams struct {
	list []harParam
	over bool
}

func (p *harParams) UnmarshalJSON(raw []byte) error {
	*p = harParams{}
	if raw[0] == '[' {
		if p.over = (&scanner{b: raw}).count(0) > maxFormFields; p.over {
			return nil
		}
	}
	return json.Unmarshal(raw, &p.list)
}

// boundedText is postData.text, decoded only when its raw JSON is within
// maxBodyInfer (plus the quotes); a longer one is never materialized.
type boundedText struct {
	text     string
	tooLarge bool
}

func (t *boundedText) UnmarshalJSON(raw []byte) error {
	*t = boundedText{}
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

// count and contentType run on a sub-slice of the capture that the walker
// already validated, nesting included, so their scans cannot fail or recurse
// past maxScanDepth.

// count returns the number of elements of the valid array at b[i] == '['.
func (s *scanner) count(i int) int {
	n := 0
	_, _ = s.array(i, 0, func(_, v int) (int, error) {
		n++
		return s.skip(v, 1)
	})
	return n
}

// contentType scans the valid headers array at b[0] for the first object
// whose "name" is Content-Type (any case) and returns its "value", or "".
func (s *scanner) contentType() string {
	ct, found := "", false
	_, _ = s.array(0, 0, func(_, v int) (int, error) {
		e, err := s.skip(v, 1)
		if found || s.b[v] != '{' {
			return e, err
		}
		name, value := -1, -1
		_, _ = s.object(v, 1, func(k []byte, v int) (int, error) {
			// Keys match case-insensitively, as encoding/json matches them.
			switch {
			case bytes.EqualFold(k, []byte("name")):
				name = v
			case bytes.EqualFold(k, []byte("value")):
				value = v
			}
			return s.skip(v, 2)
		})
		if name >= 0 && value >= 0 {
			ne, _ := s.skip(name, 2)
			if bytes.EqualFold(s.b[name:ne], []byte(`"Content-Type"`)) {
				ve, _ := s.skip(value, 2)
				ct, found = s.shortString(value, ve), true
			}
		}
		return e, err
	})
	return ct
}
