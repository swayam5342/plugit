package cli

import (
	"context"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
	"github.com/swayam5342/plugit/internal/config"
)

// pickAdd runs add's picker. For a HAR capture, each t (a literal path
// segment turned into a param) re-reads the capture held in memory with the
// pattern added, the same way add's scoped parse does (in the isolate
// child, with its caps), and reopens the picker on the result: the
// selection and in-session overrides follow each renamed tool by the P3
// rule sync uses. Nothing is written here: the patterns reach plugit.yaml,
// and the snapshot is saved, only when the user saves.
func pickAdd(ctx context.Context, d addDeps, src *addSource, in pickInput, draft config.API) (pickResult, error) {
	in.format = src.m.Format
	for {
		res, err := d.pick(ctx, in)
		if err != nil || res.harParam == "" {
			return res, err
		}
		in.selected, in.mode, in.dirty = res.toolset, res.mode, true
		params, err := addHARParam(src.req.HARParams, res.harParam)
		if err != nil {
			in.status = err.Error()
			continue
		}
		req := src.req
		req.HARParams = params
		out, used, err := parseSource(ctx, d.parse, src.raw, req, nil)
		if err != nil {
			return pickResult{}, err
		}
		renames := core.Diff(src.m, out.Manifest).Renamed
		src.m, src.snapshot, src.req = out.Manifest, out.SnapshotFor(src.raw), used
		in.tools, in.lint = src.m.Tools, pickerLint(draft, defaultToolset, src.m.Tools)
		in.selected = rekeySelection(res.toolset, renames, src.m.Tools)
		in.status = fmt.Sprintf("re-read the capture with %s: %s renamed", res.harParam, plural(len(renames), "tool"))
	}
}

// rekeySelection moves a picker selection's entries by renames (the rule
// applyRenames applies on sync) and drops keys the new manifest lacks: add
// has no saved config for them to stay listed in, and a dropped key may
// hold the literal that was just turned into a param.
func rekeySelection(ts config.Toolset, rs []core.Rename, tools []model.Tool) config.Toolset {
	api := config.API{Toolsets: map[string]config.Toolset{defaultToolset: ts}}
	applyRenames(&api, rs)
	ts = api.Toolsets[defaultToolset]
	present := map[string]bool{}
	for _, t := range tools {
		present[string(t.Key)] = true
	}
	ts.Tools = maps.Clone(ts.Tools)
	maps.DeleteFunc(ts.Tools, func(k string, _ config.ToolOverride) bool { return !present[k] })
	return ts
}

// addHARParam is params with pattern added once, checked as plugit.yaml's
// har.params are.
func addHARParam(params []string, pattern string) ([]string, error) {
	if slices.Contains(params, pattern) {
		return params, nil
	}
	out := append(slices.Clone(params), pattern)
	if len(out) > config.MaxHARParams {
		return nil, fmt.Errorf("har.params holds at most %d patterns", config.MaxHARParams)
	}
	if err := core.CheckHARParams(out); err != nil {
		return nil, err
	}
	return out, nil
}

// saveEditHARParam is edit's t: there is no capture to re-read (add never
// keeps one), so the pattern is recorded in har.params with the picker's
// selection, and applies at the next sync. Until then serve refuses the
// stale snapshot (harStaleError), as it should: the user asked for a
// re-template.
func saveEditHARParam(p config.Paths, cfg *config.API, pattern string, tools int, out io.Writer) error {
	if cfg.HAR == nil {
		return fmt.Errorf("%s has no har: section; t applies to an API added from a HAR capture", cfg.Name)
	}
	if tools == 0 {
		return fmt.Errorf("select at least one tool before t; nothing saved")
	}
	params, err := addHARParam(cfg.HAR.Params, pattern)
	if err != nil {
		return fmt.Errorf("%w; nothing saved", err)
	}
	cfg.HAR.Params = params
	if err := config.SaveAPI(p, cfg); err != nil {
		return err
	}
	_, err = fmt.Fprintf(out, "Recorded %s in har.params of %s, with the selection: it applies at the next plugit sync %s (it re-reads the capture). Until then serve refuses this API.\n",
		core.CleanText(pattern, 200), cfg.Name, cfg.Name)
	return err
}

// staleHARManifest is the old manifest sync compares a stale HAR snapshot
// with: the snapshot loaded with the templating and params it records
// itself, and cfg's endpoint, which the child checks against the one the
// snapshot records. So a tool an edit re-templated shows as a rename. An
// error (the endpoint changed, or the snapshot is unreadable) leaves sync
// comparing with nothing.
func staleHARManifest(ctx context.Context, p config.Paths, cfg *config.API, parse parseFunc) (*model.Manifest, error) {
	snapPath, err := p.SpecSnapshot(cfg.Name)
	if err != nil {
		return nil, err
	}
	data, _, err := config.ReadSnapshot(snapPath)
	if err != nil {
		return nil, err
	}
	sh, err := core.ReadHARShapes(data)
	if err != nil {
		return nil, err
	}
	req := cfg.ParseRequest()
	req.HARTemplating, req.HARParams = sh.Templating, sh.Params
	res, err := parse(ctx, data, req)
	if err != nil {
		return nil, err
	}
	return res.Manifest, nil
}
