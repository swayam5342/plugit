package tui

import (
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/colorprofile"

	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
)

// newHARTest is a picker over tools from a HAR capture.
func newHARTest(tools ...model.Tool) *Picker {
	p := NewPicker(PickerInput{API: "users", Tools: tools, Format: "har", Mode: "read-only",
		Selected: config.Toolset{Tools: map[string]config.ToolOverride{}}})
	p.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	return p
}

// arrow presses an arrow key n times.
func arrow(p *Picker, code rune, n int) {
	for range n {
		p.Update(tea.KeyPressMsg{Code: code})
	}
}

func harTools() []model.Tool {
	return []model.Tool{
		tl("GET", "/users/alice/settings", "get_settings"),
		tl("GET", "/users/{users_id}", "get_user"),
		tl("GET", "/", "get_root"),
		tl("GET", "/teams/alpha/", "get_team"),
	}
}

// chooserHint opens the chooser's line in the input box.
const chooserHint = "{param}: ←→ · 1-9/enter · esc"

// chooserLine is the chooser's line in the input box, as plain text.
func chooserLine(t *testing.T, p *Picker) string {
	t.Helper()
	for _, l := range strings.Split(view(p), "\n") {
		if strings.Contains(l, chooserHint) {
			return strings.TrimSpace(strings.Trim(strings.TrimSpace(l), "│"))
		}
	}
	t.Fatalf("no chooser line:\n%s", view(p))
	return ""
}

func TestPickerShowsLiteralSegments(t *testing.T) {
	// --no-color at start marks literals.
	t.Cleanup(func() { SetNoColor(false) })
	SetNoColor(true)
	if q := newHARTest(harTools()...); !strings.Contains(view(q), "/·users/·alice/·settings") {
		t.Errorf("--no-color: literals not marked:\n%s", view(q))
	}
	SetNoColor(false)

	// So does the terminal's colour profile, as bubbletea decides it
	// (NO_COLOR, a dumb terminal).
	p := newHARTest(harTools()...)
	p.Update(tea.ColorProfileMsg{Profile: colorprofile.ASCII})
	moveTo(t, p, "get_settings")
	if row := p.currentRowText(); !strings.Contains(row, "/·users/·alice/·settings") {
		t.Errorf("row = %q, want every literal segment marked", row)
	}
	moveTo(t, p, "get_user")
	if row := p.currentRowText(); !strings.Contains(row, "/·users/{users_id}") || strings.Contains(row, "·{") {
		t.Errorf("row = %q, want the literal marked and the param not", row)
	}
	if v := view(p); !strings.Contains(v, "t: turn a literal segment into a {param}") {
		t.Errorf("no t hint in the footer:\n%s", v)
	}
	press(p, "i")
	if v := view(p); !strings.Contains(v, "/·users/{users_id}") || !strings.Contains(v, "t turn a literal segment into a {param}") {
		t.Errorf("detail doesn't mark literals or hint t:\n%s", v)
	}
	press(p, "esc")

	// With colour, the literal is emphasized and carries no marker.
	p.Update(tea.ColorProfileMsg{Profile: colorprofile.TrueColor})
	moveTo(t, p, "get_settings")
	r, _ := p.current()
	var alice *seg
	for _, s := range p.rowSegs(r, false) {
		if s.text == "alice" {
			alice = &s
		}
	}
	if alice == nil || !alice.style.GetUnderline() {
		t.Errorf("alice isn't its own underlined segment: %+v", p.rowSegs(r, false))
	}
	if strings.Contains(p.currentRowText(), "·") {
		t.Errorf("marker shown with colour on: %q", p.currentRowText())
	}

	// Other formats show the path as before.
	q := NewPicker(PickerInput{API: "users", Tools: harTools(), Mode: "read-only"})
	moveTo(t, q, "get_settings")
	if strings.Contains(view(q), "t: turn") || !strings.Contains(q.currentRowText(), "/users/alice/settings") {
		t.Errorf("non-HAR picker changed:\n%s", view(q))
	}
}

// Untrusted path text is sanitized before it reaches the terminal.
func TestPickerHARPathSanitized(t *testing.T) {
	p := newHARTest(tl("GET", "/a\x1b]8;;evil\x07b/x", "get_evil"))
	moveTo(t, p, "get_evil")
	assertNoOSC(t, "row", p.View().Content)
	press(p, "t")
	assertNoOSC(t, "chooser", p.View().Content)
}

