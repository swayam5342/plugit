package isolate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/protocol/graphql"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/openapi"
	"github.com/swayam5342/plugit/core/model"
)

// The test binary doubles as the child process: the hook comes first, as in
// any host's main, then PLUGIT_TEST_CHILD selects what it does.
func TestMain(m *testing.M) {
	if IsParseChild() {
		os.Exit(RunParseChild())
	}
	switch os.Getenv("PLUGIT_TEST_CHILD") {
	case "":
		os.Exit(m.Run())
	case "parse":
		os.Exit(ChildMain(os.Stdin, os.Stdout))
	case "echo":
		// The real child framing, with a dispatch that returns the source
		// as the snapshot and too many, unclean hints.
		os.Exit(childMain(os.Stdin, os.Stdout, func(data []byte, _ ingest.Request) (ingest.Result, error) {
			advice := make([]string, 25)
			for i := range advice {
				advice[i] = "hint " + string(rune(27)) + "[31m<b>" + itoa(i) + "</b>"
			}
			return ingest.Result{Manifest: &model.Manifest{Protocol: model.REST}, Snapshot: data, Advice: advice}, nil
		}))
	case "hang":
		time.Sleep(time.Hour)
	case "garbage":
		_, _ = os.Stdout.WriteString("this is not JSON")
		os.Exit(0)
	case "flood":
		chunk := bytes.Repeat([]byte("x"), 1<<20)
		for range 64 {
			if _, err := os.Stdout.Write(chunk); err != nil {
				os.Exit(1)
			}
		}
		os.Exit(0)
	case "crash":
		// A real child has written the response's opening bytes before it
		// parses, so a crash mid-parse is a crash, not a missing hook.
		_, _ = os.Stdout.WriteString(childMark)
		done := make(chan struct{})
		go func() { panic("boom from a library goroutine") }()
		<-done
	case "nohook-usage":
		// A host that skipped the hook and treats ChildArg as an unknown
		// command: usage on stdout, an error on stderr.
		_, _ = fmt.Fprintln(os.Stdout, "Usage: host [command]")
		_, _ = fmt.Fprintf(os.Stderr, "unknown command %q\n", ChildArg)
		os.Exit(1)
	case "nohook-silent":
		os.Exit(0)
	case "nohook-parse":
		// A host that skipped the hook and runs its normal program, which
		// parses a spec itself. The recursion guard must stop it.
		_, err := Parse(context.Background(), []byte(spec), ingest.Request{})
		_, _ = fmt.Fprintln(os.Stderr, "host:", err)
		_, _ = fmt.Fprintln(os.Stdout, "host output")
		os.Exit(0)
	case "dumpenv":
		b, _ := json.Marshal(response{Err: strings.Join(os.Environ(), "\n")})
		_, _ = os.Stdout.Write(b)
		os.Exit(0)
	}
	os.Exit(3)
}

func runner(mode string) *Runner {
	return &Runner{
		Exe:  os.Args[0],
		Args: []string{"-test.run=^$"},
		Env:  []string{"PLUGIT_TEST_CHILD=" + mode},
	}
}

const spec = `
openapi: 3.0.3
info: {title: Pets, version: '1'}
paths:
  /pets/{id}:
    get:
      operationId: getPet
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}}
      responses: {'200': {description: ok}}
    put:
      requestBody:
        content:
          application/json:
            schema: {type: object, properties: {name: {type: string}}}
      responses: {'200': {description: ok}}
`

func TestParseMatchesInProcess(t *testing.T) {
	opts := ingest.Options{Prefix: "pets", MaxDescription: 100}
	want, err := openapi.Parse([]byte(spec), openapi.Options{Prefix: opts.Prefix, MaxDescription: opts.MaxDescription})
	if err != nil {
		t.Fatal(err)
	}
	gotRes, err := runner("parse").Parse(t.Context(), []byte(spec), ingest.Request{Options: opts})
	got := gotRes.Manifest
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	wb, _ := json.Marshal(want)
	gb, _ := json.Marshal(got)
	if !bytes.Equal(wb, gb) {
		t.Errorf("child result differs from in-process parse:\n got %s\nwant %s", gb, wb)
	}
	if got.Tools[0].Safety != model.ReadOnly && got.Tools[1].Safety != model.ReadOnly {
		t.Error("enums did not survive the round trip")
	}
}

