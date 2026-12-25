package autoswitch

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Captures of claude 2.1.345 on a 50x140 pty (emails and paths replaced):
// screen1 ends on the first dialog with "Exit" highlighted; screen2 is the
// first dialog, Down, Down, Enter, then the confirmation with "Go Back"
// highlighted.
const fixRows, fixCols = 50, 140

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestScreenRendersPartialRedraws(t *testing.T) {
	s := newScreen(fixRows, fixCols)
	s.Write(fixture(t, "account-gate-screen2.raw"))
	text := strings.Join(s.Lines(), "\n")
	for _, want := range []string{"Copy this session to account2@example.com", "Continue", "❯ Go Back", "esc to cancel"} {
		if !strings.Contains(text, want) {
			t.Errorf("screen lacks %q:\n%s", want, text)
		}
	}
}

func TestScreenSplitsUTF8AcrossWrites(t *testing.T) {
	s := newScreen(2, 10)
	b := []byte("a❯b")
	for i := range b {
		s.Write(b[i : i+1])
	}
	if got := s.Lines()[0]; got != "a❯b" {
		t.Fatalf("got %q", got)
	}
}

func TestScreenCursorAndErase(t *testing.T) {
	s := newScreen(3, 10)
	s.Write([]byte("hello\x1b[2;3Hxy\x1b[1;2H\x1b[K\x1b[3;1Hab\x1b[5Gc\x1b]0;title\x07\x1b[?25l"))
	want := []string{"h", "  xy", "ab  c"}
	for i, w := range want {
		if got := s.Lines()[i]; got != w {
			t.Errorf("line %d = %q, want %q", i, got, w)
		}
	}
}

// gateRun drives a gate with a clock of its own.
type gateRun struct {
	g   *accountGate
	now time.Time
}

func newGateRun(rows, cols int) *gateRun {
	return &gateRun{g: newAccountGate(rows, cols), now: time.Unix(1000, 0)}
}

// show feeds output and returns the key typed once it has been still for d.
func (r *gateRun) show(out []byte, d time.Duration) string {
	r.g.Observe(out)
	if key := r.g.Key(r.now); key != "" {
		return key
	}
	r.now = r.now.Add(d)
	return r.g.Key(r.now)
}

const (
	drawExit   = "\x1b[2J\x1b[1;1HThis session belongs to another account\x1b[3;1H❯ Exit Claude Code\x1b[4;1H  Change login\x1b[5;1H  Copy to a@example.com and continue\x1b[7;1H  enter to confirm · esc to exit"
	drawChange = "\x1b[3;1H \x1b[4;1H❯\x1b[5;1H "
	drawCopy   = "\x1b[3;1H \x1b[4;1H \x1b[5;1H❯"
	drawGoBack = "\x1b[2J\x1b[1;1HCopy this session to a@example.com?\x1b[3;1H  Continue\x1b[4;1H❯ Go Back\x1b[6;1H  enter to confirm · esc to cancel"
	drawCont   = "\x1b[3;1H❯\x1b[4;1H "
)

func TestGateMovesToCopyOnFirstDialog(t *testing.T) {
	r := newGateRun(fixRows, fixCols)
	if key := r.show(fixture(t, "account-gate-screen1.raw"), gateHold); key != keyDown {
		t.Fatalf("key = %q, want Down", key)
	}
}

func TestGateWaitsForEachKeyToShow(t *testing.T) {
	r := newGateRun(10, 80)
	if key := r.show([]byte(drawExit), gateHold); key != keyDown {
		t.Fatalf("key = %q, want Down", key)
	}
	if key := r.show(nil, gateMoveWait-time.Millisecond); key != "" {
		t.Fatalf("typed %q before the last key showed", key)
	}
	if key := r.show([]byte(drawChange), gateHold); key != keyDown {
		t.Fatalf("key = %q, want Down once the highlight moved", key)
	}
	if key := r.show([]byte(drawCopy), gateHold); key != keyEnter {
		t.Fatalf("key = %q, want Enter on Copy", key)
	}
}

func TestGateRetypesALostKeyAndThenEntersOnlyWhenStill(t *testing.T) {
	r := newGateRun(10, 80)
	r.show([]byte(drawExit), gateHold)
	if key := r.show(nil, gateMoveWait); key != keyDown {
		t.Fatalf("key = %q, want Down again", key)
	}
	if key := r.show([]byte(drawCopy), gateHold); key != "" {
		t.Fatalf("typed %q while the first Down may still arrive", key)
	}
	if key := r.show(nil, gateMoveWait); key != keyEnter {
		t.Fatalf("key = %q, want Enter", key)
	}
}

