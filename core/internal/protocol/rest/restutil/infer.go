package restutil

import (
	"encoding/json"
	"strings"
)

// MaxInferProps caps the properties kept on one object schema; a wider
// object becomes a bare {"type":"object"}.
const MaxInferProps = 100

// maxSchemaDepth caps how deep the schema helpers recurse.
const maxSchemaDepth = 12

// schemaTypes are the JSON Schema type names SanitizeSchema keeps.
var schemaTypes = map[string]bool{
	"string": true, "number": true, "integer": true, "boolean": true,
	"object": true, "array": true, "null": true,
}

// InferSchema builds a JSON Schema from an example value. It records types
// only, never a value, and nothing is required: an example shows what can be
// sent, not what must be. keep filters object keys (nil keeps all); an
// object with a rejected key or more than MaxInferProps keys becomes a bare
// {"type":"object"}. Pass depth 1 at the top. Decode numbers with
// json.Decoder.UseNumber: a float64 comes out as {}.
func InferSchema(v any, depth int, keep func(string) bool) map[string]any {
	if depth > maxSchemaDepth {
		return map[string]any{}
	}
	switch x := v.(type) {
	case bool:
		return map[string]any{"type": "boolean"}
	case json.Number:
		if strings.ContainsAny(x.String(), ".eE") {
			return map[string]any{"type": "number"}
		}
		return map[string]any{"type": "integer"}
	case string:
		return map[string]any{"type": "string"}
	case []any:
		s := map[string]any{"type": "array"}
		if len(x) > 0 {
			s["items"] = InferSchema(x[0], depth+1, keep)
		}
		return s
	case map[string]any:
		if !keysOK(x, keep) {
			return map[string]any{"type": "object"}
		}
		props := make(map[string]any, len(x))
		for k, e := range x {
			props[k] = InferSchema(e, depth+1, keep)
		}
		return map[string]any{"type": "object", "properties": props}
	}
	return map[string]any{}
}

// MergeSchema combines two inferred schemas for the same location. Equal
// types merge (object properties are united, array items merged); different
// or missing types give {}, which accepts anything, except that integer and
// number give number. A bare object (one whose keys were capped or rejected)
// stays bare. A sub-tree on one side only is passed through SanitizeSchema, so
// the result is always depth-capped, value-free and a deep copy that shares
// no map with either input.
func MergeSchema(a, b map[string]any) map[string]any {
	return mergeSchema(a, b, 1)
}

func mergeSchema(a, b map[string]any, depth int) map[string]any {
	ta, _ := a["type"].(string)
	tb, _ := b["type"].(string)
	if depth > maxSchemaDepth {
		return map[string]any{}
	}
	if (ta == "integer" && tb == "number") || (ta == "number" && tb == "integer") {
		return map[string]any{"type": "number"}
	}
	if ta == "" || ta != tb {
		return map[string]any{}
	}
	switch ta {
	case "object":
		pa, okA := a["properties"].(map[string]any)
		pb, okB := b["properties"].(map[string]any)
		if !okA || !okB {
			return map[string]any{"type": "object"}
		}
		props := make(map[string]any, len(pa)+len(pb))
		for k, v := range pa {
			if w, ok := pb[k]; ok {
				props[k] = mergeSchema(asSchema(v), asSchema(w), depth+1)
			} else {
				props[k] = SanitizeSchema(asSchema(v), depth+1, nil)
			}
		}
		for k, w := range pb {
			if _, ok := pa[k]; !ok {
				props[k] = SanitizeSchema(asSchema(w), depth+1, nil)
			}
		}
		if len(props) > MaxInferProps {
			return map[string]any{"type": "object"}
		}
		return map[string]any{"type": "object", "properties": props}
	case "array":
		s := map[string]any{"type": "array"}
		ia, okA := a["items"].(map[string]any)
		ib, okB := b["items"].(map[string]any)
		switch {
		case okA && okB:
			s["items"] = mergeSchema(ia, ib, depth+1)
		case okA:
			s["items"] = SanitizeSchema(ia, depth+1, nil)
		case okB:
			s["items"] = SanitizeSchema(ib, depth+1, nil)
		}
		return s
	}
	s := map[string]any{"type": ta}
	if a["format"] == "binary" && b["format"] == "binary" {
		s["format"] = "binary"
	}
	return s
}

// SanitizeSchema rebuilds an untrusted schema keeping only type (a JSON
// Schema type name), properties, items and format "binary", so no enum,
// example, default, const, description or other value-bearing key survives.
// keep and MaxInferProps apply to property names as in InferSchema. Pass
// depth 1 at the top.
func SanitizeSchema(s map[string]any, depth int, keep func(string) bool) map[string]any {
	out := map[string]any{}
	if depth > maxSchemaDepth {
		return out
	}
	if t, ok := s["type"].(string); ok && schemaTypes[t] {
		out["type"] = t
	}
	if s["format"] == "binary" {
		out["format"] = "binary"
	}
	if p, ok := s["properties"].(map[string]any); ok {
		if !keysOK(p, keep) {
			return map[string]any{"type": "object"}
		}
		props := make(map[string]any, len(p))
		for k, v := range p {
			props[k] = SanitizeSchema(asSchema(v), depth+1, keep)
		}
		out["properties"] = props
	}
	if it, ok := s["items"].(map[string]any); ok {
		out["items"] = SanitizeSchema(it, depth+1, keep)
	}
	return out
}

// keysOK reports whether m is within MaxInferProps and keep accepts every key.
func keysOK(m map[string]any, keep func(string) bool) bool {
	if len(m) > MaxInferProps {
		return false
	}
	if keep != nil {
		for k := range m {
			if !keep(k) {
				return false
			}
		}
	}
	return true
}

// asSchema returns v as a schema map, or nil when it isn't one.
func asSchema(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}
