package sdkproxy

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/consts"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
)

const loginText = "Login reached its time limit · Please run /login"

func TestSwitchedLoginRefusedMovesOn(t *testing.T) {
	// Arrange
	h := newHarness(t)
	c := h.run(streamArgs, workEnv, nil)
	startTurn(t, h, c)
	c.say(t, errResult(limitText))
	c2 := expectReplacement(t, h, "", consts.ResumePrompt)
	c2.say(t, initResp)
	c2.say(t, sysInit)

	// Act
	c2.say(t, assistErr("authentication_failed", loginText))
	c2.say(t, errResult(loginText))
	h.waitTimer(minSwitchGap)
	h.clock.Advance(minSwitchGap)

	// Assert
	c3 := expectReplacement(t, h, "/acc/alt", consts.ResumePrompt)
	finishOnReplacement(t, h, c3)
	if got := fmt.Sprint(h.getRefused()); got != "[main]" || len(h.getMarks()) != 1 {
		t.Fatalf("refused %s limited %v", got, h.getMarks())
	}
	if !strings.Contains(h.stderr.String(), "run `ccm login main`") {
		t.Fatalf("stderr %q", h.stderr.String())
	}
}

func TestOwnLoginRefusedIsLeftToTheUser(t *testing.T) {
	h := newHarness(t)
	c := h.run(streamArgs, workEnv, nil)
	startTurn(t, h, c)
	for _, l := range []string{assistErr("authentication_failed", loginText), errResult(loginText)} {
		c.say(t, l)
		if got := h.out(); got != l+"\n" {
			t.Fatalf("sdk got %q", got)
		}
	}
	h.noChild()
	if len(h.getRefused()) != 0 {
		t.Fatalf("refused %v", h.getRefused())
	}
}

func TestUnpaidAccountMovesOnAtOnce(t *testing.T) {
	h := newHarness(t)
	c := h.run(streamArgs, workEnv, nil)
	startTurn(t, h, c)

	c.say(t, assistErr("oauth_org_not_allowed", "a payment is past due"))
	c.say(t, errResult("a payment is past due"))

	c2 := expectReplacement(t, h, "", consts.ResumePrompt)
	finishOnReplacement(t, h, c2)
	h.mu.Lock()
	defer h.mu.Unlock()
	if fmt.Sprint(h.unpaid) != "[work]" || len(h.refused) != 0 {
		t.Fatalf("unpaid %v refused %v", h.unpaid, h.refused)
	}
}

// confirmWith answers each confirmed pick from picks.
func confirmWith(picks <-chan status.SwitchChoice) func(*Deps) {
	return func(d *Deps) {
		d.Confirm = func([]registry.Account, status.Holds) status.SwitchChoice { return <-picks }
	}
}

func TestConfirmedPickOverridesTheCache(t *testing.T) {
	h := newHarness(t)
	picks := make(chan status.SwitchChoice, 1)
	c := h.run(streamArgs, workEnv, confirmWith(picks))
	startTurn(t, h, c)
	c.say(t, errResult(limitText)) // the cache alone would say main

	picks <- status.SwitchChoice{Account: h.accts[2], Found: true}

	expectReplacement(t, h, "/acc/alt", consts.ResumePrompt)
}

func TestInterruptIsAnsweredDuringTheCheck(t *testing.T) {
	// Arrange: a check that takes its time.
	h := newHarness(t)
	picks := make(chan status.SwitchChoice)
	c := h.run(streamArgs, workEnv, confirmWith(picks))
	startTurn(t, h, c)
	c.say(t, errResult(limitText))
	time.Sleep(50 * time.Millisecond) // let the old child stop

	// Act
	h.send(`{"type":"control_request","request_id":"i1","request":{"subtype":"interrupt"}}`)

	// Assert: answered at once, the turn ends, and the late pick is ignored.
	if got := h.out(); !strings.Contains(got, `"i1"`) {
		t.Fatalf("sdk got %q", got)
	}
	if got := h.out(); !strings.Contains(got, "hit your") {
		t.Fatalf("sdk got %q", got)
	}
	picks <- status.SwitchChoice{Account: h.accts[2], Found: true}
	h.noChild()
}

func TestSwitchCountRestartsAfterProgressWithinOneTurn(t *testing.T) {
	h := newHarness(t)
	h.accts = []registry.Account{{Name: "work", Dir: "/acc/work"}}
	c := h.run(streamArgs, workEnv, nil)
	startTurn(t, h, c)
	ev := rejected(t0.Add(-time.Hour), "five_hour")
	for range maxSwitches + 2 {
		h.clock.Advance(2 * time.Hour)
		c.say(t, ev)
		c.say(t, errResult(limitText))
		c = expectReplacement(t, h, "/acc/work", consts.ResumePrompt)
	}
}
