package status

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

const (
	mailA = "a@x.io"
	uuidA = "uuid-a"
)

// ago is the time d before the test clock.
func ago(d time.Duration) *time.Time {
	v := now.Add(-d)
	return &v
}

func in(d time.Duration) *time.Time { return ago(-d) }

func localEntry(name, email, uuid string, five float64, fetched *time.Time) CacheAccount {
	return CacheAccount{Name: name, Email: email, LoginID: uuid, State: "ok",
		FiveHourUsed: &five, FiveHourResetsAt: in(2 * time.Hour), SevenDayUsed: pf(20), SevenDayResetsAt: in(48 * time.Hour),
		FetchedAt: fetched}
}

func peerReading(email, uuid string, five float64, fetched *time.Time) Reading {
	return Reading{Email: email, LoginID: uuid,
		FiveHour: &CacheWindow{UsedPct: &five, ResetsAt: in(2 * time.Hour)},
		SevenDay: &CacheWindow{UsedPct: pf(20), ResetsAt: in(48 * time.Hour)}, FetchedAt: fetched}
}

// marked adds a five-hour limit mark made at.
func marked(r Reading, at *time.Time) Reading {
	r.FiveHour = &CacheWindow{UsedPct: pf(100), ResetsAt: in(2 * time.Hour)}
	r.MarkedAt = at
	return r
}

func mergedEntry(t *testing.T, local []CacheAccount, readings ...Reading) CacheAccount {
	t.Helper()
	next, _ := applyReadings(Cache{Accounts: local}, MergeReadings(now, append(Readings(Cache{Accounts: local}, now), readings...)), now)
	return next.Accounts[0]
}

func TestPeerReadingMergeRules(t *testing.T) {
	old, fresh := ago(5*time.Hour), ago(time.Minute)
	cases := []struct {
		name     string
		local    CacheAccount
		peers    []Reading
		wantFive float64
		borrowed bool
		marked   bool
	}{
		{"newer reading wins", localEntry("w", mailA, uuidA, 10, old), []Reading{peerReading(mailA, uuidA, 80, fresh)}, 80, true, false},
		{"older reading loses", localEntry("w", mailA, uuidA, 10, fresh), []Reading{peerReading(mailA, uuidA, 80, old)}, 10, false, false},
		{"newest of several peers", localEntry("w", mailA, uuidA, 10, old),
			[]Reading{peerReading(mailA, uuidA, 50, ago(time.Hour)), peerReading(mailA, uuidA, 80, fresh)}, 80, true, false},
		{"email ignores case and spaces", localEntry("w", " A@X.io ", uuidA, 10, old), []Reading{peerReading(mailA, uuidA, 80, fresh)}, 80, true, false},
		{"email matches without a uuid", localEntry("w", mailA, "", 10, old), []Reading{peerReading(mailA, uuidA, 80, fresh)}, 80, true, false},
		{"same email in another organization", localEntry("w", mailA, uuidA, 10, old), []Reading{peerReading(mailA, "uuid-b", 80, fresh)}, 10, false, false},
		{"other email with the same uuid", localEntry("w", mailA, uuidA, 10, old), []Reading{peerReading("b@x.io", uuidA, 80, fresh)}, 10, false, false},
		{"unknown email is never matched", localEntry("w", "", uuidA, 10, old), []Reading{peerReading(mailA, uuidA, 80, fresh)}, 10, false, false},
		{"no uuid and two organizations", localEntry("w", mailA, "", 10, old),
			[]Reading{peerReading(mailA, uuidA, 80, fresh), peerReading(mailA, "uuid-b", 90, fresh)}, 10, false, false},
		{"mark newer than the local fetch", localEntry("w", mailA, uuidA, 10, ago(10*time.Minute)),
			[]Reading{marked(peerReading(mailA, uuidA, 0, old), fresh)}, 100, false, true},
		{"mark older than the local fetch", localEntry("w", mailA, uuidA, 10, fresh),
			[]Reading{marked(peerReading(mailA, uuidA, 0, old), ago(10*time.Minute))}, 10, false, false},
		{"mark within clock tolerance of the fetch", localEntry("w", mailA, uuidA, 10, ago(time.Minute)),
			[]Reading{marked(peerReading(mailA, uuidA, 0, old), ago(time.Minute+MaxClockSkew/2))}, 100, false, true},
		{"mark without any reading", localEntry("w", mailA, uuidA, 10, old),
			[]Reading{marked(Reading{Email: mailA, LoginID: uuidA}, fresh)}, 100, false, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := mergedEntry(t, []CacheAccount{c.local}, c.peers...)
			if *got.FiveHourUsed != c.wantFive || got.Borrowed != c.borrowed || (got.MarkedAt != nil) != c.marked {
				t.Fatalf("five=%v borrowed=%v marked=%v", *got.FiveHourUsed, got.Borrowed, got.MarkedAt)
			}
			if wantLimited := c.wantFive >= 100; (got.State == StateLimited) != wantLimited {
				t.Fatalf("state=%s", got.State)
			}
		})
	}
}

