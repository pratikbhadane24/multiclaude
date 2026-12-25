package sdkproxy

import (
	"cmp"
	"syscall"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/consts"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
)

// accounts loads the registry; on failure only the current account is known.
func (s *session) accounts() []registry.Account {
	if s.d.Accounts != nil {
		list, err := s.d.Accounts()
		if err == nil {
			return list
		}
		s.logf("cannot read accounts: %v", err)
	}
	if s.acctKnown {
		return []registry.Account{s.acct}
	}
	return nil
}

func (s *session) cache() status.Cache {
	if s.d.ReadCache == nil {
		return status.Cache{}
	}
	c, err := s.d.ReadCache()
	if err != nil {
		return status.Cache{} // missing or unreadable: every account is unknown
	}
	return c
}

// chooseStart picks the starting account: the env's, unless the cache says
// it is limited and another account is free.
func (s *session) chooseStart() {
	accts := s.accounts()
	s.acct, s.acctKnown = currentAccount(s.env, s.d.Paths, accts)
	if !s.acctKnown {
		return
	}
	now, cache := s.d.Clock.Now(), s.cache()
	for _, e := range cache.Accounts {
		if e.Name != s.acct.Name {
			continue
		}
		until, limited := status.EntryLimitedUntil(e, now)
		if !limited {
			return
		}
		hold := now.Add(defaultLimitHold)
		if until != nil {
			hold = *until
		}
		choice := status.PickSwitch(accts, cache, map[string]time.Time{s.acct.Name: hold}, now)
		if choice.Found {
			s.logf("%s is limited — starting on %s", s.acct.Name, choice.Account.Name)
			s.limitedFrom, s.moved = s.acct.Name, true
			s.acct, s.env = choice.Account, envFor(s.baseEnv, choice.Account)
		}
		return
	}
}

// start launches a child as the current account. A replacement resumes the
// session and gets the remembered state replayed.
func (s *session) start(replace bool, note string) (int, bool) {
	argv := s.args
	if replace && s.sessionID != "" {
		argv = ResumeArgs(s.args, s.sessionID)
	}
	if s.acctKnown && !s.acct.IsMain() && s.d.Prepare != nil {
		s.d.Prepare(s.acct.Dir)
	}
	c, err := s.d.Start(s.d.Paths.RealClaude, append([]string{claudeArgv0}, argv...), s.env)
	if err != nil {
		s.logf("cannot start claude: %v", err)
		return exitCannotStart, true
	}
	s.gen++
	s.child, s.phase = s.attach(c, s.gen), phaseRunning
	if replace {
		s.suppressInit = true
		s.replayState(note)
	}
	return 0, false
}

func (s *session) onChildExit(code int) (int, bool) {
	if s.phase == phaseStopping {
		s.child = nil
		return s.resume()
	}
	return code, true
}

// onLimit reacts to a usage limit: record it, then stop the child so the
// session can continue elsewhere. limitLine is the withheld line that
// reported it (nil when the turn already finished normally); cutOff says
// the oldest outstanding turn did not finish.
func (s *session) onLimit(limitLine []byte, cutOff bool) {
	lim := limitFrom(s.armInfo, s.d.Clock.Now())
	s.recordLimit(lim)
	s.limitedFrom, s.leftReason = s.accountName(), s.accountName()+" limited"
	s.leave(limitLine, cutOff)
}

// onLoginRefused moves on from an account ccm switched to whose login does
// not work: nobody may be there to log in. line reported it.
func (s *session) onLoginRefused(line []byte) {
	name := s.accountName()
	s.logf("the login of %s was refused — run `ccm login %s` to use it again", name, name)
	s.holds = s.holds.WithLoggedOut(name, s.d.Clock.Now().Add(status.LoginHold))
	if err := s.d.MarkLoggedOut(name); err != nil {
		s.logf("cannot record %s as logged out: %v", name, err)
	}
	s.leftReason = name + " needs a new login"
	s.leave(line, true)
}

// onPaymentDue moves on from an account whose subscription claude refuses.
// Nothing in the session can fix that, so it applies to the first account too.
func (s *session) onPaymentDue(line []byte) {
	name, until := s.accountName(), s.d.Clock.Now().Add(status.PaymentHold)
	s.logf("claude refused the subscription of %s, usually because a payment is past due — see claude.ai/settings/billing", name)
	s.holds = s.holds.WithLoggedOut(name, until)
	if err := s.d.MarkPaymentDue(name, until); err != nil {
		s.logf("cannot record %s as unpaid: %v", name, err)
	}
	s.leftReason = name + " cannot be used until it is paid"
	if s.limitedFrom == "" {
		s.limitedFrom = name
	}
	s.leave(line, true)
}

// leave stops the child so the session can continue elsewhere, or gives up
// for this turn after maxSwitches without progress. line and cutOff are as
// in onLimit.
func (s *session) leave(line []byte, cutOff bool) {
	withheld := append([][]byte(nil), s.held...)
	if line != nil {
		withheld = append(withheld, line)
	}
	s.armed, s.armInfo, s.held = false, rateLimitInfo{}, nil
	if s.d.Clock.Now().Sub(s.lastSwitch) >= progressRun {
		s.switches = 0
	}
	if s.switches >= maxSwitches {
		s.logf("%s — %d switches already, not switching again for this turn", s.leftReason, maxSwitches)
		s.gaveUp = true
		s.emitWithheld(withheld)
		return
	}
	s.cutOff, s.withheld = cutOff, nil
	if cutOff {
		s.withheld = withheld
	}
	s.stop()
}

