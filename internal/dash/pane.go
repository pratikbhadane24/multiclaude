package dash

import (
	"strings"

	"github.com/pratikbhadane24/multiclaude/internal/doctor"
	"github.com/pratikbhadane24/multiclaude/internal/textfit"
)

// paneHang indents the wrapped lines of help and doctor text.
const paneHang = 4

// openPane shows the full-screen pane of mode (help, doctor or details).
func (m Model) openPane(to mode) Model {
	m.mode = to
	m = m.refillPane()
	m.pane.GotoTop()
	return m
}

// refillPane lays the open pane's text out again (new width or new data).
func (m Model) refillPane() Model {
	switch m.mode {
	case modeHelp, modeDoctor, modeInfo:
		m.pane.SetContent(m.paneText())
	}
	return m
}

// paneText is the open pane's text, wrapped so nothing is cut at the edge.
func (m Model) paneText() string {
	var lines []string
	switch m.mode {
	case modeInfo:
		return strings.Join(m.detailText(m.width), "\n")
	case modeHelp:
		lines = m.helpLines()
	case modeDoctor:
		_, text := doctor.Summary(m.doctorChecks)
		lines = strings.Split(text, "\n")
	}
	var out []string
	for _, l := range lines {
		out = append(out, textfit.Break(l, m.width, paneHang)...)
	}
	return strings.Join(out, "\n")
}
