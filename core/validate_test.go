package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core/model"
)

func restServer(t *testing.T) ServerConfig {
	t.Helper()
	tool := protoFixtures[model.REST].tool
	m := &model.Manifest{Protocol: model.REST, Tools: []model.Tool{tool}}
	sel, err := Select(m, Selection{Tools: map[model.OpKey]Override{tool.Key: {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	return ServerConfig{Manifest: m, Selected: sel, Endpoint: "https://api.example.test"}
}

// The facade refuses what config.Validate refuses for fixed params and
// credentials: auth and hop-by-hop headers are set by plugit, never by a
// fixed param or a header credential.
func TestFixedAndCredentialHeadersRefused(t *testing.T) {
	for name, mod := range map[string]func(*ServerConfig){
		"fixed Authorization":   func(c *ServerConfig) { c.Fixed = []Fixed{{Name: "Authorization", In: "header", Value: "Bearer x"}} },
		"fixed Cookie":          func(c *ServerConfig) { c.Fixed = []Fixed{{Name: "Cookie", In: "header", Value: "a=b"}} },
		"fixed X-Forwarded-For": func(c *ServerConfig) { c.Fixed = []Fixed{{Name: "X-Forwarded-For", In: "header", Value: "1.2.3.4"}} },
		"fixed Host":            func(c *ServerConfig) { c.Fixed = []Fixed{{Name: "Host", In: "header", Value: "evil.test"}} },
		"fixed Proxy-Auth":      func(c *ServerConfig) { c.Fixed = []Fixed{{Name: "Proxy-Authorization", In: "header", Value: "x"}} },
		"fixed bad header name": func(c *ServerConfig) { c.Fixed = []Fixed{{Name: "X Bad", In: "header", Value: "v"}} },
		"fixed name with space": func(c *ServerConfig) { c.Fixed = []Fixed{{Name: "a b", Value: "v"}} },
		"fixed listed twice":    func(c *ServerConfig) { c.Fixed = []Fixed{{Name: "key", Value: "a"}, {Name: "KEY", Value: "b"}} },
		"credential Cookie":     func(c *ServerConfig) { c.Credentials = staticSource{Type: "header", Header: "Cookie", Secret: "s"} },
		"credential bad header": func(c *ServerConfig) { c.Credentials = staticSource{Type: "header", Header: "X Key", Secret: "s"} },
		"credential bad param":  func(c *ServerConfig) { c.Credentials = staticSource{Type: "query", Param: "a b", Secret: "s"} },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := restServer(t)
			mod(&cfg)
			if _, _, err := build(t.Context(), cfg); err == nil {
				t.Errorf("%s was accepted", name)
			}
		})
	}
	ok := restServer(t)
	ok.Credentials = staticSource{Type: "header", Header: "Authorization", Secret: "Token test-token-123"}
	ok.Fixed = []Fixed{{Name: "X-Tenant", In: "header", Value: "acme"}, {Name: "key", Value: "v"}}
	if _, _, err := build(t.Context(), ok); err != nil {
		t.Errorf("an Authorization header credential and ordinary fixed params: %v", err)
	}
}

type staticSource Credential

func (s staticSource) Credential(context.Context) (Credential, error) { return Credential(s), nil }

func TestNetworkLimitsAndEmptySelection(t *testing.T) {
	for _, o := range []NetworkOptions{{Timeout: 11 * time.Minute}, {MaxResponseBytes: 65 << 20}, {Timeout: -1}} {
		if _, err := httpOptions(o); err == nil {
			t.Errorf("httpOptions(%+v) accepted", o)
		}
	}
	if _, err := httpOptions(NetworkOptions{Timeout: 10 * time.Minute, MaxResponseBytes: 64 << 20}); err != nil {
		t.Errorf("the maximum limits: %v", err)
	}
	cfg := restServer(t)
	cfg.Selected = Selected{}
	if _, err := NewServer(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), "no tools") {
		t.Errorf("an empty selection: err = %v, want refused", err)
	}
}

// An endpoint credentials go to is a bare absolute http(s) origin and path:
// no userinfo, query or fragment, not even an empty query (as config).
func TestParseEndpoint(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://api.example.test/v1":  true,
		"http://127.0.0.1:8080":        true,
		"":                             false,
		"api.example.test":             false,
		"ftp://api.example.test":       false,
		"https://u:p@api.example.test": false,
		"https://api.example.test?k=v": false,
		"https://api.example.test/?":   false,
		"https://api.example.test#top": false,
	} {
		if _, err := parseEndpoint(raw, "endpoint"); (err == nil) != ok {
			t.Errorf("parseEndpoint(%q) err = %v, want ok %v", raw, err, ok)
		}
	}
}
