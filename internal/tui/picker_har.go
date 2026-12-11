package tui

import (
	"slices"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"

	core "github.com/swayam5342/plugit-core"
	"github.com/swayam5342/plugit-core/model"
	"github.com/swayam5342/plugit/internal/config"
)

// formatHAR is the manifest format of a HAR capture: its tools' literal
// path segments came from captured URLs, so the picker shows them for review.
const formatHAR = "har"

// harHintText is what t does, for the picker's and the detail's hints.
const harHintText = "turn a literal segment into a {param}"

// harHint is the footer hint for a HAR capture's picker.
const harHint = "t: " + harHintText

// PickerResult is what RunPicker returns.
type PickerResult struct {
	Toolset config.Toolset
	Mode    string
	// HARParam is set when the user left with t: a P1 pattern
	// ("/users/{}/settings") that turns the chosen literal segment of a HAR
	// tool's path into a param. It never holds the chosen literal. The
	// selection is not saved; the caller applies the pattern and decides.
	HARParam string
}

// pathSegments is a tool's path split at "/", from its OpKey: a HAR tool is
// REST, and a non-REST key's path is "", which has no literal segments.
func pathSegments(t model.Tool) []string {
	path := t.Key.Path()
	if path == "" {
		return nil
	}
	return strings.Split(strings.TrimPrefix(path, "/"), "/")
}

// isLiteralSeg reports whether a path segment is a literal: neither a
// {param} nor empty (an empty segment is a trailing or doubled slash,
// structure rather than text).
func isLiteralSeg(s string) bool {
	return s != "" && (!strings.HasPrefix(s, "{") || !strings.HasSuffix(s, "}"))
}

// literalPositions are the indexes of segs' literal segments.
func literalPositions(segs []string) []int {
	var out []int
	for i, s := range segs {
		if isLiteralSeg(s) {
			out = append(out, i)
		}
	}
	return out
}

// harPattern is the P1 pattern that turns segment at into a param: every
// param becomes {} (patterns name none), other literals and empty segments
// stay as they are, and the chosen literal is gone.
func harPattern(segs []string, at int) string {
	out := slices.Clone(segs)
	for i, s := range out {
		if i == at || (s != "" && !isLiteralSeg(s)) {
			out[i] = "{}"
		}
	}
	return "/" + strings.Join(out, "/")
}

// applyPatterns is segs with the {} positions of every pattern that
// matches them set to {}, as the scrub would apply the patterns: a
// pattern matches when it has segs' length, each pattern literal (or
// empty segment) equals the segment there, and no {} is over an empty
// segment. So a pattern recorded but not yet applied (edit has no capture
// to re-read) still counts when the user picks the next one.
func applyPatterns(segs, patterns []string) []string {
	out := slices.Clone(segs)
	for _, pat := range patterns {
		ps := strings.Split(strings.TrimPrefix(pat, "/"), "/")
		if len(ps) != len(segs) {
			continue
		}
		match := true
		for i, s := range ps {
			if (s == "{}" && segs[i] == "") || (s != "{}" && s != segs[i]) {
				match = false
				break
			}
		}
		for i, s := range ps {
			if match && s == "{}" && isLiteralSeg(out[i]) { // a param keeps its name
				out[i] = "{}"
			}
		}
	}
	return out
}

// chooserSegs is the chosen tool's path with the recorded patterns applied.
func (p *Picker) chooserSegs() []string {
	return applyPatterns(pathSegments(p.tools[p.harTool]), p.in.HARParams)
}

// colourOff records whether colour is off: --no-color when the picker is
// built, then the colour profile bubbletea settles on (NO_COLOR, a dumb
// terminal). Literal segments then carry a · marker, since emphasis may not
// show.
func (p *Picker) colourOff(msg tea.ColorProfileMsg) {
	if msg.Profile != colorprofile.Unknown {
		p.noColour = msg.Profile <= colorprofile.ASCII
	}
}

// harPathSegs is a HAR tool's path as styled pieces, its literal segments
// emphasized (and marked in no-colour mode). Captured text is sanitized.
func (p *Picker) harPathSegs(t model.Tool, base lipgloss.Style) []seg {
	lit, mark := base.Bold(true).Underline(true), ""
	if p.noColour {
		mark = "·"
	}
	var out []seg
	for _, s := range applyPatterns(pathSegments(t), p.in.HARParams) {
		out = append(out, seg{"/", base})
		if isLiteralSeg(s) {
			out = append(out, seg{mark + safe(s), lit})
		} else if s != "" {
			out = append(out, seg{safe(s), base})
		}
	}
	return out
}

