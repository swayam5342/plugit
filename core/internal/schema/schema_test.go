package schema

import (
	"encoding/json"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/model"
)

func p(name string, in model.Location, required bool, schema string) model.Param {
	return model.Param{Name: name, Bind: model.Binding{Upstream: name, In: in}, Required: required, Schema: json.RawMessage(schema)}
}

func body(required bool, schema string) *model.HTTPOp {
	return &model.HTTPOp{Body: &model.Body{ContentType: "application/json", Required: required, Schema: json.RawMessage(schema)}}
}

func find(t *testing.T, tl model.Tool, name string) model.Param {
	t.Helper()
	for _, pr := range tl.Params {
		if pr.Name == name {
			return pr
		}
	}
	t.Fatalf("no param with model name %q in %+v", name, tl.Params)
	return model.Param{}
}

func names(tl model.Tool) []string {
	var out []string
	for _, pr := range tl.Params {
		out = append(out, pr.Name)
	}
	return out
}

func assertJSON(t *testing.T, what string, got json.RawMessage, want string) {
	t.Helper()
	var g, w any
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("%s: invalid JSON %s: %v", what, got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: bad want JSON: %v", what, err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Errorf("%s:\n got %s\nwant %s", what, got, want)
	}
}

func hasIssue(tl model.Tool, kind model.IssueKind) bool {
	for _, is := range tl.Issues {
		if is.Kind == kind {
			return true
		}
	}
	return false
}

func TestInputSchemaSimple(t *testing.T) {
	in := model.Tool{Key: "GET /pets/{petId}", Params: []model.Param{
		p("petId", model.InPath, true, `{"type":"string"}`),
		{Name: "limit", Bind: model.Binding{Upstream: "limit", In: model.InQuery}, Schema: json.RawMessage(`{"type":"integer"}`), Desc: "Max items"},
		{Name: "q", Bind: model.Binding{Upstream: "q", In: model.InQuery}, Schema: json.RawMessage(`{"type":"string","description":"own"}`), Desc: "param desc"},
	}}
	out := Prepare(in, Options{})
	assertJSON(t, "input schema", InputSchema(out), `{
		"type":"object",
		"properties":{
			"petId":{"type":"string"},
			"limit":{"type":"integer","description":"Max items"},
			"q":{"type":"string","description":"own"}
		},
		"required":["petId"],
		"additionalProperties":false
	}`)
}

func TestInputSchemaNoParams(t *testing.T) {
	assertJSON(t, "empty", InputSchema(Prepare(model.Tool{Key: "GET /x"}, Options{})),
		`{"type":"object","properties":{},"additionalProperties":false}`)
}

func TestFlattenObjectBody(t *testing.T) {
	in := model.Tool{Key: "POST /pets", HTTP: body(true, `{
		"type":"object","required":["name"],
		"properties":{"name":{"type":"string"},"tags":{"type":"array","items":{"type":"string"}}}}`)}
	out := Prepare(in, Options{})

	if !reflect.DeepEqual(names(out), []string{"name", "tags"}) {
		t.Fatalf("names = %v", names(out))
	}
	name := find(t, out, "name")
	if name.Bind.In != model.InBody || name.Bind.Upstream != "name" || !name.Required {
		t.Errorf("name = %+v", name)
	}
	if find(t, out, "tags").Required {
		t.Error("tags should be optional")
	}
	if out.HTTP.Body == nil || out.HTTP.Body.ContentType != "application/json" {
		t.Error("Body must be kept for the content type")
	}
	if hasIssue(out, model.IssueBodyNested) {
		t.Error("unexpected body-nested issue")
	}
}

func TestFlattenOptionalBodyMakesFieldsOptional(t *testing.T) {
	in := model.Tool{Key: "PATCH /pets", HTTP: body(false, `{"type":"object","required":["name"],"properties":{"name":{"type":"string"}}}`)}
	if find(t, Prepare(in, Options{}), "name").Required {
		t.Error("a field of an optional body must not be required")
	}
}

