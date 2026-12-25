package usageshare

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/status"
)

var t0 = time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)

func ptr[T any](v T) *T { return &v }

func reading(email, id string, five float64, fetched time.Time) status.Reading {
	return status.Reading{Email: email, LoginID: id, FetchedAt: &fetched,
		FiveHour: &status.CacheWindow{UsedPct: &five, ResetsAt: ptr(t0.Add(2 * time.Hour))},
		SevenDay: &status.CacheWindow{UsedPct: ptr(20.0), ResetsAt: ptr(t0.Add(48 * time.Hour))}}
}

func TestMessageRoundTripIgnoresShellNoise(t *testing.T) {
	data, err := encode(newMessage([]status.Reading{reading("a@x.io", "id-a", 40, t0)}, t0))
	if err != nil || strings.Count(string(data), "\n") != 1 {
		t.Fatalf("data=%q err=%v", data, err)
	}
	m, err := decode(append([]byte("Welcome to worker1!\n\n"), data...), t0.Add(2*time.Second))
	if err != nil || len(m.Readings) != 1 || m.Rejected != 0 || *m.Readings[0].FiveHour.UsedPct != 40 {
		t.Fatalf("m=%+v err=%v", m, err)
	}
}

func TestDecodeRefusesTheWholeMessage(t *testing.T) {
	good := func(m Message) string { b, _ := json.Marshal(m); return string(b) }
	base := newMessage(nil, t0)
	newer, ahead, behind := base, base, base
	newer.Version = 2
	ahead.SentAt, behind.SentAt = t0.Add(time.Minute), t0.Add(-time.Minute)
	cases := map[string]string{
		"empty": "", "not json": "hello", "array": "[]", "cut off": `{"version":1,`, "newer version": good(newer),
		"clock ahead": good(ahead), "clock behind": good(behind), "no version": "{}",
		"too large": strings.Repeat(" ", maxMessageBytes+1),
	}
	for name, in := range cases {
		if _, err := decode([]byte(in), t0); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := decode([]byte(good(ahead)), t0); !errors.Is(err, errClockSkew) {
		t.Errorf("clock error=%v", err)
	}
}

func TestDecodeDropsInvalidReadings(t *testing.T) {
	bad := map[string]func(r *status.Reading){
		"no email":              func(r *status.Reading) { r.Email = " " },
		"email without @":       func(r *status.Reading) { r.Email = "abc" },
		"email with escape":     func(r *status.Reading) { r.Email = "a\x1b[2J@x.io" },
		"email too long":        func(r *status.Reading) { r.Email = strings.Repeat("a", 300) + "@x.io" },
		"odd account id":        func(r *status.Reading) { r.LoginID = "id with space" },
		"negative percentage":   func(r *status.Reading) { r.FiveHour.UsedPct = ptr(-1.0) },
		"huge percentage":       func(r *status.Reading) { r.SevenDay.UsedPct = ptr(1e9) },
		"reset years ahead":     func(r *status.Reading) { r.SevenDay.ResetsAt = ptr(t0.AddDate(3, 0, 0)) },
		"fetched in the future": func(r *status.Reading) { r.FetchedAt = ptr(t0.Add(time.Hour)) },
		"marked in the future":  func(r *status.Reading) { r.MarkedAt = ptr(t0.Add(time.Hour)) },
		"fetched weeks ago":     func(r *status.Reading) { r.FetchedAt = ptr(t0.AddDate(0, 0, -30)) },
		"odd unchanged count":   func(r *status.Reading) { r.Unchanged = -1 },
	}
	for name, spoil := range bad {
		r := reading("a@x.io", "id-a", 40, t0)
		spoil(&r)
		data, err := encode(Message{Version: protocolVersion, SentAt: t0, Readings: []status.Reading{r, reading("b@x.io", "", 1, t0)}})
		if err != nil {
			t.Fatal(err)
		}
		m, err := decode(data, t0)
		if err != nil || len(m.Readings) != 1 || m.Readings[0].Email != "b@x.io" || m.Rejected != 1 {
			t.Errorf("%s: m=%+v err=%v", name, m, err)
		}
	}
}

func TestDecodeClampsTimesSlightlyInTheFuture(t *testing.T) {
	r := reading("a@x.io", "", 40, t0.Add(10*time.Second))
	r.MarkedAt = ptr(t0.Add(5 * time.Second))
	data, _ := encode(newMessage([]status.Reading{r}, t0.Add(10*time.Second)))
	m, err := decode(data, t0)
	if err != nil || len(m.Readings) != 1 || !m.Readings[0].FetchedAt.Equal(t0) || !m.Readings[0].MarkedAt.Equal(t0) {
		t.Fatalf("m=%+v err=%v", m, err)
	}
}
