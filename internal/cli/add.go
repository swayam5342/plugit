package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/secrets"
	"github.com/swayam5342/plugit/internal/tui"
)

type addSettings struct {
	name, spec           string
	baseURL              string
	prefix               string
	mode                 string // a policy mode (core.CheckMode)
	allowPrivate         bool
	allowInsecure        bool
	timeout              time.Duration
	headers              []string
	fixed                []string
	fromRun              bool
	tags, methods, paths []string
	maxTools             int
	yes                  bool
	format               string // --format: skip detection
	introspect           bool   // --introspect: spec is the GraphQL endpoint
}

type pickResult struct {
	toolset config.Toolset
	mode    string
}

type pickInput struct {
	api      string
	tools    []model.Tool // as loaded; the picker prepares them with hidden
	hidden   []string     // fixed and credential parameter names
	prefix   string
	mode     string
	selected config.Toolset
	lint     func(config.Toolset) []core.Finding
}

type addDeps struct {
	paths   config.Paths
	out     io.Writer
	stderr  io.Writer
	confirm func(string) (bool, error)
	parse   parseFunc
	pick    func(context.Context, pickInput) (pickResult, error)
	info    BuildInfo
	// resolver resolves the credential for --introspect (nil: the real
	// environment and keyring).
	resolver *secrets.Resolver
}

func newAddCmd(g *globalFlags, info BuildInfo) *cobra.Command {
	var s addSettings
	var mode string
	cmd := &cobra.Command{
		Use:   "add <name> <spec-url|file|graphql-endpoint>",
		Short: "Save an API: fetch its spec, pin the base URL, pick tools",
		Long: `Fetch and parse a spec, confirm the base URL to pin, choose the tools in
the picker, and save apis/<name>/ (plugit.yaml, the spec snapshot and the
parsed manifest).

--from-run skips the picker and selects the way plugit run does, from
--mode, --tags, --methods and --paths, so a working plugit run command line
becomes a saved config by adding "add <name>" and --from-run.

Credentials are references only (--header Name=env:VAR, keyring:svc/key);
store a keyring value with plugit auth. The Authorization --header, if one
is given, is the credential, sent only to the pinned origin; otherwise the
first --header is. Any other --header is a fixed header.

--format NAME skips format detection (openapi, postman, graphql-sdl,
graphql-introspection). --introspect treats the URL as a GraphQL endpoint:
it is pinned, and the standard introspection query is POSTed there (with
the credential) instead of reading a schema file.`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := g.paths()
			if err != nil {
				return err
			}
			s.name, s.spec = args[0], args[1]
			if err := core.CheckMode(core.Mode(mode)); err != nil {
				return err
			}
			s.mode = cmp.Or(mode, defaultMode) // --mode "" is the default
			d := addDeps{
				paths:    p,
				out:      cmd.OutOrStdout(),
				stderr:   cmd.ErrOrStderr(),
				confirm:  terminalConfirm(cmd),
				parse:    core.Load,
				info:     info,
				resolver: secrets.NewResolver(),
			}
			if d.confirm != nil {
				d.pick = runPicker
			}
			return addAPI(cmd.Context(), s, d)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&s.baseURL, "endpoint", "", "API base URL to pin (default: the spec's server, after confirmation)")
	fl.StringVar(&s.prefix, "prefix", "", "tool name prefix, e.g. gh -> gh_listIssues")
	fl.StringVar(&mode, "mode", defaultMode, "policy mode: read-only, confirm-writes or full")
	fl.BoolVar(&s.allowPrivate, "allow-private", false, "allow loopback and private-network addresses")
	fl.BoolVar(&s.allowInsecure, "allow-insecure", false, "accept what plugit otherwise refuses: credentials over plain http to a remote host, and spec paths with spaces, '..' or backslashes")
	fl.DurationVar(&s.timeout, "timeout", config.DefaultTimeout, "per-request timeout")
	fl.StringArrayVar(&s.headers, "header", nil, "credential header Name=env:VAR or Name=keyring:service/key")
	fl.StringArrayVar(&s.fixed, "fixed", nil, "fixed hidden parameter name=literal:V, name=env:VAR or name=keyring:service/key")
	fl.BoolVar(&s.fromRun, "from-run", false, "select tools like plugit run (no picker)")
	fl.StringSliceVar(&s.tags, "tags", nil, "with --from-run: only operations with one of these tags")
	fl.StringSliceVar(&s.methods, "methods", nil, "with --from-run: only these HTTP methods")
	fl.StringSliceVar(&s.paths, "paths", nil, "with --from-run: only these path prefixes or globs")
	fl.IntVar(&s.maxTools, "max-tools", defaultMaxTools, "with --from-run: refuse more tools than this")
	fl.BoolVar(&s.yes, "yes", false, "pin the spec's server as the base URL without asking")
	fl.StringVar(&s.format, "format", "", "source format, skipping detection: openapi, postman, graphql-sdl or graphql-introspection")
	fl.BoolVar(&s.introspect, "introspect", false, "GraphQL: the URL is the endpoint; pin it and fetch the schema by introspection")
	return cmd
}

