//go:build unix

package cli

import (
	"io"
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
)

// statusOnTerminal runs `ccm status` with its output on a terminal cols wide.
func statusOnTerminal(t *testing.T, cols uint16) string {
	t.Helper()
	e := newCLI(t, "")
	ptmx, tty, err := pty.Open()
	if err != nil {
		t.Skipf("no pty: %v", err)
	}
	t.Cleanup(func() { _ = ptmx.Close() })
	if err := pty.Setsize(ptmx, &pty.Winsize{Rows: 15, Cols: cols}); err != nil {
		t.Fatal(err)
	}
	read := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(ptmx) // ends with EOF or EIO once tty is closed
		read <- string(b)
	}()
	e.app.Out = tty
	if code := e.main("status"); code != ExitOK {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
	if err := tty.Close(); err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(<-read, "\r\n", "\n")
}

func TestStatusFitsTheTerminalItIsPrintedOn(t *testing.T) {
	out := statusOnTerminal(t, 40)

	for _, l := range strings.Split(out, "\n") {
		if ansi.StringWidth(l) > 40 {
			t.Errorf("line wider than the terminal: %q", l)
		}
	}
	for _, want := range []string{"main", "work", "logged out", "ALL"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "ACCOUNT") {
		t.Errorf("the wide table was printed on a narrow terminal:\n%s", out)
	}
	if wide := statusOnTerminal(t, 200); !strings.HasPrefix(wide, "ACCOUNT") {
		t.Errorf("a wide terminal must keep the table:\n%s", wide)
	}
}

func TestOutputWidthIsZeroForFilesAndPipes(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for name, out := range map[string]any{"file": f, "buffer": io.Discard, "nil": nil} {
		if w := outputWidth(out); w != 0 {
			t.Errorf("%s: width %d", name, w)
		}
	}
}
