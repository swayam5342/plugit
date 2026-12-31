package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
)

// active is a saved API's toolset, ready to serve: the server config with
// every secret resolved, and what try needs to show calls.
type active struct {
	cfg     *config.API
	toolset string
	server  core.ServerConfig
	hidden  []string // credential and fixed parameter names, hidden from the model
	secrets []string // the resolved secret values, masked in what try shows
}

// redact masks a's secrets in text plugit shows.
func (a *active) redact(s string) string { return core.Redact(s, a.secrets) }

// loadActive loads plugit.yaml, the manifest (from cache when fresh), the
// toolset and the credentials. Shared by serve and try.
func loadActive(ctx context.Context, s serveSettings, d runDeps, logger *slog.Logger) (*active, error) {
	cfg, err := config.LoadAPI(s.paths, s.name)
	if err != nil {
		return nil, err
	}
	tsName := cmp.Or(s.toolset, defaultToolset)
	ts, ok := cfg.Toolsets[tsName]
	if !ok {
		return nil, fmt.Errorf("API %s has no toolset %q (it has: %s)", cfg.Name, tsName,
			strings.Join(slices.Sorted(maps.Keys(cfg.Toolsets)), ", "))
	}

	m, err := loadManifest(ctx, s.paths, cfg, d, logger)
	if err != nil {
		return nil, err
	}
	sel, err := core.Select(m, ts.Selection(), cfg.Prefix)
	if err != nil {
		return nil, fmt.Errorf("toolset %q: %w", tsName, err)
	}
	if missing := sel.Missing(); len(missing) > 0 {
		keys := make([]string, 0, len(missing))
		for _, k := range missing {
			keys = append(keys, string(k))
		}
		logger.Warn("toolset lists operations the spec no longer has", "toolset", tsName, "missing", strings.Join(keys, ", "))
	}
	if len(sel.Tools()) == 0 {
		return nil, fmt.Errorf("toolset %q selects no tools: add operations with `plugit edit %s`", tsName, cfg.Name)
	}
	// Refuse an unbuilt protocol before any secret is resolved: no keyring
	// prompt and no missing-secret error ahead of "needs a newer plugit".
	if err := core.CheckProtocol(m.Protocol); err != nil {
		return nil, err
	}
	r, err := resolveAPI(cfg, d.resolver, d, s.paths, logger)
	if err != nil {
		return nil, err
	}
	return &active{
		cfg:     cfg,
		toolset: tsName,
		server: core.ServerConfig{
			Name: "plugit-" + cfg.Name, Version: d.info.withDefaults().Version, API: cfg.Name, Toolset: tsName,
			Manifest: m, Selected: sel, Mode: core.Mode(cfg.PolicyMode()), Endpoint: cfg.Endpoint,
			Credentials: r.creds, Fixed: r.fixed,
			Network: core.NetworkOptions{AllowPrivate: cfg.Network.AllowPrivate, AllowInsecure: cfg.Network.AllowInsecure,
				Timeout: cfg.Network.Timeout, MaxResponseBytes: cfg.Network.MaxResponseBytes},
			RateLimit: cfg.Policy.RateLimit, LogArgs: string(cfg.Log.Args), LogPreview: cfg.Log.ResponsePreview, Logger: logger,
		},
		hidden:  r.hidden,
		secrets: r.secrets,
	}, nil
}

// snapshotError is a spec snapshot that is missing or doesn't parse. sync
// rebuilds it.
type snapshotError struct{ error }

func (e snapshotError) Unwrap() error { return e.error }

// loadManifest returns the parsed spec snapshot, from manifest.json when it
// was built from this snapshot, config and plugit build. Otherwise it parses
// the snapshot once in the isolate child (with cfg.ParseRequest(), the
// request the cache key is derived from) and rewrites the cache (SPEC §3.6).
func loadManifest(ctx context.Context, p config.Paths, cfg *config.API, d runDeps, logger *slog.Logger) (*model.Manifest, error) {
	snapPath, err := p.SpecSnapshot(cfg.Name)
	if err != nil {
		return nil, err
	}
	data, sum, err := config.ReadSnapshot(snapPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, snapshotError{fmt.Errorf("API %s has no spec snapshot (%s); run `plugit sync %s`", cfg.Name, snapPath, cfg.Name)}
	}
	if err != nil {
		return nil, err
	}
	cachePath, err := p.Manifest(cfg.Name)
	if err != nil {
		return nil, err
	}
	key, err := cfg.CacheKey(sum, parserID(d.info))
	if err != nil {
		return nil, fmt.Errorf("computing the manifest cache key: %w", err)
	}
	m, err := config.ReadManifest(cachePath, key)
	if err == nil {
		return checkProtocol(cfg, m)
	}
	if !errors.Is(err, os.ErrNotExist) {
		logger.Info("re-parsing the spec snapshot", "reason", err.Error())
	}
	res, err := d.parse(ctx, data, cfg.ParseRequest())
	if harStale(err) {
		return nil, harStaleError{name: cfg.Name, err: err}
	}
	if err != nil {
		return nil, snapshotError{fmt.Errorf("parsing %s: %w; `plugit sync %s` rebuilds it", snapPath, err, cfg.Name)}
	}
	m = res.Manifest
	if err := config.WriteManifest(cachePath, key, m); err != nil {
		logger.Warn("could not write the manifest cache; the next start will parse again", "error", err.Error())
	}
	return checkProtocol(cfg, m)
}

// checkProtocol rejects a config whose protocol disagrees with the manifest
// it is paired with (a hand edit, or a sync whose source changed format).
func checkProtocol(cfg *config.API, m *model.Manifest) (*model.Manifest, error) {
	want := cfg.Protocol
	if want == "" {
		want = string(model.REST)
	}
	got := string(m.Protocol)
	if got == "" {
		got = string(model.REST) // a manifest with no protocol predates the field; it is REST
	}
	if want != got {
		return nil, fmt.Errorf("config protocol %q does not match the %q manifest; re-run `plugit sync %s`", want, got, cfg.Name)
	}
	return m, nil
}

// parserID identifies the plugit build that parses, so an upgrade
// invalidates the cache. Development builds share a version string, so the
// executable's size and modification time are included too.
func parserID(info BuildInfo) string {
	info = info.withDefaults()
	id := info.Version + "+" + info.Commit
	if exe, err := os.Executable(); err == nil {
		if fi, err := os.Stat(exe); err == nil {
			id += "+" + strconv.FormatInt(fi.Size(), 10) + "." + strconv.FormatInt(fi.ModTime().UnixNano(), 10)
		}
	}
	return id
}
