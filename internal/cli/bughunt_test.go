package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/clients"
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/secrets"
)

// readKeyring is a keyring holding items ("service/key").
type readKeyring map[string]string

func (k readKeyring) Get(service, key string) (string, error) {
	if v, ok := k[service+"/"+key]; ok {
		return v, nil
	}
	return "", secrets.ErrKeyringItemNotFound
}

// A credential left by a removed API of the same name must not go to a new
// endpoint unless the user names it with --secret.
func TestAddRefusesLeftoverCredential(t *testing.T) {
	const ref = "keyring:plugit/api-pets"
	cases := map[string]struct {
		secret  string
		keyring readKeyring
		refused bool
	}{
		"leftover":          {"", readKeyring{"plugit/api-pets": runSecret}, true},
		"leftover, named":   {ref, readKeyring{"plugit/api-pets": runSecret}, false},
		"nothing stored":    {"", readKeyring{}, false},
		"another API's key": {"", readKeyring{"plugit/api-cats": runSecret}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			up := newUpstream(t)
			p, d, _ := addEnv(t)
			d.resolver = &secrets.Resolver{LookupEnv: os.LookupEnv, Keyring: tc.keyring}
			err := addAPI(t.Context(), addSettingsFor(writeSpec(t, specWithSchemes(up.URL)), func(s *addSettings) {
				s.fromRun, s.baseURL, s.allowPrivate, s.paths = true, up.URL, true, []string{"/pets/*"}
				s.auth, s.secret = "bearer", tc.secret
			}), d)
			if !tc.refused {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "--secret "+ref) || strings.Contains(err.Error(), runSecret) {
				t.Errorf("err = %v, want a refusal naming --secret, without the value", err)
			}
			if _, err := config.LoadAPI(p, "pets"); err == nil {
				t.Error("the API was saved")
			}
		})
	}
}

// Accepting the spec's auth but giving no token saves no auth when an old
// credential is in the keyring: otherwise it would be sent.
func TestAddSpecAuthLeftoverCredential(t *testing.T) {
	for token, want := range map[string]config.AuthType{"": config.AuthNone, "test-token-new": config.AuthQuery} {
		t.Run("token "+token, func(t *testing.T) {
			up := newUpstream(t)
			p, d, _ := addEnv(t)
			var asked []string
			d.ask, d.keyring = answers(&asked, ""), &fakeKeyring{}
			d.readHidden = func() ([]byte, error) { return []byte(token), nil }
			d.resolver = &secrets.Resolver{LookupEnv: os.LookupEnv, Keyring: readKeyring{"plugit/api-pets": runSecret}}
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
			if cfg.Auth.Type != want {
				t.Errorf("auth.type = %s, want %s", cfg.Auth.Type, want)
			}
		})
	}
}

// A header name is a token, and tokens may hold shell metacharacters: they
// never reach a command line plugit tells the user to run.
func TestAuthCommandIsSafeToPaste(t *testing.T) {
	for _, name := range []string{"X`calc`", "X&calc&", "X|calc", "X$calc", "X'&calc&'", "X%PATH%", "X!x", "X#x", "X*"} {
		for _, f := range []authFlags{{typ: "header", header: name}, {typ: "query", param: name}} {
			got := authCommand("pets", authOption{flags: f})
			if strings.ContainsAny(got, "`&|$'%!#*") || !strings.HasSuffix(got, " NAME") {
				t.Errorf("%q: command %q", name, got)
			}
		}
	}
	if got := authCommand("pets", authOption{flags: authFlags{typ: "header", header: "X-Api_Key.v2"}}); got != "plugit auth pets --type header --header X-Api_Key.v2" {
		t.Errorf("plain name: %q", got)
	}
}