func TestParseKeepsSentinelErrors(t *testing.T) {
	var chain strings.Builder
	chain.WriteString("openapi: 3.0.3\ninfo: {title: T, version: '1'}\npaths:\n  /x:\n    get:\n      parameters:\n        - {name: a, in: query, schema: {$ref: '#/components/schemas/S0'}}\n      responses: {'200': {description: ok}}\ncomponents:\n  schemas:\n")
	for i := range 40 {
		chain.WriteString("    S" + itoa(i) + ": {$ref: '#/components/schemas/S" + itoa(i+1) + "'}\n")
	}
	chain.WriteString("    S40: {type: string}\n")

	for name, tc := range map[string]struct {
		src  string
		want error
	}{
		"deep ref":    {chain.String(), openapi.ErrRefTooDeep},
		"unsupported": {"openapi: 4.0.0\ninfo: {title: t, version: '1'}\npaths: {}\n", openapi.ErrUnsupportedSpec},
		// No format claims an AsyncAPI document.
		"unsupported format": {"asyncapi: 2.6.0\ninfo: {title: t, version: '1'}\nchannels: {}\n", ingest.ErrUnsupportedFormat},
		// Valid SDL syntax, so graphql-sdl claims it, but there is no Query root.
		"graphql unsupported": {"type User {\n  id: ID!\n}\n", graphql.ErrUnsupportedSpec},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := runner("parse").Parse(t.Context(), []byte(tc.src), ingest.Request{})
			if !errors.Is(err, tc.want) {
				t.Errorf("err = %v, want %v", err, tc.want)
			}
		})
	}
}

const libopenapiCrasher = `openapi: 3.0.3
info: {title: t, version: "1"}
paths:
  /e:
    post:
      requestBody:
        content:
          n:
          a: {$ref: x}
      responses: {}
`

func TestParseKnownLibopenapiCrasherIsRejected(t *testing.T) {
	_, err := runner("parse").Parse(t.Context(), []byte(libopenapiCrasher), ingest.Request{})
	if !errors.Is(err, openapi.ErrInvalidSpec) {
		t.Fatalf("err = %v, want openapi.ErrInvalidSpec", err)
	}
}

