package ingest_test

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/formats"
	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/model"
)

const openapiDoc = `{"openapi":"3.0.0","info":{"title":"t","version":"1"},
"servers":[{"url":"https://api.example.test"}],
"paths":{"/pets":{"get":{"operationId":"listPets","responses":{"200":{"description":"ok"}}}}}}`

const postmanDoc = `{"info":{"name":"c","schema":"https://schema.getpostman.com/json/collection/v2.1.0/collection.json"},
"item":[{"name":"list","request":{"method":"GET","url":{"raw":"https://api.example.test/pets","host":["api","example","test"],"path":["pets"]}}}]}`

func TestDispatchDetectsOpenAPIAndPostman(t *testing.T) {
	for _, tc := range []struct {
		name, data, format string
	}{
		{"openapi", openapiDoc, "openapi"},
		{"postman", postmanDoc, "postman"},
	} {
		res, err := ingest.Dispatch(formats.Ordered(), []byte(tc.data), ingest.Request{})
		m := res.Manifest
		if err != nil {
			t.Fatalf("%s: Dispatch: %v", tc.name, err)
		}
		if m.Protocol != model.REST {
			t.Errorf("%s: Protocol = %q, want rest", tc.name, m.Protocol)
		}
		if m.Format != tc.format {
			t.Errorf("%s: Format = %q, want %q", tc.name, m.Format, tc.format)
		}
	}
}

func TestDispatchTakesFormatsAndNeutralOptions(t *testing.T) {
	res, err := ingest.Dispatch(formats.Ordered(), []byte(openapiDoc), ingest.Request{Options: ingest.Options{Prefix: "pets"}})
	m := res.Manifest
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if len(m.Tools) != 1 {
		t.Fatalf("got %d tools, want 1", len(m.Tools))
	}
	if got := m.Tools[0].Name; got != "pets_listPets" {
		t.Errorf("tool name = %q, want the prefixed listPets tool", got)
	}
}

func TestForceFormatSkipsDetection(t *testing.T) {
	// Force postman on a doc postman would not detect: it must be tried and fail,
	// not silently fall back to openapi.
	if _, err := ingest.Dispatch(formats.Ordered(), []byte(openapiDoc), ingest.Request{Format: "postman"}); err == nil {
		t.Error("forcing postman on an OpenAPI doc should error, not fall back")
	}
	if _, err := ingest.Dispatch(formats.Ordered(), []byte(postmanDoc), ingest.Request{Format: "nosuchformat"}); err == nil {
		t.Error("an unknown --format should error")
	}
}

type echoFormat struct{}

func (echoFormat) Name() string             { return "echo" }
func (echoFormat) Protocol() model.Protocol { return model.Protocol("echo") }
func (echoFormat) Detect(d []byte) bool     { return len(d) > 0 && d[0] == '!' }
func (echoFormat) Parse(_ []byte, _ ingest.Options) (*model.Manifest, error) {
	return &model.Manifest{Protocol: "echo", Format: "echo"}, nil
}

func TestSecondFormat(t *testing.T) {
	fs := append([]ingest.Format{echoFormat{}}, formats.Ordered()...)
	res, err := ingest.Dispatch(fs, []byte("!x"), ingest.Request{})
	m := res.Manifest
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if m.Protocol != "echo" || m.Format != "echo" {
		t.Errorf("routed to %q/%q, want echo/echo", m.Protocol, m.Format)
	}
}

// misnamed is a format whose Parse records some other format name.
type misnamed struct{}

func (misnamed) Name() string             { return "misnamed" }
func (misnamed) Protocol() model.Protocol { return model.REST }
func (misnamed) Detect(d []byte) bool     { return len(d) > 0 && d[0] == '?' }
func (misnamed) Parse(_ []byte, _ ingest.Options) (*model.Manifest, error) {
	return &model.Manifest{Protocol: model.REST, Format: "something-else"}, nil
}

const swaggerDoc = `{"swagger":"2.0","info":{"title":"t","version":"1"},"host":"api.example.test","schemes":["https"],
"paths":{"/pets":{"get":{"operationId":"listPets","responses":{"200":{"description":"ok"}}}}}}`