func addAPI(ctx context.Context, s addSettings, d addDeps) error {
	if err := config.ValidateAPIName(s.name); err != nil {
		return err
	}
	cfgPath, err := d.paths.APIConfig(s.name)
	if err != nil {
		return err
	}
	if _, err := os.Stat(cfgPath); err == nil {
		return fmt.Errorf("API %s already exists (%s): change it with `plugit edit %s`, or `plugit remove %s` first", s.name, cfgPath, s.name, s.name)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if !s.fromRun && d.pick == nil {
		return errors.New("the tool picker needs a terminal: use --from-run with --tags, --methods or --paths to select tools without it")
	}
	auth, fixed, err := credentialConfig(s.headers, s.fixed)
	if err != nil {
		return err
	}

	src, err := loadAddSource(ctx, s, d, auth, fixed)
	if err != nil {
		return err
	}
	m := src.m
	printManifestWarnings(d.stderr, m.Warnings)
	printAdvice(d.stderr, src.advice)
	baseURL := src.endpoint
	if baseURL == "" {
		if baseURL, err = pinBaseURL(s, m.Endpoints, d.confirm); err != nil {
			return err
		}
	}

	hidden := hiddenParams(auth, fixed)
	prepared := prepareAll(m.Tools, hidden)

	var ts config.Toolset
	mode := s.mode
	if s.fromRun {
		sel, err := selectTools(prepared, m.Protocol, s.mode, s.tags, s.methods, s.paths)
		if err != nil {
			return err
		}
		if err := checkToolCount(sel, s.maxTools); err != nil {
			return err
		}
		ts.Tools = map[string]config.ToolOverride{}
		for _, t := range sel {
			ts.Tools[string(t.Key)] = config.ToolOverride{}
		}
	} else {
		draft := config.API{Name: s.name, Endpoint: baseURL, Prefix: s.prefix, Auth: auth, Fixed: fixed, Policy: config.Policy{Mode: s.mode}}
		res, err := d.pick(ctx, pickInput{api: s.name, tools: m.Tools, hidden: hidden, prefix: s.prefix, mode: s.mode, selected: initialSelection(prepared, s.mode),
			lint: pickerLint(draft, defaultToolset, m.Tools)})
		if errors.Is(err, tui.ErrCancelled) {
			_, err := fmt.Fprintln(d.out, "Cancelled; nothing saved.")
			return err
		}
		if err != nil {
			return err
		}
		ts = res.toolset
		if res.mode != "" {
			mode = res.mode
		}
	}

	source := s.spec
	switch {
	case s.introspect:
		// Exactly the pinned endpoint, so sync recognizes the API as
		// introspected (safeLocation would drop a percent-escaped path).
		source = src.endpoint
	case !strings.HasPrefix(source, "http://") && !strings.HasPrefix(source, "https://"):
		if abs, err := filepath.Abs(source); err == nil {
			source = abs
		}
	default:
		source = safeLocation(source)
	}
	cfg := &config.API{
		Version:  config.CurrentVersion,
		Name:     s.name,
		Protocol: string(cmp.Or(m.Protocol, model.REST)),
		Source:   config.Source{URL: source, Format: m.Format, SHA256: src.sha256},
		Endpoint: baseURL,
		Prefix:   s.prefix,
		Fixed:    fixed,
		Network:  config.Network{AllowPrivate: s.allowPrivate, AllowInsecure: s.allowInsecure, Timeout: s.timeout},
		Auth:     auth,
		Policy:   config.Policy{Mode: mode},
		Toolsets: map[string]config.Toolset{defaultToolset: ts},
	}
	if cfg.Network.Timeout == 0 {
		cfg.Network.Timeout = config.DefaultTimeout
	}
	cfg.Network.MaxResponseBytes = config.DefaultMaxResponseBytes
	cfg.Log.Args = config.LogArgsRedacted
	active, err := core.Select(&model.Manifest{Tools: prepared}, ts.Selection(), s.prefix)
	if err != nil {
		return err
	}
	if len(active.Tools()) == 0 {
		return errors.New("no tools selected; nothing saved")
	}
	if _, err := config.MarshalAPI(cfg); err != nil {
		return err
	}
	if m, err = compileResponseFields(ctx, d.parse, cfg, src.snapshot, m, src.req, nil, d.stderr); err != nil {
		return err
	}

	if err := saveAPIFiles(d.paths, cfg, src.snapshot, m, parserID(d.info)); err != nil {
		return err
	}
	return printAddSummary(d.out, cfg, active, hidden)
}

// printManifestWarnings writes each manifest warning (an operation skipped,
// a construct ignored) to w as a "warning: " line, cleaned again since it
// carries spec text. add is the only command that shows them in full; lint
// reports the GraphQL ones that drop an operation as L013.
func printManifestWarnings(w io.Writer, warnings []string) {
	if w == nil {
		return
	}
	for _, msg := range warnings {
		_, _ = fmt.Fprintf(w, "warning: %s\n", core.CleanText(msg, maxWarningPrint))
	}
}

// printAdvice writes a parse's hints to w as "hint: " lines. They are
// printed only: never saved, never sent to the model.
func printAdvice(w io.Writer, advice []string) {
	for _, a := range advice {
		_, _ = fmt.Fprintf(w, "hint: %s\n", core.CleanText(a, 200))
	}
}

// maxWarningPrint caps one printed manifest warning (the builders cap them
// at 300 characters already).
const maxWarningPrint = 300

// addSource is a parsed source for add: the snapshot to save and its
// sha256, the manifest, and the endpoint when it is already pinned
// (--introspect).
type addSource struct {
	snapshot []byte
	sha256   string // of the raw input, so sync notices a new one
	m        *model.Manifest
	advice   []string
	endpoint string
	req      core.LoadOptions // the options m was parsed with
}

// loadAddSource loads and parses (in the isolate child) the source add
// saves. A spec file or URL is loaded with the spec loader and parsed with
// --format, or detected. With --introspect the URL is the GraphQL endpoint:
// it is pinned first, then the introspection query is sent there with the
// configured credential, and the raw result is parsed as
// graphql-introspection.
func loadAddSource(ctx context.Context, s addSettings, d addDeps, auth config.Auth, fixed []config.Fixed) (addSource, error) {
	// No config exists yet: the parse request comes from the flags.
	req := core.LoadOptions{Format: s.format, Prefix: s.prefix, AllowUnsafePaths: s.allowInsecure, Endpoint: s.baseURL}
	if !s.introspect {
		data, sum, err := core.FetchSpec(ctx, s.spec, core.NetworkOptions{AllowPrivate: s.allowPrivate})
		if err != nil {
			return addSource{}, err
		}
		res, err := d.parse(ctx, data, req)
		if err != nil {
			return addSource{}, err
		}
		return addSource{snapshot: res.SnapshotFor(data), sha256: sum, m: res.Manifest, advice: res.Advice, req: req}, nil
	}

	if s.format != "" && s.format != formatIntrospection {
		return addSource{}, fmt.Errorf("--introspect reads an introspection result; --format %s doesn't apply", core.CleanText(s.format, 40))
	}
	endpoint, err := introspectEndpoint(s.spec, s.baseURL)
	if err != nil {
		return addSource{}, err
	}
	draft := &config.API{Name: s.name, Endpoint: endpoint.String(), Auth: auth, Fixed: fixed,
		Network: config.Network{AllowPrivate: s.allowPrivate, AllowInsecure: s.allowInsecure}}
	raw, sum, err := introspectAPI(ctx, d.paths, draft, runDeps{resolver: d.resolver, info: d.info},
		slog.New(slog.NewTextHandler(d.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	if err != nil {
		return addSource{}, err
	}
	req.Format, req.Endpoint = formatIntrospection, endpoint.String()
	res, err := d.parse(ctx, raw, req)
	if err != nil {
		return addSource{}, fmt.Errorf("introspection result from %s: %w", endpoint, err)
	}
	return addSource{snapshot: res.SnapshotFor(raw), sha256: sum, m: res.Manifest, advice: res.Advice, endpoint: endpoint.String(), req: req}, nil
}

// compileResponseFields re-parses the snapshot in the isolate child with
// cfg.ParseRequest() when m was parsed with other options (used), so the
// saved manifest is the one cfg's cache key names; for GraphQL that compiles
// the toolsets' response_fields. Those that don't compile in a toolset being
// written (only, or every toolset when only is nil) are an error naming the
// toolset, tool and path; those in other toolsets are warnings on stderr,
// since serve refuses only those toolsets. When used is cfg's request, m is
// returned as is.
func compileResponseFields(ctx context.Context, parse parseFunc, cfg *config.API, snapshot []byte, m *model.Manifest,
	used core.LoadOptions, only []string, stderr io.Writer) (*model.Manifest, error) {
	req := cfg.ParseRequest()
	want, err := req.CacheKey()
	if err != nil {
		return nil, fmt.Errorf("encoding the parse request: %w", err)
	}
	got, err := used.CacheKey()
	if err != nil {
		return nil, fmt.Errorf("encoding the previous parse request: %w", err)
	}
	if want == got {
		return m, nil
	}
	res, err := parse(ctx, snapshot, req)
	if err != nil {
		return nil, err
	}
	m = res.Manifest
	if m.GraphQL == nil {
		return m, nil
	}
	var problems []string
	for _, ts := range slices.Sorted(maps.Keys(m.GraphQL.OverrideErrors)) {
		byKey := m.GraphQL.OverrideErrors[ts]
		for _, key := range slices.Sorted(maps.Keys(byKey)) {
			msg := fmt.Sprintf("toolset %q, tool %q: %s", ts, key, byKey[key])
			if only == nil || slices.Contains(only, ts) {
				problems = append(problems, msg)
			} else if stderr != nil {
				_, _ = fmt.Fprintf(stderr, "warning: response_fields don't compile against the schema (%s); serve refuses toolset %s until it's fixed\n", msg, ts)
			}
		}
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("response_fields don't compile against the schema (%s); nothing saved", strings.Join(problems, "; "))
	}
	return m, nil
}

// pickerLint lints a picker selection as toolset ts of api: that
// toolset's findings, not the API's own. tools are the manifest's tools as
// parsed (lint prepares them itself).
func pickerLint(api config.API, ts string, tools []model.Tool) func(config.Toolset) []core.Finding {
	base := InputFrom(api, tools, hiddenParams(api.Auth, api.Fixed), nil)
	return func(sel config.Toolset) []core.Finding {
		in := base
		in.Selection = map[string]core.Selection{ts: sel.Selection()}
		fs, _ := core.Lint(in)
		return slices.DeleteFunc(fs, func(f core.Finding) bool { return f.Toolset != ts })
	}
}

// saveAPIFiles writes the snapshot and manifest first and plugit.yaml last:
// its presence is what makes the API exist.
func saveAPIFiles(p config.Paths, cfg *config.API, snapshot []byte, m *model.Manifest, parser string) error {
	dir, err := p.APIDir(cfg.Name)
	if err != nil {
		return err
	}
	if err := config.EnsureDir(dir); err != nil {
		return err
	}
	snapPath, _ := p.SpecSnapshot(cfg.Name)
	if err := config.WriteFileAtomic(snapPath, snapshot); err != nil {
		return err
	}
	_, sum, err := config.ReadSnapshot(snapPath)
	if err != nil {
		return err
	}
	key, err := cfg.CacheKey(sum, parser)
	if err != nil {
		return fmt.Errorf("computing the manifest cache key: %w", err)
	}
	cachePath, _ := p.Manifest(cfg.Name)
	if err := config.WriteManifest(cachePath, key, m); err != nil {
		return err
	}
	return config.SaveAPI(p, cfg)
}

func printAddSummary(w io.Writer, cfg *config.API, active core.Selected, hidden []string) error {
	tools := active.Tools()
	writes := 0
	for _, t := range tools {
		if t.Safety != model.ReadOnly {
			writes++
		}
	}
	note := ""
	if writes > 0 && cfg.PolicyMode() == defaultMode {
		note = fmt.Sprintf(" (%d write tools are saved but not offered in read-only mode)", writes)
	}
	next := "  plugit install " + cfg.Name + "                         add it to Claude, Codex, Cursor, VS Code...\n"
	if cfg.Auth.Type != config.AuthNone && strings.HasPrefix(cfg.Auth.Secret, "keyring:") {
		next = "  plugit auth " + cfg.Name + "                          store the credential\n" + next
	}
	_, err := fmt.Fprintf(w, "Saved %s: %d tools, %s tokens, base URL %s%s.\n\nNext:\n%s  plugit try %s <tool>                       one test call\n",
		cfg.Name, len(tools), core.FormatTokens(core.EstimateTokens(active, hidden)), cfg.Endpoint, note, next, cfg.Name)
	return err
}

// initialSelection preselects everything the mode lists when that fits the
// default budget, and nothing otherwise (a 1,000-op spec starts empty).
func initialSelection(tools []model.Tool, mode string) config.Toolset {
	ts := config.Toolset{Tools: map[string]config.ToolOverride{}}
	var listable []model.Tool
	for _, t := range tools {
		if core.ModeLists(t.Safety, core.Mode(mode)) {
			listable = append(listable, t)
		}
	}
	if len(listable) > defaultMaxTools {
		return ts
	}
	for _, t := range listable {
		ts.Tools[string(t.Key)] = config.ToolOverride{}
	}
	return ts
}

// pinBaseURL picks the base URL to pin: --endpoint, or the spec's single
// server after the user confirms it (SPEC T3).
func pinBaseURL(s addSettings, servers []string, confirm func(string) (bool, error)) (string, error) {
	if s.baseURL != "" {
		u, err := validateBaseURL(s.baseURL, "--endpoint")
		if err != nil {
			return "", err
		}
		return u.String(), nil
	}
	u, err := chooseBaseURL("", servers, false)
	if err != nil {
		return "", err
	}
	if s.yes {
		return u.String(), nil
	}
	if confirm == nil {
		return "", fmt.Errorf("the spec's server is %s: confirm it with --yes, or pass --endpoint", u)
	}
	ok, err := confirm(fmt.Sprintf("Pin endpoint %s? Credentials will only ever be sent there.", u))
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("endpoint not confirmed: pass --endpoint to pin a different one")
	}
	return u.String(), nil
}

// credentialConfig turns --header and --fixed flags into config: the
// credential header (credentialHeader: Authorization if given, else the
// first) becomes the auth credential (SPEC §9 item 4), any others fixed
// headers.
func credentialConfig(headerFlags, fixedFlags []string) (config.Auth, []config.Fixed, error) {
	auth := config.Auth{Type: config.AuthNone}
	headers, err := parseHeaderFlags(headerFlags)
	if err != nil {
		return auth, nil, err
	}
	fixedRefs, err := parseFixedFlags(fixedFlags)
	if err != nil {
		return auth, nil, err
	}
	var fixed []config.Fixed
	ci := credentialHeader(headers)
	for i, h := range headers {
		if i == ci {
			auth = config.Auth{Type: config.AuthHeader, Header: h.name, Secret: h.ref.String()}
			continue
		}
		fixed = append(fixed, config.Fixed{Name: h.name, In: "header", Value: h.ref.String()})
	}
	for _, f := range fixedRefs {
		fixed = append(fixed, config.Fixed{Name: f.name, Value: f.ref.String()})
	}
	return auth, fixed, nil
}
