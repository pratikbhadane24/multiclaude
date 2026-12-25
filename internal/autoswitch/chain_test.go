package autoswitch

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/consts"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

// run1 scripts one claude run of a cache-backed chain: it lasts until the
// clock reads until, then hits a limit (or a refused login), or exits.
type run1 struct {
	until  time.Time
	reset  string
	login  bool
	unpaid bool
	exit   bool
}

// cacheHarness runs a chain against the real picker and usage cache, with a
// fake clock and fake claude processes.
type cacheHarness struct {
	*harness
	runs []run1
}

func (c *cacheHarness) deps(d Deps) Deps {
	base := c.harness.deps()
	d.Start, d.RelaunchArgs, d.ProjectDir = c.start, base.RelaunchArgs, base.ProjectDir
	d.Now, d.After, d.Err = base.Now, base.After, base.Err
	d.Tail = func(string, string, Owner) Follower {
		r := c.runs[len(c.launches)]
		return func(ctx context.Context, onLimit func(Limit)) {
			if !r.exit {
				onLimit(Limit{Text: "limit", Reset: r.reset, LoginRefused: r.login, PaymentDue: r.unpaid})
			}
			<-ctx.Done()
		}
	}
	return d
}

func (c *cacheHarness) start(a registry.Account, args []string) (Proc, error) {
	r := c.runs[len(c.launches)]
	c.launches = append(c.launches, launchRec{a.Name, args})
	c.mu.Lock()
	if r.until.After(c.now) {
		c.now = r.until
	}
	c.mu.Unlock()
	p := newFakeProc(syscall.SIGINT)
	if r.exit {
		p.Exit(0)
	}
	return p, nil
}

func (c *cacheHarness) accounts() string {
	names := make([]string, len(c.launches))
	for i, l := range c.launches {
		names[i] = l.acct
	}
	return strings.Join(names, " ")
}

// weekly is a cache entry with an idle 5h window and the given weekly use.
func weekly(name string, used float64, resets time.Time) status.CacheAccount {
	return status.CacheAccount{Name: name, LoginID: name, State: "ok", SevenDayUsed: &used, SevenDayResetsAt: &resets}
}

// scriptedPicks answers the first picks with order, then with next.
func scriptedPicks(order []string, next func(status.Holds, time.Time) (status.SwitchChoice, error)) func(status.Holds, time.Time) (status.SwitchChoice, error) {
	i := 0
	return func(h status.Holds, now time.Time) (status.SwitchChoice, error) {
		if i < len(order) {
			i++
			return status.SwitchChoice{Account: acct(order[i-1]), Found: true}, nil
		}
		return next(h, now)
	}
}

// TestRunReusesAccountsWhoseLimitHasReset replays the chain of 24-25 Dec: at
// 03:44 inbox1 and inbox3 had reset hours ago, so the conversation must move
// to the better of the two at once instead of "waiting for a reset" on main.
func TestRunReusesAccountsWhoseLimitHasReset(t *testing.T) {
	// Arrange
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, time.UTC) }
	week := func(days int) time.Time { return at(25, 12, 0).AddDate(0, 0, days) }
	p := setup(t, []string{"inbox1", "inbox2", "inbox3", "inbox4"},
		weekly("main", 60, week(5)),
		weekly("inbox1", 60, week(6)),
		weekly("inbox2", 60, week(4)),
		weekly("inbox3", 20, week(2)),
		weekly("inbox4", 60, week(3)),
	)
	// The first hops are scripted to the observed order.
	h := &cacheHarness{harness: &harness{now: at(24, 20, 0)}, runs: []run1{
		{until: at(24, 21, 49), reset: "1:20am (UTC)"},
		{until: at(24, 23, 3), reset: "12:50am (UTC)"},
		{until: at(25, 0, 29), reset: "3am (UTC)"},
		{until: at(25, 2, 7), reset: "5:20am (UTC)"},
		{until: at(25, 3, 44), reset: "5:30am (UTC)"},
		{exit: true},
	}}
	order := []string{"inbox3", "main", "inbox2", "inbox4"}
	d := h.deps(NewDeps(p))
	d.Pick = scriptedPicks(order, d.Pick)

	// Act
	Run(context.Background(), d, acct("inbox1"), nil, sid)

	// Assert: inbox3 has the most weekly quota at risk of expiring.
	if got := h.accounts(); got != "inbox1 inbox3 main inbox2 inbox4 inbox3" {
		t.Fatalf("launches %s\n%s", got, h.err.String())
	}
	if w := longWaits(h.waits); len(w) != 0 {
		t.Fatalf("waited %v although accounts were free\n%s", w, h.err.String())
	}
	if want := consts.ResumePrompt; h.launches[5].args[2] != want {
		t.Fatalf("prompt %q", h.launches[5].args[2])
	}
}

