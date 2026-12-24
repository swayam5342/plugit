package cli

import (
	"bytes"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
)

const (
	querySchemeYAML  = "ApiKeyAuth: {type: apiKey, in: query, name: api_key}"
	bearerSchemeYAML = "Bearer: {type: http, scheme: bearer}"
	cookieSchemeYAML = "Session: {type: apiKey, in: cookie, name: sid}"
)

// specWithSchemes is petSpec served at url, declaring the given security
// schemes.
func specWithSchemes(url string, schemes ...string) string {
	return fmt.Sprintf(petSpec, url) + "components:\n  securitySchemes:\n    " + strings.Join(schemes, "\n    ") + "\n"
}

// answers is a fake terminal prompt: it records each question and gives the
// next answer, failing on a question it has no answer for.
func answers(asked *[]string, a ...string) func(string) (string, error) {
	return func(q string) (string, error) {
		*asked = append(*asked, q)
		if len(a) == 0 {
			return "", errors.New("unexpected question: " + q)
		}
		next := a[0]
		a = a[1:]
		return next, nil
	}
}

func sameAuth(a, b config.Auth) bool {
	return a.Type == b.Type && a.Header == b.Header && a.Param == b.Param && a.Secret == b.Secret
}

// add offers the spec's auth when no credential was given: Enter accepts
// one suggestion, a number picks from several (Enter is 1, 0 is none), and
// the token is asked right away. A token left empty is for plugit auth.
func TestAddOffersSpecAuth(t *testing.T) {
	const ref = "keyring:plugit/api-pets"
	none := config.Auth{Type: config.AuthNone}
	query := config.Auth{Type: config.AuthQuery, Param: "api_key", Secret: ref}
	bearer := config.Auth{Type: config.AuthBearer, Secret: ref}
	several := []string{querySchemeYAML, bearerSchemeYAML, cookieSchemeYAML}
	cases := map[string]struct {
		schemes []string
		answers []string
		token   string
		want    config.Auth
	}{
		"one, Enter accepts":  {[]string{querySchemeYAML}, []string{""}, runSecret, query},
		"one, yes":            {[]string{querySchemeYAML}, []string{"Y"}, runSecret, query},
		"one, no":             {[]string{querySchemeYAML}, []string{"n"}, "", none},
		"several, Enter is 1": {several, []string{""}, runSecret, query},
		"several, pick 2":     {several, []string{"2"}, runSecret, bearer},
		"several, 0 is none":  {several, []string{"0"}, "", none},
		"accepted, no token":  {[]string{querySchemeYAML}, []string{""}, "", query},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			up := newUpstream(t)
			p, d, out := addEnv(t)
			var asked []string
			kr := &fakeKeyring{}
			d.ask, d.keyring = answers(&asked, tc.answers...), kr
			d.readHidden = func() ([]byte, error) { return []byte(tc.token), nil }
			err := addAPI(t.Context(), addSettingsFor(writeSpec(t, specWithSchemes(up.URL, tc.schemes...)), func(s *addSettings) {
				s.fromRun, s.baseURL, s.allowPrivate, s.paths = true, up.URL, true, []string{"/pets/*"}
			}), d)
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := config.LoadAPI(p, "pets")
			if err != nil {
				t.Fatal(err)
			}
			if !sameAuth(cfg.Auth, tc.want) {
				t.Errorf("auth = %+v, want %+v", cfg.Auth, tc.want)
			}
			if len(asked) != 1 {
				t.Errorf("asked %q, want one question", asked)
			}
			stored := tc.want.Type != config.AuthNone && tc.token != ""
			if got := kr.items["plugit/api-pets"]; (got == runSecret) != stored || (!stored && len(kr.items) > 0) {
				t.Errorf("keyring = %v, want stored %v", kr.items, stored)
			}
			if hint := strings.Contains(out.String(), "plugit auth pets"); hint != (tc.want.Type != config.AuthNone && !stored) {
				t.Errorf("plugit auth hint shown = %v:\n%s", hint, out)
			}
			stderr := d.stderr.(*bytes.Buffer).String()
			if strings.Contains(out.String()+stderr+strings.Join(asked, ""), runSecret) {
				t.Errorf("secret echoed:\n%s\n%s", out, stderr)
			}
			if len(tc.schemes) > 1 && !strings.Contains(stderr, `"Session"`) {
				t.Errorf("no note on the cookie scheme:\n%s", stderr)
			}
		})
	}
}

// Without a terminal nothing is applied: one hint names the command.
func TestAddSpecAuthHintWithoutTerminal(t *testing.T) {
	up := newUpstream(t)
	p, d, _ := addEnv(t)
	err := addAPI(t.Context(), addSettingsFor(writeSpec(t, specWithSchemes(up.URL, querySchemeYAML)), func(s *addSettings) {
		s.fromRun, s.baseURL, s.allowPrivate, s.paths = true, up.URL, true, []string{"/pets/*"}
	}), d)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.LoadAPI(p, "pets")
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Auth.Type != config.AuthNone {
		t.Errorf("auth applied without a terminal: %+v", cfg.Auth)
	}
	if stderr := d.stderr.(*bytes.Buffer).String(); !strings.Contains(stderr, "plugit auth pets --type query --param api_key") {
		t.Errorf("no hint:\n%s", stderr)
	}
}

