// Package oauth gets OAuth 2.0 access tokens for an API (SPEC M6 design
// note: OAuth2): the client credentials grant, and the device
// authorization grant (RFC 8628) whose refresh token is kept by a
// RefreshStore (the OS keyring, behind a cross-process lock). Access tokens
// are only ever held in memory.
//
// Token endpoints are reached through the Doer the caller passes (plugit's
// hardened httpx client), so the SSRF guard and redirect policy apply.
// Errors carry the OAuth error code and a cleaned description, never a
// raw response body or a secret.
package oauth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/swayam5342/plugit/core/internal/httpx"
	"github.com/swayam5342/plugit/core/internal/naming"
)

// Flow is an OAuth grant plugit supports.
type Flow string

// Flows.
const (
	ClientCredentials Flow = "client_credentials"
	DeviceCode        Flow = "device_code"
)

const (
	maxResponse   = 1 << 20
	refreshEarly  = 60 * time.Second
	slowDownExtra = 5 * time.Second
	grantDevice   = "urn:ietf:params:oauth:grant-type:device_code"
)

// ErrNoRefreshToken means the device flow hasn't been run for this API.
var ErrNoRefreshToken = errors.New("no OAuth refresh token stored: run `plugit auth` for this API to sign in")

// ErrRefreshSave is wrapped by a RefreshStore's Refresh when the grant
// succeeded and only saving the rotated refresh token failed.
var ErrRefreshSave = errors.New("saving the rotated OAuth refresh token failed")

// Error is an error response from the authorization server.
type Error struct {
	Status      int
	Code        string
	Description string
}

func (e *Error) Error() string {
	msg := "OAuth token request failed"
	if e.Code != "" {
		msg += ": " + e.Code
	} else {
		msg += fmt.Sprintf(": HTTP %d", e.Status)
	}
	if e.Description != "" {
		msg += " (" + e.Description + ")"
	}
	return msg
}

// Config is an API's OAuth settings, with the client secret resolved.
type Config struct {
	Flow         Flow
	TokenURL     string
	DeviceURL    string
	ClientID     string
	ClientSecret string
	Scopes       []string
}

// RefreshStore holds a single-use refresh token. Refresh runs load → fn →
// save atomically under a cross-process lock; fn gets the stored token and
// returns the one to store next. Several plugit processes may serve the same
// API, and an authorization server that sees a refresh token reused can
// revoke the whole token family, so the load, the grant and the save must
// not interleave with another process's.
type RefreshStore interface {
	Refresh(ctx context.Context, fn func(current string) (next string, err error)) error
}

// Token is an authorization server's answer.
type Token struct {
	Access  string
	Refresh string
	Expiry  time.Time
}

// Source hands out a valid access token, fetching a new one when the
// cached one is about to expire. It is safe for concurrent use.
type Source struct {
	cfg    Config
	doer   httpx.Doer
	store  RefreshStore
	now    func() time.Time
	logger *slog.Logger

	mu      sync.Mutex
	access  string
	expiry  time.Time
	refresh string // the last refresh token this Source used or got
	// pending is a rotated refresh token whose save failed; it replaced
	// pendingOver, which the store still holds. Refreshes present pending
	// (and retry the save) while the store holds pendingOver.
	pending     string
	pendingOver string
}

// NewSource builds a Source. store is used by the device flow; now is the
// clock (time.Now if nil); logger gets warnings (discarded if nil).
func NewSource(cfg Config, doer httpx.Doer, store RefreshStore, now func() time.Time, logger *slog.Logger) *Source {
	if now == nil {
		now = time.Now
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	return &Source{cfg: cfg, doer: doer, store: store, now: now, logger: logger}
}

// Token returns an access token, from cache when it has more than a minute
// left. Concurrent callers wait for one fetch.
func (s *Source) Token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.access != "" && (s.expiry.IsZero() || s.now().Before(s.expiry.Add(-refreshEarly))) {
		return s.access, nil
	}
	var tok *Token
	var err error
	switch s.cfg.Flow {
	case ClientCredentials:
		form := url.Values{"grant_type": {"client_credentials"}}
		if len(s.cfg.Scopes) > 0 {
			form.Set("scope", strings.Join(s.cfg.Scopes, " "))
		}
		tok, err = request(ctx, s.cfg, s.doer, s.cfg.TokenURL, form, s.secrets())
	case DeviceCode:
		tok, err = s.refreshGrant(ctx)
	default:
		return "", fmt.Errorf("unknown OAuth flow %q", s.cfg.Flow)
	}
	if err != nil {
		return "", err
	}
	s.access, s.expiry = tok.Access, time.Time{}
	if !tok.Expiry.IsZero() {
		s.expiry = s.now().Add(tok.Expiry.Sub(time.Time{}))
	}
	return s.access, nil
}