func TestFlattenCollisionRenamesBodyField(t *testing.T) {
	in := model.Tool{Key: "PUT /pets/{id}",
		Params: []model.Param{p("id", model.InPath, true, `{"type":"string"}`)},
		HTTP:   body(true, `{"type":"object","properties":{"id":{"type":"integer"},"name":{"type":"string"}}}`)}
	out := Prepare(in, Options{})
	bid := find(t, out, "body_id")
	if bid.Bind.Upstream != "id" || bid.Bind.In != model.InBody {
		t.Errorf("body_id = %+v", bid)
	}
	if find(t, out, "id").Bind.In != model.InPath {
		t.Error("path id must keep its name")
	}
}

func TestFlattenDoubleCollisionNestsBody(t *testing.T) {
	in := model.Tool{Key: "PUT /pets/{id}",
		Params: []model.Param{p("id", model.InPath, true, `{"type":"string"}`)},
		HTTP:   body(true, `{"type":"object","properties":{"id":{"type":"integer"},"body_id":{"type":"string"}}}`)}
	out := Prepare(in, Options{})
	if !reflect.DeepEqual(names(out), []string{"id", "body"}) {
		t.Fatalf("names = %v, want [id body]", names(out))
	}
	b := find(t, out, "body")
	if b.Bind.In != model.InBodyRoot || !b.Required {
		t.Errorf("body = %+v", b)
	}
	assertJSON(t, "nested body schema", b.Schema, `{"type":"object","properties":{"id":{"type":"integer"},"body_id":{"type":"string"}}}`)
	if !hasIssue(out, model.IssueBodyNested) {
		t.Error("missing body-nested issue")
	}
}

func TestNonObjectBodies(t *testing.T) {
	arr := model.Tool{Key: "POST /batch", HTTP: body(true, `{"type":"array","items":{"type":"string"}}`)}
	out := Prepare(arr, Options{})
	b := find(t, out, "body")
	if b.Bind.In != model.InBodyRoot || b.Bind.Upstream != "" || !b.Required {
		t.Errorf("array body = %+v", b)
	}

	taken := model.Tool{Key: "POST /batch",
		Params: []model.Param{p("body", model.InQuery, false, `{"type":"string"}`)},
		HTTP:   body(false, `{"type":"string"}`)}
	out = Prepare(taken, Options{})
	if find(t, out, "body_payload").Bind.In != model.InBodyRoot {
		t.Error("body_payload should hold the body when 'body' is taken")
	}
}

