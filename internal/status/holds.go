package status

import (
	"maps"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

// LoginHold is how long a conversation keeps off an account that refused its
// login, even when a later usage fetch says the account works.
const LoginHold = 10 * time.Minute

// Holds are the accounts one conversation must not move to yet, whatever the
// usage cache says (a mark may have failed to be written, or been replaced).
// Each lasts until its time, never longer. The zero value holds nothing.
type Holds struct {
	// Limited maps an account to when its limit has reset (its whole login
	// is held); LoggedOut maps one that refused its login (only itself).
	Limited, LoggedOut map[string]time.Time
}

// WithLimited returns h with name held as limited until until.
func (h Holds) WithLimited(name string, until time.Time) Holds {
	return Holds{Limited: withHold(h.Limited, name, until), LoggedOut: h.LoggedOut}
}

// WithLoggedOut returns h with name held as logged out until until.
func (h Holds) WithLoggedOut(name string, until time.Time) Holds {
	return Holds{Limited: h.Limited, LoggedOut: withHold(h.LoggedOut, name, until)}
}

func withHold(m map[string]time.Time, name string, until time.Time) map[string]time.Time {
	out := make(map[string]time.Time, len(m)+1)
	maps.Copy(out, m)
	out[name] = until
	return out
}

// Pick is PickSwitch without the accounts held at now.
func (h Holds) Pick(accts []registry.Account, c Cache, now time.Time) SwitchChoice {
	for name, until := range h.LoggedOut {
		if now.Before(until) {
			c = withEntry(c, CacheAccount{Name: name, State: string(usage.StateLoggedOut)})
		}
	}
	return PickSwitch(accts, c, h.Limited, now)
}
