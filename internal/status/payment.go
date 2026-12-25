package status

import (
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

// PaymentHold is how long an account that claude refused for an unpaid
// subscription is left out before it is tried again. The usage API may go on
// answering for such an account, so a usage fetch proves nothing here.
const PaymentHold = 6 * time.Hour

// MarkPaymentDue records in the usage cache, under the cache lock, that
// claude cannot use name's subscription (a payment is past due), for the
// account and every cached entry of the same login. The mark outlives usage
// fetches; it ends at until or with ClearPaymentDue.
func MarkPaymentDue(p paths.Paths, name string, until time.Time) error {
	return setPaymentDue(p, name, until.UTC())
}

// ClearPaymentDue forgets name's mark (and its login's), after a new login.
func ClearPaymentDue(p paths.Paths, name string) error {
	return setPaymentDue(p, name, time.Time{})
}

// setPaymentDue sets the end of the mark; the zero time is "none", which
// keepPaymentDue tells apart from an entry built without knowing of a mark.
func setPaymentDue(p paths.Paths, name string, until time.Time) error {
	return updateCache(p, func(old Cache) Cache {
		target, found := indexByName(old.Accounts)[name]
		if !found {
			return withEntry(old, CacheAccount{Name: name, PaymentDueUntil: &until})
		}
		next := old
		next.Accounts = make([]CacheAccount, len(old.Accounts))
		for i, a := range old.Accounts {
			if a.Name == name || sameCachedLogin(a, target) {
				a.PaymentDueUntil = &until
			}
			next.Accounts[i] = a
		}
		return next
	})
}

// keepPaymentDue carries the marks of old that still last at now over to the
// entries of next that say nothing about them (fetch results, snapshots).
func keepPaymentDue(next, old Cache, now time.Time) Cache {
	before := indexByName(old.Accounts)
	out := next
	out.Accounts = make([]CacheAccount, len(next.Accounts))
	for i, a := range next.Accounts {
		if a.PaymentDueUntil == nil && paymentDue(before[a.Name], now) {
			a.PaymentDueUntil = before[a.Name].PaymentDueUntil
		}
		if a.PaymentDueUntil != nil && !paymentDue(a, now) {
			a.PaymentDueUntil = nil
		}
		out.Accounts[i] = a
	}
	return out
}

func paymentDue(e CacheAccount, now time.Time) bool {
	return e.PaymentDueUntil != nil && now.Before(*e.PaymentDueUntil)
}

// withPaymentDue is au shown as unusable for a missing payment when e says so.
func withPaymentDue(au usage.AccountUsage, e CacheAccount, now time.Time) usage.AccountUsage {
	if paymentDue(e, now) && au.State != usage.StateLoggedOut {
		au.State = usage.StatePaymentDue
	}
	return au
}
