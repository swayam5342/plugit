package ingest_test

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/swayam5342/plugit/core/internal/ingest"
)

// nonZero returns a non-zero value of t that stays non-empty after
// Canonical drops empty maps and slices. ok is false for a kind
// encoding/json can't encode (func, chan, complex, an interface other than
// any), which must never be part of a parse request.
func nonZero(t reflect.Type) (v reflect.Value, ok bool) {
	v = reflect.New(t).Elem()
	switch t.Kind() {
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1.5)
	case reflect.Interface:
		if t.NumMethod() != 0 {
			return v, false
		}
		v.Set(reflect.ValueOf("x"))
	case reflect.Pointer:
		e, ok := nonZero(t.Elem())
		if !ok {
			return v, false
		}
		v.Set(reflect.New(t.Elem()))
		v.Elem().Set(e)
	case reflect.Slice:
		e, ok := nonZero(t.Elem())
		if !ok {
			return v, false
		}
		v.Set(reflect.Append(reflect.MakeSlice(t, 0, 1), e))
	case reflect.Map:
		k, okK := nonZero(t.Key())
		e, okE := nonZero(t.Elem())
		if !okK || !okE {
			return v, false
		}
		v.Set(reflect.MakeMap(t))
		v.SetMapIndex(k, e)
	case reflect.Struct:
		for i := range t.NumField() {
			if !t.Field(i).IsExported() {
				return v, false
			}
			f, ok := nonZero(t.Field(i).Type)
			if !ok {
				return v, false
			}
			v.Field(i).Set(f)
		}
	default: // func, chan, complex, unsafe pointer, array
		return v, false
	}
	return v, true
}

// leaves calls fn for every non-struct value reachable from typ through
// struct fields and pointer, slice and map elements, with build, which wraps
// a value for that spot into a typ value (one element in each container on
// the way, other fields zero). It reports through bad a field that can't be
// part of the cache key: unexported, or tagged json:"-".
func leaves(typ reflect.Type, name string, build func(reflect.Value) reflect.Value, fn func(name string, leaf reflect.Type, build func(reflect.Value) reflect.Value), bad func(string)) {
	switch typ.Kind() {
	case reflect.Struct:
		for i := range typ.NumField() {
			f := typ.Field(i)
			switch {
			case !f.IsExported():
				bad(name + "." + f.Name + " is unexported: encoding/json skips it, so it can't change the cache key")
			case f.Tag.Get("json") == "-":
				bad(name + "." + f.Name + ` is tagged json:"-": it would never reach the child or the cache key`)
			default:
				leaves(f.Type, name+"."+f.Name, func(v reflect.Value) reflect.Value {
					s := reflect.New(typ).Elem()
					s.Field(i).Set(v)
					return build(s)
				}, fn, bad)
			}
		}
	case reflect.Pointer:
		leaves(typ.Elem(), name, func(v reflect.Value) reflect.Value {
			p := reflect.New(typ.Elem())
			p.Elem().Set(v)
			return build(p)
		}, fn, bad)
	case reflect.Slice:
		leaves(typ.Elem(), name+"[]", func(v reflect.Value) reflect.Value {
			return build(reflect.Append(reflect.MakeSlice(typ, 0, 1), v))
		}, fn, bad)
	case reflect.Map:
		k, ok := nonZero(typ.Key())
		if !ok {
			bad(name + " has map key type " + typ.Key().String() + ", which encoding/json can't encode")
			return
		}
		leaves(typ.Elem(), name+"[k]", func(v reflect.Value) reflect.Value {
			m := reflect.MakeMap(typ)
			m.SetMapIndex(k, v)
			return build(m)
		}, fn, bad)
	default:
		fn(name, typ, build)
	}
}

