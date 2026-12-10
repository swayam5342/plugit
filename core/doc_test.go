package core

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The architecture doc names every export of package core, so it can't
// drift silently: each exported func, type, var and const, each exported
// method of an exported type as "Type.Method", and each method of an
// exported interface the same way. A name counts only inside code (a
// `span` or a fenced block), so the English words "Load" or "Result"
// don't satisfy it. Struct fields aren't checked.
func TestArchitectureDocMentionsFacade(t *testing.T) {
	doc := docCode(t, filepath.Join(moduleRootDir(t), "docs", "architecture.md"))
	for _, name := range coreExports(t) {
		if !regexp.MustCompile(`\b` + regexp.QuoteMeta(name) + `\b`).MatchString(doc) {
			t.Errorf("docs/architecture.md doesn't name core's %s in code: describe it there", name)
		}
	}
}

// coreExports lists the exported names declared in this package's non-test
// files, methods as "Type.Method".
func coreExports(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	fset := token.NewFileSet()
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			switch d := d.(type) {
			case *ast.FuncDecl:
				if !d.Name.IsExported() {
					continue
				}
				if d.Recv == nil {
					names = append(names, d.Name.Name)
				} else if recv := recvName(d.Recv.List[0].Type); ast.IsExported(recv) {
					names = append(names, recv+"."+d.Name.Name)
				}
			case *ast.GenDecl:
				for _, s := range d.Specs {
					switch s := s.(type) {
					case *ast.TypeSpec:
						if !s.Name.IsExported() {
							continue
						}
						names = append(names, s.Name.Name)
						if it, ok := s.Type.(*ast.InterfaceType); ok {
							for _, m := range it.Methods.List {
								for _, n := range m.Names {
									if n.IsExported() {
										names = append(names, s.Name.Name+"."+n.Name)
									}
								}
							}
						}
					case *ast.ValueSpec:
						for _, n := range s.Names {
							if n.IsExported() {
								names = append(names, n.Name)
							}
						}
					}
				}
			}
		}
	}
	if len(names) == 0 {
		t.Fatal("found no exports in package core")
	}
	slices.Sort(names)
	return names
}

// recvName is a method receiver's type name (T or *T).
func recvName(e ast.Expr) string {
	if s, ok := e.(*ast.StarExpr); ok {
		e = s.X
	}
	if id, ok := e.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

var (
	fenceRe = regexp.MustCompile("(?s)```.*?```")
	spanRe  = regexp.MustCompile("`[^`\n]+`")
)

// docCode is the code in the Markdown file at path: its fenced blocks and
// inline code spans, one per line.
func docCode(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path) // #nosec G304 -- the module's own doc
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	code := fenceRe.FindAllString(text, -1)
	code = append(code, spanRe.FindAllString(fenceRe.ReplaceAllString(text, ""), -1)...)
	return strings.Join(code, "\n")
}

// moduleRootDir is the nearest directory at or above this one holding a
// go.mod.
func moduleRootDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(".")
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
