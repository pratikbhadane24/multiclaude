package cli

import (
	"context"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/autoswitch"
	"github.com/pratikbhadane24/multiclaude/internal/chats"
	"github.com/pratikbhadane24/multiclaude/internal/handoff"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
)

// watchPacing is how often a running claude's conversation is looked at and,
// after it changed, how often and how many times tidying is tried.
type watchPacing struct {
	poll, retry time.Duration
	tries       int
}

// chatWatchPacing gives a busy new copy a minute to pause long enough for
// its original to be archived; the tidying at exit catches the rest.
var chatWatchPacing = watchPacing{poll: 2 * time.Second, retry: 5 * time.Second, tries: 12}

// chatWatcher tidies the chats of cwd while claude runs: when claude moves
// to another conversation (a copy, after a switch), the one it replaced
// leaves the chat list. Nothing is printed until claude has ended.
type chatWatcher struct {
	app  *App
	cwd  string
	stop func()
}

func (a *App) newChatWatcher(cwd string) *chatWatcher {
	return &chatWatcher{app: a, cwd: cwd, stop: func() {}}
}

// follow watches proc, launched as acct with args, in place of the claude
// followed before.
func (w *chatWatcher) follow(acct registry.Account, args []string, proc autoswitch.Proc) {
	w.stop()
	withPid, ok := proc.(interface{ Pid() int })
	if !ok {
		return
	}
	dir := handoff.ConfigDir(w.app.Paths, acct)
	current := func() (string, bool) { return autoswitch.SessionOfPid(dir, withPid.Pid()) }
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan []error, 1)
	go func() { result <- w.run(ctx, chats.Requested(args), current) }()
	w.stop = func() {
		cancel()
		for _, err := range <-result {
			w.app.warnf("tidy chats: %v", err)
		}
		w.stop = func() {}
	}
}

// run tidies after each change of conversation until ctx ends and returns
// the problems of the last try.
func (w *chatWatcher) run(ctx context.Context, id string, current func() (string, bool)) (errs []error) {
	pace := chatWatchPacing
	ticker := time.NewTicker(pace.poll)
	defer ticker.Stop()
	left, next := 0, time.Time{}
	for {
		select {
		case <-ctx.Done():
			return errs
		case now := <-ticker.C:
			if cur, ok := current(); ok && cur != id {
				id, left, next = cur, pace.tries, now.Add(pace.retry)
			}
			if left == 0 || now.Before(next) {
				continue
			}
			left, next = left-1, now.Add(pace.retry)
			res := w.app.tidyFolder(w.cwd, "")
			errs = res.Errs
			if res.Hidden > 0 {
				left = 0
			}
		}
	}
}
