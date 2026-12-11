// Package archtest holds guards over the module's architecture. It has only
// tests: it reads packages from source and imports none of them.
package archtest

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/importer"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// scanRoots are the trees the guard checks, relative to the module root:
// internal (the app). plugit-core runs the same guard over its own tree.
var scanRoots = []string{"internal"}

// corePath is plugit-core, the library the app is built on; modelPath is its
// model package, which the guard keys on. The guard type-checks model through
// `go list -export`: from a go.work workspace, a replace or the module cache.
const (
	corePath  = "github.com/swayam5342/plugit-core"
	modelPath = corePath + "/model"
)

// Every function under a scan root, outside the model and protocol packages,
// that branches on a protocol or on a tool's op shape must be in a
// protocolSites registry (a registryName file: the library package's own, or
// internal/cli's for an app package), where each entry is checked for every
// protocol or says why its branch is neutral. So adding a protocol (gRPC in
// M11) can't silently fall through an unregistered
// `if m.Protocol == model.GraphQL`. Keys are "<path from the module
// root>:<Func>", so a package move changes only their path prefix.
//
// A branch is a function that, type-checked (go/types, from source):
//   - uses model.REST, model.GraphQL or model.GRPC;
//   - calls or takes the value of model.ConfigSection, model.AuthTypeAllowed
//     or model.KeyValid;
//   - compares, switches on or indexes a map by a protocol: a model.Protocol
//     value, a .Protocol field or .Protocol() call, a conversion of one
//     (string(m.Protocol)), or a local assigned from one;
//   - tests a model.Tool or model.Manifest's HTTP, GraphQL or GRPC field (or
//     a local assigned from one) against nil (config.API.GraphQL, a config
//     section, is not one);
//   - uses model.OpKey's Method or Path in any way (a call, a method value
//     or a method expression): both are "" for a non-REST key.
//
// The protocol packages are excluded: each one's Encode/Decode/Describe
// branches on its own op shape by definition, and T17's boundary test covers
// them. The model package defines the table.
func TestNoUnregisteredProtocolBranch(t *testing.T) {
	root := moduleRoot(t, ".")
	found := protocolBranches(t, root)
	registered, problems := registeredSites(t, root)
	for _, p := range problems {
		t.Error(p)
	}
	for _, site := range slices.Sorted(maps.Keys(found)) {
		if _, ok := registered[site]; !ok {
			t.Errorf("%s branches on protocol or op shape (%s) but isn't in any protocolSites registry: add an entry with a Check run for every protocol, or a Neutral reason, to the %s of its package (internal/cli's for an app package)",
				site, strings.Join(found[site], "; "), registryName)
		}
	}
	for _, site := range slices.Sorted(maps.Keys(registered)) {
		if _, ok := found[site]; !ok {
			t.Errorf("%s lists %s, but that function no longer branches on protocol or op shape: remove the entry", registered[site], site)
		}
	}
}

// moduleRoot is the nearest directory at or above dir holding a go.mod.
func moduleRoot(t *testing.T, dir string) string {
	t.Helper()
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the test's directory")
		}
		dir = parent
	}
}

// listedPkg is the part of `go list -json` the guard reads.
type listedPkg struct {
	ImportPath string
	Dir        string
	GoFiles    []string // non-test files after build constraints
	Export     string   // compiled export data, for importing it
	DepOnly    bool     // a dependency, not one of the module's packages
}

// goList runs `go list -export -deps ./...` in the module root dir: every
// package's export data (for importing it) and the listed packages.
func goList(t *testing.T, dir string) (exports map[string]string, pkgs []listedPkg) {
	t.Helper()
	// The test's own toolchain, not PATH's: export data must match the
	// importer this binary was built with. (A test binary runs where its
	// toolchain built it, so GOROOT is that toolchain; nothing here is input.)
	// GOROOT is "" under -trimpath; PATH's go is the only choice then.
	goBin := "go"
	if r := runtime.GOROOT(); r != "" { //nolint:staticcheck // SA1019: see above
		goBin = filepath.Join(r, "bin", "go")
	}
	cmd := exec.CommandContext(t.Context(), goBin, "list", "-export", "-deps", "-json=ImportPath,Dir,GoFiles,Export,DepOnly", "./...")
	cmd.Dir = dir
	raw, err := cmd.Output()
	if err != nil {
		var stderr []byte
		if ee := (*exec.ExitError)(nil); errors.As(err, &ee) {
			stderr = ee.Stderr
		}
		t.Fatalf("go list: %v: %s", err, stderr)
	}
	exports = map[string]string{}
	for dec := json.NewDecoder(bytes.NewReader(raw)); dec.More(); {
		var p listedPkg
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		exports[p.ImportPath] = p.Export
		pkgs = append(pkgs, p)
	}
	return exports, pkgs
}

