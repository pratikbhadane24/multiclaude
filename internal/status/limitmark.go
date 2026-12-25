package status

import (
	"errors"
	"os"
	"strings"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

// CachedUsage returns the cached usage of each named account, in order,
// without any request: last good data (stale or not), or an api-error row
// when the cache has nothing usable for it. A missing cache yields error rows.
func CachedUsage(p paths.Paths, names []string, now time.Time) ([]usage.AccountUsage, error) {
	cache, err := ReadCache(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	byName := indexByName(cache.Accounts)
	out := make([]usage.AccountUsage, len(names))
	for i, name := range names {
		e, ok := byName[name]
		if !ok {
			out[i] = usage.AccountUsage{Account: name, State: usage.StateAPIError}
			continue
		}
		out[i] = fromCacheEntry(e, now)
	}
	return out, nil
}

// LimitMark records that an account just hit a usage limit.
type LimitMark struct {
	Name string
	// Weekly marks the 7-day window, else the 5-hour one.
	Weekly bool
	// ResetsAt replaces the window's cached reset time when set.
	ResetsAt *time.Time
}

// MarkLimited records m in the usage cache under the cache lock: the hit
// window becomes fully used and the state limited, for the account and every
// logged-in cached entry of the same login. Other fields and fetch state are kept, so
// only a fetch started after the mark replaces it with fresh data.
func MarkLimited(p paths.Paths, m LimitMark) error {
	at := time.Now()
	return updateCache(p, func(old Cache) Cache {
		next := old
		next.Accounts = make([]CacheAccount, 0, len(old.Accounts)+1)
		target, found := indexByName(old.Accounts)[m.Name]
		for _, a := range old.Accounts {
			if a.Name == m.Name || (found && a.State != string(usage.StateLoggedOut) && sameCachedLogin(a, target)) {
				a = stampMark(markedEntry(a, m), at)
			}
			next.Accounts = append(next.Accounts, a)
		}
		if !found {
			next.Accounts = append(next.Accounts, stampMark(markedEntry(CacheAccount{Name: m.Name}, m), at))
		}
		return next
	})
}

// MarkLoggedOut records in the usage cache, under the cache lock, that name's
// login was refused. Like a fetch that finds no login it clears the entry's
// usage. The mark stays until a usage fetch started after it succeeds (see
// markmerge.go), so a login that is fixed becomes usable again by itself.
func MarkLoggedOut(p paths.Paths, name string) error {
	at := time.Now()
	return updateCache(p, func(old Cache) Cache {
		e := CacheAccount{Name: name, Email: indexByName(old.Accounts)[name].Email, State: string(usage.StateLoggedOut)}
		return withEntry(old, stampMark(e, at))
	})
}

// ClearLoggedOut forgets that name was logged out, after a successful login,
// so it can be chosen at once. Any other entry is left as it is.
func ClearLoggedOut(p paths.Paths, name string) error {
	return updateCache(p, func(old Cache) Cache {
		e, ok := indexByName(old.Accounts)[name]
		if !ok || e.State != string(usage.StateLoggedOut) {
			return old
		}
		return withEntry(old, CacheAccount{Name: name, Email: e.Email})
	})
}

// sameCachedLogin reports whether two cache entries are the same login.
func sameCachedLogin(a, b CacheAccount) bool {
	if a.LoginID != "" && b.LoginID != "" {
		return a.LoginID == b.LoginID
	}
	return a.Email != "" && strings.EqualFold(a.Email, b.Email)
}

func markedEntry(e CacheAccount, m LimitMark) CacheAccount {
	out := e
	full := fullPct
	if m.Weekly {
		out.SevenDayUsed = &full
		if m.ResetsAt != nil {
			out.SevenDayResetsAt = m.ResetsAt
		}
	} else {
		out.FiveHourUsed = &full
		if m.ResetsAt != nil {
			out.FiveHourResetsAt = m.ResetsAt
		}
	}
	out.State = StateLimited
	return out
}
