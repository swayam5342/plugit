package archtest

import (
	"bufio"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// appPkgs are the app packages under internal/: the plugit program, built
// on plugit-core's public facade. They import only plugit-core, its model,
// each other, the standard library and third-party modules.
var appPkgs = []string{"cli", "clients", "config", "oauthstore", "secrets", "store", "tui"}

// Every app package file and cmd/plugit (the main package), tests included,
// imports from this module and plugit-core only plugit-core (the core
// facade), its model and app packages: never anything else of plugit-core.
// internal/ holds only app packages and internal/archtest, which is tests
// only and imported by nothing.
func TestAppImportsOnlyCore(t *testing.T) {
	root := moduleRoot(t, ".")
	mod := modulePath(t, root)
	allowed := func(imp string) bool {
		if imp == corePath || imp == modelPath {
			return true
		}
		return slices.ContainsFunc(appPkgs, func(p string) bool {
			return imp == mod+"/internal/"+p || strings.HasPrefix(imp, mod+"/internal/"+p+"/")
		})
	}

	entries, err := os.ReadDir(filepath.Join(root, "internal"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() && e.Name() != "archtest" && !slices.Contains(appPkgs, e.Name()) {
			t.Errorf("internal/%s is not an app package: add it to appPkgs, or put library code in plugit-core", e.Name())
		}
	}

	dirs := []string{filepath.Join("cmd", "plugit")}
	for _, pkg := range appPkgs {
		dirs = append(dirs, filepath.Join("internal", pkg))
	}
	bad := map[string]bool{}
	for _, rel := range dirs {
		dir := filepath.Join(root, rel)
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, is := range f.Imports {
				imp, _ := strconv.Unquote(is.Path.Value)
				ours := imp == mod || strings.HasPrefix(imp, mod+"/") || imp == corePath || strings.HasPrefix(imp, corePath+"/")
				if ours && !allowed(imp) {
					rel, _ := filepath.Rel(root, path)
					bad[filepath.ToSlash(rel)+" imports "+imp] = true
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("scanning %s: %v", filepath.ToSlash(rel), err)
		}
	}
	for _, b := range slices.Sorted(maps.Keys(bad)) {
		t.Errorf("%s: the app reaches the library only through core", b)
	}
}

// modulePath is the module path in root's go.mod.
func modulePath(t *testing.T, root string) string {
	t.Helper()
	f, err := os.Open(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if m, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module "); ok {
			return strings.Trim(strings.TrimSpace(m), `"`)
		}
	}
	t.Fatal("go.mod has no module line")
	return ""
}
