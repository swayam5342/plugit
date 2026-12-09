package core_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// stateRoots are the trees behind the facade, from the module root: core
// (core, core/model and the library under core/internal).
var stateRoots = []string{"core"}

// allowedCalls are the initializers that build an immutable value once.
var allowedCalls = map[string]bool{
	"errors.New": true, "fmt.Errorf": true, // sentinel errors
	"regexp.MustCompile":    true,                              // a compiled regexp is safe for concurrent use and never changes
	"netip.MustParsePrefix": true, "netip.MustParseAddr": true, // values
	"sync.OnceValue": true, "sync.OnceValues": true, "sync.OnceFunc": true, // computed once, then read-only
	"core/internal/httpx.mustPrefixes":        true, // parses constant CIDRs into a slice never written after
	"core/internal/lint.wordSet":              true, // builds a set from a constant word list
	"core/internal/mcpserver.json.RawMessage": true, // confirmSchema: a conversion of a constant, bytes no code writes
}

// TestNoPackageLevelMutableState (facade checklist g): nothing behind the
// facade keeps state between two servers in one process. A package-level
// var in a non-test file of a stateRoots package passes only when:
//
//   - its name is _ (a compile-time interface assertion), or
//   - it is initialized by an allowedCalls call, a composite literal, or a
//     selector naming another package's Err* sentinel (core re-exports
//     them by value), and a composite literal calls only allowedCalls and
//     holds no clock or randomness func (time.Now, rand.*) outside a func
//     literal's body, and
//   - no non-test file of its package writes it: no =, op=, ++ or --, no
//     assignment to an index or field of it, no range assignment to it, no
//     &v, delete(v, …), clear(v) or copy(v, …), and
//   - neither its type nor a composite literal's type mentions a sync or
//     sync/atomic type (map[string]*sync.Mutex included).
//
// Writes are found syntactically: an identifier is the var when its name
// matches and the parser resolved it to the package-level declaration or
// left it unresolved (declared in another file); locals shadow it.
//
// shortcut: a mutation through a function parameter (fill(table) writing
// table[k]) or a pointer-receiver method isn't seen; upgrade to a go/types
// escape check if a stateRoots package ever passes a package var to code
// that writes it (none does today).
func TestNoPackageLevelMutableState(t *testing.T) {
	root := ".."
	fset := token.NewFileSet()
	var problems []string
	for _, sr := range stateRoots {
		dirs := map[string][]*ast.File{}
		err := filepath.WalkDir(filepath.Join(root, sr), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path) // #nosec G122 G304 -- the module's own sources, read once
			if err != nil {
				return err
			}
			f, err := parser.ParseFile(fset, path, src, 0)
			if err != nil {
				return err
			}
			dirs[filepath.Dir(path)] = append(dirs[filepath.Dir(path)], f)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		for dir, files := range dirs {
			rel, _ := filepath.Rel(root, dir)
			problems = append(problems, packageState(fset, filepath.ToSlash(rel), files)...)
		}
	}
	slices.Sort(problems)
	for _, p := range problems {
		t.Error(p)
	}
}

// packageState applies the rules to one package's files.
func packageState(fset *token.FileSet, pkg string, files []*ast.File) []string {
	var problems []string
	decls := map[string]*ast.ValueSpec{}
	for _, f := range files {
		for _, d := range f.Decls {
			gd, ok := d.(*ast.GenDecl)
			if !ok || gd.Tok != token.VAR {
				continue
			}
			for _, spec := range gd.Specs {
				vs := spec.(*ast.ValueSpec)
				for i, n := range vs.Names {
					if n.Name == "_" {
						continue
					}
					decls[n.Name] = vs
					var init ast.Expr
					if i < len(vs.Values) {
						init = vs.Values[i]
					}
					if why := badInit(pkg, vs.Type, init); why != "" {
						problems = append(problems, fmt.Sprintf("%s: var %s %s", pkg, n.Name, why))
					}
				}
			}
		}
	}
	isVar := func(e ast.Expr) (string, bool) {
		for {
			switch x := e.(type) {
			case *ast.IndexExpr:
				e = x.X
				continue
			case *ast.SelectorExpr:
				e = x.X
				continue
			case *ast.ParenExpr:
				e = x.X
				continue
			case *ast.StarExpr:
				e = x.X
				continue
			case *ast.Ident:
				vs, ok := decls[x.Name]
				if !ok {
					return "", false
				}
				if x.Obj == nil {
					return x.Name, true
				}
				return x.Name, x.Obj.Decl == vs
			}
			return "", false
		}
	}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			var written []ast.Expr
			switch x := n.(type) {
			case *ast.AssignStmt:
				if x.Tok != token.DEFINE {
					written = x.Lhs
				}
			case *ast.IncDecStmt:
				written = []ast.Expr{x.X}
			case *ast.RangeStmt:
				if x.Tok == token.ASSIGN {
					written = []ast.Expr{x.Key, x.Value}
				}
			case *ast.UnaryExpr:
				if x.Op == token.AND {
					written = []ast.Expr{x.X}
				}
			case *ast.CallExpr:
				if id, ok := x.Fun.(*ast.Ident); ok && (id.Name == "delete" || id.Name == "clear" || id.Name == "copy") && len(x.Args) > 0 {
					written = x.Args[:1]
				}
			}
			for _, w := range written {
				if name, ok := isVar(w); ok {
					problems = append(problems, fmt.Sprintf("%s: var %s is written at %s", pkg, name, fset.Position(w.Pos())))
				}
			}
			return true
		})
	}
	return problems
}

