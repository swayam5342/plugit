package har

import (
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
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
		{"user_profile", false}, // '_' is not a literal byte (ghp_… tokens)
		{"{users_id}", false},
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
		{"page_size", false}, // only a leading '_' is allowed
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

	for _, bad := range []string{
		"", "/", "users/{}", "/users", "/users/{name}", "/users//{}", "/users/{}/",
		"/users/alice@x.com/{}", "/users/12345/{}", "/a{}/b", "/users/{}?x=1",
	} {
		t.Run("malformed "+bad, func(t *testing.T) {
			_, err := template(LatestTemplating, keys("GET", "/users/alice"), []string{bad})
			if !errors.Is(err, errParamPattern) {
				t.Fatalf("err = %v, want errParamPattern", err)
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

// TestTemplateHostileScale bounds the vary-merge on a capture at the HAR
// entry cap where every path differs.
func TestTemplateHostileScale(t *testing.T) {
	var ks []pathKey
	for i := range 5000 {
		var segs []string
		for j := range 12 {
			segs = append(segs, "s"+string(rune('a'+(i>>j)%26))+string(rune('a'+(i+j)%26)))
		}
		ks = append(ks, pathKey{origin: "https://api.example.test:443", method: "GET", segments: segs})
	}
	// Three very long paths: a pass is linear in segments, not quadratic.
	for _, w := range []string{"x", "y", "z"} {
		segs := slices.Repeat([]string{"seg"}, 20000)
		segs[10000] = w
		ks = append(ks, pathKey{origin: "https://api.example.test:443", method: "GET", segments: segs})
	}
	got := mustTemplate(t, ks, nil)
	for i, g := range got[:5000] {
		if strings.Count(g, "/") != 12 {
			t.Fatalf("got[%d] = %q", i, g)
		}
	}
	if long := got[5000]; !strings.Contains(long, "/seg/{seg_id}/seg/") {
		t.Errorf("the long paths did not merge at their varying segment")
	}
}
