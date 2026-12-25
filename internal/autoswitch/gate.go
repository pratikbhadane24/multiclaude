package autoswitch

import (
	"slices"
	"strings"
	"time"
	"unicode"
)

// Claude Code (2.1.345+) will not continue a conversation that another
// account started. Resumed on a new account, it first shows:
//
//	This session belongs to another account
//	❯ Exit Claude Code / Change login / Copy to <email> (<org>) and continue
//
// and, after "Copy", a confirmation with "Go Back" preselected:
//
//	Copy this session to <email> (<org>)?
//	  Continue / ❯ Go Back
//
// Answering Copy + Continue forks the conversation into a new session owned
// by the new account, which then gets the resume prompt. The gate reads the
// screen (the TUI redraws only changed cells, so the raw stream is not
// readable text) and moves the highlight (❯) by what it sees, not by a fixed
// key count.
//
// It types one key at a time and waits until the screen shows what that key
// did. On a busy computer claude can take a second or more to redraw; a key
// chosen from the old screen would move the highlight past Copy and enter
// "Exit" or "Go Back" instead.

// gateDialog is one dialog: it is up when title is on screen, and answered
// by moving the highlight to the option starting with target, then Enter.
type gateDialog struct {
	title   string
	options []string
	target  string
	move    string // the key that moves the highlight towards target
}

// Keys typed into the dialogs.
const (
	keyUp    = "\x1b[A"
	keyDown  = "\x1b[B"
	keyEnter = "\r"
	// selMark is the highlight in front of the chosen option.
	selMark = "❯"
	// gateFooter starts the last line of the dialogs, squashed.
	gateFooter = "entertoconfirm"
)

// accountDialogs are the dialogs in the order claude shows them ("Go Back"
// on the second returns to the first). Matching is on squashed text (lower
// case, no whitespace).
var accountDialogs = []gateDialog{
	{
		title:   "thissessionbelongstoanotheraccount",
		options: []string{"exitclaudecode", "changelogin", "copyto"},
		target:  "copyto",
		move:    keyDown,
	},
	{
		title:   "copythissessionto",
		options: []string{"continue", "goback"},
		target:  "continue",
		move:    keyUp,
	},
}

// Gate timing.
const (
	// gateHold is how long the highlight must stay put before it is acted
	// on, so a key is never chosen from half a frame.
	gateHold = 150 * time.Millisecond
	// gateMoveWait and gateEnterWait are how long a key may go without any
	// effect on screen before it counts as lost and is typed again. (Copying
	// a long conversation keeps the second dialog up for several seconds.)
	gateMoveWait  = 8 * time.Second
	gateEnterWait = 30 * time.Second
	// gateGone is how long after the last answer no dialog may be on screen
	// for the gate to be done.
	gateGone = 3 * time.Second
	// gateMaxKeys bounds the keys typed in all.
	gateMaxKeys = 24
)

// gateView is what the gate sees: the dialog on screen (an index into
// accountDialogs, noDialog for none) and its highlighted option.
type gateView struct {
	dialog int
	option string
}

const noDialog = -1

// accountGate watches claude's screen for the account dialogs and says
// which key to type. It is not safe for concurrent use.
type accountGate struct {
	scr   *screen
	dirty bool // the screen changed since seen was read
	// seen is the current view, unchanged since seenAt.
	seen   gateView
	seenAt time.Time
	// typed is the view the last key was typed at (while waiting for its
	// effect) and typedAt when.
	typed   gateView
	typedAt time.Time
	waiting bool
	wait    time.Duration
	// retyped is set once a key had to be typed again: the first one may
	// still arrive, so Enter then waits for a screen that has long been still.
	retyped  bool
	answered bool // Enter was typed on the last dialog
	keysSent int
	done     bool
}

func newAccountGate(rows, cols int) *accountGate {
	none := gateView{dialog: noDialog}
	return &accountGate{scr: newScreen(rows, cols), seen: none, typed: none}
}

// Done reports whether the dialogs have been answered (or given up on).
func (g *accountGate) Done() bool { return g.done }

