package tui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
)

func tl(method, path, name string, tags ...string) model.Tool {
	return model.Tool{
		Key: model.NewOpKey(method, path), Name: name, Description: method + " " + path + " does things.",
		HTTP: &model.HTTPOp{Method: method, Path: path}, Tags: tags, Safety: model.SafetyForMethod(method),
		Params: []model.Param{{Name: "id", Bind: model.Binding{Upstream: "id", In: model.InQuery}, Schema: json.RawMessage(`{"type":"string"}`)}},
	}
}

func testTools() []model.Tool {
	return []model.Tool{
		tl("GET", "/pets", "pp_listPets", "pets"),
		tl("POST", "/pets", "pp_createPet", "pets"),
		tl("GET", "/pets/{id}", "pp_getPet", "pets"),
		tl("DELETE", "/pets/{id}", "pp_deletePet", "pets"),
		tl("GET", "/store/inventory", "pp_getInventory", "store"),
		tl("GET", "/health", "pp_health"),
	}
}

func newTest(selected ...string) *Picker {
	ts := config.Toolset{Tools: map[string]config.ToolOverride{}}
	for _, k := range selected {
		ts.Tools[k] = config.ToolOverride{}
	}
	p := NewPicker(PickerInput{API: "pets", Tools: testTools(), Prefix: "pp", Mode: "read-only", Selected: ts})
	p.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	return p
}

func key(s string) tea.KeyPressMsg {
	switch s {
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "backspace":
		return tea.KeyPressMsg{Code: tea.KeyBackspace}
	case "ctrl+u":
		return tea.KeyPressMsg{Code: 'u', Mod: tea.ModCtrl}
	}
	r := []rune(s)[0]
	return tea.KeyPressMsg{Code: r, Text: s}
}

// press sends keys; a multi-character string that isn't a key name is typed.
func press(p *Picker, keys ...string) tea.Cmd {
	var cmd tea.Cmd
	for _, k := range keys {
		switch k {
		case "space", "enter", "esc", "down", "up", "backspace", "ctrl+u":
			_, cmd = p.Update(key(k))
		default:
			for _, r := range k {
				_, cmd = p.Update(key(string(r)))
			}
		}
	}
	return cmd
}

// view is the screen as plain text.
func view(p *Picker) string { return ansi.Strip(p.View().Content) }

func isQuit(cmd tea.Cmd) bool {
	if cmd == nil {
		return false
	}
	_, ok := cmd().(tea.QuitMsg)
	return ok
}

// moveTo puts the cursor on the row whose text contains s.
func moveTo(t *testing.T, p *Picker, s string) {
	t.Helper()
	press(p, "g")
	for range 80 {
		if strings.Contains(p.currentRowText(), s) {
			return
		}
		press(p, "down")
	}
	t.Fatalf("no row containing %q:\n%s", s, view(p))
}

