package core

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/swayam5342/plugit/core/internal/curate"
	"github.com/swayam5342/plugit/core/internal/httpx"
	"github.com/swayam5342/plugit/core/internal/jsonpick"
	"github.com/swayam5342/plugit/core/internal/mcpserver"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/internal/redact"
	"github.com/swayam5342/plugit/core/internal/schema"
	"github.com/swayam5342/plugit/core/model"
)

// ServerConfig configures a server. The zero value of every setting is the
// safe one; Manifest, Selected and Endpoint are required.
type ServerConfig struct {
	Name, Version string // the MCP server's name and version; the User-Agent is plugit/<Version>
	// API and Toolset name this server in each CallRecord; Toolset also
	// picks the GraphQL documents compiled from LoadOptions.ResponseFields.
	API, Toolset string
	Manifest     *model.Manifest
	Selected     Selected
	Mode         Mode   // "" is ModeReadOnly
	Endpoint     string // the upstream base URL; credentials go only to its origin
	Credentials  CredentialSource
	Fixed        []Fixed
	Network      NetworkOptions
	RateLimit    string // for the whole server: "N/sec", "N/min" or "N/hour"; "" is none
	Recorder     Recorder
	LogArgs      string           // how Recorder gets arguments: "redacted" (also ""), "none" or "full" (secrets still masked)
	LogPreview   bool             // Recorder gets the (redacted) result text
	Now          func() time.Time // only the write-confirmation clock (when a confirmation expires); nil is time.Now
	Logger       *slog.Logger     // nil discards
}

// Server is an MCP server for one ServerConfig. It is bound to the context
// NewServer was given: cancelling it, or Close, stops it.
type Server struct {
	mcp    *mcp.Server
	cfg    mcpserver.Config // read-only after NewServer; Invoke uses it
	tools  []byte           // the listed tools as JSON, for Tools
	http   http.Handler
	client upstream
	logger *slog.Logger
	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
}

// NewServer builds a server. It calls cfg.Credentials once.
func NewServer(ctx context.Context, cfg ServerConfig) (*Server, error) {
	if len(cfg.Selected.tools) == 0 {
		return nil, errors.New("server: the selection has no tools")
	}
	mc, client, err := build(ctx, cfg)
	if err != nil {
		return nil, err
	}
	srv, err := mcpserver.New(mc)
	if err != nil {
		client.CloseIdleConnections()
		return nil, err
	}
	tools, err := listedJSON(mc)
	if err != nil {
		client.CloseIdleConnections()
		return nil, err
	}
	sctx, cancel := context.WithCancel(ctx)
	s := &Server{mcp: srv, cfg: mc, tools: tools, http: mcpserver.StreamableHandler(srv, mc.Logger), client: client, logger: mc.Logger, ctx: sctx, cancel: cancel}
	context.AfterFunc(sctx, s.shutdown)
	return s, nil
}

// shutdown ends every session (in-flight calls are cancelled) and drops
// the upstream connections.
func (s *Server) shutdown() {
	s.once.Do(func() {
		for ss := range s.mcp.Sessions() {
			_ = ss.Close()
		}
		s.client.CloseIdleConnections()
	})
}

// Close stops the server: sessions end, in-flight calls are cancelled, and
// ServeStdio, ServeLoopback, Handler and Invoke refuse from then on. It is
// idempotent.
func (s *Server) Close() error {
	s.cancel()
	s.shutdown()
	return nil
}

// ServeStdio serves one MCP session over in and out (newline-delimited
// JSON-RPC) until the client disconnects, ctx is cancelled or the server
// stops. in is closed when serving stops, if it is an io.Closer; out never
// is. Nothing else is written to out.
func (s *Server) ServeStdio(ctx context.Context, in io.Reader, out io.Writer) error {
	if s.ctx.Err() != nil {
		return http.ErrServerClosed
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	rc, ok := in.(io.ReadCloser)
	if !ok {
		rc = io.NopCloser(in)
	}
	return s.mcp.Run(ctx, &mcp.IOTransport{Reader: rc, Writer: nopWriteCloser{out}})
}

// Handler serves MCP over Streamable HTTP. It has NO access control of its
// own: authentication, TLS and any origin policy are the embedder's to add.
// The MCP SDK's DNS-rebinding check stays on: a request that arrives on a
// loopback listener with a non-loopback Host is refused (403), so a reverse
// proxy on the same host must forward a loopback Host (localhost, 127.0.0.1
// or ::1), or the server must listen on a non-loopback address. After the
// server stops it answers 503.
func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.ctx.Err() != nil {
			http.Error(w, "server closed", http.StatusServiceUnavailable)
			return
		}
		ctx, cancel := context.WithCancel(r.Context())
		defer cancel()
		defer context.AfterFunc(s.ctx, cancel)()
		s.http.ServeHTTP(w, r.WithContext(ctx))
	})
}

