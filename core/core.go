// Package core turns an API description into a curated, safe MCP server: it
// is the library behind the plugit command, for programs that embed it.
//
// v0: the API is unstable and may change in any release.
//
// Every program that calls Load must run the parse-child hook first in main,
// before anything else: Load re-executes the program to parse untrusted input
// in a child process (a parser panic or hang can't take the host down).
//
//	func main() {
//		if core.IsParseChild() {
//			os.Exit(core.RunParseChild())
//		}
//		…
//	}
//
// A program that skips it fails with ErrNoChildHook instead of parsing.
//
// The zero value of every options struct is the safe default: Load parses in
// the child, a server is read-only, private network addresses are refused,
// credentials are never sent over plain http to a remote host, and upstream
// calls time out after 30 s with a 1 MiB response cap. Every relaxation is an
// explicit field.
package core

import (
	"errors"

	"github.com/swayam5342/plugit/core/internal/httpx"
	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/invoke"
	"github.com/swayam5342/plugit/core/internal/isolate"
	"github.com/swayam5342/plugit/core/internal/oauth"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/har"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/openapi"
	"github.com/swayam5342/plugit/core/internal/spec"
	"github.com/swayam5342/plugit/core/model"
)

// IsParseChild reports whether this process was started by Load as a parse
// child. Call it first in main; see the package doc.
func IsParseChild() bool { return isolate.IsParseChild() }

// RunParseChild runs the parse child on the process's stdin and stdout and
// returns its exit code, for os.Exit. Call it only when IsParseChild is true.
func RunParseChild() int { return isolate.RunParseChild() }

// Errors callers branch on with errors.Is. Each but ErrResponseFields is an
// internal sentinel's value, so errors.Is matches across the boundary; Load
// also marks GraphQL's refusals and ErrUnsupportedHAR with
// ErrUnsupportedSpec.
var (
	// ErrUnsupportedFormat: no format matched the input, or LoadOptions.Format
	// names none.
	ErrUnsupportedFormat = ingest.ErrUnsupportedFormat
	// ErrInvalidSpec: the input is a recognized format but malformed (a
	// syntax error, a $ref cycle, a GraphQL schema that doesn't validate, a
	// broken introspection result).
	ErrInvalidSpec = ingest.ErrInvalidSpec
	// ErrUnsupportedSpec: a well-formed input whose version or kind isn't
	// supported (an OpenAPI version, or a GraphQL schema that can't be
	// served). Load marks both protocols' refusals with it.
	ErrUnsupportedSpec = openapi.ErrUnsupportedSpec
	// ErrParseTimeout: the parse child ran out of time.
	ErrParseTimeout = isolate.ErrParseTimeout
	// ErrParserCrashed: the parse child crashed or its output was unusable,
	// or the OpenAPI parser (libopenapi) panicked and the panic was recovered
	// (in the child or with Trusted). A recovered GraphQL parser panic is
	// ErrUnsupportedSpec.
	ErrParserCrashed = isolate.ErrParserCrashed
	// ErrNoChildHook: the program didn't run the parse-child hook in main.
	ErrNoChildHook = isolate.ErrNoChildHook
	// ErrProtocolUnsupported: the manifest's protocol can't be served by this
	// build.
	ErrProtocolUnsupported = model.ErrProtocolUnsupported
	// ErrRefreshSave: a RefreshStore wraps it when the OAuth grant succeeded
	// and only saving the rotated refresh token failed.
	ErrRefreshSave = oauth.ErrRefreshSave
	// ErrNoRefreshToken: no OAuth refresh token is stored (OAuthConfig.Store
	// is nil, or a RefreshStore wraps it when it holds none): the device-flow
	// sign-in hasn't run.
	ErrNoRefreshToken = oauth.ErrNoRefreshToken
	// ErrPrivateAddress: a call was refused because the upstream resolved to
	// a private or reserved address (NetworkOptions.AllowPrivate allows
	// private ones; cloud metadata and the like are always refused).
	ErrPrivateAddress = httpx.ErrBlockedAddress
	// ErrRedirectBlocked: the upstream redirected to another origin.
	ErrRedirectBlocked = httpx.ErrRedirectBlocked
	// ErrTooManyRedirects: the upstream redirected too many times.
	ErrTooManyRedirects = httpx.ErrTooManyRedirects
	// ErrInvalidPolicy: CheckMode or CheckPolicy refused a value.
	ErrInvalidPolicy = policy.ErrInvalid
	// ErrSecretInResponse: Fetch refused a body that carries the credential
	// or a secret.
	ErrSecretInResponse = invoke.ErrSecretInResponse
	// ErrResponseFields: NewServer refused a toolset because a
	// selected GraphQL tool's response_fields didn't compile against the
	// schema (model.GraphQLSchema.OverrideErrors). The error names the
	// toolset and each tool with why.
	ErrResponseFields = errors.New("response_fields that don't compile against the schema")
	// ErrUnsupportedHAR: the input is not a HAR 1.1 or 1.2 capture, or is a
	// shapes document of a version this build doesn't know. It also matches
	// ErrUnsupportedSpec.
	ErrUnsupportedHAR = har.ErrUnsupportedHAR
	// ErrHAREndpointMismatch: a HAR shapes snapshot was scrubbed for another
	// endpoint than LoadOptions.Endpoint, or is a survey: re-run plugit sync.
	ErrHAREndpointMismatch = har.ErrEndpointMismatch
	// ErrHARRetemplateNeedsCapture: a HAR shapes snapshot was templated with
	// another version or other param patterns: re-read the raw capture.
	ErrHARRetemplateNeedsCapture = har.ErrRetemplateNeedsCapture
	// ErrHARTemplatingVersion: a HAR templating version this build doesn't
	// know.
	ErrHARTemplatingVersion = har.ErrTemplatingVersion
	// ErrHARParamPattern: a HAR param pattern (LoadOptions.HARParams) is not
	// a "/"-rooted path of literal segments, empty segments (structure, as
	// in a trailing slash) and {}, with at least one {}. CheckHARParams and
	// Load return it; it matches no spec error.
	ErrHARParamPattern = har.ErrParamPattern
	// ErrHAREndpoint: LoadOptions.Endpoint isn't one a HAR capture can be
	// scrubbed for: it must be http(s)://host[:port][/base/path] with no
	// query, fragment or userinfo. It matches no spec error.
	ErrHAREndpoint = har.ErrEndpoint
	// ErrSpecTooLarge: FetchSpec read more than its cap
	// (NetworkOptions.MaxSpecBytes).
	ErrSpecTooLarge = spec.ErrTooLarge
)
