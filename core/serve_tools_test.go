package core

import (
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/model"
)

// A served GraphQL tool takes the toolset's override document, and its
// selection when the manifest records one; a cache without one keeps the
// default selection, never nil. The manifest itself is not changed.
func TestServeToolsOverrideSelection(t *testing.T) {
	base := model.GraphQLOp{Operation: "query", Field: "u", Document: "query PlugIt_u { u { a b } }", Selection: []string{"a", "b"}}
	const doc = "query PlugIt_u { u { a } }"
	served := func(sels map[string]map[string][]string) model.GraphQLOp {
		t.Helper()
		op := base
		m := &model.Manifest{Protocol: model.GraphQL, Tools: []model.Tool{{Key: "query u", Name: "u", GraphQL: &op}},
			GraphQL: &model.GraphQLSchema{OverrideDocs: map[string]map[string]string{"ts": {"query u": doc}}, OverrideSelections: sels}}
		sel, err := Select(m, Selection{Tools: map[model.OpKey]Override{"query u": {ResponseFields: []string{"a"}}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		tools, err := serveTools(m, "ts", sel, nil)
		if err != nil || len(tools) != 1 {
			t.Fatalf("serveTools = %d tools, %v", len(tools), err)
		}
		if op.Document != base.Document || !slices.Equal(op.Selection, base.Selection) {
			t.Error("serveTools changed the manifest's tool")
		}
		if tools[0].Fields != nil {
			t.Error("a GraphQL tool got a jsonpick picker: its response_fields are compiled into the document")
		}
		return *tools[0].Tool.GraphQL
	}
	if got := served(map[string]map[string][]string{"ts": {"query u": {"a"}}}); got.Document != doc || !slices.Equal(got.Selection, []string{"a"}) {
		t.Errorf("with a recorded selection: %+v", got)
	}
	if got := served(nil); got.Document != doc || !slices.Equal(got.Selection, []string{"a", "b"}) {
		t.Errorf("without a recorded selection: %+v, want the default kept", got)
	}
}

// REST response_fields are applied after the call with jsonpick.
func TestServeToolsRESTPicker(t *testing.T) {
	m := &model.Manifest{Protocol: model.REST, Tools: []model.Tool{{Key: "GET /u", Name: "u", HTTP: &model.HTTPOp{Method: "GET", Path: "/u"}}}}
	sel, err := Select(m, Selection{Tools: map[model.OpKey]Override{"GET /u": {ResponseFields: []string{"a"}}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	tools, err := serveTools(m, "ts", sel, nil)
	if err != nil || len(tools) != 1 || tools[0].Fields == nil {
		t.Fatalf("serveTools = %+v, %v; want a jsonpick picker", tools, err)
	}
}

// The redaction list holds secret fixed values (and a scheme value's bare
// token), never a non-secret one: masking a public value would only hide
// useful output.
func TestFixedRedactionListsOnlySecrets(t *testing.T) {
	m := &model.Manifest{Protocol: model.REST, Tools: []model.Tool{{Key: "GET /u", Name: "u", Safety: model.ReadOnly, HTTP: &model.HTTPOp{Method: "GET", Path: "/u"}}}}
	sel, err := Select(m, Selection{Tools: map[model.OpKey]Override{"GET /u": {}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	mc, client, err := build(t.Context(), ServerConfig{Manifest: m, Selected: sel, Endpoint: "https://api.example.test", Fixed: []Fixed{
		{Name: "X-Secret", In: "header", Value: "Bearer test-token-789", Secret: true},
		{Name: "X-Public", In: "header", Value: "Bearer public-123"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	client.CloseIdleConnections()
	got := mc.Redactor.String("a test-token-789 b public-123")
	if strings.Contains(got, "test-token-789") || !strings.Contains(got, "public-123") {
		t.Errorf("redacted = %q, want the secret's token masked and the public value kept", got)
	}
}