// ListenAddr checks and normalizes a ServeLoopback address: it must be on
// loopback ("127.0.0.1:8931", "[::1]:8931"); ":8931" and "8931" mean
// 127.0.0.1:8931, and "localhost" is 127.0.0.1.
func ListenAddr(addr string) (string, error) { return mcpserver.ListenAddr(addr) }

// ServeLoopback serves MCP over Streamable HTTP at http://addr/mcp until ctx
// is done or the server stops, guarded for a local client: addr must be
// loopback (ListenAddr), every request needs "Authorization: Bearer
// <token>" (a non-empty token, compared in constant time), and a request
// with a non-loopback Host or browser Origin, or a cross-site one, is
// refused. ready, when set, gets the endpoint URL once listening.
func (s *Server) ServeLoopback(ctx context.Context, addr, token string, ready func(url string)) error {
	if s.ctx.Err() != nil {
		return http.ErrServerClosed
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	return mcpserver.ServeHTTP(ctx, s.Handler(), addr, token, s.logger, ready)
}

type nopWriteCloser struct{ io.Writer }

func (nopWriteCloser) Close() error { return nil }

// build turns cfg into the internal server config and the upstream client.
func build(ctx context.Context, cfg ServerConfig) (mcpserver.Config, upstream, error) {
	var mc mcpserver.Config
	m := cfg.Manifest
	if m == nil {
		return mc, nil, errors.New("server: no Manifest")
	}
	mode, err := cfg.Mode.parse()
	if err != nil {
		return mc, nil, err
	}
	switch cfg.LogArgs {
	case "", string(mcpserver.LogArgsNone), string(mcpserver.LogArgsRedacted), string(mcpserver.LogArgsFull):
	default:
		return mc, nil, fmt.Errorf("LogArgs %q: use redacted, none or full", cfg.LogArgs)
	}
	endpoint, err := parseEndpoint(cfg.Endpoint, "endpoint")
	if err != nil {
		return mc, nil, err
	}
	// Refuse an unbuilt protocol before any credential is resolved.
	if _, err := resolveProto(m.Protocol, nil, endpoint, ""); err != nil {
		return mc, nil, err
	}
	netOpts, err := httpOptions(cfg.Network)
	if err != nil {
		return mc, nil, err
	}
	// Fixed params are checked before any secret is resolved, as config does.
	if err := checkFixed(cfg.Fixed); err != nil {
		return mc, nil, err
	}
	var cred Credential
	if cfg.Credentials != nil {
		if cred, err = cfg.Credentials.Credential(ctx); err != nil {
			return mc, nil, fmt.Errorf("credentials: %w", err)
		}
	}
	built := false
	defer func() {
		if !built {
			cred.Close() // a refused build still releases what the source opened
		}
	}()
	hidden, err := credentialNames(cred)
	if err != nil {
		return mc, nil, err
	}
	sends := sendsCredential(cred)
	var fixedSecrets []string
	for _, f := range cfg.Fixed {
		hidden = append(hidden, f.Name)
		if f.Secret && f.Value != "" {
			sends = true
			fixedSecrets = append(fixedSecrets, f.Value)
		}
	}
	fixedSecrets = withSchemeTokens(fixedSecrets)
	if sends && !cfg.Network.AllowInsecure {
		if err := checkCredentialTransport(endpoint, "endpoint"); err != nil {
			return mc, nil, err
		}
	}
	proto, err := resolveProto(m.Protocol, cfg.Fixed, endpoint, "plugit/"+cfg.Version)
	if err != nil {
		return mc, nil, err
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	tools, err := serveTools(m, cfg.Toolset, cfg.Selected, hidden)
	if err != nil {
		return mc, nil, err
	}
	if m.Protocol == model.GraphQL {
		if err := checkFixedVariables(tools, cfg.Fixed, logger); err != nil {
			return mc, nil, err
		}
	}
	var apiLimit *policy.Limiter
	if cfg.RateLimit != "" {
		r, err := policy.ParseRate(cfg.RateLimit)
		if err != nil {
			return mc, nil, fmt.Errorf("RateLimit: %w", err)
		}
		apiLimit = policy.NewLimiter(r, nil)
	}
	var log *mcpserver.CallLog
	if cfg.Recorder != nil {
		log = &mcpserver.CallLog{Recorder: recorder{cfg.Recorder}, API: cfg.API, Toolset: cfg.Toolset,
			Args: mcpserver.LogArgs(cmp.Or(cfg.LogArgs, string(mcpserver.LogArgsRedacted))), Preview: cfg.LogPreview}
	}
	ic := cred.invoke()
	client := clients{api: httpx.NewClient(netOpts), more: cred.release}
	built = true
	return mcpserver.Config{
		Name: cfg.Name, Version: cfg.Version, Tools: tools, Mode: mode, Cred: ic, Endpoint: endpoint, Proto: proto,
		Doer: client.api, Logger: logger, Log: log, Limit: apiLimit, Now: cfg.Now,
		Redactor: redact.New(redact.Options{
			Secrets:           append(ic.SecretValues(), fixedSecrets...),
			SecretHeaders:     hidden,
			SecretQueryParams: hidden,
		}),
	}, client, nil
}

// serveTools prepares the selected tools: hidden params out of the input
// schema, per-tool rate limits, REST response-field pickers, and GraphQL
// documents compiled from the toolset's response fields.
func serveTools(m *model.Manifest, toolset string, sel Selected, hidden []string) ([]mcpserver.Tool, error) {
	docs, err := overrideDocs(m, toolset, sel.tools)
	if err != nil {
		return nil, err
	}
	tools := make([]mcpserver.Tool, 0, len(sel.tools))
	for _, st := range sel.tools {
		t := st.Tool
		if doc, ok := docs[t.Key]; ok && t.GraphQL != nil {
			op := *t.GraphQL
			op.Document = doc
			if s, ok := m.GraphQL.OverrideSelections[toolset][string(t.Key)]; ok {
				op.Selection = s
			}
			t.GraphQL = &op
		}
		mt := mcpserver.Tool{Tool: schema.Prepare(t, schema.Options{Fixed: hidden}), Override: st.Override}
		o := sel.over[t.Key]
		if o.RateLimit != "" {
			r, err := policy.ParseRate(o.RateLimit)
			if err != nil {
				return nil, fmt.Errorf("tool %s: rate limit: %w", t.Key, err)
			}
			mt.Limit = policy.NewLimiter(r, nil)
		}
		if t.GraphQL == nil {
			if mt.Fields, err = jsonpick.Parse(o.ResponseFields); err != nil {
				return nil, fmt.Errorf("tool %s: response fields: %w", t.Key, err)
			}
		}
		tools = append(tools, mt)
	}
	return tools, nil
}

// overrideDocs returns the toolset's compiled response-field documents for
// the selected tools (nil for a manifest without a GraphQL schema). A
// selected tool whose response fields didn't compile is an error.
func overrideDocs(m *model.Manifest, toolset string, sel []curate.Selected) (map[model.OpKey]string, error) {
	if m.GraphQL == nil {
		return nil, nil
	}
	var problems []string
	for _, st := range sel {
		if msg, ok := m.GraphQL.OverrideErrors[toolset][string(st.Tool.Key)]; ok {
			problems = append(problems, fmt.Sprintf("%s: %s", st.Tool.Key, msg))
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return nil, fmt.Errorf("toolset %q: %w (%s)", toolset, ErrResponseFields, strings.Join(problems, "; "))
	}
	docs := map[model.OpKey]string{}
	for key, doc := range m.GraphQL.OverrideDocs[toolset] {
		docs[model.OpKey(key)] = doc
	}
	return docs, nil
}

// upstream is the hardened httpx client, closed with the server.
type upstream interface {
	httpx.Doer
	CloseIdleConnections()
}

// clients is the API client, plus whatever else the credential source opened
// (an OAuth token client), so the server closes them together.
type clients struct {
	api  upstream
	more func()
}

func (c clients) Do(req *http.Request) (*http.Response, error) { return c.api.Do(req) }

func (c clients) CloseIdleConnections() {
	c.api.CloseIdleConnections()
	if c.more != nil {
		c.more()
	}
}

// recorder hands mcpserver's records to the embedder's Recorder.
type recorder struct{ r Recorder }

func (r recorder) Record(c mcpserver.CallRecord) {
	r.r.Record(CallRecord{Time: c.Time, API: c.API, Toolset: c.Toolset, Tool: c.Tool, Op: c.Op, Outcome: string(c.Outcome),
		Code: c.Code, Duration: c.Duration, Bytes: c.Bytes, Args: c.Args, Preview: c.Preview, Error: c.Error})
}