// Answered reports whether the gate chose Copy and then Continue.
func (g *accountGate) Answered() bool { return g.answered }

// OnScreen reports whether a dialog was up when the gate last looked.
func (g *accountGate) OnScreen() bool { return g.seen.dialog != noDialog }

// Observe takes the next chunk of output.
func (g *accountGate) Observe(p []byte) {
	if !g.done {
		g.scr.Write(p)
		g.dirty = true
	}
}

// Resize starts a blank screen of the new size (claude redraws on resize).
func (g *accountGate) Resize(rows, cols int) {
	g.scr, g.dirty = newScreen(rows, cols), true
}

// Key is the key to type now for what is on screen, "" for none. Call it
// regularly, also when there was no output.
func (g *accountGate) Key(now time.Time) string {
	if g.done {
		return ""
	}
	g.look(now)
	still := now.Sub(g.seenAt)
	if still < gateHold {
		return ""
	}
	if g.seen.dialog == noDialog {
		g.done = g.answered && still >= gateGone
		return ""
	}
	if !g.lastKeyShown(now) {
		return ""
	}
	return g.choose(now, still)
}

// look updates seen from the screen.
func (g *accountGate) look(now time.Time) {
	if !g.dirty {
		return
	}
	g.dirty = false
	if v := viewOf(squashLines(g.scr.Lines())); v != g.seen {
		g.seen, g.seenAt = v, now
	}
}

// lastKeyShown reports whether the last key had its effect, or has gone
// without one for so long that it must have been lost.
func (g *accountGate) lastKeyShown(now time.Time) bool {
	if !g.waiting || g.seen != g.typed {
		g.waiting = false
		return true
	}
	if now.Sub(g.typedAt) < g.wait {
		return false
	}
	g.waiting, g.retyped = false, true
	return true
}

// choose picks the key for the dialog in view, which has been still that long.
func (g *accountGate) choose(now time.Time, still time.Duration) string {
	if g.keysSent >= gateMaxKeys {
		g.done = true // not the dialog we expect: leave it to the user
		return ""
	}
	d := accountDialogs[g.seen.dialog]
	key, wait := d.move, gateMoveWait
	if g.seen.option == d.target {
		if g.retyped && still < gateMoveWait {
			return ""
		}
		key, wait = keyEnter, gateEnterWait
		g.answered = g.seen.dialog == len(accountDialogs)-1
	}
	g.typed, g.typedAt, g.waiting, g.wait = g.seen, now, true, wait
	g.keysSent++
	return key
}

// viewOf finds the dialog on screen. Claude draws what has the focus at the
// bottom, so only a dialog that reaches down to the last line counts: the
// same words further up are part of the conversation, and a key typed for
// them would answer something else.
func viewOf(lines []string) gateView {
	for i, d := range accountDialogs {
		if option, ok := d.highlighted(lines); ok {
			return gateView{dialog: i, option: option}
		}
	}
	return gateView{dialog: noDialog}
}

// highlighted is the chosen option of d; ok is false unless the screen ends
// with d as claude draws it: its title, its options in order with the only
// highlight among them, and the footer on the last line.
func (d gateDialog) highlighted(lines []string) (option string, ok bool) {
	lines = slices.DeleteFunc(slices.Clone(lines), func(l string) bool { return l == "" })
	start := -1
	for i, l := range lines {
		if strings.HasPrefix(l, d.title) {
			start = i
		}
	}
	if start < 0 || !strings.HasPrefix(lines[len(lines)-1], gateFooter) {
		return "", false
	}
	mark := squash(selMark)
	marks, next := 0, 0
	for _, l := range lines[start+1:] {
		rest, marked := strings.CutPrefix(l, mark)
		if marked {
			marks++
		}
		if next < len(d.options) && strings.HasPrefix(rest, d.options[next]) {
			if marked {
				option = d.options[next]
			}
			next++
		}
	}
	return option, option != "" && marks == 1 && next == len(d.options)
}

func squashLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = squash(l)
	}
	return out
}

// squash is s lower-cased with all whitespace (including NBSP) removed.
func squash(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || r == ' ' {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}