func selectedKeys(ts config.Toolset) []string {
	var out []string
	for k := range ts.Tools {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func TestPickerShowsGroupsAndBudget(t *testing.T) {
	p := newTest("GET /pets", "GET /pets/{id}")
	v := view(p)
	for _, want := range []string{"pets", "store", "(untagged)", "pp_listPets", "/pets/{id}", "2 tools", "≈", "read-only"} {
		if !strings.Contains(v, want) {
			t.Errorf("view missing %q:\n%s", want, v)
		}
	}
}

func TestPickerToggleAndSave(t *testing.T) {
	p := newTest("GET /pets")
	moveTo(t, p, "pp_getInventory")
	press(p, "space")
	if !strings.Contains(view(p), "2 tools") {
		t.Errorf("footer after toggle:\n%s", view(p))
	}
	moveTo(t, p, "pp_listPets")
	press(p, "space")
	cmd := press(p, "s")
	if !isQuit(cmd) {
		t.Fatal("s should save and quit")
	}
	ts, saved := p.Result()
	if !saved || !slices.Equal(selectedKeys(ts), []string{"GET /store/inventory"}) {
		t.Errorf("result = %v saved=%v", selectedKeys(ts), saved)
	}
}

func TestPickerGroupToggle(t *testing.T) {
	p := newTest()
	moveTo(t, p, "▾ pets")
	press(p, "space")
	ts, _ := p.Result()
	if got := selectedKeys(ts); len(got) != 4 {
		t.Errorf("group toggle selected %v", got)
	}
	press(p, "space")
	if ts, _ := p.Result(); len(ts.Tools) != 0 {
		t.Errorf("second group toggle left %v", selectedKeys(ts))
	}
	press(p, "enter")
	if strings.Contains(view(p), "pp_listPets") {
		t.Errorf("collapsed group still shows its tools:\n%s", view(p))
	}
}

// Selecting many tools at once (a group, a or n) recomputes once, not once
// per tool: per-tool recomputes froze the picker for seconds on GitHub's spec.
func TestPickerBulkSelectRecomputesOnce(t *testing.T) {
	lints := 0
	p := NewPicker(PickerInput{API: "pets", Tools: testTools(), Prefix: "pp", Mode: "read-only",
		Selected: config.Toolset{Tools: map[string]config.ToolOverride{}},
		Lint:     func(config.Toolset) []core.Finding { lints++; return nil }})
	p.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	moveTo(t, p, "▾ pets")
	for _, k := range []string{"space", "space", "a", "n"} {
		before := lints
		press(p, k)
		if got := lints - before; got != 1 {
			t.Errorf("%s: %d recomputes, want 1", k, got)
		}
	}
	if ts, _ := p.Result(); len(ts.Tools) != 0 {
		t.Errorf("n left %v selected", selectedKeys(ts))
	}
}

func TestPickerFilter(t *testing.T) {
	p := newTest()
	press(p, "/", "invent", "enter")
	v := view(p)
	if !strings.Contains(v, "pp_getInventory") || strings.Contains(v, "pp_listPets") {
		t.Errorf("filtered view:\n%s", v)
	}
	press(p, "a")
	if ts, _ := p.Result(); !slices.Equal(selectedKeys(ts), []string{"GET /store/inventory"}) {
		t.Errorf("select visible = %v", selectedKeys(ts))
	}
	press(p, "esc")
	if !strings.Contains(view(p), "pp_listPets") {
		t.Errorf("filter not cleared:\n%s", view(p))
	}
}

func TestPickerRenameAndDescribe(t *testing.T) {
	p := newTest("GET /pets")
	moveTo(t, p, "pp_listPets")
	press(p, "r", "ctrl+u", "list_pets", "enter")
	if !strings.Contains(view(p), "pp_list_pets") {
		t.Errorf("renamed row should show the prefixed name:\n%s", view(p))
	}
	press(p, "e", "ctrl+u", "List every pet.", "enter")
	ts, _ := p.Result()
	o := ts.Tools["GET /pets"]
	if o.Name != "list_pets" || o.Description != "List every pet." {
		t.Errorf("override = %+v", o)
	}

	press(p, "r", "ctrl+u", "bad name", "enter")
	if ts, _ := p.Result(); ts.Tools["GET /pets"].Name != "list_pets" {
		t.Errorf("invalid name accepted: %+v", ts.Tools["GET /pets"])
	}
	if !strings.Contains(view(p), "letters, digits") {
		t.Errorf("no validation message:\n%s", view(p))
	}
	press(p, "esc")

	press(p, "r", "ctrl+u", "enter")
	if ts, _ := p.Result(); ts.Tools["GET /pets"].Name != "" {
		t.Errorf("reset failed: %+v", ts.Tools["GET /pets"])
	}
}

func TestPickerDetailUsesProtocolDescribe(t *testing.T) {
	ts := config.Toolset{Tools: map[string]config.ToolOverride{}}
	p := NewPicker(PickerInput{
		API: "pets", Tools: testTools(), Prefix: "pp", Mode: "read-only", Selected: ts,
		Describe: func(model.Tool) (string, string) { return "QRY", "svc.v1/Get" },
	})
	p.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	moveTo(t, p, "pp_listPets")
	press(p, "i") // open the tool-detail screen
	v := view(p)
	if !strings.Contains(v, "QRY") || !strings.Contains(v, "svc.v1/Get") {
		t.Errorf("tool detail should show the protocol badge/target from Describe:\n%s", v)
	}
}

func TestPickerListUsesProtocolDescribe(t *testing.T) {
	ts := config.Toolset{Tools: map[string]config.ToolOverride{}}
	p := NewPicker(PickerInput{
		API: "pets", Tools: testTools(), Prefix: "pp", Mode: "read-only", Selected: ts,
		Describe: func(model.Tool) (string, string) { return "QRY", "svc.v1/Get" },
	})
	p.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	if v := view(p); !strings.Contains(v, "QRY") || !strings.Contains(v, "svc.v1/Get") {
		t.Errorf("picker list rows should show the protocol badge/target from Describe:\n%s", v)
	}
}

func TestPickerNameConflictBlocksSave(t *testing.T) {
	p := newTest("GET /pets", "GET /pets/{id}")
	moveTo(t, p, "pp_listPets")
	press(p, "r", "ctrl+u", "getPet", "enter")
	if isQuit(press(p, "s")) {
		t.Fatal("saved with a name conflict")
	}
	if !strings.Contains(view(p), "same name") {
		t.Errorf("conflict not shown:\n%s", view(p))
	}
}

func TestPickerPolicyCycle(t *testing.T) {
	p := newTest("POST /pets")
	moveTo(t, p, "pp_createPet")
	press(p, "p")
	if ts, _ := p.Result(); ts.Tools["POST /pets"].Policy != "confirm" {
		t.Errorf("policy = %q", ts.Tools["POST /pets"].Policy)
	}
	press(p, "p", "p", "p")
	if ts, _ := p.Result(); ts.Tools["POST /pets"].Policy != "" {
		t.Errorf("policy after full cycle = %q", ts.Tools["POST /pets"].Policy)
	}
}

// In read-only mode write tools can be saved but aren't offered, so they
// don't count toward the budget and are marked.
func TestPickerReadOnlyBudget(t *testing.T) {
	p := newTest("GET /pets")
	before := view(p)
	moveTo(t, p, "pp_createPet")
	press(p, "space")
	v := view(p)
	if !strings.Contains(v, "not offered") {
		t.Errorf("write tool not marked:\n%s", v)
	}
	if footer(before) == "" || tokensIn(footer(before)) != tokensIn(footer(v)) {
		t.Errorf("write tool changed the read-only budget: %q -> %q", footer(before), footer(v))
	}
}

func TestPickerModeKey(t *testing.T) {
	t.Run("cycles and offers writes", func(t *testing.T) {
		p := newTest("GET /pets", "POST /pets")
		if p.Mode() != "read-only" {
			t.Fatalf("start mode = %q", p.Mode())
		}
		if !strings.Contains(view(p), "not offered") {
			t.Fatalf("read-only should not offer the write:\n%s", view(p))
		}
		press(p, "m")
		if p.Mode() != "confirm-writes" {
			t.Fatalf("after m: %q, want confirm-writes", p.Mode())
		}
		v := view(p)
		if strings.Contains(v, "not offered") || !strings.Contains(v, "confirm-writes") || !strings.Contains(v, "unsaved") {
			t.Errorf("confirm-writes view wrong:\n%s", v)
		}
	})
	t.Run("full needs a second press", func(t *testing.T) {
		p := newTest("GET /pets")
		press(p, "m", "m")
		if p.Mode() != "confirm-writes" {
			t.Fatalf("one press past confirm-writes switched to %q without confirmation", p.Mode())
		}
		if !strings.Contains(view(p), "press m again") {
			t.Errorf("no warning before full:\n%s", view(p))
		}
		press(p, "m")
		if p.Mode() != "full" {
			t.Fatalf("second press: %q, want full", p.Mode())
		}
	})
	t.Run("any other key cancels the switch to full", func(t *testing.T) {
		p := newTest("GET /pets")
		press(p, "m", "m", "down", "m")
		if p.Mode() != "confirm-writes" {
			t.Fatalf("the pending switch survived another key: %q", p.Mode())
		}
	})
	t.Run("full back to read-only needs no confirmation", func(t *testing.T) {
		p := newTest("GET /pets")
		press(p, "m", "m", "m", "m")
		if p.Mode() != "read-only" {
			t.Fatalf("got %q, want read-only", p.Mode())
		}
	})
	t.Run("save carries the mode", func(t *testing.T) {
		p := newTest("GET /pets")
		press(p, "m", "s")
		if _, saved := p.Result(); !saved {
			t.Fatal("s did not save")
		}
		if got := p.Mode(); got != "confirm-writes" {
			t.Errorf("saved mode %q, want confirm-writes", got)
		}
	})
}

func footer(v string) string {
	for _, l := range strings.Split(v, "\n") {
		if strings.Contains(l, " tools ·") || strings.Contains(l, " tool ·") {
			return l
		}
	}
	return ""
}

func tokensIn(f string) string {
	i := strings.Index(f, "≈")
	if i < 0 {
		return ""
	}
	return strings.Fields(f[i:])[0]
}

func TestPickerQuit(t *testing.T) {
	p := newTest("GET /pets")
	if !isQuit(press(p, "q")) {
		t.Fatal("q without changes should quit")
	}
	if _, saved := p.Result(); saved {
		t.Error("quit counted as save")
	}

	p = newTest("GET /pets")
	press(p, "space")
	if isQuit(press(p, "q")) {
		t.Fatal("q with changes should ask first")
	}
	if !strings.Contains(view(p), "Discard") {
		t.Errorf("no discard prompt:\n%s", view(p))
	}
	press(p, "n")
	if isQuit(press(p, "q")) || !isQuit(press(p, "y")) {
		t.Error("discard prompt didn't work")
	}
}

// Spec text is untrusted: nothing in it may reach the terminal as a
// control sequence, even if it got past parsing.
func TestPickerNeverRendersControlCharacters(t *testing.T) {
	evil := tl("GET", "/x", "pp_x", "tag\x1b[2J")
	evil.Description = "desc\x1b]0;title\x07\u202e"
	p := NewPicker(PickerInput{API: "x", Tools: []model.Tool{evil}, Mode: "read-only"})
	p.Update(tea.WindowSizeMsg{Width: 100, Height: 20})
	for _, bad := range []string{"\x1b[2J", "\x1b]0;", "\x07", "\u202e"} {
		if strings.Contains(view(p), bad) {
			t.Errorf("view contains %q", bad)
		}
	}
}

// A small window still shows the cursor row and the footer.
func TestPickerScrolls(t *testing.T) {
	var many []model.Tool
	for i := range 60 {
		many = append(many, tl("GET", "/r"+string(rune('a'+i%26))+string(rune('a'+i/26)), "pp_r"+string(rune('a'+i%26))+string(rune('a'+i/26)), "t"))
	}
	p := NewPicker(PickerInput{API: "x", Tools: many, Mode: "read-only"})
	p.Update(tea.WindowSizeMsg{Width: 100, Height: 15})
	for range 40 {
		press(p, "down")
	}
	v := view(p)
	if lines := strings.Count(v, "\n") + 1; lines > 15 {
		t.Errorf("view has %d lines for a 15-line window", lines)
	}
	if !strings.Contains(v, p.currentRowText()) || footer(v) == "" {
		t.Errorf("cursor row or footer missing:\n%s", v)
	}
}

// No line may be wider than the window, at any width, or the terminal wraps
// and the layout falls apart.
func TestPickerFitsWidth(t *testing.T) {
	for _, w := range []int{30, 60, 80, 120} {
		p := newTest("GET /pets")
		p.Update(tea.WindowSizeMsg{Width: w, Height: 20})
		press(p, "/", "pe")
		for _, l := range strings.Split(p.View().Content, "\n") {
			if lw := ansi.StringWidth(l); lw > w {
				t.Errorf("width %d: line is %d wide: %q", w, lw, ansi.Strip(l))
			}
		}
	}
}

// The header names the API and the policy mode; tool rows show the method.
func TestPickerHeader(t *testing.T) {
	p := newTest("GET /pets")
	header := strings.Join(strings.Split(view(p), "\n")[:4], "\n")
	for _, want := range []string{"╭", "plugit", "pets", "read-only", "6 operations", "prefix pp", "╰"} {
		if !strings.Contains(header, want) {
			t.Errorf("header missing %q:\n%s", want, header)
		}
	}
	moveTo(t, p, "pp_deletePet")
	if !strings.Contains(p.currentRowText(), "DELETE") {
		t.Errorf("row = %q", p.currentRowText())
	}
}

// Non-REST keys tie on path and method, so a tag group keeps their manifest
// order (the sort is stable).
func TestPickerGroupsKeepOrderOnTies(t *testing.T) {
	var tools []model.Tool
	for i := range 64 {
		f := fmt.Sprintf("field%02d", i)
		tools = append(tools, model.Tool{Key: model.OpKey("query " + f), Name: f, Safety: model.ReadOnly,
			GraphQL: &model.GraphQLOp{Operation: "query", Field: f}})
	}
	p := NewPicker(PickerInput{API: "gh", Tools: tools, Mode: "read-only"})
	if len(p.groups) != 1 {
		t.Fatalf("groups = %d, want 1", len(p.groups))
	}
	for i, idx := range p.groups[0].tools {
		if idx != i {
			t.Fatalf("group order = %v, want manifest order", p.groups[0].tools)
		}
	}
}
