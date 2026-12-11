package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"time"

	"github.com/swayam5342/plugit/core/internal/curate"
	"github.com/swayam5342/plugit/core/internal/jsonpick"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/model"
)

// Override customizes one selected tool. Empty fields keep the generated
// value. Policy can tighten the server's mode, never lift it; RateLimit is
// "N/sec", "N/min" or "N/hour"; ResponseFields keeps only those fields of a
// REST tool's result (GraphQL compiles them into its document at Load:
// LoadOptions.ResponseFields); LintIgnore hides those lint rules for the
// tool.
type Override struct {
	Name, Description string
	Policy            Policy
	RateLimit         string
	ResponseFields    []string
	LintIgnore        []string
}

// Selection says which of a manifest's tools are served: the listed keys,
// with their overrides, narrowed by the include-tags, methods (REST only)
// and safety filters; with no keys listed, the filters select from the whole
// manifest. A Selection with neither selects nothing.
type Selection struct {
	Tools                        map[model.OpKey]Override
	IncludeTags, Methods, Safety []string
}

// Selected is a manifest's tools after Select: final names, descriptions
// and per-tool settings. Its zero value selects nothing.
type Selected struct {
	tools   []curate.Selected
	missing []model.OpKey
	over    map[model.OpKey]Override
}

// Tools returns the selected tools, with their final names and descriptions.
func (s Selected) Tools() []model.Tool {
	out := make([]model.Tool, len(s.tools))
	for i, st := range s.tools {
		out[i] = st.Tool
	}
	return out
}

// Missing returns the listed keys the manifest no longer has.
func (s Selected) Missing() []model.OpKey { return append([]model.OpKey(nil), s.missing...) }

// Select applies sel to m's tools. prefix is the tool-name prefix the
// manifest was loaded with (LoadOptions.Prefix); it is added to override
// names too. It fails on a clashing or overlong final name, and on an
// override whose Policy, RateLimit or ResponseFields doesn't parse.
func Select(m *model.Manifest, sel Selection, prefix string) (Selected, error) {
	if m == nil {
		return Selected{}, errors.New("select: no manifest")
	}
	for k, o := range sel.Tools {
		if _, err := policy.ParseOverride(string(o.Policy)); err != nil {
			return Selected{}, fmt.Errorf("tool %s: policy: %w", k, err)
		}
		if o.RateLimit != "" {
			if _, err := policy.ParseRate(o.RateLimit); err != nil {
				return Selected{}, fmt.Errorf("tool %s: rate limit: %w", k, err)
			}
		}
		if _, err := jsonpick.Parse(o.ResponseFields); err != nil {
			return Selected{}, fmt.Errorf("tool %s: response fields: %w", k, err)
		}
	}
	res, err := curate.Apply(m.Tools, sel.curate(), prefix)
	if err != nil {
		return Selected{}, err
	}
	return Selected{tools: res.Tools, missing: res.Missing, over: maps.Clone(sel.Tools)}, nil
}

// Credential is a resolved credential. It is attached only to requests for
// the server's Endpoint origin.
//
// Type is "" or "none" (no credential), "bearer" (Authorization: Bearer
// Secret), "header" (Header: Secret), "query" (the Param query parameter)
// or "basic" (Secret is "user:password"). Token, when set, supplies the
// secret per call instead (an OAuth access token); Unauthorized, when set,
// is called after the upstream answers 401 (to drop a cached token).
// ExtraSecrets are other values of this credential that are never sent but,
// like Secret and the token, are redacted everywhere and refused in Fetch
// responses (OAuthCredentials puts the client secret here; a custom
// CredentialSource adds its own).
type Credential struct {
	Type, Header, Param, Secret string
	Token                       func(context.Context) (string, error)
	Unauthorized                func()
	ExtraSecrets                []string

	release func() // closes what the source opened (an OAuth token client)
}

// Close releases what the source opened for c (an OAuth token client's
// connections). A Server (on Close) and Fetch close the credentials they
// get; a caller that calls CredentialSource.Credential itself closes it
// when done. It is safe on any Credential.
func (c Credential) Close() {
	if c.release != nil {
		c.release()
	}
}

// CredentialSource supplies the server's credential. NewServer and Fetch
// call it once.
type CredentialSource interface {
	Credential(ctx context.Context) (Credential, error)
}

// RefreshStore holds an OAuth device-flow refresh token, which is single
// use. Refresh must run load → fn → save atomically, across processes: fn
// gets the stored token and returns the one to store next. When fn succeeded
// and only the save failed, Refresh returns an error wrapping ErrRefreshSave.
type RefreshStore interface {
	Refresh(ctx context.Context, fn func(current string) (next string, err error)) error
}

// OAuthConfig is an OAuth 2.0 client: Flow is "client_credentials" or
// "device_code". Store keeps the device flow's refresh token (nil for
// client_credentials). The token endpoint is reached with Network's
// settings (the private-address guard applies).
type OAuthConfig struct {
	Flow, TokenURL, DeviceURL, ClientID, ClientSecret string
	Scopes                                            []string
	Store                                             RefreshStore
	Network                                           NetworkOptions
	Logger                                            *slog.Logger
}

// NetworkOptions are the upstream network settings. The zero value is the
// safe default: private addresses refused, credentials never sent over plain
// http to a remote host, a 30 s timeout and a 1 MiB response cap.
// MaxSpecBytes is FetchSpec's cap only (0 is 20 MiB; at most 256 MiB, see
// MaxSpecBytes).
type NetworkOptions struct {
	AllowPrivate, AllowInsecure bool
	Timeout                     time.Duration
	MaxResponseBytes            int64
	MaxSpecBytes                int64
}

// Fixed is a parameter value the server sets on every call; the model never
// sees it. In is "query" (the REST default), "header" or "cookie" for REST,
// and "variable" (the GraphQL default) or "header" for GraphQL. A Secret
// value is redacted everywhere, and counts as a credential.
type Fixed struct {
	Name, In, Value string
	Secret          bool
}

// Recorder takes one record per call. Record must not block the call.
type Recorder interface {
	Record(CallRecord)
}

// CallRecord is one call. Every text field is already redacted. Outcome is
// "ok", "upstream_error", "denied", "invalid", "rate_limited" or "error".
type CallRecord struct {
	Time     time.Time
	API      string
	Toolset  string
	Tool     string
	Op       string
	Outcome  string
	Code     string
	Duration time.Duration
	Bytes    int
	Args     json.RawMessage
	Preview  string
	Error    string
}
