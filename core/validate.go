package core

import (
	"cmp"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/swayam5342/plugit/core/internal/httpx"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/har"
	"github.com/swayam5342/plugit/core/internal/schema"
)

// The upper limits config.Validate applies to network.timeout and
// network.max_response_bytes.
const (
	maxTimeout       = 10 * time.Minute
	maxResponseBytes = 64 << 20
)

var headerNameRe = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,256}$")

func isSpaceOrControl(r rune) bool { return r <= ' ' || r == 0x7f }

// checkFixed refuses what config.Validate refuses in fixed params: an empty
// name or one with spaces or control characters, a name listed twice (in
// any case), and a header plugit sets itself (auth, cookies, hop-by-hop,
// Host, Proxy-*, X-Forwarded-*) or with an invalid name.
func checkFixed(fixed []Fixed) error {
	seen := map[string]bool{}
	for _, f := range fixed {
		name := strings.ToLower(f.Name)
		switch {
		case f.Name == "" || strings.ContainsFunc(f.Name, isSpaceOrControl):
			return errors.New("fixed param: a name must be non-empty, without spaces or control characters")
		case seen[name]:
			return fmt.Errorf("fixed param %q is listed twice", f.Name)
		case f.In == "header" && (!headerNameRe.MatchString(f.Name) || schema.IsForbiddenHeader(f.Name)):
			return fmt.Errorf("fixed param %q can't be a fixed header (auth and hop-by-hop headers are set by plugit)", f.Name)
		}
		seen[name] = true
	}
	return nil
}

// credentialNames checks a credential and returns the header or query
// parameter it sets, which is hidden from the model and redacted by name.
func credentialNames(c Credential) ([]string, error) {
	switch c.Type {
	case "", "none", "bearer", "basic":
		return nil, nil
	case "header":
		if !headerNameRe.MatchString(c.Header) || (schema.IsForbiddenHeader(c.Header) && !strings.EqualFold(c.Header, "Authorization")) {
			return nil, errors.New("credentials: Header must be a valid header name other than an auth or hop-by-hop header like Host or Cookie")
		}
		return []string{c.Header}, nil
	case "query":
		if c.Param == "" || strings.ContainsFunc(c.Param, isSpaceOrControl) {
			return nil, errors.New("credentials: a query credential needs Param, a name without spaces or control characters")
		}
		return []string{c.Param}, nil
	}
	return nil, fmt.Errorf("credentials: unknown type %q (use none, bearer, header, query or basic)", c.Type)
}

// parseEndpoint checks a URL credentials may go to (what names it):
// absolute http(s), a host, no userinfo, query or fragment. The URL is never
// echoed (it may carry a key).
func parseEndpoint(raw, what string) (*url.URL, error) {
	u, err := url.Parse(raw)
	switch {
	case raw == "":
		return nil, fmt.Errorf("no %s", what)
	case err != nil, u.Scheme != "http" && u.Scheme != "https", u.Host == "":
		return nil, fmt.Errorf("the %s must be an absolute http(s) URL", what)
	case u.User != nil:
		return nil, fmt.Errorf("the %s must not contain credentials", what)
	case u.RawQuery != "" || u.ForceQuery || u.Fragment != "":
		return nil, fmt.Errorf("the %s must not have a query or fragment", what)
	}
	return u, nil
}

// InsecureEndpoint reports whether a credential sent to raw would cross the
// network unencrypted: raw is a plain-http URL whose host isn't localhost or
// a loopback IP. NewServer and Fetch refuse to send credentials
// there unless NetworkOptions.AllowInsecure; OAuth URLs never may be. An
// unparsable URL is false (the endpoint checks refuse it).
func InsecureEndpoint(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && plainHTTPRemote(u)
}

func plainHTTPRemote(u *url.URL) bool {
	if u.Scheme != "http" {
		return false
	}
	host := u.Hostname()
	ip := net.ParseIP(host)
	return !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback())
}

// checkCredentialTransport refuses plain http to a remote host when a
// credential is sent (SPEC T8); http to loopback is allowed.
func checkCredentialTransport(u *url.URL, what string) error {
	if !plainHTTPRemote(u) {
		return nil
	}
	return fmt.Errorf("the %s must be https when a credential is sent: plain http would send it unencrypted "+
		"(NetworkOptions.AllowInsecure allows it)", what)
}

// checkOAuthURL is config's validateOAuthURL: an OAuth token or device URL
// carries the client secret or refresh token, so it must be https (http
// only to loopback), and AllowInsecure doesn't relax it.
func checkOAuthURL(raw, what string) error {
	u, err := parseEndpoint(raw, what)
	if err != nil {
		return err
	}
	if plainHTTPRemote(u) {
		return fmt.Errorf("the %s must be https (plain http is only allowed to localhost)", what)
	}
	return nil
}

// checkNetwork refuses NetworkOptions limits config refuses.
func checkNetwork(o NetworkOptions) error {
	if o.Timeout < 0 || o.Timeout > maxTimeout {
		return fmt.Errorf("NetworkOptions: Timeout must be between 0 (the default) and %v", maxTimeout)
	}
	if o.MaxResponseBytes < 0 || o.MaxResponseBytes > maxResponseBytes {
		return fmt.Errorf("NetworkOptions: MaxResponseBytes must be between 0 (the default) and %d", maxResponseBytes)
	}
	if o.MaxSpecBytes < 0 || o.MaxSpecBytes > har.MaxInputBytes {
		return fmt.Errorf("NetworkOptions: MaxSpecBytes must be between 0 (the default) and %d", har.MaxInputBytes)
	}
	return nil
}

// httpOptions resolves NetworkOptions to the hardened client's settings,
// with the safe defaults for zero fields.
func httpOptions(o NetworkOptions) (httpx.Options, error) {
	if err := checkNetwork(o); err != nil {
		return httpx.Options{}, err
	}
	return httpx.Options{
		AllowPrivate:     o.AllowPrivate,
		Timeout:          cmp.Or(o.Timeout, httpx.DefaultTimeout),
		MaxResponseBytes: cmp.Or(o.MaxResponseBytes, httpx.DefaultMaxResponseBytes),
	}, nil
}
