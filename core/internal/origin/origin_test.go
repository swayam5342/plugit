package origin

import (
	"net/url"
	"testing"
)

func TestOrigin(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"HTTPS://API.x:443/a", "https://api.x:443"},
		{"https://api.x/b", "https://api.x:443"},
		{"http://x", "http://x:80"},
		{"http://x:80", "http://x:80"},
		{"https://x", "https://x:443"},
		{"https://[::1]:8443", "https://[::1]:8443"},
		{"https://user:pass@api.x/", "https://api.x:443"},
		{"ftp://x/", "ftp://x:"},
		{"/relative/path", ""},
		{"mailto:a@x.test", ""},
	} {
		t.Run(tc.in, func(t *testing.T) {
			u, err := url.Parse(tc.in)
			if err != nil {
				t.Fatal(err)
			}
			if got := Origin(u); got != tc.want {
				t.Errorf("Origin(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	if got := Origin(nil); got != "" {
		t.Errorf("Origin(nil) = %q, want empty", got)
	}
}
