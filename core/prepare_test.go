package core_test

import (
	"encoding/json"
	"testing"

	"github.com/swayam5342/plugit/core"
	"github.com/swayam5342/plugit/core/model"
)

// A tool that went through Prepare and back into a manifest serves exactly
// the input schema the tool as loaded does: no fixed name reaches the
// model, not even a body field nested by a second flattening.
func TestRePreparedToolHidesFixedParams(t *testing.T) {
	raw := model.Tool{Key: "POST /pets", Name: "add_pet", Safety: model.Write,
		HTTP: &model.HTTPOp{Method: "POST", Path: "/pets", Body: &model.Body{ContentType: "application/json", Required: true,
			Schema: json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"},"secret":{"type":"string"}}}`)}},
		Params: []model.Param{
			{Name: "name", Bind: model.Binding{Upstream: "name", In: model.InQuery}, Schema: json.RawMessage(`{"type":"string"}`)},
			{Name: "api_key", Bind: model.Binding{Upstream: "api_key", In: model.InQuery}, Schema: json.RawMessage(`{"type":"string"}`)},
			{Name: "X-Token", Bind: model.Binding{Upstream: "X-Token", In: model.InHeader}, Schema: json.RawMessage(`{"type":"string"}`)},
		}}
	fixed := []core.Fixed{{Name: "api_key", Value: "k"}, {Name: "X-Token", In: "header", Value: "t"}, {Name: "secret", Value: "s"}}
	hidden := []string{"api_key", "X-Token", "secret"}

	schemaOf := func(tl model.Tool) map[string]any {
		t.Helper()
		m := &model.Manifest{Protocol: model.REST, Tools: []model.Tool{tl}}
		sel, err := core.Select(m, core.Selection{Tools: map[model.OpKey]core.Override{tl.Key: {}}}, "")
		if err != nil {
			t.Fatal(err)
		}
		cs, _ := connect(t, newServer(t, core.ServerConfig{Manifest: m, Selected: sel, Mode: "full",
			Endpoint: "https://api.example.test", Fixed: fixed}))
		tools := listTools(t, cs)
		if len(tools) != 1 {
			t.Fatalf("listed %d tools", len(tools))
		}
		b, err := json.Marshal(tools[0].InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var s map[string]any
		if err := json.Unmarshal(b, &s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	once := schemaOf(raw)
	twice := schemaOf(core.Prepare(core.Prepare(raw, hidden), hidden))
	props, _ := twice["properties"].(map[string]any)
	for _, h := range append(hidden, "body") {
		if _, ok := props[h]; ok {
			t.Errorf("a re-prepared tool lists %q: %v", h, props)
		}
	}
	a, _ := json.Marshal(once)
	b, _ := json.Marshal(twice)
	if string(a) != string(b) {
		t.Errorf("re-prepared schema\n %s\nwant the loaded tool's\n %s", b, a)
	}
}
