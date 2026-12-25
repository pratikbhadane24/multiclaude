package status

import (
	"strings"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

// Sharing usage between Macs (see package usageshare). A login's newest
// reading and newest limit mark, from whichever Mac, are used on all of them.
// Only facts about the login travel. What is true of one Mac only (login
// state, fetch errors, backoff, account names) stays in its own cache entry.

// MaxClockSkew is the largest clock difference between two Macs that share
// usage. A limit mark is dropped only for a reading at least this much newer,
// so a skewed clock can never make a just-limited account look free.
const MaxClockSkew = 30 * time.Second

// Reading is one login's usage as sent between Macs. Without FetchedAt and
// MarkedAt it only says that the sender has the login.
type Reading struct {
	Email          string       `json:"email"`
	LoginID        string       `json:"account_uuid,omitempty"`
	FiveHour       *CacheWindow `json:"five_hour,omitempty"`
	SevenDay       *CacheWindow `json:"seven_day,omitempty"`
	SevenDayOpus   *CacheWindow `json:"seven_day_opus,omitempty"`
	SevenDaySonnet *CacheWindow `json:"seven_day_sonnet,omitempty"`
	FetchedAt      *time.Time   `json:"fetched_at,omitempty"`
	MarkedAt       *time.Time   `json:"marked_at,omitempty"`
	// Unchanged counts the fetches in a row that found the same numbers.
	Unchanged int `json:"unchanged,omitempty"`
}

// newerTime reports whether a is known and later than b (nil: never).
func newerTime(a, b *time.Time) bool { return a != nil && (b == nil || a.After(*b)) }

func sameTime(a, b *time.Time) bool { return !newerTime(a, b) && !newerTime(b, a) }

// NewerThan reports whether r has a later fetch or limit mark than o.
func (r Reading) NewerThan(o Reading) bool {
	return newerTime(r.FetchedAt, o.FetchedAt) || newerTime(r.MarkedAt, o.MarkedAt)
}

func window(used *float64, resets *time.Time) *CacheWindow {
	if used == nil && resets == nil {
		return nil
	}
	return &CacheWindow{UsedPct: used, ResetsAt: resets}
}

func shareable(e CacheAccount) bool {
	return normEmail(e.Email) != "" && e.State != string(usage.StateLoggedOut)
}

func toReading(e CacheAccount, now time.Time) Reading {
	r := Reading{Email: normEmail(e.Email), LoginID: e.LoginID}
	hasMark := markActive(e, now)
	if e.hasLastGood() || hasMark {
		r.FiveHour, r.SevenDay = window(e.FiveHourUsed, e.FiveHourResetsAt), window(e.SevenDayUsed, e.SevenDayResetsAt)
		r.SevenDayOpus, r.SevenDaySonnet = e.SevenDayOpus, e.SevenDaySonnet
		r.FetchedAt, r.Unchanged = e.FetchedAt, e.Unchanged
	}
	if hasMark {
		r.MarkedAt = e.MarkedAt
	}
	return r
}

// withReading returns e with r's usage and times; everything else is e's.
func withReading(e CacheAccount, r Reading) CacheAccount {
	five, seven := fromCacheWindow(r.FiveHour), fromCacheWindow(r.SevenDay)
	out := e
	out.FiveHourUsed, out.FiveHourResetsAt, out.SevenDayUsed, out.SevenDayResetsAt = nil, nil, nil, nil
	if five != nil {
		out.FiveHourUsed, out.FiveHourResetsAt = five.UsedPct, five.ResetsAt
	}
	if seven != nil {
		out.SevenDayUsed, out.SevenDayResetsAt = seven.UsedPct, seven.ResetsAt
	}
	out.SevenDayOpus, out.SevenDaySonnet = r.SevenDayOpus, r.SevenDaySonnet
	out.FetchedAt, out.MarkedAt, out.Unchanged = r.FetchedAt, r.MarkedAt, r.Unchanged
	out.State = string(usage.StateOK)
	if isFull(out.FiveHourUsed) || isFull(out.SevenDayUsed) {
		out.State = StateLimited
	}
	return out
}

func isFull(used *float64) bool { return used != nil && *used >= fullPct }

// Readings are the shareable facts of c: one reading per login with a known
// email, and nothing for accounts that are logged out here.
func Readings(c Cache, now time.Time) []Reading {
	var out []Reading
	for _, e := range c.Accounts {
		if shareable(e) {
			out = append(out, toReading(e, now))
		}
	}
	return MergeReadings(now, out)
}

func normEmail(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

// loginMatcher decides which readings are the same login: the same email, and
// not two known, different account ids (one person in two organizations has a
// quota in each). An unknown id matches only while the email has one known id.
type loginMatcher struct{ mixed map[string]bool }

func newLoginMatcher(rs []Reading) loginMatcher {
	first, mixed := map[string]string{}, map[string]bool{}
	for _, r := range rs {
		email := normEmail(r.Email)
		switch id := first[email]; {
		case r.LoginID == "" || id == r.LoginID:
		case id == "":
			first[email] = r.LoginID
		default:
			mixed[email] = true
		}
	}
	return loginMatcher{mixed: mixed}
}

func (m loginMatcher) same(a, b Reading) bool {
	email := normEmail(a.Email)
	if email == "" || email != normEmail(b.Email) {
		return false
	}
	if a.LoginID != "" && b.LoginID != "" {
		return a.LoginID == b.LoginID
	}
	return !m.mixed[email]
}

func (m loginMatcher) index(rs []Reading, r Reading) int {
	for i := range rs {
		if m.same(rs[i], r) {
			return i
		}
	}
	return -1
}

// MergeReadings folds readings of the same login into one: the newest fetch
// plus every limit mark that fetch does not disprove.
func MergeReadings(now time.Time, rs []Reading) []Reading {
	m := newLoginMatcher(rs)
	var out []Reading
	for _, r := range rs {
		if i := m.index(out, r); i >= 0 {
			out[i] = combine(out[i], r, now)
			continue
		}
		out = append(out, combine(r, Reading{}, now))
	}
	return out
}

// combine merges two readings of one login; on equal fetch times a wins.
func combine(a, b Reading, now time.Time) Reading {
	if newerTime(b.FetchedAt, a.FetchedAt) {
		a, b = b, a
	}
	out := withoutMark(withReading(CacheAccount{Email: a.Email, LoginID: firstNonEmpty(a.LoginID, b.LoginID)}, a))
	older, newer := a, b
	if newerTime(a.MarkedAt, b.MarkedAt) {
		older, newer = b, a
	}
	for _, r := range []Reading{older, newer} {
		mark := withReading(CacheAccount{}, r)
		if markActive(mark, now) && !disproves(out.FetchedAt, *mark.MarkedAt) {
			out = overlayMark(out, mark, now)
		}
	}
	return toReading(out, now)
}

// disproves reports whether usage fetched at fetched is certainly newer than
// a mark made at marked, on whichever Mac.
func disproves(fetched *time.Time, marked time.Time) bool {
	return fetched != nil && fetched.After(marked.Add(MaxClockSkew))
}

// applyReadings returns c with every shareable entry brought up to the
// merged readings in pool, and whether anything changed.
func applyReadings(c Cache, pool []Reading, now time.Time) (Cache, bool) {
	m := newLoginMatcher(pool)
	next, changed := c, false
	next.Accounts = make([]CacheAccount, len(c.Accounts))
	for i, e := range c.Accounts {
		next.Accounts[i] = e
		if !shareable(e) {
			continue
		}
		own := toReading(e, now)
		if j := m.index(pool, own); j >= 0 && pool[j].NewerThan(own) {
			next.Accounts[i], changed = borrow(e, pool[j]), true
		}
	}
	return next, changed
}

// borrow returns e with r's usage. A newer fetch than e's own is marked
// Borrowed, which outranks this Mac's own failure while it is fresh.
func borrow(e CacheAccount, r Reading) CacheAccount {
	out := withReading(e, r)
	if newerTime(r.FetchedAt, e.FetchedAt) {
		out.Borrowed, out.Stale = true, false
	}
	return out
}

// ImportReadings merges readings from other Macs into the usage cache, under
// the cache lock, and returns the merged readings: this Mac's and in's, also
// for logins this Mac does not have. fill completes entries first (their
// email); nil leaves them as they are. The cache's written_at stays: it says
// when this Mac last collected all of its accounts.
func ImportReadings(p paths.Paths, in []Reading, fill func(CacheAccount) CacheAccount, now time.Time) ([]Reading, error) {
	var pool []Reading
	err := updateCache(p, func(old Cache) Cache {
		filled := old
		filled.Accounts = make([]CacheAccount, len(old.Accounts))
		for i, e := range old.Accounts {
			if fill != nil {
				e = fill(e)
			}
			filled.Accounts[i] = e
		}
		pool = MergeReadings(now, append(Readings(filled, now), in...))
		next, _ := applyReadings(filled, pool, now)
		return next
	})
	return pool, err
}

// Outdated reports whether pool has something newer about a login in have.
func Outdated(have, pool []Reading) bool {
	m := newLoginMatcher(append(append([]Reading(nil), pool...), have...))
	for _, r := range have {
		if i := m.index(pool, r); i >= 0 && pool[i].NewerThan(r) {
			return true
		}
	}
	return false
}
