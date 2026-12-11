# PlugIt architecture: the core library and the app

PlugIt is two things in one module:

- **The core library** (`github.com/swayam5342/plugit/core`): it turns an API
  description into a curated, safe MCP server. Any Go program can embed it.
- **The plugit app** (`cmd/plugit` and the app packages under `internal/`):
  the command-line tool, its terminal UI, its config files, its call log and
  its client installers. It is built on the core library's public API and
  nothing else.

This document is for Go developers who embed `core`, and for contributors
who add a format or a protocol. It describes contracts, not internals. The
package doc (`go doc github.com/swayam5342/plugit/core`) and each
declaration's doc comment are the reference for details.

## 1. The core/app boundary

### Package map

| Path | What it is | Who may import it |
|---|---|---|
| `core` | The public facade: load, select, serve, one-off calls, credentials, lint | Anyone |
| `core/model` | The public data types: `Manifest`, `Tool`, `Param`, `OpKey`, `Protocol`, `Safety`, and the protocol table | Anyone |
| `core/internal/...` | The library itself (below) | Only packages under `core/` |
| `internal/cli`, `tui`, `config`, `store`, `clients`, `oauthstore`, `secrets` | The plugit app | Only this module |
| `cmd/plugit` | The plugit binary: wiring only | Nobody (a `main` package) |
| `internal/archtest` | Architecture guards: tests only, imported by nothing | Nobody |
| `examples/gateway` | An example embedder: a multi-tenant HTTP gateway | Nobody (a `main` package) |

The library under `core/internal/`:

| Package | Role |
|---|---|
| `ingest` | The `Format` interface and `Dispatch`, which picks a format and parses |
| `formats` | The ordered list of formats (`Ordered`); no `init()` registration |
| `isolate` | The parse child: untrusted input is parsed in a separate process |
| `protocol` | The `Protocol` interface: `Encode` a call into a request, `Decode` the response |
| `protocol/rest`, `rest/openapi`, `rest/postman`, `rest/har`, `rest/restutil` | REST: OpenAPI 3.x, Swagger 2.0, Postman and HAR-capture ingest; the REST encoder and decoder |
| `protocol/graphql` | GraphQL: SDL and introspection ingest, document building, encoder and decoder |
| `invoke` | The one call pipeline: credentials bound to the endpoint origin, the network call, redaction |
| `httpx` | The only dialer: the hardened HTTP client (SSRF guard, redirects, limits) |
| `origin` | The one T8 origin rule (scheme, host and port, default port filled in); a pure leaf that `httpx` delegates to |
| `redact` | Masking secrets by name and by value |
| `policy` | Modes, per-tool policies and rate limits |
| `schema` | Tool input schemas and argument validation |
| `naming`, `curate`, `lint`, `tokens`, `jsonpick` | Pure helpers: tool names, selection and diff, lint rules, token estimates, response-field filters |
| `mcpserver` | MCP over stdio and Streamable HTTP (the official Go SDK) |
| `oauth` | OAuth 2.0 client-credentials and device flows |
| `spec` | Reading an API description from a file or URL, with limits |

### How it is enforced

**Go's `internal` rule.** A package under `core/internal/` can only be
imported by packages rooted at `core/`. The compiler enforces it, so an
embedder, and the plugit app itself, can only reach the library through
`core` and `core/model`.

Tests keep the boundary honest:

- `internal/archtest` (`TestAppImportsOnlyCore`): every file of the app
  packages and `cmd/plugit` imports from this module only `core`,
  `core/model` and other app packages, and `internal/` holds nothing but app
  packages and `archtest`.
