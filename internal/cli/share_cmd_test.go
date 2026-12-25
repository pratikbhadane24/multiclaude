package cli

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	dashboard "github.com/pratikbhadane24/multiclaude/internal/dash"
	"github.com/pratikbhadane24/multiclaude/internal/status"
	"github.com/pratikbhadane24/multiclaude/internal/usageshare"
	"github.com/pratikbhadane24/multiclaude/internal/worker"
)

// peer is a worker as seen by the hub: it answers with one reading.
type peer struct {
	mu    sync.Mutex
	calls int
	five  float64
	at    time.Time
	err   error
}

func (p *peer) send(context.Context, string, []byte) ([]byte, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.err != nil {
		return nil, p.err
	}
	reset := p.at.Add(time.Hour)
	b, err := json.Marshal(usageshare.Message{Version: 1, SentAt: p.at, Readings: []status.Reading{{Email: workEmail,
		FiveHour: &status.CacheWindow{UsedPct: &p.five, ResetsAt: &reset}, FetchedAt: &p.at}}})
	return b, err
}

// hubEnv is a hub with worker w1, whose reading is current, and a "work"
// account whose own reading is an hour old. pushes counts detached exchanges.
func hubEnv(t *testing.T) (e *cliEnv, p *peer, pushes *int) {
	t.Helper()
	e = newCLI(t, "")
	if err := worker.Save(e.p, []worker.Worker{{Name: "w1", SSHHost: "w1"}}); err != nil {
		t.Fatal(err)
	}
	e.loginWithUsage(e.workDir, usageBody("30", "10"))
	hourAgo, old := testNow.Add(-time.Hour), 5.0
	writeUsageCache(t, e, status.CacheAccount{Name: "work", Email: workEmail, State: "ok", FiveHourUsed: &old, FetchedAt: &hourAgo})
	p = &peer{five: 77, at: testNow}
	e.app.ShareSend = p.send
	n := 0
	saved := startShare
	startShare = func(string) error { n++; return nil }
	t.Cleanup(func() { startShare = saved })
	return e, p, &n
}

func TestStatusUsesAWorkersReadingInsteadOfFetching(t *testing.T) {
	for _, args := range [][]string{{"status"}, {"status", "--refresh-cache"}} {
		e, p, pushes := hubEnv(t)
		if code := e.main(args...); code != ExitOK {
			t.Fatalf("code=%d err=%s", code, e.err)
		}
		if e.calls(e.workDir) != 0 || p.calls == 0 || *pushes != 0 {
			t.Errorf("%v: requests=%d exchanges=%d pushes=%d", args, e.calls(e.workDir), p.calls, *pushes)
		}
		if len(args) == 1 && !strings.Contains(e.out.String(), "77%") {
			t.Errorf("out=%s", e.out)
		}
	}
}

func TestStatusFetchesAndSharesWhenNoWorkerKnowsMore(t *testing.T) {
	e, p, pushes := hubEnv(t)
	p.err = errors.New("cannot connect")
	if code := e.main("status"); code != ExitOK || e.err.Len() != 0 {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
	if e.calls(e.workDir) != 1 || *pushes != 1 || !strings.Contains(e.out.String(), "30%") {
		t.Fatalf("requests=%d pushes=%d out=%s", e.calls(e.workDir), *pushes, e.out)
	}
}

func TestDashCollectUsesAWorkersReading(t *testing.T) {
	e, p, _ := hubEnv(t)
	snap := e.app.dashCollect(context.Background(), dashboard.CollectOptions{})
	if snap.CacheErr != nil || e.calls(e.workDir) != 0 || p.calls == 0 {
		t.Fatalf("err=%v requests=%d exchanges=%d", snap.CacheErr, e.calls(e.workDir), p.calls)
	}
}

func TestRefreshFlagStillFetches(t *testing.T) {
	e, _, _ := hubEnv(t)
	if e.main("status", "--refresh"); e.calls(e.workDir) != 1 {
		t.Fatalf("requests=%d", e.calls(e.workDir))
	}
}

func TestUsageExchangeAnswersOneMessage(t *testing.T) {
	five, at := 64.0, testNow
	in, err := json.Marshal(usageshare.Message{Version: 1, SentAt: testNow, Readings: []status.Reading{{Email: "WORK@EX.com", FetchedAt: &at,
		FiveHour: &status.CacheWindow{UsedPct: &five}}}})
	if err != nil {
		t.Fatal(err)
	}
	in = []byte(strings.Replace(string(in), "WORK@EX.com", strings.ToUpper(workEmail), 1))
	e := newCLI(t, string(in))
	e.loginWithUsage(e.workDir, usageBody("30", "10"))
	hourAgo := testNow.Add(-time.Hour)
	writeUsageCache(t, e, status.CacheAccount{Name: "work", Email: workEmail, State: "ok", FetchedAt: &hourAgo, LastError: "HTTP 401", Stale: true})

	if code := e.main("usage-exchange"); code != ExitOK {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
	var reply usageshare.Message
	if err := json.Unmarshal(e.out.Bytes(), &reply); err != nil || len(reply.Readings) != 1 || *reply.Readings[0].FiveHour.UsedPct != 64 {
		t.Fatalf("reply=%s err=%v", e.out, err)
	}
	if strings.Contains(e.out.String(), "401") || strings.Contains(e.out.String(), testToken) {
		t.Fatalf("reply leaks: %s", e.out)
	}
	e.resetOutput()
	if e.main("status"); e.calls(e.workDir) != 0 || !strings.Contains(e.out.String(), "64%") || strings.Contains(e.out.String(), "stale") {
		t.Fatalf("requests=%d out=%s", e.calls(e.workDir), e.out)
	}
}

func TestUsageExchangeRejectsGarbage(t *testing.T) {
	e := newCLI(t, "garbage")
	if code := e.main("usage-exchange"); code != ExitError || e.out.Len() != 0 || !strings.Contains(e.err.String(), "usage message") {
		t.Fatalf("code=%d out=%s err=%s", code, e.out, e.err)
	}
	if code := e.main("usage-exchange", "--nope"); code != ExitUsage {
		t.Fatalf("code=%d", code)
	}
}

func TestPushExchangesWithoutReadingStdin(t *testing.T) {
	e, p, _ := hubEnv(t)
	if code := e.main("usage-exchange", "--push"); code != ExitOK || p.calls == 0 || e.out.Len() != 0 {
		t.Fatalf("code=%d calls=%d out=%s err=%s", code, p.calls, e.out, e.err)
	}
}

func TestWorkerStatusShowsSharingProblems(t *testing.T) {
	e, p, _ := hubEnv(t)
	p.err = worker.ErrNoSuchCommand
	e.main("usage-exchange", "--push")
	e.resetOutput()
	if code := e.main("worker", "status"); code != ExitOK || !strings.Contains(e.out.String(), "usage sharing with w1: its ccm is too old; run: ccm worker sync w1") {
		t.Fatalf("code=%d out=%s err=%s", code, e.out, e.err)
	}
}

func TestLoggedOutHereStaysLoggedOut(t *testing.T) {
	e, _, _ := hubEnv(t)
	e.mu.Lock()
	clear(e.creds)
	e.mu.Unlock()
	if e.main("status"); !strings.Contains(e.out.String(), "logged out → ccm login work") {
		t.Fatalf("out=%s", e.out)
	}
}
