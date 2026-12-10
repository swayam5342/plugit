package config

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/internal/model"
)

func testManifest() *model.Manifest {
	return &model.Manifest{
		Title:       "Pets",
		Version:     "1",
		SpecVersion: "3.0.3",
		Endpoints:   []string{"https://pets.example.test"},
		Tools: []model.Tool{{
			Key: "GET /pets/{id}", ID: "abcd1234", Name: "getPet", Description: "Get a pet",
			HTTP: &model.HTTPOp{Method: "GET", Path: "/pets/{id}"}, Safety: model.ReadOnly,
			Params: []model.Param{{Name: "id", Bind: model.Binding{Upstream: "id", In: model.InPath}, Required: true, Schema: []byte(`{"type":"string"}`)}},
		}},
		Warnings: []string{"1 TRACE operation skipped"},
	}
}

func TestManifestCacheRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manifest.json")
	key := CacheKey{SpecSHA256: strings.Repeat("a", 64), Parser: "v1.2.3", RequestSHA256: strings.Repeat("c", 64)}
	want := testManifest()
	if err := WriteManifest(path, key, want); err != nil {
		t.Fatal(err)
	}
	assertOwnerOnlyFile(t, path)
	got, err := ReadManifest(path, key)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("round trip:\n got %+v\nwant %+v", got, want)
	}
}

// Anything that would make the cache disagree with a fresh parse is a miss:
// a different spec, a different parse request (prefix, format, …), or a
// different plugit build (the parser may have changed).
func TestManifestCacheMisses(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "manifest.json")
	key := CacheKey{SpecSHA256: strings.Repeat("a", 64), Parser: "v1.2.3", RequestSHA256: strings.Repeat("c", 64)}
	if err := WriteManifest(path, key, testManifest()); err != nil {
		t.Fatal(err)
	}
	for name, k := range map[string]CacheKey{
		"spec changed":    {SpecSHA256: strings.Repeat("b", 64), Parser: "v1.2.3", RequestSHA256: key.RequestSHA256},
		"request changed": {SpecSHA256: key.SpecSHA256, Parser: "v1.2.3", RequestSHA256: strings.Repeat("d", 64)},
		"plugit changed":  {SpecSHA256: key.SpecSHA256, Parser: "v1.2.4", RequestSHA256: key.RequestSHA256},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ReadManifest(path, k); !errors.Is(err, ErrCacheMiss) {
				t.Errorf("err = %v, want ErrCacheMiss", err)
			}
		})
	}

	broken := map[string]string{
		"corrupt":         "{not json",
		"old format":      `{"format":0,"key":{},"manifest":{"tools":[]}}`,
		"no manifest":     `{"format":1,"key":{"spec_sha256":"` + key.SpecSHA256 + `","parser":"v1.2.3","request_sha256":"` + key.RequestSHA256 + `"}}`,
		"unknown enum":    `{"format":1,"key":{"spec_sha256":"` + key.SpecSHA256 + `","parser":"v1.2.3","request_sha256":"` + key.RequestSHA256 + `"},"manifest":{"tools":[{"safety":"harmless"}]}}`,
		"trailing data":   `{"format":1,"key":{},"manifest":{"tools":[]}} {}`,
		"top-level array": `[]`,
	}
	for name, content := range broken {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(dir, name+".json")
			if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadManifest(p, key); !errors.Is(err, ErrCacheMiss) {
				t.Errorf("err = %v, want ErrCacheMiss", err)
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		if _, err := ReadManifest(filepath.Join(dir, "absent.json"), key); !errors.Is(err, ErrCacheMiss) {
			t.Errorf("err = %v, want ErrCacheMiss", err)
		}
	})
}

func TestReadSnapshot(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "spec.snapshot.json")
	data := []byte(`{"openapi":"3.0.3"}`)
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	got, sum, err := ReadSnapshot(p)
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(data)
	if string(got) != string(data) || sum != hex.EncodeToString(want[:]) {
		t.Errorf("got %q %s", got, sum)
	}

	if _, _, err := ReadSnapshot(filepath.Join(dir, "absent")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing snapshot: err = %v", err)
	}
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, make([]byte, MaxSnapshotBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadSnapshot(big); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("oversized snapshot: err = %v", err)
	}
}

