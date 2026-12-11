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

// Mode is a server's policy mode. "" is ModeReadOnly, everywhere.
type Mode string

// The policy modes.
const (
	ModeReadOnly      Mode = "read-only"      // lists and runs read-only tools only
	ModeConfirmWrites Mode = "confirm-writes" // asks before each write
	ModeFull          Mode = "full"           // runs every tool
)

// parse is m as the library's mode ("" is read-only).
func (m Mode) parse() (policy.Mode, error) { return policy.ParseMode(string(cmp.Or(m, ModeReadOnly))) }

// Policy is an Override's per-tool policy: "" (the mode decides),
// PolicyAllow, PolicyConfirm or PolicyDeny. It can tighten the server's
// mode, never lift it.
type Policy string

// The per-tool policies.
const (
	PolicyAllow   Policy = "allow"
	PolicyConfirm Policy = "confirm"
	PolicyDeny    Policy = "deny"
)

// Decision is what a server does with a call: Decide's answer.
type Decision string

// The decisions.
const (
	DecisionAllow   Decision = "allow"
	DecisionConfirm Decision = "confirm" // it asks first
	DecisionDeny    Decision = "deny"
)

// ModeLists reports whether a server in mode lists a tool of safety s: the
// mode allows it or asks to confirm it ("" is read-only). An Override's
// PolicyDeny hides a tool in any mode.
func ModeLists(s model.Safety, mode Mode) bool {
	return policy.Lists(s, policy.Mode(cmp.Or(mode, ModeReadOnly)))
}

// CheckMode reports whether mode is a policy mode: "" (the default,
// read-only), ModeReadOnly, ModeConfirmWrites or ModeFull. The error wraps
// ErrInvalidPolicy.
func CheckMode(mode Mode) error {
	_, err := mode.parse()
	return err
}

// CheckPolicy reports whether p is an Override.Policy: "", PolicyAllow,
// PolicyConfirm or PolicyDeny. The error wraps ErrInvalidPolicy.
func CheckPolicy(p Policy) error {
	_, err := policy.ParseOverride(string(p))
	return err
}

// CheckRate reports whether rate is a rate limit: "N/sec", "N/min" or
// "N/hour" with N > 0. The message doesn't echo rate.
func CheckRate(rate string) error {
	_, err := policy.ParseRate(rate)
	return err
}

// CheckResponseFields reports whether fields is an Override's
// ResponseFields list: dotted paths, [*] for every list item, at most a
// fixed number of them. nil is valid (no filter).
func CheckResponseFields(fields []string) error {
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
		Endpoint: o.Endpoint, HARTemplating: o.HARTemplating, HARParams: o.HARParams,
	}}
}
