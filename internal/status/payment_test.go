package status

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

func paymentSetup(t *testing.T) (paths.Paths, []registry.Account) {
	t.Helper()
	p := paths.Paths{AccountsRoot: t.TempDir()}
	accts := []registry.Account{{Name: "main", Email: "a@x"}, {Name: "admin", Dir: "/a", Email: "a@x"}, {Name: "work", Dir: "/w", Email: "w@x"}}
	err := updateCache(p, func(c Cache) Cache {
		for _, a := range accts {
			e := oldEntry(a.Name, 10)
			e.Email, e.LoginID = a.Email, "id-"+a.Email
			c = withEntry(c, e)
		}
		return c
	})
	if err != nil {
		t.Fatal(err)
	}
	return p, accts
}

func pickedNow(t *testing.T, p paths.Paths, accts []registry.Account, now time.Time) SwitchChoice {
	t.Helper()
	c, err := ReadCache(p)
	if err != nil {
		t.Fatal(err)
	}
	return Holds{}.Pick(accts, c, now)
}

func TestPaymentDueKeepsTheWholeLoginOutUntilTheHoldEnds(t *testing.T) {
	p, accts := paymentSetup(t)
	now := time.Now()
	if err := MarkPaymentDue(p, "admin", now.Add(PaymentHold)); err != nil {
		t.Fatal(err)
	}
	if got := pickedNow(t, p, accts, now); got.Account.Name != "work" {
		t.Fatalf("picked %q, want work (main is the same login as admin)", got.Account.Name)
	}
	if err := MarkPaymentDue(p, "work", now.Add(PaymentHold)); err != nil {
		t.Fatal(err)
	}
	if got := pickedNow(t, p, accts, now); got.Found || got.WaitUntil == nil {
		t.Fatalf("got %+v, want a wait until the hold ends", got)
	}
	if got := pickedNow(t, p, accts, now.Add(PaymentHold)); !got.Found {
		t.Fatal("still out after the hold")
	}
}

func TestPaymentDueSurvivesAGoodFetchAndIsShown(t *testing.T) {
	p, accts := paymentSetup(t)
	now := time.Now()
	if err := MarkPaymentDue(p, "work", now.Add(PaymentHold)); err != nil {
		t.Fatal(err)
	}
	ok := func(_ context.Context, a registry.Account) usage.AccountUsage {
		au := usedNow(20)
		au.Account = a.Name
		return au
	}

	res := NewCachedFetch(p, ok, time.Now, true).Fetch(context.Background(), accts[2])

	if res.State != usage.StatePaymentDue {
		t.Fatalf("state = %q", res.State)
	}
	if label := StateLabel(Row{AccountUsage: res}); !strings.Contains(label, "payment due") {
		t.Fatalf("label = %q", label)
	}
	if _, found := PickBest([]usage.AccountUsage{res}, now); found {
		t.Fatal("an unpaid account was called best")
	}
	if err := WriteCache(p, []Row{{AccountUsage: res}}, usage.Combined{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := pickedNow(t, p, accts[2:], time.Now()); got.Found {
		t.Fatal("the mark was lost by a snapshot")
	}
}

func TestClearPaymentDueMakesTheAccountUsable(t *testing.T) {
	p, accts := paymentSetup(t)
	now := time.Now()
	if err := MarkPaymentDue(p, "work", now.Add(PaymentHold)); err != nil {
		t.Fatal(err)
	}
	if err := ClearPaymentDue(p, "work"); err != nil {
		t.Fatal(err)
	}
	if got := pickedNow(t, p, accts[2:], now); !got.Found {
		t.Fatal("still out after clearing")
	}
}
