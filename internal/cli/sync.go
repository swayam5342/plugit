package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/secrets"
	"github.com/swayam5342/plugit/internal/tui"
)

type syncSettings struct {
	spec    string
	toolset string
	yes     bool
	addNew  bool
	// retemplate moves a HAR capture to the latest path templating
	// (otherwise sync keeps the stored har.templating).
	retemplate bool
	out        io.Writer
	stderr     io.Writer
	parse      parseFunc
	info       BuildInfo
	review     func(ctx context.Context, in tui.SyncInput) (tui.SyncChoice, error)
	// resolver and keyring resolve the credential when sync re-introspects
	// (nil: the real environment and keyring).
	resolver *secrets.Resolver
	keyring  keyringSetter
}

func newSyncCmd(g *globalFlags, info BuildInfo) *cobra.Command {
	var s syncSettings
	cmd := &cobra.Command{
		Use:   "sync <name>",
		Short: "Re-fetch an API's spec, review what changed, and adopt it (overrides are kept)",
		Long: `Re-fetch a saved API's spec (from source.url, or --spec; an API added with
--introspect is introspected again at its endpoint) and compare it
with the one plugit has: operations added, removed and changed, and any
change to the spec's servers. Lint runs on the new spec, so poisoned text
arriving through an update is shown before it's adopted.

Adopting the new spec never removes or edits a toolset entry: every rename,
description, policy and rate limit stays, including those for operations
the spec dropped (they're reported as missing until you remove them with
plugit edit). The one move you confirm: an operation whose path was
re-templated (GET /users/alice became GET /users/{users_id}) shows as a
rename, and adopting it moves its toolset entries, overrides and all, to
the new key. The pinned endpoint is never changed, whatever the new spec's
servers say (SPEC T3).

On a terminal a review screen lets you pick which new operations to add
and which renames to follow. Otherwise pass --yes, which follows every
rename (and --add-new to add every new operation).

A HAR capture is re-read and scrubbed again for the pinned endpoint, with
the stored har.templating; --retemplate moves it to the latest version.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := g.paths()
			if err != nil {
				return err
			}
			s.out, s.stderr, s.parse, s.info = cmd.OutOrStdout(), cmd.ErrOrStderr(), core.Load, info
			s.resolver, s.keyring = secrets.NewResolver(), secrets.OSKeyring{}
			if in, ok := cmd.InOrStdin().(*os.File); ok && !s.yes && term.IsTerminal(int(in.Fd())) { // #nosec G115 -- a file descriptor fits in int
				if out, ok := s.out.(*os.File); ok && term.IsTerminal(int(out.Fd())) { // #nosec G115 -- a file descriptor fits in int
					s.review = func(ctx context.Context, si tui.SyncInput) (tui.SyncChoice, error) {
						return tui.RunSync(ctx, si, in, out)
					}
				}
			}
			return syncAPI(cmd.Context(), p, args[0], s)
		},
	}
	f := cmd.Flags()
	f.StringVar(&s.spec, "spec", "", "load the spec from here instead of source.url (and remember it)")
	f.StringVar(&s.toolset, "toolset", defaultToolset, "toolset that new operations are added to")
	f.BoolVar(&s.yes, "yes", false, "apply without the review screen")
	f.BoolVar(&s.addNew, "add-new", false, "with --yes, add every new operation to the toolset")
	f.BoolVar(&s.retemplate, "retemplate", false, "HAR: re-template the capture's paths with the latest templating version")
	return cmd
}

func syncAPI(ctx context.Context, p config.Paths, name string, s syncSettings) error {
	cfg, err := config.LoadAPI(p, name)
	if err != nil {
		return err
	}
	tsName := cmp.Or(s.toolset, defaultToolset)
	if err := config.ValidateAPIName(tsName); err != nil {
		return fmt.Errorf("toolset name: %w", err)
	}
	logger := slog.New(slog.NewTextHandler(s.stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	if s.retemplate && cfg.Source.Format != formatHAR {
		return fmt.Errorf("--retemplate applies only to an API added from a HAR capture; %s's source.format is %q", name, cfg.Source.Format)
	}
	old, err := loadManifest(ctx, p, cfg, runDeps{parse: s.parse, info: s.info}, logger)
	// A HAR snapshot that no longer matches plugit.yaml (endpoint or
	// templating changed) is what sync is for: re-read the capture, and
	// compare against the snapshot as it was made (so re-templated tools
	// show as renames), or, when the endpoint changed, against nothing.
	stale := harStale(err)
	if stale {
		if old, err = staleHARManifest(ctx, p, cfg, s.parse); err != nil {
			return err
		}
		if old == nil {
			_, _ = fmt.Fprintln(s.stderr, "note: the saved capture doesn't match plugit.yaml; re-reading it (every operation shows as new)")
			old = &model.Manifest{Protocol: model.REST, Format: formatHAR}
		} else {
			_, _ = fmt.Fprintln(s.stderr, "note: plugit.yaml's har: settings changed since the last sync; re-reading the capture")
		}
	}
	if _, bad := errors.AsType[snapshotError](err); bad && ctx.Err() == nil {
		if s.addNew {
			return fmt.Errorf("--add-new can't tell which operations are new without %s's snapshot: run plugit sync %s --yes first (%w)", name, name, err)
		}
		_, _ = fmt.Fprintf(s.stderr, "note: %s's spec snapshot is missing or damaged; rebuilding it (every operation shows as new)\n", name)
		old, err, stale = &model.Manifest{Protocol: model.Protocol(cfg.Protocol), Format: cfg.Source.Format}, nil, true
	}
	if err != nil {
		return err
	}
	retemplate := s.retemplate && cfg.HAR != nil && cfg.HAR.Templating != core.LatestHARTemplating
	if s.retemplate {
		cfg.HAR.Templating = core.LatestHARTemplating // validation guarantees the section for a HAR source
	}

	var data []byte
	var sum string
	if s.spec == "" && reintrospects(cfg) {
		// Added with --introspect: source.url is the pinned endpoint, so ask
		// it again instead of downloading it as a spec file.
		data, sum, err = introspectAPI(ctx, p, cfg, runDeps{resolver: s.resolver, keyring: s.keyring, info: s.info}, logger)
	} else {
		data, sum, err = fetchSource(ctx, cmp.Or(s.spec, cfg.Source.URL), cfg.Source.Format, cfg.Network.AllowPrivate)
	}
	if err != nil {
		return err
	}
	if sum == cfg.Source.SHA256 && !stale && !retemplate {
		_, err := fmt.Fprintf(s.out, "%s is up to date: the spec hasn't changed.\n", name)
		return err
	}
	// The child re-parses with the saved toolsets' response_fields, so every
	// GraphQL document (default and override) is re-validated against the new
	// schema; overrides that no longer compile come back as diff entries.
	req := cfg.ParseRequest()
	var forced bool
	req.Format, forced = forceHAR(req.Format, data)
	res, err := s.parse(ctx, data, req)
	if err != nil {
		if forced {
			return forcedHARError(err)
		}
		if cfg.Source.Format != "" {
			// The saved format is forced (SPEC P4), --spec included.
			return fmt.Errorf("%s's new source didn't parse as %s, its saved source.format: %w (if the API moved to another format, remove it and add it again with plugit add)",
				name, cfg.Source.Format, err)
		}
		return err
	}
	updated := res.Manifest
	if updated.Format == formatHAR && len(updated.Tools) == 0 {
		return fmt.Errorf("no requests in %s's new capture matched its endpoint %s; nothing changed", name, cfg.Endpoint)
	}
	printAdvice(s.stderr, res.Advice)
	if cfg.Source.Format == "" {
		// A config from before M8 (no source.format): the format was
		// detected. Detection may land on another protocol; the config can't
		// follow it there (its format, auth and toolsets belong to its
		// protocol, and serve refuses a mismatched manifest), so refuse
		// before anything is written.
		if got, want := cmp.Or(updated.Protocol, model.REST), model.Protocol(cmp.Or(cfg.Protocol, string(model.REST))); got != want {
			return fmt.Errorf("%s is a %s API, but its new source was detected as %s (protocol %s); nothing changed (to switch protocols, remove the API and add it again with plugit add)",
				name, want, cmp.Or(updated.Format, "another format"), got)
		}
	}
	diff := syncDiff(old, updated, *cfg)

	findings, _ := core.Lint(InputFrom(*cfg, updated.Tools, hiddenParams(cfg.Auth, cfg.Fixed), updated.Unsupported))
	lintNote := ""
	if n := summarize(findings).Errors; n > 0 {
		lintNote = fmt.Sprintf("%s in the new spec for tools you serve (run plugit lint %s after syncing to see them all)", plural(n, "lint error"), name)
	}

	var choice tui.SyncChoice
	switch {
	case diff.Empty():
	case s.review != nil:
		choice, err = s.review(ctx, tui.SyncInput{API: name, Diff: diff, BaseURL: cfg.Endpoint, Toolset: tsName, LintNote: lintNote,
			Describe: core.Describe})
		if errors.Is(err, tui.ErrCancelled) {
			_, err := fmt.Fprintln(s.out, "Cancelled; nothing changed.")
			return err
		}
		if err != nil {
			return err
		}
	default:
		if err := printSyncDiff(s.out, cfg.Endpoint, diff, lintNote, findings); err != nil {
			return err
		}
		if !s.yes {
			msg := "review the changes above, then run again with --yes to adopt them (add --add-new to add the new operations)"
			if len(diff.Renamed) > 0 {
				msg += "; --yes also moves the toolset entries of every rename listed to its new key"
			}
			return errors.New(msg + "; nothing changed")
		}
		if s.addNew {
			for _, a := range diff.Added {
				choice.Add = append(choice.Add, a.Key)
			}
		}
		choice.Rename = diff.Renamed // --yes is the confirmation (SPEC P3)
	}

	cfg.Source.SHA256 = sum
	if cfg.Source.Format == "" {
		// Record the detected format with the adopted result, so the next
		// sync and serve's re-parse force it instead of detecting again
		// (SPEC P4). A format that is already set is never changed. The
		// saved cache key then forces updated.Format, which runs the same
		// format parser detection ran, so the manifest is the one that
		// request gives.
		cfg.Source.Format = updated.Format
		if updated.Format == formatHAR && cfg.HAR == nil {
			cfg.HAR = &config.HARConfig{Templating: core.LatestHARTemplating}
		}
		if cfg.Protocol == "" {
			cfg.Protocol = string(cmp.Or(updated.Protocol, model.REST))
		}
	}
	if s.spec != "" {
		cfg.Source.URL = sourceLocation(s.spec)
	}
	clashes := applyRenames(cfg, choice.Rename)
	if len(choice.Add) > 0 {
		addToToolset(cfg, tsName, choice.Add)
	}
	if err := saveAPIFiles(p, cfg, res.SnapshotFor(data), updated, parserID(s.info)); err != nil {
		return err
	}
	for _, c := range clashes {
		if _, err := fmt.Fprintf(s.out, "note: %s\n", c); err != nil {
			return err
		}
	}
	msg := fmt.Sprintf("Synced %s: %d added, %d changed, %d removed, %d renamed; overrides kept.", name, len(diff.Added), len(diff.Changed), len(diff.Removed), len(diff.Renamed))
	if len(choice.Rename) > 0 {
		msg += fmt.Sprintf(" Moved the toolset entries of %s to the new keys.", plural(len(choice.Rename), "renamed operation"))
	}
	if len(choice.Add) > 0 {
		msg += fmt.Sprintf(" Added %s to toolset %s.", plural(len(choice.Add), "operation"), tsName)
	}
	_, err = fmt.Fprintf(s.out, "%s Restart your MCP clients to pick up the change.\n", msg)
	return err
}

// sourceLocation is how a spec location is stored: files as absolute
// paths, URLs without their query (it may carry a key).
func sourceLocation(loc string) string {
	if !strings.HasPrefix(loc, "http://") && !strings.HasPrefix(loc, "https://") {
		if abs, err := filepath.Abs(loc); err == nil {
			return abs
		}
		return loc
	}
	return safeLocation(loc)
}

// printSyncDiff writes the diff as text. Spec text is stripped of control
// characters.
func printSyncDiff(w io.Writer, baseURL string, d tui.SyncDiff, lintNote string, findings []core.Finding) error {
	var b strings.Builder
	if d.ServersChanged {
		fmt.Fprintf(&b, "! The spec's servers changed: %s -> %s\n  endpoint stays %s (sync never changes it; edit plugit.yaml if you trust the new server)\n",
			tui.Safe(cmp.Or(strings.Join(d.ServersBefore, ", "), "(none)")), tui.Safe(cmp.Or(strings.Join(d.ServersAfter, ", "), "(none)")), baseURL)
		if !d.BaseURLListed {
			b.WriteString("  The new spec no longer lists your endpoint.\n")
		}
	}
	served := func(c core.OpChange) string {
		if len(d.Listed[c.Key]) == 0 {
			return ""
		}
		return "  (in " + strings.Join(d.Listed[c.Key], ", ") + ")"
	}
	for _, a := range d.Added {
		note := ""
		if auto := d.AutoSelected[a.Key]; len(auto) > 0 {
			note = "  ! served at once by " + strings.Join(auto, ", ") + " (selected by tags or methods)"
		}
		fmt.Fprintf(&b, "+ %s  %s%s\n", tui.Safe(string(a.Key)), tui.Safe(a.New.Name), note)
	}
	for _, r := range d.Renamed {
		from, to, note := tui.Safe(string(r.From)), tui.Safe(string(r.To)), ""
		if listed := d.Listed[r.From]; len(listed) > 0 {
			note = " (toolsets: " + strings.Join(listed, ", ")
			if clash := d.Clashes(r); len(clash) > 0 {
				note += "; " + strings.Join(clash, ", ") + " already lists " + to + ", so its entry for " + from + " stays"
			}
			note += ")"
		}
		if auto := d.AutoSelected[r.To]; len(auto) > 0 {
			note += "  ! served at once by " + strings.Join(auto, ", ") + " (selected by tags or methods)"
		}
		fmt.Fprintf(&b, "renamed: %s → %s%s\n", from, to, note)
	}
	for _, c := range d.Changed {
		fmt.Fprintf(&b, "~ %s  %s%s\n", tui.Safe(string(c.Key)), strings.Join(c.What, ", "), served(c))
		if len(d.Listed[c.Key]) > 0 && c.New != nil {
			for _, what := range c.What {
				if what == "description" {
					fmt.Fprintf(&b, "    new description: %s\n", tui.Safe(c.New.Description))
				}
			}
		}
	}
	for _, r := range d.Removed {
		note := ""
		if listed := d.Listed[r.Key]; len(listed) > 0 {
			note = "  (listed in " + strings.Join(listed, ", ") + "; overrides kept)"
		}
		fmt.Fprintf(&b, "- %s%s\n", tui.Safe(string(r.Key)), note)
	}
	for _, fe := range d.FieldErrors {
		fmt.Fprintf(&b, "! %s  response_fields in toolset %s no longer compile: %s (serve refuses that toolset until you fix it with plugit edit --toolset %s)\n",
			tui.Safe(string(fe.Key)), tui.Safe(fe.Toolset), tui.Safe(fe.Err), tui.Safe(fe.Toolset))
	}
	if lintNote != "" {
		fmt.Fprintf(&b, "\n✗ %s\n", lintNote)
		n := 0
		for _, f := range findings {
			if f.Severity == "error" && n < 5 {
				fmt.Fprintf(&b, "  %s %s: %s\n", f.Rule, f.Tool, tui.Safe(f.Message))
				n++
			}
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}
