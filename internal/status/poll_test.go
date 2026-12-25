package status

import (
	"context"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

func pollOnce(cf *CachedFetch, name string) usage.AccountUsage {
	return cf.Fetch(context.Background(), registry.Account{Name: name})
}

func TestBorrowedReadingWaitsLongerThanItsOwner(t *testing.T) {
	p, api, clock := cacheEnv(t)
	e := localEntry("w", mailA, uuidA, 80, ago(4*time.Minute))
	e.Borrowed, e.LastError = true, "HTTP 401"
	seedCache(t, p, e)

	res := pollOnce(NewCachedFetch(p, api.fetch, clock.now, false).Polling(), "w")
	if api.count("w") != 0 || *res.Usage.FiveHour.UsedPct != 80 || res.Stale {
		t.Fatalf("requests=%d res=%+v", api.count("w"), res)
	}
	// A check before a switch keeps the strict interval.
	pollOnce(NewCachedFetch(p, api.fetch, clock.now, false), "w")
	if api.count("w") != 1 {
		t.Fatalf("strict requests=%d", api.count("w"))
	}
	if e := cachedEntry(t, p, "w"); e.Borrowed || e.LastError != "" {
		t.Fatalf("own fetch left %+v", e)
	}
}

func TestStrictFetchAcceptsAFreshBorrowedReading(t *testing.T) {
	p, api, clock := cacheEnv(t)
	e := localEntry("w", mailA, uuidA, 80, ago(time.Minute))
	e.Borrowed, e.LastError = true, "HTTP 401"
	seedCache(t, p, e)
	if pollOnce(NewCachedFetch(p, api.fetch, clock.now, false), "w"); api.count("w") != 0 {
		t.Fatalf("requests=%d", api.count("w"))
	}
}

func TestIdleAccountIsPolledLessOften(t *testing.T) {
	p, api, clock := cacheEnv(t)
	used := 40.0
	api.next = func(name string) usage.AccountUsage { return okUsage(name, used) }
	poll := func() { pollOnce(NewCachedFetch(p, api.fetch, clock.now, false).Polling(), "w") }
	for m := 0; m < 60; m++ {
		poll()
		clock.advance(time.Minute)
	}
	if got := api.count("w"); got != 8 { // minutes 0, 3, 9, 19, 29, 39, 49, 59
		t.Fatalf("idle requests in an hour=%d", got)
	}
	used = 50
	clock.advance(MaxPollInterval)
	poll()
	clock.advance(MinFetchInterval)
	poll()
	if got := api.count("w"); got != 10 {
		t.Fatalf("requests after it became busy=%d", got)
	}
}

func TestBeforeFetchRunsOnceAndOnlyWhenAFetchIsDue(t *testing.T) {
	p, api, clock := cacheEnv(t)
	calls := 0
	hook := func(context.Context) {
		calls++
		seedCache(t, p, localEntry("w", mailA, uuidA, 80, ago(time.Minute)))
	}
	cf := NewCachedFetch(p, api.fetch, clock.now, false).Before(hook)
	if res := pollOnce(cf, "w"); calls != 1 || api.count("w") != 0 || *res.Usage.FiveHour.UsedPct != 80 {
		t.Fatalf("hook=%d requests=%d res=%+v", calls, api.count("w"), res)
	}
	pollOnce(cf, "other")
	if calls != 1 || cf.Fetched() != true {
		t.Fatalf("hook=%d fetched=%v", calls, cf.Fetched())
	}
	fresh := NewCachedFetch(p, api.fetch, clock.now, false).Before(hook)
	if pollOnce(fresh, "w"); calls != 1 || fresh.Fetched() {
		t.Fatalf("hook ran for a fresh entry: %d", calls)
	}
}

func TestBorrowedReadingDoesNotHideAMissingLogin(t *testing.T) {
	p, api, clock := cacheEnv(t)
	e := localEntry("w", mailA, uuidA, 80, ago(time.Minute))
	e.Borrowed = true
	seedCache(t, p, e)
	cf := NewCachedFetch(p, api.fetch, clock.now, false).LoginCheck(func(context.Context, registry.Account) bool { return false })
	if res := pollOnce(cf, "w"); res.State != usage.StateLoggedOut || api.count("w") != 0 {
		t.Fatalf("res=%+v requests=%d", res, api.count("w"))
	}
	if e := cachedEntry(t, p, "w"); e.State != "logged-out" {
		t.Fatalf("entry %+v", e)
	}
}

func TestRepeated401BacksOffFurther(t *testing.T) {
	p, api, clock := cacheEnv(t)
	api.next = func(name string) usage.AccountUsage {
		return usage.AccountUsage{Account: name, State: usage.StateAPIError, Err: "HTTP 401"}
	}
	for m := 0; m < 60; m++ {
		pollOnce(NewCachedFetch(p, api.fetch, clock.now, false).Polling(), "w")
		clock.advance(time.Minute)
	}
	if got := api.count("w"); got != 7 { // 0, 5, 15, 25, 35, 45, 55
		t.Fatalf("attempts=%d", got)
	}
}

func TestSnapshotNeverPutsOldNumbersOnANewerReading(t *testing.T) {
	p, api, clock := cacheEnv(t)
	seedCache(t, p, localEntry("w", mailA, uuidA, 10, ago(time.Minute)))
	res := pollOnce(NewCachedFetch(p, api.fetch, clock.now, false), "w") // the snapshot's row
	newer := localEntry("w", mailA, uuidA, 90, ago(0))
	newer.Borrowed = true
	seedCache(t, p, newer) // another Mac's reading lands meanwhile

	if err := WriteCache(p, []Row{{AccountUsage: res}}, usage.Combined{}, clock.t); err != nil {
		t.Fatal(err)
	}
	if e := cachedEntry(t, p, "w"); *e.FiveHourUsed != 90 || !e.Borrowed || !e.FetchedAt.Equal(*ago(0)) {
		t.Fatalf("got %+v", e)
	}
}

func TestSnapshotOfADuplicateLoginKeepsTheReadingsTime(t *testing.T) {
	p, _, clock := cacheEnv(t)
	seedCache(t, p, localEntry("main", mailA, uuidA, 50, ago(time.Minute)), localEntry("admin", mailA, uuidA, 5, ago(9*time.Hour)))
	row := Row{AccountUsage: fromCacheEntry(cachedEntry(t, p, "main"), clock.t), Aliases: []string{"admin"}}
	if err := WriteCache(p, []Row{row}, usage.Combined{}, clock.t); err != nil {
		t.Fatal(err)
	}
	if e := cachedEntry(t, p, "admin"); *e.FiveHourUsed != 50 || !e.FetchedAt.Equal(*ago(time.Minute)) {
		t.Fatalf("got %+v", e)
	}
}

func TestAnotherLoginsEmailIsNotKept(t *testing.T) {
	prev := localEntry("main", "old@x.io", "uuid-old", 5, ago(time.Hour))
	res := okUsage("main", 7)
	res.Email, res.AccountUUID = "", "uuid-new"
	if e := nextCacheEntry(prev, "main", res, now); e.Email != "" {
		t.Fatalf("email %q belongs to the previous login", e.Email)
	}
}