// A credential from the flags wins: the spec's auth isn't offered. Nor is a
// suggestion the endpoint can't carry (plain http to a remote host).
func TestAddSpecAuthNotOffered(t *testing.T) {
	cases := map[string]struct {
		mut  func(*addSettings)
		want config.AuthType // "" is the control case: asked
	}{
		"--auth":     {func(s *addSettings) { s.auth = "bearer" }, config.AuthBearer},
		"--header":   {func(s *addSettings) { s.headers = []string{"X-Api-Key=env:PETS_KEY"} }, config.AuthHeader},
		"plain http": {func(s *addSettings) { s.baseURL, s.allowPrivate = "http://pets.example.test", false }, config.AuthNone},
		"control":    {func(*addSettings) {}, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			up := newUpstream(t)
			p, d, _ := addEnv(t)
			var asked []string
			d.ask = answers(&asked, "n")
			err := addAPI(t.Context(), addSettingsFor(writeSpec(t, specWithSchemes(up.URL, querySchemeYAML)), func(s *addSettings) {
				s.fromRun, s.baseURL, s.allowPrivate, s.paths = true, up.URL, true, []string{"/pets/*"}
				tc.mut(s)
			}), d)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == "" {
				if len(asked) != 1 {
					t.Errorf("control case asked %q", asked)
				}
				return
			}
			if len(asked) != 0 {
				t.Errorf("asked %q", asked)
			}
			cfg, err := config.LoadAPI(p, "pets")
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Auth.Type != tc.want {
				t.Errorf("auth = %+v, want type %s", cfg.Auth, tc.want)
			}
			if tc.want == config.AuthNone && !strings.Contains(d.stderr.(*bytes.Buffer).String(), `"ApiKeyAuth"`) {
				t.Errorf("no note on the refused suggestion:\n%s", d.stderr)
			}
		})
	}
}

func writeManifestAuth(t *testing.T, p config.Paths, schemes ...model.AuthScheme) {
	t.Helper()
	path, err := p.Manifest("pets")
	if err != nil {
		t.Fatal(err)
	}
	if err := config.WriteManifest(path, config.CacheKey{}, &model.Manifest{Auth: schemes}); err != nil {
		t.Fatal(err)
	}
}

// plugit auth with no flags reads the suggestions from manifest.json (any
// build's) and asks the same question.
func TestAuthUsesSpecSuggestion(t *testing.T) {
	const ref = "keyring:plugit/api-pets"
	cases := map[string]struct {
		answer string
		want   config.Auth
	}{
		"Enter accepts": {"", config.Auth{Type: config.AuthQuery, Param: "api_key", Secret: ref}},
		"no":            {"no", config.Auth{Type: config.AuthNone}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			p := setupAuthAPI(t, "auth: {type: none}")
			writeManifestAuth(t, p,
				model.AuthScheme{Name: "ApiKeyAuth", Type: model.AuthSchemeQuery, Param: "api_key"},
				model.AuthScheme{Name: "oidc", Type: model.AuthSchemeUnsupported, Note: "OpenID Connect"})
			kr := &fakeKeyring{}
			var out, errOut bytes.Buffer
			var asked []string
			err := authAPI(t.Context(), p, "pets", authFlags{}, authDeps{in: strings.NewReader(runSecret + "\n"), out: &out, errOut: &errOut, keyring: kr, ask: answers(&asked, tc.answer)})
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := config.LoadAPI(p, "pets")
			if err != nil {
				t.Fatal(err)
			}
			if !sameAuth(cfg.Auth, tc.want) {
				t.Errorf("auth = %+v, want %+v", cfg.Auth, tc.want)
			}
			if stored := kr.items["plugit/api-pets"] == runSecret; stored != (tc.want.Type != config.AuthNone) {
				t.Errorf("keyring = %v", kr.items)
			}
			if len(asked) != 1 || !strings.Contains(asked[0], "api_key") {
				t.Errorf("asked %q", asked)
			}
			if !strings.Contains(errOut.String(), "OpenID Connect") {
				t.Errorf("no note on the unsupported scheme:\n%s", errOut.String())
			}
		})
	}
}

// Without a terminal, plugit auth doesn't guess: it names the command for
// the suggestion and sets up nothing. Flags skip the question.
func TestAuthSpecSuggestionNeedsChoice(t *testing.T) {
	p := setupAuthAPI(t, "auth: {type: none}")
	writeManifestAuth(t, p, model.AuthScheme{Name: "ApiKeyAuth", Type: model.AuthSchemeQuery, Param: "api_key"})
	kr := &fakeKeyring{}
	var out, errOut bytes.Buffer
	err := authAPI(t.Context(), p, "pets", authFlags{}, authDeps{in: strings.NewReader(runSecret + "\n"), out: &out, errOut: &errOut, keyring: kr})
	if err == nil || !strings.Contains(err.Error(), "plugit auth pets --type query --param api_key") {
		t.Fatalf("err = %v", err)
	}
	if len(kr.items) != 0 {
		t.Errorf("stored without a choice: %v", kr.items)
	}

	var asked []string
	err = authAPI(t.Context(), p, "pets", authFlags{typ: "bearer"}, authDeps{in: strings.NewReader(runSecret + "\n"), out: &out, errOut: &errOut, keyring: kr, ask: answers(&asked)})
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) != 0 {
		t.Errorf("asked %q with --type given", asked)
	}
	if cfg, _ := config.LoadAPI(p, "pets"); cfg == nil || cfg.Auth.Type != config.AuthBearer {
		t.Errorf("auth = %+v", cfg)
	}
}
