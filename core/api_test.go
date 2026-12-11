package core_test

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
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const (
	module    = "github.com/swayam5342/plugit"
	corePath  = module + "/core"
	modelPath = module + "/core/model"
)

// exportData runs `go list -export -deps` on patterns from the module root:
// import path → compiled export data, for importing packages with go/types.
func exportData(t *testing.T, patterns ...string) map[string]string {
	t.Helper()
	// The test's own toolchain: export data must match this binary's
	// importer. GOROOT is "" under -trimpath; PATH's go is the only choice.
	goBin := "go"
	if r := runtime.GOROOT(); r != "" { //nolint:staticcheck // SA1019: the toolchain that built this test, as internal/archtest does
		goBin = filepath.Join(r, "bin", "go")
	}
	cmd := exec.CommandContext(t.Context(), goBin, append([]string{"list", "-export", "-deps", "-json=ImportPath,Export"}, patterns...)...) // #nosec G204 -- the test's toolchain and fixed patterns
	cmd.Dir = ".."
	raw, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			t.Fatalf("go list: %v: %s", err, ee.Stderr)
		}
		t.Fatalf("go list: %v", err)
	}
	out := map[string]string{}
	for dec := json.NewDecoder(bytes.NewReader(raw)); dec.More(); {
		var p struct{ ImportPath, Export string }
		if err := dec.Decode(&p); err != nil {
			t.Fatal(err)
		}
		out[p.ImportPath] = p.Export
	}
	return out
}

func gcImporter(fset *token.FileSet, exports map[string]string) types.Importer {
	return importer.ForCompiler(fset, "gc", func(path string) (io.ReadCloser, error) {
		if exports[path] == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(exports[path])
	})
}

// facade imports package core (and core/model) from export data.
func facade(t *testing.T) (core, model *types.Package) {
	t.Helper()
	imp := gcImporter(token.NewFileSet(), exportData(t, "./core"))
	core, err := imp.Import(corePath)
	if err != nil {
		t.Fatal(err)
	}
	model, err = imp.Import(modelPath)
	if err != nil {
		t.Fatal(err)
	}
	return core, model
}

// banned reports whether a type from package path may not appear in the
// facade's exported API: plugit's library packages (internal/, and
// core/internal/ after the move) and the MCP SDK.
func banned(path string) bool {
	return strings.HasPrefix(path, module+"/internal/") || strings.HasPrefix(path, corePath+"/internal/") ||
		strings.HasPrefix(path, "github.com/modelcontextprotocol/go-sdk")
}

// leaks lists every exported declaration of pkg whose API (a signature, an
// exported field, an exported method, a var's type, an alias target)
// mentions a banned type. An alias to a banned type is a leak too.
func leaks(pkg *types.Package) []string {
	var out []string
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if !obj.Exported() {
			continue
		}
		report := func(what string, typ types.Type) {
			if bad := bannedIn(typ, map[types.Type]bool{}); bad != "" {
				out = append(out, fmt.Sprintf("%s %s mentions %s", what, name, bad))
			}
		}
		switch o := obj.(type) {
		case *types.TypeName:
			if o.IsAlias() {
				report("alias", o.Type())
				continue
			}
			named, ok := o.Type().(*types.Named)
			if !ok {
				continue
			}
			if st, ok := named.Underlying().(*types.Struct); ok {
				for f := range st.Fields() {
					if f.Exported() {
						report("field "+f.Name()+" of", f.Type())
					}
				}
			} else {
				report("type", named.Underlying())
			}
			for m := range named.Methods() {
				if m.Exported() {
					report("method "+m.Name()+" of", m.Type())
				}
			}
		default:
			report(fmt.Sprintf("%T", obj)[len("*types."):], obj.Type())
		}
	}
	return out
}

