package httpx

import (
	"net/url"
	"testing"

	"github.com/swayam5342/plugit/core/internal/origin"
)

// TestOriginMatchesHTTPX pins that the T8 rule lives in one place:
// httpx.Origin is origin.Origin, and SameOrigin keeps its results.
func TestOriginMatchesHTTPX(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		same bool
	}{
		{"HTTPS://API.x:443/a", "https://api.x/b", true},
		{"http://x", "https://x", false},
		{"http://x:80", "http://x", true},
		{"https://[::1]:8443", "https://[::1]:8443/p", true},
		{"https://user:pass@api.x/", "https://api.x/", true},
		{"http://x:", "http://x", true},
		{"/no/host", "/no/host", false},
	} {
		t.Run(tc.a+" vs "+tc.b, func(t *testing.T) {
			a, _ := url.Parse(tc.a)
			b, _ := url.Parse(tc.b)
			for _, u := range []*url.URL{a, b} {
				if got, want := Origin(u), origin.Origin(u); got != want {
					t.Errorf("httpx.Origin(%s) = %q, origin.Origin = %q", u, got, want)
				}
			}
			if got := SameOrigin(a, b); got != tc.same {
				t.Errorf("SameOrigin = %v, want %v", got, tc.same)
			}
		})
	}
	if u, _ := url.Parse("https://[::1]:8443"); Origin(u) != "https://[::1]:8443" {
		t.Errorf("Origin(https://[::1]:8443) = %q, want itself", Origin(u))
	}
	if Origin(nil) != "" || origin.Origin(nil) != "" {
		t.Error("Origin(nil) must be empty")
	}
}
