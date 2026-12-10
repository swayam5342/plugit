package har

import (
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
	"github.com/swayam5342/plugit/core/internal/protocol/rest/restutil"
	"github.com/swayam5342/plugit/core/model"
)

// toolsDoc exercises every tool shape Build makes.
const toolsDoc = `{"plugit_har_shapes":1,"templating":1,"endpoint":"https://api.example.test/v1","operations":[
	{"method":"GET","path":"/users","count":2,"query":[{"name":"page","schema":{"type":"integer"}},{"name":"q","schema":{}}]},
	{"method":"GET","path":"/users/","count":1},
	{"method":"GET","path":"/users/{users_id}/orders/{users_id_2}","count":1},
	{"method":"POST","path":"/users","count":1,"body":{"content_type":"application/json","schema":{"type":"object","properties":{"name":{"type":"string"}}}}},
	{"method":"PUT","path":"/forms/{forms_id}","count":1,"body":{"content_type":"application/x-www-form-urlencoded","schema":{"type":"object","properties":{"a":{"type":"string"}}}}},
	{"method":"POST","path":"/upload","count":1,"body":{"content_type":"multipart/form-data","schema":{"type":"object","properties":{"f":{"type":"string","format":"binary"},"t":{"type":"string"}}}}},
	{"method":"DELETE","path":"/{id}/items","count":1},
	{"method":"GET","path":"/","count":1},
	{"method":"HEAD","path":"/m","count":1},
	{"method":"OPTIONS","path":"/m","count":1},
	{"method":"PATCH","path":"/m","count":1},
	{"method":"DELETE","path":"/m","count":1},
	{"method":"PUT","path":"/m","count":1}
],"skipped":{}}`

