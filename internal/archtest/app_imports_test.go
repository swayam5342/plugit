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
// on the public facade. They import only core, core/model, each other, the
// standard library and third-party modules.
var appPkgs = []string{"cli", "clients", "config", "oauthstore", "secrets", "store", "tui"}

// Every app package file and cmd/plugit (the main package), tests included,
// imports from this module only core, core/model and app packages: never
// core/internal, where the library lives. internal/ holds only app packages
// and internal/archtest, which is tests only and imported by nothing.
func TestAppImportsOnlyCore(t *testing.T) {
	root := moduleRoot(t, ".")
	mod := modulePath(t, root)
	allowed := func(imp string) bool {
		if imp == mod+"/core" || imp == mod+"/core/model" {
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
			t.Errorf("internal/%s is not an app package: add it to appPkgs, or put library code under core/internal", e.Name())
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
				if (imp == mod || strings.HasPrefix(imp, mod+"/")) && !allowed(imp) {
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

// Every file under core/ and examples/, tests included, imports nothing of
// the app (this module's internal/...) and never the keyring: the library
// takes credentials through core.Credential and persists through interfaces
// the app implements. Go's internal rule doesn't stop core from importing
// internal/..., and an import cycle catches it only for app packages that
// import core. examples/ embeds the library as a user would: from this
// module it imports only core and core/model.
func TestLibraryImportsNoApp(t *testing.T) {
	root := moduleRoot(t, ".")
	mod := modulePath(t, root)
	const keyring = "github.com/zalando/go-keyring"
	bad := map[string]bool{}
	for _, tree := range []string{"core", "examples"} {
		err := filepath.WalkDir(filepath.Join(root, tree), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") {
				return err
			}
			f, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, is := range f.Imports {
				imp, _ := strconv.Unquote(is.Path.Value)
				refused := imp == keyring || strings.HasPrefix(imp, mod+"/internal/") ||
					tree == "examples" && (imp == mod || strings.HasPrefix(imp, mod+"/")) && imp != mod+"/core" && imp != mod+"/core/model"
				if refused {
					rel, _ := filepath.Rel(root, path)
					bad[filepath.ToSlash(rel)+" imports "+imp] = true
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("scanning %s: %v", tree, err)
		}
	}
	for _, b := range slices.Sorted(maps.Keys(bad)) {
		t.Errorf("%s: the library never reaches into the app (examples import only core and core/model)", b)
	}
}
