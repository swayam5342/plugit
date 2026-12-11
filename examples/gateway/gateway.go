package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/swayam5342/plugit/core"
)

// TenantConfig is one tenant: its API description, which tools it serves,
// and its server settings. Server.Credentials, Recorder and RateLimit are
// the tenant's own; Server.Manifest and Selected are filled in from Spec and
// Select, and Server.API defaults to the tenant's name.
type TenantConfig struct {
	Spec   []byte           // untrusted: parsed in the parse child unless Load.Trusted
	Load   core.LoadOptions // Prefix, Runner, …
	Select core.Selection
	Server core.ServerConfig
}

// Gateway serves each tenant's MCP server at /{tenant}/mcp. Like
// core.Server.Handler, it has no authentication or TLS of its own.
type Gateway struct {
	mux     *http.ServeMux
	servers []*core.Server
}

// tenantName is one lowercase URL path segment.
var tenantName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)

// New loads every tenant's spec and builds its server. Each tenant gets its
// own manifest, credential, recorder, rate limit and confirmation keys:
// nothing is shared between them. ctx bounds the servers' lifetime.
func New(ctx context.Context, tenants map[string]TenantConfig) (*Gateway, error) {
	g := &Gateway{mux: http.NewServeMux()}
	for name, tc := range tenants {
		srv, err := newTenant(ctx, name, tc)
		if err != nil {
			_ = g.Close()
			return nil, fmt.Errorf("tenant %q: %w", name, err)
		}
		g.servers = append(g.servers, srv)
		g.mux.Handle("/"+name+"/mcp", srv.Handler())
	}
	return g, nil
}

func newTenant(ctx context.Context, name string, tc TenantConfig) (*core.Server, error) {
	if !tenantName.MatchString(name) {
		return nil, errors.New("a tenant name is 1-63 of a-z, 0-9, _ and -, starting with a letter or digit")
	}
	res, err := core.Load(ctx, tc.Spec, tc.Load)
	if err != nil {
		return nil, fmt.Errorf("loading the spec: %w", err)
	}
	m := res.Manifest
	sel, err := core.Select(m, tc.Select, tc.Load.Prefix)
	if err != nil {
		return nil, fmt.Errorf("selecting tools: %w", err)
	}
	cfg := tc.Server
	cfg.Manifest, cfg.Selected = m, sel
	cfg.API = cmp.Or(cfg.API, name)
	return core.NewServer(ctx, cfg)
}

// ServeHTTP routes /{tenant}/mcp to that tenant's server.
func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) { g.mux.ServeHTTP(w, r) }

// Close stops every tenant's server.
func (g *Gateway) Close() error {
	for _, s := range g.servers {
		_ = s.Close()
	}
	return nil
}
