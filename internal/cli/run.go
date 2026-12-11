package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/secrets"
)

type runFlags struct {
	spec, baseURL, prefix, mode string
	headers, fixed              []string
	tags, methods, paths        []string
	maxTools                    int
	timeout                     time.Duration
	allowPrivate, allowInsecure bool
	format                      string
	introspect                  bool
}

// parseFunc parses untrusted source bytes in the isolate child (core.Load;
// tests substitute counting or failing fakes). o.Format names the format to
// use, skipping detection; "" detects.
type parseFunc func(ctx context.Context, data []byte, o core.LoadOptions) (core.LoadResult, error)

type runDeps struct {
	stdin    io.Reader // the MCP client's JSON-RPC, for serve and run
	stdout   io.Writer // JSON-RPC only: nothing else is ever written here
	stderr   io.Writer
	resolver *secrets.Resolver
	keyring  keyringSetter
	parse    parseFunc
	info     BuildInfo
}

func newRunCmd(info BuildInfo) *cobra.Command {
	var f runFlags
	cmd := &cobra.Command{
		Use:   "run <spec-url|file|graphql-endpoint>",
		Short: "Serve a spec as MCP tools on stdio, with no setup (read-only by default)",
		Long: `Serve a spec's operations as MCP tools on stdio, without saving anything.

Settings come from flags, then PLUGIT_* environment variables (PLUGIT_SPEC,
PLUGIT_ENDPOINT, PLUGIT_PREFIX, PLUGIT_MODE, PLUGIT_TAGS, PLUGIT_METHODS,
PLUGIT_PATHS, PLUGIT_MAX_TOOLS, PLUGIT_TIMEOUT, PLUGIT_ALLOW_PRIVATE,
PLUGIT_ALLOW_INSECURE, PLUGIT_FORMAT, PLUGIT_INTROSPECT,
PLUGIT_HEADER, PLUGIT_FIXED), then defaults.

A HAR capture with requests to one API origin starts as is; with several,
--endpoint picks the API (its origin plus any base path).

--introspect treats the URL as a GraphQL endpoint: the standard
introspection query is POSTed there instead of reading a schema file. For
GraphQL the Authorization --header, if one is given, is the credential,
sent only to the endpoint; otherwise the first --header is.

Secrets in --header and --fixed must be env: or keyring: references; put the
real value in the MCP client's env block. When any credential is configured,
--endpoint is required: a spec's servers entry is never trusted with it.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				f.spec = args[0]
			}
			changed := map[string]bool{}
			for _, n := range []string{"endpoint", "prefix", "mode", "header", "fixed", "tags", "methods", "paths", "max-tools", "timeout", "allow-private", "allow-insecure", "format", "introspect"} {
				changed[n] = cmd.Flags().Changed(n)
			}
			s, err := resolveRunSettings(f, changed, os.LookupEnv)
			if err != nil {
				return err
			}
			return runServe(cmd.Context(), s, runDeps{
				stdin:    cmd.InOrStdin(),
				stdout:   cmd.OutOrStdout(),
				stderr:   cmd.ErrOrStderr(),
				resolver: secrets.NewResolver(),
				keyring:  secrets.OSKeyring{},
				parse:    core.Load,
				info:     info,
			})
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.baseURL, "endpoint", "", "pinned API base URL (required when the spec has no single absolute server, or when credentials are set)")
	fl.StringVar(&f.prefix, "prefix", "", "tool name prefix, e.g. pets -> pets_listPets")
	fl.StringVar(&f.mode, "mode", defaultMode, "policy mode: read-only, confirm-writes or full")
	fl.StringArrayVar(&f.headers, "header", nil, "credential header Name=env:VAR or Name=keyring:service/key (repeatable)")
	fl.StringArrayVar(&f.fixed, "fixed", nil, "fixed hidden parameter name=literal:V, name=env:VAR or name=keyring:service/key (repeatable)")
	fl.StringSliceVar(&f.tags, "tags", nil, "only operations with one of these tags")
	fl.StringSliceVar(&f.methods, "methods", nil, "only these HTTP methods")
	fl.StringSliceVar(&f.paths, "paths", nil, "only these path prefixes or globs, e.g. /pets or /pets/*")
	fl.IntVar(&f.maxTools, "max-tools", defaultMaxTools, "refuse to start if more tools than this are selected")
	fl.DurationVar(&f.timeout, "timeout", config.DefaultTimeout, "per-request timeout")
	fl.BoolVar(&f.allowPrivate, "allow-private", false, "allow loopback and private-network addresses (spec fetch and API calls)")
	fl.StringVar(&f.format, "format", "", "source format, skipping detection: openapi, postman, har, graphql-sdl or graphql-introspection")
	fl.BoolVar(&f.introspect, "introspect", false, "GraphQL: the URL is the endpoint; fetch the schema there by introspection")
	fl.BoolVar(&f.allowInsecure, "allow-insecure", false, "accept what plugit otherwise refuses: credentials over plain http to a remote host, and spec paths with spaces, '..' or backslashes")
	return cmd
}

// runHeaderFlags parses run's --header flags, refusing an auth or hop-by-hop
// header other than the Authorization credential: plugit sets those.
func runHeaderFlags(in []string) ([]credFlag, error) {
	headers, err := parseHeaderFlags(in)
	if err != nil {
		return nil, err
	}
	for _, h := range headers {
		if core.IsForbiddenHeader(h.name) && !strings.EqualFold(h.name, "Authorization") {
			return nil, fmt.Errorf("--header %s: plugit sets auth and hop-by-hop headers itself; send Authorization or the API's own header", h.name)
		}
	}
	return headers, nil
}

// runServe loads, selects and serves. It returns before serving on any
// setup error. Nothing here writes to stdout: it carries JSON-RPC.
func runServe(ctx context.Context, s runSettings, d runDeps) error {
	headers, err := runHeaderFlags(s.headers)
	if err != nil {
		return err
	}
	fixedFlags, err := parseFixedFlags(s.fixed)
	if err != nil {
		return err
	}
	credentials := len(headers) > 0 || slices.ContainsFunc(fixedFlags, func(c credFlag) bool { return c.ref.IsSecret() })
	userAgent := "plugit/" + d.info.withDefaults().Version
	network := core.NetworkOptions{AllowPrivate: s.allowPrivate, AllowInsecure: s.allowInsecure}
	// No config exists: the parse request comes from the flags.
	req := core.LoadOptions{Format: s.format, Prefix: s.prefix, AllowUnsafePaths: s.allowInsecure, Endpoint: s.baseURL}
	checkTransport := func(u *url.URL) error {
		if !credentials {
			return nil
		}
		if err := config.CheckCredentialTransport(u.String(), s.allowInsecure); err != nil {
			return fmt.Errorf("--endpoint %w; to send it over http anyway, pass --allow-insecure", err)
		}
		return nil
	}

	var (
		m       *model.Manifest
		baseURL *url.URL
		creds   resolved
	)
	if s.introspect {
		// The URL is the GraphQL endpoint: pin it, then send the introspection
		// query there with the credentials.
		if s.format != "" && s.format != formatIntrospection {
			return fmt.Errorf("--introspect reads an introspection result; --format %s doesn't apply", core.CleanText(s.format, 40))
		}
		if baseURL, err = introspectEndpoint(s.spec, s.baseURL); err != nil {
			return err
		}
		if err := checkTransport(baseURL); err != nil {
			return err
		}
		if creds, err = resolveRunCredentials(headers, fixedFlags, d.resolver); err != nil {
			return err
		}
		raw, err := introspect(ctx, baseURL, creds, userAgent, network, runIntrospectionHint)
		if err != nil {
			return err
		}
		req.Format, req.Endpoint = formatIntrospection, baseURL.String()
		res, err := d.parse(ctx, raw, req)
		if err != nil {
			return fmt.Errorf("introspection result from %s: %w", baseURL, err)
		}
		m = res.Manifest
	} else {
		if s.baseURL != "" {
			if _, err := validateBaseURL(s.baseURL, "--endpoint"); err != nil {
				return err
			}
		} else if credentials && harSource(s.spec, s.format) {
			// A capture's origins are never trusted with a credential.
			return errors.New("credentials are configured, so pass --endpoint explicitly: a capture's origins are not trusted to receive them")
		}
		data, _, err := fetchSource(ctx, s.spec, s.format, s.allowPrivate)
		if err != nil {
			return err
		}
		// A HAR capture's advice is for add; here stdout is JSON-RPC and
		// stderr is the log, so it is dropped.
		res, _, err := parseSource(ctx, d.parse, data, req, chooseRunEndpoint)
		if err != nil {
			return err
		}
		m = res.Manifest
		if baseURL, err = chooseBaseURL(s.baseURL, m.Endpoints, credentials); err != nil {
			return err
		}
		if err := checkTransport(baseURL); err != nil {
			return err
		}
	}
	// Refuse an unbuilt protocol before any secret is resolved: no keyring
	// prompt and no missing-secret error ahead of "needs a newer plugit".
	if err := core.CheckProtocol(m.Protocol); err != nil {
		return err
	}
	selected, err := selectTools(m.Tools, m.Protocol, s.mode, s.tags, s.methods, s.paths)
	if err != nil {
		return err
	}
	if err := checkToolCount(selected, s.maxTools); err != nil {
		return err
	}
	if !s.introspect {
		if creds, err = resolveRunCredentials(headers, fixedFlags, d.resolver); err != nil {
			return err
		}
	}
	keys := core.Selection{Tools: map[model.OpKey]core.Override{}}
	for _, t := range selected {
		keys.Tools[t.Key] = core.Override{}
	}
	sel, err := core.Select(m, keys, "")
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewTextHandler(d.stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	network.Timeout = s.timeout
	srv, err := core.NewServer(ctx, core.ServerConfig{
		Name: "plugit-run", Version: d.info.withDefaults().Version,
		Manifest: m, Selected: sel, Mode: core.Mode(s.mode), Endpoint: baseURL.String(),
		Credentials: creds.creds, Fixed: creds.fixed, Network: network, Logger: logger,
	})
	if err != nil {
		return err
	}
	defer func() { _ = srv.Close() }()
	logger.Info("plugit run serving",
		"tools", len(selected), "mode", s.mode, "endpoint", baseURL.String(),
		"spec", core.Redact(safeLocation(s.spec), creds.secrets), "warnings", len(m.Warnings))
	return srv.ServeStdio(ctx, d.stdin, d.stdout)
}

// resolveRunCredentials resolves --header and --fixed. The credential
// header (credentialHeader: Authorization if given, else the first) is the
// credential, as plugit add makes it: it is attached only to the pinned
// endpoint's origin (T8). Any other --header is a fixed header; --fixed
// values go to the query string (REST) or are variables (GraphQL).
func resolveRunCredentials(headers, fixedFlags []credFlag, res *secrets.Resolver) (resolved, error) {
	var rc resolved
	ci := credentialHeader(headers)
	for i, h := range headers {
		v, err := res.Resolve(h.ref)
		if err != nil {
			return rc, fmt.Errorf("--header %s: %w", h.name, err)
		}
		if i == ci {
			rc.creds = staticCreds{Type: string(config.AuthHeader), Header: h.name, Secret: v}
		} else {
			rc.fixed = append(rc.fixed, core.Fixed{Name: h.name, In: "header", Value: v, Secret: true})
		}
		rc.hidden = append(rc.hidden, h.name)
		rc.secrets = append(rc.secrets, v)
	}
	for _, f := range fixedFlags {
		v, err := res.Resolve(f.ref)
		if err != nil {
			return rc, fmt.Errorf("--fixed %s: %w", f.name, err)
		}
		rc.fixed = append(rc.fixed, core.Fixed{Name: f.name, Value: v, Secret: f.ref.IsSecret()})
		rc.hidden = append(rc.hidden, f.name)
		if f.ref.IsSecret() {
			rc.secrets = append(rc.secrets, v)
		}
	}
	return rc, nil
}

// safeLocation drops userinfo, query and fragment from URL locations.
func safeLocation(loc string) string {
	u, err := url.Parse(loc)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return loc
	}
	return (&url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path}).String()
}
