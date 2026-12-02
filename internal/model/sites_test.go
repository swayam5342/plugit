package model

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/constant"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// registryFile holds protocolSites, the registry this guard checks against.
const registryFile = "cli/protocol_sites_test.go"

// Every function outside internal/model and internal/protocol that branches
// on a protocol or on a tool's op shape must be in protocolSites (in
// registryFile), where each entry is checked for every protocol or says why
// its branch is neutral. So adding a protocol (gRPC in M11) can't silently
// fall through an unregistered `if m.Protocol == model.GraphQL`.
//
// A branch is a function that, type-checked (go/types, from source):
//   - uses model.REST, model.GraphQL or model.GRPC;
//   - calls model.ConfigSection, model.AuthTypeAllowed or model.KeyValid;
//   - compares or switches on a model.Protocol value, a .Protocol field or a
//     .Protocol() call;
//   - tests a model.Tool or model.Manifest's HTTP, GraphQL or GRPC field
//     against nil (config.API.GraphQL, a config section, is not one);
//   - compares model.OpKey.Method() (directly or via a variable) with "".
//
// The protocol packages are excluded: each one's Encode/Decode/Describe
// branches on its own op shape by definition, and T17's boundary test covers
// them. internal/model defines the table.
func TestNoUnregisteredProtocolBranch(t *testing.T) {
	found := protocolBranches(t, "..")
	registered := registeredSites(t, filepath.Join("..", filepath.FromSlash(registryFile)))
	for _, site := range slices.Sorted(maps.Keys(found)) {
		if !registered[site] {
			t.Errorf("%s branches on protocol or op shape (%s) but isn't in protocolSites in internal/%s: add an entry with a Check run for every protocol, or a Neutral reason",
				site, strings.Join(found[site], "; "), registryFile)
		}
	}
	for _, site := range slices.Sorted(maps.Keys(registered)) {
		if _, ok := found[site]; !ok {
			t.Errorf("protocolSites lists %s, but that function no longer branches on protocol or op shape: remove the entry", site)
		}
	}
}

// listedPkg is the part of `go list -json` the guard reads.
type listedPkg struct {
	ImportPath string
	Dir        string
	GoFiles    []string // non-test files after build constraints
	Export     string   // compiled export data, for importing it
}

// protocolBranches type-checks every non-test package under root (except
// model and protocol/**) from source and returns "dir/file.go:Func" -> what
// matched. Imports come from the build cache's export data (`go list
// -export`), which is far faster than type-checking every dependency from
// source and needs nothing outside the standard library.
func protocolBranches(t *testing.T, root string) map[string][]string {
	t.Helper()
	abs, err := filepath.Abs(root)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "list", "-export", "-deps", "-json=ImportPath,Dir,GoFiles,Export", "./...")
	cmd.Dir = abs
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	exports := map[string]string{}
	var targets []listedPkg
	internal := modelPath[:strings.LastIndex(modelPath, "/")]
	for dec := json.NewDecoder(bytes.NewReader(raw)); dec.More(); {
		var p listedPkg
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		exports[p.ImportPath] = p.Export
		rel, ok := strings.CutPrefix(p.ImportPath, internal+"/")
		if ok && rel != "model" && rel != "protocol" && !strings.HasPrefix(rel, "protocol/") {
			targets = append(targets, p)
		}
	}
	if len(targets) == 0 {
		t.Fatal("go list found no packages to check")
	}

	fset := token.NewFileSet()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		if exports[path] == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(exports[path])
	})
	out := map[string][]string{}
	for _, p := range targets {
		dir := p.Dir
		var files []*ast.File
		for _, name := range p.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		info := &types.Info{
			Types:      map[ast.Expr]types.TypeAndValue{},
			Uses:       map[*ast.Ident]types.Object{},
			Defs:       map[*ast.Ident]types.Object{},
			Selections: map[*ast.SelectorExpr]*types.Selection{},
		}
		conf := types.Config{Importer: imp}
		if _, err := conf.Check(p.ImportPath, fset, files, info); err != nil {
			t.Fatalf("type-checking %s: %v", p.ImportPath, err)
		}
		for _, f := range files {
			rel, err := filepath.Rel(abs, fset.Position(f.Pos()).Filename)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok {
					if m := branchesIn(decl, info); len(m) > 0 {
						t.Errorf("%s: a package-level declaration branches on protocol (%s); move it into a function so it can be registered", fset.Position(decl.Pos()), strings.Join(m, "; "))
					}
					continue
				}
				if m := branchesIn(fn, info); len(m) > 0 {
					out[filepath.ToSlash(rel)+":"+funcName(fn)] = m
				}
			}
		}
	}
	return out
}

