package cli

import (
	"maps"
	"slices"
	"strings"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/tui"
)

// syncDiff joins the manifest diff with cfg's toolsets: which
// toolsets list each key, which serve a new key at once through
// include_tags or methods, and whether the new spec still lists the
// endpoint.
func syncDiff(old, updated *model.Manifest, cfg config.API) tui.SyncDiff {
	d := tui.SyncDiff{ManifestDiff: core.Diff(old, updated), Listed: map[model.OpKey][]string{}, AutoSelected: map[model.OpKey][]string{}}
	names := slices.Sorted(maps.Keys(cfg.Toolsets))
	for _, c := range slices.Concat(d.Added, d.Changed, d.Removed) {
		for _, name := range names {
			if _, ok := cfg.Toolsets[name].Tools[string(c.Key)]; ok {
				d.Listed[c.Key] = append(d.Listed[c.Key], name)
			}
		}
	}
	for _, a := range d.Added {
		for _, name := range names {
			ts := cfg.Toolsets[name]
			// With no keys listed, Select picks exactly the tools the filters match.
			if len(ts.Tools) == 0 && (len(ts.IncludeTags) > 0 || len(ts.Methods) > 0) && selects(*a.New, ts) {
				d.AutoSelected[a.Key] = append(d.AutoSelected[a.Key], name)
			}
		}
	}
	d.BaseURLListed = slices.ContainsFunc(d.ServersAfter, func(s string) bool {
		return strings.TrimRight(s, "/") == strings.TrimRight(cfg.Endpoint, "/")
	})
	return d
}

// selects reports whether ts selects t (by its filters: ts lists no keys).
func selects(t model.Tool, ts config.Toolset) bool {
	sel, err := core.Select(&model.Manifest{Tools: []model.Tool{t}}, ts.Selection(), "")
	return err == nil && len(sel.Tools()) > 0
}

// addToToolset lists keys in a toolset (creating it if needed). Keys
// already listed keep their overrides untouched: sync only ever adds.
func addToToolset(cfg *config.API, toolset string, keys []model.OpKey) {
	if cfg.Toolsets == nil {
		cfg.Toolsets = map[string]config.Toolset{}
	}
	ts := cfg.Toolsets[toolset]
	ts.Tools = maps.Clone(ts.Tools)
	if ts.Tools == nil {
		ts.Tools = map[string]config.ToolOverride{}
	}
	for _, k := range keys {
		if _, ok := ts.Tools[string(k)]; !ok {
			ts.Tools[string(k)] = config.ToolOverride{}
		}
	}
	cfg.Toolsets[toolset] = ts
}
