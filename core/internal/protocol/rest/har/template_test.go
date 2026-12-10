package har

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// key builds a GET pathKey on one origin from "/a/b".
func key(method, path string) pathKey {
	k := pathKey{origin: "https://api.example.test:443", method: method}
	if p := strings.TrimPrefix(path, "/"); p != "" {
		k.segments = strings.Split(p, "/")
	}
	return k
}

func keys(method string, paths ...string) []pathKey {
	out := make([]pathKey, len(paths))
	for i, p := range paths {
		out[i] = key(method, p)
	}
	return out
}

func mustTemplate(t *testing.T, ks []pathKey, params []string) []string {
	t.Helper()
	got, err := template(LatestTemplating, ks, params)
	if err != nil {
		t.Fatalf("template: %v", err)
	}
	if len(got) != len(ks) {
		t.Fatalf("got %d templates for %d keys", len(got), len(ks))
	}
	return got
}

func TestLiteralSegmentTable(t *testing.T) {
	for _, tc := range []struct {
		seg  string
		want bool
	}{
		// Literals.
		{"users", true},
		{"v1", true},
		{"api", true},
		{"me", true},
		{"search.json", true},
		{"oauth2", true},
		{"Abc", true},
		{".well-known", true},
		{"a~b", true},
		{"x", true},
		// Values from the plan.
		{"12345", false},
		{"123e4567-e89b-12d3-a456-426614174000", false},
		{"5f2b9c1e8a7d4e3f", false},
		{"alice@x.com", false},
		{"alice%40x.com", false},
		{"eyJhbGciOiJIUzI1NiJ9", false},
		{"ghp_A1b2C3d4E5f6G7h8I9j0", false},
		{"2024-01-01", false},
		{"%7Euser", false},
		{strings.Repeat("w", 41), false},
		{"a=b", false},
		// More values: bad bytes, no letter.
		{"", false},
		{".", false},
		{"..", false},
		{"-", false},
		{"~", false},
		{"a+b", false},
		{"a:b", false},
		{"{users_id}", false},
		// '_' is allowed after the first byte, like '-'.
		{"user_profile", true},
		{"page_size", true},
		{"per_page", true},
		{"a_", true},
		{"_x", false},
		{"_", false},
		{"sk_" + "test_4eC39HqLyjWDarjtT1zdp7dc", false},
		{"dead_beef_cafe", false},
		{"dead_beef_caf", true},
		{"caf\xc3\xa9", false},
		{"a b", false},
		// Length boundary.
		{strings.Repeat("x", 40), true},
		{strings.Repeat("x", 41), false},
		// Digit boundary.
		{"v1234", true},
		{"v12345", false},
		{"a1b2c3d4", true},
		{"a1b2c3d4e5", false},
		// Hex boundary (dashes allowed inside, so a UUID with few digits is hex).
		{"deadbeefcaf", true},
		{"deadbeefcafe", false},
		{"DEADBEEFCAFE", false},
		{"dead-beef-caf", true},
		{"dead-beef-cafe", false},
		{"abcdefab-cdef-abcd-efab-cdefabcdefab", false},
		// Mixed-case-and-digit boundary.
		{"AbcdefghijklmnopqR1", true},
		{"AbcdefghijklmnopqrS1", false},
		{"AbcdefghijklmnopqrsT", true}, // no digit
		{"abcdefghijklmnopqrs1", true}, // no upper case
		{"ABCDEFGHIJKLMNOPQRS1", true}, // no lower case
	} {
		t.Run(tc.seg, func(t *testing.T) {
			if got := isLiteralSegment(tc.seg); got != tc.want {
				t.Errorf("isLiteralSegment(%q) = %v, want %v", tc.seg, got, tc.want)
			}
		})
	}
}

