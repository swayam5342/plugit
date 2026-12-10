# gateway: a multi-tenant embedding of `core`

An example program that embeds PlugIt's public `core` package. One HTTP
server serves a separate MCP server per tenant at `/{tenant}/mcp`. Each tenant
has its own:

- manifest, loaded with `core.Load` (each spec is parsed in the isolated
  parse child);
- `CredentialSource` (here, a bearer token from an environment variable);
- `Recorder` (here, one log line per call, already redacted by core);
- rate limit and policy mode, and its own confirmation keys.

Nothing is shared between tenants: `core` keeps no package-level state.

It imports only `core` and `core/model`, as any embedder must; the plugit
command never imports it.

## Auth and TLS are your job

`core.Server.Handler()` has **no access control of its own**. It does no
authentication, no TLS, and has no origin policy. Neither does this gateway.
The MCP SDK's DNS-rebinding check stays on: a request that arrives on a
loopback listener with a non-loopback `Host` is refused (403), so a reverse
proxy on the same host must forward a loopback `Host` (`localhost`,
`127.0.0.1` or `::1`), or the gateway must listen on a non-loopback address. Before anything other than your own machine can reach it, put
it behind something that authenticates callers, terminates TLS, and maps each
caller to the tenants it may use (a reverse proxy or your own middleware
around `Gateway`). It listens on `127.0.0.1:8080` by default.

If you only need one local client, `core.Server.ServeLoopback` gives you a
loopback-only listener with a bearer token and an Origin check instead.

## The parse-child hook

`core.Load` re-executes your program to parse each untrusted spec in a child
process, so a parser panic or hang can't take the gateway down. That only
works if `main` runs the hook before anything else:

```go
func main() {
	if core.IsParseChild() {
		os.Exit(core.RunParseChild())
	}
	// …
}
```

A program without it gets `core.ErrNoChildHook` from `Load`. A test package
needs the same hook in `TestMain` (see `gateway_test.go`).

## Running it

`tenants.json` maps tenant names (lowercase, one URL path segment) to their
settings. Secrets never go in the file: `token_env` names the environment
variable holding the tenant's bearer token.

```json
{
  "acme":   {"spec": "acme-openapi.json", "endpoint": "https://api.acme.example",
             "mode": "read-only", "rate_limit": "60/min", "token_env": "ACME_TOKEN"},
  "globex": {"spec": "globex.graphql", "endpoint": "https://globex.example/graphql",
             "mode": "confirm-writes", "rate_limit": "10/sec", "token_env": "GLOBEX_TOKEN",
             "safety": ["read-only", "write"]}
}
```

```sh
go run ./examples/gateway -addr 127.0.0.1:8080 -config tenants.json
```

Clients then connect to `http://127.0.0.1:8080/acme/mcp` and
`http://127.0.0.1:8080/globex/mcp`. `safety` picks the tools by safety class
(`read-only` when empty). A real gateway would pick them by key with
`core.Selection.Tools` and per-tool `core.Override`s.
