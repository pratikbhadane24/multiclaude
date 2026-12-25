// Package textfit lays out (possibly styled) text on a terminal of a given
// width without cutting anything: what does not fit moves to the next line.
package textfit

import (
	"strings"

	"github.com/charmbracelet/lipgloss"
)

// Pack joins parts with sep into as few lines of at most width cells as
// possible, breaking between parts; a part wider than a whole line is broken
// between words.
func Pack(parts []string, sep string, width int) []string {
	var lines []string
	cur := ""
	for i, part := range parts {
		if i > 0 && lipgloss.Width(cur+sep+part) <= width {
			cur += sep + part
			continue
		}
		if i > 0 {
			lines = append(lines, cur)
		}
		broken := Break(part, width, 0)
		lines = append(lines, broken[:len(broken)-1]...)
		cur = broken[len(broken)-1]
	}
	return append(lines, cur)
}

// Break wraps s between words into lines of at most width cells; every line
// after the first is indented by hang. A word longer than a line is split.
func Break(s string, width, hang int) []string {
	if width <= 0 || lipgloss.Width(s) <= width {
		return []string{s}
	}
	if hang >= width {
		hang = 0
	}
	wrapped := strings.Split(lipgloss.NewStyle().Width(width-hang).Render(s), "\n")
	out := make([]string, len(wrapped))
	for i, l := range wrapped {
		l = strings.TrimRight(l, " ")
		if i > 0 {
			l = strings.Repeat(" ", hang) + l
		}
		out[i] = l
	}
	return out
}

// Indent prefixes every line with n spaces.
func Indent(lines []string, n int) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = strings.Repeat(" ", n) + l
	}
	return out
}
