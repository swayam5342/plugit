package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/tui"
)

func newEditCmd(g *globalFlags, info BuildInfo) *cobra.Command {
	var toolset string
	cmd := &cobra.Command{
		Use:   "edit <name>",
		Short: "Reopen the tool picker for a saved API",
		Long: `Reopen the picker for one toolset of a saved API (default: "default"; a
new name creates that toolset). Other toolsets and settings are left as they
are. Edit plugit.yaml by hand for everything else.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := g.paths()
			if err != nil {
				return err
			}
			d := addDeps{paths: p, out: cmd.OutOrStdout(), stderr: cmd.ErrOrStderr(), parse: core.Load, info: info}
			if terminalConfirm(cmd) != nil {
				d.pick = runPicker
			}
			return editAPI(cmd.Context(), p, args[0], toolset, d)
		},
	}
	cmd.Flags().StringVar(&toolset, "toolset", defaultToolset, "toolset to edit (a new name creates it)")
	return cmd
}

func editAPI(ctx context.Context, p config.Paths, name, toolset string, d addDeps) error {
	cfg, err := config.LoadAPI(p, name)
	if err != nil {
		return err
	}
	tsName := cmp.Or(toolset, defaultToolset)
	if err := config.ValidateAPIName(tsName); err != nil {
		return fmt.Errorf("toolset name: %w", err)
	}
	if d.pick == nil {
		return errors.New("the tool picker needs a terminal; edit plugit.yaml by hand instead")
	}
	logger := slog.New(slog.NewTextHandler(d.stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	m, err := loadManifest(ctx, p, cfg, runDeps{parse: d.parse, info: d.info}, logger)
	if err != nil {
		return err
	}
	hidden := hiddenParams(cfg.Auth, cfg.Fixed)
	tools := prepareAll(m.Tools, hidden)

	current := cfg.Toolsets[tsName]
	current.Tools = maps.Clone(current.Tools)
	if current.Tools == nil {
		current.Tools = map[string]config.ToolOverride{}
	}
	var recorded []string
	if cfg.HAR != nil {
		recorded = cfg.HAR.Params
	}
	res, params, err := pickEdit(ctx, d, pickInput{api: name, tools: m.Tools, hidden: hidden, prefix: cfg.Prefix, mode: cfg.PolicyMode(), selected: current,
		lint: pickerLint(*cfg, tsName, m.Tools), format: m.Format, harParams: recorded}, name)
	if errors.Is(err, tui.ErrCancelled) {
		_, err := fmt.Fprintln(d.out, "Cancelled; nothing saved.")
		return err
	}
	if err != nil {
		return err
	}
	ts := res.toolset
	modeNote := ""
	if res.mode != "" && res.mode != cfg.PolicyMode() {
		cfg.Policy.Mode = res.mode
		modeNote = ", policy mode " + res.mode
	}
	active, err := core.Select(&model.Manifest{Tools: tools}, ts.Selection(), cfg.Prefix)
	if err != nil {
		return err
	}
	before := *cfg
	before.Toolsets = maps.Clone(cfg.Toolsets)
	cfg.Toolsets[tsName] = ts
	harNote := ""
	if !slices.Equal(params, recorded) {
		// New patterns need the capture (sync re-reads it): the cache is
		// left stale, and serve refuses the API until then.
		cfg.HAR.Params = params // only a HAR manifest offers t, and validation requires har: for a HAR source
		added := slices.DeleteFunc(slices.Clone(params), func(s string) bool { return slices.Contains(recorded, s) })
		replaced := slices.DeleteFunc(slices.Clone(recorded), func(s string) bool { return slices.Contains(params, s) })
		note := ""
		if len(replaced) > 0 {
			note = " (replacing " + core.CleanText(strings.Join(replaced, ", "), 300) + ")"
		}
		harNote = fmt.Sprintf(" Recorded %s in har.params%s: it applies at the next plugit sync %s (it re-reads the capture); until then serve refuses this API.",
			core.CleanText(strings.Join(added, ", "), 300), note, name)
	} else if err := recompileManifest(ctx, p, &before, cfg, m, tsName, d); err != nil {
		return err
	}
	if err := config.SaveAPI(p, cfg); err != nil {
		return err
	}
	_, err = fmt.Fprintf(d.out, "Saved toolset %s of %s: %d tools, %s tokens%s. Restart your MCP client to pick up the change.%s\n",
		tsName, name, len(active.Tools()), core.FormatTokens(core.EstimateTokens(active, hidden)), modeNote, harNote)
	return err
}

// recompileManifest re-parses the snapshot in the isolate child when an edit
// changed what the manifest is built from (for GraphQL, the toolsets'
// response_fields) and rewrites the cache, so the next serve starts without
// parsing. response_fields in the edited toolset that don't compile are an
// error, before anything is saved; other toolsets' are warnings on stderr.
func recompileManifest(ctx context.Context, p config.Paths, before, after *config.API, m *model.Manifest, toolset string, d addDeps) error {
	snapPath, err := p.SpecSnapshot(after.Name)
	if err != nil {
		return err
	}
	data, sum, err := config.ReadSnapshot(snapPath)
	if err != nil {
		return err
	}
	parser := parserID(d.info)
	key, err := after.CacheKey(sum, parser)
	if err != nil {
		return fmt.Errorf("computing the manifest cache key: %w", err)
	}
	old, err := before.CacheKey(sum, parser)
	if err != nil {
		return fmt.Errorf("computing the previous manifest cache key: %w", err)
	}
	if key == old {
		return nil
	}
	m, err = compileResponseFields(ctx, d.parse, after, data, m, before.ParseRequest(), []string{toolset}, d.stderr)
	if err != nil {
		return err
	}
	cachePath, err := p.Manifest(after.Name)
	if err != nil {
		return err
	}
	return config.WriteManifest(cachePath, key, m)
}

// hiddenParams are the parameter names plugit fills itself: the auth
// header or query parameter and every fixed parameter.
func hiddenParams(a config.Auth, fixed []config.Fixed) []string {
	var out []string
	switch a.Type {
	case config.AuthHeader:
		out = append(out, a.Header)
	case config.AuthQuery:
		out = append(out, a.Param)
	}
	for _, f := range fixed {
		out = append(out, f.Name)
	}
	return out
}

func prepareAll(tools []model.Tool, hidden []string) []model.Tool {
	out := make([]model.Tool, len(tools))
	for i, t := range tools {
		out[i] = core.Prepare(t, hidden)
	}
	return out
}