// funcName is "Func" or "Recv.Method" (pointer or not).
func funcName(fn *ast.FuncDecl) string {
	if fn.Recv == nil || len(fn.Recv.List) == 0 {
		return fn.Name.Name
	}
	r := fn.Recv.List[0].Type
	if s, ok := r.(*ast.StarExpr); ok {
		r = s.X
	}
	if ix, ok := r.(*ast.IndexExpr); ok {
		r = ix.X
	}
	if id, ok := r.(*ast.Ident); ok {
		return id.Name + "." + fn.Name.Name
	}
	return fn.Name.Name
}

const modelPath = "github.com/swayam5342/plugit/internal/model"

// branchesIn lists, de-duplicated and sorted, the protocol branches in n.
func branchesIn(n ast.Node, info *types.Info) []string {
	hits := map[string]bool{}
	methodVars := map[types.Object]bool{} // vars assigned from OpKey.Method()
	ast.Inspect(n, func(n ast.Node) bool {
		as, ok := n.(*ast.AssignStmt)
		if !ok || len(as.Lhs) != len(as.Rhs) {
			return true
		}
		for i, r := range as.Rhs {
			if id, ok := as.Lhs[i].(*ast.Ident); ok && isOpKeyMethod(r, info) {
				if obj := info.ObjectOf(id); obj != nil {
					methodVars[obj] = true
				}
			}
		}
		return true
	})
	ast.Inspect(n, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Ident:
			if c, ok := info.Uses[x].(*types.Const); ok && inModel(c) && slices.Contains([]string{"REST", "GraphQL", "GRPC"}, c.Name()) {
				hits["uses model."+c.Name()] = true
			}
		case *ast.CallExpr:
			if f := calledFunc(x, info); f != nil && inModel(f) && slices.Contains([]string{"ConfigSection", "AuthTypeAllowed", "KeyValid"}, f.Name()) {
				hits["calls model."+f.Name()] = true
			}
		case *ast.SwitchStmt:
			if x.Tag != nil && isProtocolValue(x.Tag, info) {
				hits["switches on a protocol"] = true
			}
		case *ast.BinaryExpr:
			if x.Op != token.EQL && x.Op != token.NEQ {
				return true
			}
			for _, pair := range [2][2]ast.Expr{{x.X, x.Y}, {x.Y, x.X}} {
				a, b := ast.Unparen(pair[0]), ast.Unparen(pair[1])
				if isProtocolValue(a, info) {
					hits["compares a protocol"] = true
				}
				if info.Types[b].IsNil() {
					if f := opShapeField(a, info); f != "" {
						hits["tests ."+f+" against nil"] = true
					}
				}
				if tv := info.Types[b]; tv.Value != nil && tv.Value.Kind() == constant.String && constant.StringVal(tv.Value) == "" {
					if isOpKeyMethod(a, info) || (isIdent(a) && methodVars[info.ObjectOf(a.(*ast.Ident))]) {
						hits[`compares OpKey.Method() with ""`] = true
					}
				}
			}
		}
		return true
	})
	return slices.Sorted(maps.Keys(hits))
}

func inModel(o types.Object) bool { return o.Pkg() != nil && o.Pkg().Path() == modelPath }