// Manifest.Format is the name of the ingest format that produced it (SPEC
// 3.4), detected or forced, whatever the format's parser wrote: a Swagger
// 2.0 document is format "openapi" (its version is in SpecVersion), since
// that is the name --format, source.format and a forced re-parse use.
func TestDispatchStampsFormatName(t *testing.T) {
	fs := append([]ingest.Format{misnamed{}}, formats.Ordered()...)
	for _, force := range []string{"", "misnamed"} {
		res, err := ingest.Dispatch(fs, []byte("?x"), ingest.Request{Format: force})
		m := res.Manifest
		if err != nil {
			t.Fatal(err)
		}
		if m.Format != "misnamed" {
			t.Errorf("force %q: Format = %q, want misnamed", force, m.Format)
		}
	}
	for _, force := range []string{"", "openapi"} {
		res, err := ingest.Dispatch(formats.Ordered(), []byte(swaggerDoc), ingest.Request{Format: force})
		m := res.Manifest
		if err != nil {
			t.Fatalf("force %q: %v", force, err)
		}
		if m.Format != "openapi" || m.SpecVersion != "2.0" {
			t.Errorf("force %q: Swagger 2.0 Format/SpecVersion = %q/%q, want openapi/2.0", force, m.Format, m.SpecVersion)
		}
	}
}

// The sentinel and its wrap must not repeat themselves: an unknown --format
// reads `unsupported spec format: unknown format "x"`, not "...unknown
// source format: unknown format "x"".
func TestDispatchErrorWording(t *testing.T) {
	for _, tc := range []struct {
		name, data, force, want string
	}{
		{"unknown forced format", postmanDoc, "nosuchformat", `unsupported spec format: unknown format "nosuchformat"`},
		{"nothing detected", "!x", "", "unsupported spec format: no format recognized the source"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ingest.Dispatch(formats.Ordered(), []byte(tc.data), ingest.Request{Format: tc.force})
			if !errors.Is(err, ingest.ErrUnsupportedFormat) {
				t.Fatalf("err = %v, want ErrUnsupportedFormat", err)
			}
			if err.Error() != tc.want {
				t.Errorf("err = %q, want %q", err, tc.want)
			}
		})
	}
}

// An input that starts like JSON but doesn't decode (a syntax error before
// the openapi key hides it from detection, and a YAML flow-mapping root is
// not detected at all) says it is not valid JSON and how to skip detection.
// The JSON error text comes from encoding/json, so only its type is checked.
func TestDispatchNotValidJSON(t *testing.T) {
	for name, data := range map[string]string{
		"syntax error before the key": "\xef\xbb\xbf {\"info\":{,\"openapi\":\"3.0.0\"}",
		"yaml flow mapping":           "{openapi: 3.0.0, info: {title: t, version: '1'}, paths: {}}\n",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := ingest.Dispatch(formats.Ordered(), []byte(data), ingest.Request{})
			if !errors.Is(err, ingest.ErrUnsupportedFormat) {
				t.Fatalf("err = %v, want ErrUnsupportedFormat", err)
			}
			var syn *json.SyntaxError
			msg := err.Error()
			if !errors.As(err, &syn) ||
				!strings.HasPrefix(msg, "unsupported spec format: no format recognized the source (it starts like JSON but is not valid JSON: ") ||
				!strings.HasSuffix(msg, "; set source.format in plugit.yaml, or pass --format NAME to plugit add or run)") {
				t.Errorf("err = %q, want the not-valid-JSON explanation, a *json.SyntaxError and the source.format / --format hint", msg)
			}
		})
	}
}

