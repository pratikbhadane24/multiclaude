package usageshare

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/status"
	"github.com/pratikbhadane24/multiclaude/internal/worker"
)

// Command is the hidden ccm command the hub runs on each worker.
const Command = "usage-exchange"

const (
	// workerTimeout bounds one call to one worker.
	workerTimeout = 8 * time.Second
	// keepEvery is how often Keep looks for something to share.
	keepEvery = 5 * time.Second
)

// Kind is why an exchange is wanted; each kind has its own least gap.
type Kind int

const (
	// Routine exchanges run before a fetch and every minute while a ccm is
	// open.
	Routine Kind = iota
	// AfterChange exchanges carry a new reading or limit mark.
	AfterChange
)

// Hub shares usage with every worker in workers.json. On a Mac without
// workers it only shares between the accounts of one login.
type Hub struct {
	Paths paths.Paths
	Now   func() time.Time
	// Send runs Command on host with in as its stdin.
	Send func(ctx context.Context, host string, in []byte) ([]byte, error)
}

// NewHub returns the hub that calls workers over SSH.
func NewHub(p paths.Paths) Hub {
	o := worker.PipeOptions{ControlDir: cachePath(p, "")}
	return Hub{Paths: p, Now: time.Now, Send: func(ctx context.Context, host string, in []byte) ([]byte, error) {
		return worker.PipeCCM(ctx, o, host, Command, in)
	}}
}

// Answer is the worker's side: it merges the message in into this Mac's
// cache and returns the message to reply with.
func Answer(p paths.Paths, in []byte, now time.Time) ([]byte, error) {
	m, err := decode(in, now)
	if err != nil {
		return nil, err
	}
	pool, err := status.ImportReadings(p, m.Readings, emailFiller(p), now)
	if err != nil {
		return nil, err
	}
	reply := newMessage(pool, now)
	reply.Rejected = m.Rejected
	return encode(reply)
}

// answer is what one worker replied.
type answer struct {
	w        worker.Worker
	readings []status.Reading
	rejected int
	err      error
}

// Exchange shares usage with every worker that is due, unless an exchange of
// this kind ran just before. A worker that fails is left alone for a while;
// that is recorded (see Report), not returned. The error is about this Mac.
func (h Hub) Exchange(ctx context.Context, k Kind) error {
	ws, err := worker.Load(h.Paths)
	if err != nil {
		return err
	}
	if len(ws) == 0 {
		_, err := h.merge(nil)
		return err
	}
	unlock, err := lockState(ctx, h.Paths)
	if err != nil {
		return err
	}
	defer unlock()
	st, err := loadState(h.Paths)
	if err != nil || st.tooSoon(k, h.Now()) {
		return err
	}
	st = st.begun(k, h.Now())
	if err := st.save(h.Paths); err != nil {
		return err
	}
	answers, err := h.round(ctx, dueWorkers(ws, st, h.Now()))
	if ctx.Err() != nil {
		return errors.Join(err, ctx.Err()) // cut short: says nothing about the workers
	}
	for _, a := range answers {
		st = st.after(a.w.Name, a.rejected, a.err, h.Now())
	}
	return errors.Join(err, st.save(h.Paths))
}

func dueWorkers(ws []worker.Worker, st state, now time.Time) []worker.Worker {
	var out []worker.Worker
	for _, w := range ws {
		if st.due(w.Name, now) {
			out = append(out, w)
		}
	}
	return out
}

// round trades readings with ws, then sends the merged result once more to
// the workers that lack something another worker had.
func (h Hub) round(ctx context.Context, ws []worker.Worker) ([]answer, error) {
	own, err := h.merge(nil)
	if err != nil {
		return nil, err
	}
	answers := h.ask(ctx, ws, own)
	var theirs []status.Reading
	for _, a := range answers {
		theirs = append(theirs, a.readings...)
	}
	pool, err := h.merge(theirs)
	if err != nil {
		return answers, err
	}
	var behind []worker.Worker
	for _, a := range answers {
		if a.err == nil && status.Outdated(a.readings, pool) {
			behind = append(behind, a.w)
		}
	}
	return withSecond(answers, h.ask(ctx, behind, pool)), nil
}

// withSecond returns first with the answers in second replacing the same
// worker's.
func withSecond(first, second []answer) []answer {
	out := append([]answer(nil), first...)
	for _, s := range second {
		for i := range out {
			if out[i].w.Name == s.w.Name {
				out[i] = s
			}
		}
	}
	return out
}

func (h Hub) merge(theirs []status.Reading) ([]status.Reading, error) {
	return status.ImportReadings(h.Paths, theirs, emailFiller(h.Paths), h.Now())
}

// ask sends rs to every worker in ws in parallel; answers keep ws's order.
func (h Hub) ask(ctx context.Context, ws []worker.Worker, rs []status.Reading) []answer {
	out := make([]answer, len(ws))
	var wg sync.WaitGroup
	for i, w := range ws {
		wg.Go(func() { out[i] = h.askOne(ctx, w, rs) })
	}
	wg.Wait()
	return out
}

func (h Hub) askOne(ctx context.Context, w worker.Worker, rs []status.Reading) answer {
	ctx, cancel := context.WithTimeout(ctx, workerTimeout)
	defer cancel()
	data, err := encode(newMessage(rs, h.Now()))
	if err != nil {
		return answer{w: w, err: err}
	}
	reply, err := h.Send(ctx, w.SSHHost, data)
	if err != nil {
		return answer{w: w, err: err}
	}
	m, err := decode(reply, h.Now())
	return answer{w: w, readings: m.Readings, rejected: m.Rejected, err: err}
}

// Within runs an exchange but waits for it at most wait; a slower one goes on
// in the background and still updates the cache.
func (h Hub) Within(ctx context.Context, k Kind, wait time.Duration) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.quietly(context.WithoutCancel(ctx), k)
	}()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-done:
	case <-timer.C:
	case <-ctx.Done():
	}
}

// quietly runs an exchange that has nobody to report to. What can fail here
// (an unreadable workers.json, an unusable cache directory) is reported by
// every command that reads or writes the same files.
func (h Hub) quietly(ctx context.Context, k Kind) { _ = h.Exchange(ctx, k) }

// Keep exchanges every minute, and right after a new limit mark, until ctx
// ends. Without workers it does nothing.
func (h Hub) Keep(ctx context.Context) { h.keep(ctx, keepEvery) }

func (h Hub) keep(ctx context.Context, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	seen := h.newestMark()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if ws, err := worker.Load(h.Paths); err != nil || len(ws) == 0 {
			continue
		}
		k := Routine
		if h.newestMark().After(seen) {
			k = AfterChange
		}
		h.quietly(ctx, k)
		seen = h.newestMark()
	}
}

// newestMark is the time of the latest limit mark in the cache (zero: none).
func (h Hub) newestMark() time.Time {
	c, err := status.ReadCache(h.Paths)
	if err != nil {
		return time.Time{}
	}
	var newest time.Time
	for _, a := range c.Accounts {
		if a.MarkedAt != nil && a.MarkedAt.After(newest) {
			newest = *a.MarkedAt
		}
	}
	return newest
}
