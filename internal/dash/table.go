package dash

import (
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/pratikbhadane24/multiclaude/internal/status"
	"github.com/pratikbhadane24/multiclaude/internal/tokens"
)

const (
	colGap       = "  "
	markerWidth  = 2
	minNameWidth = 4
	maxMailWidth = 26
	maxPlanWidth = 8
	// barColSuffix is the room for " 100%" after a bar.
	barColSuffix = 5
	resetWidth   = 8
	// weekSoon is how close a weekly reset must be to show it as "use it".
	weekSoon   = 24 * time.Hour
	stateWidth = 18
	markerText = "▌ "
	bestText   = "★"
	planMax    = "max"
	// lastKeyPrio is the lowest priority of the columns that must show: name,
	// both windows' use and reset, and state.
	lastKeyPrio = 5
)

// column is one table column; prio decides which columns survive on a
// narrow terminal (lower is kept first).
type column struct {
	title string
	width int
	prio  int
	// cell renders one styled cell on base (the row background).
	cell cellFunc
}

type cellFunc func(r status.Row, m Model, base lipgloss.Style) string

// textCell is a cell of one text in one style.
func textCell(get func(r status.Row, m Model) (string, lipgloss.Style)) cellFunc {
	return func(r status.Row, m Model, base lipgloss.Style) string {
		text, st := get(r, m)
		return st.Inherit(base).Render(text)
	}
}

// pctCell is a usage bar, drawn at its animated value.
func pctCell(prefix string, bar int, get func(r status.Row, now time.Time) status.WindowView) cellFunc {
	return func(r status.Row, m Model, base lipgloss.Style) string {
		v := get(r, m.deps.Now())
		return barShown(v, bar, m.fx.value(m.rowGauge(prefix, r, v)), base)
	}
}

// innerWidth is the room inside a full-width panel.
func (m Model) innerWidth() int { return max(m.width-panelChrome, minPanelWidth) }

// tableSize is how wide the table draws its elastic columns.
type tableSize struct{ bar, state int }

// tableSizes are the sizes to try, roomiest first: small terminals get
// shorter bars, then a STATE column only as wide as its text.
func (m Model) tableSizes() []tableSize {
	text := widest(m.snap.Rows, func(r status.Row) string { return stateCell(r, m, plain) }, len("STATE"), m.width)
	roomy := max(text, stateWidth)
	if m.width >= wideWidth {
		return []tableSize{{barWidth, roomy}, {narrowBarWidth, roomy}, {narrowBarWidth, text}}
	}
	sizes := []tableSize{{narrowBarWidth, roomy}}
	for bar := narrowBarWidth; bar >= minBarWidth; bar-- {
		sizes = append(sizes, tableSize{bar, text})
	}
	return sizes
}

// tableColumns picks the table's columns; ok is false when even the smallest
// table would drop or cut one of the key columns.
func (m Model) tableColumns() (cols []column, ok bool) {
	width := m.innerWidth()
	for _, size := range m.tableSizes() {
		cols = fitColumns(m.columns(size), width)
		if hasKeyColumns(cols) {
			return cols, true
		}
	}
	return cols, false
}

func hasKeyColumns(cols []column) bool {
	n := 0
	for _, c := range cols {
		if c.prio <= lastKeyPrio {
			n++
		}
	}
	return n == lastKeyPrio+1
}

func emptyTokens(t tokens.Tokens) bool { return t == tokens.Tokens{} }

func widest(rows []status.Row, get func(status.Row) string, lo, hi int) int {
	w := lo
	for _, r := range rows {
		w = max(w, lipgloss.Width(get(r)))
	}
	return min(w, hi)
}

// columns returns every column in display order. Names are never cut: a table
// too narrow for the longest one is not used.
func (m Model) columns(size tableSize) []column {
	rows := m.snap.Rows
	return []column{
		{"NAME", widest(rows, func(r status.Row) string { return rowName(r) + " " + bestText }, minNameWidth, m.width), 0, nameCell},
		{"EMAIL", widest(rows, func(r status.Row) string { return r.Email }, len("EMAIL"), maxMailWidth), 8, textCell(func(r status.Row, _ Model) (string, lipgloss.Style) {
			return r.Email, styleDim
		})},
		{"PLAN", widest(rows, func(r status.Row) string { return r.Plan }, len("PLAN"), maxPlanWidth), 6, textCell(planCell)},
		{"5H USED", size.bar + barColSuffix, 1, pctCell(gauge5h, size.bar, status.Window5h)},
		{"7D USED", size.bar + barColSuffix, 2, pctCell(gauge7d, size.bar, status.Window7d)},
		{"5H RESET", resetWidth, 4, textCell(resetCell)},
		{"7D RESET", resetWidth, lastKeyPrio, textCell(weekResetCell)},
		{"STATE", size.state, 3, stateCell},
	}
}