func TestPickerTEmitsPattern(t *testing.T) {
	p := newHARTest(harTools()...)
	moveTo(t, p, "get_settings")
	press(p, "t")
	if got, want := chooserLine(t, p), chooserHint+"  /[1:users]/2:alice/3:settings"; got != want {
		t.Errorf("chooser = %q, want %q", got, want)
	}
	if !isQuit(press(p, "2")) {
		t.Fatal("choosing a segment should leave the picker")
	}
	got := p.HARParam()
	if got != "/users/{}/settings" || strings.Contains(got, "alice") {
		t.Errorf("pattern = %q, want /users/{}/settings", got)
	}
	if _, saved := p.Result(); saved {
		t.Error("t saved the selection")
	}
}

// Arrows move between literals, enter chooses; other params become {} too
// (P1 patterns use {} only); esc cancels.
func TestPickerTChooserKeys(t *testing.T) {
	p := newHARTest(tl("GET", "/users/{users_id}/keys/main", "get_key"))
	moveTo(t, p, "get_key")
	press(p, "t", "esc")
	if p.HARParam() != "" || p.mode != modeList {
		t.Fatalf("esc didn't cancel: %q", p.HARParam())
	}
	press(p, "t")
	arrow(p, tea.KeyRight, 2)
	if got := chooserLine(t, p); !strings.HasSuffix(got, "  /1:users/{users_id}/2:keys/[3:main]") {
		t.Errorf("cursor not on main: %q", got)
	}
	if !isQuit(press(p, "enter")) || p.HARParam() != "/users/{}/keys/{}" {
		t.Errorf("pattern = %q, want /users/{}/keys/{}", p.HARParam())
	}
}

// An empty segment (a trailing slash) is structure: never offered, and kept
// in the pattern, which the P1 grammar allows.
func TestPickerTChooserExcludesEmpty(t *testing.T) {
	p := newHARTest(harTools()...)
	moveTo(t, p, "get_team")
	press(p, "t")
	if got := chooserLine(t, p); !strings.HasSuffix(got, "  /[1:teams]/2:alpha/") {
		t.Errorf("chooser = %q", got)
	}
	arrow(p, tea.KeyRight, 2) // only two literals: stays on alpha, never on the empty one
	if !isQuit(press(p, "enter")) || p.HARParam() != "/teams/{}/" {
		t.Errorf("pattern = %q, want /teams/{}/", p.HARParam())
	}
}

// Patterns already recorded (in plugit.yaml, or pending in this session)
// apply to the chooser: their {} positions aren't offered, and a new
// pattern for the same path includes them, so it subsumes the older one.
func TestPickerTAppliesRecordedPatterns(t *testing.T) {
	p := NewPicker(PickerInput{API: "users", Tools: []model.Tool{tl("GET", "/users/alice/friends/bob", "get_friend")}, Format: "har", Mode: "read-only",
		HARParams: []string{"/users/alice/friends/{}", "/teams/{}"}})
	p.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	moveTo(t, p, "get_friend")
	press(p, "t")
	if got := chooserLine(t, p); !strings.HasSuffix(got, "  /[1:users]/2:alice/3:friends/{}") {
		t.Errorf("chooser = %q, want bob not offered", got)
	}
	press(p, "esc")
	// The row shows the pending param too, instead of highlighting bob.
	if row := p.currentRowText(); !strings.Contains(row, "/users/alice/friends/{}") {
		t.Errorf("row = %q, want the pending {} shown", row)
	}
	press(p, "t")
	if !isQuit(press(p, "2")) || p.HARParam() != "/users/{}/friends/{}" {
		t.Errorf("pattern = %q, want /users/{}/friends/{}", p.HARParam())
	}

	// A pattern already applied (add re-read the capture) leaves the
	// param's name as it is.
	q := NewPicker(PickerInput{API: "users", Tools: []model.Tool{tl("GET", "/users/{users_id}/keys", "get_keys")}, Format: "har", Mode: "read-only",
		HARParams: []string{"/users/{}/keys"}})
	moveTo(t, q, "get_keys")
	if row := q.currentRowText(); !strings.Contains(row, "/users/{users_id}/keys") {
		t.Errorf("row = %q, want the applied param's name kept", row)
	}
}