// recordLimit holds off the current account until its reset and marks it
// limited in the shared cache.
func (s *session) recordLimit(lim Limit) {
	if !s.acctKnown {
		return
	}
	s.holds = s.holds.WithLimited(s.acct.Name, lim.ResetsAt.Add(status.ResetGrace))
	if err := s.d.MarkLimited(s.acct.Name, lim); err != nil {
		s.logf("cannot record %s as limited: %v", s.acct.Name, err)
	}
}

// stop terminates the current child: EOF on stdin, SIGTERM, then SIGKILL
// after killDelay. Its exit event resumes the session.
func (s *session) stop() {
	r := s.child
	s.phase = phaseStopping
	r.closeStdin()
	go func() {
		_ = r.child.Signal(syscall.SIGTERM)
		select {
		case <-r.done:
		case <-s.d.Clock.After(killDelay):
			_ = r.child.Signal(syscall.SIGKILL)
		}
	}()
}

// resume continues the session on the best free account, or waits.
func (s *session) resume() (int, bool) {
	if s.stdinClosed && !s.hasQueuedTurns() {
		return 0, true
	}
	now, accts := s.d.Clock.Now(), s.accounts()
	choice := s.holds.Pick(accts, s.cache(), now)
	// With none free, ask once per wait: a logged-out account may be back.
	ask := !s.waitLogged
	if choice.Found {
		ask = s.gapLeft(now) <= 0
	}
	if s.d.Confirm == nil || !ask {
		return s.settle(choice, now)
	}
	s.confirm(accts)
	return s.answerQueuedInterrupts()
}

// confirm asks for a confirmed pick in the background, so the SDK is still
// served meanwhile; settle gets the answer.
func (s *session) confirm(accts []registry.Account) {
	s.pickSeq++
	s.phase, s.timer = phaseWaiting, nil
	seq, holds := s.pickSeq, s.holds
	go func() { s.send(evPick{seq: seq, choice: s.d.Confirm(accts, holds)}) }()
}

// settle acts on a pick: switch, or wait for the switch gap or a reset.
func (s *session) settle(choice status.SwitchChoice, now time.Time) (int, bool) {
	if !choice.Found {
		s.wait(choice.WaitUntil, now)
		return s.answerQueuedInterrupts()
	}
	if gap := s.gapLeft(now); gap > 0 {
		s.phase, s.timer = phaseWaiting, s.d.Clock.After(gap)
		return s.answerQueuedInterrupts()
	}
	return s.switchTo(choice.Account, now)
}

// gapLeft is how long to wait so two switches are minSwitchGap apart.
func (s *session) gapLeft(now time.Time) time.Duration {
	if s.lastSwitch.IsZero() {
		return 0
	}
	return s.lastSwitch.Add(minSwitchGap).Sub(now)
}

// answerQueuedInterrupts answers the interrupts that arrived while the
// limited child was stopping, now that the session waits without a child.
func (s *session) answerQueuedInterrupts() (int, bool) {
	var rest [][]byte
	var interrupts []message
	for _, l := range s.pending {
		if m, ok := isInterrupt(l); ok {
			interrupts = append(interrupts, m)
		} else {
			rest = append(rest, l)
		}
	}
	s.pending = rest
	for _, m := range interrupts {
		if code, done := s.interruptWaiting(m); done {
			return code, true
		}
	}
	return 0, false
}

func (s *session) wait(until *time.Time, now time.Time) {
	d := pollInterval
	if until != nil && until.Sub(now) > 0 && until.Sub(now) < d {
		d = until.Sub(now)
	}
	s.waitedReset = true
	if !s.waitLogged {
		s.waitLogged = true
		if until != nil {
			s.logf("%s limited and no account is free — waiting until %s", s.limitedFrom, until.Local().Format("15:04"))
		} else {
			s.logf("%s limited and no account is free — waiting", s.limitedFrom)
		}
	}
	s.phase, s.timer = phaseWaiting, s.d.Clock.After(d)
}

func (s *session) onTimer() (int, bool) {
	if s.phase != phaseWaiting {
		return 0, false
	}
	return s.resume()
}

// switchTo starts the session on a. A switch after waiting for a reset
// starts a new chain of switches.
func (s *session) switchTo(a registry.Account, now time.Time) (int, bool) {
	if s.waitedReset {
		s.switches, s.waitedReset = 0, false
	}
	s.switches++
	s.lastSwitch, s.waitLogged = now, false
	s.logf("%s — continuing on %s", s.leftReason, a.Name)
	s.acct, s.acctKnown, s.env, s.moved = a, true, envFor(s.baseEnv, a), true
	return s.start(true, cmp.Or(s.d.ResumePrompt, consts.ResumePrompt))
}
