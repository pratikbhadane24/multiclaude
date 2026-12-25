package usageshare

import (
	"context"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

// hour simulates an hour of three Macs with one login "a" whose status lines
// ask for a refresh every 30s, and returns the usage requests of each Mac.
func hour(t *testing.T, share, polling, busy, hubAwake bool) map[string]int {
	f := newFleet(t, "w1", "w2")
	requests := map[string]int{}
	start := f.now
	refresh := func(mac string) {
		api := func(context.Context, registry.Account) usage.AccountUsage {
			requests[mac]++
			five := 10.0
			if busy {
				five = f.now.Sub(start).Minutes()
			}
			return usage.AccountUsage{Email: "a@x.io", AccountUUID: "id-a", State: usage.StateOK,
				Usage: &usage.Usage{FiveHour: usage.Window{UsedPct: &five, ResetsAt: ptr(start.Add(4 * time.Hour))}}}
		}
		cf := status.NewCachedFetch(f.macs[mac], api, func() time.Time { return f.now }, false)
		if polling {
			cf = cf.Polling()
		}
		if share && mac == "hub" {
			cf = cf.Before(func(ctx context.Context) { f.hub.Within(ctx, Routine, time.Minute) })
		}
		cf.Fetch(context.Background(), registry.Account{Name: "acct-" + mac})
		if share && mac == "hub" && cf.Fetched() {
			f.exchange(AfterChange)
		}
	}
	for f.now.Before(start.Add(time.Hour)) {
		if hubAwake {
			if share {
				f.exchange(Routine)
			}
			refresh("hub")
		}
		f.now = f.now.Add(7 * time.Second)
		refresh("w1")
		f.now = f.now.Add(9 * time.Second)
		refresh("w2")
		f.now = f.now.Add(14 * time.Second)
	}
	return requests
}

func total(m map[string]int) int { return m["hub"] + m["w1"] + m["w2"] }

func TestRequestsPerHour(t *testing.T) {
	before := hour(t, false, false, true, true)
	busy, idle := hour(t, true, true, true, true), hour(t, true, true, false, true)
	asleep := hour(t, true, true, true, false)
	t.Logf("requests per hour for one login: before %v=%d, busy %v=%d, idle %v=%d, hub asleep (busy) %v=%d",
		before, total(before), busy, total(busy), idle, total(idle), asleep, total(asleep))
	if total(before) < 50 {
		t.Errorf("before=%v: the baseline is not three Macs polling", before)
	}
	if total(busy) > 24 {
		t.Errorf("busy=%v: more than about one Mac's requests", busy)
	}
	if total(idle) > 10 {
		t.Errorf("idle=%v", idle)
	}
	if asleep["hub"] != 0 || asleep["w1"] < 15 || asleep["w2"] < 15 {
		t.Errorf("hub asleep=%v: each worker goes on by itself", asleep)
	}
}