// refreshGrant exchanges the stored refresh token for an access token inside
// the store's lock, so the token it presents is the latest one any process
// stored, and the rotated one is saved before another process can load.
// s.mu is held.
func (s *Source) refreshGrant(ctx context.Context) (*Token, error) {
	if s.store == nil {
		return nil, ErrNoRefreshToken
	}
	var tok *Token
	var stored, used, next string
	err := s.store.Refresh(ctx, func(current string) (string, error) {
		stored = current
		// The stored token is the latest unless an earlier save of ours
		// failed and the store still holds the token ours replaced. If
		// current differs from s.refresh, another process (or a fresh
		// plugit auth) has rotated it since: use current, never the stale
		// value this Source last saw.
		used = current
		if s.pending != "" && current == s.pendingOver {
			used = s.pending
		}
		s.refresh = used
		form := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {used}}
		t, err := request(ctx, s.cfg, s.doer, s.cfg.TokenURL, form, s.secrets())
		if err != nil {
			return "", err
		}
		tok, next = t, used
		if t.Refresh != "" {
			next = t.Refresh
		}
		return next, nil
	})
	switch {
	case err == nil:
		s.refresh, s.pending, s.pendingOver = next, "", ""
	case errors.Is(err, ErrRefreshSave) && tok != nil:
		// The grant worked, so the token we presented is spent: keep the
		// rotated one in memory, present it while the store still holds
		// what it replaced, and retry the save then.
		s.pending, s.pendingOver, s.refresh = next, stored, next
		s.logger.Warn("could not save the rotated OAuth refresh token; keeping it in memory and retrying on the next refresh", "err", err)
	default:
		return nil, err
	}
	return tok, nil
}

// Invalidate drops the cached access token (after the API answered 401).
func (s *Source) Invalidate() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.access = ""
}

// Secrets are the values to redact: the client secret, the refresh token
// and the current access token.
func (s *Source) Secrets() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append(s.secrets(), s.access)
}

func (s *Source) secrets() []string {
	return []string{s.cfg.ClientSecret, s.refresh}
}

// Device is a started device authorization (RFC 8628 §3.2).
type Device struct {
	UserCode                string
	VerificationURI         string
	VerificationURIComplete string
	ExpiresIn               time.Duration
	Interval                time.Duration
	deviceCode              string
}

// StartDevice asks the authorization server for a device and user code.
func StartDevice(ctx context.Context, cfg Config, doer httpx.Doer) (*Device, error) {
	form := url.Values{}
	if len(cfg.Scopes) > 0 {
		form.Set("scope", strings.Join(cfg.Scopes, " "))
	}
	var out struct {
		DeviceCode              string `json:"device_code"`
		UserCode                string `json:"user_code"`
		VerificationURI         string `json:"verification_uri"`
		VerificationURL         string `json:"verification_url"`
		VerificationURIComplete string `json:"verification_uri_complete"`
		ExpiresIn               int    `json:"expires_in"`
		Interval                int    `json:"interval"`
	}
	if err := post(ctx, cfg, doer, cfg.DeviceURL, form, []string{cfg.ClientSecret}, &out); err != nil {
		return nil, err
	}
	uri := out.VerificationURI
	if uri == "" {
		uri = out.VerificationURL
	}
	if out.DeviceCode == "" || out.UserCode == "" || uri == "" {
		return nil, errors.New("the device authorization response is missing device_code, user_code or verification_uri")
	}
	d := &Device{
		UserCode:                naming.CleanText(out.UserCode, 64),
		VerificationURI:         cleanURL(uri),
		VerificationURIComplete: cleanURL(out.VerificationURIComplete),
		ExpiresIn:               time.Duration(max(out.ExpiresIn, 0)) * time.Second,
		Interval:                time.Duration(max(out.Interval, 5)) * time.Second,
		deviceCode:              out.DeviceCode,
	}
	if out.Interval > 0 {
		d.Interval = time.Duration(out.Interval) * time.Second
	}
	if d.ExpiresIn == 0 {
		d.ExpiresIn = 15 * time.Minute
	}
	if d.VerificationURI == "" {
		return nil, errors.New("the device authorization response has an unusable verification_uri")
	}
	return d, nil
}

