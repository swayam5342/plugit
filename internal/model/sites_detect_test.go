package model

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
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
	exports, _ := goList(t, "..")
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			src := `package x

import (
	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/model"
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
			got := branchesIn(fn, info)
			if (len(got) > 0) != tc.want {
				t.Errorf("branchesIn(%s) = %q, want a match: %v", tc.body, got, tc.want)
			}
		})
	}
}
