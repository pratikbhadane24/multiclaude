package dash

import (
	"strings"

	"github.com/charmbracelet/lipgloss"

	"github.com/pratikbhadane24/multiclaude/internal/status"
	"github.com/pratikbhadane24/multiclaude/internal/textfit"
)

const (
	resetWord   = "resets "
	resetSign   = "↻ " // instead of the word where there is no room for it
	windowGap   = "    "
	noUsageText = "usage n/a"

	windowLabelWidth = len("5h ")
	leftWidth        = len("100% left")
	resetValueWidth  = len("23h59m")
	resetSignWidth   = 2
	minBarWidth      = 2
	// windowTextWidth is a window line without its bar and reset word.
	windowTextWidth = windowLabelWidth + barColSuffix + len(colGap) + leftWidth + len(colGap) + resetValueWidth
	wordyWindow     = windowTextWidth + barWidth + len(resetWord)
)

// accountBlocks renders each account as a few labelled lines (name and state,
// then its windows), for terminals too narrow for the table. The selected
// one is lit.
func (m Model) accountBlocks(width int) [][]string {
	out := make([][]string, len(m.snap.Rows))
	for i, r := range m.snap.Rows {
		base, marker := plain, strings.Repeat(" ", markerWidth)
		if i == m.selected {
			base, marker = styleSel, styleAccent.Inherit(styleSel).Render(markerText)
		}
		for _, l := range m.blockLines(r, width-markerWidth, base) {
			out[i] = append(out[i], padOn(marker+l, width, base))
		}
	}
	return out
}

func (m Model) blockLines(r status.Row, width int, base lipgloss.Style) []string {
	name, state := nameCell(r, m, base), stateCell(r, m, base)
	var lines []string
	if gap := width - lipgloss.Width(name) - lipgloss.Width(state); gap >= len(colGap) {
		lines = []string{name + base.Render(strings.Repeat(" ", gap)) + state}
	} else {
		lines = append(textfit.Break(name, width, 0), textfit.Break(state, width, 0)...)
	}
	if status.Window7d(r, m.deps.Now()).Used == naText {
		return append(lines, styleDim.Inherit(base).Render(noUsageText))
	}
	windows := []string{m.windowLine("5h ", true, r, width, base), m.windowLine("7d ", false, r, width, base)}
	return append(lines, textfit.Pack(windows, base.Render(windowGap), width)...)
}

// windowLine is one window as "5h ━╸── 42%   58% left  resets 2h10m"; with
// little room the bar shrinks and "resets" becomes "↻".
func (m Model) windowLine(label string, five bool, r status.Row, width int, base lipgloss.Style) string {
	view, prefix, reset := status.Window7d(r, m.deps.Now()), gauge7d, weekResetCell
	if five {
		view, prefix, reset = status.Window5h(r, m.deps.Now()), gauge5h, resetCell
	}
	word, bar := resetWord, barWidth
	if width < wordyWindow {
		word = resetSign
		bar = min(max(width-windowTextWidth-resetSignWidth, minBarWidth), barWidth)
	}
	text, st := reset(r, m)
	if !view.Idle {
		text = word + text
	}
	used := barShown(view, bar, m.fx.value(m.rowGauge(prefix, r, view)), base)
	left := strings.Repeat(" ", max(leftWidth-lipgloss.Width(view.Left+" left"), 0)) + view.Left + " left"
	return strings.Join([]string{
		styleDim.Inherit(base).Render(label) + padOn(used, bar+barColSuffix, base),
		base.Render(left),
		padOn(st.Inherit(base).Render(text), lipgloss.Width(word)+resetValueWidth, base),
	}, base.Render(colGap))
}
