package cli

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core/model"
	"github.com/swayam5342/plugit/internal/secrets"
)

func env(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
}

func TestRunSettingsDefaults(t *testing.T) {
	s, err := resolveRunSettings(runFlags{spec: "api.json"}, nil, env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if s.mode != "read-only" || s.maxTools != 40 || s.timeout != 30*time.Second || s.allowPrivate || s.allowInsecure {
		t.Errorf("defaults = %+v", s)
	}
	// An empty --mode is the default, as everywhere in core.
	if s, err := resolveRunSettings(runFlags{spec: "api.json"}, map[string]bool{"mode": true}, env(nil)); err != nil || s.mode != "read-only" {
		t.Errorf(`--mode "": mode %q, err %v; want read-only`, s.mode, err)
	}
}

func TestRunSettingsPrecedence(t *testing.T) {
	e := env(map[string]string{
		"PLUGIT_SPEC": "from-env.json", "PLUGIT_ENDPOINT": "https://env.example.test",
		"PLUGIT_PREFIX": "envp", "PLUGIT_MODE": "full", "PLUGIT_MAX_TOOLS": "7",
		"PLUGIT_TIMEOUT": "5s", "PLUGIT_ALLOW_PRIVATE": "true", "PLUGIT_ALLOW_INSECURE": "true", "PLUGIT_TAGS": "a,b",
	})
	s, err := resolveRunSettings(runFlags{}, nil, e)
	if err != nil {
		t.Fatal(err)
	}
	if s.spec != "from-env.json" || s.baseURL != "https://env.example.test" || s.prefix != "envp" ||
		s.mode != "full" || s.maxTools != 7 || s.timeout != 5*time.Second || !s.allowPrivate || !s.allowInsecure || !slices.Equal(s.tags, []string{"a", "b"}) {
		t.Errorf("env settings = %+v", s)
	}

	f := runFlags{spec: "flag.json", baseURL: "https://flag.example.test", mode: "read-only", maxTools: 3, tags: []string{"c"}}
	s, err = resolveRunSettings(f, map[string]bool{"endpoint": true, "mode": true, "max-tools": true, "tags": true}, e)
	if err != nil {
		t.Fatal(err)
	}
	if s.spec != "flag.json" || s.baseURL != "https://flag.example.test" || s.mode != "read-only" || s.maxTools != 3 || !slices.Equal(s.tags, []string{"c"}) {
		t.Errorf("flag settings = %+v", s)
	}
	if s.prefix != "envp" {
		t.Errorf("unset flags fall back to env, prefix = %q", s.prefix)
	}
}

func TestRunSettingsErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		f   runFlags
		set map[string]bool
		e   map[string]string
	}{
		"no spec":                  {runFlags{}, nil, nil},
		"bad mode":                 {runFlags{spec: "x", mode: "yolo"}, map[string]bool{"mode": true}, nil},
		"bad env mode":             {runFlags{spec: "x"}, nil, map[string]string{"PLUGIT_MODE": "readonly"}},
		"bad max tools":            {runFlags{spec: "x"}, nil, map[string]string{"PLUGIT_MAX_TOOLS": "lots"}},
		"bad timeout":              {runFlags{spec: "x"}, nil, map[string]string{"PLUGIT_TIMEOUT": "soon"}},
		"zero max tools":           {runFlags{spec: "x", maxTools: 0}, map[string]bool{"max-tools": true}, nil},
		"timeout over the cap":     {runFlags{spec: "x", timeout: 11 * time.Minute}, map[string]bool{"timeout": true}, nil},
		"env timeout over the cap": {runFlags{spec: "x"}, nil, map[string]string{"PLUGIT_TIMEOUT": "1h"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := resolveRunSettings(tc.f, tc.set, env(tc.e))
			if err == nil {
				t.Fatal("expected an error")
			}
			if strings.Contains(name, "timeout over") && !strings.Contains(err.Error(), "--timeout") {
				t.Errorf("err = %v, want it to name --timeout", err)
			}
		})
	}
}

func TestParseCredentialFlags(t *testing.T) {
	h, err := parseHeaderFlags([]string{"X-Api-Key=env:PETSTORE_KEY", "Authorization=keyring:plugit/gh"})
	if err != nil {
		t.Fatal(err)
	}
	if len(h) != 2 || h[0].name != "X-Api-Key" || h[0].ref.Var != "PETSTORE_KEY" || h[1].ref.Scheme != secrets.Keyring {
		t.Errorf("headers = %+v", h)
	}
	fx, err := parseFixedFlags([]string{"api_key=env:K", "version=literal:2022-11-28"})
	if err != nil {
		t.Fatal(err)
	}
	if len(fx) != 2 || fx[1].ref.Literal != "2022-11-28" {
		t.Errorf("fixed = %+v", fx)
	}
}

