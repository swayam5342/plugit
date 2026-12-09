package core

import (
	"io"
	"net/http"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/protocol"
	"github.com/swayam5342/plugit/core/internal/protocol/graphql"
	"github.com/swayam5342/plugit/core/internal/protocol/rest"
	"github.com/swayam5342/plugit/core/model"
)

func mustURL(t *testing.T, s string) *url.URL {
	t.Helper()
	u, err := url.Parse(s)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// resolveProto binds the REST target from the fixed params: the location
// string maps to the REST location ("" is a query param), and secrets and
// the user agent carry over. "" is a pre-field manifest: REST.
func TestResolveProtoBindsRESTTarget(t *testing.T) {
	base := mustURL(t, "https://api.example.test")
	fixed := []Fixed{
		{Name: "tenant", In: "header", Value: "acme"},
		{Name: "sid", In: "cookie", Value: "test-token-123", Secret: true},
		{Name: "v", Value: "2"},
	}
	want := rest.Target{BaseURL: base, UserAgent: "plugit/test", Fixed: []rest.Fixed{
		{Name: "tenant", In: model.InHeader, Value: "acme"},
		{Name: "sid", In: model.InCookie, Value: "test-token-123", Secret: true},
		{Name: "v", In: model.InQuery, Value: "2"},
	}}
	for _, name := range []model.Protocol{model.REST, ""} {
		p, err := resolveProto(name, fixed, base, "plugit/test")
		if err != nil {
			t.Fatal(err)
		}
		r, ok := p.(rest.REST)
		if !ok {
			t.Fatalf("resolveProto(%q) = %T, want rest.REST", name, p)
		}
		if !reflect.DeepEqual(r.Target, want) {
			t.Errorf("REST target = %+v, want %+v", r.Target, want)
		}
		req, err := p.Encode(t.Context(), protocol.Call{Tool: model.Tool{Name: "getThing", HTTP: &model.HTTPOp{Method: "GET", Path: "/things"}}, Endpoint: base})
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		if got := req.URL.String(); got != "https://api.example.test/things?v=2" {
			t.Errorf("request URL = %q", got)
		}
	}
}

// resolveProto maps fixed params to GraphQL's two locations: "header" is a
// header, "variable" (or unset) is a variable. Its Encode POSTs the tool's
// document to the endpoint as is, with the fixed variable typed by the
// declared param.
func TestResolveProtoBindsGraphQLTarget(t *testing.T) {
	endpoint := mustURL(t, "https://api.example.test/v4/graphql")
	p, err := resolveProto(model.GraphQL, []Fixed{
		{Name: "X-Tenant", In: "header", Value: "acme"},
		{Name: "org", In: "variable", Value: "test-token-123", Secret: true},
		{Name: "first", Value: "5"},
	}, endpoint, "plugit/test")
	if err != nil {
		t.Fatal(err)
	}
	g, ok := p.(graphql.GraphQL)
	if !ok {
		t.Fatalf("resolveProto(GraphQL) = %T, want graphql.GraphQL", p)
	}
	want := graphql.Target{UserAgent: "plugit/test", Fixed: []graphql.Fixed{
		{Name: "X-Tenant", In: model.InHeader, Value: "acme"},
		{Name: "org", In: model.InVariable, Value: "test-token-123", Secret: true},
		{Name: "first", In: model.InVariable, Value: "5"},
	}}
	if !reflect.DeepEqual(g.Target, want) {
		t.Errorf("GraphQL target = %+v, want %+v", g.Target, want)
	}
	tl := model.Tool{Key: "query users", Name: "users",
		Params: []model.Param{{Name: "first", Hidden: true, Bind: model.Binding{In: model.InVariable, Upstream: "first"},
			Schema: []byte(`{"type":"integer"}`)}},
		GraphQL: &model.GraphQLOp{Operation: "query", Field: "users", Document: "query PlugIt_users($first: Int) { users(first: $first) { id } }"}}
	g.Target.Fixed = g.Target.Fixed[2:]
	req, err := g.Encode(t.Context(), protocol.Call{Tool: tl, Endpoint: endpoint})
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if req.Method != http.MethodPost || req.URL.String() != endpoint.String() {
		t.Errorf("request = %s %s", req.Method, req.URL)
	}
	if body, _ := io.ReadAll(req.Body); !strings.Contains(string(body), `"variables":{"first":5}`) {
		t.Errorf("body = %s", body)
	}
}

// The redaction list for fixed secrets lists every non-empty value and, for
// one written "<scheme> <token>" ("Bearer x"), its bare token too: an
// upstream may echo just the token.
func TestWithSchemeTokens(t *testing.T) {
	got := withSchemeTokens([]string{"test-token-123", "", "Bearer test-token-789"})
	if want := []string{"test-token-123", "Bearer test-token-789", "test-token-789"}; !slices.Equal(got, want) {
		t.Errorf("withSchemeTokens = %q, want %q", got, want)
	}
}
