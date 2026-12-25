package autoswitch

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/handoff"
	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
)

const (
	// MaxSwitches bounds the switches of one chain without progress (see
	// progressRun).
	MaxSwitches = 10
	// MinSwitchGap is the least time between two switches.
	MinSwitchGap = 30 * time.Second
	// interruptGrace is how long claude gets after SIGINT before SIGTERM.
	interruptGrace = 2 * time.Second
	// termGrace is how long claude gets after SIGTERM before SIGKILL.
	termGrace = 5 * time.Second
	// UnknownResetHold is how long a limit hit without a usable reset time
	// keeps the account marked limited.
	UnknownResetHold = time.Hour
	// exitError and exitInterrupted mirror the cli exit codes.
	exitError       = 1
	exitInterrupted = 130
	resetTimeLayout = "Jan 2 15:04"
)

// Proc is a running claude.
type Proc interface {
	// Wait blocks until the process exits (terminal restored) and returns its
	// exit code.
	Wait() int
	// Signal sends sig to the process group.
	Signal(sig syscall.Signal) error
}

// Follower tails a transcript until ctx ends, calling onLimit per limit hit.
type Follower func(ctx context.Context, onLimit func(Limit))

// Deps are the supervisor's collaborators; tests replace every one.
type Deps struct {
	// Start launches claude as acct with the full args.
	Start func(acct registry.Account, args []string) (Proc, error)
	// StartRelaunch launches claude for a relaunch. The conversation may
	// belong to another account (the one that ran it last), which Claude
	// Code gates behind a dialog that StartGated answers. nil uses Start.
	StartRelaunch func(acct registry.Account, args []string) (Proc, error)
	// RelaunchArgs is the full args to resume session id on acct with prompt.
	RelaunchArgs func(acct registry.Account, id, prompt string) []string
	// PromptOverride replaces consts.ResumePrompt when non-empty.
	PromptOverride string
	// ProjectDir is the project transcript directory seen by acct.
	ProjectDir func(acct registry.Account) string
	// Tail snapshots dir and starts following session id from its current
	// end (synchronously), moving to whatever conversation owner reports;
	// limits carry the session they were seen in.
	Tail func(dir, id string, owner Owner) Follower
	// SessionOf is the conversation claude process pid (running as acct)
	// is in; nil or false when unknown.
	SessionOf func(acct registry.Account, pid int) (string, bool)
	// Pick chooses the account to continue on from the usage cache, without
	// the ones held, or says when the next one frees up.
	Pick func(held status.Holds, now time.Time) (status.SwitchChoice, error)
	// Confirm is Pick after checking the choice with a usage fetch, done
	// right before a relaunch. nil trusts the cache.
	Confirm func(ctx context.Context, held status.Holds) (status.SwitchChoice, error)
	// Mark records that acct hit l and returns when that limit resets (also
	// when recording failed).
	Mark func(acct registry.Account, l Limit, now time.Time) (time.Time, error)
	// MarkLoggedOut records that acct's login was refused.
	MarkLoggedOut func(acct registry.Account) error
	// MarkPaymentDue records that acct's subscription is unpaid, until then.
	MarkPaymentDue func(acct registry.Account, until time.Time) error
	Now            func() time.Time
	After          func(d time.Duration) <-chan time.Time
	Err            io.Writer
}

// NewDeps returns Deps backed by the usage cache in p and real time; the
// caller sets Start, RelaunchArgs, ProjectDir, Confirm and Err.
func NewDeps(p paths.Paths) Deps {
	return Deps{
		Tail: func(dir, id string, owner Owner) Follower {
			t := NewDirTail(dir, id, time.Now(), owner)
			return func(ctx context.Context, onLimit func(Limit)) { t.Follow(ctx, DefaultPoll, onLimit) }
		},
		Pick: func(h status.Holds, now time.Time) (status.SwitchChoice, error) { return PickCached(p, h, now) },
		Mark: func(a registry.Account, l Limit, now time.Time) (time.Time, error) {
			return MarkLimit(p, a.Name, l, now)
		},

		MarkLoggedOut: func(a registry.Account) error { return status.MarkLoggedOut(p, a.Name) },
		MarkPaymentDue: func(a registry.Account, until time.Time) error {
			return status.MarkPaymentDue(p, a.Name, until)
		},
		Now:   time.Now,
		After: time.After,
		Err:   io.Discard,
	}
}

