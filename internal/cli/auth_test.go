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
	err := authAPI(t.Context(), p, "pets", authFlags{}, authDeps{in: strings.NewReader(runSecret + "\r\n"), out: &out, errOut: &errOut, keyring: kr})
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
			err := authAPI(t.Context(), p, "pets", authFlags{}, authDeps{in: strings.NewReader(tc.input), out: &out, errOut: &errOut, keyring: kr})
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
	err := authAPI(t.Context(), p, "pets", authFlags{}, authDeps{in: strings.NewReader(strings.Repeat("a", maxSecretBytes+10)), out: &bytes.Buffer{}, errOut: &bytes.Buffer{}, keyring: kr})
	if err == nil || !strings.Contains(err.Error(), "too long") {
		t.Errorf("err = %v", err)
	}
}

// An API added without a credential gets one from plugit auth: bearer by
// default, or the type --type names, always in keyring:plugit/api-<name>.
func TestAuthSetsUpMissingAuth(t *testing.T) {
	const ref = "keyring:plugit/api-pets"
	cases := map[string]struct {
		flags authFlags
		input string
		want  config.Auth
	}{
		"bearer by default":  {authFlags{}, runSecret, config.Auth{Type: config.AuthBearer, Secret: ref}},
		"named header":       {authFlags{header: "X-Api-Key"}, runSecret, config.Auth{Type: config.AuthHeader, Header: "X-Api-Key", Secret: ref}},
		"type header":        {authFlags{typ: "header", header: "X-Api-Key"}, runSecret, config.Auth{Type: config.AuthHeader, Header: "X-Api-Key", Secret: ref}},
		"type query":         {authFlags{typ: "query", param: "api_key"}, runSecret, config.Auth{Type: config.AuthQuery, Param: "api_key", Secret: ref}},
		"type basic":         {authFlags{typ: "basic"}, "user:" + runSecret, config.Auth{Type: config.AuthBasic, Secret: ref}},
		"type bearer stated": {authFlags{typ: "bearer"}, runSecret, config.Auth{Type: config.AuthBearer, Secret: ref}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := setupAuthAPI(t, "auth: {type: none}")
			kr := &fakeKeyring{}
			var out, errOut bytes.Buffer
			err := authAPI(t.Context(), p, "pets", tc.flags, authDeps{in: strings.NewReader(tc.input + "\n"), out: &out, errOut: &errOut, keyring: kr})
			if err != nil {
				t.Fatal(err)
			}
			if kr.items["plugit/api-pets"] != tc.input {
				t.Errorf("keyring = %v", kr.items)
			}
			cfg, err := config.LoadAPI(p, "pets")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Auth.Type != tc.want.Type || cfg.Auth.Header != tc.want.Header || cfg.Auth.Param != tc.want.Param || cfg.Auth.Secret != tc.want.Secret {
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
	const https, none = "https://pets.example.test", "auth: {type: none}"
	cases := map[string]struct {
		endpoint, auth string
		flags          authFlags
		input, want    string
	}{
		"header when auth exists":  {https, "auth: {type: bearer, secret: 'keyring:plugit/pets'}", authFlags{header: "X-Api-Key"}, runSecret + "\n", "already"},
		"type when auth exists":    {https, "auth: {type: bearer, secret: 'keyring:plugit/pets'}", authFlags{typ: "basic"}, runSecret + "\n", "already"},
		"forbidden header":         {https, none, authFlags{header: "Cookie"}, runSecret + "\n", "auth.header"},
		"invalid header name":      {https, none, authFlags{header: "X Api\r\nKey"}, runSecret + "\n", "auth.header"},
		"plain http endpoint":      {"http://pets.example.test", none, authFlags{}, runSecret + "\n", "http"},
		"empty input":              {https, none, authFlags{}, "\n", "empty"},
		"query without param":      {https, none, authFlags{typ: "query"}, runSecret + "\n", "--param"},
		"header type without name": {https, none, authFlags{typ: "header"}, runSecret + "\n", "--header"},
		"param with bearer":        {https, none, authFlags{typ: "bearer", param: "api_key"}, runSecret + "\n", "--param"},
		"header with query":        {https, none, authFlags{typ: "query", param: "k", header: "X-Api-Key"}, runSecret + "\n", "--header"},
		"oauth2 is not a flag":     {https, none, authFlags{typ: "oauth2"}, runSecret + "\n", "bearer, basic, header or query"},
		"basic without colon":      {https, none, authFlags{typ: "basic"}, runSecret + "\n", "user:password"},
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
			err := authAPI(t.Context(), p, "pets", tc.flags, authDeps{in: strings.NewReader(tc.input), out: &bytes.Buffer{}, errOut: &bytes.Buffer{}, keyring: kr})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want mention of %q", err, tc.want)
			}
			if len(kr.items) != 0 {
				t.Errorf("stored despite the error: %v", kr.items)
			}
			if after, _ := config.LoadAPI(p, "pets"); after != nil && tc.auth == none && after.Auth.Type != config.AuthNone {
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
			a, err := newKeyringAuth(name, authFlags{header: header})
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
