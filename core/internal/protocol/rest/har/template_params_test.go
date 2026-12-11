package har

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// P1 param patterns, split from template_test.go by size.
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

	t.Run("a pattern's empty segment is structure", func(t *testing.T) {
		// "" in a pattern matches only "" in the same place, and its {}
		// never lands on "": DRF-style trailing slashes can take a pattern.
		ks := keys("GET", "/teams/alpha/", "/teams/alpha", "/teams//alpha", "//", "/teams/beta//x")
		got := mustTemplate(t, ks, []string{"/teams/{}/", "/{}/", "/teams/{}//{}"})
		want := []string{"/teams/{teams_id}/", "/teams/alpha", "/teams//alpha", "//", "/teams/{teams_id}//{teams_id_2}"}
		if !slices.Equal(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	for _, bad := range []string{
		"", "/", "users/{}", "/users", "/users/{name}", "//", "/users//",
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
