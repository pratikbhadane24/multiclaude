package usageshare

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/pratikbhadane24/multiclaude/internal/fsutil"
	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/worker"
)

const (
	cacheDir      = "cache"
	stateFile     = "exchange.json"
	lockName      = "exchange.lock"
	stateFileMode = 0o600
	stateDirMode  = 0o700
	lockPoll      = 20 * time.Millisecond

	// routineGap and changeGap are the least time between two exchanges of a
	// kind (routineGap is a little under the minute callers tick at).
	routineGap = 55 * time.Second
	changeGap  = 20 * time.Second

	maxRetry     = 10 * time.Minute
	oldCCMRetry  = time.Hour
	maxErrorText = 200
)

// retryAfter is the wait after consecutive failures; the last step repeats.
var retryAfter = []time.Duration{2 * time.Minute, 5 * time.Minute, maxRetry}

// WorkerState is how sharing with one worker went last.
type WorkerState struct {
	LastOK   *time.Time `json:"last_ok,omitempty"`
	Failures int        `json:"failures,omitempty"`
	RetryAt  *time.Time `json:"retry_at,omitempty"`
	Error    string     `json:"error,omitempty"`
}

// state is shared by every ccm on the hub: when exchanges ran, and which
// workers to leave alone for now.
type state struct {
	StartedAt time.Time              `json:"started_at"`
	ChangedAt time.Time              `json:"changed_at"`
	Workers   map[string]WorkerState `json:"workers,omitempty"`
}

func cachePath(p paths.Paths, name string) string {
	return filepath.Join(p.AccountsRoot, cacheDir, name)
}

func statePath(p paths.Paths) string { return cachePath(p, stateFile) }

// loadState reads the state; missing or damaged counts as empty (it is only
// about timing and is rewritten by the next exchange).
func loadState(p paths.Paths) (state, error) {
	data, err := os.ReadFile(statePath(p))
	if errors.Is(err, fs.ErrNotExist) {
		return state{}, nil
	}
	if err != nil {
		return state{}, fmt.Errorf("read sharing state: %w", err)
	}
	var s state
	if json.Unmarshal(data, &s) != nil {
		return state{}, nil
	}
	return s, nil
}

func (s state) save(p paths.Paths) error {
	data, err := json.Marshal(s)
	if err != nil {
		return fmt.Errorf("encode sharing state: %w", err)
	}
	return fsutil.WriteAtomic(statePath(p), data, stateFileMode)
}

// tooSoon reports whether an exchange of kind k ran just before now.
func (s state) tooSoon(k Kind, now time.Time) bool {
	last, gap := s.StartedAt, routineGap
	if k == AfterChange {
		last, gap = s.ChangedAt, changeGap
	}
	since := now.Sub(last)
	return since >= 0 && since < gap
}

func (s state) begun(k Kind, now time.Time) state {
	out := s
	out.StartedAt = now
	if k == AfterChange {
		out.ChangedAt = now
	}
	return out
}

func (s state) with(name string, w WorkerState) state {
	out := s
	out.Workers = maps.Clone(s.Workers)
	if out.Workers == nil {
		out.Workers = map[string]WorkerState{}
	}
	out.Workers[name] = w
	return out
}

func (s state) without(name string) state {
	out := s
	out.Workers = maps.Clone(s.Workers)
	delete(out.Workers, name)
	return out
}

// due reports whether worker name may be called at now.
func (s state) due(name string, now time.Time) bool {
	at := s.Workers[name].RetryAt
	return at == nil || !now.Before(*at)
}

// after is name's state after an attempt at now that ended with err.
func (s state) after(name string, rejected int, err error, now time.Time) state {
	if err == nil {
		ok := WorkerState{LastOK: &now}
		if rejected > 0 {
			ok.Error = fmt.Sprintf("%d reading(s) were not understood", rejected)
		}
		return s.with(name, ok)
	}
	prev := s.Workers[name]
	wait := retryAfter[min(prev.Failures, len(retryAfter)-1)]
	text := errorText(err)
	if errors.Is(err, worker.ErrNoSuchCommand) {
		wait, text = oldCCMRetry, "its ccm is too old; run: ccm worker sync "+name
	}
	at := now.Add(wait)
	return s.with(name, WorkerState{LastOK: prev.LastOK, Failures: prev.Failures + 1, RetryAt: &at, Error: text})
}

// errorText is err on one short line without control characters: it can hold
// what the other Mac printed.
func errorText(err error) string {
	text := strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, err.Error())
	if len(text) > maxErrorText {
		text = strings.ToValidUTF8(text[:maxErrorText], "")
	}
	return text
}

// Report is how sharing with each worker went last, by worker name.
func Report(p paths.Paths) (map[string]WorkerState, error) {
	s, err := loadState(p)
	return s.Workers, err
}

// Forget drops what is remembered about worker name, so the next exchange
// calls it again at once (its ccm was just updated).
func Forget(p paths.Paths, name string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*workerTimeout)
	defer cancel()
	unlock, err := lockState(ctx, p)
	if err != nil {
		return err
	}
	defer unlock()
	s, err := loadState(p)
	if err != nil {
		return err
	}
	return s.without(name).save(p)
}

// lockState makes one ccm at a time exchange, waiting until ctx ends. The
// kernel drops the lock if its holder dies.
func lockState(ctx context.Context, p paths.Paths) (func(), error) {
	path := cachePath(p, lockName)
	if err := os.MkdirAll(filepath.Dir(path), stateDirMode); err != nil {
		return nil, fmt.Errorf("create cache dir: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, stateFileMode)
	if err != nil {
		return nil, fmt.Errorf("open sharing lock: %w", err)
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil // closing drops the lock
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			_ = f.Close()
			return nil, fmt.Errorf("lock usage sharing: %w", err)
		}
		select {
		case <-ctx.Done():
			_ = f.Close()
			return nil, fmt.Errorf("lock usage sharing: %w", ctx.Err())
		case <-time.After(lockPoll):
		}
	}
}