// MarkLimit records in the usage cache that name hit l. The reset time is
// parsed from the message; when that fails (or is not in the future) it is
// now+UnknownResetHold, so a stale cached reset can never make the account
// look usable at once. It returns the reset time used.
func MarkLimit(p paths.Paths, name string, l Limit, now time.Time) (time.Time, error) {
	at, ok := ParseReset(l.Reset, now)
	if !ok || !at.After(now) {
		at = now.Add(UnknownResetHold)
	}
	return at, status.MarkLimited(p, status.LimitMark{Name: name, Weekly: l.Weekly, ResetsAt: &at})
}

// ProjectDir is <configDir>/projects/<slug(cwd)>, where claude keeps the
// transcripts (<id>.jsonl) of the conversations started in cwd.
func ProjectDir(configDir, cwd string) string {
	return filepath.Join(configDir, "projects", handoff.Slug(cwd))
}

// supervisor runs one chain of claude launches for one session.
type supervisor struct {
	d  Deps
	id string
	// holds are the accounts this chain found limited or logged out.
	holds status.Holds
	// moved is true once ccm itself relaunched claude: from then on a refused
	// login moves the conversation on, instead of being the user's to fix.
	moved      bool
	switches   int
	lastSwitch time.Time
	guard      resetGuard
}

// outcome is how one claude run ended.
type outcome struct {
	code  int
	limit Limit
	hit   bool
}

// Run launches claude as first with args (which must pin session id) and,
// whenever the transcript shows a usage-limit hit, stops claude and resumes
// the session on the next account, waiting for the soonest reset when every
// account is limited. A relaunched claude whose login is refused is moved on
// the same way. It returns the exit code of the last claude (130 when
// a wait is interrupted through ctx). A claude that exits on its own ends it.
func Run(ctx context.Context, d Deps, first registry.Account, args []string, id string) int {
	s := &supervisor{d: d, id: id}
	acct, start := first, d.Start
	for {
		out, err := s.runOnce(acct, args, start)
		if err != nil {
			fmt.Fprintf(d.Err, "ccm: run claude as %s: %v\n", acct.Name, err)
			return exitError
		}
		if !out.hit {
			return out.code
		}
		next, prompt, code, ok := s.afterStop(ctx, acct, out)
		if !ok {
			return code
		}
		if out.limit.Session != "" {
			s.id = out.limit.Session // /clear or /resume moved to another chat
		}
		if d.StartRelaunch != nil {
			start = d.StartRelaunch
		}
		s.moved = true
		acct, args = next, d.RelaunchArgs(next, s.id, prompt)
	}
}

// runOnce runs claude once (launched by start) while tailing its transcript.
func (s *supervisor) runOnce(acct registry.Account, args []string,
	start func(registry.Account, []string) (Proc, error)) (outcome, error) {
	var pid atomic.Int64
	owner := func() (string, bool) {
		n := pid.Load()
		if n == 0 || s.d.SessionOf == nil {
			return "", false
		}
		return s.d.SessionOf(acct, int(n))
	}
	follow := s.d.Tail(s.d.ProjectDir(acct), s.id, owner)
	proc, err := start(acct, args)
	if err != nil {
		return outcome{}, err
	}
	pid.Store(int64(pidOf(proc)))
	ctx, cancel := context.WithCancel(context.Background())
	limits := make(chan Limit, 1)
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		follow(ctx, func(l Limit) {
			if l.LoginRefused && !s.moved {
				return // the user started this one: claude asks them to log in
			}
			select {
			case limits <- l:
			default:
			}
		})
	}()
	defer func() { cancel(); <-watchDone }()
	exited := make(chan int, 1)
	go func() { exited <- proc.Wait() }()
	select {
	case code := <-exited:
		return outcome{code: code}, nil
	case l := <-limits:
		return outcome{code: s.stop(proc, exited), limit: l, hit: true}, nil
	}
}

// stop ends claude: SIGINT, then SIGTERM, then SIGKILL, each after a grace.
func (s *supervisor) stop(p Proc, exited <-chan int) int {
	steps := []struct {
		sig  syscall.Signal
		wait time.Duration
	}{{syscall.SIGINT, interruptGrace}, {syscall.SIGTERM, termGrace}}
	for _, st := range steps {
		_ = p.Signal(st.sig) // an exited process is fine: Wait reports it
		select {
		case code := <-exited:
			return code
		case <-s.d.After(st.wait):
		}
	}
	_ = p.Signal(syscall.SIGKILL)
	return <-exited
}