func TestLocalMarkSurvivesPeerFetchFromBeforeIt(t *testing.T) {
	local := localEntry("w", mailA, uuidA, 100, ago(time.Hour))
	local.MarkedAt, local.State = ago(time.Minute), StateLimited

	got := mergedEntry(t, []CacheAccount{local}, peerReading(mailA, uuidA, 60, ago(2*time.Minute)))

	if got.MarkedAt == nil || *got.FiveHourUsed != 100 || !got.FetchedAt.Equal(*ago(2 * time.Minute)) || got.State != StateLimited {
		t.Fatalf("got %+v", got)
	}
}

func TestBorrowedReadingReplacesAFailureButKeepsItsBackoff(t *testing.T) {
	local := localEntry("w", mailA, uuidA, 10, ago(8*time.Hour))
	local.LastError, local.Stale, local.RateLimited = "rate limited", true, true
	local.BackoffUntil, local.BackoffStep = in(30*time.Minute), 3

	got := mergedEntry(t, []CacheAccount{local}, peerReading(mailA, uuidA, 80, ago(time.Minute)))

	if got.Stale || got.BackoffStep != 3 || got.BackoffUntil == nil {
		t.Fatalf("entry %+v", got)
	}
	shown := fromCacheEntry(got, now)
	if shown.Stale || shown.Err != "" || shown.RateLimited || shown.RetryAt != nil || shown.State != usage.StateOK {
		t.Fatalf("shown %+v", shown)
	}
	// Once the reading is old and nothing newer came, the failure shows again.
	later := fromCacheEntry(got, now.Add(20*time.Minute))
	if !later.Stale || later.Err != "rate limited" {
		t.Fatalf("later %+v", later)
	}
}

func TestReadingMakesAnAccountThatNeverFetchedUsable(t *testing.T) {
	local := CacheAccount{Name: "w", Email: mailA, State: "api-error", LastError: "HTTP 401"}
	if got := mergedEntry(t, []CacheAccount{local}, peerReading(mailA, uuidA, 80, ago(time.Minute))); got.State != "ok" || !got.Borrowed {
		t.Fatalf("got %+v", got)
	}
}

func TestLoggedOutAccountIsNeitherSentNorTouched(t *testing.T) {
	out := CacheAccount{Name: "w", Email: mailA, LoginID: uuidA, State: "logged-out", MarkedAt: ago(time.Minute)}
	if rs := Readings(Cache{Accounts: []CacheAccount{out}}, now); len(rs) != 0 {
		t.Fatalf("sent %+v", rs)
	}
	if got := mergedEntry(t, []CacheAccount{out}, peerReading(mailA, uuidA, 1, ago(0))); got.State != "logged-out" || got.FetchedAt != nil {
		t.Fatalf("got %+v", got)
	}
}

func TestEveryLocalNameOfALoginGetsTheReading(t *testing.T) {
	local := []CacheAccount{localEntry("main", mailA, uuidA, 10, ago(time.Hour)), localEntry("admin", mailA, uuidA, 5, ago(9*time.Hour))}
	pool := MergeReadings(now, append(Readings(Cache{Accounts: local}, now), peerReading(mailA, uuidA, 80, ago(time.Minute))))
	if len(pool) != 1 {
		t.Fatalf("pool %+v", pool)
	}
	next, changed := applyReadings(Cache{Accounts: local}, pool, now)
	if !changed || *next.Accounts[0].FiveHourUsed != 80 || *next.Accounts[1].FiveHourUsed != 80 {
		t.Fatalf("changed=%v %+v", changed, next.Accounts)
	}
	if *local[0].FiveHourUsed != 10 {
		t.Fatal("input mutated")
	}
	if _, again := applyReadings(next, MergeReadings(now, append(Readings(next, now), pool...)), now); again {
		t.Fatal("a second merge of the same data changed something")
	}
}

