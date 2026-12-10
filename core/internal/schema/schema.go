// Package schema turns a tool's raw parameters and body into the argument
// set the model sees, and builds the MCP input schema from it (SPEC §3.5
// rules 3, 6 and 7). It is pure.
//
//   - Forbidden headers (auth, cookies, hop-by-hop, Host, X-Forwarded-*,
//     Content-Length, Content-Type, ...) are removed: the model never sets
//     them.
//   - Fixed parameters stay in Params (so the proxy can inject them) but are
//     Hidden and never appear in the input schema.
//   - Object JSON bodies are flattened into InBody parameters. A field that
//     collides becomes body_<name>; if that collides too, the whole body is
//     nested under one InBodyRoot parameter instead. Fields are never
//     dropped; fixed fields of a nested body stay Hidden InBody params and
//     are cut from the nested schema.
//   - Model-facing names are sanitized to [A-Za-z0-9_.-] (<= 64 bytes) and
//     unique case-insensitively; UpstreamName keeps the original.
package schema

import (
	"encoding/json"
	"maps"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/swayam5342/plugit/core/model"
)

// Options configures Prepare.
type Options struct {
	Fixed []string
}

const maxPropName = 64

var forbiddenHeaders = map[string]bool{
	"authorization": true, "cookie": true, "host": true, "forwarded": true,
	"content-length": true, "content-type": true, "transfer-encoding": true,
	"connection": true, "keep-alive": true, "te": true, "trailer": true, "upgrade": true,
}

// IsForbiddenHeader reports whether a header may never be a tool parameter.
func IsForbiddenHeader(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return forbiddenHeaders[n] || strings.HasPrefix(n, "proxy-") || strings.HasPrefix(n, "x-forwarded-")
}

// Prepare returns a copy of t with its final parameter list. t is not
// modified. It is idempotent: preparing a prepared tool with the same
// Options returns it unchanged.
func Prepare(t model.Tool, opts Options) model.Tool {
	out := t
	out.Params = nil
	out.Issues = slices.Clone(t.Issues)
	if t.HTTP != nil {
		h := *t.HTTP
		out.HTTP = &h
		if t.HTTP.Body != nil {
			b := *t.HTTP.Body
			out.HTTP.Body = &b
		}
	}

	fx := fixedSet(opts.Fixed)
	ns := newNamespace()

	kept := make([]model.Param, 0, len(t.Params))
	for _, p := range t.Params {
		if p.Bind.In == model.InHeader && IsForbiddenHeader(p.Bind.Upstream) {
			continue
		}
		kept = append(kept, p)
	}
	order := make([]int, len(kept))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return kept[order[a]].Bind.In < kept[order[b]].Bind.In })
	for _, i := range order {
		p := &kept[i]
		if fx.has(p.Bind.Upstream, p.Bind.In) {
			p.Hidden, p.Name = true, p.Bind.Upstream
			continue
		}
		p.Hidden = false
		switch p.Bind.In { // a prepared tool's body: named as bodyParams names it
		case model.InBodyRoot:
			p.Name = ns.claimExact("body", "body_payload")
			continue
		case model.InBody:
			if name, ok := ns.claimBodyField(sanitize(p.Bind.Upstream)); ok {
				p.Name = name
				continue
			}
		}
		p.Name = ns.claim(sanitize(p.Bind.Upstream), p.Bind.In)
	}
	out.Params = kept

	// A prepared tool's body is already flattened: doing it again would
	// collide with the renamed fields and nest the body, hidden fields and
	// all, as one visible argument.
	flattened := slices.ContainsFunc(t.Params, func(p model.Param) bool {
		return p.Bind.In == model.InBody || p.Bind.In == model.InBodyRoot
	})
	if t.HTTP != nil && t.HTTP.Body != nil && !flattened {
		out.Params = append(out.Params, bodyParams(&out, fx, ns)...)
	}
	return out
}

func bodyParams(t *model.Tool, fx fixed, ns *namespace) []model.Param {
	sch := decode(t.HTTP.Body.Schema)
	nested := t.HTTP.Body.Schema
	var hidden []model.Param
	if props, required, ok := flattenable(sch); ok {
		trial := ns.clone()
		var fields []model.Param
		collided := false
		for _, k := range slices.Sorted(maps.Keys(props)) {
			f := model.Param{
				Bind:     model.Binding{Upstream: k, In: model.InBody},
				Required: t.HTTP.Body.Required && required[k],
				Schema:   MustJSON(props[k]),
			}
			if fx.has(k, model.InBody) {
				f.Hidden, f.Name = true, k
				fields = append(fields, f)
				continue
			}
			name, ok := trial.claimBodyField(sanitize(k))
			if !ok {
				collided = true
				continue // keep going: every fixed field must be collected
			}
			f.Name = name
			fields = append(fields, f)
		}
		if !collided {
			*ns = *trial
			return fields
		}
		t.Issues = append(t.Issues, model.Issue{
			Kind:   model.IssueBodyNested,
			Detail: "request body nested under one parameter: flattening its fields would collide with other parameter names",
		})
		// Fixed fields stay hidden body params and leave the nested schema.
		hidden = slices.DeleteFunc(fields, func(f model.Param) bool { return !f.Hidden })
		if len(hidden) > 0 {
			for _, f := range hidden {
				delete(props, f.Bind.Upstream)
			}
			var req []any
			for _, r := range slices.Sorted(maps.Keys(required)) {
				if !fx.has(r, model.InBody) {
					req = append(req, r)
				}
			}
			delete(sch, "required")
			if len(req) > 0 {
				sch["required"] = req
			}
			nested = MustJSON(sch)
		}
	}

	name := ns.claimExact("body", "body_payload")
	return append(hidden, model.Param{
		Name:     name,
		Bind:     model.Binding{In: model.InBodyRoot},
		Required: t.HTTP.Body.Required,
		Schema:   nested,
	})
}

