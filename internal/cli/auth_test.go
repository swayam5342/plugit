package cli

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/oauthstore"
)

type fakeKeyring struct {
	items map[string]string
	err   error
}

func (k *fakeKeyring) Set(service, key, value string) error {
	if k.err != nil {
		return k.err
	}
	if k.items == nil {
		k.items = map[string]string{}
	}
	k.items[service+"/"+key] = value
	return nil
}

// setupAuthAPI writes a pets config whose auth block is replaced by auth.
func setupAuthAPI(t *testing.T, auth string) config.Paths {
	t.Helper()
	p := setupAPI(t, "https://pets.example.test")
	cfg, _ := p.APIConfig("pets")
	y := strings.Replace(fmt.Sprintf(petsYAML, "https://pets.example.test"),
		"auth: {type: header, header: X-Api-Key, secret: env:PETS_KEY}", auth, 1)
	if err := config.WriteFileAtomic(cfg, []byte(y)); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestAuthStoresKeyringSecret(t *testing.T) {
	p := setupAuthAPI(t, "auth: {type: bearer, secret: 'keyring:plugit/pets'}")
	kr := &fakeKeyring{}
	var out, errOut bytes.Buffer
	err := authAPI(t.Context(), p, "pets", "", authDeps{in: strings.NewReader(runSecret + "\r\n"), out: &out, errOut: &errOut, keyring: kr})
	if err != nil {
		t.Fatal(err)
	}
	if kr.items["plugit/pets"] != runSecret {
		t.Errorf("keyring = %v", kr.items)
	}
	if !strings.Contains(out.String(), "keyring:plugit/pets") {
		t.Errorf("confirmation should name the keyring item: %q", out.String())
	}
	if strings.Contains(out.String()+errOut.String(), runSecret) {
		t.Errorf("secret echoed: out=%q err=%q", out.String(), errOut.String())
	}
}

func TestAuthRejects(t *testing.T) {
	cases := map[string]struct {
		auth  string
		input string
		kr    *fakeKeyring
		want  string
	}{
		"env reference": {"auth: {type: bearer, secret: env:PETS_KEY}", runSecret + "\n", nil,
			"PETS_KEY"},
		"empty input":        {"auth: {type: bearer, secret: 'keyring:plugit/pets'}", "\n", nil, "empty"},
		"no input":           {"auth: {type: bearer, secret: 'keyring:plugit/pets'}", "", nil, "empty"},
		"control characters": {"auth: {type: bearer, secret: 'keyring:plugit/pets'}", "abc\x00def\n", nil, "control"},
		"basic without colon": {"auth: {type: basic, secret: 'keyring:plugit/pets'}", runSecret + "\n", nil,
			"user:password"},
		"keyring failure": {"auth: {type: bearer, secret: 'keyring:plugit/pets'}", runSecret + "\n",
			&fakeKeyring{err: errors.New("backend says no")}, "keyring"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := setupAuthAPI(t, tc.auth)
			kr := tc.kr
			if kr == nil {
				kr = &fakeKeyring{}
			}
			var out, errOut bytes.Buffer
			err := authAPI(t.Context(), p, "pets", "", authDeps{in: strings.NewReader(tc.input), out: &out, errOut: &errOut, keyring: kr})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want mention of %q", err, tc.want)
			}
			if len(kr.items) != 0 {
				t.Errorf("stored despite the error: %v", kr.items)
			}
			if strings.Contains(err.Error()+out.String()+errOut.String(), runSecret) {
				t.Errorf("secret echoed: %v", err)
			}
		})
	}
}

// Input is capped so a stray pipe can't exhaust memory.
func TestAuthInputCap(t *testing.T) {
	p := setupAuthAPI(t, "auth: {type: bearer, secret: 'keyring:plugit/pets'}")
	kr := &fakeKeyring{}
	err := authAPI(t.Context(), p, "pets", "", authDeps{in: strings.NewReader(strings.Repeat("a", maxSecretBytes+10)), out: &bytes.Buffer{}, errOut: &bytes.Buffer{}, keyring: kr})
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("err = %v", err)
	}
}