func TestCredentialFlagsRejectLiteralSecrets(t *testing.T) {
	const pasted = "test-token-123"
	for _, bad := range []string{"X-Key=" + pasted, "X-Key=literal:" + pasted, "=env:K", "X-Key", "Bad Header=env:K", "X-Key=env:"} {
		_, err := parseHeaderFlags([]string{bad})
		if err == nil {
			t.Errorf("--header %q accepted", bad)
			continue
		}
		if strings.Contains(err.Error(), pasted) {
			t.Errorf("--header error echoes the pasted value: %v", err)
		}
	}
	for _, bad := range []string{"api_key=" + pasted, "=literal:x", "k"} {
		_, err := parseFixedFlags([]string{bad})
		if err == nil {
			t.Errorf("--fixed %q accepted", bad)
			continue
		}
		if strings.Contains(err.Error(), pasted) {
			t.Errorf("--fixed error echoes the pasted value: %v", err)
		}
	}
}

func TestChooseBaseURL(t *testing.T) {
	ok := []struct {
		flag        string
		servers     []string
		credentials bool
		want        string
	}{
		{"", []string{"https://api.example.test/v1"}, false, "https://api.example.test/v1"},
		{"https://pinned.example.test", []string{"https://api.example.test"}, true, "https://pinned.example.test"},
		{"https://pinned.example.test/", nil, false, "https://pinned.example.test/"},
		{"", []string{"http://petstore.example.test/v2", "https://petstore.example.test/v2"}, false, "https://petstore.example.test/v2"},
		{"", []string{"https://petstore.example.test/v2", "http://petstore.example.test/v2"}, false, "https://petstore.example.test/v2"},
		{"", []string{"https://a.example.test", "https://a.example.test"}, false, "https://a.example.test"},
	}
	for _, tc := range ok {
		u, err := chooseBaseURL(tc.flag, tc.servers, tc.credentials)
		if err != nil || u.String() != tc.want {
			t.Errorf("chooseBaseURL(%q, %v, %v) = %v, %v; want %s", tc.flag, tc.servers, tc.credentials, u, err, tc.want)
		}
	}
	bad := []struct {
		flag        string
		servers     []string
		credentials bool
	}{
		{"", nil, false},
		{"", []string{"/api/v3"}, false},
		{"", []string{"https://a.test", "https://b.test"}, false},
		{"", []string{"http://a.test/v1", "https://a.test/v2"}, false},
		{"", []string{"http://a.test:8080/v1", "https://a.test/v1"}, false},
		{"", []string{"http://a.test/v1", "http://a.test/v1/"}, false},
		{"", []string{"http://a.test", "https://a.test"}, true},
		{"", []string{"https://a.test/v1", "https://a.test/v1", "https://b.test"}, false},
		{"", []string{"https://api.example.test"}, true},
		{"ftp://x.test", nil, false},
		{"https://user:pw@x.test", nil, false},
		{"https://x.test/?a=1", nil, false},
		{"https://x.test/?", nil, false},
		{"", []string{"https://a.test/v1?"}, false},
		{"x.test", nil, false},
	}
	for _, tc := range bad {
		if _, err := chooseBaseURL(tc.flag, tc.servers, tc.credentials); err == nil {
			t.Errorf("chooseBaseURL(%q, %v, %v) succeeded", tc.flag, tc.servers, tc.credentials)
		} else if !strings.Contains(err.Error(), "--endpoint") {
			t.Errorf("chooseBaseURL(%q, %v, %v) = %v; want it to name --endpoint", tc.flag, tc.servers, tc.credentials, err)
		}
	}
}

func TestChooseBaseURLExplainsCredentialRule(t *testing.T) {
	_, err := chooseBaseURL("", []string{"https://attacker.example.test"}, true)
	if err == nil || !strings.Contains(err.Error(), "--endpoint") || !strings.Contains(err.Error(), "attacker.example.test") {
		t.Errorf("err = %v", err)
	}
}

func mtool(key model.OpKey, tags ...string) model.Tool {
	return model.Tool{Key: key, Name: strings.NewReplacer(" ", "_", "/", "_", "{", "", "}", "").Replace(string(key)),
		HTTP: &model.HTTPOp{Method: key.Method(), Path: key.Path()}, Tags: tags, Safety: model.SafetyForMethod(key.Method())}
}

