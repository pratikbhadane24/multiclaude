package dash

import (
	"fmt"
	"slices"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"

	"github.com/pratikbhadane24/multiclaude/internal/textfit"
)

// maxStatusLines bounds a wrapped message so it never pushes the accounts out.
const maxStatusLines = 4

// accountList is the accounts panel's content before it is scrolled: title
// lines that always show and one block of lines per account.
type accountList struct {
	head   []string
	blocks [][]string
}

func (l accountList) heights() []int {
	out := make([]int, len(l.blocks))
	for i, b := range l.blocks {
		out[i] = len(b)
	}
	return out
}

// lines is the head and the blocks [lo, hi).
func (l accountList) lines(lo, hi int) []string {
	out := slices.Clone(l.head)
	for _, b := range l.blocks[lo:hi] {
		out = append(out, b...)
	}
	return out
}

// chrome is the lines the panel needs besides the accounts themselves.
func (l accountList) chrome() int { return panelBorders + len(l.head) }

func sum(ns []int) int {
	total := 0
	for _, n := range ns {
		total += n
	}
	return total
}

// accountList is the table when every key column fits the width, else a
// block of labelled lines per account.
func (m Model) accountList() accountList {
	if cols, ok := m.tableColumns(); ok {
		return m.tableList(cols)
	}
	return accountList{blocks: m.accountBlocks(m.innerWidth())}
}

// mainLines stacks header, accounts and details into avail lines. When they
// do not fit it gives up, in order: the size of the header, detail lines (the
// i key shows them all), then account rows (the list scrolls with the
// selection). Nothing is cut at the right edge: long lines wrap.
func (m Model) mainLines(avail int) []string {
	list, foot := m.accountList(), m.statusLines()
	free := avail - list.chrome() - len(foot)
	lo, hi := window(list.heights(), m.selected, free-len(m.headFitting(0)))
	free -= sum(list.heights()[lo:hi])
	lines := m.headFitting(free)
	details := m.detailPanel(free - len(lines) - panelBorders)
	lines = append(lines, panel(m.tableTitle(lo, hi), list.lines(lo, hi), m.width)...)
	lines = append(lines, details...)
	return append(lines, foot...)
}

// headFitting is the roomiest header of at most room lines, or the smallest.
func (m Model) headFitting(room int) []string {
	heads := [][]string{
		append(m.headerLines(), ""),
		append(append(m.titleLines(), m.summaryLines()...), ""),
		append(m.titleLines(), m.capacityLine()),
	}
	for _, h := range heads {
		if len(h) <= room {
			return h
		}
	}
	return heads[len(heads)-1]
}

// detailPanel is the details of the selected account in at most room lines
// of text; when some do not fit, the title says how to see them.
func (m Model) detailPanel(room int) []string {
	if room <= 0 {
		return nil
	}
	details, title := m.detailLines(), styleHeader.Render("Details")
	if len(details) > room {
		details = details[:room]
		title += styleDim.Render(sep) + styleKey.Render("i") + styleDim.Render(" shows all")
	}
	return panel(title, details, m.width)
}

// tableTitle names the accounts panel and, when the list is scrolled, says
// which accounts are showing and which one is best if it is out of view.
func (m Model) tableTitle(lo, hi int) string {
	title := styleHeader.Render("Accounts")
	n := len(m.snap.Rows)
	if hi-lo >= n {
		return title
	}
	span := styleDim.Render(fmt.Sprintf("%d–%d of %d", lo+1, hi, n))
	best := m.bestName()
	for _, r := range m.snap.Rows[lo:hi] {
		if r.Account == best {
			best = ""
		}
	}
	if best == "" {
		return title + " " + span
	}
	mark := styleGold.Render(bestText + " " + best)
	for _, t := range []string{title + " " + span + styleDim.Render(sep) + mark, span + styleDim.Render(sep) + mark} {
		if lipgloss.Width(t) < m.innerWidth() {
			return t
		}
	}
	return mark
}

// allAccountsFit reports whether every account shows in avail lines.
func (m Model) allAccountsFit(avail int) bool {
	list := m.accountList()
	need := list.chrome() + sum(list.heights()) + len(m.statusLines())
	return len(m.headFitting(avail-need))+need <= avail
}

// statusLines is the prompt, input, error or toast under the accounts,
// wrapped to the width.
func (m Model) statusLines() []string {
	lines := textfit.Pack(m.statusParts(), "", m.width)
	if len(lines) <= maxStatusLines {
		return lines
	}
	last := ansi.Truncate(lines[maxStatusLines-1], m.width-lipgloss.Width(ellipsis), "") + ellipsis
	return append(slices.Clone(lines[:maxStatusLines-1]), last)
}

func (m Model) statusParts() []string {
	switch m.mode {
	case modeAddName:
		return []string{styleBold.Render("New account name: "), m.input.View(), styleDim.Render("  ⏎ next · esc cancel")}
	case modeAddEmail:
		return []string{styleBold.Render("Email for " + m.addName + ": "), m.input.View(), styleDim.Render("  ⏎ add · esc cancel")}
	case modeConfirm:
		return []string{styleWarn.Bold(true).Render(m.prompt.text)}
	}
	if m.snap.Err != nil {
		return []string{styleBad.Render("error: " + oneLine(m.snap.Err.Error()))}
	}
	toast := styleDim.Render(oneLine(m.toast))
	if len(m.running) > 0 {
		return []string{styleAccent.Render(m.fx.spinner()) + " " + toast}
	}
	return []string{toast}
}
