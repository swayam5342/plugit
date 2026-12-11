package core

import (
	"cmp"
	"encoding/json"

	"github.com/swayam5342/plugit/core/internal/curate"
	"github.com/swayam5342/plugit/core/internal/lint"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/internal/schema"
	"github.com/swayam5342/plugit/core/internal/tokens"
	"github.com/swayam5342/plugit/core/model"
)

// LintInput is what Lint checks: a manifest's tools and the API settings
// the rules read.
type LintInput struct {
	Tools []model.Tool
	// Selection is each toolset's selection, by toolset name: Lint checks
	// every toolset in it, and a tool's LintIgnore hides rules for it.
	Selection     map[string]Selection
	Prefix        string   // the tool-name prefix (naming rules)
	Mode          Mode     // the policy mode ("" is read-only)
	HasCredential bool     // credentials are sent (a credential, or a secret fixed value)
	Endpoint      string   // the upstream base URL
	AllowInsecure bool     // NetworkOptions.AllowInsecure: plain http with credentials is a warning, not an error
	Ignore        []string // rules whose warnings and infos are hidden everywhere
	Hidden        []string // fixed and credential parameter names, hidden from the model
	// Unsupported lists the operations that became no tool
	// (model.Manifest.Unsupported).
	Unsupported []model.UnsupportedOp
}

// Finding is one lint problem. Severity is "error", "warn" or "info".
type Finding struct {
	Rule     string      `json:"rule"`
	Severity string      `json:"severity"`
	Toolset  string      `json:"toolset,omitempty"`
	Tool     model.OpKey `json:"tool,omitempty"`
	Name     string      `json:"name,omitempty"`
	Message  string      `json:"message"`
}

// Lint checks the API and every toolset for quality and safety problems
// (rules L001–L020), most severe first. Ignored findings are left out and
// counted in ignored. A toolset's findings carry its name in Toolset; the
// API's own findings have none.
func Lint(in LintInput) (findings []Finding, ignored int) {
	sel := make(map[string]curate.Selection, len(in.Selection))
	for name, s := range in.Selection {
		sel[name] = s.curate()
	}
	fs, ignored := lint.RunCounting(lint.Input{
		Tools: in.Tools, Selection: sel, Prefix: in.Prefix, Mode: policy.Mode(cmp.Or(in.Mode, ModeReadOnly)),
		HasCredential: in.HasCredential, Endpoint: in.Endpoint, AllowInsecure: in.AllowInsecure,
		Ignore: in.Ignore, Hidden: in.Hidden, Unsupported: in.Unsupported,
	})
	out := make([]Finding, len(fs))
	for i, f := range fs {
		out[i] = Finding{Rule: f.Rule, Severity: f.Severity.String(), Toolset: f.Toolset, Tool: f.Tool, Name: f.Name, Message: f.Message}
	}
	return out, ignored
}

// EstimateTokens estimates what the selected tools cost in the model's
// context (name, description and input schema; an estimate, not a count).
// hidden lists the fixed and credential parameter names, which the model
// never sees.
func EstimateTokens(sel Selected, hidden []string) int {
	n := 0
	for _, st := range sel.tools {
		n += EstimateToolTokens(st.Tool, hidden)
	}
	return n
}

// EstimateToolTokens is EstimateTokens for one tool (one of
// Selected.Tools, for its final name and description).
func EstimateToolTokens(t model.Tool, hidden []string) int {
	return tokens.Tool(Prepare(t, hidden))
}

// FormatTokens shows a token estimate: "≈840", "≈1.2k", "≈12k".
func FormatTokens(n int) string { return tokens.Format(n) }

// InputSchema is the JSON Schema of a tool's arguments, as a server lists
// it; hidden lists the fixed and credential parameter names, left out.
func InputSchema(t model.Tool, hidden []string) json.RawMessage {
	return schema.InputSchema(Prepare(t, hidden))
}

// Prepare returns t with the parameter list a server works from, to show
// it: final names, a JSON body's fields flattened into parameters, auth and
// hop-by-hop headers dropped, the hidden names (fixed and credential
// parameters) marked Hidden, and any issue that adds. It is idempotent:
// a prepared tool (with the same hidden names) comes back unchanged, so it
// may go back into a manifest. A tool whose parameters already carry body
// bindings is treated as prepared: its body isn't flattened again.
func Prepare(t model.Tool, hidden []string) model.Tool {
	return schema.Prepare(t, schema.Options{Fixed: hidden})
}

// OpChange is one operation that differs between two manifests: What says
// how (for a changed one).
type OpChange struct {
	Key      model.OpKey
	Old, New *model.Tool
	What     []string
}

// FieldError is a toolset's response fields (GraphQL) that no longer
// compile against the new schema; Err names the path.
type FieldError struct {
	Toolset string
	Key     model.OpKey
	Err     string
}

// ManifestDiff is what changed between two manifests: operations matched by
// key, the declared servers, and the response fields that no longer compile.
type ManifestDiff struct {
	Added, Removed, Changed []OpChange
	// Renamed pairs a removed operation with the added one it became when
	// a HAR capture's paths were re-templated (/users/alice →
	// /users/{users_id}), sorted by From; those keys are in neither Added
	// nor Removed. Only two HAR manifests have renames.
	Renamed                     []Rename
	ServersBefore, ServersAfter []string
	ServersChanged              bool
	FieldErrors                 []FieldError
}

// Rename is an operation whose key changed from From to To: in two HAR
// manifests, a removed key and an added one with the same method and
// segments, where every segment that differs went from a non-empty one to
// a {param}, and neither key could pair with another.
type Rename struct{ From, To model.OpKey }

// Empty reports whether nothing changed: no operation added, removed,
// changed or renamed, the same servers, and no response-field errors.
func (d ManifestDiff) Empty() bool {
	return len(d.Added) == 0 && len(d.Removed) == 0 && len(d.Changed) == 0 && len(d.Renamed) == 0 && !d.ServersChanged && len(d.FieldErrors) == 0
}

// Diff compares the manifest in use with a newly loaded one. It is pure, so
// it also follows renames between two manifests in memory.
func Diff(old, updated *model.Manifest) ManifestDiff {
	d := curate.Diff(old, updated)
	ops := func(in []curate.OpChange) []OpChange {
		var out []OpChange
		for _, c := range in {
			out = append(out, OpChange(c))
		}
		return out
	}
	out := ManifestDiff{Added: ops(d.Added), Removed: ops(d.Removed), Changed: ops(d.Changed),
		ServersBefore: d.ServersBefore, ServersAfter: d.ServersAfter, ServersChanged: d.ServersChanged}
	for _, r := range d.Renamed {
		out.Renamed = append(out.Renamed, Rename(r))
	}
	for _, f := range d.FieldErrors {
		out.FieldErrors = append(out.FieldErrors, FieldError(f))
	}
	return out
}

// curate is s as curate's Selection (Override's fields are curate's).
func (s Selection) curate() curate.Selection {
	cs := curate.Selection{IncludeTags: s.IncludeTags, Methods: s.Methods, Safety: s.Safety}
	if s.Tools != nil {
		cs.Tools = make(map[model.OpKey]curate.Override, len(s.Tools))
		for k, o := range s.Tools {
			cs.Tools[k] = curate.Override{Name: o.Name, Description: o.Description, Policy: string(o.Policy),
				RateLimit: o.RateLimit, ResponseFields: o.ResponseFields, LintIgnore: o.LintIgnore}
		}
	}
	return cs
}
