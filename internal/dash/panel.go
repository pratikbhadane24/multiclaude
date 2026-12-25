package dash

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

const (
	// panelChrome is the columns a panel adds around its content ("│ " + " │").
	panelChrome = 4
	// panelBorders is the lines a panel adds (top and bottom border).
	panelBorders  = 2
	minPanelWidth = 12
	cardGap       = "   "
	cardBar       = "▎"
)

// panel draws lines in a rounded box w cells wide with title set in the top
// border.
func panel(title string, lines []string, w int) []string {
	if w < minPanelWidth {
		return lines
	}
	inner := w - panelChrome
	title = pad(title, min(lipgloss.Width(title), inner-1))
	rule := strings.Repeat("─", w-panelChrome-lipgloss.Width(title)-1)
	out := make([]string, 0, len(lines)+panelBorders)
	out = append(out, styleBorder.Render("╭─ ")+title+styleBorder.Render(" "+rule+"╮"))
	for _, l := range lines {
		out = append(out, styleBorder.Render("│ ")+pad(l, inner)+styleBorder.Render(" │"))
	}
	return append(out, styleBorder.Render("╰"+strings.Repeat("─", w-2)+"╯"))
}

// card is one summary figure in the header: a small label over its value.
type card struct{ label, value string }

func (c card) width() int { return max(lipgloss.Width(c.label), lipgloss.Width(c.value)) }

// cardLines lays cards side by side as two lines (labels, then values), each
// card as wide as its widest line; cards that do not fit in width start
// another pair of lines.
func cardLines(cards []card, width int) []string {
	var lines []string
	edge := styleAccent.Render(cardBar)
	labels, values := "", ""
	for _, c := range cards {
		label, value := edge+pad(styleDim.Render(c.label), c.width()), edge+pad(c.value, c.width())
		switch {
		case labels == "":
			labels, values = label, value
		case lipgloss.Width(labels+cardGap+label) > width:
			lines = append(lines, labels, values)
			labels, values = label, value
		default:
			labels, values = labels+cardGap+label, values+cardGap+value
		}
	}
	return append(lines, labels, values)
}

// spread puts left and right at the two ends of a w-cell line.
func spread(left, right string, w int) string {
	gap := w - lipgloss.Width(left) - lipgloss.Width(right)
	if gap < len(colGap) {
		return left + colGap + right
	}
	return left + strings.Repeat(" ", gap) + right
}

// window returns the [lo, hi) range of rows, of the given heights and at most
// size lines in all, that keeps row sel visible.
func window(heights []int, sel, size int) (lo, hi int) {
	if len(heights) == 0 {
		return 0, 0
	}
	lo = min(max(sel, 0), len(heights)-1)
	hi = lo + 1
	size -= heights[lo]
	for ; lo > 0 && heights[lo-1] <= size; lo-- {
		size -= heights[lo-1]
	}
	for ; hi < len(heights) && heights[hi] <= size; hi++ {
		size -= heights[hi]
	}
	return lo, hi
}
