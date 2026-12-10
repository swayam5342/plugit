package har

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// pathKey is one observed request path, before templating.
type pathKey struct {
	origin   string   // origin.Origin form
	method   string   // upper-case
	segments []string // raw escaped segments, relative to the endpoint base path; none for "/"
}

// errParamPattern means a P1 param pattern is not a "/"-rooted path of
// literal segments and {}, with at least one {}.
var errParamPattern = errors.New("har param pattern must be a /-rooted path of literal segments and {}, with at least one {}")

// param marks a segment that becomes a {name}. No literal can equal it: a
// literal never contains a brace.
const param = "{}"

// maxMergePasses bounds the vary-merge. Each pass that changes anything
// turns at least one literal into a param, so the loop ends anyway; real
// captures settle in a few passes. Stopping early still leaves no value in
// the output: values became params in step 1.
const maxMergePasses = 64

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

// literalRule is true only when s is 1..maxLen bytes of [A-Za-z0-9._~-] with
// at least one letter and at most 4 digits, isn't hex of 12 or more digits
// (dashes allowed, so a UUID counts), and isn't 20 or more bytes mixing
// upper case, lower case and a digit.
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
		case c == '-':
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
// vary-merge: a matching path gets {} at each pattern {} position.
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
		// 1. Value segments become {}.
		t := make([]string, len(k.segments))
		for j, s := range k.segments {
			if isLiteralSegment(s) {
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
	for range maxMergePasses {
		if !mergePass(keys, tpls) {
			break
		}
	}
	// 5. Name the params.
	out := make([]string, len(tpls))
	for i, t := range tpls {
		out[i] = render(t)
	}
	return out, nil
}

// parsePatterns checks each P1 pattern. A malformed one is an error, never
// skipped: it is the user's own choice, and dropping it silently would keep
// a literal they asked to hide. The error names the pattern by position
// only, so a value typed into the config isn't echoed.
func parsePatterns(params []string) ([][]string, error) {
	out := make([][]string, 0, len(params))
	for i, p := range params {
		rest, ok := strings.CutPrefix(p, "/")
		if !ok || rest == "" {
			return nil, fmt.Errorf("pattern %d: %w", i+1, errParamPattern)
		}
		segs := strings.Split(rest, "/")
		hasParam := false
		for j, s := range segs {
			switch {
			case s == param:
				hasParam = true
			case !isLiteralSegment(s):
				return nil, fmt.Errorf("pattern %d, segment %d: %w", i+1, j+1, errParamPattern)
			}
		}
		if !hasParam {
			return nil, fmt.Errorf("pattern %d has no {}: %w", i+1, errParamPattern)
		}
		out = append(out, segs)
	}
	return out, nil
}

// matches reports whether pattern p fits template t: the same length, and
// every pattern literal equal to t's segment there. A pattern literal never
// equals a param, so a pattern can't turn a value back into a literal.
func matches(p, t []string) bool {
	if len(p) != len(t) {
		return false
	}
	for j, ps := range p {
		if ps != param && ps != t[j] {
			return false
		}
	}
	return true
}

// node interns a path prefix (or suffix) as parent id + one more segment,
// so a bucket key is two ints instead of a joined string: a pass costs
// O(total segments), not O(segments²).
type node struct {
	parent int
	seg    string
}

type bucket struct{ pre, suf int }

// mergePass does one vary-merge pass over every position at once, from one
// snapshot (so input order can't matter). Templates are grouped by origin,
// method and length (the interned root); at each position, templates whose
// other segments are equal share a bucket, and a bucket with at least
// varyThreshold distinct literals there gets {} for all of them. It reports
// whether anything changed.
func mergePass(keys []pathKey, tpls [][]string) bool {
	ids := map[node]int{}
	intern := func(parent int, seg string) int {
		n := node{parent, seg}
		id, ok := ids[n]
		if !ok {
			id = len(ids) + 1
			ids[n] = id
		}
		return id
	}
	pre := make([][]int, len(tpls)) // pre[i][j]: segments [0, j)
	suf := make([][]int, len(tpls)) // suf[i][j]: segments [j, len)
	for i, t := range tpls {
		root := intern(0, keys[i].origin+"\x00"+keys[i].method+"\x00"+strconv.Itoa(len(t)))
		p, s := make([]int, len(t)+1), make([]int, len(t)+1)
		p[0], s[len(t)] = root, root
		for j := range t {
			p[j+1] = intern(-p[j], t[j]) // negative parent: prefix ids never meet suffix ids
		}
		for j := len(t) - 1; j >= 0; j-- {
			s[j] = intern(s[j+1], t[j])
		}
		pre[i], suf[i] = p, s
	}
	type lit struct {
		b   bucket
		seg string
	}
	seen := map[lit]bool{}
	distinct := map[bucket]int{}
	for i, t := range tpls {
		for j, seg := range t {
			if seg == param {
				continue
			}
			b := bucket{pre[i][j], suf[i][j+1]}
			if l := (lit{b, seg}); !seen[l] {
				seen[l] = true
				distinct[b]++
			}
		}
	}
	var flip [][2]int
	for i, t := range tpls {
		for j, seg := range t {
			if seg != param && distinct[bucket{pre[i][j], suf[i][j+1]}] >= varyThreshold {
				flip = append(flip, [2]int{i, j})
			}
		}
	}
	for _, f := range flip {
		tpls[f[0]][f[1]] = param
	}
	return len(flip) > 0
}

// render writes a template, naming each {} after the nearest literal before
// it ("users" → {users_id}), or "id" when none comes before it. A repeat
// name gets _2, _3, …. Names come only from literals, never from a value.
func render(t []string) string {
	if len(t) == 0 {
		return "/"
	}
	var b strings.Builder
	used := map[string]bool{}
	base := "id"
	for _, seg := range t {
		b.WriteByte('/')
		if seg != param {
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
