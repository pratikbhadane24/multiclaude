package cli

import (
	"context"

	"github.com/pratikbhadane24/multiclaude/internal/worker"
)

// removeOnWorkers removes the account on every registered worker that has
// it (asking each worker, since its list can differ from workers.json) and
// drops it from workers.json for the workers where that worked. A worker
// that fails keeps the account listed, so a rerun retries it.
func (a *App) removeOnWorkers(ctx context.Context, name string, purge bool) int {
	ws, err := worker.Load(a.Paths)
	if err != nil {
		return a.errorf("%v", err)
	}
	if len(ws) == 0 {
		return ExitOK
	}
	failed := map[string]bool{}
	for _, w := range ws {
		removed, err := a.newSetup(w.SSHHost, true).RemoveAccount(ctx, name, purge)
		switch {
		case err != nil:
			failed[w.Name] = true
			a.warnf("worker %s: could not remove %q: %v\n  retry there: ssh %s '~/.local/bin/ccm remove %s'", w.Name, name, err, w.SSHHost, name)
		case removed:
			a.printf("Removed %q on worker %s.\n", name, w.Name)
		default:
			a.printf("Worker %s does not have %q.\n", w.Name, name)
		}
	}
	if err := worker.Save(a.Paths, dropExceptFailed(ws, name, failed)); err != nil {
		return a.errorf("%v", err)
	}
	if len(failed) > 0 {
		return a.errorf("%d worker(s) still have %q (see above)", len(failed), name)
	}
	return ExitOK
}

// dropExceptFailed removes name from the account list of every worker that
// did not fail.
func dropExceptFailed(ws []worker.Worker, name string, failed map[string]bool) []worker.Worker {
	out := make([]worker.Worker, 0, len(ws))
	for _, w := range ws {
		if !failed[w.Name] {
			w = worker.WithoutAccount([]worker.Worker{w}, name)[0]
		}
		out = append(out, w)
	}
	return out
}