// External $refs in map-entry positions make libopenapi v0.42.5 panic on its
// own goroutines when SkipExternalRefResolution is on (pb33f/libopenapi#705).
// openapi.Parse must turn every one of them into an ordinary result or error,
// even in-process. Running through the child here means a regression shows up
// as ErrParserCrashed instead of killing the test binary.
func TestParseExternalRefMapEntriesNeverCrash(t *testing.T) {
	const h = "openapi: 3.0.3\ninfo: {title: t, version: '1'}\n"
	const ext = "{$ref: 'other.yaml#/x'}"
	cases := map[string]string{
		"request body content":  h + "paths:\n  /x:\n    post:\n      requestBody:\n        content:\n          application/json: " + ext + "\n      responses: {}\n",
		"response content":      h + "paths:\n  /x:\n    get:\n      responses:\n        '200':\n          description: ok\n          content:\n            application/json: " + ext + "\n",
		"response headers":      h + "paths:\n  /x:\n    get:\n      responses:\n        '200':\n          description: ok\n          headers:\n            X-A: " + ext + "\n",
		"response links":        h + "paths:\n  /x:\n    get:\n      responses:\n        '200':\n          description: ok\n          links:\n            l: " + ext + "\n",
		"responses entry":       h + "paths:\n  /x:\n    get:\n      responses:\n        '200': " + ext + "\n",
		"parameter content":     h + "paths:\n  /x:\n    get:\n      parameters:\n        - name: a\n          in: query\n          content:\n            application/json: " + ext + "\n      responses: {}\n",
		"parameter examples":    h + "paths:\n  /x:\n    get:\n      parameters:\n        - name: a\n          in: query\n          schema: {type: string}\n          examples:\n            e: " + ext + "\n      responses: {}\n",
		"parameter list item":   h + "paths:\n  /x:\n    get:\n      parameters:\n        - " + ext + "\n      responses: {}\n",
		"media type examples":   h + "paths:\n  /x:\n    post:\n      requestBody:\n        content:\n          application/json:\n            examples:\n              e: " + ext + "\n      responses: {}\n",
		"media type encoding":   h + "paths:\n  /x:\n    post:\n      requestBody:\n        content:\n          multipart/form-data:\n            encoding:\n              f: " + ext + "\n      responses: {}\n",
		"encoding headers":      h + "paths:\n  /x:\n    post:\n      requestBody:\n        content:\n          multipart/form-data:\n            encoding:\n              f:\n                headers:\n                  X-A: " + ext + "\n      responses: {}\n",
		"operation callbacks":   h + "paths:\n  /x:\n    get:\n      callbacks:\n        cb: " + ext + "\n      responses: {}\n",
		"request body":          h + "paths:\n  /x:\n    post:\n      requestBody: " + ext + "\n      responses: {}\n",
		"path item":             h + "paths:\n  /x: " + ext + "\n",
		"webhooks":              "openapi: 3.1.0\ninfo: {title: t, version: '1'}\npaths: {}\nwebhooks:\n  w: " + ext + "\n",
		"components responses":  h + "paths: {}\ncomponents:\n  responses:\n    R: " + ext + "\n",
		"components parameters": h + "paths: {}\ncomponents:\n  parameters:\n    P: " + ext + "\n",
		"components headers":    h + "paths: {}\ncomponents:\n  headers:\n    H: " + ext + "\n",
		"components examples":   h + "paths: {}\ncomponents:\n  examples:\n    E: " + ext + "\n",
		"components bodies":     h + "paths: {}\ncomponents:\n  requestBodies:\n    B: " + ext + "\n",
		"components links":      h + "paths: {}\ncomponents:\n  links:\n    L: " + ext + "\n",
		"components callbacks":  h + "paths: {}\ncomponents:\n  callbacks:\n    C: " + ext + "\n",
		"components security":   h + "paths: {}\ncomponents:\n  securitySchemes:\n    S: " + ext + "\n",
		"components schemas":    h + "paths: {}\ncomponents:\n  schemas:\n    S: " + ext + "\n",
		"swagger2 responses":    "swagger: '2.0'\ninfo: {title: t, version: '1'}\npaths:\n  /x:\n    get:\n      responses:\n        '200': " + ext + "\n",
		"swagger2 parameter":    "swagger: '2.0'\ninfo: {title: t, version: '1'}\npaths:\n  /x:\n    get:\n      parameters:\n        - " + ext + "\n      responses: {'200': {description: ok}}\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, err := runner("parse").Parse(t.Context(), []byte(src), ingest.Request{})
			if errors.Is(err, ErrParserCrashed) {
				t.Errorf("parser crashed: %v", err)
			}
		})
	}
}

func TestParseChildFailures(t *testing.T) {
	for mode, want := range map[string]error{
		"crash":   ErrParserCrashed,
		"garbage": ErrNoChildHook,
		"flood":   ErrParserCrashed,
	} {
		t.Run(mode, func(t *testing.T) {
			r := runner(mode)
			r.MaxOutput = 1 << 20
			_, err := r.Parse(t.Context(), []byte(spec), ingest.Request{})
			if !errors.Is(err, want) {
				t.Errorf("err = %v, want %v", err, want)
			}
		})
	}
}

func TestParseTimeout(t *testing.T) {
	r := runner("hang")
	r.Timeout = 500 * time.Millisecond
	start := time.Now()
	_, err := r.Parse(t.Context(), []byte(spec), ingest.Request{})
	if !errors.Is(err, ErrParseTimeout) {
		t.Errorf("err = %v, want ErrParseTimeout", err)
	}
	if time.Since(start) > 10*time.Second {
		t.Errorf("timeout took %v", time.Since(start))
	}
}

// A cancelled parse (Ctrl-C) is a context error, not a missing hook or a
// crash: before the child starts, and while it runs without having written
// anything.
func TestParseCancelled(t *testing.T) {
	pre, cancel := context.WithCancel(t.Context())
	cancel()
	mid, cancelMid := context.WithCancel(t.Context())
	defer cancelMid()
	time.AfterFunc(300*time.Millisecond, cancelMid)
	for name, ctx := range map[string]context.Context{"before the start": pre, "while it runs": mid} {
		_, err := runner("hang").Parse(ctx, []byte(spec), ingest.Request{})
		if !errors.Is(err, context.Canceled) || errors.Is(err, ErrNoChildHook) || errors.Is(err, ErrParserCrashed) {
			t.Errorf("%s: err = %v, want context.Canceled", name, err)
		}
	}
}

