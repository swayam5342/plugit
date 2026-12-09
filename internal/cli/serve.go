package cli

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/secrets"
	"github.com/swayam5342/plugit/internal/store"
)

const defaultToolset = "default"

type serveSettings struct {
	paths    config.Paths
	name     string
	toolset  string
	http     string
	newToken bool
	ready    func(string)
}

func newServeCmd(g *globalFlags, info BuildInfo) *cobra.Command {
	var toolset, httpAddr string
	var newToken bool
	cmd := &cobra.Command{
		Use:   "serve <name>",
		Short: "Serve a saved API as MCP tools on stdio (run by the MCP client)",
		Long: `Serve a saved API's active toolset as MCP tools on stdio.

MCP clients run this command; stdout carries JSON-RPC and logs go to stderr.
Credentials come from the keyring or environment variables named in
plugit.yaml, never from the client config.

--http ADDR serves Streamable HTTP instead, on loopback only (":8931" is
127.0.0.1:8931), at http://ADDR/mcp. Every request needs the header
"Authorization: Bearer <token>"; the token is generated once and kept in an
owner-only file (its path is printed, the token never is); --new-token
replaces it. Browser requests from non-loopback origins are refused.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := g.paths()
			if err != nil {
				return err
			}
			return serveAPI(cmd.Context(), serveSettings{paths: p, name: args[0], toolset: toolset, http: httpAddr, newToken: newToken}, runDeps{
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
	cmd.Flags().StringVar(&toolset, "toolset", defaultToolset, "toolset to serve")
	cmd.Flags().StringVar(&httpAddr, "http", "", "serve Streamable HTTP on this loopback address (e.g. :8931) instead of stdio")
	cmd.Flags().BoolVar(&newToken, "new-token", false, "with --http, replace the stored token")
	return cmd
}

// serveAPI loads a saved API and serves it. It returns before serving on any
// setup error. Nothing here writes to stdout: it carries JSON-RPC.
func serveAPI(ctx context.Context, s serveSettings, d runDeps) error {
	if s.http != "" {
		if _, err := core.ListenAddr(s.http); err != nil {
			return err
		}
	}
	logger := slog.New(slog.NewTextHandler(d.stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	a, err := loadActive(ctx, s, d, logger)
	if err != nil {
		return err
	}
	rec := &laterRecorder{}
	a.server.Recorder = rec
	srv, err := newServer(ctx, a)
	if err != nil {
		return err
	}
	defer func() { _ = srv.Close() }()
	var closeLog func()
	rec.Recorder, closeLog = openCallLog(ctx, s.paths, a.cfg, logger)
	defer closeLog()
	tools, overrides := a.server.Selected.Tools(), a.cfg.Toolsets[a.toolset].Tools
	listed := 0
	for _, t := range tools {
		if core.ModeLists(t.Safety, a.cfg.PolicyMode()) && overrides[string(t.Key)].Policy != "deny" {
			listed++
		}
	}
	logger.Info("plugit serve serving",
		"api", a.cfg.Name, "toolset", a.toolset, "selected", len(tools), "listed", listed, "mode", a.cfg.Policy.Mode,
		"endpoint", a.cfg.Endpoint)
	if r := a.cfg.Policy.RateLimit; r != "" {
		logger.Info("rate limit", "rate_limit", r, "scope", "this serve process")
	}
	if s.http == "" {
		return srv.ServeStdio(ctx, d.stdin, d.stdout)
	}
	token, tokenPath, err := httpToken(s.paths, a.cfg.Name, s.newToken)
	if err != nil {
		return err
	}
	return srv.ServeLoopback(ctx, s.http, token, func(endpoint string) {
		logger.Info("plugit serve listening (Streamable HTTP)", "url", endpoint, "token_file", tokenPath,
			"header", "Authorization: Bearer <contents of token_file>")
		if s.ready != nil {
			s.ready(endpoint)
		}
	})
}

// httpToken returns the API's HTTP transport token, creating it (32
// random bytes, base64url) on first use or with rotate. The file is
// owner-only and written atomically.
func httpToken(p config.Paths, name string, rotate bool) (token, path string, err error) {
	path, err = p.HTTPToken(name)
	if err != nil {
		return "", "", err
	}
	if !rotate {
		if b, err := os.ReadFile(path); err == nil { // #nosec G304 -- plugit's own token file
			if t := strings.TrimSpace(string(b)); len(t) >= 32 && len(t) <= 256 {
				return t, path, nil
			}
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	if err := config.EnsureDir(filepath.Dir(path)); err != nil {
		return "", "", err
	}
	if err := config.WriteFileAtomic(path, []byte(token+"\n")); err != nil {
		return "", "", err
	}
	return token, path, nil
}

// openCallLog opens the call log, prunes the API's calls older than
// log.retention and starts a background recorder. The log is best effort:
// if it can't be opened, serve still runs and says so on stderr (and the
// recorder is nil).
func openCallLog(ctx context.Context, p config.Paths, cfg *config.API, logger *slog.Logger) (core.Recorder, func()) {
	db, err := store.Open(ctx, p.DB())
	if err != nil {
		logger.Warn("call log unavailable; calls won't be recorded", "err", err)
		return nil, func() {}
	}
	if n, err := db.Prune(ctx, cfg.Name, time.Now().Add(-cfg.RetentionPeriod())); err != nil {
		logger.Warn("pruning the call log failed", "err", err)
	} else if n > 0 {
		logger.Info("pruned old calls from the call log", "removed", n, "retention", cfg.RetentionPeriod().String())
	}
	rec := store.NewRecorder(db, 256, func(err error) { logger.Warn("recording a call failed", "err", err) })
	return rec, func() {
		rec.Close()
		if n := rec.Dropped(); n > 0 {
			logger.Warn("calls not recorded because the call log fell behind", "dropped", n)
		}
		_ = db.Close()
	}
}

// resolved is an API's credential and fixed params with their secrets
// resolved: the names plugit fills (hidden from the model) and the secret
// values (masked in what plugit shows).
type resolved struct {
	creds   core.CredentialSource // nil: no credential
	fixed   []core.Fixed
	hidden  []string
	secrets []string
}

// resolveAPI resolves cfg's credential, then its fixed params. p locates
// the OAuth lock file; logger gets OAuth warnings.
func resolveAPI(cfg *config.API, res *secrets.Resolver, d runDeps, p config.Paths, logger *slog.Logger) (resolved, error) {
	creds, hidden, secretValues, err := buildCredential(cfg, res, d, p, logger)
	if err != nil {
		return resolved{}, err
	}
	r := resolved{creds: creds, hidden: hidden, secrets: secretValues}
	for i, f := range cfg.Fixed {
		ref, err := secrets.ParseRef(f.Value)
		if err != nil {
			return resolved{}, fmt.Errorf("fixed[%d].value: %w", i, err)
		}
		v, err := res.Resolve(ref)
		if err != nil {
			return resolved{}, fmt.Errorf("fixed %s: %w", f.Name, err)
		}
		r.fixed = append(r.fixed, core.Fixed{Name: f.Name, In: f.In, Value: v, Secret: ref.IsSecret()})
		r.hidden = append(r.hidden, f.Name)
		if ref.IsSecret() {
			r.secrets = append(r.secrets, v)
		}
	}
	return r, nil
}

// staticCreds is a credential resolved once.
type staticCreds core.Credential

func (c staticCreds) Credential(context.Context) (core.Credential, error) {
	return core.Credential(c), nil
}

// buildCredential resolves the configured credential. It returns the names
// to hide from the model and to redact by name, and the secret values. p
// locates the OAuth lock file; logger gets OAuth warnings.
func buildCredential(cfg *config.API, res *secrets.Resolver, d runDeps, p config.Paths, logger *slog.Logger) (core.CredentialSource, []string, []string, error) {
	a := cfg.Auth
	switch a.Type {
	case config.AuthNone:
		return nil, nil, nil, nil
	case config.AuthOAuth2:
		oc, err := oauthConfig(cfg, res)
		if err != nil {
			return nil, nil, nil, err
		}
		if oc.Store, err = refreshStore(p, cfg, res.Keyring, d.keyring); err != nil {
			return nil, nil, nil, err
		}
		oc.Logger = logger
		return core.OAuthCredentials(oc), nil, []string{oc.ClientSecret}, nil
	}
	ref, err := secrets.ParseSecretRef(a.Secret)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("auth.secret: %w", err)
	}
	v, err := res.Resolve(ref)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("auth.secret: %w", err)
	}
	var hidden []string
	switch a.Type {
	case config.AuthHeader:
		hidden = append(hidden, a.Header)
	case config.AuthQuery:
		hidden = append(hidden, a.Param)
	}
	return staticCreds{Type: string(a.Type), Header: a.Header, Param: a.Param, Secret: v}, hidden, []string{v}, nil
}

// newServer is core.NewServer for a's API, with the hint to fix broken
// response_fields in plugit's own terms.
func newServer(ctx context.Context, a *active) (*core.Server, error) {
	srv, err := core.NewServer(ctx, a.server)
	if errors.Is(err, core.ErrResponseFields) {
		return nil, fmt.Errorf("%w; fix them with `plugit edit %s --toolset %s`", err, a.cfg.Name, a.toolset)
	}
	return srv, err
}

// laterRecorder forwards to the call log, which serve opens only once the
// server is built (a refused serve never opens or prunes it).
type laterRecorder struct{ core.Recorder }

func (r *laterRecorder) Record(c core.CallRecord) {
	if r.Recorder != nil {
		r.Recorder.Record(c)
	}
}