// sync is what serve says to run when the snapshot is gone, so it rebuilds
// one that is missing or doesn't parse, even if the spec didn't change.
func TestSyncRebuildsSnapshot(t *testing.T) {
	for name, damage := range map[string]func(string) error{
		"missing": os.Remove,
		"corrupt": func(path string) error { return os.WriteFile(path, []byte("{garbage"), 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			up := newUpstream(t)
			p := setupSyncAPI(t, up.URL)
			s := syncDeps(&bytes.Buffer{})
			s.spec, s.yes = writeSpec(t, petSpecV2), true
			if err := syncAPI(t.Context(), p, "pets", s); err != nil {
				t.Fatal(err)
			}
			before := toolsetsOf(t, p)
			snap, _ := p.SpecSnapshot("pets")
			good, err := os.ReadFile(snap)
			if err != nil {
				t.Fatal(err)
			}
			if err := damage(snap); err != nil {
				t.Fatal(err)
			}
			s.spec, s.addNew = "", true
			if err := syncAPI(t.Context(), p, "pets", s); err == nil || !strings.Contains(err.Error(), "--add-new") {
				t.Fatalf("--add-new with nothing to compare against: %v", err)
			}
			s.addNew = false
			if err := syncAPI(t.Context(), p, "pets", s); err != nil {
				t.Fatal(err)
			}
			if got, err := os.ReadFile(snap); err != nil || !bytes.Equal(got, good) {
				t.Errorf("snapshot not rebuilt: %v", err)
			}
			a, _ := json.Marshal(before)
			if b, _ := json.Marshal(toolsetsOf(t, p)); !bytes.Equal(a, b) {
				t.Errorf("toolsets changed:\n%s\n%s", a, b)
			}
		})
	}
}

// A client config plugit can't read is reported, not taken as having no
// entries; one with a byte order mark is read.
func TestLeftoverEntriesInOddConfigs(t *testing.T) {
	entry := `{"mcpServers":{"pets":{"command":"plugit","args":["serve","pets"]}}}`
	for name, tc := range map[string]struct{ data, want string }{
		"byte order mark": {"\ufeff" + entry, "plugit uninstall pets --client claude-desktop"},
		"comments":        {"// mine\n" + entry, "can't be read"},
	} {
		t.Run(name, func(t *testing.T) {
			p := setupAPI(t, "https://pets.example.test")
			d, cfgPath, out, _ := installEnv(t, p, tc.data)
			doc := &bytes.Buffer{}
			runDoctor(doctorDeps{paths: p, out: doc, env: d.env, lookupEnv: os.LookupEnv, exe: d.exe, lookPath: d.lookPath,
				stat: func(string) error { return nil }})
			if strings.Contains(doc.String(), "Claude Desktop: no plugit entries") {
				t.Errorf("doctor says there are no entries:\n%s", doc)
			}
			found := func(string) (string, error) { return "claude", nil }
			if err := removeAPI(p, "pets", true, nil, d.env, found, out); err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{tc.want, "plugit uninstall pets --client claude-code"} {
				if !strings.Contains(out.String(), want) {
					t.Errorf("remove doesn't say %q:\n%s", want, out)
				}
			}
			if b, _ := os.ReadFile(cfgPath); string(b) != tc.data {
				t.Error("remove changed the client config")
			}
		})
	}
	if _, err := clients.InstallJSON([]byte("\ufeff{}"), clients.MCPServers, "pets", clients.Entry{Command: "plugit"}); err != nil {
		t.Errorf("install into a config with a byte order mark: %v", err)
	}
}

func TestTryArgsNullableAndMalformed(t *testing.T) {
	cases := []struct{ schema, in, want string }{
		{`{"type":["string","null"]}`, "123", `"123"`},
		{`{"type":["string","null"]}`, "true", `"true"`},
		{`{"type":["string","null"]}`, "null", `null`},
		{`{"anyOf":[{"type":"string"},{"type":"null"}]}`, "94107", `"94107"`},
		{`{"oneOf":[{"type":"string","format":"uuid"},{"type":"null"}]}`, "1", `"1"`},
		{`{"type":["string","integer"]}`, "5", `5`},
		{`{"anyOf":[{"type":"string"},{"$ref":"#/x"}]}`, "5", `5`},
		{`{"type":"string"}`, "null", `"null"`},
		{`{"type":"integer"}`, "1]", `"1]"`},
		{`{"type":"integer"}`, "1}", `"1}"`},
		{`{"type":"integer"}`, "1 2", `"1 2"`},
		{`{"type":"integer"}`, " 2 ", `2`},
		{`{"type":"array"}`, `["a"]`, `["a"]`},
	}
	for _, tc := range cases {
		tool := model.Tool{Params: []model.Param{{Name: "v", Schema: json.RawMessage(tc.schema)}}}
		args, err := parseTryArgs(tool, []string{"v=" + tc.in})
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(args["v"]); string(got) != tc.want {
			t.Errorf("%s %q = %s, want %s", tc.schema, tc.in, got, tc.want)
		}
	}
}