// An API added without a credential gets one from plugit auth: bearer by
// default, or the header --header names, always in keyring:plugit/api-<name>.
func TestAuthSetsUpMissingAuth(t *testing.T) {
	cases := map[string]struct {
		header string
		want   config.Auth
	}{
		"bearer by default": {"", config.Auth{Type: config.AuthBearer, Secret: "keyring:plugit/api-pets"}},
		"named header":      {"X-Api-Key", config.Auth{Type: config.AuthHeader, Header: "X-Api-Key", Secret: "keyring:plugit/api-pets"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := setupAuthAPI(t, "auth: {type: none}")
			kr := &fakeKeyring{}
			var out, errOut bytes.Buffer
			err := authAPI(t.Context(), p, "pets", tc.header, authDeps{in: strings.NewReader(runSecret + "\n"), out: &out, errOut: &errOut, keyring: kr})
			if err != nil {
				t.Fatal(err)
			}
			if kr.items["plugit/api-pets"] != runSecret {
				t.Errorf("keyring = %v", kr.items)
			}
			cfg, err := config.LoadAPI(p, "pets")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Auth.Type != tc.want.Type || cfg.Auth.Header != tc.want.Header || cfg.Auth.Secret != tc.want.Secret {
				t.Errorf("auth = %+v, want %+v", cfg.Auth, tc.want)
			}
			if strings.Contains(out.String()+errOut.String(), runSecret) {
				t.Errorf("secret echoed: out=%q err=%q", out.String(), errOut.String())
			}
		})
	}
}

// Setting up auth fails closed: nothing is stored and plugit.yaml keeps no auth.
func TestAuthSetupRejects(t *testing.T) {
	cases := map[string]struct {
		endpoint, auth, header, input, want string
	}{
		"header when auth exists": {"https://pets.example.test", "auth: {type: bearer, secret: 'keyring:plugit/pets'}", "X-Api-Key", runSecret + "\n", "already"},
		"forbidden header":        {"https://pets.example.test", "auth: {type: none}", "Cookie", runSecret + "\n", "auth.header"},
		"plain http endpoint":     {"http://pets.example.test", "auth: {type: none}", "", runSecret + "\n", "http"},
		"empty input":             {"https://pets.example.test", "auth: {type: none}", "", "\n", "empty"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := setupAPI(t, tc.endpoint)
			path, _ := p.APIConfig("pets")
			y := strings.Replace(fmt.Sprintf(petsYAML, tc.endpoint),
				"auth: {type: header, header: X-Api-Key, secret: env:PETS_KEY}", tc.auth, 1)
			if err := config.WriteFileAtomic(path, []byte(y)); err != nil {
				t.Fatal(err)
			}
			kr := &fakeKeyring{}
			err := authAPI(t.Context(), p, "pets", tc.header, authDeps{in: strings.NewReader(tc.input), out: &bytes.Buffer{}, errOut: &bytes.Buffer{}, keyring: kr})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want mention of %q", err, tc.want)
			}
			if len(kr.items) != 0 {
				t.Errorf("stored despite the error: %v", kr.items)
			}
			if after, _ := config.LoadAPI(p, "pets"); after != nil && tc.auth == "auth: {type: none}" && after.Auth.Type != config.AuthNone {
				t.Errorf("plugit.yaml changed despite the error: %+v", after.Auth)
			}
		})
	}
}

// A credential plugit auth sets up never lands in another API's OAuth
// refresh-token item, whatever the API is called.
func TestAuthSetupKeyAvoidsOAuthRefreshTokens(t *testing.T) {
	for _, name := range []string{"pets", "oauth-refresh-pets", "oauth-refresh-", "api-pets"} {
		for _, header := range []string{"", "X-Api-Key"} {
			a, err := newKeyringAuth(name, header)
			if err != nil {
				t.Fatal(err)
			}
			for _, other := range []string{"pets", name, strings.TrimPrefix(name, "oauth-refresh-")} {
				if a.Secret == oauthstore.RefreshTokenRef(other) {
					t.Errorf("API %q (header %q) set up in %s, the refresh token of API %q", name, header, a.Secret, other)
				}
			}
		}
	}
}
