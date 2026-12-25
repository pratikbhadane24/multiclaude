//go:build unix

package autoswitch

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/charmbracelet/x/term"
	"github.com/creack/pty"
	"github.com/muesli/cancelreader"
)

// Gate pacing for a gated claude.
const (
	// gatePoll is how often the screen is checked for a dialog.
	gatePoll = 25 * time.Millisecond
	// gateFor is how long after launch the dialogs are looked for (a long
	// conversation can take minutes to load on a busy computer).
	gateFor = 10 * time.Minute
	// ptyDrain bounds the wait for claude's last output after it exits (a
	// leftover child may keep the pty open).
	ptyDrain   = 500 * time.Millisecond
	ptyBufSize = 32 << 10
)

// gatedProc is claude on a pty of its own, copied to and from the terminal,
// with an accountGate answering the account dialogs.
type gatedProc struct {
	*osProc
	ptmx    *os.File
	in      cancelreader.CancelReader
	out     io.Writer
	termFd  uintptr
	termIn  *os.File
	cooked  *term.State
	winch   chan os.Signal
	stop    chan struct{}
	outDone chan struct{}
	bg      sync.WaitGroup

	report func(string)

	mu   sync.Mutex
	gate *accountGate
}

// StartGated is StartProcess for a resume on another account: claude runs
// on a pty between it and the terminal, so ccm can answer Claude Code's
// "This session belongs to another account" dialogs (Copy to the new
// account, Continue). Without a terminal in the foreground it is
// StartProcess (claude then shows the dialog to the user). report is told in
// a few words how the dialogs went; it must not write to the terminal.
func StartGated(std Stdio, bin string, args, env []string, report func(string)) (Proc, error) {
	if std.In == nil || !ownsTerminal(int(std.In.Fd())) {
		report("not in a terminal's foreground: an account dialog is left to you")
		return StartProcess(std, bin, args, env)
	}
	return startGated(std, bin, args, env, report)
}

// startGated starts bin on a new pty; std.In must be a terminal.
func startGated(std Stdio, bin string, args, env []string, report func(string)) (Proc, error) {
	path, err := resolveBin(bin)
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}
	ptmx, tty, err := pty.Open()
	if err != nil {
		return nil, fmt.Errorf("start %s: open pty: %w", bin, err)
	}
	g, err := newGated(std, ptmx)
	if err != nil {
		ptmx.Close()
		tty.Close()
		return nil, err
	}
	attr := &os.ProcAttr{
		Env:   env,
		Files: []*os.File{tty, tty, tty},
		Sys:   &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0},
	}
	proc, err := os.StartProcess(path, append([]string{bin}, args...), attr)
	tty.Close()
	if err != nil {
		g.release()
		return nil, fmt.Errorf("start %s: %w", bin, err)
	}
	g.pid, g.report = proc.Pid, report
	_ = proc.Release() // reaped by Wait through wait4
	g.run()
	return g, nil
}

// newGated sizes the pty like the terminal and puts the terminal in raw mode.
func newGated(std Stdio, ptmx *os.File) (*gatedProc, error) {
	fd := std.In.Fd()
	_ = pty.InheritSize(std.In, ptmx)
	rows, cols, err := pty.Getsize(ptmx)
	if err != nil {
		rows, cols = 24, 80
	}
	in, err := cancelreader.NewReader(std.In)
	if err != nil {
		return nil, fmt.Errorf("read terminal: %w", err)
	}
	cooked, err := term.MakeRaw(fd)
	if err != nil {
		in.Close()
		return nil, fmt.Errorf("raw terminal: %w", err)
	}
	g := &gatedProc{
		ptmx: ptmx, in: in, out: std.Out, termFd: fd, termIn: std.In, cooked: cooked,
		winch: make(chan os.Signal, 1), stop: make(chan struct{}), outDone: make(chan struct{}),
		gate: newAccountGate(rows, cols),
	}
	g.osProc = &osProc{jobs: g}
	return g, nil
}