// TestRunAfterAWaitPicksTheBestFreeAccount: two accounts free up at the same
// reset; the better one is used, not the first in registry order.
func TestRunAfterAWaitPicksTheBestFreeAccount(t *testing.T) {
	// Arrange
	reset := pickNow.Add(time.Hour)
	limited := func(e status.CacheAccount) status.CacheAccount {
		e.FiveHourUsed, e.FiveHourResetsAt = pf(100), &reset
		return e
	}
	p := setup(t, []string{"a", "b"},
		limited(weekly("main", 50, *tp(100 * time.Hour))),
		limited(weekly("a", 50, *tp(20 * time.Hour))),
		weekly("b", 50, *tp(100 * time.Hour)),
	)
	h := &cacheHarness{harness: &harness{now: pickNow}, runs: []run1{{reset: "3pm (UTC)"}, {exit: true}}}

	// Act
	code := Run(context.Background(), h.deps(NewDeps(p)), acct("b"), nil, sid)

	// Assert
	if code != 0 || h.accounts() != "b a" {
		t.Fatalf("code=%d launches %s\n%s", code, h.accounts(), h.err.String())
	}
	if w := longWaits(h.waits); len(w) != 1 || w[0] != time.Hour+status.ResetGrace {
		t.Fatalf("waits %v", w)
	}
}

// TestRunConfirmsStaleChoice: the best account by the 8h old cache was used
// up by another Mac; the check finds out before the conversation moves there.
func TestRunConfirmsStaleChoice(t *testing.T) {
	// Arrange
	p := setup(t, []string{"a", "b"},
		weekly("main", 50, *tp(100 * time.Hour)),
		weekly("a", 10, *tp(20 * time.Hour)),
		weekly("b", 50, *tp(100 * time.Hour)),
	)
	var mu sync.Mutex
	fetched := map[string]int{}
	fetch := func(_ context.Context, a registry.Account) usage.AccountUsage {
		mu.Lock()
		defer mu.Unlock()
		fetched[a.Name]++
		five := usage.Window{UsedPct: pf(20), ResetsAt: tp(10 * time.Hour)}
		if a.Name == "a" {
			five.UsedPct = pf(100)
		}
		return usage.AccountUsage{Account: a.Name, State: usage.StateOK, AccountUUID: a.Name,
			Usage: &usage.Usage{FiveHour: five, SevenDay: usage.Window{UsedPct: pf(50), ResetsAt: tp(100 * time.Hour)}}}
	}
	h := &cacheHarness{harness: &harness{now: pickNow.Add(8 * time.Hour)}, runs: []run1{{reset: "9pm (UTC)"}, {exit: true}}}
	d := h.deps(NewDeps(p))
	d.Confirm = ConfirmWith(status.Confirmer{Paths: p, Fetch: fetch, Now: d.Now})

	// Act
	Run(context.Background(), d, acct("main"), nil, sid)

	// Assert
	if h.accounts() != "main b" || fetched["a"] != 1 || fetched["b"] != 1 || fetched["main"] != 0 {
		t.Fatalf("launches %s fetched %v\n%s", h.accounts(), fetched, h.err.String())
	}
}

