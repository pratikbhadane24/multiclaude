package autoswitch

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// screen is a minimal terminal model: enough of VT100 (cursor moves, line
// and screen erase, printing) to read what claude's TUI shows, which draws
// only the cells that changed between frames. Colors, modes and OSC strings
// are ignored. Wide characters count as one cell.
type screen struct {
	rows, cols int
	cells      [][]rune
	row, col   int
	state      vtState
	params     []byte
	pending    []byte // an incomplete UTF-8 sequence
}

type vtState int

const (
	vtGround  vtState = iota
	vtEsc             // after ESC
	vtCSI             // ESC [ ... final
	vtOSC             // ESC ] ... BEL or ST
	vtOSCEsc          // ESC inside an OSC (ST is ESC \)
	vtCharset         // ESC ( X and friends: one more byte
)

const vtTabStop = 8

const (
	ctlBEL = 0x07
	ctlBS  = 0x08
	ctlTab = 0x09
	ctlLF  = 0x0a
	ctlCR  = 0x0d
	ctlESC = 0x1b
	ctlDEL = 0x7f
)

func newScreen(rows, cols int) *screen {
	s := &screen{rows: max(rows, 1), cols: max(cols, 1)}
	s.cells = make([][]rune, s.rows)
	for i := range s.cells {
		s.cells[i] = blankRow(s.cols)
	}
	return s
}

func blankRow(cols int) []rune {
	r := make([]rune, cols)
	for i := range r {
		r[i] = ' '
	}
	return r
}

// Write feeds terminal output to the model.
func (s *screen) Write(p []byte) {
	buf := append(s.pending, p...)
	s.pending = nil
	for i := 0; i < len(buf); {
		b := buf[i]
		if s.state != vtGround || b < utf8.RuneSelf {
			s.byte(b)
			i++
			continue
		}
		if !utf8.FullRune(buf[i:]) {
			s.pending = append([]byte(nil), buf[i:]...)
			return
		}
		r, n := utf8.DecodeRune(buf[i:])
		s.put(r)
		i += n
	}
}

// byte handles one byte outside a multi-byte rune.
func (s *screen) byte(b byte) {
	switch s.state {
	case vtEsc:
		s.escape(b)
	case vtCSI:
		if b >= 0x40 && b <= 0x7e {
			s.csi(b)
			s.state = vtGround
			return
		}
		s.params = append(s.params, b)
	case vtOSC:
		if b == ctlBEL {
			s.state = vtGround
		} else if b == ctlESC {
			s.state = vtOSCEsc
		}
	case vtOSCEsc:
		s.state = vtGround // ST (ESC \) ends it; anything else is dropped too
	case vtCharset:
		s.state = vtGround
	default:
		s.control(b)
	}
}

func (s *screen) escape(b byte) {
	switch b {
	case '[':
		s.state, s.params = vtCSI, s.params[:0]
	case ']':
		s.state = vtOSC
	case '(', ')', '*', '+', '#', '%':
		s.state = vtCharset
	default:
		s.state = vtGround // ESC 7, ESC 8, ESC =, ESC >, ...: ignored
	}
}

func (s *screen) control(b byte) {
	switch b {
	case ctlESC:
		s.state = vtEsc
	case ctlCR:
		s.col = 0
	case ctlLF:
		s.lineFeed()
	case ctlBS:
		s.col = max(s.col-1, 0)
	case ctlTab:
		s.col = min((s.col/vtTabStop+1)*vtTabStop, s.cols-1)
	default:
		if b >= ' ' && b != ctlDEL {
			s.put(rune(b))
		}
	}
}

func (s *screen) put(r rune) {
	if s.col >= s.cols {
		s.col = 0
		s.lineFeed()
	}
	s.cells[s.row][s.col] = r
	s.col++
}

func (s *screen) lineFeed() {
	if s.row < s.rows-1 {
		s.row++
		return
	}
	s.cells = append(s.cells[1:], blankRow(s.cols))
}

// csi runs a control sequence; private ones (ESC [ ? ...) are ignored.
func (s *screen) csi(final byte) {
	if len(s.params) > 0 && (s.params[0] < '0' || s.params[0] > ';') {
		return
	}
	ps := csiParams(string(s.params))
	n := max(ps[0], 1)
	switch final {
	case 'A':
		s.row -= n
	case 'B', 'e':
		s.row += n
	case 'C', 'a':
		s.col += n
	case 'D':
		s.col -= n
	case 'G', '`':
		s.col = n - 1
	case 'd':
		s.row = n - 1
	case 'H', 'f':
		s.row, s.col = n-1, max(ps[1], 1)-1
	case 'K':
		s.eraseLine(ps[0])
	case 'J':
		s.eraseScreen(ps[0])
	case 'X':
		s.blank(s.col, s.col+n)
	}
	s.clamp()
}

// csiParams parses "a;b" into at least two ints (missing ones are 0).
func csiParams(raw string) []int {
	out := []int{0, 0}
	for i, f := range strings.Split(raw, ";") {
		v, _ := strconv.Atoi(f)
		if i < len(out) {
			out[i] = v
		} else {
			out = append(out, v)
		}
	}
	return out
}

func (s *screen) clamp() {
	s.row = min(max(s.row, 0), s.rows-1)
	s.col = min(max(s.col, 0), s.cols-1)
}

func (s *screen) eraseLine(mode int) {
	from, to := s.col, s.cols
	switch mode {
	case 1:
		from, to = 0, s.col+1
	case 2:
		from = 0
	}
	s.blank(from, to)
}

// blank clears the cells [from, to) of the cursor's row.
func (s *screen) blank(from, to int) {
	for i := from; i < to && i < s.cols; i++ {
		s.cells[s.row][i] = ' '
	}
}

func (s *screen) eraseScreen(mode int) {
	switch mode {
	case 0:
		s.eraseLine(0)
		for r := s.row + 1; r < s.rows; r++ {
			s.cells[r] = blankRow(s.cols)
		}
	case 1:
		s.eraseLine(1)
		for r := 0; r < s.row; r++ {
			s.cells[r] = blankRow(s.cols)
		}
	default:
		for r := range s.cells {
			s.cells[r] = blankRow(s.cols)
		}
	}
}

// Lines returns every row with trailing spaces removed.
func (s *screen) Lines() []string {
	out := make([]string, len(s.cells))
	for i, r := range s.cells {
		out[i] = strings.TrimRight(string(r), " ")
	}
	return out
}
