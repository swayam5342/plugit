package archtest

import (
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The guard's mutation cases: each body is a branch class M11 could add, and
// branchesIn must see it; the "neutral" ones must stay unseen.
func TestBranchDetection(t *testing.T) {
	cases := map[string]struct {
		body string
		want bool
	}{
		"conversion in a switch":    {`switch string(m.Protocol) { case "graphql": }`, true},
		"conversion in a compare":   {`_ = string(p) == "graphql"`, true},
		"aliased config protocol":   {`q := cfg.Protocol; _ = q == "graphql"`, true},
		"var-aliased protocol":      {`var q = cfg.Protocol; _ = q == "graphql"`, true},
		"aliased op shape":          {`op := tl.GraphQL; _ = op != nil`, true},
		"var-aliased op shape":      {`var op = tl.GRPC; _ = op != nil`, true},
		"chained alias":             {`q := cfg.Protocol; r := q; _ = r == "graphql"`, true}, // a plain string: only alias chaining finds it
		"map indexed by a protocol": {`_ = rules[m.Protocol]`, true},
		"method value":              {`f := model.KeyValid; _ = f(p, tl.Key)`, true},
		"aliased OpKey.Method()":    {`if x := tl.Key.Method(); x != "" {}`, true},
		"uncompared OpKey.Method()": {`_ = tl.Key.Method() + " x"`, true},
		"OpKey.Path()":              {`_ = tl.Key.Path()`, true},
		"OpKey.Path method value":   {`f := tl.Key.Path; _ = f`, true},
		"OpKey.Method method expr":  {`_ = model.OpKey.Method`, true},
		"embedded OpKey.Method()":   {`var e struct{ model.OpKey }; _ = e.Method()`, true},
		"pointer OpKey.Path expr":   {`_ = (*model.OpKey).Path`, true},
		"HTTPOp.Method field":       {`_ = tl.HTTP.Method`, false},
		"config section nil test":   {`_ = cfg.GraphQL != nil`, false},
		"aliased config section":    {`g := cfg.GraphQL; _ = g != nil`, false},
		"aliased non-protocol":      {`q := cfg.Name; _ = q == "graphql"`, false},
		"map indexed by a string":   {`_ = names[cfg.Name]`, false},
	}
	exports, pkgs := goList(t, moduleRoot(t, "."))
	modelPath, configPath := modulePkg(t, pkgs, "/model"), modulePkg(t, pkgs, "/internal/config")
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			src := `package x

import (
	"` + configPath + `"
	"` + modelPath + `"
)

var rules map[model.Protocol]int
var names map[string]int

func f(m model.Manifest, tl model.Tool, cfg config.API, p model.Protocol) {
	` + tc.body + `
}
`
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, filepath.Join(t.TempDir(), "x.go"), src, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			info := typeCheck(t, fset, exports, "x", []*ast.File{file})
			var fn *ast.FuncDecl
			for _, d := range file.Decls {
				if d, ok := d.(*ast.FuncDecl); ok {
					fn = d
				}
			}
			got := branchesIn(fn, info, modelPath)
			if (len(got) > 0) != tc.want {
				t.Errorf("branchesIn(%s) = %q, want a match: %v", tc.body, got, tc.want)
			}
		})
	}
}

// moduleRoot walks up to go.mod from any directory below it.
func TestGuardFindsModuleRoot(t *testing.T) {
	want, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if got := moduleRoot(t, "."); got != want {
		t.Errorf("moduleRoot(.) = %q, want %q", got, want)
	}
	tmp := t.TempDir()
	deep := filepath.Join(tmp, "a", "b")
	writeFile(t, filepath.Join(tmp, "go.mod"), "module example.test/m\n")
	if err := os.MkdirAll(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	if got := moduleRoot(t, deep); got != tmp {
		t.Errorf("moduleRoot(%s) = %q, want %q", deep, got, tmp)
	}
}

// fakeModel is the part of the model package the guard keys on.
const fakeModel = "package model\n\ntype Protocol string\n\nconst GraphQL Protocol = \"graphql\"\n"

// The guard finds model wherever it lives and scans both roots: the core
// facade and core/internal always, internal only in the subtest whose model
// lives there (in the other, internal doesn't exist and is skipped). It skips
// the model, the protocol packages and packages outside the scan roots.
func TestGuardScansBothRoots(t *testing.T) {
	for name, modelDir := range map[string]string{"model under internal": "internal/model", "model under core": "core/model"} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, "go.mod"), "module example.test/m\n\ngo 1.26\n")
			writeFile(t, filepath.Join(root, modelDir, "model.go"), fakeModel)
			branch := func(pkg, fn string) string {
				return "package " + pkg + "\n\nimport \"example.test/m/" + modelDir + "\"\n\nfunc " + fn + "(p model.Protocol) bool { return p == model.GraphQL }\n"
			}
			writeFile(t, filepath.Join(root, "core", "internal", "x", "x.go"), branch("x", "F"))
			writeFile(t, filepath.Join(root, "core", "internal", "protocol", "p", "p.go"), branch("p", "P"))
			writeFile(t, filepath.Join(root, "core", "f.go"), branch("core", "G"))
			writeFile(t, filepath.Join(root, "other", "c", "c.go"), branch("c", "C"))
			writeFile(t, filepath.Join(root, modelDir, "branch.go"), "package model\n\nfunc B(p Protocol) bool { return p == GraphQL }\n")
			got := slices.Sorted(maps.Keys(protocolBranches(t, root)))
			if want := []string{"core/f.go:G", "core/internal/x/x.go:F"}; !slices.Equal(got, want) {
				t.Errorf("protocolBranches = %q, want %q", got, want)
			}
		})
	}
}

func writeFile(t *testing.T, path, src string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
}
