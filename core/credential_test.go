package core

import (
	"context"
	"reflect"
	"testing"

	"github.com/swayam5342/plugit/core/internal/invoke"
)

// Credential.invoke copies field by field: Credential's exported fields
// must be invoke.Credential's, in order, with the same types, so a field
// added to one can't be silently dropped.
func TestCredentialFields(t *testing.T) {
	pub, in := reflect.TypeFor[Credential](), reflect.TypeFor[invoke.Credential]()
	var names []string
	for i := range pub.NumField() {
		if f := pub.Field(i); f.IsExported() {
			names = append(names, f.Name)
		}
	}
	if len(names) != in.NumField() {
		t.Fatalf("Credential has %d exported fields, invoke.Credential %d", len(names), in.NumField())
	}
	for i, name := range names {
		pf, _ := pub.FieldByName(name)
		if f := in.Field(i); f.Name != name || f.Type != pf.Type {
			t.Errorf("field %d: Credential.%s %v, invoke.Credential.%s %v", i, name, pf.Type, f.Name, f.Type)
		}
	}
	tok := func(context.Context) (string, error) { return "t", nil }
	c := Credential{Type: "header", Header: "X-Key", Param: "p", Secret: "s", Token: tok, Unauthorized: func() {}, ExtraSecrets: []string{"e"}}
	ic := c.invoke()
	if ic.Type != c.Type || ic.Header != c.Header || ic.Param != c.Param || ic.Secret != c.Secret || ic.Token == nil ||
		ic.Unauthorized == nil || len(ic.ExtraSecrets) != 1 || ic.ExtraSecrets[0] != "e" {
		t.Errorf("invoke() = %+v", ic)
	}
}

type countingCreds struct{ n *int }

func (c countingCreds) Credential(context.Context) (Credential, error) {
	*c.n++
	return Credential{Type: "bearer", Secret: "test-token-123"}, nil
}

// A bad fixed param is refused before the credential source is asked
// (config refuses it before resolving any secret).
func TestFixedCheckedBeforeCredential(t *testing.T) {
	calls := 0
	cfg := restServer(t)
	cfg.Credentials = countingCreds{&calls}
	cfg.Fixed = []Fixed{{Name: "Cookie", In: "header", Value: "a=b"}}
	if _, _, err := build(t.Context(), cfg); err == nil || calls != 0 {
		t.Errorf("build = %v after %d credential calls, want refused before any", err, calls)
	}
	cfg.Fixed = nil
	if _, _, err := build(t.Context(), cfg); err != nil || calls != 1 {
		t.Errorf("build = %v after %d credential calls, want 1", err, calls)
	}
}

// Close releases what the source opened for the credential, once per call,
// and is safe on a Credential that opened nothing.
func TestCredentialClose(t *testing.T) {
	n := 0
	Credential{release: func() { n++ }}.Close()
	Credential{}.Close()
	if n != 1 {
		t.Errorf("release ran %d times, want 1", n)
	}
}
