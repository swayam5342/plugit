package mcpserver

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/swayam5342/plugit/internal/config"
	"github.com/swayam5342/plugit/internal/curate"
	"github.com/swayam5342/plugit/internal/ingest"
	"github.com/swayam5342/plugit/internal/model"
	"github.com/swayam5342/plugit/internal/policy"
	"github.com/swayam5342/plugit/internal/protocol"
	"github.com/swayam5342/plugit/internal/protocol/graphql"
	"github.com/swayam5342/plugit/internal/protocol/rest"
	"github.com/swayam5342/plugit/internal/redact"
	"github.com/swayam5342/plugit/internal/schema"
)

var update = flag.Bool("update", false, "rewrite golden files")

const (
	specsDir         = "../../testdata/specs"
	formatsDir       = "../../testdata/formats"
	toolsListGolden  = "../../testdata/golden/toolslist"
	restEndpoint     = "https://rest.example.test"
	graphqlEndpoint  = "https://graphql.example.test/graphql"
	toolsListRefresh = "go test ./internal/mcpserver -run ToolsListGolden -update"
)

// TestToolsListGolden pins the exact tools array tools/list serves for the
// pinned specs: full JSON for Petstore and the GraphQL fixture, and a
// SHA-256 plus tool count for GitHub and Stripe. The go-sdk result envelope
// is not pinned, so an SDK bump alone cannot break these goldens. Every
// tool is selected in full mode with no prefix, so nothing is hidden by
// policy.
func TestToolsListGolden(t *testing.T) {
	for _, tc := range []struct {
		name, golden string
		load         func(t *testing.T) *model.Manifest
	}{
		{"petstore3", "petstore3.json", restSpec("petstore3.json")},
		{"graphql-user", "graphql-user.json", graphqlSpec("graphql-sdl/user.graphql")},
		{"github", "github.sha256", restSpec("github.json.gz")},
		{"stripe", "stripe.sha256", restSpec("stripe.json.gz")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := tc.load(t)
			got := toolsListPayload(t, m, selectAll(m))
			if strings.HasSuffix(tc.golden, ".sha256") {
				checkHashGolden(t, tc.golden, got)
				return
			}
			checkJSONGolden(t, tc.golden, got)
		})
	}
}

// servingProto builds the protocol and pinned endpoint for m, the way
// cli.resolveProto does with no fixed params. tools/list makes no upstream
// call, so the endpoints are fixed example.test URLs.
func servingProto(t *testing.T, m *model.Manifest) (protocol.Protocol, *url.URL) {
	t.Helper()
	switch m.Protocol {
	case "", model.REST:
		u := mustURL(t, restEndpoint)
		return rest.REST{Target: rest.Target{BaseURL: u}}, u
	case model.GraphQL:
		return graphql.GraphQL{Target: graphql.Target{}}, mustURL(t, graphqlEndpoint)
	}
	t.Fatalf("no serving protocol for %q", m.Protocol)
	return nil, nil
}

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// restSpec parses a pinned OpenAPI spec in-process (trusted pinned input).
func restSpec(file string) func(t *testing.T) *model.Manifest {
	return func(t *testing.T) *model.Manifest {
		t.Helper()
		m, err := rest.OpenapiFormat{}.Parse(pinnedSpec(t, file), ingest.Options{})
		if err != nil {
			t.Fatalf("parsing %s: %v", file, err)
		}
		return m
	}
}

// graphqlSpec parses a GraphQL SDL detection fixture from testdata/formats
// in-process with the default graphql: settings.
func graphqlSpec(file string) func(t *testing.T) *model.Manifest {
	return func(t *testing.T) *model.Manifest {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(formatsDir, filepath.FromSlash(file)))
		if err != nil {
			t.Fatalf("reading %s: %v", file, err)
		}
		m, err := graphql.SDLFormat{}.Parse(data, ingest.Options{
			SelectionDepth: config.DefaultSelectionDepth,
			MaxFields:      config.DefaultMaxFields,
		})
		if err != nil {
			t.Fatalf("parsing %s: %v", file, err)
		}
		return m
	}
}

// pinnedSpec reads a spec from testdata/specs, gunzipping *.gz. Files listed
// in SOURCES.md must match their recorded SHA-256.
func pinnedSpec(t *testing.T, file string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(specsDir, filepath.FromSlash(file)))
	if err != nil {
		t.Fatalf("reading %s: %v", file, err)
	}
	if strings.HasSuffix(file, ".gz") {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}
		if raw, err = io.ReadAll(zr); err != nil {
			t.Fatal(err)
		}
	}
	sources, err := os.ReadFile(filepath.Join(specsDir, "SOURCES.md"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sources, []byte("`"+file+"`")) {
		sum := sha256.Sum256(raw)
		if !bytes.Contains(sources, []byte(hex.EncodeToString(sum[:]))) {
			t.Fatalf("%s: SHA-256 %x is not listed in SOURCES.md", file, sum)
		}
	}
	return raw
}

