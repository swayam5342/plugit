package httpx

import (
	"net/url"

	"github.com/swayam5342/plugit/core/internal/origin"
)

// Origin returns u's origin as scheme://host:port, lowercased, with the
// scheme's default port filled in. It returns "" when u has no host. The rule
// itself lives in core/internal/origin.
func Origin(u *url.URL) string { return origin.Origin(u) }

// SameOrigin reports whether a and b have exactly the same scheme, host and
// port. Credentials are attached only when this holds against the pinned
// endpoint (SPEC §5.3, T8).
func SameOrigin(a, b *url.URL) bool {
	oa, ob := Origin(a), Origin(b)
	return oa != "" && oa == ob
}
