package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
)

// InputFrom maps cfg to lint's neutral input: tools as parsed, hidden the
// parameters plugit fills itself, uns the manifest's unsupported operations.
func InputFrom(cfg config.API, tools []model.Tool, hidden []string, uns []model.UnsupportedOp) core.LintInput {
	sel := make(map[string]core.Selection, len(cfg.Toolsets))
	for name, ts := range cfg.Toolsets {
		sel[name] = ts.Selection()
	}
	return core.LintInput{
		Tools: tools, Selection: sel, Prefix: cfg.Prefix, Mode: core.Mode(cfg.PolicyMode()),
		HasCredential: sendsSecrets(cfg), Endpoint: cfg.Endpoint, AllowInsecure: cfg.Network.AllowInsecure,
		Ignore: cfg.Lint.Ignore, Hidden: hidden, Unsupported: uns,
	}
}

// sendsSecrets reports whether calls carry credentials: auth is set, or a
// fixed value is an env: or keyring: reference (L011).
func sendsSecrets(a config.API) bool {
	if a.Auth.Type != "" && a.Auth.Type != config.AuthNone {
		return true
	}
	for _, f := range a.Fixed {
		if strings.HasPrefix(f.Value, "env:") || strings.HasPrefix(f.Value, "keyring:") {
			return true
		}
	}
	return false
}

type exitCodeError struct {
	code int
	err  error
}

func (e exitCodeError) Error() string { return e.err.Error() }
func (e exitCodeError) Unwrap() error { return e.err }

// usageError marks a command-line mistake: exit code 2.
func usageError(err error) error { return exitCodeError{code: 2, err: err} }

type lintSettings struct {
	toolset string
	asJSON  bool
	out     io.Writer
	stderr  io.Writer
	parse   parseFunc
	info    BuildInfo
}

func newLintCmd(g *globalFlags, info BuildInfo) *cobra.Command {
	var s lintSettings
	cmd := &cobra.Command{
		Use:   "lint <name>",
		Short: "Check a saved API's toolsets for quality and safety problems",
		Long: `Check a saved API's toolsets for quality and safety problems (rules
L001-L019): missing descriptions, name clashes, oversized schemas, text
aimed at the model (hidden characters, injected instructions, credentials),
policy overrides that do nothing, and credentials sent over plain http.

Exit codes: 0 clean or warnings only, 1 errors found, 2 usage error.`,
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.ExactArgs(1)(cmd, args); err != nil {
				return usageError(err)
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := g.paths()
			if err != nil {
				return err
			}
			s.out, s.stderr, s.parse, s.info = cmd.OutOrStdout(), cmd.ErrOrStderr(), core.Load, info
			return lintAPI(cmd.Context(), p, args[0], s)
		},
	}
	cmd.Flags().StringVar(&s.toolset, "toolset", "", "lint only this toolset (default: all)")
	cmd.Flags().BoolVar(&s.asJSON, "json", false, "machine-readable output (for CI)")
	return cmd
}

type lintReport struct {
	API      string         `json:"api"`
	Findings []core.Finding `json:"findings"`
	Summary  lintSummary    `json:"summary"`
	Ignored  int            `json:"ignored"`
}

// lintSummary counts findings by severity.
type lintSummary struct {
	Errors   int `json:"errors"`
	Warnings int `json:"warnings"`
	Infos    int `json:"infos"`
}

func summarize(fs []core.Finding) lintSummary {
	var s lintSummary
	for _, f := range fs {
		switch f.Severity {
		case "error":
			s.Errors++
		case "warn":
			s.Warnings++
		default:
			s.Infos++
		}
	}
	return s
}

func lintAPI(ctx context.Context, p config.Paths, name string, s lintSettings) error {
	cfg, err := config.LoadAPI(p, name)
	if err != nil {
		return err
	}
	if s.toolset != "" {
		if _, ok := cfg.Toolsets[s.toolset]; !ok {
			return usageError(fmt.Errorf("API %s has no toolset %q (it has: %s)", name, s.toolset,
				strings.Join(slices.Sorted(maps.Keys(cfg.Toolsets)), ", ")))
		}
	}
	logger := slog.New(slog.NewTextHandler(s.stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	m, err := loadManifest(ctx, p, cfg, runDeps{parse: s.parse, info: s.info}, logger)
	if err != nil {
		return err
	}
	fs, ignored := core.Lint(InputFrom(*cfg, m.Tools, hiddenParams(cfg.Auth, cfg.Fixed), m.Unsupported))
	if s.toolset != "" {
		fs = slices.DeleteFunc(fs, func(f core.Finding) bool { return f.Toolset != "" && f.Toolset != s.toolset })
	}
	sum := summarize(fs)

	if s.asJSON {
		enc := json.NewEncoder(s.out)
		enc.SetIndent("", "  ")
		if fs == nil {
			fs = []core.Finding{}
		}
		if err := enc.Encode(lintReport{API: name, Findings: fs, Summary: sum, Ignored: ignored}); err != nil {
			return err
		}
	} else if err := printFindings(s.out, name, fs, sum, ignored); err != nil {
		return err
	}
	if sum.Errors > 0 {
		return exitCodeError{code: 1, err: fmt.Errorf("lint found %s", plural(sum.Errors, "error"))}
	}
	return nil
}

func printFindings(w io.Writer, name string, fs []core.Finding, sum lintSummary, ignored int) error {
	marks := map[string]string{"error": "✗", "warn": "!", "info": "·"}
	for _, f := range fs {
		where := ""
		if f.Toolset != "" {
			where = "[" + f.Toolset + "] "
		}
		if f.Tool != "" {
			where += fmt.Sprintf("%s (%s): ", safeName(f.Name), f.Tool)
		}
		if _, err := fmt.Fprintf(w, "%s %-5s %s  %s%s\n", marks[f.Severity], f.Severity, f.Rule, where, f.Message); err != nil {
			return err
		}
	}
	if len(fs) > 0 {
		if _, err := fmt.Fprintln(w); err != nil {
			return err
		}
	}
	note := ""
	if ignored > 0 {
		note = fmt.Sprintf(" (%d ignored by lint.ignore or lint_ignore)", ignored)
	}
	_, err := fmt.Fprintf(w, "%s: %s, %s, %d info%s\n", name, plural(sum.Errors, "error"), plural(sum.Warnings, "warning"), sum.Infos, note)
	return err
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
