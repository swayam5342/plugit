package core

import (
	"reflect"
	"slices"
	"testing"

	"github.com/swayam5342/plugit/core/internal/curate"
	"github.com/swayam5342/plugit/core/model"
)

// Selection.curate copies every Override field into curate.Override (a
// dropped RateLimit would silently lift a limit). Every field is filled by
// reflection, so a field added later is covered or fails here loudly.
func TestCurateCopiesEveryOverrideField(t *testing.T) {
	ot, ct := reflect.TypeFor[Override](), reflect.TypeFor[curate.Override]()
	names := func(rt reflect.Type) []string {
		var out []string
		for f := range rt.Fields() {
			out = append(out, f.Name)
		}
		return out
	}
	if a, b := names(ot), names(ct); !slices.Equal(a, b) {
		t.Fatalf("Override fields %v, curate.Override fields %v: keep them the same, in order", a, b)
	}

	var o Override
	ov := reflect.ValueOf(&o).Elem()
	for i := range ov.NumField() {
		fill(t, ot.Field(i).Name, ov.Field(i))
	}
	key := model.NewOpKey("GET", "/pets")
	c := Selection{Tools: map[model.OpKey]Override{key: o}}.curate().Tools[key]
	cv := reflect.ValueOf(c)
	for i := range ov.NumField() {
		src, dst := ov.Field(i), cv.Field(i)
		same := reflect.DeepEqual(src.Interface(), dst.Interface())
		if src.Kind() == reflect.String && dst.Kind() == reflect.String {
			same = src.String() == dst.String() // Policy is a typed string
		}
		if !same {
			t.Errorf("curate.Override.%s = %v, want %v", ot.Field(i).Name, dst.Interface(), src.Interface())
		}
	}
}

// fill sets v to a non-zero value derived from name, or fails on a kind it
// doesn't know.
func fill(t *testing.T, name string, v reflect.Value) {
	t.Helper()
	switch v.Kind() {
	case reflect.String:
		v.SetString("v-" + name)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(int64(len(name)) + 1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(uint64(len(name)) + 1)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fill(t, name, s.Index(0))
		v.Set(s)
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k, e := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		fill(t, name+"-key", k)
		fill(t, name, e)
		m.SetMapIndex(k, e)
		v.Set(m)
	default:
		t.Fatalf("Override.%s: kind %v isn't filled: teach fill it", name, v.Kind())
	}
}

// Diff copies curate's renames into the facade's ManifestDiff, and Empty
// counts them.
func TestDiffCopiesRenamed(t *testing.T) {
	tl := func(path string) model.Tool {
		return model.Tool{Key: model.NewOpKey("GET", path), HTTP: &model.HTTPOp{Method: "GET", Path: path}}
	}
	old := &model.Manifest{Format: "har", Tools: []model.Tool{tl("/users/alice")}}
	updated := &model.Manifest{Format: "har", Tools: []model.Tool{tl("/users/{users_id}")}}
	want := curate.Diff(old, updated).Renamed
	d := Diff(old, updated)
	if len(want) != 1 || len(d.Renamed) != 1 || d.Renamed[0].From != want[0].From || d.Renamed[0].To != want[0].To {
		t.Errorf("facade Renamed = %v, curate %v", d.Renamed, want)
	}
	if d.Empty() || len(d.Added)+len(d.Removed) != 0 {
		t.Errorf("Empty = %v, added %v, removed %v", d.Empty(), d.Added, d.Removed)
	}
}
