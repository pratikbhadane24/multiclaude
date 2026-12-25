package cli

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"syscall"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/keychain"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
	"github.com/pratikbhadane24/multiclaude/internal/usageshare"
	"github.com/pratikbhadane24/multiclaude/internal/worker"
)

const (
	pushFlag           = "--push"
	usageExchangeUsage = usageshare.Command + " [" + pushFlag + "]"
	maxExchangeInput   = 2 << 20

	// shareWait is how long a command somebody waits for lets the workers
	// answer before it fetches by itself; refreshShareWait is the same for
	// the status line's background refresh.
	shareWait        = 2 * time.Second
	refreshShareWait = 15 * time.Second
)

// startShare launches `exe usage-exchange --push` in its own session, so
// sharing never holds up the caller; tests replace it.
var startShare = func(exe string) error {
	c := exec.Command(exe, usageshare.Command, pushFlag)
	c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := c.Start(); err != nil {
		return fmt.Errorf("start usage sharing: %w", err)
	}
	return c.Process.Release()
}

// cmdUsageExchange is hidden: the hub runs it on each worker over SSH with
// its readings on stdin and reads the worker's from stdout. With --push it is
// the hub's side, run in the background after a fetch.
func (a *App) cmdUsageExchange(ctx context.Context, args []string) int {
	if slices.Equal(args, []string{pushFlag}) {
		if err := a.hub().Exchange(ctx, usageshare.AfterChange); err != nil {
			return a.errorf("%v", err)
		}
		return ExitOK
	}
	if len(args) != 0 || isTerminal(a.In) {
		return a.usageErr(usageExchangeUsage)
	}
	in, err := io.ReadAll(io.LimitReader(a.In, maxExchangeInput))
	if err != nil {
		return a.errorf("read usage message: %v", err)
	}
	reply, err := usageshare.Answer(a.Paths, in, a.Now())
	if err != nil {
		return a.errorf("%v", err)
	}
	if _, err := a.Out.Write(reply); err != nil {
		return a.errorf("write usage message: %v", err)
	}
	return ExitOK
}

func (a *App) hub() usageshare.Hub {
	h := usageshare.NewHub(a.Paths)
	h.Now = a.Now
	if a.ShareSend != nil {
		h.Send = a.ShareSend
	}
	return h
}

// keepSharing exchanges usage with the workers in the background until the
// returned func is called.
func (a *App) keepSharing(ctx context.Context) (stop func()) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	go a.hub().Keep(ctx)
	return cancel
}

// sharedFetch makes cf ask the workers before its first request, waiting for
// them at most wait.
func (a *App) sharedFetch(cf *status.CachedFetch, wait time.Duration) *status.CachedFetch {
	return cf.LoginCheck(a.hasLogin).Before(func(ctx context.Context) {
		a.hub().Within(ctx, usageshare.Routine, wait)
	})
}

// hasLogin reports whether acct has a login on this Mac; when that cannot be
// told it counts as logged in, as a fetch would treat it.
func (a *App) hasLogin(ctx context.Context, acct registry.Account) bool {
	return keychain.MayHaveLogin(ctx, a.Runner, acct)
}

// shareFetched sends the workers what cf just fetched, in the background.
func (a *App) shareFetched(cf *status.CachedFetch) error {
	if !cf.Fetched() || a.SelfExe == "" {
		return nil
	}
	ws, err := worker.Load(a.Paths)
	if err != nil || len(ws) == 0 {
		return err
	}
	return startShare(a.SelfExe)
}

// printSharing lists the workers usage could not be shared with last time.
func (a *App) printSharing(ws []worker.Worker) {
	states, err := usageshare.Report(a.Paths)
	if err != nil {
		a.warnf("%v", err)
	}
	for _, w := range ws {
		if text := states[w.Name].Error; text != "" {
			a.printf("usage sharing with %s: %s\n", w.Name, text)
		}
	}
}