func build(t *testing.T, doc string) *model.Manifest {
	t.Helper()
	m, err := Build([]byte(doc), restutil.Options{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return m
}

func tool(t *testing.T, m *model.Manifest, key string) model.Tool {
	t.Helper()
	for _, tl := range m.Tools {
		if string(tl.Key) == key {
			return tl
		}
	}
	t.Fatalf("no tool %q", key)
	return model.Tool{}
}

func TestBuildSurveyHasNoTools(t *testing.T) {
	survey := scrubOK(t, readFixture(t, formatsDir+"/har/multi-origin.har"), ingest.Options{})
	m, err := Build(survey, restutil.Options{})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"https://api.example.test", "https://collect.analytics.example.test", "https://app.example.test"}
	if len(m.Tools) != 0 || !slices.Equal(m.Endpoints, want) {
		t.Errorf("tools %d, endpoints %v; want none, %v", len(m.Tools), m.Endpoints, want)
	}
	if m.Title != "Captured API" || m.SpecVersion != "har-shapes-1/templating-1" || m.Protocol != model.REST {
		t.Errorf("title %q, spec %q, protocol %q", m.Title, m.SpecVersion, m.Protocol)
	}
}

func TestBuildHeader(t *testing.T) {
	m := build(t, toolsDoc)
	if m.Title != "Captured API (api.example.test)" || !slices.Equal(m.Endpoints, []string{"https://api.example.test/v1"}) {
		t.Errorf("title %q, endpoints %v", m.Title, m.Endpoints)
	}
	if got := build(t, strings.Replace(toolsDoc, "api.example.test/v1", "api.example.test:8443", 1)).Title; got != "Captured API (api.example.test:8443)" {
		t.Errorf("title with a port = %q", got)
	}
}

const degradedText = "captured traffic: parameters inferred from types only; nothing is known to be required"

func TestBuildDegradedIssueEveryTool(t *testing.T) {
	m := build(t, toolsDoc)
	if len(m.Tools) != 13 {
		t.Fatalf("%d tools, want 13", len(m.Tools))
	}
	for _, tl := range m.Tools {
		var n int
		for _, is := range tl.Issues {
			if is.Kind == model.IssueSchemaDegraded {
				n++
				if is.Detail != degradedText {
					t.Errorf("%s: detail %q", tl.Key, is.Detail)
				}
			}
		}
		if n != 1 {
			t.Errorf("%s: %d schema-degraded issues, want 1", tl.Key, n)
		}
	}
}

func TestBuildPathParamsRequired(t *testing.T) {
	m := build(t, toolsDoc)
	for _, tl := range m.Tools {
		for _, p := range tl.Params {
			if p.Required != (p.Bind.In == model.InPath) {
				t.Errorf("%s: %s in %s required=%v", tl.Key, p.Name, p.Bind.In, p.Required)
			}
			if p.Bind.In == model.InPath && string(p.Schema) != `{"type":"string"}` {
				t.Errorf("%s: path param %s schema %s", tl.Key, p.Name, p.Schema)
			}
		}
	}
	tl := tool(t, m, "GET /users/{users_id}/orders/{users_id_2}")
	var names []string
	for _, p := range tl.Params {
		names = append(names, p.Name+"@"+p.Bind.In.String())
	}
	if !slices.Equal(names, []string{"users_id@path", "users_id_2@path"}) {
		t.Errorf("params %v", names)
	}
	q := tool(t, m, "GET /users")
	if len(q.Params) != 2 || string(q.Params[0].Schema) != `{"type":"integer"}` || q.Params[0].Bind.In != model.InQuery {
		t.Errorf("query params %+v", q.Params)
	}
}

func TestBuildSafety(t *testing.T) {
	for _, tl := range build(t, toolsDoc).Tools {
		if tl.Safety != model.SafetyForMethod(tl.HTTP.Method) || tl.Idempotent != model.IdempotentForMethod(tl.HTTP.Method) {
			t.Errorf("%s: safety %s idempotent %v", tl.Key, tl.Safety, tl.Idempotent)
		}
	}
}

var toolName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// A trailing-slash path ("" structural segment) and _2 param names give
// valid, distinct tool names, and the path is kept as is.
func TestBuildNamesPathsTags(t *testing.T) {
	m := build(t, toolsDoc)
	seen := map[string]bool{}
	for _, tl := range m.Tools {
		if !toolName.MatchString(tl.Name) || seen[strings.ToLower(tl.Name)] {
			t.Errorf("%s: name %q invalid or repeated", tl.Key, tl.Name)
		}
		seen[strings.ToLower(tl.Name)] = true
		if string(tl.Key) != tl.HTTP.Method+" "+tl.HTTP.Path {
			t.Errorf("key %s, op %s %s", tl.Key, tl.HTTP.Method, tl.HTTP.Path)
		}
	}
	for key, tags := range map[string][]string{
		"GET /users/":        {"users"},
		"DELETE /{id}/items": {"items"},
		"GET /":              nil,
	} {
		if got := tool(t, m, key).Tags; !slices.Equal(got, tags) {
			t.Errorf("%s: tags %v, want %v", key, got, tags)
		}
	}
}

func TestBuildBodies(t *testing.T) {
	m := build(t, toolsDoc)
	if b := tool(t, m, "POST /users").HTTP.Body; b == nil || b.ContentType != "application/json" || b.Required {
		t.Errorf("JSON body %+v", b)
	}
	if b := tool(t, m, "PUT /forms/{forms_id}").HTTP.Body; b == nil || b.ContentType != restutil.CTForm {
		t.Errorf("form body %+v", b)
	}
	up := tool(t, m, "POST /upload")
	var props struct {
		Properties map[string]any `json:"properties"`
	}
	if b := up.HTTP.Body; b == nil || b.ContentType != restutil.CTMultipart || json.Unmarshal(b.Schema, &props) != nil || len(props.Properties) != 1 {
		t.Errorf("multipart body %+v: the file field must be dropped", b)
	}
	if !slices.ContainsFunc(up.Issues, func(is model.Issue) bool { return is.Kind == model.IssueUnsupported }) {
		t.Errorf("multipart file field dropped without an issue: %v", up.Issues)
	}
}

// Warnings are counts only: never a name, a path or a host.
func TestBuildWarnings(t *testing.T) {
	doc := `{"plugit_har_shapes":1,"templating":1,"endpoint":"https://api.example.test/v1",
		"operations":[{"method":"GET","path":"/a","count":1},{"method":"BREW","path":"/a","count":1}],
		"skipped":{"static":1,"navigation":2,"preflight":3,"non_http":4,"incomplete":5,"method":7,"trace_seen":2,
		"graphql":6,"bad_url":8,"over_limit":9,"body_too_large":10,"body_not_modelled":11,"dropped_names":12,
		"tampered":13,"outside_endpoint":14,"shape_budget":15}}`
	m := build(t, doc)
	want := []string{
		"2 TRACE requests skipped: TRACE echoes request credentials back",
		"5 requests with a method plugit doesn't serve skipped",
		"9 requests over a limit skipped (only the first 5000 entries are read; very long paths and huge header or form lists are skipped)",
		"15 static, page, preflight, incomplete or non-HTTP requests skipped (not API calls)",
		"6 GraphQL requests skipped: add the GraphQL API with plugit add URL --introspect",
		"8 requests with an unusable URL skipped",
		"14 requests outside the endpoint skipped",
		"12 query, body or form names that look like values dropped",
		"10 request bodies too large to model",
		"11 request bodies plugit couldn't model (not JSON, form or multipart, or malformed)",
		"15 requests kept only their method and path (the capture's shape budget ran out)",
		"14 items of the shapes document were invalid and dropped: re-run plugit sync",
	}
	if !slices.Equal(m.Warnings, want) {
		t.Errorf("warnings:\n%s\nwant:\n%s", strings.Join(m.Warnings, "\n"), strings.Join(want, "\n"))
	}
	if w := build(t, `{"plugit_har_shapes":1,"templating":1,"endpoint":"https://api.example.test","skipped":{}}`).Warnings; w != nil {
		t.Errorf("no counts, warnings %q", w)
	}
}

// Build trusts nothing about the endpoint or a survey origin it didn't
// re-check: a non-canonical one is refused.
func TestBuildRefusesNonCanonical(t *testing.T) {
	for name, doc := range map[string]string{
		"upper-case host": `{"plugit_har_shapes":1,"templating":1,"endpoint":"https://API.example.test","skipped":{}}`,
		"default port":    `{"plugit_har_shapes":1,"templating":1,"endpoint":"https://api.example.test:443","skipped":{}}`,
		"query":           `{"plugit_har_shapes":1,"templating":1,"endpoint":"https://api.example.test/?k=v","skipped":{}}`,
	} {
		if _, err := Build([]byte(doc), restutil.Options{}); err == nil {
			t.Errorf("%s: Build accepted it", name)
		}
	}
	for name, d := range map[string]Shapes{
		"endpoint": {Endpoint: "https://API.example.test"},
		"origin":   {Survey: []OriginRef{{"https://a.example.test/x", 1}}},
	} {
		if err := checkCanonical(d); !errors.Is(err, errNotCanonical) || !errors.Is(err, ingest.ErrInvalidSpec) {
			t.Errorf("%s: err = %v, want errNotCanonical marked invalid", name, err)
		}
	}
	if err := checkCanonical(Shapes{Endpoint: apiEndpoint, Survey: []OriginRef{{"", 2}, {"https://a.example.test", 1}}}); err != nil {
		t.Errorf("canonical: %v", err)
	}
}
