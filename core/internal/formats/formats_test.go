package formats

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/protocol/graphql"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/har"
	"github.com/swayam5342/plugit/core/model"
)

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	return b
}

func TestOrderedNames(t *testing.T) {
	var got []string
	for _, f := range Ordered() {
		got = append(got, f.Name())
	}
	want := []string{"postman", "har", "openapi", "graphql-introspection", "graphql-sdl"}
	if len(got) != len(want) {
		t.Fatalf("Ordered() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("Ordered() = %v, want %v", got, want)
		}
	}
}

// formatsDir holds one folder of detection fixtures per format, named by
// Format.Name().
const formatsDir = "../../../testdata/formats"

// formatFixtures reads every file in testdata/formats/<name>/.
func formatFixtures(t *testing.T, name string) map[string][]byte {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(formatsDir, name))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("reading fixtures for %s: %v", name, err)
	}
	out := map[string][]byte{}
	for _, e := range entries {
		if e.IsDir() {
			t.Errorf("%s/%s: fixture folders are flat", name, e.Name())
			continue
		}
		out[name+"/"+e.Name()] = readFixture(t, filepath.Join(formatsDir, name, e.Name()))
	}
	return out
}

func TestEveryFormatHasFixtures(t *testing.T) {
	for _, f := range Ordered() {
		if len(formatFixtures(t, f.Name())) == 0 {
			t.Errorf("format %s has no detection fixtures under testdata/formats/%s/", f.Name(), f.Name())
		}
	}
}

func TestFixtureDirsMatchFormats(t *testing.T) {
	names := map[string]bool{}
	for _, f := range Ordered() {
		names[f.Name()] = true
	}
	entries, err := os.ReadDir(formatsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() || !names[e.Name()] {
			t.Errorf("testdata/formats/%s is not a registered format's fixture folder", e.Name())
		}
	}
}

// SPEC P4: every fixture is detected by exactly the format whose folder holds
// it, and no fixture is detected by two formats. The pinned petstore3 spec and
// the hostile fixtures stay where they are, with fixed expectations.
// The small graphql-sdl fixtures put an openapi:/swagger: line at column 0
// (commas are GraphQL whitespace) and must stay SDL; a JSON object with a
// root openapi key and a __schema (openapi-with-schema-key.json) is OpenAPI only.
func TestOrderedPairwiseDetection(t *testing.T) {
	want := map[string]string{}
	fixtures := map[string][]byte{}
	for _, f := range Ordered() {
		for name, data := range formatFixtures(t, f.Name()) {
			fixtures[name], want[name] = data, f.Name()
		}
	}
	extra := map[string]string{
		"../../../testdata/specs/petstore3.json":                         "openapi",
		"../../../testdata/hostile/graphql/poisoned-description.graphql": "graphql-sdl",
	}
	hostile, err := filepath.Glob("../../../testdata/hostile/*.yaml")
	if err != nil || len(hostile) == 0 {
		t.Fatalf("globbing hostile REST fixtures: %v (%d found)", err, len(hostile))
	}
	for _, p := range hostile {
		extra[p] = "openapi"
	}
	for p, format := range extra {
		fixtures[p], want[p] = readFixture(t, p), format
	}

	for name, data := range fixtures {
		var by []string
		for _, f := range Ordered() {
			if f.Detect(data) {
				by = append(by, f.Name())
			}
		}
		if len(by) != 1 || by[0] != want[name] {
			t.Errorf("%s: detected by %v, want exactly [%s]", name, by, want[name])
		}
	}
}

func TestDispatchDetectsGraphQL(t *testing.T) {
	for _, tc := range []struct {
		fixture, format string
	}{
		{"user.graphql", "graphql-sdl"},
		{"user.introspection.json", "graphql-introspection"},
	} {
		t.Run(tc.format, func(t *testing.T) {
			data := readFixture(t, filepath.Join(formatsDir, tc.format, tc.fixture))
			res, err := ingest.Dispatch(Ordered(), data, ingest.Request{})
			m := res.Manifest
			if err != nil {
				t.Fatalf("Dispatch: %v", err)
			}
			if m.Protocol != model.GraphQL {
				t.Errorf("Protocol = %q, want %q", m.Protocol, model.GraphQL)
			}
			if m.Format != tc.format {
				t.Errorf("Format = %q, want %q", m.Format, tc.format)
			}
			if len(m.Tools) == 0 {
				t.Error("no tools built")
			}
		})
	}
}

