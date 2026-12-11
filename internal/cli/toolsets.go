package cli

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/tui"
)

// syncDiff joins the manifest diff with cfg's toolsets: which
// toolsets list each key (both keys of a rename), which serve a new key
// (added, or a rename's new key) at once through
// include_tags or methods, and whether the new spec still lists the
// endpoint.
func syncDiff(old, updated *model.Manifest, cfg config.API) tui.SyncDiff {
	d := tui.SyncDiff{ManifestDiff: core.Diff(old, updated), Listed: map[model.OpKey][]string{}, AutoSelected: map[model.OpKey][]string{}}
	names := slices.Sorted(maps.Keys(cfg.Toolsets))
	var keys []model.OpKey
	for _, c := range slices.Concat(d.Added, d.Changed, d.Removed) {
		keys = append(keys, c.Key)
	}
	for _, r := range d.Renamed {
		keys = append(keys, r.From, r.To)
	}
	for _, k := range keys {
		for _, name := range names {
			if _, ok := cfg.Toolsets[name].Tools[string(k)]; ok {
				d.Listed[k] = append(d.Listed[k], name)
			}
		}
	}
	// New keys: the added ones and every rename's To.
	fresh := map[model.OpKey]*model.Tool{}
	for _, a := range d.Added {
		fresh[a.Key] = a.New
	}
	for _, r := range d.Renamed {
		if i := slices.IndexFunc(updated.Tools, func(t model.Tool) bool { return t.Key == r.To }); i >= 0 {
			fresh[r.To] = &updated.Tools[i]
		}
	}
	for k, t := range fresh {
		for _, name := range names {
			ts := cfg.Toolsets[name]
			// With no keys listed, Select picks exactly the tools the filters match.
			if len(ts.Tools) == 0 && (len(ts.IncludeTags) > 0 || len(ts.Methods) > 0) && selects(*t, ts) {
				d.AutoSelected[k] = append(d.AutoSelected[k], name)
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

// applyRenames moves every toolset entry listed under a rename's From key
// to its To key, the whole override with it (SPEC P3: only for renames the
// user confirmed). A toolset that already lists the To key keeps both
// entries as they are; each such clash comes back as a note.
func applyRenames(cfg *config.API, rs []core.Rename) (clashes []string) {
	for _, name := range slices.Sorted(maps.Keys(cfg.Toolsets)) {
		ts := cfg.Toolsets[name]
		cloned := false
		for _, r := range rs {
			o, ok := ts.Tools[string(r.From)]
			if !ok {
				continue
			}
			if _, taken := ts.Tools[string(r.To)]; taken {
				clashes = append(clashes, fmt.Sprintf("toolset %s already lists %s, so its entry for %s stays (listed as missing until you remove it with plugit edit)",
					name, tui.Safe(string(r.To)), tui.Safe(string(r.From))))
				continue
			}
			if !cloned {
				ts.Tools, cloned = maps.Clone(ts.Tools), true
			}
			ts.Tools[string(r.To)] = o
			delete(ts.Tools, string(r.From))
		}
		cfg.Toolsets[name] = ts
	}
	return clashes
}
