package curate

import (
	"bytes"
	"cmp"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/swayam5342/plugit/internal/model"
)

// OpChange is one operation that differs between two manifests.
type OpChange struct {
	Key  model.OpKey
	Old  *model.Tool
	New  *model.Tool
	What []string
}

// ManifestDiff is what changed between two manifests (SPEC §2.3 "Sync
// diff", T3). It knows nothing of toolsets: the app joins it with the
// toolsets that serve each key.
type ManifestDiff struct {
	Added, Removed, Changed     []OpChange
	ServersBefore, ServersAfter []string
	ServersChanged              bool
	// FieldErrors are the toolset response_fields (GraphQL) that don't
	// compile against the new source (SPEC P7: sync re-validates saved
	// documents), sorted by toolset then key. The parse child records them
	// in the new manifest, so they need no toolset knowledge here.
	FieldErrors []FieldError
}

// FieldError is one toolset entry whose response_fields no longer compile.
// Err is the parse child's cleaned message, naming the path.
type FieldError struct {
	Toolset string
	Key     model.OpKey
	Err     string
}

// Empty reports whether nothing changed.
func (d ManifestDiff) Empty() bool {
	return len(d.Added) == 0 && len(d.Removed) == 0 && len(d.Changed) == 0 && !d.ServersChanged && len(d.FieldErrors) == 0
}

// Diff compares the manifest plugit has with a newly parsed one. Tools are
// matched by OpKey, their stable identity.
func Diff(old, updated *model.Manifest) ManifestDiff {
	var d ManifestDiff
	before := map[model.OpKey]*model.Tool{}
	for i := range old.Tools {
		before[old.Tools[i].Key] = &old.Tools[i]
	}
	after := map[model.OpKey]*model.Tool{}
	for i := range updated.Tools {
		after[updated.Tools[i].Key] = &updated.Tools[i]
	}
	for k, n := range after {
		o, ok := before[k]
		switch {
		case !ok:
			d.Added = append(d.Added, OpChange{Key: k, New: n})
		default:
			if what := differences(o, n); len(what) > 0 {
				d.Changed = append(d.Changed, OpChange{Key: k, Old: o, New: n, What: what})
			}
		}
	}
	for k, o := range before {
		if _, ok := after[k]; !ok {
			d.Removed = append(d.Removed, OpChange{Key: k, Old: o})
		}
	}
	byKey := func(a, b OpChange) int { return cmp.Compare(a.Key, b.Key) }
	slices.SortFunc(d.Added, byKey)
	slices.SortFunc(d.Removed, byKey)
	slices.SortFunc(d.Changed, byKey)

	d.ServersBefore, d.ServersAfter = old.Endpoints, updated.Endpoints
	norm := func(ss []string) []string {
		out := make([]string, len(ss))
		for i, s := range ss {
			out[i] = strings.TrimRight(s, "/")
		}
		return out
	}
	d.ServersChanged = !slices.Equal(norm(old.Endpoints), norm(updated.Endpoints))
	if updated.GraphQL != nil {
		for _, ts := range slices.Sorted(maps.Keys(updated.GraphQL.OverrideErrors)) {
			byKey := updated.GraphQL.OverrideErrors[ts]
			for _, k := range slices.Sorted(maps.Keys(byKey)) {
				d.FieldErrors = append(d.FieldErrors, FieldError{Toolset: ts, Key: model.OpKey(k), Err: byKey[k]})
			}
		}
	}
	return d
}

// differences names what changed between two versions of one operation,
// in a fixed order.
func differences(o, n *model.Tool) []string {
	var out []string
	same := func(a, b any) bool {
		x, _ := json.Marshal(a)
		y, _ := json.Marshal(b)
		return bytes.Equal(x, y)
	}
	if o.Name != n.Name {
		out = append(out, "name")
	}
	if o.Description != n.Description {
		out = append(out, "description")
	}
	if !same(o.Params, n.Params) {
		out = append(out, "parameters")
	}
	if !same(httpBody(o), httpBody(n)) {
		out = append(out, "request body")
	}
	if o.GraphQL != nil && n.GraphQL != nil && o.GraphQL.Document != n.GraphQL.Document {
		out = append(out, "document")
	}
	if !slices.Equal(o.Tags, n.Tags) {
		out = append(out, "tags")
	}
	if o.Deprecated != n.Deprecated {
		out = append(out, "deprecated")
	}
	if !same(o.Issues, n.Issues) {
		out = append(out, "ingest issues")
	}
	return out
}

// httpBody is a REST tool's request body; other protocols have none.
func httpBody(t *model.Tool) *model.Body {
	if t.HTTP == nil {
		return nil
	}
	return t.HTTP.Body
}
