// Package usageshare keeps the usage caches of the hub and its workers in
// step, so a reading one Mac fetched is used by all and no other Mac asks the
// usage API again. The hub calls each worker over SSH; workers never call.
// The merge rules are in package status (share.go).
package usageshare

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/pratikbhadane24/multiclaude/internal/status"
)

const (
	protocolVersion = 1
	maxMessageBytes = 1 << 20
	maxReadings     = 200
	maxEmailLen     = 254
	maxUsedPct      = 1000.0
	maxUnchanged    = 1000
	day             = 24 * time.Hour
	// maxReadingAge is past every window: an older reading says nothing.
	maxReadingAge = 8 * day
	maxResetAhead = 32 * day
)

var (
	errClockSkew = errors.New("the clocks of the two Macs differ too much to share usage")
	loginIDRE    = regexp.MustCompile(`^[A-Za-z0-9_-]{0,64}$`)
)

// Message is what the hub sends to a worker and gets back: one JSON line.
type Message struct {
	Version  int              `json:"version"`
	SentAt   time.Time        `json:"sent_at"`
	Readings []status.Reading `json:"readings"`
	// Rejected is how many received readings the sender could not use.
	Rejected int `json:"rejected,omitempty"`
}

// newMessage holds the readings the other side can use.
func newMessage(rs []status.Reading, now time.Time) Message {
	usable, _ := usableReadings(rs, now)
	return Message{Version: protocolVersion, SentAt: now.UTC(), Readings: usable}
}

func encode(m Message) ([]byte, error) {
	data, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("encode usage message: %w", err)
	}
	return append(data, '\n'), nil
}

// decode reads the last line of data (a login shell may print more before
// it). A message that is not understood or comes from a Mac whose clock is
// off is refused; single readings that make no sense are dropped and counted.
func decode(data []byte, now time.Time) (Message, error) {
	if len(data) > maxMessageBytes {
		return Message{}, errors.New("usage message too large")
	}
	line := bytes.TrimSpace(data)
	line = line[bytes.LastIndexByte(line, '\n')+1:]
	var m Message
	if err := json.Unmarshal(line, &m); err != nil {
		return Message{}, fmt.Errorf("not a usage message: %w", err)
	}
	if m.Version != protocolVersion {
		return Message{}, fmt.Errorf("usage message version %d, want %d", m.Version, protocolVersion)
	}
	if d := m.SentAt.Sub(now); d.Abs() > status.MaxClockSkew {
		return Message{}, fmt.Errorf("%w (%s)", errClockSkew, d.Round(time.Second))
	}
	if len(m.Readings) > maxReadings {
		return Message{}, errors.New("too many readings in usage message")
	}
	out := m
	out.Readings, out.Rejected = usableReadings(m.Readings, now)
	return out, nil
}

// usableReadings are the valid readings of rs, and how many were not.
func usableReadings(rs []status.Reading, now time.Time) ([]status.Reading, int) {
	out := make([]status.Reading, 0, len(rs))
	for _, r := range rs {
		if validReading(r, now) {
			out = append(out, clamped(r, now))
		}
	}
	return out, len(rs) - len(out)
}

func validReading(r status.Reading, now time.Time) bool {
	return validEmail(r.Email) && loginIDRE.MatchString(r.LoginID) &&
		validWindow(r.FiveHour, now) && validWindow(r.SevenDay, now) &&
		validWindow(r.SevenDayOpus, now) && validWindow(r.SevenDaySonnet, now) &&
		validPast(r.FetchedAt, now) && validPast(r.MarkedAt, now) &&
		r.Unchanged >= 0 && r.Unchanged <= maxUnchanged
}

func validEmail(s string) bool {
	return len(s) <= maxEmailLen && strings.Contains(s, "@") &&
		!strings.ContainsFunc(s, func(r rune) bool { return !unicode.IsPrint(r) })
}

func validWindow(w *status.CacheWindow, now time.Time) bool {
	if w == nil {
		return true
	}
	if w.UsedPct != nil && (*w.UsedPct < 0 || *w.UsedPct > maxUsedPct) {
		return false
	}
	return w.ResetsAt == nil || (w.ResetsAt.After(now.Add(-2*maxReadingAge)) && w.ResetsAt.Before(now.Add(maxResetAhead)))
}

func validPast(t *time.Time, now time.Time) bool {
	return t == nil || (t.After(now.Add(-maxReadingAge)) && !t.After(now.Add(status.MaxClockSkew)))
}

// clamped moves times slightly in the future (clock skew) to now.
func clamped(r status.Reading, now time.Time) status.Reading {
	out := r
	out.FetchedAt, out.MarkedAt = notAfter(r.FetchedAt, now), notAfter(r.MarkedAt, now)
	return out
}

func notAfter(t *time.Time, limit time.Time) *time.Time {
	if t == nil || !t.After(limit) {
		return t
	}
	return &limit
}
