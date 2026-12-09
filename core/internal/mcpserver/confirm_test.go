package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/swayam5342/plugit/core/internal/invoke"
	"github.com/swayam5342/plugit/core/internal/policy"
	"github.com/swayam5342/plugit/core/internal/protocol/graphql"
	"github.com/swayam5342/plugit/core/internal/protocol/rest"
	"github.com/swayam5342/plugit/core/model"
)

var createPetBody = tool("POST /pets", "createPet",
	model.Param{Name: "name", Bind: model.Binding{Upstream: "name", In: model.InBody}, Schema: json.RawMessage(`{"type":"string"}`)},
	model.Param{Name: "api_token", Bind: model.Binding{Upstream: "api_token", In: model.InBody}, Schema: json.RawMessage(`{"type":"string"}`)},
)

type elicitor struct {
	asked   atomic.Int32
	message atomic.Value
	answer  func() (*mcp.ElicitResult, error)
}

func (e *elicitor) opts() *mcp.ClientOptions {
	return &mcp.ClientOptions{ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		e.asked.Add(1)
		e.message.Store(req.Params.Message)
		return e.answer()
	}}
}

func accept(confirm any) func() (*mcp.ElicitResult, error) {
	return func() (*mcp.ElicitResult, error) {
		content := map[string]any{}
		if confirm != nil {
			content["confirm"] = confirm
		}
		return &mcp.ElicitResult{Action: "accept", Content: content}, nil
	}
}

func confirmRig(t *testing.T, e *elicitor, rec *recorded) *rig {
	t.Helper()
	cfg := Config{Tools: served(createPetBody), Mode: policy.ConfirmWrites,
		Cred: invoke.Credential{Type: "bearer", Secret: secret}}
	if rec != nil {
		cfg.Log = callLog(rec, "redacted", false)
	}
	return setupClient(t, cfg, nil, e.opts())
}

// confirm-writes asks the user through the client (MCP elicitation) and
// only calls the API when they accept (SPEC §3.7 step 2).
func TestConfirmViaElicitation(t *testing.T) {
	e := &elicitor{answer: accept(true)}
	r := confirmRig(t, e, nil)
	res, err := r.call(t, "createPet", map[string]any{"name": "rex", "api_token": "tok-not-real-1"})
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError || r.hits.Load() != 1 || e.asked.Load() != 1 {
		t.Fatalf("isError=%v hits=%d asked=%d text=%s", res.IsError, r.hits.Load(), e.asked.Load(), text(res))
	}
	msg, _ := e.message.Load().(string)
	for _, want := range []string{"createPet", "POST /pets", "rex"} {
		if !strings.Contains(msg, want) {
			t.Errorf("confirmation message missing %q:\n%s", want, msg)
		}
	}
	if strings.Contains(msg, "tok-not-real-1") || strings.Contains(msg, secret) {
		t.Errorf("confirmation message shows a secret:\n%s", msg)
	}
}

// The REST prompt is pinned byte for byte: routing it through
// Proto.Describe must not change a REST user's prompt.
func TestConfirmPromptREST(t *testing.T) {
	e := &elicitor{answer: func() (*mcp.ElicitResult, error) { return &mcp.ElicitResult{Action: "decline"}, nil }}
	r := confirmRig(t, e, nil)
	if _, err := r.call(t, "createPet", map[string]any{"name": "rex"}); err != nil {
		t.Fatal(err)
	}
	want := "plugit-test wants to call createPet (POST /pets, a write tool).\n\nArguments:\n{\n  \"name\": \"rex\"\n}\n\nAllow this call?"
	if msg, _ := e.message.Load().(string); msg != want {
		t.Errorf("REST prompt changed:\n got %q\nwant %q", msg, want)
	}
}

// REST Describe is exactly the OpKey's method and path for every tool of
// the pinned specs, so the prompt and the sync screen render REST as before.
func TestRESTDescribeIsKeyMethodPath(t *testing.T) {
	for _, file := range []string{"petstore3.json", "github.json.gz"} {
		m := restSpec(file)(t)
		for _, tl := range m.Tools {
			badge, target := rest.REST{}.Describe(tl)
			if badge != tl.Key.Method() || target != tl.Key.Path() {
				t.Errorf("%s %s: Describe = (%q, %q), want (%q, %q)", file, tl.Key, badge, target, tl.Key.Method(), tl.Key.Path())
			}
		}
	}
}