// typeCheck type-checks files as package path, importing from exports.
func typeCheck(t *testing.T, fset *token.FileSet, exports map[string]string, path string, files []*ast.File) *types.Info {
	t.Helper()
	imp := importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		if exports[path] == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(exports[path])
	})
	info := &types.Info{
		Types:      map[ast.Expr]types.TypeAndValue{},
		Uses:       map[*ast.Ident]types.Object{},
		Defs:       map[*ast.Ident]types.Object{},
		Selections: map[*ast.SelectorExpr]*types.Selection{},
	}
	conf := types.Config{Importer: imp}
	if _, err := conf.Check(path, fset, files, info); err != nil {
		t.Fatalf("type-checking %s: %v", path, err)
	}
	return info
}

// protocolBranches type-checks every non-test package in a scan root of the
// module at root (except the model package and **/internal/protocol/**)
// from source and returns "dir/file.go:Func" (from root) -> what matched.
// Imports come from the build cache's export data (`go list -export`), which
// is far faster than type-checking every dependency from source and needs
// nothing outside the standard library.
func protocolBranches(t *testing.T, root string) map[string][]string {
	t.Helper()
	exports, pkgs := goList(t, root)
	var targets []listedPkg
	for _, p := range pkgs {
		rel, err := filepath.Rel(root, p.Dir)
		if err != nil || p.DepOnly {
			continue
		}
		r := filepath.ToSlash(rel)
		inRoot := slices.ContainsFunc(scanRoots, func(sr string) bool { return r == sr || strings.HasPrefix(r, sr+"/") })
		isProto := strings.Contains("/"+r+"/", "/internal/protocol/") // internal/protocol/**
		if inRoot && !isProto && p.ImportPath != modelPath {
			targets = append(targets, p)
		}
	}
	if len(targets) == 0 {
		t.Fatal("go list found no packages to check")
	}

	fset := token.NewFileSet()
	out := map[string][]string{}
	for _, p := range targets {
		// go list runs as a subprocess, which the test cache can't see: listing
		// each directory here makes a new file in an existing package
		// invalidate a cached PASS.
		if _, err := os.ReadDir(p.Dir); err != nil {
			t.Fatal(err)
		}
		var files []*ast.File
		// shortcut: GoFiles holds only this GOOS/GOARCH's files, so a branch in
		// a file for another OS goes unseen; take the union over GOOS values once
		// a protocol site lands in an OS-specific file.
		for _, name := range p.GoFiles {
			f, err := parser.ParseFile(fset, filepath.Join(p.Dir, name), nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			files = append(files, f)
		}
		info := typeCheck(t, fset, exports, p.ImportPath, files)
		for _, f := range files {
			rel, err := filepath.Rel(root, fset.Position(f.Pos()).Filename)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range f.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok {
					if m := branchesIn(decl, info, modelPath); len(m) > 0 {
						t.Errorf("%s: a package-level declaration branches on protocol (%s); move it into a function so it can be registered", fset.Position(decl.Pos()), strings.Join(m, "; "))
					}
					continue
				}
				if m := branchesIn(fn, info, modelPath); len(m) > 0 {
					out[filepath.ToSlash(rel)+":"+funcName(fn)] = m
				}
			}
		}
	}
	return out
}