func TestReadingsCarryNoPerMacFacts(t *testing.T) {
	e := localEntry("secret-name", mailA, uuidA, 10, ago(time.Hour))
	e.LastError, e.Plan, e.Stale, e.RateLimited, e.BackoffUntil, e.BackoffStep = "HTTP 401", "team", true, true, in(time.Hour), 2
	b, err := json.Marshal(Readings(Cache{Accounts: []CacheAccount{e, {Name: "x", LoginID: "u", State: "ok", FetchedAt: ago(0)}}}, now))
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]any
	if err := json.Unmarshal(b, &rows); err != nil || len(rows) != 1 {
		t.Fatalf("rows=%d err=%v", len(rows), err)
	}
	want := []string{"account_uuid", "email", "fetched_at", "five_hour", "seven_day"}
	if got := slices.Sorted(maps.Keys(rows[0])); !slices.Equal(got, want) {
		t.Fatalf("sent fields %v, want %v", got, want)
	}
	for _, banned := range []string{"secret-name", "HTTP 401", "team"} {
		if strings.Contains(string(b), banned) {
			t.Errorf("%q sent: %s", banned, b)
		}
	}
}

// TestABorrowedReadingChangesOnlyUsageFields fills every field an entry has,
// also ones added later, so a fact about this Mac's login cannot get lost.
func TestABorrowedReadingChangesOnlyUsageFields(t *testing.T) {
	usageFields := []string{"FiveHourUsed", "SevenDayUsed", "FiveHourResetsAt", "SevenDayResetsAt", "SevenDayOpus", "SevenDaySonnet",
		"State", "Stale", "FetchedAt", "MarkedAt", "Borrowed", "Unchanged"}
	local := CacheAccount{}
	v := reflect.ValueOf(&local).Elem()
	for i := range v.NumField() {
		switch f := v.Field(i); f.Interface().(type) {
		case string:
			f.SetString("mine")
		case bool:
			f.SetBool(true)
		case int:
			f.SetInt(2)
		case *time.Time:
			f.Set(reflect.ValueOf(in(time.Hour)))
		case *float64:
			f.Set(reflect.ValueOf(pf(3)))
		case *CacheWindow:
			f.Set(reflect.ValueOf(&CacheWindow{UsedPct: pf(3)}))
		default:
			t.Fatalf("field %s: teach this test its type", v.Type().Field(i).Name)
		}
	}
	local.Email, local.LoginID, local.FetchedAt, local.MarkedAt = mailA, uuidA, ago(time.Hour), nil

	got := mergedEntry(t, []CacheAccount{local}, peerReading(mailA, uuidA, 80, ago(time.Minute)))

	if *got.FiveHourUsed != 80 || got.Stale {
		t.Fatalf("not borrowed: %+v", got)
	}
	g := reflect.ValueOf(got)
	for i := range v.NumField() {
		name := v.Type().Field(i).Name
		if !slices.Contains(usageFields, name) && !reflect.DeepEqual(v.Field(i).Interface(), g.Field(i).Interface()) {
			t.Errorf("%s changed from %v to %v", name, v.Field(i), g.Field(i))
		}
	}
}

func TestExpiredMarkIsNotSent(t *testing.T) {
	e := localEntry("w", mailA, uuidA, 100, ago(6*time.Hour))
	e.MarkedAt, e.FiveHourResetsAt = ago(5*time.Hour), ago(time.Hour)
	if rs := Readings(Cache{Accounts: []CacheAccount{e}}, now); len(rs) != 1 || rs[0].MarkedAt != nil {
		t.Fatalf("got %+v", rs)
	}
}

func TestImportReadingsFillsEmailsStoresAndReportsLoginsNotKnownHere(t *testing.T) {
	p := markPaths(t)
	seedCache(t, p, localEntry("main", "", uuidA, 10, ago(time.Hour)))
	fill := func(e CacheAccount) CacheAccount { e.Email = mailA; return e }
	before, err := ReadCache(p)
	if err != nil {
		t.Fatal(err)
	}

	pool, err := ImportReadings(p, []Reading{peerReading(mailA, uuidA, 80, ago(time.Minute)), peerReading("c@x.io", "uuid-c", 7, ago(0))}, fill, now)

	if err != nil || len(pool) != 2 {
		t.Fatalf("pool=%+v err=%v", pool, err)
	}
	c, err := ReadCache(p)
	if err != nil || len(c.Accounts) != 1 || c.Accounts[0].Email != mailA || *c.Accounts[0].FiveHourUsed != 80 {
		t.Fatalf("cache=%+v err=%v", c, err)
	}
	if !c.WrittenAt.Equal(before.WrittenAt) {
		t.Fatal("written_at moved: the status line would stop refreshing accounts only this Mac has")
	}
}

func TestNewerThan(t *testing.T) {
	base := peerReading(mailA, uuidA, 1, ago(time.Hour))
	if !peerReading(mailA, uuidA, 1, ago(0)).NewerThan(base) || !marked(base, ago(0)).NewerThan(base) || base.NewerThan(base) || !base.NewerThan(Reading{Email: mailA}) {
		t.Fatal("NewerThan is wrong")
	}
}
