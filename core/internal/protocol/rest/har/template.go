package har

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// pathKey is one observed request path, before templating.
type pathKey struct {
	origin string // origin.Origin form
	method string // upper-case
	// segments are the raw escaped segments, relative to the endpoint base
	// path; none for "/". An empty segment is an empty path segment (a
	// trailing slash, or "//"): templating keeps it as structure, and Task 4
	// decides whether to keep it at all.
	segments []string
}

const (
	// maxPathSegments caps a key's length, which bounds the vary-merge: at
	// most maxPathSegments passes can change anything (see varyMerge).
	maxPathSegments = 32
	// maxMergePasses is that bound plus the pass that confirms nothing
	// changed, plus one spare.
	maxMergePasses = maxPathSegments + 2
)

// param marks a segment that becomes a {name}. No literal can equal it: a
// literal never contains a brace.
const param = "{}"

// errMergeUnsettled means the vary-merge hit maxMergePasses. varyMerge's
// bound makes it unreachable; it is an error, never a silent stop.
var errMergeUnsettled = errors.New("har path templating did not settle")

// isLiteralSegment reports whether a path segment may be kept as written
// (D4). Anything else is a value and becomes a param.
func isLiteralSegment(seg string) bool { return literalRule(seg, 40) }

// isLiteralName is the D4 rule for query names, body keys and header names:
// it also allows one leading '_' and up to 64 bytes.
func isLiteralName(name string) bool {
	if rest, ok := strings.CutPrefix(name, "_"); ok {
		return literalRule(rest, 63)
	}
	return literalRule(name, 64)
}

// literalRule is true only when s is 1..maxLen bytes of [A-Za-z0-9._~-],
// plus '_' after the first byte, with at least one letter and at most 4
// digits; it isn't hex of 12 or more digits ('-' and '_' allowed between
// them, so a UUID counts); and it isn't 20 or more bytes mixing upper case,
// lower case and a digit.
func literalRule(s string, maxLen int) bool {
	if len(s) == 0 || len(s) > maxLen {
		return false
	}
	var letters, digits, hexDigits int
	var upper, lower bool
	allHex := true
	for i := range len(s) {
		switch c := s[i]; {
		case 'a' <= c && c <= 'z':
			letters++
			lower = true
			if c > 'f' {
				allHex = false
			}
			hexDigits++
		case 'A' <= c && c <= 'Z':
			letters++
			upper = true
			if c > 'F' {
				allHex = false
			}
			hexDigits++
		case '0' <= c && c <= '9':
			digits++
			hexDigits++
		case c == '-', c == '_' && i > 0:
		case c == '.' || c == '~':
			allHex = false
		default:
			return false
		}
	}
	switch {
	case letters == 0, digits > 4:
		return false
	case allHex && hexDigits >= 12:
		return false
	case len(s) >= 20 && upper && lower && digits > 0:
		return false
	}
	return true
}

// template returns one "/a/{a_id}" template per key, deterministic for any
// input order. params are P1 patterns ("/users/{}") applied before the
// vary-merge: a matching path gets {} at each pattern {} position. Patterns
// match segments relative to the endpoint base path, the same as pathKey.
// A key over maxPathSegments gives ErrPathTooLong.
func template(version int, keys []pathKey, params []string) ([]string, error) {
	if version != 1 {
		return nil, fmt.Errorf("templating version %d: %w", version, ErrTemplatingVersion)
	}
	patterns, err := parsePatterns(params)
	if err != nil {
		return nil, err
	}
	tpls := make([][]string, len(keys))
	for i, k := range keys {
		if len(k.segments) > maxPathSegments {
			return nil, fmt.Errorf("path %d has %d segments: %w", i+1, len(k.segments), ErrPathTooLong)
		}
		// 1. Value segments become {}; an empty segment stays as structure.
		t := make([]string, len(k.segments))
		for j, s := range k.segments {
			if s == "" || isLiteralSegment(s) {
				t[j] = s
			} else {
				t[j] = param
			}
		}
		// 2. P1 patterns, each matched against the step-1 template so their
		// order never matters.
		var hits []int
		for _, p := range patterns {
			if matches(p, t) {
				for j, ps := range p {
					if ps == param {
						hits = append(hits, j)
					}
				}
			}
		}
		for _, j := range hits {
			t[j] = param
		}
		tpls[i] = t
	}
	// 3–4. Vary-merge until nothing changes.
	if _, err := varyMerge(keys, tpls); err != nil {
		return nil, err
	}
	// 5. Name the params.
	out := make([]string, len(tpls))
	for i, t := range tpls {
		out[i] = render(t)
	}
	return out, nil
}

