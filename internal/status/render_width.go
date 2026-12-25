package status

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/pratikbhadane24/multiclaude/internal/textfit"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

const (
	bestMark = "★ best"
	// blockIndent is how far an account's figures sit under its name.
	blockIndent = 2
	figureGap   = "  "
	// windowGap separates the 5h and 7d figures when both fit on one line.
	windowGap = "    "
)

// RenderWidth is Render laid out for a terminal width cells wide: the table
// when it fits, else a short block per account, so no line is ever wrapped by
// the terminal. A width of 0 or less (unknown, or not a terminal) is Render.
func RenderWidth(rows []Row, c usage.Combined, now time.Time, width int) string {
	if width <= 0 {
		return Render(rows, c, now)
	}
	body := tableText(rows, now)
	if ansi.StringWidth(widestLine(body)) > width {
		body = blocksText(rows, now, width)
	}
	lines := textfit.Pack(allParts(c, now), partSep, width-len(allLabel))
	for i, l := range lines {
		label := allLabel
		if i > 0 {
			label = strings.Repeat(" ", len(allLabel))
		}
		lines[i] = label + l
	}
	for _, w := range warnings(rows, c) {
		lines = append(lines, textfit.Break(w, width, blockIndent)...)
	}
	return body + strings.Join(lines, "\n") + "\n"
}

func widestLine(text string) string {
	widest := ""
	for _, l := range strings.Split(text, "\n") {
		if ansi.StringWidth(l) > ansi.StringWidth(widest) {
			widest = l
		}
	}
	return widest
}

// blocksText is the narrow layout: each account's name and state, then its
// windows, then a blank line.
func blocksText(rows []Row, now time.Time, width int) string {
	list := make([]usage.AccountUsage, len(rows))
	for i, r := range rows {
		list[i] = r.AccountUsage
	}
	best, _ := PickBest(list, now)
	var b strings.Builder
	for _, r := range rows {
		lines := textfit.Pack(blockHead(r, r.Account == best.Account), partSep, width)
		figures := textfit.Pack(blockFigures(r, now), windowGap, width-blockIndent)
		lines = append(lines, textfit.Indent(figures, blockIndent)...)
		b.WriteString(strings.Join(lines, "\n") + "\n\n")
	}
	return b.String()
}

func blockHead(r Row, isBest bool) []string {
	name := r.DisplayName()
	if isBest {
		name += " " + bestMark
	}
	head := []string{name, StateLabel(r)}
	for _, s := range []string{r.Email, r.Plan} {
		if s != "" {
			head = append(head, s)
		}
	}
	return head
}

// blockFigures are the account's windows, each labelled in words; an account
// whose usage is unknown says so once.
func blockFigures(r Row, now time.Time) []string {
	if !countableRow(r) {
		return []string{"usage " + naText}
	}
	out := []string{windowFigures(label5h, Window5h(r, now)), windowFigures(label7d, Window7d(r, now))}
	var models []string
	if w := r.Usage.SevenDayOpus; w != nil {
		models = append(models, "opus "+modelPct(w))
	}
	if w := r.Usage.SevenDaySonnet; w != nil {
		models = append(models, "sonnet "+modelPct(w))
	}
	if len(models) > 0 {
		out = append(out, label7d+"  "+strings.Join(models, figureGap)+" used")
	}
	return out
}

func windowFigures(label string, v WindowView) string {
	reset := v.Reset
	if !v.Idle {
		reset = "resets " + reset
	}
	return fmt.Sprintf("%s %4s used%s%4s left%s%s", label, v.Used, figureGap, v.Left, figureGap, reset)
}
