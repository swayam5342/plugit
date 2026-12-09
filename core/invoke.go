package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/swayam5342/plugit/internal/invoke"
	"github.com/swayam5342/plugit/internal/mcpserver"
	"github.com/swayam5342/plugit/internal/policy"
	"github.com/swayam5342/plugit/internal/schema"
)

// Result is one call's outcome as the model would see it: Text is shaped
// and redacted, IsError marks a failed call, and Code is the call-log code
// ("HTTP 200", "transport error", a GraphQL code).
type Result struct {
	Code    string
	IsError bool
	Text    string
}

// Invoke makes one call to a tool of cfg (by name or operation key), with
// cfg's policy, credentials, fixed params, network settings and redaction,
// as a server would (a one-off: no rate limit applies and nothing is
// recorded). It refuses a denied tool and one that needs confirmation. The error is non-nil when the call is refused or its
// arguments are invalid, and when it fails getting a credential or on the
// network: then the Result says what the model would see, and the error
// matches ErrPrivateAddress, ErrRedirectBlocked, ErrTooManyRedirects, the
// context's error or the credential source's error with errors.Is. Its text
// is redacted.
func Invoke(ctx context.Context, cfg ServerConfig, tool string, args map[string]any) (Result, error) {
	mc, client, err := build(ctx, cfg)
	if err != nil {
		return Result{}, err
	}
	defer client.CloseIdleConnections()
	var st mcpserver.Tool
	found := false
	for _, t := range mc.Tools {
		if t.Tool.Name == tool || string(t.Tool.Key) == tool {
			st, found = t, true
			break
		}
	}
	if !found {
		return Result{}, fmt.Errorf("no tool %q in the selection", tool)
	}
	t := st.Tool
	switch dec := policy.Check(t.Safety, mc.Mode, st.Override); dec.Decision {
	case policy.Allow:
	case policy.Confirm:
		return Result{}, fmt.Errorf("%s: %s and needs confirmation, which Invoke can't ask for", t.Name, dec.Reason)
	default:
		return Result{}, fmt.Errorf("%s: denied by policy: %s", t.Name, dec.Reason)
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", t.Name, err)
	}
	if err := schema.NewValidator(t).Validate(raw); err != nil {
		return Result{}, errors.New(mc.Redactor.String(t.Name + ": " + err.Error()))
	}
	decoded, err := schema.DecodeArgs(raw)
	if err != nil {
		return Result{}, fmt.Errorf("%s: %w", t.Name, err)
	}

	// Capture why a call failed before any response, for errors.Is.
	var cause []error
	doer := doerFunc(func(req *http.Request) (*http.Response, error) {
		resp, err := client.Do(req) // #nosec G704 -- the hardened httpx client: its SSRF guard checks the dialed IP
		if err != nil {
			for _, k := range []error{ErrPrivateAddress, ErrRedirectBlocked, ErrTooManyRedirects, context.DeadlineExceeded, context.Canceled} {
				if errors.Is(err, k) {
					cause = append(cause, k)
				}
			}
			if cause == nil {
				cause = []error{errNetwork}
			}
		}
		return resp, err
	})
	cred := mc.Cred
	if tok := cred.Token; tok != nil {
		cred.Token = func(ctx context.Context) (string, error) {
			s, err := tok(ctx)
			if err != nil {
				cause = append(cause, err)
			}
			return s, err
		}
	}
	r := invoke.Perform(ctx, invoke.Deps{Proto: mc.Proto, Doer: doer, Cred: cred, Endpoint: mc.Endpoint, Redactor: mc.Redactor},
		t, decoded, st.Fields)
	res := Result{Code: r.Code, IsError: r.IsError, Text: r.Text}
	if cause != nil {
		return res, callError{msg: r.Text, causes: cause}
	}
	return res, nil
}

// errNetwork is the cause of a network failure no sentinel describes.
var errNetwork = errors.New("network error")

type doerFunc func(*http.Request) (*http.Response, error)

func (f doerFunc) Do(req *http.Request) (*http.Response, error) { return f(req) }

// callError is a failed call: the redacted result text, unwrapping to the
// causes (never the raw network error, whose text holds the request URL).
type callError struct {
	msg    string
	causes []error
}

func (e callError) Error() string   { return e.msg }
func (e callError) Unwrap() []error { return e.causes }