// maxParamPatterns caps the P1 patterns one capture is templated with.
const maxParamPatterns = 256

// parsePatterns checks each P1 pattern. A malformed one is an error, never
// skipped: it is the user's own choice, and dropping it silently would keep
// a literal they asked to hide. The error names the pattern by position
// only, so a value typed into the config isn't echoed.
func parsePatterns(params []string) ([][]string, error) {
	if len(params) > maxParamPatterns {
		return nil, fmt.Errorf("more than %d patterns: %w", maxParamPatterns, ErrParamPattern)
	}
	out := make([][]string, 0, len(params))
	for i, p := range params {
		rest, ok := strings.CutPrefix(p, "/")
		if !ok || rest == "" {
			return nil, fmt.Errorf("pattern %d: %w", i+1, ErrParamPattern)
		}
		segs := strings.Split(rest, "/")
		hasParam := false
		for j, s := range segs {
			switch {
			case s == param:
				hasParam = true
			case s == "": // structure (a trailing or doubled slash): matches only ""
			case !isLiteralSegment(s):
				return nil, fmt.Errorf("pattern %d, segment %d: %w", i+1, j+1, ErrParamPattern)
			}
		}
		if !hasParam {
			return nil, fmt.Errorf("pattern %d has no {}: %w", i+1, ErrParamPattern)
		}
		out = append(out, segs)
	}
	return out, nil
}

// matches reports whether pattern p fits template t: the same length, every
// pattern literal equal to t's segment there, and no pattern {} over an
// empty segment. A pattern literal never equals a param, so a pattern can't
// turn a value back into a literal.
func matches(p, t []string) bool {
	if len(p) != len(t) {
		return false
	}
	for j, ps := range p {
		if (ps == param && t[j] == "") || (ps != param && ps != t[j]) {
			return false
		}
	}
	return true
}

// Segment ids: every distinct segment is interned to an int once.
const (
	paramID = iota
	emptyID
)

// bucket is the templates of one group (origin, method, length) whose
// segments other than one position are equal: an interned prefix and
// suffix, so the position is implied by their lengths.
type bucket [2]int

// merger holds the vary-merge state. Counts are kept exact as templates
// change, so each pass gives the same result as counting from scratch,
// while costing only the templates that changed.
type merger struct {
	nodes    map[[3]int]int      // (kind, parent, segment) → prefix or suffix id
	ids      [][]int             // segment ids per template; paramID once merged
	group    []int               // group id per template
	pre, suf [][]int             // pre[i][j]: segments [0, j); suf[i][j]: [j, len)
	count    map[[3]int]int      // (bucket, literal) → templates with it there
	distinct map[bucket]int      // bucket → distinct literals at its position
	members  map[bucket][][2]int // bucket → (template, position); may be stale
}

// varyMerge turns varying literals into params until nothing changes, and
// returns how many passes changed something.
//
// Why it settles: a flip in a bucket whose key holds s params happens by
// pass s+1, because a template only joins such a bucket through a flip in
// a bucket whose key holds fewer (induction on s). A key holds at most
// maxPathSegments-1 params, so at most maxPathSegments passes change
// anything. chainKeys in the tests reaches that bound.
func varyMerge(keys []pathKey, tpls [][]string) (int, error) {
	m := &merger{
		nodes: map[[3]int]int{}, ids: make([][]int, len(tpls)), group: make([]int, len(tpls)),
		pre: make([][]int, len(tpls)), suf: make([][]int, len(tpls)),
		count: map[[3]int]int{}, distinct: map[bucket]int{}, members: map[bucket][][2]int{},
	}
	segIDs := map[string]int{param: paramID, "": emptyID}
	groupIDs := map[string]int{}
	touched := map[bucket]bool{}
	for i, t := range tpls {
		g := keys[i].origin + "\x00" + keys[i].method + "\x00" + strconv.Itoa(len(t))
		gid, ok := groupIDs[g]
		if !ok {
			gid = len(groupIDs)
			groupIDs[g] = gid
		}
		m.group[i] = gid
		row := make([]int, len(t))
		for j, s := range t {
			id, ok := segIDs[s]
			if !ok {
				id = len(segIDs)
				segIDs[s] = id
			}
			row[j] = id
		}
		m.ids[i] = row
		m.add(i, touched)
	}
	for pass := range maxMergePasses {
		// One pass flips every position at once, from one snapshot, so input
		// order can't matter. Only a bucket that gained a template in the
		// last pass can newly reach the threshold.
		flips := map[int][]int{}
		for b := range touched {
			if m.distinct[b] < varyThreshold {
				continue
			}
			for _, mem := range m.members[b] {
				if i, j := mem[0], mem[1]; m.literalAt(i, j) && m.bucketAt(i, j) == b {
					flips[i] = append(flips[i], j)
				}
			}
		}
		if len(flips) == 0 {
			for i, row := range m.ids {
				for j, id := range row {
					if id == paramID {
						tpls[i][j] = param
					}
				}
			}
			return pass, nil
		}
		touched = map[bucket]bool{}
		for i, js := range flips {
			m.remove(i)
			for _, j := range js {
				m.ids[i][j] = paramID
			}
			m.add(i, touched)
		}
	}
	return 0, errMergeUnsettled
}

