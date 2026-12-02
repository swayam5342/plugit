package ingest_test

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/swayam5342/plugit/internal/ingest"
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

// leaves calls fn with the index path of every non-struct field of t,
// recursing into struct fields, and fails on a field that can't be part of
// the cache key: unexported, or tagged json:"-".
func leaves(t *testing.T, typ reflect.Type, prefix []int, fn func(name string, index []int, f reflect.StructField)) {
	t.Helper()
	for i := range typ.NumField() {
		f := typ.Field(i)
		index := append(append([]int(nil), prefix...), i)
		switch {
		case !f.IsExported():
			t.Errorf("%s.%s is unexported: encoding/json skips it, so it can't change the cache key", typ.Name(), f.Name)
		case f.Tag.Get("json") == "-":
			t.Errorf(`%s.%s is tagged json:"-": it would never reach the child or the cache key`, typ.Name(), f.Name)
		case f.Type.Kind() == reflect.Struct:
			leaves(t, f.Type, index, fn)
		default:
			fn(typ.Name()+"."+f.Name, index, f)
		}
	}
}

// Every field of Request (and, recursively, Options) changes the request's
// SHA256, so a new parse input busts the manifest cache with no other edit.
func TestRequestEveryFieldChangesKey(t *testing.T) {
	zero := ingest.Request{}.SHA256()
	seen := map[string]string{zero: "the zero Request"}
	leaves(t, reflect.TypeFor[ingest.Request](), nil, func(name string, index []int, f reflect.StructField) {
		v, ok := nonZero(f.Type)
		if !ok {
			t.Errorf("%s has type %s, which encoding/json can't encode", name, f.Type)
			return
		}
		var r ingest.Request
		reflect.ValueOf(&r).Elem().FieldByIndex(index).Set(v)
		sum := r.SHA256()
		if prev, dup := seen[sum]; dup {
			t.Errorf("setting %s gives the same SHA256 as %s", name, prev)
		}
		seen[sum] = name
	})
	if len(seen) < 3 {
		t.Fatalf("walked only %d fields", len(seen)-1)
	}
}

func TestRequestCanonicalStable(t *testing.T) {
	rf := func(m map[string]map[string][]string) ingest.Request {
		return ingest.Request{Format: "graphql-sdl", Options: ingest.Options{Prefix: "gh", ResponseFields: m}}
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