func TestTrimBOM(t *testing.T) {
	for in, want := range map[string]string{
		"\xef\xbb\xbf{}":            "{}",
		"{}":                        "{}",
		"\xef\xbb\xbf\xef\xbb\xbfx": "\xef\xbb\xbfx",
		"":                          "",
	} {
		if got := string(ingest.TrimBOM([]byte(in))); got != want {
			t.Errorf("TrimBOM(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestNoUtilsPackage keeps core/internal/utils folded away: its helpers live
// with their owners (schema.MustJSON, naming.HasControl, ingest.TrimBOM).
// (archtest's TestAppImportsOnlyCore refuses an internal/utils in the app.)
func TestNoUtilsPackage(t *testing.T) {
	if _, err := os.Stat(filepath.Join("..", "utils")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("core/internal/utils exists (stat err %v): fold new helpers into the package that owns them", err)
	}
}

// scrubber is a fake format with the Scrubber capability: Scrub keeps only
// the "shape" and gives one hint; Parse records what it was handed.
type scrubber struct {
	seen  *[]byte
	empty bool
}

func (scrubber) Name() string             { return "scrubber" }
func (scrubber) Protocol() model.Protocol { return model.REST }
func (scrubber) Detect(d []byte) bool     { return strings.HasPrefix(string(d), "RAW ") }
func (s scrubber) Scrub(_ []byte, _ ingest.Options) ([]byte, []string, error) {
	if s.empty {
		return nil, nil, nil
	}
	return []byte("SHAPES"), []string{"add a fixed header"}, nil
}
func (s scrubber) Parse(data []byte, _ ingest.Options) (*model.Manifest, error) {
	*s.seen = append([]byte(nil), data...)
	return &model.Manifest{Protocol: model.REST}, nil
}

// A Scrubber's output is what Parse sees and what is saved as the snapshot;
// the raw input (with its values) is neither.
func TestDispatchScrubberSnapshot(t *testing.T) {
	var seen []byte
	fs := append([]ingest.Format{scrubber{seen: &seen}}, formats.Ordered()...)
	raw := []byte("RAW token=test-token-123")
	res, err := ingest.Dispatch(fs, raw, ingest.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if string(seen) != "SHAPES" || string(res.Snapshot) != "SHAPES" || string(res.SnapshotFor(raw)) != "SHAPES" {
		t.Errorf("Parse saw %q, Snapshot = %q, SnapshotFor = %q; want the scrubbed bytes", seen, res.Snapshot, res.SnapshotFor(raw))
	}
	if len(res.Advice) != 1 || res.Advice[0] != "add a fixed header" {
		t.Errorf("Advice = %q", res.Advice)
	}
	if res.Manifest == nil || res.Manifest.Format != "scrubber" {
		t.Errorf("Manifest = %+v", res.Manifest)
	}

	// A scrub to nothing fails closed: a nil snapshot would save the raw input.
	empty := []ingest.Format{scrubber{seen: &seen, empty: true}}
	if _, err := ingest.Dispatch(empty, raw, ingest.Request{}); err == nil {
		t.Error("an empty scrub must fail, not fall back to the raw input")
	}
}

func TestDispatchNoScrubberNilSnapshot(t *testing.T) {
	in := []byte(postmanDoc)
	res, err := ingest.Dispatch(formats.Ordered(), in, ingest.Request{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Snapshot != nil || res.Advice != nil {
		t.Errorf("postman: Snapshot = %q, Advice = %q, want nil", res.Snapshot, res.Advice)
	}
	if got := res.SnapshotFor(in); string(got) != string(in) {
		t.Errorf("SnapshotFor = %q, want the input", got)
	}
}

func TestJSONHasRootKey(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		keys       []string
		want       bool
	}{
		{"root key", `{"a":1,"log":{}}`, []string{"log"}, true},
		{"one of several", `{"swagger":"2.0"}`, []string{"openapi", "swagger"}, true},
		{"BOM and blanks", "\xef\xbb\xbf \n{\"log\":{}}", []string{"log"}, true},
		{"array root", `[1]`, []string{"log"}, false},
		{"truncated", `{"x":`, []string{"log"}, false},
		{"key before a truncated value", `{"log":`, []string{"log"}, true},
		{"nested one level", `{"a":{"log":{}}}`, []string{"log"}, false},
		{"syntax error first", `{"a":tru,"log":{}}`, []string{"log"}, false},
		{"empty", ``, []string{"log"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := ingest.JSONHasRootKey([]byte(tc.data), tc.keys...); got != tc.want {
				t.Errorf("JSONHasRootKey(%q, %q) = %v, want %v", tc.data, tc.keys, got, tc.want)
			}
		})
	}
}
