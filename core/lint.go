package core

import (
	"cmp"
	"encoding/json"

	"github.com/swayam5342/plugit/core/model"
	"github.com/swayam5342/plugit/internal/curate"
	"github.com/swayam5342/plugit/internal/lint"
	"github.com/swayam5342/plugit/internal/policy"
	"github.com/swayam5342/plugit/internal/schema"
	"github.com/swayam5342/plugit/internal/tokens"
)

// LintInput is what Lint checks: a manifest's tools and the API settings
// the rules read.
type LintInput struct {
	Tools []model.Tool
	// Selection is each toolset's selection, by toolset name: Lint checks
	// every toolset in it, and a tool's LintIgnore hides rules for it.
	Selection     map[string]Selection
	Prefix        string   // the tool-name prefix (naming rules)
	Mode          string   // the policy mode ("" is read-only)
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
	Rule, Severity, Toolset string
	Tool                    model.OpKey
	Name, Message           string
}

// Lint checks the API and every toolset for quality and safety problems
// (rules L001–L020), most severe first. Ignored findings are left out.
func Lint(in LintInput) []Finding {
	sel := make(map[string]curate.Selection, len(in.Selection))
	for name, s := range in.Selection {
		sel[name] = s.curate()
	}
	fs := lint.Run(lint.Input{
		Tools: in.Tools, Selection: sel, Prefix: in.Prefix, Mode: policy.Mode(cmp.Or(in.Mode, string(policy.ReadOnly))),
		HasCredential: in.HasCredential, Endpoint: in.Endpoint, AllowInsecure: in.AllowInsecure,
		Ignore: in.Ignore, Hidden: in.Hidden, Unsupported: in.Unsupported,
	})
	out := make([]Finding, len(fs))
	for i, f := range fs {
		out[i] = Finding{Rule: f.Rule, Severity: f.Severity.String(), Toolset: f.Toolset, Tool: f.Tool, Name: f.Name, Message: f.Message}
	}
	return out
}

// EstimateTokens estimates what the selected tools cost in the model's
// context (name, description and input schema; an estimate, not a count).
// hidden lists the fixed and credential parameter names, which the model
// never sees.
func EstimateTokens(sel Selected, hidden []string) int {
	n := 0
	for _, st := range sel.tools {
		n += tokens.Tool(schema.Prepare(st.Tool, schema.Options{Fixed: hidden}))
	}
	return n
}

// InputSchema is the JSON Schema of a tool's arguments, as a server lists
// it; hidden lists the fixed and credential parameter names, left out.
func InputSchema(t model.Tool, hidden []string) json.RawMessage {
	return schema.InputSchema(schema.Prepare(t, schema.Options{Fixed: hidden}))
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
	Added, Removed, Changed     []OpChange
	ServersBefore, ServersAfter []string
	ServersChanged              bool
	FieldErrors                 []FieldError
}

// Diff compares the manifest in use with a newly loaded one.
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
			cs.Tools[k] = curate.Override(o)
		}
	}
	return cs
}