// modulePkg is the import path of the one module package ending in suffix.
func modulePkg(t *testing.T, pkgs []listedPkg, suffix string) string {
	t.Helper()
	var paths []string
	for _, p := range pkgs {
		if !p.DepOnly && strings.HasSuffix(p.ImportPath, suffix) {
			paths = append(paths, p.ImportPath)
		}
	}
	if len(paths) != 1 {
		t.Fatalf("want one module package ending in %s, found %q", suffix, paths)
	}
	return paths[0]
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

// branchScan is one function's scan. vars holds the locals assigned (`:=`,
// `=` or `var x =`) from a protocol value ("protocol") or an op-shape field
// ("Tool.GraphQL", ...), so
// `p := cfg.Protocol; p == "graphql"` and `op := t.GraphQL; op != nil` count.
type branchScan struct {
	info      *types.Info
	modelPath string
	vars      map[types.Object]string
}

// branchesIn lists, de-duplicated and sorted, the protocol branches in n;
// modelPath is the model package's import path.
func branchesIn(n ast.Node, info *types.Info, modelPath string) []string {
	s := branchScan{info: info, modelPath: modelPath, vars: map[types.Object]string{}}
	alias := func(id *ast.Ident, r ast.Expr) {
		obj := info.ObjectOf(id)
		switch {
		case obj == nil:
		case s.isProtocolValue(r):
			s.vars[obj] = "protocol"
		case s.opShapeField(r) != "":
			s.vars[obj] = s.opShapeField(r)
		}
	}
	// In source order, so an alias of an alias is seen too.
	ast.Inspect(n, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if len(x.Lhs) == len(x.Rhs) {
				for i, r := range x.Rhs {
					if id, ok := x.Lhs[i].(*ast.Ident); ok {
						alias(id, r)
					}
				}
			}
		case *ast.ValueSpec:
			if len(x.Names) == len(x.Values) {
				for i, r := range x.Values {
					alias(x.Names[i], r)
				}
			}
		}
		return true
	})

	hits := map[string]bool{}
	ast.Inspect(n, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.Ident:
			switch o := info.Uses[x].(type) {
			case *types.Const:
				if s.inModel(o) && slices.Contains([]string{"REST", "GraphQL", "GRPC"}, o.Name()) {
					hits["uses model."+o.Name()] = true
				}
			case *types.Func: // a call or a method value
				if s.inModel(o) && slices.Contains([]string{"ConfigSection", "AuthTypeAllowed", "KeyValid"}, o.Name()) {
					hits["uses model."+o.Name()] = true
				}
			}
		case *ast.SelectorExpr:
			// The method object itself, so a promoted (embedded) method or a
			// pointer-receiver method expression is caught too.
			if sel := info.Selections[x]; sel != nil {
				if fn, ok := sel.Obj().(*types.Func); ok && slices.Contains([]string{"(" + s.modelPath + ".OpKey).Method", "(" + s.modelPath + ".OpKey).Path"}, fn.FullName()) {
					hits["uses OpKey."+fn.Name()] = true
				}
			}
		case *ast.IndexExpr:
			if s.isProtocolValue(x.Index) {
				hits["indexes by a protocol"] = true
			}
		case *ast.SwitchStmt:
			if x.Tag != nil && s.isProtocolValue(x.Tag) {
				hits["switches on a protocol"] = true
			}
		case *ast.BinaryExpr:
			if x.Op != token.EQL && x.Op != token.NEQ {
				return true
			}
			for _, pair := range [2][2]ast.Expr{{x.X, x.Y}, {x.Y, x.X}} {
				a, b := ast.Unparen(pair[0]), ast.Unparen(pair[1])
				if s.isProtocolValue(a) {
					hits["compares a protocol"] = true
				}
				if info.Types[b].IsNil() {
					if f := s.opShapeField(a); f != "" {
						hits["tests ."+f+" against nil"] = true
					}
				}
			}
		}
		return true
	})
	return slices.Sorted(maps.Keys(hits))
}

func (s branchScan) inModel(o types.Object) bool {
	return o.Pkg() != nil && o.Pkg().Path() == s.modelPath
}

// alias is what vars recorded for e when e is a local, else "".
func (s branchScan) alias(e ast.Expr) string {
	if id, ok := e.(*ast.Ident); ok {
		if obj := s.info.ObjectOf(id); obj != nil {
			return s.vars[obj]
		}
	}
	return ""
}

// isProtocolValue: e has type model.Protocol, is a .Protocol field or a
// .Protocol() call of any receiver (config.API.Protocol is a plain string),
// a conversion of one (string(m.Protocol)), or a local assigned from one.
func (s branchScan) isProtocolValue(e ast.Expr) bool {
	e = ast.Unparen(e)
	if n, ok := types.Unalias(s.info.TypeOf(e)).(*types.Named); ok && s.inModel(n.Obj()) && n.Obj().Name() == "Protocol" {
		return true
	}
	if s.alias(e) == "protocol" {
		return true
	}
	if c, ok := e.(*ast.CallExpr); ok {
		if len(c.Args) == 1 && s.info.Types[c.Fun].IsType() {
			return s.isProtocolValue(c.Args[0])
		}
		e = ast.Unparen(c.Fun)
	}
	sel, ok := e.(*ast.SelectorExpr)
	return ok && sel.Sel.Name == "Protocol"
}

// opShapeField is "Tool.HTTP", "Manifest.GraphQL" and so on when e selects
// the HTTP, GraphQL or GRPC field of a model.Tool or model.Manifest
// (directly or through a pointer), or is a local assigned from one.
func (s branchScan) opShapeField(e ast.Expr) string {
	if a := s.alias(e); strings.Contains(a, ".") {
		return a
	}
	x, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	sel := s.info.Selections[x]
	if sel == nil || sel.Kind() != types.FieldVal || !s.inModel(sel.Obj()) {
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
