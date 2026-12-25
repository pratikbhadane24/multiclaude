package usageshare

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
	"github.com/pratikbhadane24/multiclaude/internal/worker"
)

// fleet is a hub and its workers, joined by a fake SSH.
type fleet struct {
	t     *testing.T
	now   time.Time
	clock func() time.Time
	macs  map[string]paths.Paths
	hub   Hub
	mu    sync.Mutex
	calls map[string]int
	fail  map[string]error
}

func newFleet(t *testing.T, workers ...string) *fleet {
	t.Helper()
	f := &fleet{t: t, now: t0, macs: map[string]paths.Paths{"hub": macPaths(t)}, calls: map[string]int{}, fail: map[string]error{}}
	var ws []worker.Worker
	for _, w := range workers {
		f.macs[w] = macPaths(t)
		ws = append(ws, worker.Worker{Name: w, SSHHost: w})
	}
	if err := worker.Save(f.macs["hub"], ws); err != nil {
		t.Fatal(err)
	}
	f.clock = func() time.Time { return f.now }
	f.hub = Hub{Paths: f.macs["hub"], Now: func() time.Time { return f.clock() }, Send: f.send}
	return f
}

func (f *fleet) send(_ context.Context, host string, in []byte) ([]byte, error) {
	f.mu.Lock()
	f.calls[host]++
	err := f.fail[host]
	f.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return Answer(f.macs[host], in, f.clock())
}

// fetch gives mac's account name a reading through the real fetch cache.
func (f *fleet) fetch(mac, name, email string, five float64) {
	f.t.Helper()
	api := func(context.Context, registry.Account) usage.AccountUsage {
		return usage.AccountUsage{Account: name, Email: email, AccountUUID: "id-" + email[:1], State: usage.StateOK,
			Usage: &usage.Usage{FiveHour: usage.Window{UsedPct: &five, ResetsAt: ptr(f.now.Add(2 * time.Hour))}}}
	}
	cf := status.NewCachedFetch(f.macs[mac], api, func() time.Time { return f.now }, true)
	cf.Fetch(context.Background(), registry.Account{Name: name})
	if err := cf.Err(); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fleet) entry(mac, name string) status.CacheAccount {
	f.t.Helper()
	c, err := status.ReadCache(f.macs[mac])
	if err != nil {
		f.t.Fatal(err)
	}
	for _, e := range c.Accounts {
		if e.Name == name {
			return e
		}
	}
	return status.CacheAccount{}
}

func (f *fleet) exchange(k Kind) {
	f.t.Helper()
	if err := f.hub.Exchange(context.Background(), k); err != nil {
		f.t.Fatal(err)
	}
}

func TestExchangeSpreadsTheNewestReadingEverywhere(t *testing.T) {
	f := newFleet(t, "w1", "w2")
	for _, m := range []string{"hub", "w1", "w2"} {
		f.fetch(m, "x-"+m, "a@x.io", 10)
	}
	f.now = f.now.Add(time.Hour)
	f.fetch("w1", "x-w1", "a@x.io", 70)

	f.exchange(Routine)

	for _, m := range []string{"hub", "w1", "w2"} {
		if e := f.entry(m, "x-"+m); *e.FiveHourUsed != 70 || e.Borrowed != (m != "w1") {
			t.Errorf("%s: %+v", m, e)
		}
	}
	if f.calls["w1"] != 1 || f.calls["w2"] != 2 {
		t.Errorf("calls=%v: only the Mac that misses something is asked twice", f.calls)
	}
}

func TestExchangeRelaysLoginsAndLimitMarksTheHubDoesNotHave(t *testing.T) {
	f := newFleet(t, "w1", "w2")
	f.now = time.Now() // MarkLimited stamps real time
	f.fetch("w1", "one", "b@x.io", 10)
	f.fetch("w2", "two", "b@x.io", 5)
	if err := status.MarkLimited(f.macs["w2"], status.LimitMark{Name: "two", ResetsAt: ptr(f.now.Add(time.Hour))}); err != nil {
		t.Fatal(err)
	}
	f.now = time.Now()

	f.exchange(Routine)

	if e := f.entry("w1", "one"); e.State != status.StateLimited || e.MarkedAt == nil {
		t.Fatalf("w1 %+v", e)
	}
}

func TestExchangeIsThrottledPerKind(t *testing.T) {
	f := newFleet(t, "w1")
	f.exchange(Routine)
	f.exchange(Routine)
	if f.calls["w1"] != 1 {
		t.Fatalf("routine calls=%d", f.calls["w1"])
	}
	f.exchange(AfterChange) // news is not held back by a routine exchange
	f.exchange(AfterChange)
	if f.calls["w1"] != 2 {
		t.Fatalf("after change calls=%d", f.calls["w1"])
	}
	f.now = f.now.Add(time.Minute)
	f.exchange(Routine)
	if f.calls["w1"] != 3 {
		t.Fatalf("a minute later calls=%d", f.calls["w1"])
	}
}