// fitSegs cuts pieces to w cells, ending in "…" when cut, and pads them
// to w with a pad-styled space run.
func fitSegs(ss []seg, w int, pad lipgloss.Style) []seg {
	total := 0
	for _, s := range ss {
		total += ansi.StringWidth(s.text)
	}
	if total <= w {
		return append(ss, seg{strings.Repeat(" ", w-total), pad})
	}
	var out []seg
	left := w - 1 // room for "…"
	for _, s := range ss {
		if left <= 0 {
			break
		}
		r := []rune(s.text)
		r = r[:min(len(r), left)]
		out = append(out, seg{string(r), s.style})
		left -= len(r)
	}
	return append(out, seg{"…", pad})
}

// isHAR reports whether the picker shows a HAR capture's tools.
func (p *Picker) isHAR() bool { return p.in.Format == formatHAR }

// startHARParam opens the literal-segment chooser for tool ti.
func (p *Picker) startHARParam(ti int) {
	if !p.isHAR() {
		p.status = "t applies to an API added from a HAR capture"
		return
	}
	if len(literalPositions(applyPatterns(pathSegments(p.tools[ti]), p.in.HARParams))) == 0 {
		p.status = "this path has no literal segments to turn into a param"
		return
	}
	p.harTool, p.harCursor, p.mode = ti, 0, modeHARParam
}

// updateHARParam handles the chooser: ←→ (or tab) move, enter or a digit
// chooses, esc cancels.
func (p *Picker) updateHARParam(msg tea.KeyPressMsg) tea.Cmd {
	segs := p.chooserSegs()
	pos := literalPositions(segs)
	k := msg.String()
	switch k {
	case "esc", "q":
		p.mode, p.status = modeList, ""
	case "left", "h", "shift+tab":
		p.harCursor = max(p.harCursor-1, 0)
	case "right", "l", "tab":
		p.harCursor = min(p.harCursor+1, len(pos)-1)
	case "enter":
		return p.chooseHARParam(segs, pos[p.harCursor])
	default:
		if n, err := strconv.Atoi(k); err == nil && n >= 1 && n <= len(pos) {
			return p.chooseHARParam(segs, pos[n-1])
		}
	}
	return nil
}

// chooseHARParam validates the pattern as core does, and leaves the picker
// with it.
func (p *Picker) chooseHARParam(segs []string, at int) tea.Cmd {
	p.mode = modeList
	pattern := harPattern(segs, at)
	if err := core.CheckHARParams([]string{pattern}); err != nil {
		p.status = "can't make a har.params pattern from this path: " + err.Error()
		return nil
	}
	p.harParam = pattern
	return tea.Quit
}

// harChooserLine is the chooser in the input box: a short key hint, then
// the path with literals 1-9 numbered (the digit keys) and the current one
// in brackets. A path too long for the box is cut from the left, never past
// the cursor, so the literal enter would choose is always in view.
func (p *Picker) harChooserLine() string {
	th := p.th
	segs := p.chooserSegs()
	pos := literalPositions(segs)
	label := th.Accent.Render("{param}: ") + th.Dim.Render("←→ · 1-9/enter · esc  ")
	parts := make([]string, len(segs))
	cur, width := 0, 0
	for i, s := range segs {
		j := slices.Index(pos, i)
		num := ""
		if j >= 0 && j < 9 {
			num = strconv.Itoa(j+1) + ":"
		}
		switch {
		case j == p.harCursor:
			cur = i
			parts[i] = th.Dim.Render("/") + th.Accent.Bold(true).Render("["+num+safe(s)+"]")
		case j >= 0:
			parts[i] = th.Dim.Render("/"+num) + th.Bold.Render(safe(s))
		default:
			parts[i] = th.Dim.Render("/" + safe(s))
		}
		width += ansi.StringWidth(parts[i])
	}
	room := max(p.width, 20) - 4 - ansi.StringWidth(label) // the input box's inner width, less the hint
	k := 0
	for k < cur && width > room {
		width -= ansi.StringWidth(parts[k])
		if k == 0 {
			width++ // the "…"
		}
		k++
	}
	if k > 0 {
		label += th.Dim.Render("…")
	}
	return label + strings.Join(parts[k:], "")
}

// HARParam is the pattern the user chose with t, or "".
func (p *Picker) HARParam() string { return p.harParam }