// badInit says why a package-level var's declaration isn't immutable, or "".
func badInit(pkg string, typ, init ast.Expr) string {
	if syncType(typ) {
		return "has a sync or atomic type"
	}
	switch x := init.(type) {
	case nil:
		return "has no initializer (its zero value is state to be filled in)"
	case *ast.CompositeLit:
		return badLiteral(pkg, x)
	case *ast.CallExpr:
		if name := callName(x.Fun); allowedCalls[name] || allowedCalls[pkg+"."+name] {
			return ""
		}
		return fmt.Sprintf("is initialized by %s, which isn't in allowedCalls", callName(x.Fun))
	case *ast.SelectorExpr:
		if _, ok := x.X.(*ast.Ident); ok && strings.HasPrefix(x.Sel.Name, "Err") {
			return ""
		}
	}
	return "has an initializer that isn't a sentinel error, a compiled regexp, a composite literal or an allowedCalls call"
}

func callName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.SelectorExpr:
		if id, ok := x.X.(*ast.Ident); ok {
			return id.Name + "." + x.Sel.Name
		}
	case *ast.IndexExpr: // a generic call: sync.OnceValue[T]
		return callName(x.X)
	case *ast.Ident:
		return x.Name
	}
	return fmt.Sprintf("%T", e)
}

// badLiteral says why a composite literal isn't an immutable value, or "":
// a sync type anywhere in a type it spells, a call outside allowedCalls, or
// a clock or randomness func held as a value. A func literal's body runs
// per call, not at init, so it isn't searched.
func badLiteral(pkg string, lit *ast.CompositeLit) string {
	var why string
	ast.Inspect(lit, func(n ast.Node) bool {
		if why != "" {
			return false
		}
		switch x := n.(type) {
		case *ast.FuncLit:
			return false
		case *ast.CompositeLit:
			if syncType(x.Type) {
				why = "has a sync or atomic type"
			}
		case *ast.CallExpr:
			if name := callName(x.Fun); !allowedCalls[name] && !allowedCalls[pkg+"."+name] {
				why = fmt.Sprintf("is initialized by %s, which isn't in allowedCalls", name)
			}
		case *ast.SelectorExpr:
			if id, ok := x.X.(*ast.Ident); ok && (id.Name == "rand" || id.Name == "time" && clockFuncs[x.Sel.Name]) {
				why = "holds " + id.Name + "." + x.Sel.Name + ", a clock or randomness source"
			}
		}
		return true
	})
	return why
}

// clockFuncs are the time functions whose value differs per call.
var clockFuncs = map[string]bool{"Now": true, "Since": true, "Until": true, "After": true, "Tick": true, "NewTimer": true, "NewTicker": true}

// syncType reports whether a type expression mentions a sync or sync/atomic
// type anywhere: *sync.Mutex, []atomic.Int64, map[string]*sync.Mutex, a
// struct with a sync.Mutex field.
func syncType(e ast.Expr) bool {
	if e == nil {
		return false
	}
	found := false
	ast.Inspect(e, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok && (id.Name == "sync" || id.Name == "atomic") {
				found = true
			}
		}
		return !found
	})
	return found
}

// The guard itself: each kind of mutable state is reported, and a local
// that shadows a package var is not.
func TestPackageStateGuardCatchesMutation(t *testing.T) {
	src := `package x

import (
	"errors"
	"math/rand"
	"sync"
	"sync/atomic"
	"time"
)

var ErrX = errors.New("x")
var table = map[string]int{"a": 1}
var counter = []int{0}
var unset int
var mu = sync.Mutex{}
var now = time.Now
var shadowed = []string{"a"}
var _ = errors.New("assertion")
var plain = []int{1}
var summed = []int{1}
var field = struct{ N int }{}
var passed = []int{1}
var ranged = []string{"k"}
var locks = map[string]*sync.Mutex{}
var hits atomic.Int64
var clocks = struct{ Now func() time.Time }{Now: time.Now}
var dice = []func() int{rand.Int}
var built = []*int{fresh()}
var funcs = map[string]func() time.Time{"now": func() time.Time { return time.Now() }}
var copied = []int{1}

func fresh() *int { return new(int) }

func f() {
	table["b"] = 2
	counter[0]++
	p := &shadowed
	_ = p
}

func g() {
	shadowed := 1
	shadowed = 2
	_ = shadowed
}

func h(xs []string) {
	plain = nil
	summed[0] += 1
	field.N = 1
	fill(&passed)
	copy(copied, []int{2})
	for ranged[0] = range xs {
	}
}

func fill(*[]int) {}
`
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "x.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(packageState(fset, "x", []*ast.File{f}), "\n")
	for _, want := range []string{"var table is written", "var counter is written", "var unset has no initializer",
		"var mu has a sync", "var now has an initializer", "var shadowed is written at x.go:37",
		"var plain is written", "var summed is written", "var field is written", "var passed is written",
		"var ranged is written", "var locks has a sync", "var hits has a sync", "var clocks holds time.Now",
		"var dice holds rand.Int", "var built is initialized by fresh", "var copied is written"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "ErrX") || strings.Contains(got, "x.go:42") || strings.Count(got, "shadowed") != 1 ||
		strings.Contains(got, "funcs") {
		t.Errorf("false positives in:\n%s", got)
	}
}
