package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/swayam5342/plugit/core/internal/httpx"
	"github.com/swayam5342/plugit/core/internal/oauth"
)

// OAuthCredentials is a CredentialSource of OAuth access tokens: each call
// gets a cached token, fetching a new one when it is about to expire, and a
// 401 drops it. The client secret and tokens are redacted. Credential
// refuses what config refuses: a Flow other than "client_credentials" or
// "device_code", a missing or malformed ClientID, a scope with spaces, a
// DeviceURL with client_credentials or none with device_code, and a TokenURL
// or DeviceURL that isn't https (or http to loopback), whatever
// Network.AllowInsecure says. Each NewServer and each Fetch gets its own
// credential and token cache (and the device flow rotates the refresh
// token); a server's calls, Server.Invoke included, share it.
func OAuthCredentials(cfg OAuthConfig) CredentialSource { return oauthSource{cfg} }

type oauthSource struct{ cfg OAuthConfig }

func (o oauthSource) Credential(context.Context) (Credential, error) {
	c, client, err := o.cfg.client()
	if err != nil {
		return Credential{}, err
	}
	src := oauth.NewSource(c, client, o.cfg.Store, nil, o.cfg.Logger)
	return Credential{Type: "bearer", Token: src.Token, Unauthorized: src.Invalidate, ExtraSecrets: []string{o.cfg.ClientSecret},
		release: client.CloseIdleConnections}, nil
}

// client checks cfg and returns it as oauth's config, with the hardened
// client its endpoints are reached through.
func (cfg OAuthConfig) client() (oauth.Config, upstream, error) {
	opts, err := httpOptions(cfg.Network)
	if err != nil {
		return oauth.Config{}, nil, fmt.Errorf("oauth: %w", err)
	}
	if err := cfg.check(); err != nil {
		return oauth.Config{}, nil, err
	}
	c := oauth.Config{Flow: oauth.Flow(cfg.Flow), TokenURL: cfg.TokenURL, DeviceURL: cfg.DeviceURL,
		ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Scopes: cfg.Scopes}
	return c, httpx.NewClient(opts), nil
}

// check is config's validateOAuth for the settings an OAuthConfig carries.
func (cfg OAuthConfig) check() error {
	if err := checkOAuthURL(cfg.TokenURL, "OAuth TokenURL"); err != nil {
		return err
	}
	if cfg.ClientID == "" || len(cfg.ClientID) > 256 || strings.ContainsFunc(cfg.ClientID, isSpaceOrControl) {
		return errors.New("oauth: ClientID is required (no spaces, at most 256 characters)")
	}
	for _, s := range cfg.Scopes {
		if s == "" || strings.ContainsFunc(s, isSpaceOrControl) {
			return errors.New("oauth: scopes are single words without spaces")
		}
	}
	switch oauth.Flow(cfg.Flow) {
	case oauth.ClientCredentials:
		if cfg.DeviceURL != "" {
			return errors.New("oauth: DeviceURL is only used with flow device_code")
		}
	case oauth.DeviceCode:
		return checkOAuthURL(cfg.DeviceURL, "OAuth DeviceURL")
	default:
		return errors.New("oauth: Flow must be client_credentials or device_code")
	}
	return nil
}

// DeviceSignIn is a started OAuth device-flow sign-in (RFC 8628): show the
// user VerificationURI and UserCode (VerificationURIComplete, when set,
// fills the code in), then Wait. The text fields are cleaned of control
// characters.
type DeviceSignIn struct {
	UserCode, VerificationURI, VerificationURIComplete string
	ExpiresIn                                          time.Duration

	cfg OAuthConfig
	dev *oauth.Device
}

// StartDeviceSignIn asks cfg's authorization server for a device and user
// code. cfg.Flow must be "device_code"; cfg is checked as OAuthCredentials
// checks it, and the server is reached with cfg.Network's settings.
func StartDeviceSignIn(ctx context.Context, cfg OAuthConfig) (*DeviceSignIn, error) {
	if cfg.Flow != string(oauth.DeviceCode) {
		return nil, errors.New("oauth: device sign-in needs flow device_code")
	}
	c, client, err := cfg.client()
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	dev, err := oauth.StartDevice(ctx, c, client)
	if err != nil {
		return nil, err
	}
	return &DeviceSignIn{UserCode: dev.UserCode, VerificationURI: dev.VerificationURI,
		VerificationURIComplete: dev.VerificationURIComplete, ExpiresIn: dev.ExpiresIn, cfg: cfg, dev: dev}, nil
}

// Wait polls the authorization server until the user approves (it returns
// the refresh token to keep in the RefreshStore; "" when the server issued
// none), denies, or the code expires. sleep waits between polls and returns
// ctx.Err() when ctx is done; nil sleeps for real.
func (d *DeviceSignIn) Wait(ctx context.Context, sleep func(context.Context, time.Duration) error) (refreshToken string, err error) {
	if sleep == nil {
		sleep = sleepCtx
	}
	c, client, err := d.cfg.client()
	if err != nil {
		return "", err
	}
	defer client.CloseIdleConnections()
	tok, err := d.dev.Wait(ctx, c, client, sleep)
	if err != nil {
		return "", err
	}
	return tok.Refresh, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