// A manifest.json written before Manifest.GraphQL.NormalizedSDL was dropped
// still carries the field: it is ignored like any unknown JSON field, so the
// cache still loads (its other GraphQL data intact) rather than failing.
// (A new build's parser ID differs anyway, so such a cache is normally
// rebuilt as a miss; this guards a cache that matches.)
func TestReadManifestIgnoresLegacyNormalizedSDL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "manifest.json")
	key := CacheKey{SpecSHA256: strings.Repeat("a", 64), Parser: "v1.2.3", RequestSHA256: strings.Repeat("c", 64)}
	legacy := `{"format":1,"key":{"spec_sha256":"` + key.SpecSHA256 + `","parser":"v1.2.3","request_sha256":"` + key.RequestSHA256 + `"},` +
		`"manifest":{"protocol":"graphql","title":"","version":"","specVersion":"","tools":[],` +
		`"graphql":{"normalizedSDL":"type Query { x: Int }","overrideDocs":{"ro":{"query x":"query PlugIt_x { x }"}}}}}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := ReadManifest(path, key)
	if err != nil {
		t.Fatalf("a manifest with the legacy normalizedSDL field must load: %v", err)
	}
	if m.Protocol != model.GraphQL || m.GraphQL == nil || m.GraphQL.OverrideDocs["ro"]["query x"] != "query PlugIt_x { x }" {
		t.Errorf("manifest = %+v, GraphQL = %+v", m, m.GraphQL)
	}
}

func TestManifestPath(t *testing.T) {
	p := NewPaths(filepath.FromSlash("/root"))
	got, err := p.Manifest("pets")
	if err != nil || got != filepath.Join(filepath.FromSlash("/root"), "apis", "pets", "manifest.json") {
		t.Errorf("Manifest = %q, %v", got, err)
	}
	if _, err := p.Manifest("../x"); !errors.Is(err, ErrInvalidAPIName) {
		t.Errorf("err = %v", err)
	}
}

// Every config input the parse reads changes the cache key; settings that
// apply only after parsing (policy, a tool's name or description) don't.
// An absent graphql: section and the explicit defaults give the same key.
func TestCacheKeyEveryConfigInput(t *testing.T) {
	const sum = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	bases := map[string]string{"rest": minimalConfig, "graphql": gqlCacheConfig}
	firstTool := func(c *API, mut func(*ToolOverride)) {
		for name, ts := range c.Toolsets {
			for key, o := range ts.Tools {
				mut(&o)
				ts.Tools[key] = o
			}
			c.Toolsets[name] = ts
		}
	}
	changes := []struct {
		name   string
		protos []string // the protocols whose parse reads it
		mut    func(*API)
	}{
		{"prefix", []string{"rest", "graphql"}, func(c *API) { c.Prefix = "other" }},
		{"network.allow_insecure", []string{"rest", "graphql"}, func(c *API) { c.Network.AllowInsecure = !c.Network.AllowInsecure }},
		{"graphql.selection_depth", []string{"graphql"}, func(c *API) { c.GraphQL = &GraphQLConfig{SelectionDepth: 3} }},
		{"graphql.max_fields", []string{"graphql"}, func(c *API) { c.GraphQL = &GraphQLConfig{MaxFields: 99} }},
		{"toolset response_fields", []string{"graphql"}, func(c *API) { firstTool(c, func(o *ToolOverride) { o.ResponseFields = []string{"id"} }) }},
		{"source.format", []string{"rest", "graphql"}, func(c *API) { c.Source.Format = "postman" }},
		{"endpoint", []string{"rest", "graphql"}, func(c *API) { c.Endpoint = "https://elsewhere.example.test/v2" }},
	}
	same := []struct {
		name string
		mut  func(*API)
	}{
		{"policy.mode", func(c *API) { c.Policy.Mode = "full" }},
		{"toolset name override", func(c *API) { firstTool(c, func(o *ToolOverride) { o.Name = "renamed" }) }},
		{"toolset description override", func(c *API) { firstTool(c, func(o *ToolOverride) { o.Description = "new words" }) }},
		{"explicit graphql defaults", func(c *API) {
			c.GraphQL = &GraphQLConfig{SelectionDepth: DefaultSelectionDepth, MaxFields: DefaultMaxFields}
		}},
	}
	for proto, yaml := range bases {
		parse := func() *API {
			t.Helper()
			c, err := ParseAPI([]byte(yaml))
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
		base := mustCacheKey(t, parse(), sum, "v1")
		for _, tc := range changes {
			if !slices.Contains(tc.protos, proto) {
				continue
			}
			t.Run(proto+"/"+tc.name, func(t *testing.T) {
				c := parse()
				tc.mut(c)
				if mustCacheKey(t, c, sum, "v1") == base {
					t.Errorf("%s did not change the cache key", tc.name)
				}
			})
		}
		for _, tc := range same {
			t.Run(proto+"/"+tc.name+" (no change)", func(t *testing.T) {
				c := parse()
				tc.mut(c)
				if mustCacheKey(t, c, sum, "v1") != base {
					t.Errorf("%s changed the cache key", tc.name)
				}
			})
		}
	}
}

const gqlCacheConfig = `version: 1
name: gh
protocol: graphql
source: {url: https://example.test/schema.graphql}
endpoint: https://api.example.test/graphql
prefix: gh
toolsets:
  default:
    tools:
      "query user": {}
`

// A manifest.json written with the key shape from before the parse request
// (prefix, unsafe_paths, selection fields side by side) is a miss, so it is
// rebuilt once.
func TestCacheKeyOldShapeMisses(t *testing.T) {
	sum := strings.Repeat("a", 64)
	c, err := ParseAPI([]byte(strings.Replace(minimalConfig, "toolsets:", "prefix: pets\nnetwork: {allow_insecure: true}\ntoolsets:", 1)))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "manifest.json")
	old := `{"format":1,"key":{"spec_sha256":"` + sum + `","prefix":"pets","parser":"v1.2.3","unsafe_paths":true},"manifest":{"tools":[]}}`
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadManifest(path, mustCacheKey(t, c, sum, "v1.2.3")); !errors.Is(err, ErrCacheMiss) {
		t.Errorf("old-shape key: err = %v, want ErrCacheMiss", err)
	}
}

func mustCacheKey(t *testing.T, c *API, specSHA256, parser string) CacheKey {
	t.Helper()
	k, err := c.CacheKey(specSHA256, parser)
	if err != nil {
		t.Fatalf("CacheKey: %v", err)
	}
	return k
}
