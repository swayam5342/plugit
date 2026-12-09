package protocol

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestProtocolBoundaryCoversEveryDir proves the T17 scan below reaches every
// protocol package, and that its checker catches a banned use.
func TestProtocolBoundaryCoversEveryDir(t *testing.T) {
	scanned, withGo, _ := scanProtocolTree(t)
	if len(scanned) < 6 {
		t.Errorf("scanned %d protocol directories %v, want at least 6", len(scanned), scanned)
	}
	for dir := range withGo {
		if !scanned[dir] {
			t.Errorf("directory %s has Go files but was not scanned", dir)
		}
	}

	for _, tc := range []struct {
		name, src string
		bad       bool
	}{
		{"default client", "package x\nimport \"net/http\"\nfunc f(req *http.Request) { http.DefaultClient.Do(req) }\n", true},
		{"renamed import", "package x\nimport h \"net/http\"\nvar _ = h.DefaultClient\n", true},
		{"client type", "package x\nimport \"net/http\"\nvar _ http.Client\n", true},
		{"http get", "package x\nimport \"net/http\"\nvar _ = http.Get\n", true},
		{"dot import", "package x\nimport . \"net/http\"\nvar _ = DefaultClient\n", true},
		{"net import", "package x\nimport \"net\"\nvar _ = net.Dial\n", true},
		{"httpx import", "package x\nimport _ \"github.com/swayam5342/plugit/core/internal/httpx\"\n", true},
		{"secrets import", "package x\nimport _ \"github.com/swayam5342/plugit/internal/secrets\"\n", true},
		// The second import's real package name may differ; http still names net/http.
		{"colliding import name", "package x\nimport (\n\t\"net/http\"\n\t\"example.com/foo/http\"\n)\nvar _ = http.DefaultClient\n", true},
		{"transport", "package x\nimport \"net/http\"\nvar _ = (&http.Transport{}).RoundTrip\n", true},
		{"file transport", "package x\nimport \"net/http\"\nvar _ = http.NewFileTransport\n", true},
		{"tls dial", "package x\nimport \"crypto/tls\"\nvar _ = tls.Dial\n", true},
		{"tls dial with dialer", "package x\nimport \"crypto/tls\"\nvar _ = tls.DialWithDialer\n", true},
		{"net/rpc import", "package x\nimport _ \"net/rpc\"\n", true},
		{"net/smtp import", "package x\nimport _ \"net/smtp\"\n", true},
		{"invoke import", "package x\nimport _ \"github.com/swayam5342/plugit/core/internal/invoke\"\n", true},
		{"os/exec import", "package x\nimport _ \"os/exec\"\n", true},
		{"keyring import", "package x\nimport _ \"github.com/zalando/go-keyring\"\n", true},
		{"getenv", "package x\nimport \"os\"\nvar _ = os.Getenv\n", true},
		{"lookupenv", "package x\nimport \"os\"\nvar _ = os.LookupEnv\n", true},
		{"environ", "package x\nimport \"os\"\nvar _ = os.Environ\n", true},
		{"listen and serve tls", "package x\nimport \"net/http\"\nvar _ = http.ListenAndServeTLS\n", true},
		{"serve", "package x\nimport \"net/http\"\nvar _ = http.Serve\n", true},
		{"server type", "package x\nimport \"net/http\"\nvar _ http.Server\n", true},
		{"os file read only", "package x\nimport \"os\"\nvar _ = os.ReadFile\n", false},
		{"tls config only", "package x\nimport \"crypto/tls\"\nvar _ tls.Config\n", false},
		{"request only", "package x\nimport \"net/http\"\nvar _ = http.NewRequest\nvar _ http.Header\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "x.go")
			if err := os.WriteFile(path, []byte(tc.src), 0o600); err != nil {
				t.Fatal(err)
			}
			got, err := checkProtocolFile(token.NewFileSet(), path)
			if err != nil {
				t.Fatal(err)
			}
			if bad := len(got) > 0; bad != tc.bad {
				t.Errorf("violations = %v, want violation: %v", got, tc.bad)
			}
		})
	}
}

