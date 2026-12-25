package autoswitch

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/consts"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
)

// progressRun is how long claude must have run since the last switch for the
// chain to count as making progress: the switch count then starts again, so
// MaxSwitches only stops conversations that hop without getting anywhere.
const progressRun = 10 * time.Minute

var (
	errInterrupted = errors.New("interrupted")
	errNoReset     = errors.New("no account is free and no reset is known")
)

// afterStop handles a claude stopped on from for a limit or a refused login:
// it records that and returns the account and prompt to relaunch with, or
// ok=false with the exit code.
func (s *supervisor) afterStop(ctx context.Context, from registry.Account, out outcome) (registry.Account, string, int, bool) {
	if s.switches > 0 && s.d.Now().Sub(s.lastSwitch) >= progressRun {
		s.switches = 0
	}
	floor := s.record(from, out.limit)
	if s.switches >= MaxSwitches {
		fmt.Fprintf(s.d.Err, "ccm: %s — auto-switch stopped after %d switches\n", stopReason(from.Name, out.limit), MaxSwitches)
		return registry.Account{}, "", out.code, false
	}
	next, waited, err := s.nextAccount(ctx, max(s.gapLeft(), floor))
	switch {
	case errors.Is(err, errInterrupted):
		return registry.Account{}, "", exitInterrupted, false
	case err != nil:
		fmt.Fprintf(s.d.Err, "ccm: auto-switch stopped: %v\n", err)
		return registry.Account{}, "", out.code, false
	}
	now := s.d.Now()
	if waited {
		fmt.Fprintf(s.d.Err, "ccm: usage is available again — continuing on %s\n", next.Name)
		s.switches, s.guard = 0, s.guard.relaunched(next.Name, now)
	} else {
		fmt.Fprintf(s.d.Err, "ccm: %s — continuing on %s\n", stopReason(from.Name, out.limit), next.Name)
		s.switches++
	}
	s.lastSwitch = now
	return next, cmp.Or(s.d.PromptOverride, consts.ResumePrompt), 0, true
}

func stopReason(name string, l Limit) string {
	if l.LoginRefused {
		return name + " needs a new login"
	}
	if l.PaymentDue {
		return name + " cannot be used until it is paid"
	}
	return name + " hit its limit"
}

// record notes why from stopped, in the cache for every ccm and in s.holds
// for this chain, and returns the least wait before the next relaunch.
func (s *supervisor) record(from registry.Account, l Limit) time.Duration {
	now := s.d.Now()
	if l.LoginRefused {
		fmt.Fprintf(s.d.Err, "ccm: the login of %s was refused — run `ccm login %s` to use it again\n", from.Name, from.Name)
		s.holds = s.holds.WithLoggedOut(from.Name, now.Add(status.LoginHold))
		if err := s.d.MarkLoggedOut(from); err != nil {
			fmt.Fprintf(s.d.Err, "ccm: warning: could not record that %s is logged out: %v\n", from.Name, err)
		}
		return 0
	}
	if l.PaymentDue {
		s.recordPaymentDue(from, now.Add(status.PaymentHold))
		return 0
	}
	resets, err := s.d.Mark(from, l, now)
	if err != nil {
		fmt.Fprintf(s.d.Err, "ccm: warning: could not record the limit of %s: %v\n", from.Name, err)
	}
	s.holds = s.holds.WithLimited(from.Name, resets.Add(status.ResetGrace))
	return s.guardHit(from.Name)
}

// recordPaymentDue keeps from out of this chain and every other until until.
func (s *supervisor) recordPaymentDue(from registry.Account, until time.Time) {
	fmt.Fprintf(s.d.Err, "ccm: claude refused the subscription of %s, usually because a payment is past due — see claude.ai/settings/billing; not using it for %s\n",
		from.Name, status.FormatDuration(status.PaymentHold))
	s.holds = s.holds.WithLoggedOut(from.Name, until)
	if err := s.d.MarkPaymentDue(from, until); err != nil {
		fmt.Fprintf(s.d.Err, "ccm: warning: could not record that %s is unpaid: %v\n", from.Name, err)
	}
}

// guardHit records a hit on name in the reset guard and returns the least
// wait before the next relaunch, announcing a backoff.
func (s *supervisor) guardHit(name string) time.Duration {
	now := s.d.Now()
	g, quick := s.guard.hit(name, now)
	s.guard = g
	if quick {
		fmt.Fprintf(s.d.Err, "ccm: %s hit its limit again within %s of its reset — backing off %s\n",
			name, status.FormatDuration(quickRehit), status.FormatDuration(g.backoff))
	}
	return g.floor(now)
}

// gapLeft is how long to wait so two switches are MinSwitchGap apart.
func (s *supervisor) gapLeft() time.Duration {
	if s.switches == 0 {
		return 0 // first switch of a chain (or right after a reset wait)
	}
	return max(0, MinSwitchGap-s.d.Now().Sub(s.lastSwitch))
}

// nextAccount is the best account to continue on once hold has passed. With
// none free it waits for the soonest reset (waited is then true) and chooses
// again among everything that is free by then.
func (s *supervisor) nextAccount(ctx context.Context, hold time.Duration) (next registry.Account, waited bool, err error) {
	readyAt := s.d.Now().Add(hold)
	for {
		now := s.d.Now()
		ready := !now.Before(readyAt)
		choice, err := s.d.Pick(s.holds, now)
		if err == nil && s.d.Confirm != nil && (ready || !choice.Found) {
			choice, err = s.d.Confirm(ctx, s.holds)
		}
		if err != nil {
			return registry.Account{}, false, err
		}
		if !choice.Found {
			if choice.WaitUntil == nil {
				return registry.Account{}, false, errNoReset
			}
			waited = true
			if !s.waitForReset(ctx, *choice.WaitUntil, readyAt) {
				return registry.Account{}, false, errInterrupted
			}
			continue
		}
		if !s.sleep(ctx, readyAt.Sub(now)) {
			return registry.Account{}, false, errInterrupted
		}
		if ready {
			return choice.Account, waited, nil
		}
	}
}

// waitForReset waits until an account frees up at free (its reset plus
// status.ResetGrace), but at least until readyAt; false means ctx ended first.
func (s *supervisor) waitForReset(ctx context.Context, free, readyAt time.Time) bool {
	now := s.d.Now()
	wait := max(free.Sub(now), readyAt.Sub(now))
	fmt.Fprintf(s.d.Err, "ccm: all accounts are limited — next reset %s (in %s); waiting, Ctrl-C to stop\n",
		free.Add(-status.ResetGrace).Local().Format(resetTimeLayout), status.FormatDuration(wait))
	if !s.sleep(ctx, wait) {
		fmt.Fprintln(s.d.Err, "ccm: stopped waiting")
		return false
	}
	return true
}

// sleep waits d (nothing when d <= 0); false means ctx ended first.
func (s *supervisor) sleep(ctx context.Context, d time.Duration) bool {
	if d <= 0 {
		return ctx.Err() == nil
	}
	select {
	case <-ctx.Done():
		return false
	case <-s.d.After(d):
		return true
	}
}
