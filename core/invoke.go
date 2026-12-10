package core

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/swayam5342/plugit/core/internal/invoke"
	"github.com/swayam5342/plugit/core/internal/mcpserver"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/internal/redact"
	"github.com/swayam5342/plugit/core/internal/schema"
	"github.com/swayam5342/plugit/core/model"
)

// CallResult is one call's outcome as the model would see it: Text is
// shaped and redacted, IsError marks a failed call, Code is the call-log
// code ("HTTP 200", "transport error", a GraphQL code) and Status the HTTP
// status (0 when the call failed before any response).
type CallResult struct {
	Code    string
	Status  int
	IsError bool
	Text    string
}

// InvokeOptions adjust one Server.Invoke. The zero value is the safe default.
type InvokeOptions struct {
	// Confirmed allows a tool the policy asks to confirm (the caller asked
	// its user first). A denied tool is refused whatever it says.
	Confirmed bool
	// Trace, when set, gets a redacted copy of each request before it is
	// sent (to show it).
	Trace func(TracedRequest)
}

// TracedRequest is an outgoing request, as InvokeOptions.Trace shows it:
// every secret and credential is masked in the URL, the headers and the body.
type TracedRequest struct {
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

// Invoke makes one call to a tool of the server (by name or operation key),
// with its policy, credential, fixed params, network settings and
// redaction, reusing its clients. It is out-of-band: no rate limit applies
// and nothing is recorded. It refuses a denied tool, and one that needs
// confirmation unless opts.Confirmed. The error is non-nil when the call is
// refused or its arguments are invalid, and when it fails getting a
// credential or on the network: then the CallResult says what the model
// would see, and the error matches ErrPrivateAddress, ErrRedirectBlocked,
// ErrTooManyRedirects, the context's error or the credential source's error
// with errors.Is. Its text is redacted. The CallResult is the zero value
// exactly when Invoke refused before trying the call (a closed server, an
// unknown tool, the policy, invalid arguments); once the call is tried it is
// set, even on failure. Close cancels a call in flight. Calls may run at once.
func (s *Server) Invoke(ctx context.Context, tool string, args map[string]any, opts InvokeOptions) (CallResult, error) {
	if s.ctx.Err() != nil {
		return CallResult{}, http.ErrServerClosed
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer context.AfterFunc(s.ctx, cancel)()
	mc, client := &s.cfg, s.client
	var st mcpserver.Tool
	found := false
	for _, t := range mc.Tools {
		if t.Tool.Name == tool || string(t.Tool.Key) == tool {
			st, found = t, true
			break
		}
	}
	if !found {
		return CallResult{}, fmt.Errorf("no tool %q in the selection", tool)
	}
	t := st.Tool
	switch dec := policy.Check(t.Safety, mc.Mode, st.Override); dec.Decision {
	case policy.Allow:
	case policy.Confirm:
		if !opts.Confirmed {
			return CallResult{}, fmt.Errorf("%s: %s and needs confirmation (InvokeOptions.Confirmed)", t.Name, dec.Reason)
		}
	default:
		return CallResult{}, fmt.Errorf("%s: denied by policy: %s", t.Name, dec.Reason)
	}
	raw, err := json.Marshal(args)
	if err != nil {
		return CallResult{}, fmt.Errorf("%s: %w", t.Name, err)
	}
	if err := schema.NewValidator(t).Validate(raw); err != nil {
		return CallResult{}, errors.New(mc.Redactor.String(t.Name + ": " + err.Error()))
	}
	decoded, err := schema.DecodeArgs(raw)
	if err != nil {
		return CallResult{}, fmt.Errorf("%s: %w", t.Name, err)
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
	res := CallResult{Code: r.Code, Status: r.Status, IsError: r.IsError, Text: r.Text}
	if cause != nil {
		return res, callError{msg: r.Text, causes: cause}
	}
	return res, nil
}

// Tools returns the tools the server lists, as the model sees them (final
// names, without the fixed and credential params or a body left with no
// field to set, the mode and "deny" policies applied), in tools/list order.
// InputSchema(t, nil) of each is its tools/list schema. They are copies: changing them
// changes nothing in the server.
func (s *Server) Tools() []model.Tool {
	var out []model.Tool
	_ = json.Unmarshal(s.tools, &out) // NewServer encoded them, so this can't fail; decoding makes a deep copy
	return out
}

// listedJSON is the tools mc lists, in tools/list order (the MCP SDK sorts
// by name), as the JSON a manifest stores them in.
func listedJSON(mc mcpserver.Config) ([]byte, error) {
	out := []model.Tool{}
	for _, st := range mc.Tools {
		if policy.Lists(st.Tool.Safety, mc.Mode) && st.Override != policy.OverrideDeny {
			t := st.Tool
			t.Params = slices.DeleteFunc(slices.Clone(t.Params), func(p model.Param) bool { return p.Hidden })
			// A body whose every field is fixed can't be sent by the model; left
			// in, Prepare would flatten it again and show the fixed fields.
			if t.HTTP != nil && t.HTTP.Body != nil && !slices.ContainsFunc(t.Params, func(p model.Param) bool {
				return p.Bind.In == model.InBody || p.Bind.In == model.InBodyRoot
			}) {
				h := *t.HTTP
				h.Body = nil
				t.HTTP = &h
			}
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b model.Tool) int { return strings.Compare(a.Name, b.Name) })
	return json.Marshal(out)
}

// traced is req as Trace shows it, redacted.
func traced(req *http.Request, red *redact.Redactor) TracedRequest {
	r := TracedRequest{Method: req.Method, URL: red.URL(req.URL), Header: red.Header(req.Header)}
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