// TestProtocolBoundaryNoBannedUse enforces T17 structurally (SPEC §5.3): a
// protocol package only Encodes/Decodes. It must never dial, build or use an
// HTTP client, call core/internal/httpx or resolve a secret through
// internal/secrets; invoke owns all of that. depguard and forbidigo guard this
// at lint time; this test guards it in the suite. net/http itself is allowed
// (the Protocol seam returns *http.Request); its client surface is not.
func TestProtocolBoundaryNoBannedUse(t *testing.T) {
	_, _, violations := scanProtocolTree(t)
	for _, v := range violations {
		t.Error(v)
	}
}

// scanProtocolTree checks every non-test Go file under this directory,
// skipping testdata. It returns the directories it scanned, every directory
// holding any Go file, and the violations found.
func scanProtocolTree(t *testing.T) (scanned, withGo map[string]bool, violations []string) {
	t.Helper()
	scanned, withGo = map[string]bool{}, map[string]bool{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if name == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") {
			return nil
		}
		dir := filepath.ToSlash(filepath.Dir(path))
		withGo[dir] = true
		if strings.HasSuffix(name, "_test.go") {
			return nil
		}
		v, err := checkProtocolFile(fset, path)
		if err != nil {
			return err
		}
		scanned[dir] = true
		violations = append(violations, v...)
		return nil
	})
	if err != nil {
		t.Fatalf("walking the protocol tree: %v", err)
	}
	return scanned, withGo, violations
}

var (
	bannedImports = map[string]string{
		"net": "a protocol must not dial; invoke owns the dialer in core/internal/httpx",
		"github.com/swayam5342/plugit/core/internal/httpx":  "a protocol must not call httpx; invoke makes the one call",
		"github.com/swayam5342/plugit/internal/secrets":     "a protocol must not resolve a secret; invoke attaches credentials",
		"github.com/swayam5342/plugit/core/internal/invoke": "a protocol must not call invoke; invoke calls the protocol",
		"net/rpc":                       "a protocol must not open its own connection; invoke makes the one call",
		"net/smtp":                      "a protocol must not open its own connection; invoke makes the one call",
		"os/exec":                       "a protocol must not run a process (a credential helper or a dialer); invoke owns the call",
		"github.com/zalando/go-keyring": "a protocol must not read the keyring; internal/secrets resolves credentials for invoke",
	}
	// bannedSelectors maps an import path to its banned names; a name ending
	// in "*" bans every name with that prefix.
	bannedSelectors = map[string][]string{
		"net":        {"Dial*"},
		"crypto/tls": {"Dial*"},
		"os":         {"Getenv", "LookupEnv", "Environ"}, // env: secrets resolve in internal/secrets only
		"net/http": {"Client", "Transport", "NewFileTransport", "DefaultTransport", "DefaultClient", "Get", "Post", "PostForm", "Head",
			"ListenAndServe*", "Serve*", "Server"},
	}
)

// checkProtocolFile parses one Go file and returns its T17 violations: a
// banned import, or a banned selector resolved through the file's own import
// names (so `import h "net/http"` then `h.DefaultClient` is caught).
func checkProtocolFile(fset *token.FileSet, path string) ([]string, error) {
	file, err := parser.ParseFile(fset, filepath.Clean(path), nil, parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	var out []string
	// import name in this file -> every import path bound to it, so a later
	// import with the same name cannot hide an earlier banned one.
	local := map[string][]string{}
	for _, imp := range file.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		if why, bad := bannedImports[p]; bad {
			out = append(out, path+": imports "+p+": "+why+" (T17)")
		}
		name := p[strings.LastIndex(p, "/")+1:]
		if imp.Name != nil {
			name = imp.Name.Name
		}
		if _, ok := bannedSelectors[p]; ok && name == "." {
			// A dot import would let the banned names appear unqualified.
			out = append(out, path+": dot-imports "+p+" (T17)")
		}
		local[name] = append(local[name], p)
	}
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		id, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		for _, p := range local[id.Name] {
			for _, banned := range bannedSelectors[p] {
				prefix, wild := strings.CutSuffix(banned, "*")
				if sel.Sel.Name == banned || (wild && strings.HasPrefix(sel.Sel.Name, prefix)) {
					out = append(out, fset.Position(sel.Pos()).String()+": uses "+p+"."+sel.Sel.Name+": a protocol must not make or configure the call; invoke does (T17)")
				}
			}
		}
		return true
	})
	return out, nil
}