func nameCell(r status.Row, m Model, base lipgloss.Style) string {
	name := styleBold.Inherit(base).Render(rowName(r))
	if r.Account != m.bestName() {
		return name
	}
	return name + styleGold.Inherit(base).Render(" "+bestText)
}

func planCell(r status.Row, _ Model) (string, lipgloss.Style) {
	if r.Plan == planMax {
		return r.Plan, styleAccent
	}
	return r.Plan, plain
}

// stateCell is the state with a glyph in its tone ("● ok", "✖ limited (5h)").
func stateCell(r status.Row, _ Model, base lipgloss.Style) string {
	text, t := stateTone(r)
	if r.SameAs != "" {
		return t.style().Inherit(base).Render(text)
	}
	return t.style().Inherit(base).Render(t.glyph() + " " + text)
}

// rowName is the account name with its merged duplicates ("main (= admin)")
// or, on a shown duplicate, the account it repeats ("admin (= main)").
func rowName(r status.Row) string {
	if r.SameAs != "" {
		return r.Account + " (= " + r.SameAs + ")"
	}
	return r.DisplayName()
}

func resetCell(r status.Row, m Model) (string, lipgloss.Style) {
	v := status.Window5h(r, m.deps.Now())
	if v.Idle || v.Reset == naText {
		return v.Reset, styleDim
	}
	return v.Reset, plain
}

// weekResetCell is the weekly reset, in gold when quota is still left and it
// expires within weekSoon (use it or lose it).
func weekResetCell(r status.Row, m Model) (string, lipgloss.Style) {
	now := m.deps.Now()
	v := status.Window7d(r, now)
	switch {
	case v.Idle || v.Reset == naText:
		return v.Reset, styleDim
	case !v.Limited && weekExpiresSoon(r, now):
		return v.Reset, styleGold
	}
	return v.Reset, plain
}

// weekExpiresSoon reports whether r's weekly window resets within weekSoon.
func weekExpiresSoon(r status.Row, now time.Time) bool {
	at := resetAt(r, false)
	return at != nil && at.After(now) && at.Sub(now) <= weekSoon
}

// fitColumns keeps columns in priority order until the next one would not
// fit in width; display order is preserved.
func fitColumns(cols []column, width int) []column {
	order := make([]int, len(cols))
	for i := range cols {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cols[a].prio - cols[b].prio })
	keep := make(map[int]bool, len(cols))
	used := markerWidth - len(colGap)
	for _, i := range order {
		if used+len(colGap)+cols[i].width > width {
			break
		}
		keep[i], used = true, used+len(colGap)+cols[i].width
	}
	out := make([]column, 0, len(keep))
	for i, c := range cols {
		if keep[i] {
			out = append(out, c)
		}
	}
	return out
}

// tableLines renders the column header and one line per account.
func (m Model) tableLines() []string {
	cols, _ := m.tableColumns()
	list := m.tableList(cols)
	return list.lines(0, len(list.blocks))
}

// tableList is the column header and one line per account.
func (m Model) tableList(cols []column) accountList {
	titles := make([]string, len(cols))
	for i, c := range cols {
		titles[i] = pad(c.title, c.width)
	}
	head := styleDim.Render(strings.Repeat(" ", markerWidth) + strings.Join(titles, colGap))
	blocks := make([][]string, len(m.snap.Rows))
	for i := range m.snap.Rows {
		blocks[i] = []string{m.rowLine(cols, i, m.innerWidth())}
	}
	return accountList{head: []string{head}, blocks: blocks}
}

// rowLine renders one account; the selected row is lit across the full width.
func (m Model) rowLine(cols []column, i, width int) string {
	base, marker := plain, strings.Repeat(" ", markerWidth)
	if i == m.selected {
		base, marker = styleSel, styleAccent.Inherit(styleSel).Render(markerText)
	}
	cells := make([]string, len(cols))
	for j, c := range cols {
		cells[j] = padOn(c.cell(m.snap.Rows[i], m, base), c.width, base)
	}
	return padOn(marker+strings.Join(cells, base.Render(colGap)), width, base)
}