func TestGateAnswersAgainAfterGoBack(t *testing.T) {
	r := newGateRun(10, 80)
	r.show([]byte(drawExit), gateHold)
	r.show([]byte(drawCopy), gateHold)
	r.show([]byte(drawGoBack), gateHold)
	if key := r.show([]byte(drawExit), gateHold); key != keyDown {
		t.Fatalf("key = %q, want the first dialog answered again", key)
	}
}

func TestGateIsDoneOnceTheDialogsAreGone(t *testing.T) {
	r := newGateRun(10, 80)
	r.show([]byte(drawExit), gateHold)
	r.show([]byte(drawCopy), gateHold)
	if key := r.show([]byte(drawGoBack), gateHold); key != keyUp {
		t.Fatalf("confirmation key = %q, want Up", key)
	}
	if key := r.show([]byte(drawCont), gateHold); key != keyEnter {
		t.Fatalf("confirmation key = %q, want Enter", key)
	}
	if r.show(nil, gateGone); r.g.Done() {
		t.Fatal("done while the dialog is still up")
	}
	if key := r.show([]byte("\x1b[2J\x1b[H❯ hello"), gateGone); key != "" || !r.g.Done() || !r.g.Answered() {
		t.Fatalf("key=%q done=%v answered=%v", key, r.g.Done(), r.g.Answered())
	}
}

func TestGateReadsTheRealConfirmation(t *testing.T) {
	raw := fixture(t, "account-gate-screen2.raw")
	copyFrame := []byte("\x1b[5GCopy to account2@example.com (Acme Corp) and continue")
	cut := bytes.Index(raw, copyFrame)
	if cut < 0 {
		t.Fatal("fixture lacks the Copy frame")
	}
	cut += len(copyFrame)
	r := newGateRun(fixRows, fixCols)
	if key := r.show(raw[:cut], gateHold); key != keyEnter {
		t.Fatalf("first dialog key = %q, want Enter", key)
	}
	if key := r.show(raw[cut:], gateHold); key != keyUp {
		t.Fatalf("confirmation key = %q, want Up", key)
	}
}

func TestGateIgnoresOrdinaryOutput(t *testing.T) {
	r := newGateRun(10, 80)
	out := []byte("This session belongs to another account, said the docs\r\n❯ say hi\r\n")
	if key := r.show(out, time.Minute); key != "" {
		t.Fatalf("typed %q on ordinary output", key)
	}
}

func TestGateGivesUpOnUnexpectedDialog(t *testing.T) {
	r := newGateRun(10, 80)
	key := r.show([]byte(drawExit), gateHold)
	for i := 0; i < gateMaxKeys; i++ {
		if key != keyDown {
			t.Fatalf("key %d = %q", i, key)
		}
		key = r.show(nil, gateMoveWait)
	}
	if key != "" || !r.g.Done() || r.g.Answered() {
		t.Fatalf("key=%q done=%v, want give up", key, r.g.Done())
	}
}

func TestScreenErasesCharacters(t *testing.T) {
	s := newScreen(1, 10)
	s.Write([]byte("abcdefgh\x1b[3G\x1b[4X"))
	if got := s.Lines()[0]; got != "ab    gh" {
		t.Fatalf("got %q", got)
	}
}

// What a chat shows can hold the dialog's words, by chance or on purpose. The
// keys would then go to whatever really has the focus, which claude draws at
// the bottom of the screen with a highlight of its own.
func TestViewOfIgnoresTheDialogQuotedInAChat(t *testing.T) {
	quoted := []string{"  Copy this session to b@example.com?", "", "❯ Continue", "  Go Back", "", "  enter to confirm · esc to cancel"}
	inOrder := func(last ...string) []string { return append(append([]string{}, quoted...), last...) }
	for name, lines := range map[string][]string{
		"prompt that starts like an option": {"● It asks: Copy this session to b@example.com?", "", "❯ Continue where you left off.", "● Working"},
		"whole dialog above the prompt box": inOrder("────", "❯ ", "────", "  ⏵⏵ auto mode on"),
		"whole dialog above another dialog": inOrder("Do you want to proceed?", "❯ 1. Yes", "  2. No", "  enter to confirm · esc to cancel"),
		"text below the footer":             inOrder("● Working"),
		"options in the wrong order":        {"  Copy this session to b@example.com?", "  Go Back", "❯ Continue", "  enter to confirm · esc to cancel"},
		"title inside a sentence":           {"● Copy this session to b@example.com?", "❯ Continue", "  Go Back", "  enter to confirm · esc to cancel"},
	} {
		if v := viewOf(squashLines(lines)); v.dialog != noDialog {
			t.Errorf("%s: view %+v", name, v)
		}
	}
	if v := viewOf(squashLines(quoted)); v != (gateView{dialog: 1, option: "continue"}) {
		t.Errorf("the dialog itself: view %+v", v)
	}
}
