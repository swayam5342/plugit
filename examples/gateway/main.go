// Command gateway is an example of embedding plugit's core package: one
// HTTP server that serves a separate, isolated MCP server per tenant at
// /{tenant}/mcp. It has no authentication or TLS: put it behind a proxy
// that adds them (see README.md).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/swayam5342/plugit/core"
)

// tenantFile is one tenant in the -config file. Secrets never go in the
// file: token_env names the environment variable that holds the bearer
// token.
type tenantFile struct {
	Spec      string    `json:"spec"`       // path to the API description
	Endpoint  string    `json:"endpoint"`   // the upstream base URL
	Mode      core.Mode `json:"mode"`       // "read-only" (also ""), "confirm-writes" or "full"
	RateLimit string    `json:"rate_limit"` // "N/sec", "N/min" or "N/hour"
	TokenEnv  string    `json:"token_env"`  // "" sends no credential
	Safety    []string  `json:"safety"`     // which tools to serve; empty is ["read-only"]
}

func main() {
	// The parse-child hook comes first: core.Load re-executes this program
	// to parse each untrusted spec.
	if core.IsParseChild() {
		os.Exit(core.RunParseChild())
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(logger); err != nil {
		logger.Error("gateway", "err", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on")
	config := flag.String("config", "tenants.json", "tenants file: name → {spec, endpoint, mode, rate_limit, token_env, safety}")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	tenants, err := readTenants(*config, logger)
	if err != nil {
		return err
	}
	g, err := New(ctx, tenants)
	if err != nil {
		return err
	}
	defer func() { _ = g.Close() }()

	srv := &http.Server{Addr: *addr, Handler: g, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	logger.Info("serving", "addr", *addr, "tenants", len(tenants))
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func readTenants(path string, logger *slog.Logger) (map[string]TenantConfig, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- the operator's own config file
	if err != nil {
		return nil, err
	}
	var files map[string]tenantFile
	if err := json.Unmarshal(b, &files); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	tenants := make(map[string]TenantConfig, len(files))
	for name, f := range files {
		spec, err := os.ReadFile(f.Spec) // #nosec G304 -- a spec path from the operator's config
		if err != nil {
			return nil, fmt.Errorf("tenant %q: %w", name, err)
		}
		safety := f.Safety
		if len(safety) == 0 {
			safety = []string{"read-only"}
		}
		var creds core.CredentialSource
		if f.TokenEnv != "" {
			creds = envToken(f.TokenEnv)
		}
		tenants[name] = TenantConfig{
			Spec:   spec,
			Select: core.Selection{Safety: safety},
			Server: core.ServerConfig{
				Name: "gateway-" + name, Version: "example", Endpoint: f.Endpoint, Mode: f.Mode,
				RateLimit: f.RateLimit, Credentials: creds, Recorder: logRecorder{logger.With("tenant", name)},
				Logger: logger.With("tenant", name),
			},
		}
	}
	return tenants, nil
}

// envToken is a bearer token read from an environment variable.
type envToken string

func (e envToken) Credential(context.Context) (core.Credential, error) {
	v := os.Getenv(string(e))
	if v == "" {
		return core.Credential{}, fmt.Errorf("environment variable %s is not set", string(e))
	}
	return core.Credential{Type: "bearer", Secret: v}, nil
}

// logRecorder logs each call; core has already redacted every field.
type logRecorder struct{ l *slog.Logger }

func (r logRecorder) Record(c core.CallRecord) {
	r.l.Info("call", "tool", c.Tool, "outcome", c.Outcome, "code", c.Code, "duration", c.Duration, "bytes", c.Bytes)
}