func TestRunMovesOnWhenASwitchedLoginIsRefused(t *testing.T) {
	h := &harness{
		steps: []step{{limit: true, exitOn: syscall.SIGINT}, {login: true, exitOn: syscall.SIGINT}, {code: 0}},
		pick:  pickFrom("a", "b", "c"), reset: noReset,
	}

	code := Run(context.Background(), h.deps(), acct("a"), nil, sid)

	if code != 0 || len(h.launches) != 3 || h.launches[2].acct != "c" {
		t.Fatalf("code=%d launches=%+v err=%s", code, h.launches, h.err.String())
	}
	if fmt.Sprint(h.marked) != "[a]" || fmt.Sprint(h.loggedOut) != "[b]" {
		t.Fatalf("limited=%v logged out=%v", h.marked, h.loggedOut)
	}
	if !strings.Contains(h.err.String(), "run `ccm login b`") || !strings.Contains(h.err.String(), "continuing on c") {
		t.Fatalf("err=%q", h.err.String())
	}
	if want := consts.ResumePrompt; h.launches[2].args[2] != want {
		t.Fatalf("prompt %q", h.launches[2].args[2])
	}
}

func TestRunLeavesARefusedLoginToTheUserWhoStartedIt(t *testing.T) {
	h := &harness{steps: []step{{login: true, userExit: true, code: 1}}, pick: pickFrom("b"), reset: noReset}

	code := Run(context.Background(), h.deps(), acct("a"), nil, sid)

	if code != 1 || len(h.launches) != 1 || len(h.loggedOut) != 0 || h.err.Len() != 0 {
		t.Fatalf("code=%d launches=%+v loggedOut=%v err=%q", code, h.launches, h.loggedOut, h.err.String())
	}
}

// TestRunMarksRefusedLoginInTheCache: the mark alone (no fetch)
// keeps the account out, and its return needs a working login.
func TestRunMarksRefusedLoginInTheCache(t *testing.T) {
	p := setup(t, []string{"a", "b"},
		weekly("main", 50, *tp(100 * time.Hour)),
		weekly("a", 10, *tp(20 * time.Hour)),
		weekly("b", 50, *tp(100 * time.Hour)),
	)
	h := &cacheHarness{harness: &harness{now: pickNow}, runs: []run1{{reset: "3pm (UTC)"}, {login: true}, {exit: true}}}

	Run(context.Background(), h.deps(NewDeps(p)), acct("main"), nil, sid)

	if h.accounts() != "main a b" {
		t.Fatalf("launches %s\n%s", h.accounts(), h.err.String())
	}
	if got := mustPick(t, p, held("main", "b")); got.Found {
		t.Fatalf("picked %+v, want a kept out by its mark", got)
	}
}

// TestRunMovesOnFromAnUnpaidAccount: also when the user started on it, since
// nothing they do in that session could fix it.
func TestRunMovesOnFromAnUnpaidAccount(t *testing.T) {
	p := setup(t, []string{"a", "b"},
		weekly("main", 50, *tp(100 * time.Hour)),
		weekly("a", 10, *tp(20 * time.Hour)),
		weekly("b", 50, *tp(100 * time.Hour)),
	)
	h := &cacheHarness{harness: &harness{now: pickNow}, runs: []run1{{unpaid: true}, {unpaid: true}, {exit: true}}}

	code := Run(context.Background(), h.deps(NewDeps(p)), acct("main"), nil, sid)

	if code != 0 || h.accounts() != "main a b" {
		t.Fatalf("code %d launches %s\n%s", code, h.accounts(), h.err.String())
	}
	if !strings.Contains(h.err.String(), "claude.ai/settings/billing") {
		t.Fatalf("err = %q", h.err.String())
	}
}

func TestRunCountsOnlySwitchesWithoutProgress(t *testing.T) {
	// Arrange: twice MaxSwitches hours-long runs, each ending in a limit.
	steps := limitSteps(2*MaxSwitches, step{code: 0})
	for i := range steps {
		steps[i].elapse = 2 * time.Hour
	}
	n := 0
	h := &harness{steps: steps, reset: noReset, pick: func([]string) (registry.Account, bool) {
		n++
		return acct(fmt.Sprintf("x%d", n)), true
	}}

	// Act
	code := Run(context.Background(), h.deps(), acct("a"), nil, sid)

	// Assert
	if code != 0 || len(h.launches) != len(steps) {
		t.Fatalf("code=%d launches=%d err=%s", code, len(h.launches), h.err.String())
	}
}
