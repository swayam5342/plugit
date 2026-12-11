// Package origin holds the one T8 origin rule (SPEC §5.3): credentials are
// bound to the pinned endpoint's scheme, host and port. It is a pure leaf
// (no plugit imports, no I/O), so packages that may not import httpx, such
// as the HAR scrubber, apply the same rule.
package origin

import (
	"net"
	"net/url"
	"strings"
)

// Origin returns u's origin as scheme://host:port, lowercased, with the
// scheme's default port filled in. It returns "" when u is nil or has no host.
func Origin(u *url.URL) string {
	if u == nil || u.Hostname() == "" {
		return ""
	}
	scheme := strings.ToLower(u.Scheme)
	port := u.Port()
	if port == "" {
		switch scheme {
		case "http":
			port = "80"
		case "https":
			port = "443"
		}
	}
	return scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port)
}
