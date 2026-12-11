package tui

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
)

// SyncDiff is a manifest diff joined with the config's toolsets: the app's
// view of what a sync changes.
type SyncDiff struct {
	core.ManifestDiff
	// Listed names, per key, the toolsets that list it, sorted (for a
	// rename, both its From and its To key).
	Listed map[model.OpKey][]string
	// AutoSelected names, per added key and per rename's To key, the
	// toolsets that serve it at once through include_tags or methods (no
	// keys listed), sorted.
	AutoSelected map[model.OpKey][]string
	// BaseURLListed reports whether the new spec still lists the endpoint.
	BaseURLListed bool
}

// Clashes names the toolsets that list both r's keys: adopting r leaves
// their entries as they are, since moving would overwrite the new key's.
func (d SyncDiff) Clashes(r core.Rename) []string {
	var out []string
	for _, ts := range d.Listed[r.From] {
		if slices.Contains(d.Listed[r.To], ts) {
			out = append(out, ts)
		}
	}
	return out
}

// SyncInput configures the Sync diff screen (SPEC §2.3).
type SyncInput struct {
	API      string
	Diff     SyncDiff
	BaseURL  string
	Toolset  string
	LintNote string
	// Describe returns a tool's per-protocol badge and target for the
	// Added rows; nil falls back to the REST method and path from the OpKey.
	Describe func(model.Tool) (badge, target string)
}

// SyncChoice is what the user chose on the Sync diff screen: the new
// operations to add to the toolset, and the renames whose toolset entries
// move to the new key (each needs its own tick, SPEC P3).
type SyncChoice struct {
	Add    []model.OpKey
	Rename []core.Rename
}

// SyncScreen shows what a new spec changes and lets the user pick which
// new operations to add and which renames to follow. Overrides are always
// kept. The rows are the added operations, then the renames.
type SyncScreen struct {
	in       SyncInput
	selected map[int]bool
	cursor   int
	offset   int
	done, ok bool
	width    int
	height   int
	th       theme
}

// NewSyncScreen builds the screen with no new operations chosen.
func NewSyncScreen(in SyncInput) *SyncScreen {
	return &SyncScreen{in: in, selected: map[int]bool{}, width: 100, height: 30, th: newTheme(true)}
}

// Result returns the choice and whether to apply.
func (s *SyncScreen) Result() (SyncChoice, bool) {
	if !s.ok {
		return SyncChoice{}, false
	}
	var c SyncChoice
	for i, a := range s.in.Diff.Added {
		if s.selected[i] {
			c.Add = append(c.Add, a.Key)
		}
	}
	for i, r := range s.in.Diff.Renamed {
		if s.selected[len(s.in.Diff.Added)+i] {
			c.Rename = append(c.Rename, r)
		}
	}
	return c, true
}

// Init implements tea.Model.
func (s *SyncScreen) Init() tea.Cmd { return tea.RequestBackgroundColor }

// Update implements tea.Model.
func (s *SyncScreen) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	n := len(s.in.Diff.Added) + len(s.in.Diff.Renamed)
	switch msg := msg.(type) {
	case tea.BackgroundColorMsg:
		s.th = themeFor(msg)
	case tea.WindowSizeMsg:
		s.width, s.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		switch msg.String() {
		case "ctrl+c", "q", "esc":
			s.done = true
			return s, tea.Quit
		case "enter":
			s.done, s.ok = true, true
			return s, tea.Quit
		case "down", "j":
			s.cursor = min(s.cursor+1, max(n-1, 0))
		case "up", "k":
			s.cursor = max(s.cursor-1, 0)
		case "space", "x":
			if n > 0 {
				s.selected[s.cursor] = !s.selected[s.cursor]
			}
		case "a", "n":
			// Added operations only: each rename needs its own tick (SPEC P3).
			for i := range len(s.in.Diff.Added) {
				s.selected[i] = msg.String() == "a"
			}
		case "pgdown":
			s.offset += 5
		case "pgup":
			s.offset = max(s.offset-5, 0)
		}
	}
	return s, nil
}

func opLine(t *model.Tool) string {
	if t == nil {
		return ""
	}
	return safe(string(t.Key))
}

