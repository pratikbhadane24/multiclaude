//go:build unix

package autoswitch

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/creack/pty"
)

const (
	gatedHelperEnv = "CCM_TEST_GATED_HELPER"
	copiedMark     = "COPIED-AND-CONTINUED"
	exitWrongPick  = 3
)

// fakeDialog is one of claude's account dialogs as the helper draws it.
type fakeDialog struct {
	title    string
	options  []string
	selected int
	want     int
}

// TestGatedHelper is not a test: run with gatedHelperEnv set to a delay, it
// is a fake claude that draws both account dialogs, takes that long to act on
// each key (as claude does on a busy computer) and queues what is typed
// meanwhile. "Go Back" returns to the first dialog, as in claude. It exits 0
// only when Copy and then Continue are chosen.
func TestGatedHelper(t *testing.T) {
	delay, err := time.ParseDuration(os.Getenv(gatedHelperEnv))
	if err != nil {
		t.Skip("helper process")
	}
	if _, err := term.MakeRaw(os.Stdin.Fd()); err != nil {
		os.Exit(2)
	}
	first := fakeDialog{"This session belongs to another account", []string{"Exit Claude Code", "Change login", "Copy to a@example.com (Acme) and continue"}, 0, 2}
	confirm := fakeDialog{"Copy this session to a@example.com (Acme)?", []string{"Continue", "Go Back"}, 1, 0}
	keys := make(chan string, 64)
	go readKeys(keys)
	for {
		if !runFakeDialog(first, keys, delay) {
			os.Exit(exitWrongPick)
		}
		if runFakeDialog(confirm, keys, delay) {
			break
		}
	}
	fmt.Print("\x1b[2J\x1b[H" + copiedMark + "\r\n")
	os.Exit(0)
}

// readKeys splits stdin into arrow keys and Enter.
func readKeys(keys chan<- string) {
	buf := make([]byte, 64)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			close(keys)
			return
		}
		for in := string(buf[:n]); in != ""; {
			key := in[:1]
			if strings.HasPrefix(in, "\x1b[") && len(in) >= len(keyUp) {
				key = in[:len(keyUp)]
			}
			keys <- key
			in = in[len(key):]
		}
	}
}

// runFakeDialog reports whether the wanted option was entered.
func runFakeDialog(d fakeDialog, keys <-chan string, delay time.Duration) bool {
	drawFakeDialog(d)
	for key := range keys {
		time.Sleep(delay)
		switch key {
		case keyDown:
			d.selected = (d.selected + 1) % len(d.options)
		case keyUp:
			d.selected = (d.selected + len(d.options) - 1) % len(d.options)
		case keyEnter:
			return d.selected == d.want
		}
		drawFakeDialog(d)
	}
	return false
}

// drawFakeDialog draws like claude: cursor moves instead of spaces.
func drawFakeDialog(d fakeDialog) {
	var b strings.Builder
	b.WriteString("\x1b[2J\x1b[H\x1b[2C" + d.title)
	for i, o := range d.options {
		mark := " "
		if i == d.selected {
			mark = selMark
		}
		fmt.Fprintf(&b, "\x1b[%d;3H%s\x1b[5G%s", i+3, mark, strings.ReplaceAll(o, " ", "\x1b[1C"))
	}
	fmt.Fprintf(&b, "\x1b[%d;3Henter to confirm · esc to exit", len(d.options)+4)
	os.Stdout.WriteString(b.String())
}

func TestGatedAnswersAccountDialogs(t *testing.T) {
	for _, delay := range []string{"0s", "450ms", "700ms", "1200ms"} {
		t.Run("redraw after "+delay, func(t *testing.T) {
			t.Parallel()
			answersAccountDialogs(t, delay)
		})
	}
}

func answersAccountDialogs(t *testing.T, delay string) {
	t.Helper()
	ptmx, pts, err := pty.Open()
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	defer ptmx.Close()
	defer pts.Close()
	_ = pty.Setsize(ptmx, &pty.Winsize{Rows: 24, Cols: 80})
	var out lockedBuffer
	go func() { _, _ = out.ReadFrom(ptmx) }()
	env := append(os.Environ(), gatedHelperEnv+"="+delay)

	p, err := startGated(Stdio{In: pts, Out: pts, Err: pts}, os.Args[0], []string{"-test.run=^TestGatedHelper$"}, env, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() { done <- p.Wait() }()

	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("fake claude exited %d (wrong option picked)", code)
		}
	case <-time.After(25 * time.Second):
		_ = p.Signal(9)
		t.Fatal("dialogs not answered")
	}
	waitFor(t, func() bool { return strings.Contains(out.String(), copiedMark) })
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatal("condition not met")
}

// lockedBuffer is a bytes.Buffer safe for one writer and one reader.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) ReadFrom(f *os.File) (int64, error) {
	chunk := make([]byte, 4096)
	var total int64
	for {
		n, err := f.Read(chunk)
		b.mu.Lock()
		b.buf.Write(chunk[:n])
		b.mu.Unlock()
		total += int64(n)
		if err != nil {
			return total, err
		}
	}
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