// run starts the copies, the gate and resize forwarding.
func (g *gatedProc) run() {
	signal.Notify(g.winch, syscall.SIGWINCH)
	g.bg.Add(3)
	go func() { defer g.bg.Done(); _, _ = io.Copy(g.ptmx, g.in) }()
	go func() { defer g.bg.Done(); g.resizes() }()
	go func() { defer g.bg.Done(); g.answer(time.Now().Add(gateFor)) }()
	go g.copyOut()
}

// copyOut copies claude's output to the terminal and shows it to the gate.
func (g *gatedProc) copyOut() {
	defer close(g.outDone)
	buf := make([]byte, ptyBufSize)
	for {
		n, err := g.ptmx.Read(buf)
		if n > 0 {
			_, _ = g.out.Write(buf[:n])
			g.mu.Lock()
			g.gate.Observe(buf[:n])
			g.mu.Unlock()
		}
		if err != nil {
			return // EIO once claude and its children closed the pty
		}
	}
}

// answer types the gate's keys until it is done, deadline passes or claude
// ends, and reports how that went.
func (g *gatedProc) answer(deadline time.Time) {
	started := time.Now()
	g.typeKeys(deadline)
	g.mu.Lock()
	answered, onScreen := g.gate.Answered(), g.gate.OnScreen()
	g.mu.Unlock()
	took := time.Since(started).Round(time.Second)
	switch {
	case onScreen:
		g.report(fmt.Sprintf("account dialog still open after %s: it needs you", took))
	case answered:
		g.report(fmt.Sprintf("account dialog answered (watched for %s)", took))
	default:
		g.report(fmt.Sprintf("no account dialog seen (watched for %s)", took))
	}
}

func (g *gatedProc) typeKeys(deadline time.Time) {
	ticker := time.NewTicker(gatePoll)
	defer ticker.Stop()
	for {
		select {
		case <-g.stop:
			return
		case now := <-ticker.C:
			key, done := g.nextKey(now)
			if key != "" {
				_, _ = g.ptmx.Write([]byte(key))
			}
			if done || now.After(deadline) {
				return
			}
		}
	}
}

func (g *gatedProc) nextKey(now time.Time) (key string, done bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.gate.Key(now), g.gate.Done()
}

// resizes passes terminal size changes on to claude's pty.
func (g *gatedProc) resizes() {
	for {
		select {
		case <-g.stop:
			return
		case <-g.winch:
			g.syncSize()
		}
	}
}

func (g *gatedProc) syncSize() {
	if pty.InheritSize(g.termIn, g.ptmx) != nil {
		return
	}
	if rows, cols, err := pty.Getsize(g.ptmx); err == nil {
		g.mu.Lock()
		g.gate.Resize(rows, cols)
		g.mu.Unlock()
	}
}

// Wait waits for claude, then stops the copies and restores the terminal.
func (g *gatedProc) Wait() int {
	code := g.waitExit()
	select {
	case <-g.outDone:
	case <-time.After(ptyDrain):
	}
	g.release()
	return code
}

// release stops the helpers, closes the pty and restores the terminal.
func (g *gatedProc) release() {
	signal.Stop(g.winch)
	close(g.stop)
	g.in.Cancel()
	g.ptmx.Close()
	g.bg.Wait()
	g.in.Close()
	_ = term.Restore(g.termFd, g.cooked)
}

// Stopped implements jobControl: when claude stops (Ctrl-Z), ccm gives the
// shell a cooked terminal and suspends itself; once continued in the
// foreground, it goes raw again before claude continues.
func (g *gatedProc) Stopped(int) {
	_ = term.Restore(g.termFd, g.cooked)
	_ = syscall.Kill(syscall.Getpid(), syscall.SIGTSTP)
	if foregroundPgrp(int(g.termFd)) != syscall.Getpgrp() {
		return
	}
	if _, err := term.MakeRaw(g.termFd); err != nil && !errors.Is(err, syscall.EINTR) {
		return
	}
	g.syncSize()
}

// Done implements jobControl; Wait restores the terminal itself.
func (g *gatedProc) Done() {}