// body is the scrollable part; cursorLine is the line of the current
// added operation or rename (-1 if none).
func (s *SyncScreen) body(w int) (lines []string, cursorLine int) {
	th, d := s.th, s.in.Diff
	cursorLine = -1
	add := func(l string) { lines = append(lines, fit(l, w)) }
	// row is the cursor bar and tick box of row i.
	row := func(i int) string {
		bar := "    "
		if i == s.cursor {
			bar = "  " + th.Accent.Render("› ")
			cursorLine = len(lines)
		}
		if s.selected[i] {
			return bar + th.Accent.Render("● ")
		}
		return bar + th.Dim.Render("○ ")
	}

	if d.ServersChanged {
		before, after := strings.Join(d.ServersBefore, ", "), strings.Join(d.ServersAfter, ", ")
		add("  " + th.Warn.Render("! The spec's servers changed: ") + safe(cmp.Or(before, "(none)")) + th.Dim.Render(" → ") + safe(cmp.Or(after, "(none)")))
		add("    " + th.Dim.Render("endpoint stays "+safe(s.in.BaseURL)+" (sync never changes it; edit plugit.yaml if you trust the new server)"))
		if !d.BaseURLListed {
			add("    " + th.Warn.Render("The new spec no longer lists your endpoint."))
		}
		add("")
	}
	if s.in.LintNote != "" {
		add("  " + th.Err.Render("✗ "+safe(s.in.LintNote)))
		add("")
	}
	if len(d.FieldErrors) > 0 {
		add("  " + th.Err.Render(fmt.Sprintf("✗ response_fields that no longer compile (%d); serve refuses these toolsets until you fix them with plugit edit", len(d.FieldErrors))))
		for _, fe := range d.FieldErrors {
			add("    " + safe(fe.Toolset) + th.Dim.Render(" · ") + safe(string(fe.Key)) + th.Dim.Render("  "+safe(fe.Err)))
		}
		add("")
	}

	add("  " + th.Accent.Bold(true).Render(fmt.Sprintf("Added (%d)", len(d.Added))) + th.Dim.Render("  space adds one to toolset "+safe(s.in.Toolset)))
	for i, a := range d.Added {
		box := row(i)
		desc, name := "", ""
		badge, target := a.Key.Method(), a.Key.Path()
		if a.New != nil {
			desc, name = safe(a.New.Description), safe(a.New.Name)
			badge, target = describe(s.in.Describe, *a.New)
		}
		add(box + th.method(badge).Render(fmt.Sprintf("%-7s", safe(badge))) + " " +
			fmt.Sprintf("%-32s", truncate(safe(target), 32)) + " " + th.Bold.Render(name) + th.Dim.Render("  "+desc))
		if auto := d.AutoSelected[a.Key]; len(auto) > 0 {
			add("      " + th.Warn.Render("served at once by "+safe(strings.Join(auto, ", "))+" (selected by tags or methods)"))
		}
	}
	add("")

	if len(d.Renamed) > 0 {
		add("  " + th.Accent.Bold(true).Render(fmt.Sprintf("Renamed (%d)", len(d.Renamed))) + th.Dim.Render("  space moves a renamed tool's toolset entries to its new key"))
		for i, r := range d.Renamed {
			box := row(len(d.Added) + i)
			note := th.Dim.Render("  not in a toolset")
			if listed := d.Listed[r.From]; len(listed) > 0 {
				note = th.Dim.Render("  toolsets: " + safe(strings.Join(listed, ", ")))
				if clash := d.Clashes(r); len(clash) > 0 {
					note += th.Warn.Render("  " + safe(strings.Join(clash, ", ")) + " already lists the new key; its entry there is kept")
				}
			}
			add(box + safe(string(r.From)) + th.Dim.Render(" → ") + safe(string(r.To)) + note)
			if auto := d.AutoSelected[r.To]; len(auto) > 0 {
				add("      " + th.Warn.Render("served at once by "+safe(strings.Join(auto, ", "))+" (selected by tags or methods)"))
			}
		}
		add("")
	}

	add("  " + th.Accent.Bold(true).Render(fmt.Sprintf("Changed (%d)", len(d.Changed))))
	for _, c := range d.Changed {
		where := th.Dim.Render("  not in a toolset")
		listed := d.Listed[c.Key]
		if len(listed) > 0 {
			where = th.Warn.Render("  served in " + safe(strings.Join(listed, ", ")))
		}
		add("    " + opLine(c.New) + th.Dim.Render("  "+strings.Join(c.What, ", ")) + where)
		if c.New != nil && len(listed) > 0 && slices.Contains(c.What, "description") {
			add("      " + th.Dim.Render("new description: ") + safe(c.New.Description))
		}
	}
	add("")

	add("  " + th.Accent.Bold(true).Render(fmt.Sprintf("Removed (%d)", len(d.Removed))))
	for _, r := range d.Removed {
		note := th.Dim.Render("  not in a toolset")
		if listed := d.Listed[r.Key]; len(listed) > 0 {
			note = th.Dim.Render("  listed in " + safe(strings.Join(listed, ", ")) + "; its overrides are kept in plugit.yaml")
		}
		add("    " + opLine(r.Old) + note)
	}
	return lines, cursorLine
}

// View implements tea.Model.
func (s *SyncScreen) View() tea.View {
	th := s.th
	w := max(s.width, 20)
	d := s.in.Diff
	title := th.Accent.Render("✦ ") + th.Title.Render("plugit") + th.Dim.Render(" · sync · ") + th.Title.Render(safe(s.in.API))
	counts := fmt.Sprintf("+%d ~%d -%d", len(d.Added), len(d.Changed), len(d.Removed))
	if len(d.Renamed) > 0 {
		counts += fmt.Sprintf(" →%d", len(d.Renamed))
	}
	count := th.Dim.Render(counts)
	lines := th.box(w, th.Border, spread(title, count, w-4), th.Dim.Render("Review the new spec. Every override in plugit.yaml is kept."))

	body, cur := s.body(w)
	h := max(s.height-len(lines)-1, 1)
	if cur >= 0 {
		if cur < s.offset {
			s.offset = cur
		}
		if cur >= s.offset+h {
			s.offset = cur - h + 1
		}
	}
	s.offset = max(min(s.offset, len(body)-h), 0)
	shown := body[s.offset:min(s.offset+h, len(body))]
	lines = append(lines, shown...)
	for range h - len(shown) {
		lines = append(lines, "")
	}
	lines = append(lines, "  "+th.hints(w-2, "space", "toggle", "a/n", "all/none", "enter", "apply", "pgup/pgdn", "scroll", "q", "cancel"))

	v := tea.NewView(strings.Join(lines, "\n"))
	v.AltScreen = true
	return v
}

// RunSync shows the screen and returns the choice, or ErrCancelled.
func RunSync(ctx context.Context, in SyncInput, r io.Reader, w io.Writer) (SyncChoice, error) {
	s := NewSyncScreen(in)
	if _, err := tea.NewProgram(s, programOptions(ctx, r, w)...).Run(); err != nil {
		return SyncChoice{}, err
	}
	c, ok := s.Result()
	if !ok {
		return SyncChoice{}, ErrCancelled
	}
	return c, nil
}
