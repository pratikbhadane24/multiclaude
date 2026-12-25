package status

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

// fakeUsage answers fetches per account and counts them.
type fakeUsage struct {
	mu    sync.Mutex
	calls map[string]int
	res   map[string]usage.AccountUsage
	block <-chan struct{}
}

func (u *fakeUsage) fetch(_ context.Context, a registry.Account) usage.AccountUsage {
	if u.block != nil {
		<-u.block
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.calls == nil {
		u.calls = map[string]int{}
	}
	u.calls[a.Name]++
	res := u.res[a.Name]
	res.Account = a.Name
	return res
}

func (u *fakeUsage) count(name string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.calls[name]
}

func usedNow(five float64) usage.AccountUsage {
	reset := now.Add(3 * time.Hour)
	return usage.AccountUsage{State: usage.StateOK, Usage: &usage.Usage{
		FiveHour: usage.Window{UsedPct: f(five), ResetsAt: &reset}, SevenDay: usage.Window{UsedPct: f(10)}}}
}

// oldEntry is usedEntry fetched 8h ago.
func oldEntry(name string, five float64) CacheAccount {
	e := usedEntry(name, five, nil, name)
	at := now.Add(-8 * time.Hour)
	e.FetchedAt = &at
	return e
}

func confirmer(p paths.Paths, u *fakeUsage) Confirmer {
	return Confirmer{Paths: p, Fetch: u.fetch, Now: func() time.Time { return now }}
}

func TestConfirmSkipsAccountUsedUpElsewhere(t *testing.T) {
	// Arrange
	p := markPaths(t)
	seedCache(t, p, oldEntry("a", 0), oldEntry("b", 30))
	u := &fakeUsage{res: map[string]usage.AccountUsage{"a": usedNow(100), "b": usedNow(40)}}

	// Act
	got := confirmer(p, u).Pick(context.Background(), switchAccts("a", "b"), Holds{})

	// Assert
	if !got.Found || got.Account.Name != "b" || u.count("a") != 1 || u.count("b") != 1 {
		t.Fatalf("got %+v calls %v", got, u.calls)
	}
}

func TestConfirmTrustsRecentDataAndBackoff(t *testing.T) {
	p := markPaths(t)
	backing := oldEntry("a", 0)
	until := now.Add(time.Minute)
	backing.BackoffUntil, backing.LastError = &until, "rate limited"
	seedCache(t, p, backing, usedEntry("b", 5, nil, "b"))
	u := &fakeUsage{}

	first := confirmer(p, u).Pick(context.Background(), switchAccts("a", "b"), Holds{})
	second := confirmer(p, u).Pick(context.Background(), switchAccts("a", "b"), Holds{}.WithLimited("a", now.Add(time.Hour)))

	if first.Account.Name != "a" || second.Account.Name != "b" || len(u.calls) != 0 {
		t.Fatalf("first %+v second %+v calls %v", first, second, u.calls)
	}
}

func TestConfirmFallsBackToCacheOnFailure(t *testing.T) {
	p := markPaths(t)
	seedCache(t, p, oldEntry("a", 0))
	u := &fakeUsage{res: map[string]usage.AccountUsage{"a": {State: usage.StateAPIError, Err: "rate limited", RateLimited: true}}}

	for range 3 {
		if got := confirmer(p, u).Pick(context.Background(), switchAccts("a"), Holds{}); got.Account.Name != "a" {
			t.Fatalf("got %+v", got)
		}
	}

	if u.count("a") != 1 {
		t.Fatalf("%d requests although the account is backing off", u.count("a"))
	}
}

func TestConfirmSlowFetchFallsBackAndStillLands(t *testing.T) {
	p := markPaths(t)
	seedCache(t, p, oldEntry("a", 0))
	release := make(chan struct{})
	u := &fakeUsage{block: release, res: map[string]usage.AccountUsage{"a": usedNow(100)}}
	c := confirmer(p, u)
	c.Timeout = 20 * time.Millisecond

	got := c.Pick(context.Background(), switchAccts("a"), Holds{})
	close(release)

	if got.Account.Name != "a" {
		t.Fatalf("got %+v", got)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if cache, _ := ReadCache(p); cache.Accounts[0].State == StateLimited {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the slow fetch never reached the cache")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestConfirmConcurrentPicksShareOneRequest(t *testing.T) {
	p := markPaths(t)
	seedCache(t, p, oldEntry("a", 0))
	u := &fakeUsage{res: map[string]usage.AccountUsage{"a": usedNow(20)}}

	var wg sync.WaitGroup
	for range 7 {
		wg.Go(func() {
			if got := confirmer(p, u).Pick(context.Background(), switchAccts("a"), Holds{}); got.Account.Name != "a" {
				t.Errorf("got %+v", got)
			}
		})
	}
	wg.Wait()

	if u.count("a") != 1 {
		t.Fatalf("%d requests, want 1", u.count("a"))
	}
}

// loginMark marks name logged out at the given time.
func loginMark(t *testing.T, p paths.Paths, name string, at time.Time) {
	t.Helper()
	if err := MarkLoggedOut(p, name); err != nil {
		t.Fatal(err)
	}
	if err := updateCache(p, func(c Cache) Cache {
		return withEntry(c, stampMark(indexByName(c.Accounts)[name], at))
	}); err != nil {
		t.Fatal(err)
	}
}

func TestConfirmUsesAFixedLoginAgain(t *testing.T) {
	p := markPaths(t)
	seedCache(t, p, oldEntry("a", 0))
	loginMark(t, p, "a", now.Add(-time.Hour))
	u := &fakeUsage{res: map[string]usage.AccountUsage{"a": usedNow(20)}}

	got := confirmer(p, u).Pick(context.Background(), switchAccts("a"), Holds{})

	if got.Account.Name != "a" || u.count("a") != 1 {
		t.Fatalf("got %+v calls %v", got, u.calls)
	}
}

func TestConfirmLeavesAJustRefusedLoginAlone(t *testing.T) {
	p := markPaths(t)
	seedCache(t, p, oldEntry("a", 0))
	loginMark(t, p, "a", now.Add(-time.Minute))
	u := &fakeUsage{res: map[string]usage.AccountUsage{"a": usedNow(20)}}

	if got := confirmer(p, u).Pick(context.Background(), switchAccts("a"), Holds{}); got.Found || len(u.calls) != 0 {
		t.Fatalf("got %+v calls %v", got, u.calls)
	}
}

func TestLoginMarkAndLaterFetches(t *testing.T) {
	failed := usage.AccountUsage{State: usage.StateAPIError, Err: "HTTP 401"}
	tests := []struct {
		name  string
		res   usage.AccountUsage
		start time.Duration // request start, relative to the mark
		out   bool
	}{
		{"failed fetch keeps it", failed, time.Minute, true},
		{"success started before keeps it", usedNow(20), -time.Second, true},
		{"later success clears it", usedNow(20), time.Minute, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := markPaths(t)
			seedCache(t, p, oldEntry("a", 0))
			loginMark(t, p, "a", now)
			u := &fakeUsage{res: map[string]usage.AccountUsage{"a": tt.res}}
			at := now.Add(tt.start)

			res := NewCachedFetch(p, u.fetch, func() time.Time { return at }, false).Fetch(context.Background(), registry.Account{Name: "a"})
			// A status run then writes its rows on top.
			if err := WriteCache(p, []Row{{AccountUsage: res}}, usage.Combined{}, at); err != nil {
				t.Fatal(err)
			}

			c, _ := ReadCache(p)
			got := Holds{}.Pick(switchAccts("a"), c, at)
			if got.Found == tt.out || (res.State == usage.StateLoggedOut) != tt.out {
				t.Fatalf("pick %+v row %+v entry %+v", got, res, c.Accounts[0])
			}
		})
	}
}

func TestMarkLimitedKeepsAliasLoggedOut(t *testing.T) {
	p := markPaths(t)
	seedCache(t, p, CacheAccount{Name: "main", Email: "x@y.z"}, CacheAccount{Name: "admin", Email: "x@y.z", State: "logged-out"})
	reset := now.Add(time.Hour)

	if err := MarkLimited(p, LimitMark{Name: "main", ResetsAt: &reset}); err != nil {
		t.Fatal(err)
	}

	c, _ := ReadCache(p)
	if c.Accounts[0].State != StateLimited || c.Accounts[1].State != "logged-out" {
		t.Fatalf("got %+v", c.Accounts)
	}
}

func TestHoldsEndAndAreNotShared(t *testing.T) {
	c := Cache{Accounts: []CacheAccount{usedEntry("a", 10, nil, "X"), usedEntry("b", 50, nil, "X")}}
	base := Holds{}
	out := base.WithLoggedOut("a", now.Add(time.Minute))

	// Only a's own login is refused: b is the same user with its own login.
	if got := out.Pick(switchAccts("a", "b"), c, now); got.Account.Name != "b" {
		t.Fatalf("got %+v", got)
	}
	if got := out.Pick(switchAccts("a", "b"), c, now.Add(time.Minute)); got.Account.Name != "a" {
		t.Fatalf("hold did not end: %+v", got)
	}
	if got := base.Pick(switchAccts("a", "b"), c, now); got.Account.Name != "a" {
		t.Fatalf("base changed: %+v", got)
	}
}