func TestObjectBodiesThatCannotBeFlattened(t *testing.T) {
	for name, s := range map[string]string{
		"additionalProperties": `{"type":"object","properties":{"a":{}},"additionalProperties":{"type":"string"}}`,
		"oneOf":                `{"oneOf":[{"type":"object","properties":{"a":{}}},{"type":"object","properties":{"b":{}}}]}`,
		"no properties":        `{"type":"object"}`,
		"degraded":             `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			out := Prepare(model.Tool{Key: "POST /x", HTTP: body(true, s)}, Options{})
			if !reflect.DeepEqual(names(out), []string{"body"}) || find(t, out, "body").Bind.In != model.InBodyRoot {
				t.Errorf("params = %+v, want a single bodyRoot param", out.Params)
			}
		})
	}
}

func TestForbiddenHeadersRemoved(t *testing.T) {
	var params []model.Param
	for _, h := range []string{
		"Authorization", "cookie", "Host", "Proxy-Authorization", "X-Forwarded-For", "x-forwarded-host",
		"Content-Length", "Transfer-Encoding", "Connection", "Keep-Alive", "TE", "Trailer", "Upgrade", "Content-Type",
	} {
		params = append(params, p(h, model.InHeader, false, `{"type":"string"}`))
	}
	params = append(params, p("X-Request-Id", model.InHeader, false, `{"type":"string"}`))
	params = append(params, p("host", model.InQuery, false, `{"type":"string"}`))

	out := Prepare(model.Tool{Key: "GET /x", Params: params}, Options{})
	if !reflect.DeepEqual(names(out), []string{"X-Request-Id", "host"}) {
		t.Errorf("names = %v, want [X-Request-Id host]", names(out))
	}
}

func TestFixedParamsAreHidden(t *testing.T) {
	in := model.Tool{Key: "POST /x",
		Params: []model.Param{
			p("api_key", model.InQuery, true, `{"type":"string"}`),
			p("X-Api-Version", model.InHeader, true, `{"type":"string"}`),
			p("q", model.InQuery, false, `{"type":"string"}`),
		},
		HTTP: body(true, `{"type":"object","required":["tenant"],"properties":{"tenant":{"type":"string"},"name":{"type":"string"}}}`)}
	out := Prepare(in, Options{Fixed: []string{"api_key", "x-api-version", "tenant"}})

	for _, n := range []string{"api_key", "X-Api-Version", "tenant"} {
		if !find(t, out, n).Hidden {
			t.Errorf("%s should be hidden", n)
		}
	}
	assertJSON(t, "input schema", InputSchema(out), `{
		"type":"object",
		"properties":{"q":{"type":"string"},"name":{"type":"string"}},
		"additionalProperties":false
	}`)
}

func TestFixedQueryNameIsCaseSensitive(t *testing.T) {
	in := model.Tool{Key: "GET /x", Params: []model.Param{p("API_KEY", model.InQuery, false, `{}`)}}
	if find(t, Prepare(in, Options{Fixed: []string{"api_key"}}), "API_KEY").Hidden {
		t.Error("query names are case-sensitive; API_KEY must not match api_key")
	}
}

func TestNamesAreSanitizedAndUnique(t *testing.T) {
	in := model.Tool{Key: "GET /items/{id}", Params: []model.Param{
		p("id", model.InPath, true, `{}`),
		p("id", model.InQuery, false, `{}`),
		p("ID", model.InHeader, false, `{}`),
		p("filter[status]", model.InQuery, false, `{}`),
		p("filter(status)", model.InQuery, false, `{}`),
	}}
	out := Prepare(in, Options{})
	want := []string{"id", "query_id", "header_ID", "filter_status", "filter_status_2"}
	if !reflect.DeepEqual(names(out), want) {
		t.Fatalf("names = %v, want %v", names(out), want)
	}
	if find(t, out, "filter_status").Bind.Upstream != "filter[status]" {
		t.Error("UpstreamName must keep the original name")
	}
}

func TestPrepareDoesNotMutateInput(t *testing.T) {
	in := model.Tool{Key: "PUT /pets/{id}",
		Params: []model.Param{p("id", model.InPath, true, `{}`), p("Authorization", model.InHeader, false, `{}`)},
		HTTP:   body(true, `{"type":"object","properties":{"id":{}}}`)}
	before, _ := json.Marshal(in)
	_ = Prepare(in, Options{Fixed: []string{"id"}})
	after, _ := json.Marshal(in)
	if string(before) != string(after) {
		t.Errorf("input mutated:\n%s\n%s", before, after)
	}
}

func TestPrepareIsDeterministic(t *testing.T) {
	in := model.Tool{Key: "POST /x", HTTP: body(true, `{"type":"object","properties":{"z":{},"a":{},"m":{},"b":{}}}`)}
	first := names(Prepare(in, Options{}))
	if !reflect.DeepEqual(first, []string{"a", "b", "m", "z"}) {
		t.Errorf("body fields = %v, want sorted", first)
	}
	for range 10 {
		if got := names(Prepare(in, Options{})); !reflect.DeepEqual(got, first) {
			t.Fatalf("non-deterministic: %v vs %v", got, first)
		}
	}
}

func TestMustJSON(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   any
		want string
	}{
		{"sorted map", map[string]any{"b": 1, "a": []any{"x", true}}, `{"a":["x",true],"b":1}`},
		{"nil", nil, `null`},
		{"unencodable falls back to {}", math.NaN(), `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := string(MustJSON(tc.in)); got != tc.want {
				t.Errorf("MustJSON = %s, want %s", got, tc.want)
			}
		})
	}
}