// bannedIn returns the first banned type typ mentions, or "".
func bannedIn(typ types.Type, seen map[types.Type]bool) string {
	if seen[typ] {
		return ""
	}
	seen[typ] = true
	switch t := typ.(type) {
	case *types.Alias:
		return bannedIn(types.Unalias(t), seen)
	case *types.Named:
		if p := t.Obj().Pkg(); p != nil && banned(p.Path()) {
			return p.Path() + "." + t.Obj().Name()
		}
		for a := range t.TypeArgs().Types() {
			if bad := bannedIn(a, seen); bad != "" {
				return bad
			}
		}
	case *types.Pointer:
		return bannedIn(t.Elem(), seen)
	case *types.Slice:
		return bannedIn(t.Elem(), seen)
	case *types.Array:
		return bannedIn(t.Elem(), seen)
	case *types.Chan:
		return bannedIn(t.Elem(), seen)
	case *types.Map:
		if bad := bannedIn(t.Key(), seen); bad != "" {
			return bad
		}
		return bannedIn(t.Elem(), seen)
	case *types.Signature:
		for _, tup := range []*types.Tuple{t.Params(), t.Results()} {
			for v := range tup.Variables() {
				if bad := bannedIn(v.Type(), seen); bad != "" {
					return bad
				}
			}
		}
	case *types.Struct:
		for f := range t.Fields() {
			if bad := bannedIn(f.Type(), seen); bad != "" {
				return bad
			}
		}
	case *types.Interface:
		for m := range t.Methods() {
			if bad := bannedIn(m.Type(), seen); bad != "" {
				return bad
			}
		}
	}
	return ""
}

// Facade checklist (a) and (b): only core and core/model types (and the
// standard library's) in the public API; no library or go-sdk type, not
// even behind an alias.
func TestFacadeExportsNoInternalTypes(t *testing.T) {
	core, _ := facade(t)
	for _, l := range leaks(core) {
		t.Error(l)
	}
}

// The checker itself: an alias to a library type and a func returning one
// are both caught.
func TestFacadeLeakCheckerCatchesAliases(t *testing.T) {
	lib := types.NewPackage(module+"/internal/x", "x")
	tn := types.NewTypeName(token.NoPos, lib, "T", nil)
	types.NewNamed(tn, types.NewStruct(nil, nil), nil)
	sdk := types.NewPackage("github.com/modelcontextprotocol/go-sdk/mcp", "mcp")
	st := types.NewTypeName(token.NoPos, sdk, "Server", nil)
	types.NewNamed(st, types.NewStruct(nil, nil), nil)

	fake := types.NewPackage(corePath, "core")
	alias := types.NewTypeName(token.NoPos, fake, "A", nil)
	types.NewAlias(alias, tn.Type())
	fake.Scope().Insert(alias)
	ret := types.NewTuple(types.NewVar(token.NoPos, fake, "", types.NewPointer(st.Type())))
	fake.Scope().Insert(types.NewFunc(token.NoPos, fake, "F", types.NewSignatureType(nil, nil, nil, nil, ret, false)))

	got := leaks(fake)
	if len(got) != 2 || !strings.Contains(got[0], "alias A") || !strings.Contains(got[1], "Func F") {
		t.Errorf("leaks = %q, want the alias A and the func F", got)
	}
}

// mayNotBlock lists the exported functions and methods that never block
// (no I/O, child process, network, lock wait or sleep), so they need no
// context.Context. Every other one takes it first (facade checklist d).
var mayNotBlock = map[string]string{
	"Describe":               "pure",
	"InputSchema":            "pure",
	"EstimateTokens":         "pure",
	"Diff":                   "pure",
	"Lint":                   "pure",
	"Select":                 "pure",
	"CheckMode":              "pure",
	"CheckPolicy":            "pure",
	"CheckRate":              "pure",
	"CheckResponseFields":    "pure",
	"ValidToolName":          "pure",
	"CleanText":              "pure",
	"IsForbiddenHeader":      "pure",
	"FormatNames":            "pure: the built-in format list",
	"LoadOptions.CacheKey":   "pure: hashes the options",
	"EstimateToolTokens":     "pure",
	"FormatTokens":           "pure",
	"ModeLists":              "pure",
	"Prepare":                "pure",
	"ManifestDiff.Empty":     "pure",
	"LoadResult.SnapshotFor": "pure",
	"MaxSpecBytes":           "pure: a rule on the source's name",
	"CheckHARParams":         "pure",
	"ReadHARShapes":          "pure: decodes bytes in memory",
	"IsParseChild":           "reads os.Args",
	"RunParseChild":          "is the whole parse-child process: main calls it and exits with its code",
	"OAuthCredentials":       "only builds a source; tokens are fetched by Credential(ctx) and at call time",
	"Selected.Tools":         "an accessor",
	"Selected.Missing":       "an accessor",
	"Server.Tools":           "an accessor: decodes the tools NewServer encoded",
	"Server.Handler":         "returns the handler; each request carries its own context",
	"Credential.Close":       "only closes idle connections of the token client; nothing waits",
	"Server.Close":           "cancels first, then waits only for the cancelled in-flight handlers to return (bounded by the upstream timeout)",
	"Recorder.Record":        "its contract: Record must not block the call",
	"CheckProtocol":          "pure",
	"Decide":                 "pure",
	"InsecureEndpoint":       "pure",
	"ListenAddr":             "pure: parses the address",
	"Redact":                 "pure",
}