func TestLiteralNameTable(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"page", true},
		{"X-Api-Key", true},
		{"_csrf", true},
		{"q", true},
		{strings.Repeat("x", 64), true},
		{strings.Repeat("x", 65), false},
		{"_" + strings.Repeat("x", 63), true},
		{"_" + strings.Repeat("x", 64), false},
		{"", false},
		{"_", false},
		{"__x", false},
		{"page_size", true},
		{"per_page", true},
		{"_csrf_token", true},
		{"ghp_A1b2C3d4E5f6G7h8I9j0", false},
		{"sk_" + "test_4eC39HqLyjWDarjtT1zdp7dc", false},
		{"dead_beef_cafe", false},
		{"a=b", false},
		{"12345", false},
		{"deadbeefcafe", false},
		{"eyJhbGciOiJIUzI1NiJ9", false},
		{"alice@x.com", false},
		{"%7Euser", false},
		{"x12345", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isLiteralName(tc.name); got != tc.want {
				t.Errorf("isLiteralName(%q) = %v, want %v", tc.name, got, tc.want)
			}
		})
	}
}

func TestTemplateIDs(t *testing.T) {
	for _, tc := range []struct{ path, want string }{
		{"/", "/"},
		{"/users", "/users"},
		{"/users/42", "/users/{users_id}"},
		{"/users/42/orders/9", "/users/{users_id}/orders/{orders_id}"},
		{"/users/me", "/users/me"},
		{"/42", "/{id}"},
		{"/12345/67890/abcdef123456", "/{id}/{id_2}/{id_3}"},
		{"/users/42/9", "/users/{users_id}/{users_id_2}"},
		{"/search.json/42", "/search.json/{search_json_id}"},
		{"/.well-known/42", "/.well-known/{well_known_id}"},
		{"/2fa/42", "/2fa/{fa_id}"},
		{"/Users/42", "/Users/{users_id}"},
		{"/users/alice@x.com/eyJhbGciOiJIUzI1NiJ9", "/users/{users_id}/{users_id_2}"},
		{"/user_profile/42", "/user_profile/{user_profile_id}"},
		// An empty segment is structure: kept, never a param or a name base.
		{"/users/", "/users/"},
		{"/api/users/42/", "/api/users/{users_id}/"},
		{"/a//b", "/a//b"},
		{"/users//42", "/users//{users_id}"},
		{"//42", "//{id}"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			got := mustTemplate(t, keys("GET", tc.path), nil)
			if got[0] != tc.want {
				t.Errorf("template(%q) = %q, want %q", tc.path, got[0], tc.want)
			}
		})
	}
}

