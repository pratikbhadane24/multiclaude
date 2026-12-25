package status

import (
	"context"
	"path/filepath"
	"sync"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

// ConfirmTimeout bounds each usage check made before moving a conversation.
const ConfirmTimeout = 8 * time.Second

// Confirmer picks the account to continue on like Holds.Pick, but checks the
// choice with a usage fetch first: another Mac may have used it up since this
// Mac's cache was written. Every request goes through CachedFetch, so data
// younger than MinFetchInterval and accounts that are backing off are never
// fetched, and a lock per account makes conversations that switch at the same
// moment share one request. When a check fails or is too slow the cache's
// answer stands.
type Confirmer struct {
	Paths paths.Paths
	Fetch FetchFunc
	Now   func() time.Time
	// HasLogin, when set, is asked before a reading from another Mac counts.
	HasLogin func(context.Context, registry.Account) bool
	// Timeout replaces ConfirmTimeout when positive.
	Timeout time.Duration
}

// Pick returns the best account not held by h, confirmed when possible.
// Logged-out accounts are checked first (not those marked within LoginHold),
// so a login fixed since is used again.
func (c Confirmer) Pick(ctx context.Context, accts []registry.Account, h Holds) SwitchChoice {
	c.check(ctx, recheckable(accts, c.cache(), c.Now()))
	checked := map[string]bool{}
	for {
		choice := h.Pick(accts, c.cache(), c.Now())
		if !choice.Found || checked[choice.Account.Name] {
			return choice
		}
		checked[choice.Account.Name] = true
		if !c.check(ctx, []registry.Account{choice.Account}) {
			return choice
		}
	}
}

// cache is the usage cache; missing or unreadable means nothing is known.
func (c Confirmer) cache() Cache {
	cache, err := ReadCache(c.Paths)
	if err != nil {
		return Cache{}
	}
	return cache
}

// recheckable are the logged-out accounts whose login may have been fixed.
func recheckable(accts []registry.Account, c Cache, now time.Time) []registry.Account {
	entries := indexByName(c.Accounts)
	var out []registry.Account
	for _, a := range accts {
		e := entries[a.Name]
		fresh := e.MarkedAt != nil && now.Sub(*e.MarkedAt) < LoginHold
		if e.State == string(usage.StateLoggedOut) && !fresh {
			out = append(out, a)
		}
	}
	return out
}

// check brings the cached usage of accts up to date; false when that took
// too long. A fetch is never cut short: it may be renewing the account's
// token, and killing claude halfway could lose the login. A slow one goes on
// in the background and still updates the cache.
func (c Confirmer) check(ctx context.Context, accts []registry.Account) bool {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = ConfirmTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, a := range accts {
		wg.Go(func() { c.fetchOnce(ctx, a) })
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

// fetchOnce fetches a's usage into the cache, one process at a time: whoever
// waited for the lock finds the result of the one before. ctx only bounds
// the wait for the lock.
func (c Confirmer) fetchOnce(ctx context.Context, a registry.Account) {
	deadline, _ := ctx.Deadline() // always set by check
	path := filepath.Join(c.Paths.AccountsRoot, cacheDirName, confirmLockPrefix+a.Name+confirmLockSuffix)
	unlock, err := lockFile(path, deadline)
	if err != nil {
		return // busy or unusable: the cache's answer stands
	}
	defer unlock()
	if ctx.Err() != nil {
		return
	}
	NewCachedFetch(c.Paths, c.Fetch, c.Now, false).LoginCheck(c.HasLogin).Fetch(context.WithoutCancel(ctx), a)
}