// A GraphQL write prompt names the operation type and root field; OpKey's
// Method and Path are empty for GraphQL keys, which once gave "( , a write
// tool)".
func TestConfirmPromptGraphQL(t *testing.T) {
	m := graphqlSpec("graphql-sdl/user.graphql")(t)
	var create model.Tool
	for _, tl := range m.Tools {
		if tl.Name == "createUser" {
			create = tl
		}
	}
	if create.GraphQL == nil {
		t.Fatal("no createUser mutation in the fixture")
	}
	e := &elicitor{answer: func() (*mcp.ElicitResult, error) { return &mcp.ElicitResult{Action: "decline"}, nil }}
	r := setupClient(t, Config{Tools: served(create), Mode: policy.ConfirmWrites, Proto: graphql.GraphQL{}}, nil, e.opts())
	if _, err := r.call(t, "createUser", map[string]any{"name": "ada"}); err != nil {
		t.Fatal(err)
	}
	msg, _ := e.message.Load().(string)
	if e.asked.Load() != 1 || !strings.Contains(msg, "(mutation createUser, a ") {
		t.Errorf("asked=%d, prompt %q; want it to name (mutation createUser, ...)", e.asked.Load(), msg)
	}
}

// A client that drops the field (accept, no content) counts as yes.
func TestConfirmAcceptWithoutContent(t *testing.T) {
	e := &elicitor{answer: accept(nil)}
	r := confirmRig(t, e, nil)
	if res, _ := r.call(t, "createPet", map[string]any{"name": "rex"}); res.IsError || r.hits.Load() != 1 {
		t.Errorf("isError=%v hits=%d", res.IsError, r.hits.Load())
	}
}

func TestConfirmRefusals(t *testing.T) {
	cases := map[string]struct {
		answer func() (*mcp.ElicitResult, error)
		want   string
	}{
		"declined":  {func() (*mcp.ElicitResult, error) { return &mcp.ElicitResult{Action: "decline"}, nil }, "declined"},
		"cancelled": {func() (*mcp.ElicitResult, error) { return &mcp.ElicitResult{Action: "cancel"}, nil }, "cancelled"},
		"unticked":  {accept(false), "declined"},
		"failed":    {func() (*mcp.ElicitResult, error) { return nil, errors.New("ui crashed") }, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := &elicitor{answer: tc.answer}
			rec := &recorded{}
			r := confirmRig(t, e, rec)
			res, err := r.call(t, "createPet", map[string]any{"name": "rex"})
			if r.hits.Load() != 0 {
				t.Fatalf("the API was called (hits=%d)", r.hits.Load())
			}
			if tc.want == "" {
				if err == nil && !res.IsError {
					t.Errorf("call succeeded: %s", text(res))
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !res.IsError || !strings.Contains(text(res), tc.want) {
				t.Errorf("isError=%v text=%s", res.IsError, text(res))
			}
			if c := rec.last(t); c.Outcome != OutcomeDenied {
				t.Errorf("recorded %+v", c)
			}
		})
	}
}

// Invalid arguments are refused before the user is bothered.
func TestConfirmValidatesFirst(t *testing.T) {
	e := &elicitor{answer: accept(true)}
	r := confirmRig(t, e, nil)
	res, _ := r.call(t, "createPet", map[string]any{"bogus": 1})
	if !res.IsError || e.asked.Load() != 0 || r.hits.Load() != 0 {
		t.Errorf("isError=%v asked=%d hits=%d", res.IsError, e.asked.Load(), r.hits.Load())
	}
}

// Read-only tools never ask, even in confirm-writes mode.
func TestReadsDontAsk(t *testing.T) {
	e := &elicitor{answer: accept(true)}
	r := setupClient(t, Config{Tools: served(listPets), Mode: policy.ConfirmWrites}, nil, e.opts())
	if res, _ := r.call(t, "listPets", map[string]any{}); res.IsError || e.asked.Load() != 0 {
		t.Errorf("isError=%v asked=%d", res.IsError, e.asked.Load())
	}
}

// Each New gets its own confirmation key: a requestState one server minted
// is refused by another serving the same tool with the same arguments (two
// tenants of one process must not confirm each other's calls). The client
// answers by hand, so it sees the input-required result and its state.
func TestConfirmStateNotSharedAcrossServers(t *testing.T) {
	opts := &mcp.ClientOptions{
		MultiRoundTrip: &mcp.MultiRoundTripOptions{Disabled: true},
		ElicitationHandler: func(context.Context, *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			return nil, errors.New("answered by hand")
		},
	}
	cfg := Config{Tools: served(createPetBody), Mode: policy.ConfirmWrites}
	a, b := setupClient(t, cfg, nil, opts), setupClient(t, cfg, nil, opts)
	args := map[string]any{"name": "rex"}
	yes := mcp.InputResponseMap{confirmID: &mcp.ElicitResult{Action: "accept", Content: map[string]any{"confirm": true}}}
	ask := func(r *rig) string {
		t.Helper()
		res, err := r.call(t, "createPet", args)
		if err != nil || !res.NeedsInput() || res.RequestState == "" {
			t.Fatalf("no confirmation asked: err=%v res=%+v", err, res)
		}
		return res.RequestState
	}
	answer := func(r *rig, state string) *mcp.CallToolResult {
		t.Helper()
		res, err := r.cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "createPet", Arguments: args, InputResponses: yes, RequestState: state})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}

	stA := ask(a)
	if res := answer(b, stA); !res.IsError || !strings.Contains(text(res), "doesn't match") || b.hits.Load() != 0 {
		t.Errorf("server B accepted server A's confirmation: isError=%v hits=%d %s", res.IsError, b.hits.Load(), text(res))
	}
	if res := answer(a, stA); res.IsError || a.hits.Load() != 1 {
		t.Errorf("server A refused its own confirmation: hits=%d %s", a.hits.Load(), text(res))
	}
}