// TestDispatchDetectsHAR: a raw capture is detected as har, Parse sees the
// scrubbed shapes document, and that document is the snapshot.
func TestDispatchDetectsHAR(t *testing.T) {
	data := readFixture(t, filepath.Join(formatsDir, "har", "multi-origin.har"))
	req := ingest.Request{Options: ingest.Options{Endpoint: "https://api.example.test/v1"}}
	res, err := ingest.Dispatch(Ordered(), data, req)
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if m := res.Manifest; m.Format != "har" || m.Protocol != model.REST || len(m.Tools) == 0 {
		t.Errorf("format %q, protocol %q, %d tools", m.Format, m.Protocol, len(m.Tools))
	}
	if !har.IsShapes(res.Snapshot) || har.Detect(res.Snapshot) {
		t.Errorf("snapshot is not a shapes document: %.80s", res.Snapshot)
	}
	// The snapshot re-parses to the same manifest.
	again, err := ingest.Dispatch(Ordered(), res.Snapshot, req)
	if err != nil || !bytes.Equal(again.Snapshot, res.Snapshot) || len(again.Manifest.Tools) != len(res.Manifest.Tools) {
		t.Errorf("re-parse: err %v, %d tools", err, len(again.Manifest.Tools))
	}
}

func TestForceGraphQLFormat(t *testing.T) {
	sdl := readFixture(t, filepath.Join(formatsDir, "graphql-sdl", "user.graphql"))
	intro := readFixture(t, filepath.Join(formatsDir, "graphql-introspection", "user.introspection.json"))
	openapiDoc := readFixture(t, filepath.Join(formatsDir, "openapi", "openapi.json"))

	for _, tc := range []struct {
		force string
		data  []byte
	}{
		{"graphql-sdl", sdl},
		{"graphql-introspection", intro},
	} {
		t.Run(tc.force, func(t *testing.T) {
			res, err := ingest.Dispatch(Ordered(), tc.data, ingest.Request{Format: tc.force})
			m := res.Manifest
			if err != nil {
				t.Fatalf("forcing %s: %v", tc.force, err)
			}
			if m.Format != tc.force || m.Protocol != model.GraphQL {
				t.Errorf("forcing %s: got %q/%q", tc.force, m.Protocol, m.Format)
			}
		})
	}

	// A forced GraphQL format on the wrong input is tried and fails; it never
	// falls back to the detected format.
	for _, tc := range []struct {
		name, force string
		data        []byte
	}{
		{"sdl on openapi", "graphql-sdl", openapiDoc},
		{"sdl on introspection", "graphql-sdl", intro},
		{"introspection on sdl", "graphql-introspection", sdl},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := ingest.Dispatch(Ordered(), tc.data, ingest.Request{Format: tc.force}); !errors.Is(err, graphql.ErrUnsupportedSpec) {
				t.Errorf("forcing %s on the wrong input: err = %v, want graphql.ErrUnsupportedSpec", tc.force, err)
			}
		})
	}
	t.Run("openapi on sdl", func(t *testing.T) {
		if _, err := ingest.Dispatch(Ordered(), sdl, ingest.Request{Format: "openapi"}); err == nil {
			t.Error("forcing openapi on an SDL document should error")
		}
	})
}

func TestDispatchUnclaimedInput(t *testing.T) {
	for name, data := range map[string]string{
		"random text": "this is not an API description",
		"asyncapi":    "asyncapi: 2.6.0\ninfo: {title: t, version: '1'}\nchannels: {}\n",
		"json object": `{"hello":"world"}`,
		"empty":       "",
	} {
		if _, err := ingest.Dispatch(Ordered(), []byte(data), ingest.Request{}); !errors.Is(err, ingest.ErrUnsupportedFormat) {
			t.Errorf("%s: err = %v, want ingest.ErrUnsupportedFormat", name, err)
		}
	}
}

func TestNamesFor(t *testing.T) {
	for p, want := range map[model.Protocol][]string{
		model.REST:    {"postman", "har", "openapi"},
		model.GraphQL: {"graphql-introspection", "graphql-sdl"},
		model.GRPC:    nil,
	} {
		got := NamesFor(p)
		if len(got) != len(want) {
			t.Errorf("NamesFor(%s) = %v, want %v", p, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("NamesFor(%s) = %v, want %v", p, got, want)
			}
		}
	}
}
