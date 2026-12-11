package config

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	core "github.com/swayam5342/plugit-core"
)

const harConfig = `version: 1
name: shop
protocol: rest
source: {url: /captures/shop.har, format: har}
endpoint: https://api.example.test/v1
toolsets:
  default:
    tools:
      "GET /users": {}
`

// The har: section (SPEC P1) is allowed only with source.format: har, must
// name a templating version this build knows, and holds at most 100 param
// patterns, each a "/"-rooted path of literal segments and {}, with at
// least one {}. Errors never echo a pattern.
func TestHARConfigValidate(t *testing.T) {
	many := make([]string, 101)
	for i := range many {
		many[i] = fmt.Sprintf(`"/p%d/{}"`, i)
	}
	cases := []struct {
		name, src, field string // field "" = valid
	}{
		{"templating 1", harConfig + "har: {templating: 1}\n", ""},
		{"params", harConfig + "har: {templating: 1, params: [\"/users/{}\", \"/users/{}/settings\", \"/a/b/{}/{}\"]}\n", ""},
		{"100 params", harConfig + "har: {templating: 1, params: [" + strings.Join(many[:100], ", ") + "]}\n", ""},
		{"missing section", harConfig, "har.templating"},
		{"missing templating", harConfig + "har: {params: [\"/users/{}\"]}\n", "har.templating"},
		{"negative templating", harConfig + "har: {templating: -1}\n", "har.templating"},
		{"newer templating", harConfig + fmt.Sprintf("har: {templating: %d}\n", core.LatestHARTemplating+1), "needs a newer plugit"},
		{"not a har source", minimalConfig + "har: {templating: 1}\n", "only allowed with source.format: har"},
		{"101 params", harConfig + "har: {templating: 1, params: [" + strings.Join(many, ", ") + "]}\n", "har.params"},
		{"no leading slash", harConfig + "har: {templating: 1, params: [\"users/{}\"]}\n", "har.params"},
		{"no {}", harConfig + "har: {templating: 1, params: [\"/users/me\"]}\n", "har.params"},
		{"named param", harConfig + "har: {templating: 1, params: [\"/users/{id}\"]}\n", "har.params"},
		{"value segment", harConfig + "har: {templating: 1, params: [\"/users/alice@x.test/{}\"]}\n", "har.params"},
		{"empty segment", harConfig + "har: {templating: 1, params: [\"/users//{}\", \"/teams/{}/\"]}\n", ""},
		{"just a slash", harConfig + "har: {templating: 1, params: [\"/\"]}\n", "har.params"},
		{"unknown key", harConfig + "har: {templating: 1, param: [\"/users/{}\"]}\n", "param"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseAPI([]byte(tc.src))
			if tc.field == "" {
				if err != nil {
					t.Fatalf("valid config refused: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrInvalidConfig) || !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("err = %v, want ErrInvalidConfig naming %q", err, tc.field)
			}
			if strings.Contains(err.Error(), "alice") {
				t.Errorf("the error echoes a pattern: %v", err)
			}
		})
	}
}

// ParseRequest carries har.templating and har.params to the parse, and the
// section survives a round trip.
func TestHARConfigParseRequest(t *testing.T) {
	c := mustParse(t, harConfig+"har: {templating: 1, params: [\"/users/{}\"]}\n")
	r := c.ParseRequest()
	if r.HARTemplating != 1 || !slices.Equal(r.HARParams, []string{"/users/{}"}) || r.Format != "har" {
		t.Errorf("ParseRequest = %+v", r)
	}
	out, err := MarshalAPI(c)
	if err != nil {
		t.Fatal(err)
	}
	back := mustParse(t, string(out))
	if back.HAR == nil || back.HAR.Templating != 1 || !slices.Equal(back.HAR.Params, c.HAR.Params) {
		t.Errorf("round trip lost the section:\n%s", out)
	}
	if out, _ := MarshalAPI(mustParse(t, minimalConfig)); strings.Contains(string(out), "har") {
		t.Errorf("a non-HAR config grew a har key:\n%s", out)
	}
}

// A change in har.templating, har.params or endpoint busts the manifest
// cache key (they reach it through ParseRequest).
func TestCacheKeyHARInputs(t *testing.T) {
	base := mustParse(t, harConfig+"har: {templating: 1}\n")
	want, err := base.CacheKey("sum", "parser")
	if err != nil {
		t.Fatal(err)
	}
	for name, mut := range map[string]func(*API){
		"templating": func(c *API) { c.HAR.Templating = 2 },
		"params":     func(c *API) { c.HAR.Params = []string{"/users/{}"} },
		"endpoint":   func(c *API) { c.Endpoint = "https://api.example.test/v2" },
	} {
		t.Run(name, func(t *testing.T) {
			c := mustParse(t, harConfig+"har: {templating: 1}\n")
			mut(c)
			if got, err := c.CacheKey("sum", "parser"); err != nil || got == want {
				t.Errorf("CacheKey = %+v, %v; want it changed", got, err)
			}
		})
	}
}