func (m *merger) node(kind, parent, seg int) int {
	n := [3]int{kind, parent, seg}
	id, ok := m.nodes[n]
	if !ok {
		id = len(m.nodes)
		m.nodes[n] = id
	}
	return id
}

// literalAt reports whether template i has a literal (not a param, not an
// empty segment) at position j. Empty segments never count.
func (m *merger) literalAt(i, j int) bool { return m.ids[i][j] != paramID && m.ids[i][j] != emptyID }

func (m *merger) bucketAt(i, j int) bucket { return bucket{m.pre[i][j], m.suf[i][j+1]} }

// add indexes template i's current segments and counts its literals,
// marking each bucket it lands in as touched.
func (m *merger) add(i int, touched map[bucket]bool) {
	row := m.ids[i]
	p, s := make([]int, len(row)+1), make([]int, len(row)+1)
	p[0] = m.node(0, -1, m.group[i])
	s[len(row)] = p[0]
	for j, id := range row {
		p[j+1] = m.node(1, p[j], id)
	}
	for j := len(row) - 1; j >= 0; j-- {
		s[j] = m.node(2, s[j+1], row[j])
	}
	m.pre[i], m.suf[i] = p, s
	for j, id := range row {
		if !m.literalAt(i, j) {
			continue
		}
		b := m.bucketAt(i, j)
		k := [3]int{b[0], b[1], id}
		if m.count[k] == 0 {
			m.distinct[b]++
		}
		m.count[k]++
		m.members[b] = append(m.members[b], [2]int{i, j})
		touched[b] = true
	}
}

// remove uncounts template i's literals before it changes. Its member
// entries go stale; flips check them against the current bucket.
func (m *merger) remove(i int) {
	for j, id := range m.ids[i] {
		if !m.literalAt(i, j) {
			continue
		}
		b := m.bucketAt(i, j)
		k := [3]int{b[0], b[1], id}
		if m.count[k]--; m.count[k] == 0 {
			delete(m.count, k)
			m.distinct[b]--
		}
	}
}

// render writes a template, naming each {} after the nearest literal before
// it ("users" → {users_id}), or "id" when none comes before it. A repeat
// name gets _2, _3, …. Names come only from literals, never from a value or
// an empty segment.
func render(t []string) string {
	if len(t) == 0 {
		return "/"
	}
	var b strings.Builder
	used := map[string]bool{}
	base := "id"
	for _, seg := range t {
		b.WriteByte('/')
		switch seg {
		case "":
			continue
		case param:
		default:
			base = paramBase(seg)
			b.WriteString(seg)
			continue
		}
		name := base
		for n := 2; used[name]; n++ {
			name = base + "_" + strconv.Itoa(n)
		}
		used[name] = true
		b.WriteString("{" + name + "}")
	}
	return b.String()
}

// paramBase turns a literal into "<literal>_id": lower case, other bytes
// mapped to '_', and leading non-letters dropped so the name starts with
// [a-z] (a literal always has a letter).
func paramBase(lit string) string {
	s := []byte(strings.ToLower(lit))
	for i, c := range s {
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') {
			s[i] = '_'
		}
	}
	return strings.TrimLeftFunc(string(s), func(r rune) bool { return r < 'a' || r > 'z' }) + "_id"
}
