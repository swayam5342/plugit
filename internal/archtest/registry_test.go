package archtest

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// registryName is the file, in a package's own tests, that holds its
// protocolSites registry.
const registryName = "protocol_sites_test.go"

// registeredSites reads the protocolSites keys of every registryName file
// under the scan roots of the module at root, from source (they live in
// packages' tests, which can't be imported): key -> its registry, from root.
// problems describes each key outside its own package's registry and each
// key found in a second registry.
func registeredSites(t *testing.T, root string) (sites map[string]string, problems []string) {
	t.Helper()
	sites = map[string]string{}
	for _, sr := range scanRoots {
		err := filepath.WalkDir(filepath.Join(root, filepath.FromSlash(sr)), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.Name() != registryName {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			rel = filepath.ToSlash(rel)
			for _, k := range registryKeys(t, path) {
				if !ownsKey(rel, k) {
					problems = append(problems, fmt.Sprintf("%s is in %s: move it to its own package's %s", k, rel, registryName))
				}
				if prev, ok := sites[k]; ok {
					problems = append(problems, fmt.Sprintf("%s is in both %s and %s", k, prev, rel))
					continue
				}
				sites[k] = rel
			}
			return nil
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatal(err)
		}
	}
	return sites, problems
}

// appRegistry holds the app packages' sites: the app keeps one registry.
const appRegistry = "internal/cli/" + registryName

// ownsKey reports whether the registry at reg (from the module root) may
// hold key: one of its own package's functions, or an app package's
// (appPkgs) in appRegistry.
func ownsKey(reg, key string) bool {
	file, _, _ := strings.Cut(key, ":")
	dir := path.Dir(file)
	return dir == path.Dir(reg) || reg == appRegistry && slices.ContainsFunc(appPkgs, func(p string) bool { return dir == "internal/"+p })
}

// registryKeys is the keys of the protocolSites map literal in path.
func registryKeys(t *testing.T, path string) []string {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the registry: %v", err)
	}
	f, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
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
		keys = append(keys, k)
	}
	return keys
}

// Registry keys come from every protocol_sites_test.go under the scan roots.
// A key must be in its own package's registry (internal/cli's may also hold
// any app package's) and in only one.
func TestGuardReadsEveryRegistry(t *testing.T) {
	root := t.TempDir()
	reg := func(dir string, keys ...string) {
		s := "package x\n\nvar protocolSites = map[string]struct{ Neutral string }{\n"
		for _, k := range keys {
			s += "\t" + strconv.Quote(k) + ": {Neutral: \"n\"},\n"
		}
		writeFile(t, filepath.Join(root, filepath.FromSlash(dir), registryName), s+"}\n")
	}
	reg("internal/a", "internal/a/a.go:A")
	reg("internal/b", "internal/b/b.go:B")
	reg("other", "other/f.go:F") // outside the scan roots: never read
	reg("internal/cli", "internal/cli/c.go:C", "internal/config/c.go:API.C", "internal/tui/t.go:T")
	got, problems := registeredSites(t, root)
	want := []string{"internal/a/a.go:A", "internal/b/b.go:B", "internal/cli/c.go:C", "internal/config/c.go:API.C", "internal/tui/t.go:T"}
	if !slices.Equal(slices.Sorted(maps.Keys(got)), want) || len(problems) != 0 {
		t.Errorf("registeredSites = %v (problems %q), want keys %q", got, problems, want)
	}
	if got["internal/b/b.go:B"] != "internal/b/protocol_sites_test.go" || got["internal/tui/t.go:T"] != "internal/cli/protocol_sites_test.go" {
		t.Errorf("registries = %v", got)
	}

	reg("internal/d", "internal/a/a.go:A")
	_, problems = registeredSites(t, root)
	if want := []string{
		"internal/a/a.go:A is in internal/d/protocol_sites_test.go: move it to its own package's protocol_sites_test.go",
		"internal/a/a.go:A is in both internal/a/protocol_sites_test.go and internal/d/protocol_sites_test.go",
	}; !slices.Equal(problems, want) {
		t.Errorf("problems = %q, want %q", problems, want)
	}
}

// The app's one registry may hold any app package's key (appPkgs), never a
// library key: that belongs in its own package's registry.
func TestAppRegistryHoldsOnlyAppKeys(t *testing.T) {
	for key, ok := range map[string]bool{
		"internal/cli/c.go:C":        true,
		"internal/store/s.go:S":      true,
		"internal/oauthstore/o.go:O": true,
		"core/internal/lint/l.go:L":  false,
		"core/f.go:F":                false,
		"internal/archtest/a.go:A":   false,
	} {
		if got := ownsKey(appRegistry, key); got != ok {
			t.Errorf("ownsKey(%s, %q) = %v, want %v", appRegistry, key, got, ok)
		}
	}
}