func TestTemplateVaryThreshold(t *testing.T) {
	t.Run("three vary", func(t *testing.T) {
		got := mustTemplate(t, keys("GET", "/teams/alpha", "/teams/beta", "/teams/gamma", "/teams/alpha"), nil)
		for i, g := range got {
			if g != "/teams/{teams_id}" {
				t.Errorf("got[%d] = %q, want /teams/{teams_id}", i, g)
			}
		}
	})
	t.Run("two stay literal", func(t *testing.T) {
		got := mustTemplate(t, keys("GET", "/teams/alpha", "/teams/beta", "/teams/alpha"), nil)
		want := []string{"/teams/alpha", "/teams/beta", "/teams/alpha"}
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	t.Run("the rest of the path must match", func(t *testing.T) {
		got := mustTemplate(t, keys("GET", "/teams/alpha/x", "/teams/beta/y", "/teams/gamma/z"), nil)
		want := []string{"/teams/alpha/x", "/teams/beta/y", "/teams/gamma/z"}
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	t.Run("an earlier param joins the bucket", func(t *testing.T) {
		got := mustTemplate(t, keys("GET", "/orgs/1/teams/alpha", "/orgs/2/teams/beta", "/orgs/3/teams/gamma"), nil)
		for i, g := range got {
			if g != "/orgs/{orgs_id}/teams/{teams_id}" {
				t.Errorf("got[%d] = %q", i, g)
			}
		}
	})
	t.Run("cascades until nothing changes", func(t *testing.T) {
		// Pass 1 merges position 1 (a/{}, b/{}, c/{}); only then does
		// position 0 have three distinct literals over {}, in pass 2.
		got := mustTemplate(t, keys("GET",
			"/a/x", "/a/y", "/a/z",
			"/b/p", "/b/q", "/b/r",
			"/c/m", "/c/n", "/c/o"), nil)
		for i, g := range got {
			if g != "/{id}/{id_2}" {
				t.Errorf("got[%d] = %q, want /{id}/{id_2}", i, g)
			}
		}
	})
	t.Run("origins are separate", func(t *testing.T) {
		ks := keys("GET", "/teams/alpha", "/teams/beta")
		other := key("GET", "/teams/gamma")
		other.origin = "https://other.example.test:443"
		got := mustTemplate(t, append(ks, other), nil)
		want := []string{"/teams/alpha", "/teams/beta", "/teams/gamma"}
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})
	t.Run("an empty segment never counts", func(t *testing.T) {
		got := mustTemplate(t, keys("GET", "/t//", "/t/a/", "/t/b/"), nil)
		want := []string{"/t//", "/t/a/", "/t/b/"}
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
		got = mustTemplate(t, keys("GET", "/t/a/", "/t/b/", "/t/c/"), nil)
		for i, g := range got {
			if g != "/t/{t_id}/" {
				t.Errorf("got[%d] = %q, want /t/{t_id}/", i, g)
			}
		}
	})
}

func TestTemplateMethodsSeparate(t *testing.T) {
	ks := append(keys("GET", "/teams/alpha", "/teams/beta"), keys("POST", "/teams/gamma")...)
	got := mustTemplate(t, ks, nil)
	want := []string{"/teams/alpha", "/teams/beta", "/teams/gamma"}
	if !slices.Equal(got, want) {
		t.Errorf("mixed methods merged: got %q, want %q", got, want)
	}

	ks = append(keys("GET", "/teams/alpha", "/teams/beta", "/teams/gamma"), keys("POST", "/teams/alpha")...)
	got = mustTemplate(t, ks, nil)
	want = []string{"/teams/{teams_id}", "/teams/{teams_id}", "/teams/{teams_id}", "/teams/alpha"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestTemplateUserParams(t *testing.T) {
	ks := keys("GET", "/users/alice", "/users/alice/posts", "/teams/alice", "/users")
	got := mustTemplate(t, ks, []string{"/users/{}", "/users/{}/posts"})
	want := []string{"/users/{users_id}", "/users/{users_id}/posts", "/teams/alice", "/users"}
	if !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	for _, g := range got[:2] {
		if strings.Contains(g, "alice") {
			t.Errorf("%q still contains the converted literal", g)
		}
	}

	t.Run("a pattern over a value keeps it a param", func(t *testing.T) {
		got := mustTemplate(t, keys("GET", "/users/42"), []string{"/{}/{}"})
		if got[0] != "/{id}/{id_2}" {
			t.Errorf("got %q, want /{id}/{id_2}", got[0])
		}
	})
	t.Run("a pattern literal never matches a value", func(t *testing.T) {
		got := mustTemplate(t, keys("GET", "/42/alice"), []string{"/users/{}"})
		if got[0] != "/{id}/alice" {
			t.Errorf("got %q, want /{id}/alice", got[0])
		}
	})
	t.Run("a pattern {} never matches an empty segment", func(t *testing.T) {
		got := mustTemplate(t, keys("GET", "/users/", "/users/alice/"), []string{"/users/{}", "/users/{}/{}"})
		want := []string{"/users/", "/users/alice/"}
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	for _, bad := range []string{
		"", "/", "users/{}", "/users", "/users/{name}", "/users//{}", "/users/{}/",
		"/users/alice@x.com/{}", "/users/12345/{}", "/a{}/b", "/users/{}?x=1",
	} {
		t.Run("malformed "+bad, func(t *testing.T) {
			_, err := template(LatestTemplating, keys("GET", "/users/alice"), []string{bad})
			if !errors.Is(err, ErrParamPattern) {
				t.Fatalf("err = %v, want ErrParamPattern", err)
			}
			if bad != "" && bad != "/" && strings.Contains(err.Error(), bad) {
				t.Errorf("error %q echoes the pattern", err)
			}
		})
	}
}

func TestTemplateDeterministic(t *testing.T) {
	ks := append(keys("GET",
		"/", "/users", "/users/42", "/users/43/orders/9",
		"/teams/alpha", "/teams/beta", "/teams/gamma", "/teams/delta/members",
		"/a/x", "/a/y", "/a/z", "/b/x", "/b/y", "/b/z", "/c/x", "/c/y", "/c/z",
		"/users/alice", "/users/bob/posts", "/files/eyJhbGciOiJIUzI1NiJ9/raw",
	), keys("POST", "/teams/alpha", "/teams/omega", "/users/alice")...)
	params := []string{"/users/{}/posts", "/users/{}"}
	want := map[string]string{}
	for i, g := range mustTemplate(t, ks, params) {
		want[ks[i].method+" /"+strings.Join(ks[i].segments, "/")] = g
	}
	r := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: a fixed-seed shuffle for a test, not a secret
	for range 50 {
		r.Shuffle(len(ks), func(i, j int) { ks[i], ks[j] = ks[j], ks[i] })
		slices.Reverse(params)
		for i, g := range mustTemplate(t, ks, params) {
			k := ks[i].method + " /" + strings.Join(ks[i].segments, "/")
			if want[k] != g {
				t.Fatalf("%s: got %q, want %q", k, g, want[k])
			}
		}
	}
}

func TestTemplateUnknownVersion(t *testing.T) {
	for _, v := range []int{0, -1, LatestTemplating + 1} {
		if _, err := template(v, keys("GET", "/users/42"), nil); !errors.Is(err, ErrTemplatingVersion) {
			t.Errorf("version %d: err = %v, want ErrTemplatingVersion", v, err)
		}
	}
}

func TestTemplatePathTooLong(t *testing.T) {
	ok := pathKey{origin: "https://api.example.test:443", method: "GET", segments: slices.Repeat([]string{"seg"}, maxPathSegments)}
	if _, err := template(LatestTemplating, []pathKey{ok}, nil); err != nil {
		t.Fatalf("%d segments: %v", maxPathSegments, err)
	}
	long := ok
	long.segments = append(slices.Repeat([]string{"alice@x.com"}, maxPathSegments), "seg")
	_, err := template(LatestTemplating, []pathKey{ok, long}, nil)
	if !errors.Is(err, ErrPathTooLong) {
		t.Fatalf("err = %v, want ErrPathTooLong", err)
	}
	if strings.Contains(err.Error(), "alice") {
		t.Errorf("error %q carries a value", err)
	}
}

// chainKeys is the adversarial cascade: 2L+1 keys of length L where pass k
// merges only position L-k, so the merge needs L changing passes.
//
//	base:    p^(L-1) x | y | z
//	level k: p^(L-1-k) q {}^k  and  p^(L-1-k) r {}^k  (k = 1..L-1)
//
// Pass 1 turns the base's last segment into {}; pass k+1 then sees p, q
// and r over the same rest at position L-1-k.
func chainKeys(l int) []pathKey {
	mk := func(segs ...string) pathKey {
		return pathKey{origin: "https://api.example.test:443", method: "GET", segments: segs}
	}
	p := slices.Repeat([]string{"p"}, l-1)
	ks := []pathKey{mk(append(slices.Clone(p), "x")...), mk(append(slices.Clone(p), "y")...), mk(append(slices.Clone(p), "z")...)}
	for k := 1; k < l; k++ {
		vals := slices.Repeat([]string{"12345"}, k)
		for _, w := range []string{"q", "r"} {
			segs := append(append(slices.Clone(p[:l-1-k]), w), vals...)
			ks = append(ks, mk(segs...))
		}
	}
	return ks
}

func TestTemplateChainSettles(t *testing.T) {
	for _, l := range []int{1, 2, 5, maxPathSegments} {
		t.Run(strconv.Itoa(l), func(t *testing.T) {
			ks := chainKeys(l)
			tpls := make([][]string, len(ks))
			for i, k := range ks {
				tpls[i] = make([]string, len(k.segments))
				for j, s := range k.segments {
					if isLiteralSegment(s) {
						tpls[i][j] = s
					} else {
						tpls[i][j] = param
					}
				}
			}
			passes, err := varyMerge(ks, tpls)
			if err != nil {
				t.Fatal(err)
			}
			if passes != l {
				t.Errorf("changing passes = %d, want %d", passes, l)
			}
			for i, tpl := range tpls {
				for j, s := range tpl {
					if s != param {
						t.Fatalf("key %d keeps literal %q at %d", i, s, j)
					}
				}
			}
			if _, err := template(LatestTemplating, ks, nil); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// TestTemplateHostileScale bounds the cost at the HAR entry cap: 5,000 keys
// of the maximum length, plus the longest cascade.
func TestTemplateHostileScale(t *testing.T) {
	var ks []pathKey
	for i := range 5000 {
		var segs []string
		for j := range maxPathSegments {
			segs = append(segs, "s"+string(rune('a'+(i>>(j%13))%26))+string(rune('a'+(i+j)%26)))
		}
		ks = append(ks, pathKey{origin: "https://api.example.test:443", method: "GET", segments: segs})
	}
	ks = append(ks, chainKeys(maxPathSegments)...)
	start := time.Now()
	got := mustTemplate(t, ks, nil)
	took := time.Since(start)
	t.Logf("%d keys took %v", len(ks), took)
	if took > 5*time.Second {
		t.Errorf("template took %v, want under 5s", took)
	}
	for i, g := range got[:5000] {
		if strings.Count(g, "/") != maxPathSegments {
			t.Fatalf("got[%d] = %q", i, g)
		}
	}
}

// naiveMerge is the version-1 vary-merge counted from scratch every pass,
// with joined-string buckets: the reference the incremental merger must
// match.
func naiveMerge(keys []pathKey, tpls [][]string) {
	for {
		distinct := map[string]map[string]bool{}
		bkey := func(i, j int) string {
			rest := slices.Clone(tpls[i])
			rest[j] = "\x00"
			return keys[i].origin + " " + keys[i].method + " " + strings.Join(rest, "/")
		}
		for i, t := range tpls {
			for j, s := range t {
				if s != param && s != "" {
					b := bkey(i, j)
					if distinct[b] == nil {
						distinct[b] = map[string]bool{}
					}
					distinct[b][s] = true
				}
			}
		}
		var flips [][2]int
		for i, t := range tpls {
			for j, s := range t {
				if s != param && s != "" && len(distinct[bkey(i, j)]) >= varyThreshold {
					flips = append(flips, [2]int{i, j})
				}
			}
		}
		if len(flips) == 0 {
			return
		}
		for _, f := range flips {
			tpls[f[0]][f[1]] = param
		}
	}
}

func TestVaryMergeMatchesNaive(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 4)) //nolint:gosec // G404: fixed-seed test input, not a secret
	alphabet := []string{"a", "b", "c", "d", "a", "b", "", param}
	check := func(t *testing.T, ks []pathKey) {
		t.Helper()
		build := func() [][]string {
			tpls := make([][]string, len(ks))
			for i, k := range ks {
				tpls[i] = slices.Clone(k.segments)
			}
			return tpls
		}
		got, want := build(), build()
		if _, err := varyMerge(ks, got); err != nil {
			t.Fatal(err)
		}
		naiveMerge(ks, want)
		for i := range got {
			if !slices.Equal(got[i], want[i]) {
				t.Fatalf("key %d %q: incremental %q, naive %q", i, ks[i].segments, got[i], want[i])
			}
		}
	}
	t.Run("chain", func(t *testing.T) { check(t, chainKeys(8)) })
	t.Run("a template that left a bucket isn't flipped with it", func(t *testing.T) {
		// Pass 1: /1/y/a leaves bucket {}/y/_ (its y merges with w1, w2) as
		// the z paths join it; pass 2 then merges c, d, e there, not a.
		ks := keys("GET", "/1/y/a", "/1/w1/a", "/1/w2/a")
		for i, c := range []string{"c", "c", "c", "d", "d", "d", "e", "e", "e"} {
			ks = append(ks, key("GET", "/z"+strconv.Itoa(i)+"/y/"+c))
		}
		check(t, ks)
		got := mustTemplate(t, ks, nil)
		if got[0] != "/{id}/{id_2}/a" || got[3] != "/{id}/y/{y_id}" {
			t.Errorf("got %q", got)
		}
	})
	for n := range 3000 {
		var ks []pathKey
		for range 1 + r.IntN(80) {
			segs := make([]string, 1+r.IntN(4))
			for j := range segs {
				segs[j] = alphabet[r.IntN(len(alphabet))]
			}
			ks = append(ks, pathKey{origin: "o", method: []string{"GET", "POST"}[r.IntN(2)], segments: segs})
		}
		t.Run(strconv.Itoa(n), func(t *testing.T) { check(t, ks) })
	}
}
