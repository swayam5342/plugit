package core

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/swayam5342/plugit/core/internal/invoke"
	"github.com/swayam5342/plugit/core/internal/mcpserver"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/internal/redact"
	"github.com/swayam5342/plugit/core/internal/schema"
	"github.com/swayam5342/plugit/core/model"
)

// Result is one call's outcome as the model would see it: Text is shaped
// and redacted, IsError marks a failed call, Code is the call-log code
// ("HTTP 200", "transport error", a GraphQL code) and Status the HTTP
// status (0 when the call failed before any response).
type Result struct {
	Code    string
	Status  int
	IsError bool
	Text    string
}

// InvokeOptions adjust one Invoke. The zero value is the safe default.
type InvokeOptions struct {
	// Confirmed allows a tool the policy asks to confirm (the caller asked
	// its user first). A denied tool is refused whatever it says.
	Confirmed bool
	// Trace, when set, gets a redacted copy of each request before it is
	// sent (to show it).
	Trace func(Request)
}

// Request is an outgoing request, as InvokeOptions.Trace shows it: every
// secret and credential is masked in the URL, the headers and the body.
type Request struct {
	Method, URL string
	Header      http.Header
	Body        []byte
}

// Decide is what a server in mode does with a call to a tool of safety s
// whose Override.Policy is policy: "allow", "confirm" (it asks first) or
// "deny", and why for the last two. mode "" is read-only; a mode or policy
// that doesn't parse denies.
func Decide(s model.Safety, mode, policyName string) (decision, reason string) {
	m, err := policy.ParseMode(cmp.Or(mode, string(policy.ReadOnly)))
	if err != nil {
		return "deny", err.Error()
	}
	o, err := policy.ParseOverride(policyName)
	if err != nil {
		return "deny", err.Error()
	}
	d := policy.Check(s, m, o)
	switch d.Decision {
	case policy.Allow:
		return "allow", d.Reason
	case policy.Confirm:
		return "confirm", d.Reason
	}
	return "deny", d.Reason
}

// Invoke makes one call to a tool of cfg (by name or operation key), with
// cfg's policy, credentials, fixed params, network settings and redaction,
// as a server would (a one-off: no rate limit applies and nothing is
// recorded). It refuses a denied tool, and one that needs confirmation
// unless opts.Confirmed. The error is non-nil when the call is refused or its
// arguments are invalid, and when it fails getting a credential or on the
// network: then the Result says what the model would see, and the error
// matches ErrPrivateAddress, ErrRedirectBlocked, ErrTooManyRedirects, the
// context's error or the credential source's error with errors.Is. Its text
// is redacted. The Result is the zero value exactly when Invoke refused
// before trying the call (a bad cfg, an unknown tool, the policy, invalid
// arguments); once the call is tried it is set, even on failure.
func Invoke(ctx context.Context, cfg ServerConfig, tool string, args map[string]any, opts InvokeOptions) (Result, error) {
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
		if !opts.Confirmed {
			return Result{}, fmt.Errorf("%s: %s and needs confirmation (InvokeOptions.Confirmed)", t.Name, dec.Reason)
		}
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
		if opts.Trace != nil {
			opts.Trace(traced(req, mc.Redactor))
		}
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
	res := Result{Code: r.Code, Status: r.Status, IsError: r.IsError, Text: r.Text}
	if cause != nil {
		return res, callError{msg: r.Text, causes: cause}
	}
	return res, nil
}

// traced is req as Trace shows it, redacted.
func traced(req *http.Request, red *redact.Redactor) Request {
	r := Request{Method: req.Method, URL: red.URL(req.URL), Header: red.Header(req.Header)}
	if req.GetBody != nil {
		if body, err := req.GetBody(); err == nil {
			data, _ := io.ReadAll(body)
			_ = body.Close()
			if len(data) > 0 {
				r.Body = red.Bytes(data)
			}
		}
	}
	return r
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
