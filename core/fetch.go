package core

import (
	"context"
	"fmt"
	"net/http"

	"github.com/swayam5342/plugit/core/internal/httpx"
	"github.com/swayam5342/plugit/core/internal/invoke"
	"github.com/swayam5342/plugit/core/internal/redact"
	"github.com/swayam5342/plugit/core/internal/spec"
)

// FetchSpec reads an API description from src: an http(s) URL, fetched
// through the hardened client (the private-address guard, same-origin
// redirects only, a size cap and a timeout), or a local file path; other URL
// schemes are refused. o.AllowPrivate allows private addresses; Timeout and
// MaxSpecBytes, when set, replace the spec defaults (15 s, 20 MiB); a source
// over the cap is ErrSpecTooLarge. MaxResponseBytes and AllowInsecure don't
// apply (no credential is sent). sum is the hex
// SHA-256 of the bytes as read (before a UTF-8 BOM is dropped), to tell
// whether the source changed. The data is untrusted: hand it to Load.
func FetchSpec(ctx context.Context, src string, o NetworkOptions) (data []byte, sum string, err error) {
	if err := checkNetwork(o); err != nil {
		return nil, "", err
	}
	sp, err := spec.New(spec.Options{AllowPrivate: o.AllowPrivate, MaxBytes: o.MaxSpecBytes, Timeout: o.Timeout}).Load(ctx, src)
	if err != nil {
		return nil, "", err
	}
	return sp.Bytes, sp.SHA256, nil
}

// FetchOptions configure Fetch.
type FetchOptions struct {
	Endpoint    string           // credentials go only to this origin (as ServerConfig.Endpoint)
	Credentials CredentialSource // nil sends none
	Secrets     []string         // values the body must not contain either (secret fixed values the caller set on the request)
	Network     NetworkOptions
}

// FetchResult is what Fetch read: the body (cut at the response cap when
// Truncated) and the HTTP status.
type FetchResult struct {
	Body      []byte
	Truncated bool
	Status    int
}

// Fetch sends one request that isn't a tool call (a GraphQL introspection
// query) through the hardened client. The credential is attached only to a
// request for o.Endpoint's origin: with a credential, a request for another
// origin is refused before it is sent. A credential (or a secret) over plain
// http to a remote host is refused unless o.Network.AllowInsecure. A body
// over the response cap comes back truncated, not as an error; a 401 drops
// a cached OAuth token. The body is refused with ErrSecretInResponse when it
// contains the credential (its ExtraSecrets included) or one of o.Secrets in
// any encoded form: it would become spec text. Errors never repeat the
// request URL.
func Fetch(ctx context.Context, req *http.Request, o FetchOptions) (FetchResult, error) {
	endpoint, err := parseEndpoint(o.Endpoint, "endpoint")
	if err != nil {
		return FetchResult{}, err
	}
	netOpts, err := httpOptions(o.Network)
	if err != nil {
		return FetchResult{}, err
	}
	var cred Credential
	if o.Credentials != nil {
		if cred, err = o.Credentials.Credential(ctx); err != nil {
			return FetchResult{}, fmt.Errorf("credentials: %w", err)
		}
		if cred.release != nil {
			defer cred.release()
		}
	}
	if _, err := credentialNames(cred); err != nil {
		return FetchResult{}, err
	}
	if (sendsCredential(cred) || len(o.Secrets) > 0) && !o.Network.AllowInsecure {
		if err := checkCredentialTransport(endpoint, "endpoint"); err != nil {
			return FetchResult{}, err
		}
	}
	client := httpx.NewClient(netOpts)
	defer client.CloseIdleConnections()
	red := redact.New(redact.Options{Secrets: withSchemeTokens(o.Secrets)})
	body, truncated, status, err := invoke.Fetch(ctx, invoke.Deps{Doer: client, Cred: cred.invoke(), Endpoint: endpoint, Redactor: red}, req)
	return FetchResult{Body: body, Truncated: truncated, Status: status}, err
}

// Redact masks each of secrets in s (raw, percent-encoded, base64 and
// JSON-escaped, and the token of a "<scheme> <token>" value), and the
// well-known token formats (GitHub, Slack and AWS keys, JWTs and the like),
// for text that may hold them: an error, a request or response to show.
func Redact(s string, secrets []string) string {
	return redact.New(redact.Options{Secrets: withSchemeTokens(secrets)}).String(s)
}

// withSchemeTokens is secrets, each followed by its bare token when it is
// written "<scheme> <token>" ("Bearer x"): an upstream may echo just that.
func withSchemeTokens(secrets []string) []string {
	var out []string
	for _, s := range secrets {
		if s == "" {
			continue
		}
		out = append(out, s)
		if tok := redact.SchemeToken(s); tok != "" {
			out = append(out, tok)
		}
	}
	return out
}

// sendsCredential reports whether c attaches anything.
func sendsCredential(c Credential) bool { return c.Type != "" && c.Type != "none" }

// invoke is c as invoke's credential (field by field: TestCredentialFields
// keeps the two in step).
func (c Credential) invoke() invoke.Credential {
	return invoke.Credential{Type: c.Type, Header: c.Header, Param: c.Param, Secret: c.Secret,
		Token: c.Token, Unauthorized: c.Unauthorized, ExtraSecrets: c.ExtraSecrets}
}
