package status

import (
	"context"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/registry"
)

func TestConfirmerTrustsAFreshBorrowedReadingOnly(t *testing.T) {
	for age, want := range map[time.Duration]int{time.Minute: 0, 4 * time.Minute: 1} {
		p, api, clock := cacheEnv(t)
		e := localEntry("w", mailA, uuidA, 10, ago(age))
		e.Borrowed, e.LastError = true, "HTTP 401"
		seedCache(t, p, e)
		got := Confirmer{Paths: p, Fetch: api.fetch, Now: clock.now}.Pick(context.Background(), []registry.Account{{Name: "w"}}, Holds{})
		if !got.Found || api.count("w") != want {
			t.Errorf("age %s: found=%v requests=%d want %d", age, got.Found, api.count("w"), want)
		}
	}
}

func TestBorrowedReadingLeavesALoginMark(t *testing.T) {
	p, _, _ := cacheEnv(t)
	seedCache(t, p, localEntry("w", mailA, uuidA, 10, ago(time.Hour)))
	if err := MarkLoggedOut(p, "w"); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportReadings(p, []Reading{peerReading(mailA, uuidA, 1, ago(0))}, nil, now); err != nil {
		t.Fatal(err)
	}
	if e := cachedEntry(t, p, "w"); e.State != "logged-out" || e.FetchedAt != nil || e.MarkedAt == nil {
		t.Fatalf("got %+v", e)
	}
}

func TestConfirmerDoesNotTrustABorrowedReadingWithoutALoginHere(t *testing.T) {
	p, api, clock := cacheEnv(t)
	e := localEntry("w", mailA, uuidA, 10, ago(time.Minute))
	e.Borrowed = true
	seedCache(t, p, e)
	noLogin := func(context.Context, registry.Account) bool { return false }

	got := Confirmer{Paths: p, Fetch: api.fetch, Now: clock.now, HasLogin: noLogin}.Pick(context.Background(), []registry.Account{{Name: "w"}}, Holds{})

	if got.Found || api.count("w") != 0 {
		t.Fatalf("found=%v requests=%d", got.Found, api.count("w"))
	}
}