- `internal/archtest` (`TestLibraryImportsNoApp`): no file under `core/` or
  `examples/`, tests included, imports an app package or the keyring
  library, and `examples/` imports from this module only `core` and
  `core/model`. (Go's `internal` rule doesn't stop `core` from importing
  the app's `internal/` packages.)
- `core` (`TestFacadeExportsNoInternalTypes`): no exported signature of
  `core` mentions a library type or an MCP SDK type.
- `core` (`TestSurfaceCoversEveryExport`): `core/surface_test.go` is written
  as an embedder and uses every export of `core` and `core/model`, and it
  type-checks with nothing else from this module.
- `core` (`TestNoPackageLevelMutableState`): `core` keeps no package-level
  mutable state, so two servers in one process share nothing.
- `core` (`TestArchitectureDocMentionsFacade`): this document names every
  exported function, type, variable, constant and method of `core`.

## 2. The public API

An embedder's program goes through four steps:

```
FetchSpec ──► Load ──► Select ──► NewServer ──► ServeStdio / Handler / ServeLoopback
 (bytes)    (Manifest)  (Selected)   (*Server)
```

`Server.Invoke` makes one call to a server's tool outside any MCP session,
and `Fetch` sends one credentialed request that isn't a tool call.

### A minimal embedder

This program serves the Petstore API's read-only tools to one MCP client over
stdio, with a bearer token from an environment variable:

```go
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/swayam5342/plugit/core"
)

// envToken is a CredentialSource: a bearer token from an environment variable.
type envToken string

func (e envToken) Credential(context.Context) (core.Credential, error) {
	tok := os.Getenv(string(e))
	if tok == "" {
		return core.Credential{}, fmt.Errorf("%s is not set", string(e))
	}
	return core.Credential{Type: "bearer", Secret: tok}, nil
}

func main() {
	// First, before anything else: core.Load re-executes this program.
	if core.IsParseChild() {
		os.Exit(core.RunParseChild())
	}
	if err := run(context.Background()); err != nil {
		fmt.Fprintln(os.Stderr, "petstore:", err) // stdout carries JSON-RPC
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	data, _, err := core.FetchSpec(ctx, "petstore.json", core.NetworkOptions{})
	if err != nil {
		return err
	}
	res, err := core.Load(ctx, data, core.LoadOptions{}) // parsed in the child
	if err != nil {
		return err
	}
	m := res.Manifest
	sel, err := core.Select(m, core.Selection{Safety: []string{"read-only"}}, "")
	if err != nil {
		return err
	}
	srv, err := core.NewServer(ctx, core.ServerConfig{
		Name: "petstore", Version: "0.1.0",
		Manifest: m, Selected: sel,
		Endpoint:    "https://petstore3.swagger.io/api/v3",
		Credentials: envToken("PETSTORE_TOKEN"),
	})
	if err != nil {
		return err
	}
	defer srv.Close()
	return srv.ServeStdio(ctx, os.Stdin, os.Stdout)
}
```

`examples/gateway` is a larger example: one HTTP server with a separate MCP
server, credential, recorder and rate limit per tenant.

### Loading

| Name | What it does |
|---|---|
| `FetchSpec` | Reads an API description from an http(s) URL (through the hardened client) or a local file. Returns the bytes and their SHA-256. The bytes are untrusted: hand them to `Load`. `NetworkOptions.MaxSpecBytes` is its size cap (20 MiB when zero, at most 256 MiB); over it the error is `ErrSpecTooLarge` |
| `MaxSpecBytes` | The `FetchSpec` cap for a source: 256 MiB for a HAR capture (format `har`, or with no format a file or URL path ending `.har` in any case), else 20 MiB. An explicit format wins over the name |
| `Load` | Parses OpenAPI 3.x, Swagger 2.0, a Postman collection, a HAR capture, a GraphQL SDL schema or an introspection result into a `LoadResult`, in the parse child (section 3). A HAR capture is scrubbed to a value-free shapes document first: that is `LoadResult.Snapshot`, and it re-loads only for the same `Endpoint` |
| `LoadResult` | The `model.Manifest`, the `Snapshot` to save instead of the input when the format scrubs it (`nil` keeps the input), and `Advice`: hints to print, never to save or send to the model |
| `LoadResult.SnapshotFor` | What to save as the input's snapshot: `Snapshot`, or the input itself when it is `nil` |
| `LoadOptions` | The format (`""` detects it), the tool-name prefix, GraphQL selection settings and response fields, the endpoint to record (a HAR capture is scrubbed for it; `""` gives a survey of its origins), the HAR templating version and param patterns, `Trusted`, and the `Runner` |
| `LatestHARTemplating` | The newest HAR path-templating version (`LoadOptions.HARTemplating`; 0 means it). Record the version a capture was templated with and keep it until the user opts in |
| `ReadHARShapes`, `HARShapes`, `HAROrigin` | Decodes a HAR shapes document (`LoadResult.Snapshot`): the endpoint it was scrubbed for, or for a survey the origins with request counts (origin `""` counts the requests to origins past the survey's limit), and the templating version and param patterns (canonical) it was made with, so an app can reload a snapshot its config has moved on from (sync diffs against it). A raw capture is an error, so an app can check what it saves. It decodes the parse child's output in the calling process: the decode is capped at `MaxHARShapesBytes` and bounded in complexity before it starts |
| `MaxHARShapesBytes` | The largest HAR shapes document `Load` writes or reads: a snapshot store must hold one this size |
| `LoadOptions.CacheKey` | Identifies what the options parse to, so a manifest can be cached by the input's hash and this key |
| `ParseRunner` | How the parse child is started: the executable, arguments, environment, timeout and output cap |
| `FormatNames` | The `LoadOptions.Format` values for a protocol, in detection order |
| `IsParseChild`, `RunParseChild` | The parse-child hook every program that calls `Load` runs first in `main` (section 3) |

### Selecting tools

| Name | What it does |
|---|---|
| `Select` | Applies a `Selection` to a manifest's tools: final names, descriptions and per-tool settings. Fails on a clashing or overlong name, or an override that doesn't parse |
| `Selection` | Which tools are served: keys with their overrides, narrowed by tags, methods (REST only) and safety classes |
| `Override` | One tool's name, description, `Policy`, rate limit, response fields and ignored lint rules |
| `Policy` | An `Override`'s per-tool policy: `""` (the mode decides), `PolicyAllow`, `PolicyConfirm` or `PolicyDeny`. It can tighten the server's mode, never lift it |
| `Selected` | The result of `Select`. `Selected.Tools` returns the tools with their final names; `Selected.Missing` returns the listed keys the manifest no longer has |

### Serving

| Name | What it does |
|---|---|
| `NewServer` | Builds a `Server` from a `ServerConfig`. It calls the `CredentialSource` once |
| `ServerConfig` | The manifest and selection, the policy `Mode`, the `Endpoint` (credentials go only to its origin), credentials, fixed params, network settings, a server-wide rate limit, the recorder and its settings, a logger |
| `Mode` | A policy mode: `ModeReadOnly` (also `""`, everywhere), `ModeConfirmWrites` or `ModeFull` |
| `Server` | One MCP server. It may serve several sessions at once. It is bound to the context `NewServer` got |
| `Server.ServeStdio` | Serves one session over a reader and writer (newline-delimited JSON-RPC). Nothing else is written to the writer |
| `Server.Handler` | An `http.Handler` serving MCP over Streamable HTTP. It has **no access control** (section 4) |
| `Server.ServeLoopback` | Serves Streamable HTTP on a loopback address with a bearer token, a Host check and an Origin check, for one local client |
| `Server.Close` | Stops the server: sessions end, in-flight calls are cancelled, and serving is refused from then on |
| `ListenAddr` | Checks and normalizes a `Server.ServeLoopback` address (loopback only) |
| `NetworkOptions` | The upstream network settings; the zero value is the safe default (section 4) |
| `Fixed` | A parameter value the server sets on every call. The model never sees it; a secret one is redacted everywhere |
| `Recorder`, `CallRecord` | One record per call, already redacted (contract below) |

### One call

| Name | What it does |
|---|---|
| `Server.Invoke` | Makes one call to a tool of the server, with its policy, credential, fixed params, network settings and redaction, reusing its clients. No rate limit applies and nothing is recorded. Safe to call concurrently; refused after `Server.Close` |
| `Server.Tools` | The tools the server lists, as the model sees them (final names, no fixed or credential params, mode and `deny` applied), in `tools/list` order. Copies |
| `InvokeOptions` | `Confirmed` allows a tool the policy asks to confirm (never a denied one); `Trace` gets a redacted copy of each request |
| `TracedRequest` | An outgoing request as `InvokeOptions.Trace` shows it: every secret masked |
| `CallResult` | A call's outcome as the model would see it: code, HTTP status, error flag and the shaped, redacted text. The zero value means the call was refused before it was tried |
| `Decide` | What a server in a mode does with a tool of a safety class and policy, and why |
| `Decision` | `Decide`'s answer: `DecisionAllow`, `DecisionConfirm` (it asks first) or `DecisionDeny` |
| `Fetch` | Sends one request that isn't a tool call (a GraphQL introspection query) through the hardened client, with the credential bound to the endpoint origin. Refuses a body that contains a secret. Returns a `FetchResult` |
| `FetchOptions` | `Fetch`'s endpoint, credentials, extra secrets and network settings |
| `FetchResult` | What `Fetch` read: the body (cut at the response cap when `Truncated`) and the HTTP status |
| `Redact` | Masks given secrets (raw, percent-encoded, base64, JSON-escaped) and well-known token formats in a string |

### Credentials

| Name | What it does |
|---|---|
| `CredentialSource` | Supplies a server's credential (contract below) |
| `Credential` | A resolved credential: none, bearer, header, query or basic, or a per-call `Token` function (OAuth). Other values of the credential that are never sent but must be redacted (an OAuth client secret) go in `ExtraSecrets` |
| `Credential.Close` | Releases what the source opened (an OAuth token client). Servers and `Fetch` close the credentials they get; close one you got by calling `CredentialSource.Credential` yourself |
| `OAuthCredentials` | A `CredentialSource` of OAuth access tokens for an `OAuthConfig`: cached, refreshed before expiry, dropped on a 401 |
| `OAuthConfig` | An OAuth 2.0 client: `client_credentials` or `device_code`, its URLs (always https, or http to loopback), client, scopes, the `RefreshStore` and network settings |
| `RefreshStore` | Keeps the device flow's refresh token (contract below) |
| `StartDeviceSignIn` | Starts a device-flow sign-in (RFC 8628) and returns a `DeviceSignIn` |
| `DeviceSignIn` | The user code and verification URI to show the user |
| `DeviceSignIn.Wait` | Polls until the user approves, denies or the code expires, and returns the refresh token to store in the `RefreshStore` |

### Checks and display helpers

These are the checks `Select`, `NewServer` and `Server.Invoke` apply, exported so an
app can check its own settings first and name the bad field.

| Name | What it does |
|---|---|
| `CheckMode` | Is the value a policy `Mode` (`""` is valid: read-only) |
| `CheckPolicy` | Is the value an `Override` `Policy` |
| `CheckRate` | Is the string a rate limit: `N/sec`, `N/min` or `N/hour` |
| `CheckProtocol` | Does this build serve the protocol (otherwise the error wraps `ErrProtocolUnsupported`) |
| `CheckResponseFields` | Is the list an `Override`'s response fields |
| `CheckHARParams` | Are the strings HAR param patterns (`LoadOptions.HARParams`): each a `/`-rooted path of literal segments, empty segments and `{}`, with at least one `{}`. An empty segment is structure (a trailing or doubled slash): it matches only an empty segment, and `{}` never matches one. The same rule `Load` applies; errors wrap `ErrHARParamPattern` and never echo a pattern |
| `ValidToolName` | May the string be a tool name |
| `MaxNameLen`, `MaxDescription` | The longest tool name, and the longest description in runes |
| `IsForbiddenHeader` | Is the header one plugit sets itself and never takes as a fixed param or argument (auth, cookies, hop-by-hop, `Host`, `Proxy-*`, `X-Forwarded-*`) |
| `InsecureEndpoint` | Would a credential sent to this URL cross the network unencrypted |
| `ModeLists` | Does a server in a mode list a tool of a safety class |
| `CleanText` | Makes untrusted text (a spec's names and descriptions) safe to show on one line |
| `Describe` | A tool's badge and target for display: `GET` `/pets`, `query` `user` |
| `Prepare` | A tool with the parameter list a server works from, hidden params marked |
| `InputSchema` | A tool's input JSON Schema, as a server lists it |

### Lint, token estimates and diffs

| Name | What it does |
|---|---|
| `Lint`, `LintInput`, `Finding` | Quality and safety rules over the tools and each toolset, most severe first |
| `EstimateTokens`, `EstimateToolTokens`, `FormatTokens` | Roughly what the selected tools cost in the model's context, and how to show it (`≈1.2k`) |
| `Diff`, `ManifestDiff`, `OpChange`, `FieldError` | What changed between the manifest in use and a newly loaded one. `ManifestDiff.Empty` reports whether nothing did |
| `Rename` (`ManifestDiff.Renamed`) | An operation whose HAR capture path was re-templated (`GET /users/alice` → `GET /users/{users_id}`). Only two HAR manifests have renames: an OpenAPI `/users/me` → `/users/{id}` stays a removal and an addition. Same method and segment count, every differing segment a non-empty one that became a `{param}`, paired one-to-one (an ambiguous pair stays added and removed). Sorted by `From`; those keys are in neither `Added` nor `Removed`. `Diff` is pure, so it also follows renames between two manifests in memory. Moving toolset entries to `To` is the app's job, and only once the user confirms |

### Errors

Branch on these with `errors.Is`. Each but `ErrResponseFields` is an
internal sentinel's value, so `errors.Is` matches errors from anywhere in the
library; `Load` also marks GraphQL's refusals and `ErrUnsupportedHAR` with
`ErrUnsupportedSpec`. A
`Load` failure matches at most one of `ErrUnsupportedFormat`,
`ErrInvalidSpec` and `ErrUnsupportedSpec`, and none of them when the parser
didn't run to an answer (a timeout, a crash, a missing hook). Input is
classified by what it is: JSON with a `__schema` object (at the top or under
`data`) and no `openapi` or `swagger` key is an introspection result, so a
broken one is `ErrInvalidSpec`; anything else forced through
`Format: "graphql-introspection"` stays `ErrUnsupportedSpec`.

| Error | Meaning |
|---|---|
| `ErrUnsupportedFormat` | No format matched the input, or `LoadOptions.Format` names none |
| `ErrInvalidSpec` | The input is a recognized format but malformed (a syntax error, a `$ref` cycle or depth, a GraphQL schema that doesn't validate, an introspection result with no `queryType`, a bad `kind` or a missing type reference) |
| `ErrUnsupportedSpec` | A well-formed input whose version or kind isn't supported (both REST and GraphQL refusals match it) |
| `ErrParseTimeout` | The parse child ran out of time |
| `ErrParserCrashed` | The parse child crashed, or its output was unusable, or the OpenAPI parser (libopenapi) panicked and the panic was recovered (in the child or with `Trusted`). A recovered GraphQL parser (gqlparser) panic matches `ErrUnsupportedSpec` instead |
| `ErrNoChildHook` | The program didn't run the parse-child hook in `main` |
| `ErrProtocolUnsupported` | This build can't serve the manifest's protocol |
| `ErrRefreshSave` | A `RefreshStore` wraps it when the OAuth grant succeeded and only saving the rotated token failed |
| `ErrNoRefreshToken` | No OAuth refresh token is stored: the device-flow sign-in hasn't run |
| `ErrPrivateAddress` | The upstream resolved to a private or reserved address |
| `ErrRedirectBlocked` | The upstream redirected to another origin |
| `ErrTooManyRedirects` | The upstream redirected too many times |
| `ErrInvalidPolicy` | `CheckMode` or `CheckPolicy` refused a value |
| `ErrSecretInResponse` | `Fetch` refused a body that carries the credential or a secret |
| `ErrResponseFields` | A selected GraphQL tool's response fields don't compile against the schema |
| `ErrUnsupportedHAR` | Not a HAR 1.1 or 1.2 capture, or a shapes document of an unknown version. Also matches `ErrUnsupportedSpec` |
| `ErrHAREndpointMismatch` | A HAR shapes snapshot was scrubbed for another endpoint than `LoadOptions.Endpoint`, or is a survey: re-run `plugit sync`, which re-reads the capture. Matches no other spec error |
| `ErrHARRetemplateNeedsCapture` | A HAR shapes snapshot was templated with another version or other param patterns: that needs the raw capture. Matches no other spec error |
| `ErrHARTemplatingVersion` | A HAR templating version this build doesn't know. Matches no other spec error |
| `ErrHARParamPattern` | A HAR param pattern isn't a `/`-rooted path of literal segments, empty segments and `{}` with at least one `{}`. A bad request, not a bad input: matches no spec error |
| `ErrHAREndpoint` | `LoadOptions.Endpoint` isn't one a HAR capture can be scrubbed for: it must be `http(s)://host[:port][/base/path]` with no query, fragment or userinfo. Matches no spec error |
| `ErrSpecTooLarge` | `FetchSpec` read more than its cap (`NetworkOptions.MaxSpecBytes`) |

### Contracts for the interfaces you implement

**`CredentialSource.Credential`** is called once per `NewServer` or
`Fetch`, with that call's context (a server's calls, `Server.Invoke`
included, share it). It returns the credential to attach;
its error fails the call that asked. Return everything that is a secret in
`Secret` or `ExtraSecrets` (or produce it from `Token`). Only these values are
redacted by value: the credential's `Secret`, the tokens `Token` returns, its
`ExtraSecrets` (`OAuthCredentials` puts the client secret there), the
`Fixed` values marked `Secret`, and, for `Fetch`, `FetchOptions.Secrets`.
`Fetch` refuses a body that contains its credential's values or one of `FetchOptions.Secrets` (pass a fixed secret there: `Fetch` never sees `ServerConfig.Fixed`). Core never reads a secret from the environment or a
keyring itself; your source decides where secrets come from. Keep them out
of command-line arguments and config files.

**`RefreshStore.Refresh`** must run load, then `fn`, then save **atomically
across processes**. Refresh tokens are often single use, and two processes
serving the same API (two MCP clients, say) that both present the old token
can get the whole token family revoked. So:

- Hold a lock that excludes every process using the same token (the plugit
  app uses an OS file lock) from before the load until after the save. `fn`
  makes the token request over the network while the lock is held.
- Wait for the lock no longer than the context allows.
- Call `fn` with the stored token. If none is stored, return an error
  wrapping `ErrNoRefreshToken` and don't call `fn`.
- If `fn` fails, save nothing and return its error.
- If `fn` succeeds, store what it returned. If only that save fails, return
  an error wrapping `ErrRefreshSave`: the grant worked and the caller keeps
  the new token in memory.
- Store the token as you would any secret (the plugit app uses the OS
  keyring).

A store guarded only by an in-process mutex is correct only when no other
process ever uses the same token.

**`Recorder.Record`** gets one `CallRecord` per tool call, on the call's own
goroutine, before the result goes back to the model. It **must not block**:
a slow `Record` delays every call. It may be called from several calls at
once. Hand the record to a buffered queue and write it elsewhere; drop it
(and count the drop) when the queue is full:

```go
// queue is a Recorder that never blocks: it drops a record when full.
type queue chan core.CallRecord

func (q queue) Record(c core.CallRecord) {
	select {
	case q <- c:
	default:
	}
}
```

Every text field of a `CallRecord` is already redacted. `ServerConfig`'s
`LogArgs` and `LogPreview` decide whether it carries arguments and the
result text.

## 3. The parse child: required in every embedder

`Load` parses untrusted input in a **child process**: it re-executes the
running program with a hidden argument. A parser panic (libopenapi can panic
on goroutines it starts itself, where it can't be recovered), a hang or
runaway output then fails one `Load` instead of taking the host down. For
that to work, **`main` must run the hook before anything else**:

```go
func main() {
	if core.IsParseChild() {
		os.Exit(core.RunParseChild())
	}
	// …
}
```

Put it before flag parsing, logging setup or anything that reads stdin or
writes stdout: the child talks to its parent over them. A test package that
calls `Load` needs the same hook in `TestMain`.

A program without the hook gets `ErrNoChildHook` from `Load`, never a
parse. The child refuses to start another child, so a missing hook can't
recurse.

What the child gets:

- An empty environment (on Windows, `SystemRoot` only), so environment-held
  secrets never reach the code that handles untrusted input.
  `ParseRunner.Env` adds variables explicitly, and `PLUGIT_PARSE_CHILD=1`
  marks the child. A host whose own environment carries
  `PLUGIT_PARSE_CHILD` takes itself for a child: every child `Load` fails
  closed with `ErrNoChildHook` (a `Trusted` `Load` parses in process, so it
  starts no child).
- At most 30 s and 256 MiB of output by default (`ParseRunner.Timeout`,
  `ParseRunner.MaxOutput`). Running out of time is `ErrParseTimeout`; a
  crash or unusable output is `ErrParserCrashed`.

`ParseRunner.Exe` can name another executable; it must run the hook first in
its `main` too. `LoadOptions.Trusted` parses in the current process instead,
**only for input you trust**: a parser panic on a parser goroutine would
crash your program.

## 4. The security model for embedders

PlugIt's threat model is written for the plugit app. Most of it is
enforced inside `core`, so an embedder gets it without doing anything. This
section says what core does, and what is left to you.

### Safe defaults; relaxations are explicit fields

The zero value of every options struct is the safe setting:

| Setting | Default | Relaxed by |
|---|---|---|
| Parsing | In the parse child | `LoadOptions.Trusted` |
| REST paths with spaces, `..` or backslashes | Skipped | `LoadOptions.AllowUnsafePaths` |
| Policy mode | `read-only` (writes aren't listed or called) | `ServerConfig.Mode`: `confirm-writes` or `full` |
| Private network addresses | Refused | `NetworkOptions.AllowPrivate` |
| Credentials over plain http to a remote host | Refused | `NetworkOptions.AllowInsecure` |
| Upstream timeout, response cap | 30 s, 1 MiB | `NetworkOptions.Timeout`, `NetworkOptions.MaxResponseBytes` (bounded) |
| Arguments in `CallRecord` | Redacted | `ServerConfig.LogArgs`: `none`, or `full` (secrets still masked) |
| Result text in `CallRecord` | Not included | `ServerConfig.LogPreview` |

Some protections have no switch at all: external `$ref`s are never
resolved; redirects go only to the same origin; cloud-metadata and other
reserved addresses are refused even with `AllowPrivate`; OAuth token and
device URLs must be https (or http to loopback) whatever `AllowInsecure`
says; auth and hop-by-hop headers are never tool parameters or fixed
params; fixed params never appear in a tool's input schema; a GraphQL
document is fixed when the manifest is loaded, and the model only fills its
variables.

### `Server.Handler()` has no access control

`Server.Handler` serves MCP to whoever reaches it. It does no
authentication, no TLS, and has no Origin check. The MCP SDK's DNS-rebinding
check stays on: a request that arrives on a loopback listener with a
non-loopback Host is refused (403), so a reverse proxy on the same host must
forward a loopback Host (`localhost`, `127.0.0.1` or `::1`), or the server
must listen on a non-loopback address. Anyone
who can send it a request can call every listed tool with the server's
credential. Before anything other than your own process can reach it, put it
behind something that authenticates callers and terminates TLS, and, with
several servers, maps each caller to the servers it may use. The upstream
protections (below) still apply to every call it makes.

For a single local client, `Server.ServeLoopback` is the guarded
alternative: loopback addresses only, a bearer token compared in constant
time, and requests with a non-loopback Host or browser Origin, or a
cross-site one, refused.

### Untrusted specs go through `Load`'s child

A spec is untrusted, wherever it came from, and so is what `FetchSpec`
returns. Parse it only with `Load` and its default child (section 3). A
manifest is plain data: a server never parses a schema.

### Enforced inside core

| Threat | What core does |
|---|---|
| **T8**: a credential leaks through a redirect or to another host | The credential is attached per request, only when the request's origin (scheme, host and port) is exactly `ServerConfig.Endpoint`'s (or `FetchOptions.Endpoint`'s). Redirects are followed only to the same origin. A credential, or a secret fixed value, needs an https endpoint (or http to loopback) unless `AllowInsecure`. The host never comes from the model |
| **T9**: SSRF and DNS rebinding | The one dialer checks the **resolved** IP when it connects. Private ranges are refused unless `AllowPrivate`; link-local (cloud metadata), unspecified, multicast and reserved ranges always are. Proxy environment variables are ignored |
| **T11**: a credential leaks into logs, errors or results | Every secret (the credential, `Credential.ExtraSecrets`, secret fixed values, OAuth tokens) is masked in its raw, percent-encoded, base64 and JSON-escaped forms, in tool results (successful ones included), errors, `CallRecord`s and traced requests. Credential headers and query parameters are masked by name too. `Fetch` refuses a body that contains a secret, because that body would become spec text |
| **T17**: a protocol bypasses these controls | Protocol packages only encode requests and decode responses. They can't dial, build an HTTP client, call the hardened client or the call pipeline, read the environment or resolve a secret (section 6) |

### What is yours

- Authentication, TLS and access control in front of `Server.Handler`.
- Where secrets live: your `CredentialSource` and `RefreshStore` (section 2).
- The policy mode and network relaxations you choose, per server.
- Keeping stdout free for JSON-RPC when you use `Server.ServeStdio` on it.

## 5. The v0 promise

`core` is v0. **There is no compatibility guarantee**: any release may
change or remove anything in `core` and `core/model`. Breaking changes are
noted in the release notes. A v1 freeze will define what may change and
how. Until then, pin the version you build against.

## 6. Adding a format or a protocol

### A format for an existing protocol

1. **Implement `ingest.Format`** in the protocol's package under
   `core/internal/protocol/` (the REST formats are in `rest/format.go`):
   - `Name` is the value `LoadOptions.Format` takes.
   - `Protocol` is the protocol its manifests carry.
   - `Detect` is cheap, deterministic and narrow: it claims only its own
     format.
   - `Parse` runs in the parse child. It touches no network, no environment
     and no secret, and enforces the input limits (size, depth, aliases).
     Each ingester sets every tool's `Safety` and `Idempotent` itself.
2. **Add it to `formats.Ordered()`** (`core/internal/formats`), a more
   specific format before a broader one, and update `TestOrderedNames`.
   There is no `init()` registration. `FormatNames` picks it up from there;
   update the format list in `LoadOptions`' doc comment.
3. **Add detection fixtures** in `testdata/formats/<name>/`, one flat folder
   named after `Name`. Three tests in `core/internal/formats` check them:
   every format has fixtures (`TestEveryFormatHasFixtures`), every folder is
   a format's (`TestFixtureDirsMatchFormats`), and every fixture is detected
   by exactly the format whose folder holds it and no other
   (`TestOrderedPairwiseDetection`). That pairwise test, not the list's
   order, is what keeps detection unambiguous.
4. **Add hostile fixtures** to `testdata/hostile/` and a fuzz target with
   `f.Add` seeds. Test data lives only in the root `testdata/`.
5. A new parse option goes into `ingest.Options` and `LoadOptions`, so it is
   part of `LoadOptions.CacheKey`.

### A new protocol

1. **Add its row to the protocol table** in `core/model` (`model.Protocols()`
   lists it). A protocol in the table that this build can't serve is refused
   with `ErrProtocolUnsupported` by `CheckProtocol` and `NewServer`, before
   any credential is resolved. gRPC is in that state today.
2. **Write the protocol package** under `core/internal/protocol/<name>/`,
   implementing `protocol.Protocol`: `Name`, `Encode` (a validated call into
   an `*http.Request`, with no credential and no network), `Decode` (the
   response into a neutral result) and `Describe`. The call pipeline does
   everything else: policy, validation, the credential, the network call and
   redaction.
3. **Pass the T17 boundary.** `core/internal/protocol/boundary_test.go`
   walks every package under `core/internal/protocol/` (a directory with Go
   files that isn't scanned fails it) and refuses imports of `net`, `httpx`,
   `invoke`, `secrets`, `os/exec`, `net/rpc`, `net/smtp` and the keyring
   library, and uses of `net.Dial*`, `tls.Dial*`, `http.Client`,
   `http.DefaultClient`, `http.Transport`, `http.Get` and the like, and
   `os.Getenv`. That test is the full check: `golangci-lint` enforces only
   a subset at lint time (depguard denies `httpx` and `secrets` imports
   under `core/internal/protocol/`, and forbidigo the dialer and client
   constructors outside `httpx`). Don't weaken either to make a protocol
   fit.
4. **Wire it into the one switch**, `core/protocol.go`: `resolveProto`
   (serving) and `Describe` (display). There is no registry of protocols.
   Add the protocol's row to `protoFixtures` in `core/protocol_sites_test.go`
   (with `built: true`); `TestProtocolSites` fails until every protocol in
   the table has one.
5. **Register every protocol branch.** `TestNoUnregisteredProtocolBranch`
   in `internal/archtest` type-checks the module and finds every function,
   outside `core/model` and the protocol packages, that branches on a
   protocol or on a tool's op shape (it uses `model.REST`, `model.GraphQL`
   or `model.GRPC`, compares or switches on a protocol value, tests a tool's
   `HTTP`, `GraphQL` or `GRPC` field against nil, or uses `OpKey`'s `Method`
   or `Path`). Each must be in the `protocolSites` map of its package's
   `protocol_sites_test.go`. The app packages (`internal/cli`, `config`,
   `tui`) share `internal/cli`'s. An entry is keyed
   `<path from the module root>:<Func>`, with methods as `Type.Method`:
   `"core/server.go:build"`, `"internal/tui/picker.go:Picker.buildGroups"`.
   It has either:
   - a `Check`: a test run for every protocol in the table, which must pass
     for the new one; or
   - a `Neutral` reason: why the branch is safe for every protocol (for
     example, only GraphQL manifests have compiled documents). Re-read each
     Neutral reason when you add a protocol: many name the current
     protocols.

   An entry whose function no longer branches fails too, so the registry
   can't go stale.