// cleanURL keeps only http(s) URLs, cleaned of control characters.
func cleanURL(s string) string {
	u, err := url.Parse(naming.CleanText(s, 512))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return u.String()
}

// Wait polls until the user approves, denies, or the code expires. sleep
// waits between polls (it should return ctx.Err() when ctx is done).
func (d *Device) Wait(ctx context.Context, cfg Config, doer httpx.Doer, sleep func(context.Context, time.Duration) error) (*Token, error) {
	interval := d.Interval
	var waited time.Duration
	form := url.Values{"grant_type": {grantDevice}, "device_code": {d.deviceCode}}
	for {
		if waited >= d.ExpiresIn {
			return nil, errors.New("the device code expired before sign-in finished; run plugit auth again")
		}
		if err := sleep(ctx, interval); err != nil {
			return nil, err
		}
		waited += interval
		tok, err := request(ctx, cfg, doer, cfg.TokenURL, form, []string{cfg.ClientSecret})
		var oe *Error
		switch {
		case err == nil:
			return tok, nil
		case errors.As(err, &oe) && oe.Code == "authorization_pending":
		case errors.As(err, &oe) && oe.Code == "slow_down":
			interval += slowDownExtra
		default:
			return nil, err
		}
	}
}

// request posts a token request and decodes a token.
func request(ctx context.Context, cfg Config, doer httpx.Doer, endpoint string, form url.Values, secrets []string) (*Token, error) {
	var out struct {
		AccessToken  string `json:"access_token"`
		TokenType    string `json:"token_type"`
		ExpiresIn    int64  `json:"expires_in"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := post(ctx, cfg, doer, endpoint, form, secrets, &out); err != nil {
		return nil, err
	}
	switch {
	case out.AccessToken == "":
		return nil, errors.New("the token response has no access_token")
	case out.TokenType != "" && !strings.EqualFold(out.TokenType, "bearer"):
		return nil, fmt.Errorf("unsupported token type %q (plugit sends bearer tokens)", naming.CleanText(out.TokenType, 20))
	case invalidToken(out.AccessToken) || invalidToken(out.RefreshToken):
		return nil, errors.New("the token response has an invalid token (control characters or spaces)")
	}
	tok := &Token{Access: out.AccessToken, Refresh: out.RefreshToken}
	if out.ExpiresIn > 0 {
		tok.Expiry = time.Time{}.Add(time.Duration(out.ExpiresIn) * time.Second)
	}
	return tok, nil
}

func invalidToken(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r == 0x7f })
}

// post sends a form to the authorization server and decodes the JSON
// answer into out. The client authenticates with HTTP Basic when it has a
// secret (RFC 6749 §2.3.1), else by client_id in the form.
func post(ctx context.Context, cfg Config, doer httpx.Doer, endpoint string, form url.Values, secrets []string, out any) error {
	if cfg.ClientSecret == "" {
		form.Set("client_id", cfg.ClientID)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("OAuth request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	if cfg.ClientSecret != "" {
		req.SetBasicAuth(url.QueryEscape(cfg.ClientID), url.QueryEscape(cfg.ClientSecret))
	}
	resp, err := doer.Do(req)
	if err != nil {
		return fmt.Errorf("OAuth request to %s failed: %w", hostOf(endpoint), unwrapURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return fmt.Errorf("reading the OAuth response: %w", err)
	}
	if len(body) > maxResponse {
		return errors.New("the OAuth response is too large")
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error       string `json:"error"`
			Description string `json:"error_description"`
		}
		_ = json.Unmarshal(body, &e)
		desc := naming.CleanText(e.Description, 200)
		for _, s := range secrets {
			if s != "" {
				desc = strings.ReplaceAll(desc, s, "***")
			}
		}
		return &Error{Status: resp.StatusCode, Code: naming.CleanText(e.Error, 64), Description: desc}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return errors.New("the OAuth response isn't valid JSON")
	}
	return nil
}

func hostOf(endpoint string) string {
	if u, err := url.Parse(endpoint); err == nil {
		return u.Host
	}
	return "the token endpoint"
}

// unwrapURL drops *url.Error, whose message repeats the URL.
func unwrapURL(err error) error {
	if ue, ok := errors.AsType[*url.Error](err); ok {
		return ue.Err
	}
	return err
}
