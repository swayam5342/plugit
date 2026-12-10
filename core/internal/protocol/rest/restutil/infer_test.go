package restutil

import (
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

func decodeNumber(t *testing.T, s string) any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func marshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// nested returns depth levels of {"a": …} around leaf.
func nested(depth int, leaf any) any {
	v := leaf
	for range depth {
		v = map[string]any{"a": v}
	}
	return v
}

// nestedSchema returns depth levels of object schemas around leaf.
func nestedSchema(depth int, leaf map[string]any) map[string]any {
	s := leaf
	for range depth {
		s = map[string]any{"type": "object", "properties": map[string]any{"a": s}}
	}
	return s
}

// schemaDepth counts how many object levels survive in s.
func schemaDepth(s map[string]any) int {
	n := 0
	for {
		p, _ := s["properties"].(map[string]any)
		next, ok := p["a"].(map[string]any)
		if !ok {
			return n
		}
		n++
		s = next
	}
}

func TestInferSchemaTypesOnly(t *testing.T) {
	v := decodeNumber(t, `{"secretKey":"sekrit-value-123","n":4242,"f":3.25,"e":1e9,"b":true,"z":null,
		"list":[{"tok":"listtoken-999"}],"empty":[]}`)
	got := marshal(t, InferSchema(v, 1, nil))
	for _, leak := range []string{"sekrit-value-123", "4242", "3.25", "1e9", "true", "listtoken-999"} {
		if strings.Contains(got, leak) {
			t.Errorf("value %q leaked into %s", leak, got)
		}
	}
	want := `{"properties":{"b":{"type":"boolean"},"e":{"type":"number"},"empty":{"type":"array"},"f":{"type":"number"},` +
		`"list":{"items":{"properties":{"tok":{"type":"string"}},"type":"object"},"type":"array"},"n":{"type":"integer"},` +
		`"secretKey":{"type":"string"},"z":{}},"type":"object"}`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestInferSchemaKeyFilter(t *testing.T) {
	keep := func(k string) bool { return !strings.Contains(k, "@") }
	for _, tc := range []struct {
		name, in, want string
	}{
		{"all kept", `{"a":1,"b":{"c":"x"}}`, `{"properties":{"a":{"type":"integer"},"b":{"properties":{"c":{"type":"string"}},"type":"object"}},"type":"object"}`},
		{"top key rejected", `{"a":1,"alice@x.test":2}`, `{"type":"object"}`},
		{"nested key rejected", `{"a":{"alice@x.test":2},"b":true}`, `{"properties":{"a":{"type":"object"},"b":{"type":"boolean"}},"type":"object"}`},
		{"in array items", `[{"alice@x.test":1}]`, `{"items":{"type":"object"},"type":"array"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := marshal(t, InferSchema(decodeNumber(t, tc.in), 1, keep))
			if got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
			if strings.Contains(got, "alice") {
				t.Errorf("rejected key leaked: %s", got)
			}
		})
	}
}

func TestInferSchemaPropCap(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want bool // properties kept
	}{{MaxInferProps, true}, {MaxInferProps + 1, false}} {
		t.Run(strconv.Itoa(tc.n), func(t *testing.T) {
			m := map[string]any{}
			for i := range tc.n {
				m["k"+strconv.Itoa(i)] = "v"
			}
			got := InferSchema(m, 1, nil)
			if _, ok := got["properties"]; ok != tc.want {
				t.Errorf("properties present = %v, want %v", ok, tc.want)
			}
			if !tc.want && !reflect.DeepEqual(got, map[string]any{"type": "object"}) {
				t.Errorf("got %v, want a bare object schema", got)
			}
		})
	}
}

func TestInferSchemaDepthCap(t *testing.T) {
	got := InferSchema(nested(100, "x"), 1, nil)
	if d := schemaDepth(got); d != maxSchemaDepth {
		t.Errorf("depth = %d, want %d", d, maxSchemaDepth)
	}
}

func TestMergeSchema(t *testing.T) {
	obj := func(props map[string]any) map[string]any {
		return map[string]any{"type": "object", "properties": props}
	}
	str := map[string]any{"type": "string"}
	num := map[string]any{"type": "integer"}
	for _, tc := range []struct {
		name string
		a, b map[string]any
		want map[string]any
	}{
		{"equal scalars", str, map[string]any{"type": "string"}, str},
		{"different types", str, num, map[string]any{}},
		{"untyped side", str, map[string]any{}, map[string]any{}},
		{"props union", obj(map[string]any{"a": str}), obj(map[string]any{"b": num}), obj(map[string]any{"a": str, "b": num})},
		{"shared prop merged", obj(map[string]any{"a": str}), obj(map[string]any{"a": num}), obj(map[string]any{"a": map[string]any{}})},
		{"bare object stays bare", map[string]any{"type": "object"}, obj(map[string]any{"a": str}), map[string]any{"type": "object"}},
		{"array items merged",
			map[string]any{"type": "array", "items": obj(map[string]any{"a": str})},
			map[string]any{"type": "array", "items": obj(map[string]any{"b": str})},
			map[string]any{"type": "array", "items": obj(map[string]any{"a": str, "b": str})}},
		{"array one side items", map[string]any{"type": "array"}, map[string]any{"type": "array", "items": num},
			map[string]any{"type": "array", "items": num}},
		{"binary kept when both", map[string]any{"type": "string", "format": "binary"}, map[string]any{"type": "string", "format": "binary"},
			map[string]any{"type": "string", "format": "binary"}},
		{"binary dropped when one", map[string]any{"type": "string", "format": "binary"}, str, str},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := MergeSchema(tc.a, tc.b); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("prop cap", func(t *testing.T) {
		a, b := map[string]any{}, map[string]any{}
		for i := range MaxInferProps {
			a["a"+strconv.Itoa(i)] = str
			b["b"+strconv.Itoa(i)] = str
		}
		if got := MergeSchema(obj(a), obj(b)); !reflect.DeepEqual(got, map[string]any{"type": "object"}) {
			t.Errorf("union over the cap = %v, want a bare object schema", got)
		}
	})
	t.Run("depth cap", func(t *testing.T) {
		got := MergeSchema(nestedSchema(100, str), nestedSchema(100, str))
		if d := schemaDepth(got); d != maxSchemaDepth {
			t.Errorf("depth = %d, want %d", d, maxSchemaDepth)
		}
	})
}

func TestSanitizeSchemaDropsValues(t *testing.T) {
	in := decodeNumber(t, `{"type":"object","description":"leak-desc","example":{"x":"leak-ex"},"default":"leak-def",
		"enum":["leak-enum"],"const":"leak-const","required":["a"],"x-anything":"leak-x","title":"leak-title",
		"properties":{
			"a":{"type":"string","format":"email","pattern":"leak-pat","examples":["leak-exs"]},
			"f":{"type":"string","format":"binary","default":"leak-def2"},
			"weird":{"type":"leak-type"},
			"notmap":"leak-notmap",
			"l":{"type":"array","items":{"type":"integer","enum":[777],"minimum":5}}
		}}`).(map[string]any)
	got := SanitizeSchema(in, 1, nil)
	out := marshal(t, got)
	if strings.Contains(out, "leak") || strings.Contains(out, "777") {
		t.Errorf("a value survived: %s", out)
	}
	want := `{"properties":{"a":{"type":"string"},"f":{"format":"binary","type":"string"},"l":{"items":{"type":"integer"},"type":"array"},` +
		`"notmap":{},"weird":{}},"type":"object"}`
	if out != want {
		t.Errorf("got  %s\nwant %s", out, want)
	}
	t.Run("key filter", func(t *testing.T) {
		keep := func(k string) bool { return !strings.Contains(k, "@") }
		s := map[string]any{"type": "object", "properties": map[string]any{"alice@x.test": map[string]any{"type": "string"}}}
		if got := SanitizeSchema(s, 1, keep); !reflect.DeepEqual(got, map[string]any{"type": "object"}) {
			t.Errorf("got %v, want a bare object schema", got)
		}
	})
	t.Run("prop cap", func(t *testing.T) {
		props := map[string]any{}
		for i := range MaxInferProps + 1 {
			props["k"+strconv.Itoa(i)] = map[string]any{"type": "string"}
		}
		if got := SanitizeSchema(map[string]any{"type": "object", "properties": props}, 1, nil); !reflect.DeepEqual(got, map[string]any{"type": "object"}) {
			t.Errorf("got %v, want a bare object schema", got)
		}
	})
	t.Run("depth cap", func(t *testing.T) {
		got := SanitizeSchema(nestedSchema(100, map[string]any{"type": "string"}), 1, nil)
		if d := schemaDepth(got); d != maxSchemaDepth {
			t.Errorf("depth = %d, want %d", d, maxSchemaDepth)
		}
	})
	t.Run("nil", func(t *testing.T) {
		if got := SanitizeSchema(nil, 1, nil); len(got) != 0 {
			t.Errorf("got %v, want {}", got)
		}
	})
}