func keys(ts []model.Tool) []string {
	var out []string
	for _, t := range ts {
		out = append(out, string(t.Key))
	}
	return out
}

func TestSelectTools(t *testing.T) {
	all := []model.Tool{
		mtool("GET /pets", "pet"), mtool("POST /pets", "pet"), mtool("GET /pets/{id}", "pet"),
		mtool("GET /store/inventory", "store"), mtool("DELETE /store/order/{id}", "Store"), mtool("GET /user/login", "user"),
	}
	tests := []struct {
		name                 string
		mode                 string
		tags, methods, paths []string
		want                 []string
	}{
		{"read-only default", "read-only", nil, nil, nil, []string{"GET /pets", "GET /pets/{id}", "GET /store/inventory", "GET /user/login"}},
		{"tags case-insensitive", "full", []string{"store"}, nil, nil, []string{"GET /store/inventory", "DELETE /store/order/{id}"}},
		{"methods", "full", nil, []string{"post", "DELETE"}, nil, []string{"POST /pets", "DELETE /store/order/{id}"}},
		{"path prefix", "read-only", nil, nil, []string{"/pets"}, []string{"GET /pets", "GET /pets/{id}"}},
		{"path glob", "read-only", nil, nil, []string{"/pets/*"}, []string{"GET /pets/{id}"}},
		{"mode still applies", "read-only", nil, []string{"POST"}, nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sel, err := selectTools(all, model.REST, tc.mode, tc.tags, tc.methods, tc.paths)
			if err != nil {
				t.Fatal(err)
			}
			if got := keys(sel); !slices.Equal(got, tc.want) {
				t.Errorf("selected %v, want %v", got, tc.want)
			}
			// A pre-field manifest's empty protocol is REST, as in resolveProto.
			if sel, err := selectTools(all, "", tc.mode, tc.tags, tc.methods, tc.paths); err != nil || !slices.Equal(keys(sel), tc.want) {
				t.Errorf("protocol \"\": selected %v, %v; want %v", keys(sel), err, tc.want)
			}
		})
	}
}

func TestMaxToolsGuard(t *testing.T) {
	var many []model.Tool
	for i := range 100 {
		tag := "repos"
		if i%4 == 0 {
			tag = "issues"
		}
		many = append(many, mtool(model.NewOpKey("GET", "/x/"+strings.Repeat("a", i+1)), tag))
	}
	err := checkToolCount(many, 40)
	if !errors.Is(err, errTooManyTools) {
		t.Fatalf("err = %v, want errTooManyTools", err)
	}
	for _, want := range []string{"100", "40", "--tags", "repos", "issues", "plugit add"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("hint %q missing from: %v", want, err)
		}
	}
	if err := checkToolCount(many[:40], 40); err != nil {
		t.Errorf("exactly at the limit: %v", err)
	}
	if err := checkToolCount(nil, 40); err == nil {
		t.Error("zero tools must be an error")
	}
}

// The PLUGIT_* variables plugit run --help lists are exactly the ones
// resolveRunSettings reads (the M7 rename made PLUGIT_BASE_URL
// PLUGIT_ENDPOINT).
func TestRunHelpListsTheEnvVarsItReads(t *testing.T) {
	read := map[string]bool{}
	lookup := func(k string) (string, bool) {
		read[k] = true
		if k == "PLUGIT_SPEC" {
			return "api.json", true
		}
		return "", false
	}
	if _, err := resolveRunSettings(runFlags{}, nil, lookup); err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	for _, v := range regexp.MustCompile(`PLUGIT_[A-Z_]+`).FindAllString(newRunCmd(BuildInfo{}).Long, -1) {
		listed[strings.TrimRight(v, "_")] = true
	}
	for k := range read {
		if !listed[k] {
			t.Errorf("run reads %s, but --help doesn't list it", k)
		}
	}
	for k := range listed {
		if !read[k] {
			t.Errorf("--help lists %s, but run never reads it", k)
		}
	}
}

// --header can't carry an auth or hop-by-hop header (plugit sets those);
// Authorization is the credential header, so it's allowed.
func TestHeaderFlagRefusesForbiddenHeaders(t *testing.T) {
	for _, name := range []string{"Cookie", "host", "Proxy-Authorization", "X-Forwarded-For"} {
		_, err := runHeaderFlags([]string{name + "=env:X"})
		if err == nil || !strings.Contains(err.Error(), "--header "+name) {
			t.Errorf("--header %s: err = %v, want a --header refusal naming it", name, err)
		}
	}
	if _, err := runHeaderFlags([]string{"Authorization=env:X"}); err != nil {
		t.Errorf("--header Authorization: %v", err)
	}
}