func TestChildGetsNoParentEnvironment(t *testing.T) {
	t.Setenv("PLUGIT_SECRET_FOR_TEST", "test-token-123")
	t.Setenv("GITHUB_TOKEN", "test-token-456")
	_, err := runner("dumpenv").Parse(t.Context(), []byte(spec), ingest.Request{})
	if err == nil {
		t.Fatal("dumpenv child returns its environment as an error")
	}
	for _, secret := range []string{"test-token-123", "test-token-456", "PLUGIT_SECRET_FOR_TEST", "GITHUB_TOKEN"} {
		if strings.Contains(err.Error(), secret) {
			t.Errorf("child environment contains %q", secret)
		}
	}
}

func TestChildMainProtocolErrors(t *testing.T) {
	var out bytes.Buffer
	if code := ChildMain(strings.NewReader("not json"), &out); code == 0 {
		t.Error("ChildMain must fail on a malformed request")
	}
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func TestParsePassesAllowUnsafePaths(t *testing.T) {
	const src = `
openapi: 3.0.3
info: {title: T, version: '1'}
paths:
  /ok: {get: {responses: {'200': {description: ok}}}}
  /v1/%2e%2e/secret: {get: {responses: {'200': {description: ok}}}}
`
	for on, want := range map[bool]int{false: 1, true: 2} {
		mRes, err := runner("parse").Parse(t.Context(), []byte(src), ingest.Request{Options: ingest.Options{AllowUnsafePaths: on}})
		m := mRes.Manifest
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if len(m.Tools) != want {
			t.Errorf("AllowUnsafePaths=%v: %d tools, want %d", on, len(m.Tools), want)
		}
	}
}

func TestRequestCarriesGraphQLCaps(t *testing.T) {
	in := ingest.Request{Format: graphql.FormatSDL, Options: ingest.Options{Prefix: "p", MaxDescription: 7, AllowUnsafePaths: true,
		SelectionDepth: 4, MaxFields: 99, Endpoint: "https://api.example.test/graphql",
		ResponseFields: map[string]map[string][]string{"default": {"query user": {"id", "org.name"}}}}}
	head, err := requestHead(in, 1)
	if err != nil {
		t.Fatal(err)
	}
	data, req, err := readRequest(io.MultiReader(bytes.NewReader(head), strings.NewReader("x")))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "x" || !reflect.DeepEqual(req, in) {
		t.Errorf("request after round trip = %+v, want %+v", req, in)
	}
}

// The source crosses to the child as raw bytes after a JSON head line (no
// base64), and the snapshot and advice come back.
func TestChildFramingRaw(t *testing.T) {
	data := make([]byte, 3<<20)
	for i := range data {
		data[i] = byte(i * 7) // every byte value, newlines and NULs included
	}
	res, err := runner("echo").Parse(t.Context(), data, ingest.Request{Options: ingest.Options{HARParams: []string{"/users/{}"}}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(res.Snapshot, data) {
		t.Errorf("snapshot differs from the source: %d bytes, want %d", len(res.Snapshot), len(data))
	}
	if len(res.Advice) != maxAdvice || res.Advice[0] != "hint [31m0" {
		t.Errorf("advice = %d lines, first %q: want %d cleaned lines", len(res.Advice), res.Advice[0], maxAdvice)
	}
}

// A size over the cap is refused from the head alone: the body is never read.
func TestChildRejectsOverCap(t *testing.T) {
	for _, size := range []int64{maxRequest + 1, -1} {
		head := fmt.Sprintf("{\"request\":{},\"size\":%d}\n", size)
		var out bytes.Buffer
		code := ChildMain(io.MultiReader(strings.NewReader(head), poison{t}), &out)
		if code == 0 || !strings.Contains(out.String(), "request too large") {
			t.Errorf("size %d: code %d, output %q; want a refusal", size, code, out.String())
		}
	}
}

type poison struct{ t *testing.T }

func (p poison) Read([]byte) (int, error) {
	p.t.Error("the child read the body of an over-cap request")
	return 0, io.EOF
}

// An SDL source parsed through the real child comes back as a GraphQL
// manifest, built with the caller's selection caps.
func TestParseGraphQLSDLThroughChild(t *testing.T) {
	data, err := os.ReadFile("../../../testdata/formats/graphql-sdl/user.graphql")
	if err != nil {
		t.Fatal(err)
	}
	opts := ingest.Options{Prefix: "gh", SelectionDepth: 1, MaxFields: 2}
	gotRes, err := runner("parse").Parse(t.Context(), data, ingest.Request{Options: opts})
	got := gotRes.Manifest
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got.Protocol != model.GraphQL || got.Format != graphql.FormatSDL {
		t.Fatalf("got %q/%q, want %q/%q", got.Protocol, got.Format, model.GraphQL, graphql.FormatSDL)
	}
	if len(got.Tools) == 0 {
		t.Fatal("no tools built")
	}

	s, err := graphql.LoadSchema(data, graphql.FormatSDL)
	if err != nil {
		t.Fatal(err)
	}
	want, err := graphql.Build(s, graphql.FormatSDL, opts)
	if err != nil {
		t.Fatal(err)
	}
	wb, _ := json.Marshal(want)
	gb, _ := json.Marshal(got)
	if !bytes.Equal(wb, gb) {
		t.Errorf("child result differs from in-process build:\n got %s\nwant %s", gb, wb)
	}

	// The caps must have reached Build: MaxFields 2 truncates a selection
	// that the default caps leave whole.
	truncated := func(m *model.Manifest) bool {
		for _, tool := range m.Tools {
			for _, is := range tool.Issues {
				if is.Kind == model.IssueSelectionTruncated {
					return true
				}
			}
		}
		return false
	}
	if !truncated(got) {
		t.Error("MaxFields 2 truncated no selection: the caps did not reach Build")
	}
	defRes, err := runner("parse").Parse(t.Context(), data, ingest.Request{})
	def := defRes.Manifest
	if err != nil {
		t.Fatalf("Parse with default caps: %v", err)
	}
	if truncated(def) {
		t.Error("default caps truncated a selection; this fixture can't tell the caps apart")
	}

	// SelectionDepth on its own must reach Build too: the child's result
	// with only the depth cap matches the in-process build with it and
	// differs from the default-caps result.
	depthOnly := ingest.Options{SelectionDepth: 1}
	dgotRes, err := runner("parse").Parse(t.Context(), data, ingest.Request{Options: depthOnly})
	dgot := dgotRes.Manifest
	if err != nil {
		t.Fatalf("Parse with SelectionDepth 1: %v", err)
	}
	dwant, err := graphql.Build(s, graphql.FormatSDL, depthOnly)
	if err != nil {
		t.Fatal(err)
	}
	if mustJSON(t, dgot) != mustJSON(t, dwant) {
		t.Errorf("SelectionDepth 1: child result differs from in-process build")
	}
	if mustJSON(t, dgot) == mustJSON(t, def) {
		t.Error("SelectionDepth 1 built the same manifest as the default depth: the cap did not reach Build")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}

const userSDL = `type User { id: ID! name: String }
type Query { user(id: ID!): User }
`

// The forced format and the GraphQL response_fields travel to the child:
// a forced format skips detection, and each toolset's response_fields come
// back compiled into Manifest.GraphQL.OverrideDocs (SPEC P7, T2: compiled in
// the child, never in the parent).
func TestParseCarriesFormatAndResponseFields(t *testing.T) {
	opts := ingest.Options{ResponseFields: map[string]map[string][]string{"default": {"query user": {"id"}}}}
	mRes, err := runner("parse").Parse(t.Context(), []byte(userSDL), ingest.Request{Format: graphql.FormatSDL, Options: opts})
	m := mRes.Manifest
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if m.Format != graphql.FormatSDL || m.GraphQL == nil {
		t.Fatalf("format = %q, graphql = %v", m.Format, m.GraphQL)
	}
	if got := m.GraphQL.OverrideDocs["default"]["query user"]; got != "query PlugIt_user($id: ID!) { user(id: $id) { id } }" {
		t.Errorf("override = %q", got)
	}
	// Forcing a format the source isn't fails instead of falling back to detection.
	if _, err := runner("parse").Parse(t.Context(), []byte(userSDL), ingest.Request{Format: graphql.FormatIntrospection}); err == nil {
		t.Error("forcing graphql-introspection on SDL must fail")
	}
}
