package cli

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
)

// pickAdd runs add's picker. For a HAR capture, each t (a literal path
// segment turned into a param) re-reads the capture held in memory with the
// pattern added, the same way add's scoped parse does (in the isolate
// child, with its caps), and reopens the picker on the result: the
// selection and in-session overrides follow each renamed tool by the P3
// rule sync uses. A re-read that fails reopens the picker as it was, with
// the error. Nothing is written here: the patterns reach plugit.yaml, and
// the snapshot is saved, only when the user saves.
func pickAdd(ctx context.Context, d addDeps, src *addSource, in pickInput, draft config.API) (pickResult, error) {
	in.format, in.harParams = src.m.Format, src.req.HARParams
	for {
		res, err := d.pick(ctx, in)
		if err != nil || res.harParam == "" {
			return res, err
		}
		in.selected, in.mode, in.dirty = res.toolset, res.mode, true
		params, err := addHARParam(src.req.HARParams, res.harParam)
		if err != nil {
			in.status = core.CleanText(err.Error(), 200)
			continue
		}
		req := src.req
		req.HARParams = params
		out, used, err := parseSource(ctx, d.parse, src.raw, req, nil)
		if err != nil {
			in.status = "couldn't re-read the capture with " + core.CleanText(res.harParam, 120) + ": " + core.CleanText(err.Error(), 200)
			continue
		}
		renames := core.Diff(src.m, out.Manifest).Renamed
		src.m, src.snapshot, src.req = out.Manifest, out.SnapshotFor(src.raw), used
		in.tools, in.lint, in.harParams = src.m.Tools, pickerLint(draft, defaultToolset, src.m.Tools), params
		var merged int
		in.selected, merged = rekeySelection(res.toolset, renames, src.m.Tools)
		in.status = fmt.Sprintf("re-read the capture with %s: %s renamed", core.CleanText(res.harParam, 120), plural(len(renames), "tool"))
		if merged > 0 {
			in.status += fmt.Sprintf("; %s merged into another tool's template and left unselected (select it to keep it)", plural(merged, "selected tool"))
		}
	}
}

// pickEdit runs edit's picker. A HAR capture isn't kept after add, so t
// can't re-read it: each pattern is held here (pruned like add's) and the
// picker reopens with it pending, so the chooser applies it to the next
// one. They are returned for the caller to save with the selection on s;
// cancelling drops them with everything else.
func pickEdit(ctx context.Context, d addDeps, in pickInput, name string) (pickResult, []string, error) {
	params := in.harParams
	for {
		res, err := d.pick(ctx, in)
		if err != nil || res.harParam == "" {
			return res, params, err
		}
		in.selected, in.mode, in.dirty = res.toolset, res.mode, true
		next, err := addHARParam(params, res.harParam)
		if err != nil {
			in.status = core.CleanText(err.Error(), 200)
			continue
		}
		params, in.harParams = next, next
		in.status = fmt.Sprintf("recorded %s for har.params (saved with s): it applies at the next plugit sync %s (it re-reads the capture)",
			core.CleanText(res.harParam, 120), name)
	}
}

// rekeySelection moves a picker selection's entries by renames (the rule
// applyRenames applies on sync) and drops keys the new manifest lacks: add
// has no saved config for them to stay listed in, and a dropped key may
// hold the literal that was just turned into a param. It returns how many
// were dropped: tools merged into a template another tool already had.
func rekeySelection(ts config.Toolset, rs []core.Rename, tools []model.Tool) (config.Toolset, int) {
	api := config.API{Toolsets: map[string]config.Toolset{defaultToolset: ts}}
	applyRenames(&api, rs)
	ts = api.Toolsets[defaultToolset]
	present := map[string]bool{}
	for _, t := range tools {
		present[string(t.Key)] = true
	}
	ts.Tools = maps.Clone(ts.Tools)
	n := len(ts.Tools)
	maps.DeleteFunc(ts.Tools, func(k string, _ config.ToolOverride) bool { return !present[k] })
	return ts, n - len(ts.Tools)
}

// addHARParam is params with pattern added once, checked as plugit.yaml's
// har.params are. Every pattern the new one subsumes is dropped: a later
// pattern for the same path includes the earlier one's {} positions (the
// chooser applies recorded patterns), and keeping the earlier one would
// keep the literal the new one turned into a param.
func addHARParam(params []string, pattern string) ([]string, error) {
	if slices.Contains(params, pattern) {
		return params, nil
	}
	out := slices.DeleteFunc(slices.Clone(params), func(p string) bool { return subsumes(pattern, p) })
	out = append(out, pattern)
	if len(out) > config.MaxHARParams {
		return nil, fmt.Errorf("har.params holds at most %d patterns", config.MaxHARParams)
	}
	if err := core.CheckHARParams(out); err != nil {
		return nil, err
	}
	return out, nil
}

// subsumes reports whether pattern n matches every path p does: the same
// length, and at each position n equals p or n is {} over a non-empty p
// segment ({} never matches an empty segment).
func subsumes(n, p string) bool {
	ns, ps := strings.Split(n, "/"), strings.Split(p, "/")
	if len(ns) != len(ps) {
		return false
	}
	for i := range ns {
		if ns[i] != ps[i] && (ns[i] != "{}" || ps[i] == "") {
			return false
		}
	}
	return true
}

// staleHARManifest is the old manifest sync compares a stale HAR snapshot
// with: the snapshot loaded with the templating and params it records
// itself, and cfg's endpoint, which the child checks against the one the
// snapshot records. So a tool an edit re-templated shows as a rename. When
// the snapshot can't be loaded (the endpoint changed, it doesn't decode, or
// it crashes or stalls the parse child) it is nil with no error, and sync
// compares with nothing: a hostile snapshot never blocks the sync that
// replaces it. Only the caller giving up (ctx done) is an error.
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
		return nil, nil //nolint:nilerr // a snapshot that doesn't decode: compare with nothing
	}
	req := cfg.ParseRequest()
	req.HARTemplating, req.HARParams = sh.Templating, sh.Params
	res, err := parse(ctx, data, req)
	switch {
	case err != nil && ctx.Err() != nil:
		return nil, fmt.Errorf("loading %s's saved capture to compare with: %w", cfg.Name, ctx.Err())
	case err != nil:
		return nil, nil //nolint:nilerr // the snapshot can't be loaded: compare with nothing
	}
	return res.Manifest, nil
}