// The answer is bound to the arguments it was given for, and expires.
func TestConfirmStateBinding(t *testing.T) {
	h := &handler{cfg: &Config{Now: time.Now}, tool: Tool{Tool: createPetBody}, key: []byte("0123456789abcdef0123456789abcdef")}
	args := map[string]any{"name": "rex"}
	st := h.state(time.Now(), args)
	if err := h.checkState(st, args); err != nil {
		t.Fatalf("valid state refused: %v", err)
	}
	if err := h.checkState(st, map[string]any{"name": "everything"}); err == nil {
		t.Error("state accepted for different arguments")
	}
	other := &handler{cfg: h.cfg, tool: Tool{Tool: listPets}, key: h.key}
	if err := other.checkState(st, args); err == nil {
		t.Error("state accepted for a different tool")
	}
	otherKey := &handler{cfg: h.cfg, tool: h.tool, key: []byte("fedcba9876543210fedcba9876543210")}
	if err := otherKey.checkState(st, args); err == nil {
		t.Error("state accepted by a handler with a different key (another server)")
	}
	for _, bad := range []string{"", "x", "1.abc", st + "x"} {
		if err := h.checkState(bad, args); err == nil {
			t.Errorf("state %q accepted", bad)
		}
	}
	old := h.state(time.Now().Add(-ConfirmTimeout-time.Minute), args)
	if err := h.checkState(old, args); err == nil || !strings.Contains(err.Error(), "expired") {
		t.Errorf("stale state: %v", err)
	}
}

// Clients on protocol versions before multi round-trip requests get a
// plain elicitation/create request (the SDK converts) and the same result.
func TestConfirmOlderProtocol(t *testing.T) {
	e := &elicitor{answer: accept(true)}
	cfg := Config{Tools: served(createPetBody), Mode: policy.ConfirmWrites}
	r := setupClientVersion(t, cfg, e.opts(), "2025-06-18")
	res, err := r.call(t, "createPet", map[string]any{"name": "rex"})
	if err != nil || res.IsError || r.hits.Load() != 1 || e.asked.Load() != 1 {
		t.Fatalf("err=%v isError=%v hits=%d asked=%d text=%s", err, res != nil && res.IsError, r.hits.Load(), e.asked.Load(), text(res))
	}
}

func TestConfirmStateSingleUse(t *testing.T) {
	h := &handler{cfg: &Config{Now: time.Now}, tool: Tool{Tool: createPetBody}, key: []byte("0123456789abcdef0123456789abcdef")}
	args := map[string]any{"name": "rex"}
	at := time.Now()
	first, second := h.state(at, args), h.state(at, args)
	if first == second {
		t.Fatal("two confirmations for the same arguments share a state")
	}
	if err := h.checkState(first, args); err != nil {
		t.Fatalf("valid state refused: %v", err)
	}
	if err := h.checkState(first, args); err == nil || !strings.Contains(err.Error(), "already used") {
		t.Errorf("replayed state: err = %v, want already used", err)
	}
	if err := h.checkState(second, args); err != nil {
		t.Errorf("the other confirmation was refused: %v", err)
	}
	third := h.state(at, args)
	if err := h.checkState(third, map[string]any{"name": "other"}); err == nil {
		t.Fatal("state accepted for different arguments")
	}
	if err := h.checkState(third, args); err != nil {
		t.Errorf("state spent by a failed check: %v", err)
	}
}

// Config.Now is the confirmation clock: an answer that comes back after
// ConfirmTimeout on that clock is refused and the call is not made.
func TestConfigNowDrivesConfirmExpiry(t *testing.T) {
	var clock atomic.Int64
	clock.Store(time.Date(2026, 11, 12, 18, 0, 0, 0, time.UTC).UnixNano())
	e := &elicitor{answer: func() (*mcp.ElicitResult, error) {
		clock.Add(int64(ConfirmTimeout + time.Minute))
		return accept(true)()
	}}
	cfg := Config{Tools: served(createPetBody), Mode: policy.ConfirmWrites,
		Now: func() time.Time { return time.Unix(0, clock.Load()) }}
	r := setupClient(t, cfg, nil, e.opts())
	res, err := r.call(t, "createPet", map[string]any{"name": "rex"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(text(res), "expired") || r.hits.Load() != 0 || e.asked.Load() != 1 {
		t.Errorf("isError=%v hits=%d asked=%d text=%s", res.IsError, r.hits.Load(), e.asked.Load(), text(res))
	}
}
