package status

import (
	"context"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

// How often dashboards, `ccm status` and the status line fetch an account.
// Checks before a switch keep MinFetchInterval (see CachedFetch.Polling).
const (
	// MaxPollInterval is the longest a polled reading is reused on the Mac
	// that fetched it.
	MaxPollInterval = 10 * time.Minute
	// LoanGrace is how much longer a reading from another Mac is reused, so
	// that Mac fetches the next one and shares it before this one would.
	LoanGrace = 3 * time.Minute
	// maxUnchanged is enough doublings of MinFetchInterval to pass
	// MaxPollInterval; counting further is pointless.
	maxUnchanged = 2

	errUnauthorized = "HTTP 401"
)

// unauthorizedBackoff is the wait after consecutive HTTP 401s (the last step
// repeats): each attempt costs two requests, and the token stays expired
// until claude runs as that account.
var unauthorizedBackoff = []time.Duration{5 * time.Minute, 10 * time.Minute}

// Polling makes c reuse readings longer: twice as long each time a fetch
// found nothing new (up to MaxPollInterval), plus LoanGrace for readings from
// another Mac. It returns c.
func (c *CachedFetch) Polling() *CachedFetch {
	c.polling = true
	return c
}

// Before runs hook once, before c's first request, and only if there is one:
// it can bring in readings from elsewhere that make the request unnecessary.
// It returns c.
func (c *CachedFetch) Before(hook func(context.Context)) *CachedFetch {
	c.before = hook
	return c
}

// LoginCheck sets the check made before a reading from another Mac is served:
// it says nothing about whether this Mac is still logged in. It returns c.
func (c *CachedFetch) LoginCheck(has func(context.Context, registry.Account) bool) *CachedFetch {
	c.hasLogin = has
	return c
}

// Fetched reports whether c got new usage from the API.
func (c *CachedFetch) Fetched() bool { return c.fetched.Load() }

// current is a's cache entry, and whether it can be served without a request.
// When it cannot, the Before hook gets one chance to improve it.
func (c *CachedFetch) current(ctx context.Context, a registry.Account, now time.Time) (CacheAccount, bool) {
	e, has := c.load(a.Name)
	if has && c.servable(e, now) {
		return e, true
	}
	if c.before == nil || c.force {
		return e, false
	}
	c.once.Do(func() { c.before(ctx) })
	e, has = c.load(a.Name)
	return e, has && c.servable(e, now)
}

// lostLogin reports whether e is another Mac's reading while a has no login
// here any more.
func (c *CachedFetch) lostLogin(ctx context.Context, a registry.Account, e CacheAccount) bool {
	return e.Borrowed && c.hasLogin != nil && !c.hasLogin(ctx, a)
}

// maxAge is how old a reading may be to be served without a request.
func (c *CachedFetch) maxAge(e CacheAccount) time.Duration {
	if !c.polling {
		return MinFetchInterval
	}
	return pollInterval(e)
}

func pollInterval(e CacheAccount) time.Duration {
	wait := min(MinFetchInterval<<min(max(e.Unchanged, 0), maxUnchanged), MaxPollInterval)
	if e.Borrowed {
		wait += LoanGrace
	}
	return wait
}

// withoutOwnFailure hides this Mac's last failed fetch while a fresh reading
// from another Mac stands in for it.
func withoutOwnFailure(e CacheAccount, now time.Time) CacheAccount {
	if !e.Borrowed || !e.hasLastGood() || now.Sub(*e.FetchedAt) >= pollInterval(e) {
		return e
	}
	out := e
	out.LastError, out.RateLimited, out.BackoffUntil = "", false, nil
	return out
}

// unchangedSince is next's Unchanged count: one more than prev's when both
// report the same percentages, else 0.
func unchangedSince(prev, next CacheAccount) int {
	if !prev.hasLastGood() || !samePct(prev.FiveHourUsed, next.FiveHourUsed) || !samePct(prev.SevenDayUsed, next.SevenDayUsed) ||
		!samePct(windowPct(prev.SevenDayOpus), windowPct(next.SevenDayOpus)) ||
		!samePct(windowPct(prev.SevenDaySonnet), windowPct(next.SevenDaySonnet)) {
		return 0
	}
	return min(prev.Unchanged+1, maxUnchanged)
}

func windowPct(w *CacheWindow) *float64 {
	if w == nil {
		return nil
	}
	return w.UsedPct
}

func samePct(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// failureLadder is the backoff steps for a failed fetch; nil means a fixed
// ErrorBackoff.
func failureLadder(res usage.AccountUsage) []time.Duration {
	switch {
	case res.RateLimited:
		return RateLimitBackoff
	case res.Err == errUnauthorized:
		return unauthorizedBackoff
	}
	return nil
}

// knownEmail is prev's email unless res shows that another login is in use.
func knownEmail(prev CacheAccount, res usage.AccountUsage) string {
	if prev.LoginID != "" && res.AccountUUID != "" && prev.LoginID != res.AccountUUID {
		return res.Email
	}
	return firstNonEmpty(res.Email, prev.Email)
}
