package core

import (
	"cmp"
	"net/url"

	"github.com/swayam5342/plugit/core/internal/formats"
	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/jsonpick"
	"github.com/swayam5342/plugit/core/internal/naming"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/internal/schema"
	"github.com/swayam5342/plugit/core/model"
)

// The checks an app runs on its own settings before it hands them to
// Select or NewServer, so it can name the bad field. Each is the check
// those functions apply.

// MaxNameLen is the longest tool name: Select refuses a longer final name.
const MaxNameLen = naming.MaxNameLen

// MaxDescription is the longest tool description, in runes: Select cuts an
// Override's Description to it.
const MaxDescription = naming.DefaultMaxDescription

// ModeLists reports whether a server in mode lists a tool of safety s: the
// mode allows it or asks to confirm it ("" is read-only). An Override's
// Policy "deny" hides a tool in any mode.
func ModeLists(s model.Safety, mode string) bool {
	return policy.Lists(s, policy.Mode(cmp.Or(mode, string(policy.ReadOnly))))
}

// CheckMode reports whether mode is a policy mode: "read-only",
// "confirm-writes" or "full". "" is refused (ServerConfig's zero Mode is a
// default, not a value). The error wraps ErrInvalidPolicy.
func CheckMode(mode string) error {
	_, err := policy.ParseMode(mode)
	return err
}

// CheckPolicy reports whether p is an Override.Policy: "", "allow",
// "confirm" or "deny". The error wraps ErrInvalidPolicy.
func CheckPolicy(p string) error {
	_, err := policy.ParseOverride(p)
	return err
}

// CheckRate reports whether rate is a rate limit: "N/sec", "N/min" or
// "N/hour" with N > 0. The message doesn't echo rate.
func CheckRate(rate string) error {
	_, err := policy.ParseRate(rate)
	return err
}

// ValidateResponseFields reports whether fields is an Override's
// ResponseFields list: dotted paths, [*] for every list item, at most a
// fixed number of them. nil is valid (no filter).
func ValidateResponseFields(fields []string) error {
	_, err := jsonpick.Parse(fields)
	return err
}

// ValidToolName reports whether name may be an Override's Name: 1 to
// MaxNameLen letters, digits, '_' or '-'.
func ValidToolName(name string) bool { return naming.ValidToolName(name) }

// CleanText makes untrusted text (a spec's names and descriptions, a bad
// config value) safe to show on one line: Markdown links become their text,
// HTML tags and comments go, control, invisible and bidi characters are
// removed, whitespace runs become one space, and it is cut to maxRunes runes
// with "…" (1024 when maxRunes <= 0).
func CleanText(s string, maxRunes int) string { return naming.CleanText(s, maxRunes) }

// IsForbiddenHeader reports whether name is a header plugit sets itself and
// never takes as a fixed param or a tool argument: auth, cookies,
// hop-by-hop, Host, Proxy-* and X-Forwarded-*.
func IsForbiddenHeader(name string) bool { return schema.IsForbiddenHeader(name) }

// CheckProtocol reports whether this build serves protocol p ("" is REST,
// as in a manifest from before the field). Otherwise the error wraps
// ErrProtocolUnsupported: check it before resolving any secret for p.
func CheckProtocol(p model.Protocol) error {
	_, err := resolveProto(p, nil, &url.URL{}, "")
	return err
}

// FormatNames lists the LoadOptions.Format values for protocol p, in
// detection order (none for a protocol this build can't load).
func FormatNames(p model.Protocol) []string { return formats.NamesFor(p) }

// CacheKey identifies what o parses to: two LoadOptions with the same key
// load the same input to the same manifest, so a manifest can be cached by
// the input's hash and this key. Trusted and Runner don't count.
func (o LoadOptions) CacheKey() (string, error) { return o.request().SHA256() }

// request is o's parse request.
func (o LoadOptions) request() ingest.Request {
	return ingest.Request{Format: o.Format, Options: ingest.Options{
		Prefix: o.Prefix, AllowUnsafePaths: o.AllowUnsafePaths,
		SelectionDepth: o.SelectionDepth, MaxFields: o.MaxFields, ResponseFields: o.ResponseFields,
		Endpoint: o.Endpoint,
	}}
}