func isIdent(e ast.Expr) bool { _, ok := e.(*ast.Ident); return ok }

func calledFunc(c *ast.CallExpr, info *types.Info) *types.Func {
	switch f := ast.Unparen(c.Fun).(type) {
	case *ast.Ident:
		fn, _ := info.Uses[f].(*types.Func)
		return fn
	case *ast.SelectorExpr:
		fn, _ := info.Uses[f.Sel].(*types.Func)
		return fn
	}
	return nil
}

// isProtocolValue: e has type model.Protocol, or is a .Protocol field or a
// .Protocol() call of any receiver (config.API.Protocol is a plain string).
func isProtocolValue(e ast.Expr, info *types.Info) bool {
	e = ast.Unparen(e)
	if n, ok := types.Unalias(info.TypeOf(e)).(*types.Named); ok && inModel(n.Obj()) && n.Obj().Name() == "Protocol" {
		return true
	}
	if c, ok := e.(*ast.CallExpr); ok {
		e = ast.Unparen(c.Fun)
	}
	s, ok := e.(*ast.SelectorExpr)
	return ok && s.Sel.Name == "Protocol"
}

// opShapeField is "HTTP", "GraphQL" or "GRPC" when e selects that field of
// a model.Tool or model.Manifest (directly or through a pointer).
func opShapeField(e ast.Expr, info *types.Info) string {
	s, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	sel := info.Selections[s]
	if sel == nil || sel.Kind() != types.FieldVal || !inModel(sel.Obj()) {
		return ""
	}
	field := sel.Obj()
	if !slices.Contains([]string{"HTTP", "GraphQL", "GRPC"}, field.Name()) {
		return ""
	}
	for _, owner := range []string{"Tool", "Manifest"} {
		st, ok := field.Pkg().Scope().Lookup(owner).Type().Underlying().(*types.Struct)
		if !ok {
			continue
		}
		for f := range st.Fields() {
			if f == field {
				return owner + "." + field.Name()
			}
		}
	}
	return ""
}

// isOpKeyMethod reports whether e is a call of model.OpKey.Method().
func isOpKeyMethod(e ast.Expr, info *types.Info) bool {
	c, ok := ast.Unparen(e).(*ast.CallExpr)
	if !ok {
		return false
	}
	s, ok := ast.Unparen(c.Fun).(*ast.SelectorExpr)
	if !ok {
		return false
	}
	sel := info.Selections[s]
	if sel == nil || sel.Kind() != types.MethodVal || sel.Obj().Name() != "Method" {
		return false
	}
	n, ok := types.Unalias(sel.Recv()).(*types.Named)
	return ok && inModel(n.Obj()) && n.Obj().Name() == "OpKey"
}

// registeredSites reads protocolSites' keys from the registry file's source
// (it lives in package cli's tests, which this package can't import).
func registeredSites(t *testing.T, path string) map[string]bool {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the registry: %v", err)
	}
	f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	var lit *ast.CompositeLit
	ast.Inspect(f, func(n ast.Node) bool {
		if vs, ok := n.(*ast.ValueSpec); ok && len(vs.Names) == 1 && vs.Names[0].Name == "protocolSites" && len(vs.Values) == 1 {
			lit, _ = vs.Values[0].(*ast.CompositeLit)
		}
		return lit == nil
	})
	if lit == nil {
		t.Fatalf("%s: no `var protocolSites = map[string]...{...}` literal", path)
	}
	for _, el := range lit.Elts {
		var bl *ast.BasicLit
		if kv, ok := el.(*ast.KeyValueExpr); ok {
			bl, _ = kv.Key.(*ast.BasicLit)
		}
		if bl == nil || bl.Kind != token.STRING {
			t.Fatalf("%s: every protocolSites key must be a string literal", path)
		}
		k, err := strconv.Unquote(bl.Value)
		if err != nil {
			t.Fatal(err)
		}
		out[k] = true
	}
	return out
}