func TestBlockingFuncsTakeContext(t *testing.T) {
	core, _ := facade(t)
	seen := map[string]bool{}
	check := func(name string, sig *types.Signature) {
		seen[name] = true
		if _, ok := mayNotBlock[name]; ok {
			return
		}
		if sig.Params().Len() == 0 || sig.Params().At(0).Type().String() != "context.Context" {
			t.Errorf("%s can block but doesn't take a context.Context first (or list it in mayNotBlock with why it never blocks)", name)
		}
	}
	for _, name := range core.Scope().Names() {
		switch o := core.Scope().Lookup(name).(type) {
		case *types.Func:
			if o.Exported() {
				check(name, o.Signature())
			}
		case *types.TypeName:
			if !o.Exported() || o.IsAlias() {
				continue
			}
			named, ok := o.Type().(*types.Named)
			if !ok {
				continue
			}
			for m := range named.Methods() {
				if m.Exported() {
					check(name+"."+m.Name(), m.Signature())
				}
			}
			if it, ok := named.Underlying().(*types.Interface); ok {
				for m := range it.Methods() {
					check(name+"."+m.Name(), m.Signature())
				}
			}
		}
	}
	for name := range mayNotBlock {
		if !seen[name] {
			t.Errorf("mayNotBlock lists %s, which core doesn't export", name)
		}
	}
}

const surfaceFile = "surface_test.go"

// The whole surface compiles without plugit's library packages:
// surface_test.go uses every exported identifier of core and core/model
// (and every exported method of core's types) and imports no library
// package, so a new export needs an embedder-style use there.
func TestSurfaceCoversEveryExport(t *testing.T) {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, surfaceFile, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	patterns := []string{"./core"}
	for _, is := range f.Imports {
		p, _ := strconv.Unquote(is.Path.Value)
		if banned(p) {
			t.Errorf("%s imports %s: it must compile against core and core/model only", surfaceFile, p)
		}
		patterns = append(patterns, p)
	}
	info := &types.Info{Uses: map[*ast.Ident]types.Object{}}
	conf := types.Config{Importer: gcImporter(fset, exportData(t, patterns...))}
	checked, err := conf.Check("core_test", fset, []*ast.File{f}, info)
	if err != nil {
		t.Fatalf("type-checking %s alone: %v", surfaceFile, err)
	}
	used := map[types.Object]bool{}
	for _, o := range info.Uses {
		if fn, ok := o.(*types.Func); ok {
			o = fn.Origin()
		}
		used[o] = true
	}
	var missing []string
	for _, pkg := range []string{corePath, modelPath} {
		var p *types.Package
		for _, ip := range checked.Imports() {
			if ip.Path() == pkg {
				p = ip
			}
		}
		if p == nil {
			t.Fatalf("%s doesn't import %s", surfaceFile, pkg)
		}
		for _, name := range p.Scope().Names() {
			obj := p.Scope().Lookup(name)
			if !obj.Exported() {
				continue
			}
			if !used[obj] {
				missing = append(missing, p.Name()+"."+name)
			}
			tn, ok := obj.(*types.TypeName)
			if !ok || pkg != corePath || tn.IsAlias() {
				continue
			}
			if named, ok := tn.Type().(*types.Named); ok {
				for m := range named.Methods() {
					if m.Exported() && !used[m] {
						missing = append(missing, p.Name()+"."+name+"."+m.Name())
					}
				}
			}
		}
	}
	slices.Sort(missing)
	for _, m := range missing {
		t.Errorf("%s doesn't use %s: add an embedder-style use", surfaceFile, m)
	}
}
