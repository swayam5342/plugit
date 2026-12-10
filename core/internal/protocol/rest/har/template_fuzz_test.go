package har

import (
	"errors"
	"regexp"
	"strings"
	"testing"
)

var fuzzParamName = regexp.MustCompile(`^\{([a-z][a-z0-9_]{0,63})\}$`)

// FuzzTemplateNoValueSegment: a segment that isn't a literal never reaches
// the output. Every output segment is the key's own literal (or empty
// segment) at that position, or a {name} built from the nearest earlier
// literal in the output; P1 patterns and the vary-merge can only turn
// literals into params.
func FuzzTemplateNoValueSegment(f *testing.F) {
	f.Add("/users/42", "/users/43", "/users/alice@x.com", "/teams/alpha/eyJhbGciOiJIUzI1NiJ9", "/users/{}")
	f.Add("/teams/alpha", "/teams/beta", "/teams/gamma", "/teams/ghp_A1b2C3d4E5f6G7h8I9j0", "/teams/{}")
	f.Add("/", "/a/x", "/a/y", "/a/z", "/{}/{}")
	f.Add("/%7Euser/x", "/alice%40x.com", "/{users_id}/1", "/2024-01-01", "")
	f.Add("/..", "/.", "//", "/a//b", "/users//{}")
	f.Add("/5f2b9c1e8a7d4e3f", "/123e4567-e89b-12d3-a456-426614174000", "/deadbeefcafe/x", "/a=b", "/{}")
	f.Add("/users/", "/api/users/42/", "/user_profile/1", "/_x/sk_"+"test_4eC39HqLyjWDarjtT1zdp7dc", "/user_profile/{}")
	f.Add("/a/b/c/d/e/f/g/h/i/j/k/l/m/n/o/p/q/r/s/t/u/v/w/x/y/z/a/b/c/d/e/f/g", "/x", "/y", "/z", "/{}")
	f.Fuzz(func(t *testing.T, a, b, c, d, pattern string) {
		var ks []pathKey
		tooLong := false
		for i, p := range []string{a, b, c, d} {
			k := pathKey{origin: "https://api.example.test:443", method: []string{"GET", "POST"}[i%2]}
			if p = strings.TrimPrefix(p, "/"); p != "" {
				k.segments = strings.Split(p, "/")
			}
			tooLong = tooLong || len(k.segments) > maxPathSegments
			ks = append(ks, k, pathKey{origin: k.origin, method: "GET", segments: k.segments})
		}
		out, err := template(LatestTemplating, ks, []string{pattern})
		if errors.Is(err, ErrParamPattern) {
			out, err = template(LatestTemplating, ks, nil)
		}
		if tooLong {
			if !errors.Is(err, ErrPathTooLong) {
				t.Fatalf("a key over %d segments gave err %v", maxPathSegments, err)
			}
			return
		}
		if err != nil {
			t.Fatalf("template: %v", err)
		}
		if len(out) != len(ks) {
			t.Fatalf("got %d templates for %d keys", len(out), len(ks))
		}
		for i, tpl := range out {
			k := ks[i]
			if len(k.segments) == 0 {
				if tpl != "/" {
					t.Fatalf("key with no segments gave %q", tpl)
				}
				continue
			}
			segs := strings.Split(strings.TrimPrefix(tpl, "/"), "/")
			if !strings.HasPrefix(tpl, "/") || len(segs) != len(k.segments) {
				t.Fatalf("template %q does not fit key %q", tpl, k.segments)
			}
			base := "id"
			for j, s := range segs {
				if m := fuzzParamName.FindStringSubmatch(s); m != nil {
					if !fuzzNameFrom(m[1], base) {
						t.Fatalf("param %q in %q is not built from %q", s, tpl, base)
					}
					if k.segments[j] == "" {
						t.Fatalf("empty segment %d of %q became %q", j, tpl, s)
					}
					continue
				}
				if s != k.segments[j] || (s != "" && !isLiteralSegment(s)) {
					t.Fatalf("output segment %d of %q is %q: not a param and not the key's literal %q", j, tpl, s, k.segments[j])
				}
				if s != "" {
					base = paramBase(s)
				}
			}
		}
		// The plan's property, stated directly: no non-literal input segment
		// is a segment of any output (a generated {name} and "" aside).
		for _, k := range ks {
			for _, s := range k.segments {
				if s == "" || isLiteralSegment(s) {
					continue
				}
				for _, tpl := range out {
					for _, o := range strings.Split(tpl, "/") {
						if o == s && !fuzzParamName.MatchString(o) {
							t.Fatalf("value segment %q appears in %q", s, tpl)
						}
					}
				}
			}
		}
	})
}

// fuzzNameFrom reports whether name is base, or base_<n> with n >= 2.
func fuzzNameFrom(name, base string) bool {
	if name == base {
		return true
	}
	n, ok := strings.CutPrefix(name, base+"_")
	if !ok || n == "" || n[0] == '0' || n == "1" {
		return false
	}
	for i := range len(n) {
		if n[i] < '0' || n[i] > '9' {
			return false
		}
	}
	return true
}