// leaves reaches struct fields inside pointer, slice and map elements, and
// flags a bad field there too.
func TestLeavesDescendsIntoElements(t *testing.T) {
	type inner struct {
		C string
		d string //nolint:unused // the unexported field leaves must flag
		E string `json:"-"`
	}
	type outer struct {
		A []struct{ B *inner }
		M map[string]struct{ D int }
	}
	var names, problems []string
	leaves(reflect.TypeFor[outer](), "outer", func(v reflect.Value) reflect.Value { return v },
		func(name string, _ reflect.Type, _ func(reflect.Value) reflect.Value) { names = append(names, name) },
		func(p string) { problems = append(problems, p) })
	if want := []string{"outer.A[].B.C", "outer.M[k].D"}; !slices.Equal(names, want) {
		t.Errorf("leaves = %q, want %q", names, want)
	}
	if len(problems) != 2 || !strings.Contains(problems[0], "outer.A[].B.d is unexported") || !strings.Contains(problems[1], "outer.A[].B.E is tagged") {
		t.Errorf("problems = %q, want the unexported d and the json:\"-\" E", problems)
	}
}

// Every field of Request (and, recursively, Options and any element struct)
// changes the request's SHA256, so a new parse input busts the manifest
// cache with no other edit. Canonical never errors or returns nil.
func TestRequestEveryFieldChangesKey(t *testing.T) {
	if b, err := (ingest.Request{}).Canonical(); err != nil || b == nil {
		t.Fatalf("the zero Request's Canonical = %q, %v", b, err)
	}
	zero, err := ingest.Request{}.SHA256()
	if err != nil {
		t.Fatalf("the zero Request's SHA256: %v", err)
	}
	seen := map[string]string{zero: "the zero Request"}
	leaves(reflect.TypeFor[ingest.Request](), "Request", func(v reflect.Value) reflect.Value { return v },
		func(name string, leaf reflect.Type, build func(reflect.Value) reflect.Value) {
			v, ok := nonZero(leaf)
			if !ok {
				t.Errorf("%s has type %s, which encoding/json can't encode", name, leaf)
				return
			}
			r := build(v).Interface().(ingest.Request)
			if b, err := r.Canonical(); err != nil || b == nil {
				t.Errorf("setting %s gives Canonical = %q, %v", name, b, err)
			}
			sum, err := r.SHA256()
			if err != nil {
				t.Errorf("setting %s: SHA256: %v", name, err)
				return
			}
			if prev, dup := seen[sum]; dup {
				t.Errorf("setting %s gives the same SHA256 as %s", name, prev)
			}
			seen[sum] = name
		}, func(p string) { t.Error(p) })
	if len(seen) < 3 {
		t.Fatalf("walked only %d fields", len(seen)-1)
	}
}

func TestRequestCanonicalStable(t *testing.T) {
	rf := func(m map[string]map[string][]string) canon {
		return canon{t, ingest.Request{Format: "graphql-sdl", Options: ingest.Options{Prefix: "gh", ResponseFields: m}}}
	}

	a := map[string]map[string][]string{}
	a["ts1"] = map[string][]string{"query a": {"id"}, "query b": {"name"}}
	a["ts2"] = map[string][]string{"query c": {"x"}}
	b := map[string]map[string][]string{}
	b["ts2"] = map[string][]string{"query c": {"x"}}
	b["ts1"] = map[string][]string{"query b": {"name"}, "query a": {"id"}}
	if x, y := rf(a).Canonical(), rf(b).Canonical(); !bytes.Equal(x, y) {
		t.Errorf("map insertion order changed the output:\n%s\n%s", x, y)
	}

	empty := rf(nil).Canonical()
	for name, m := range map[string]map[string]map[string][]string{
		"{}":              {},
		`{"ts":{}}`:       {"ts": {}},
		`{"ts":{"k":[]}}`: {"ts": {"k": {}}},
	} {
		if got := rf(m).Canonical(); !bytes.Equal(got, empty) {
			t.Errorf("%s: %s, want %s (the same as nil)", name, got, empty)
		}
	}
	if bytes.Equal(rf(a).Canonical(), empty) {
		t.Error("non-empty response fields gave the empty output")
	}

	first := rf(a).Canonical()
	for range 100 {
		if got := rf(a).Canonical(); !bytes.Equal(got, first) {
			t.Fatalf("output changed between runs:\n%s\n%s", got, first)
		}
	}
}

// canon wraps a Request so a test can call Canonical inline, failing on error.
type canon struct {
	t *testing.T
	r ingest.Request
}

func (c canon) Canonical() []byte {
	c.t.Helper()
	b, err := c.r.Canonical()
	if err != nil {
		c.t.Fatalf("Canonical: %v", err)
	}
	return b
}
