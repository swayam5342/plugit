package cli

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/internal/config"
)

// add --auth writes any auth type without a hand edit. The secret defaults
// to keyring:plugit/api-<name>, and with --auth every --header is fixed.
func TestAddAuthFlag(t *testing.T) {
	const ref = "keyring:plugit/api-pets"
	cases := map[string]struct {
		auth, secret string
		headers      []string
		want         config.Auth
		fixed        []string // fixed parameter names
	}{
		"query":         {"query:api_key", "", nil, config.Auth{Type: config.AuthQuery, Param: "api_key", Secret: ref}, nil},
		"header":        {"header:X-Api-Key", "", nil, config.Auth{Type: config.AuthHeader, Header: "X-Api-Key", Secret: ref}, nil},
		"basic in env":  {"basic", "env:PETS_BASIC", nil, config.Auth{Type: config.AuthBasic, Secret: "env:PETS_BASIC"}, nil},
		"bearer, fixed": {"bearer", "", []string{"X-Tenant=env:TENANT"}, config.Auth{Type: config.AuthBearer, Secret: ref}, []string{"X-Tenant"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			up := newUpstream(t)
			p, d, out := addEnv(t)
			err := addAPI(t.Context(), addSettingsFor(writeSpec(t, fmt.Sprintf(petSpec, up.URL)), func(s *addSettings) {
				s.fromRun, s.baseURL, s.allowPrivate, s.paths = true, up.URL, true, []string{"/pets/*"}
				s.auth, s.secret, s.headers = tc.auth, tc.secret, tc.headers
			}), d)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := config.LoadAPI(p, "pets")
			if err != nil {
				t.Fatal(err)
			}
			a := cfg.Auth
			if a.Type != tc.want.Type || a.Header != tc.want.Header || a.Param != tc.want.Param || a.Secret != tc.want.Secret {
				t.Errorf("auth = %+v, want %+v", a, tc.want)
			}
			var fixed []string
			for _, f := range cfg.Fixed {
				fixed = append(fixed, f.Name)
			}
			if fmt.Sprint(fixed) != fmt.Sprint(tc.fixed) {
				t.Errorf("fixed = %v, want %v", fixed, tc.fixed)
			}
			if hint := strings.Contains(out.String(), "plugit auth pets"); hint != strings.HasPrefix(a.Secret, "keyring:") {
				t.Errorf("plugit auth hint shown = %v for secret %s:\n%s", hint, a.Secret, out)
			}
		})
	}
}

// Bad --auth or --secret values are refused before anything is saved.
func TestAddAuthFlagRefuses(t *testing.T) {
	cases := map[string]struct {
		auth, secret string
		headers      []string
		want         string
	}{
		"secret without auth":    {"", "env:PETS_KEY", nil, "--auth"},
		"unknown type":           {"oauth2", "", nil, "bearer, basic, header or query"},
		"header without name":    {"header", "", nil, "header name"},
		"query without name":     {"query:", "", nil, "parameter name"},
		"bearer with a name":     {"bearer:X-Api-Key", "", nil, "takes no"},
		"forbidden header":       {"header:Cookie", "", nil, "auth.header"},
		"literal secret":         {"bearer", "literal:" + runSecret, nil, "env: or keyring:"},
		"fixed Authorization":    {"bearer", "", []string{"Authorization=env:TOKEN"}, "fixed header"},
		"literal fixed header":   {"bearer", "", []string{"X-Tenant=literal:" + runSecret}, "env: or keyring:"},
		"header flag is invalid": {"bearer", "", []string{"X Tenant=env:T"}, "--header"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			up := newUpstream(t)
			p, d, _ := addEnv(t)
			err := addAPI(t.Context(), addSettingsFor(writeSpec(t, fmt.Sprintf(petSpec, up.URL)), func(s *addSettings) {
				s.fromRun, s.baseURL, s.allowPrivate, s.paths = true, up.URL, true, []string{"/pets/*"}
				s.auth, s.secret, s.headers = tc.auth, tc.secret, tc.headers
			}), d)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want mention of %q", err, tc.want)
			}
			if strings.Contains(err.Error(), runSecret) {
				t.Errorf("error leaks the secret: %v", err)
			}
			if dir, _ := p.APIDir("pets"); dir != "" {
				if _, statErr := os.Stat(dir); statErr == nil {
					t.Errorf("%s created despite the error", dir)
				}
			}
		})
	}
}