func TestUnreachableWorkerBacksOffAndTheOthersGoOn(t *testing.T) {
	f := newFleet(t, "w1", "w2")
	f.fail["w1"] = errors.New("cannot connect: \x1b[31mtimed out\n" + strings.Repeat("x", 500))
	f.fetch("hub", "a", "a@x.io", 33)
	f.fetch("w2", "a2", "a@x.io", 1)
	for range 60 {
		f.now = f.now.Add(time.Minute)
		f.exchange(Routine)
	}
	if n := f.calls["w1"]; n < 5 || n > 10 {
		t.Errorf("dead worker tried %d times in an hour", n)
	}
	if f.calls["w2"] < 60 {
		t.Errorf("w2 calls=%d", f.calls["w2"])
	}
	st, err := Report(f.macs["hub"])
	if err != nil || strings.ContainsAny(st["w1"].Error, "\x1b\n") || len(st["w1"].Error) > maxErrorText || st["w1"].Error == "" || st["w2"].Error != "" {
		t.Fatalf("report=%+v err=%v", st, err)
	}
	delete(f.fail, "w1")
	f.now = f.now.Add(maxRetry)
	f.exchange(Routine)
	if st, _ := Report(f.macs["hub"]); st["w1"].Error != "" || st["w1"].Failures != 0 {
		t.Fatalf("recovered worker still reported: %+v", st["w1"])
	}
}

func TestOldWorkerIsLeftAloneUntilSynced(t *testing.T) {
	f := newFleet(t, "w1")
	f.fail["w1"] = worker.ErrNoSuchCommand
	for range 50 {
		f.exchange(Routine)
		f.now = f.now.Add(time.Minute)
	}
	if f.calls["w1"] != 1 {
		t.Fatalf("old worker asked %d times", f.calls["w1"])
	}
	if st, _ := Report(f.macs["hub"]); !strings.Contains(st["w1"].Error, "ccm worker sync w1") {
		t.Fatalf("report %+v", st)
	}
	if err := Forget(f.macs["hub"], "w1"); err != nil {
		t.Fatal(err)
	}
	f.exchange(Routine)
	if f.calls["w1"] != 2 {
		t.Fatal("a synced worker is not asked again")
	}
}

func TestInvalidAnswerIsAnError(t *testing.T) {
	f := newFleet(t, "w1")
	f.hub.Send = func(context.Context, string, []byte) ([]byte, error) { return []byte("garbage"), nil }
	f.exchange(Routine)
	if st, _ := Report(f.macs["hub"]); st["w1"].Error == "" {
		t.Fatal("no error recorded")
	}
}

func TestMacWithoutWorkersOnlySharesBetweenItsOwnNames(t *testing.T) {
	f := newFleet(t)
	if err := os.Remove(f.macs["hub"].AccountsRoot + "/workers.json"); err != nil {
		t.Fatal(err)
	}
	f.fetch("hub", "main", "a@x.io", 50)
	f.now = f.now.Add(time.Minute)
	f.fetch("hub", "admin", "a@x.io", 60)
	f.exchange(Routine)
	if e := f.entry("hub", "main"); *e.FiveHourUsed != 60 {
		t.Fatalf("main %+v", e)
	}
	if _, err := os.Stat(statePath(f.macs["hub"])); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("state file written: %v", err)
	}
}

func TestWithinReturnsWhenTheWorkerIsSlow(t *testing.T) {
	f := newFleet(t, "w1")
	release := make(chan struct{})
	f.hub.Send = func(context.Context, string, []byte) ([]byte, error) { <-release; return nil, errors.New("late") }
	done := make(chan struct{})
	started := time.Now()
	go func() { f.hub.Within(context.Background(), Routine, 50*time.Millisecond); close(done) }()
	<-done
	if d := time.Since(started); d > 2*time.Second {
		t.Fatalf("waited %s", d)
	}
	close(release)
	waitFor(t, func() bool { st, _ := Report(f.macs["hub"]); return st["w1"].Error != "" })
}

func TestKeepSharesANewLimitMarkAtOnce(t *testing.T) {
	f := newFleet(t, "w1")
	f.clock = time.Now
	f.now = time.Now()
	f.fetch("hub", "a", "a@x.io", 5)
	f.fetch("w1", "b", "a@x.io", 5)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { f.hub.keep(ctx, 10*time.Millisecond); close(done) }()
	if err := status.MarkLimited(f.macs["hub"], status.LimitMark{Name: "a", ResetsAt: ptr(time.Now().Add(time.Hour))}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return f.entry("w1", "b").State == status.StateLimited })
	cancel()
	<-done
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("timed out")
}