// flattenable reports whether a body schema is a plain object whose fields
// can become top-level parameters without losing anything.
func flattenable(s map[string]any) (map[string]any, map[string]bool, bool) {
	if typ, has := s["type"]; has && typ != "object" {
		return nil, nil, false
	}
	for _, k := range []string{"allOf", "oneOf", "anyOf", "not", "patternProperties", "if"} {
		if _, has := s[k]; has {
			return nil, nil, false
		}
	}
	if ap, has := s["additionalProperties"]; has && ap != false {
		return nil, nil, false
	}
	props, _ := s["properties"].(map[string]any)
	if len(props) == 0 {
		return nil, nil, false
	}
	required := map[string]bool{}
	if list, ok := s["required"].([]any); ok {
		for _, r := range list {
			if rs, ok := r.(string); ok {
				required[rs] = true
			}
		}
	}
	return props, required, true
}

// InputSchema builds the MCP input schema from t's visible parameters.
// Unknown arguments are rejected (additionalProperties: false).
func InputSchema(t model.Tool) json.RawMessage {
	props := map[string]any{}
	var required []string
	for _, p := range t.Params {
		if p.Hidden {
			continue
		}
		s := decode(p.Schema)
		if p.Desc != "" {
			if _, has := s["description"]; !has {
				s["description"] = p.Desc
			}
		}
		props[p.Name] = s
		if p.Required {
			required = append(required, p.Name)
		}
	}
	out := map[string]any{"type": "object", "properties": props, "additionalProperties": false}
	if len(required) > 0 {
		out["required"] = required
	}
	return MustJSON(out)
}

type namespace struct {
	used map[string]model.Location
}

func newNamespace() *namespace { return &namespace{used: map[string]model.Location{}} }

func (n *namespace) clone() *namespace {
	c := newNamespace()
	maps.Copy(c.used, n.used)
	return c
}

func (n *namespace) free(name string) bool {
	_, taken := n.used[strings.ToLower(name)]
	return !taken
}

func (n *namespace) take(name string, in model.Location) string {
	n.used[strings.ToLower(name)] = in
	return name
}

// claim picks a name for a path/query/header param. A clash with another
// location gets a location prefix ("query_id"); anything still clashing
// gets a numeric suffix.
func (n *namespace) claim(base string, in model.Location) string {
	if n.free(base) {
		return n.take(base, in)
	}
	if owner := n.used[strings.ToLower(base)]; owner != in {
		base = sanitize(in.String() + "_" + base)
		if n.free(base) {
			return n.take(base, in)
		}
	}
	return n.take(n.suffixed(base), in)
}

// claimBodyField tries the field name, then body_<name>.
func (n *namespace) claimBodyField(base string) (string, bool) {
	for _, cand := range []string{base, sanitize("body_" + base)} {
		if n.free(cand) {
			return n.take(cand, model.InBody), true
		}
	}
	return "", false
}

// claimExact tries each name in turn, then suffixes the last one.
func (n *namespace) claimExact(names ...string) string {
	for _, c := range names {
		if n.free(c) {
			return n.take(c, model.InBodyRoot)
		}
	}
	return n.take(n.suffixed(names[len(names)-1]), model.InBodyRoot)
}

func (n *namespace) suffixed(base string) string {
	for i := 2; ; i++ {
		s := "_" + strconv.Itoa(i)
		cand := truncate(base, maxPropName-len(s)) + s
		if n.free(cand) {
			return cand
		}
	}
}

// sanitize maps a parameter name onto [A-Za-z0-9_.-], collapsing and
// trimming '_', capped at 64 bytes.
func sanitize(s string) string {
	var b strings.Builder
	last := false
	for _, r := range s {
		ok := r == '-' || r == '.' || ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || ('0' <= r && r <= '9')
		if !ok {
			if !last {
				b.WriteByte('_')
			}
			last = true
			continue
		}
		b.WriteRune(r)
		last = false
	}
	out := strings.Trim(b.String(), "_")
	if out == "" {
		out = "param"
	}
	return truncate(out, maxPropName)
}

func truncate(s string, n int) string {
	if len(s) > n {
		s = strings.TrimRight(s[:n], "_")
	}
	return s
}

type fixed struct {
	exact map[string]bool
	lower map[string]bool
}

func fixedSet(names []string) fixed {
	f := fixed{exact: map[string]bool{}, lower: map[string]bool{}}
	for _, n := range names {
		f.exact[n] = true
		f.lower[strings.ToLower(n)] = true
	}
	return f
}

func (f fixed) has(name string, in model.Location) bool {
	if in == model.InHeader {
		return f.lower[strings.ToLower(name)]
	}
	return f.exact[name]
}

func decode(raw json.RawMessage) map[string]any {
	m := map[string]any{}
	if len(raw) == 0 {
		return m
	}
	if err := json.Unmarshal(raw, &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// MustJSON encodes v. Callers pass values that came from json.Unmarshal or
// were built from plain maps, slices and scalars, so encoding cannot fail; a
// permissive {} is the fallback rather than a panic. Encoding a map sorts its
// keys, so the output is deterministic.
func MustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return b
}