// At 100 columns the chooser always shows the cursor and its number: the
// hint is short, and a path too long to fit is cut from the left.
func TestPickerTChooserCursorVisible(t *testing.T) {
	at100 := func(tools ...model.Tool) *Picker {
		p := newHARTest(tools...)
		p.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
		return p
	}
	p := at100(tl("GET", "/users/alice/friends/bob/settings", "get_deep"))
	moveTo(t, p, "get_deep")
	press(p, "t")
	arrow(p, tea.KeyRight, 4)
	if got := chooserLine(t, p); !strings.Contains(got, "[5:settings]") {
		t.Errorf("cursor not visible: %q", got)
	}

	var segs []string
	for i := range 8 {
		segs = append(segs, fmt.Sprintf("segment%d-%s", i+1, strings.Repeat("x", 22)))
	}
	q := at100(tl("GET", "/"+strings.Join(segs, "/"), "get_long"))
	moveTo(t, q, "get_long")
	press(q, "t")
	if got := chooserLine(t, q); !strings.Contains(got, "[1:"+segs[0]+"]") {
		t.Errorf("first literal not visible: %q", got)
	}
	for _, n := range []int{3, 7} {
		arrow(q, tea.KeyRight, n-q.harCursor)
		got := chooserLine(t, q)
		if want := fmt.Sprintf("[%d:%s]", n+1, segs[n]); !strings.Contains(got, want) {
			t.Errorf("cursor on literal %d: %q, want %q in it", n+1, got, want)
		}
		if !strings.Contains(got, "  …/") {
			t.Errorf("a cut path should start with …: %q", got)
		}
	}
}

// Only literals 1-9 are numbered (the digit keys); later ones are reached
// with the arrows.
func TestPickerTChooserNumbersNine(t *testing.T) {
	var segs []string
	for i := range 11 {
		segs = append(segs, fmt.Sprintf("s%c", 'a'+i))
	}
	p := newHARTest(tl("GET", "/"+strings.Join(segs, "/"), "get_many"))
	moveTo(t, p, "get_many")
	press(p, "t")
	arrow(p, tea.KeyRight, 10)
	got := chooserLine(t, p)
	if !strings.Contains(got, "9:si/sj/[sk]") || strings.Contains(got, "10:") {
		t.Errorf("chooser = %q", got)
	}
}

func TestPickerTNoLiterals(t *testing.T) {
	p := newHARTest(harTools()...)
	moveTo(t, p, "get_root")
	press(p, "t")
	if p.mode != modeList || !strings.Contains(view(p), "no literal segments") {
		t.Errorf("want a message, not a chooser:\n%s", view(p))
	}
	q := NewPicker(PickerInput{API: "users", Tools: harTools(), Mode: "read-only"})
	moveTo(t, q, "get_settings")
	press(q, "t")
	if q.mode != modeList || q.HARParam() != "" || !strings.Contains(view(q), "HAR") {
		t.Errorf("t on a non-HAR API:\n%s", view(q))
	}
}

// A pattern is validated with core.CheckHARParams before it is emitted.
func TestPickerTValidatesPattern(t *testing.T) {
	long := strings.Repeat("a", 41) // over the literal rule's 40 bytes: core refuses it as a pattern literal
	p := newHARTest(tl("GET", "/users/alice/"+long, "get_long"))
	moveTo(t, p, "get_long")
	press(p, "t", "2")
	if p.HARParam() != "" || !strings.Contains(view(p), "pattern") {
		t.Errorf("invalid pattern emitted: %q\n%s", p.HARParam(), view(p))
	}
}

// t works from the tool detail too.
func TestPickerTFromDetail(t *testing.T) {
	p := newHARTest(harTools()...)
	moveTo(t, p, "get_settings")
	press(p, "i", "t")
	if p.detail != nil || p.mode != modeHARParam {
		t.Fatalf("t in the detail didn't open the chooser")
	}
	if !isQuit(press(p, "1")) || p.HARParam() != "/{}/alice/settings" {
		t.Errorf("pattern = %q", p.HARParam())
	}
}

// A reopened picker (after the caller re-read the capture) shows the
// caller's status and counts as unsaved work.
func TestPickerInputStatusAndDirty(t *testing.T) {
	p := NewPicker(PickerInput{API: "users", Tools: harTools(), Format: "har", Mode: "read-only", Status: "re-read the capture", Dirty: true})
	if v := view(p); !strings.Contains(v, "re-read the capture") || !strings.Contains(v, "unsaved") {
		t.Errorf("view:\n%s", v)
	}
}