// selectAll is a toolset that lists every tool's key.
func selectAll(m *model.Manifest) config.Toolset {
	ts := config.Toolset{Tools: make(map[string]config.ToolOverride, len(m.Tools))}
	for _, tl := range m.Tools {
		ts.Tools[string(tl.Key)] = config.ToolOverride{}
	}
	return ts
}

// toolsListPayload serves sel from m in full mode with no prefix, lists the
// tools through an in-process client (following every page) and returns
// the JSON of only the merged tools array, in server order.
// Proto, Endpoint and Redactor are set explicitly, as serve does.
func toolsListPayload(t *testing.T, m *model.Manifest, sel config.Toolset) []byte {
	t.Helper()
	proto, endpoint := servingProto(t, m)
	res, err := curate.Apply(m.Tools, sel, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Tools) != len(m.Tools) {
		t.Fatalf("selected %d of %d tools", len(res.Tools), len(m.Tools))
	}
	tools := make([]Tool, len(res.Tools))
	for i, st := range res.Tools {
		tools[i] = Tool{Tool: schema.Prepare(st.Tool, schema.Options{}), Override: st.Override}
	}
	server, err := New(Config{
		Name:     "plugit-golden",
		Version:  "test",
		Tools:    tools,
		Mode:     policy.Full,
		Endpoint: endpoint,
		Proto:    proto,
		Redactor: redact.New(redact.Options{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	st, ct := mcp.NewInMemoryTransports()
	ss, err := server.Connect(t.Context(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil).Connect(t.Context(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	var all []*mcp.Tool
	params := &mcp.ListToolsParams{}
	for {
		page, err := cs.ListTools(t.Context(), params)
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, page.Tools...)
		if page.NextCursor == "" {
			break
		}
		params = &mcp.ListToolsParams{Cursor: page.NextCursor}
	}
	if len(all) != len(tools) {
		t.Fatalf("tools/list returned %d tools, want %d", len(all), len(tools))
	}
	out, err := json.Marshal(all)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func readGolden(t *testing.T, name string, got []byte) ([]byte, bool) {
	t.Helper()
	path := filepath.Join(toolsListGolden, name)
	if *update {
		if err := os.MkdirAll(toolsListGolden, 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o600); err != nil {
			t.Fatal(err)
		}
		return nil, false
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading golden %s (run `%s` to create it): %v", path, toolsListRefresh, err)
	}
	return want, true
}

// checkJSONGolden compares the payload byte for byte and, on a difference,
// names the first tool that differs.
func checkJSONGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	want, ok := readGolden(t, name, got)
	if !ok || bytes.Equal(got, want) {
		return
	}
	t.Errorf("%s differs from the golden (%s); if the change is intended, run `%s` and review the diff", name, firstToolDiff(t, got, want), toolsListRefresh)
}

func firstToolDiff(t *testing.T, got, want []byte) string {
	t.Helper()
	var g, w []json.RawMessage
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(want, &w); err != nil {
		return "the golden is not a JSON tools array: " + err.Error()
	}
	for i := range min(len(g), len(w)) {
		if !bytes.Equal(g[i], w[i]) {
			return fmt.Sprintf("first differing tool: %q (golden %q)", toolName(g[i]), toolName(w[i]))
		}
	}
	if len(g) != len(w) {
		return fmt.Sprintf("%d tools, golden has %d", len(g), len(w))
	}
	return "the tools match; the golden's formatting differs"
}

func toolName(raw json.RawMessage) string {
	var tl struct{ Name string }
	_ = json.Unmarshal(raw, &tl)
	return tl.Name
}

// checkHashGolden compares "<hex sha256>  <tool count>\n" of the payload.
func checkHashGolden(t *testing.T, name string, payload []byte) {
	t.Helper()
	var tools []json.RawMessage
	if err := json.Unmarshal(payload, &tools); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(payload)
	got := []byte(fmt.Sprintf("%s  %d\n", hex.EncodeToString(sum[:]), len(tools)))
	want, ok := readGolden(t, name, got)
	if !ok {
		return
	}
	want = bytes.ReplaceAll(want, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs from the golden: got %q, want %q; if the change is intended, run `%s`", name, got, want, toolsListRefresh)
	}
}