// Preparing a prepared tool changes nothing: the body is flattened once.
// Flattening it again would make a renamed field (body_name) collide and
// nest the whole body, hidden fields included, as one visible argument.
func TestPrepareIsIdempotent(t *testing.T) {
	fixed := Options{Fixed: []string{"api_key", "X-Token", "secret"}}
	collide := model.Tool{Key: "POST /pets",
		Params: []model.Param{p("name", model.InQuery, false, `{}`), p("api_key", model.InQuery, false, `{}`), p("X-Token", model.InHeader, false, `{}`)},
		HTTP:   body(true, `{"type":"object","properties":{"name":{"type":"string"},"secret":{"type":"string"}}}`)}
	for name, tl := range map[string]model.Tool{
		"body field renamed, hidden body field": collide,
		"nested body":                           {Key: "PUT /pets/{id}", Params: []model.Param{p("id", model.InPath, true, `{}`)}, HTTP: body(true, `{"type":"object","properties":{"id":{},"body_id":{}}}`)},
		"nested body, fixed field":              {Key: "PUT /things/{id}", Params: []model.Param{p("id", model.InPath, true, `{}`), p("body_id", model.InQuery, false, `{}`)}, HTTP: body(true, `{"type":"object","required":["api_key"],"properties":{"api_key":{},"id":{},"name":{},"secret":{}}}`)},
		"body fields differing in case":         {Key: "POST /a", HTTP: body(true, `{"type":"object","properties":{"Name":{},"name":{}}}`)},
		"body fields equal after sanitizing":    {Key: "POST /b", HTTP: body(true, `{"type":"object","properties":{"a b":{},"a_b":{}}}`)},
		"array body":                            {Key: "POST /batch", HTTP: body(true, `{"type":"array","items":{"type":"string"}}`)},
		"no body":                               {Key: "GET /pets", Params: []model.Param{p("api_key", model.InQuery, false, `{}`)}},
		"degraded body":                         {Key: "POST /x", HTTP: body(false, `{}`)},
	} {
		t.Run(name, func(t *testing.T) {
			once := Prepare(tl, fixed)
			if twice := Prepare(once, fixed); !reflect.DeepEqual(twice, once) {
				t.Errorf("Prepare twice:\n got %+v\nwant %+v", twice.Params, once.Params)
			}
		})
	}
	if s := string(InputSchema(Prepare(Prepare(collide, fixed), fixed))); strings.Contains(s, "secret") || strings.Contains(s, "api_key") {
		t.Errorf("a twice-prepared tool shows a hidden name: %s", s)
	}
}

// A fixed body field must stay hidden when the body has to be nested: it is
// cut from the nested schema the model sees and kept as a hidden body param,
// so the proxy still sends its value in the body (SPEC T6).
func TestNestedBodyKeepsFixedFieldsHidden(t *testing.T) {
	in := model.Tool{Key: "PUT /things/{id}",
		Params: []model.Param{
			p("id", model.InPath, true, `{"type":"string"}`),
			p("body_id", model.InQuery, false, `{"type":"string"}`),
		},
		HTTP: body(true, `{"type":"object","required":["api_key","id","zz_key"],
			"properties":{"api_key":{"type":"string"},"id":{"type":"integer"},"name":{"type":"string"},"zz_key":{"type":"string"}}}`)}
	before := string(in.HTTP.Body.Schema)
	fixed := Options{Fixed: []string{"api_key", "zz_key"}}
	out := Prepare(in, fixed)

	if !hasIssue(out, model.IssueBodyNested) {
		t.Fatal("expected the body to be nested")
	}
	// zz_key sorts after the colliding id: it must still be collected.
	for _, n := range []string{"api_key", "zz_key"} {
		key := find(t, out, n)
		if !key.Hidden || key.Bind.In != model.InBody || key.Bind.Upstream != n {
			t.Errorf("%s = %+v, want a hidden body param", n, key)
		}
	}
	assertJSON(t, "input schema", InputSchema(out), `{
		"type":"object",
		"properties":{
			"id":{"type":"string"},
			"body_id":{"type":"string"},
			"body":{"type":"object","required":["id"],"properties":{"id":{"type":"integer"},"name":{"type":"string"}}}
		},
		"required":["id","body"],
		"additionalProperties":false
	}`)
	if string(in.HTTP.Body.Schema) != before {
		t.Error("input body schema mutated")
	}
	again := Prepare(in, fixed)
	if !reflect.DeepEqual(again, out) {
		t.Error("a second Prepare of the same tool differs")
	}
}
