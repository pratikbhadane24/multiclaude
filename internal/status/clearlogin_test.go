package status

import (
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
)

func TestClearLoggedOutMakesTheAccountUsableAgain(t *testing.T) {
	p := paths.Paths{AccountsRoot: t.TempDir()}
	accts := []registry.Account{{Name: "work", Dir: "/w"}}
	pick := func() bool {
		c, err := ReadCache(p)
		if err != nil {
			t.Fatal(err)
		}
		return Holds{}.Pick(accts, c, time.Now()).Found
	}
	if err := MarkLoggedOut(p, "work"); err != nil {
		t.Fatal(err)
	}
	if pick() {
		t.Fatal("a logged-out account was chosen")
	}

	if err := ClearLoggedOut(p, "work"); err != nil {
		t.Fatal(err)
	}

	if !pick() {
		t.Fatal("still not usable after a login")
	}
}

func TestClearLoggedOutKeepsALimit(t *testing.T) {
	p := paths.Paths{AccountsRoot: t.TempDir()}
	reset := time.Now().Add(time.Hour)
	if err := MarkLimited(p, LimitMark{Name: "work", ResetsAt: &reset}); err != nil {
		t.Fatal(err)
	}
	if err := ClearLoggedOut(p, "work"); err != nil {
		t.Fatal(err)
	}
	c, err := ReadCache(p)
	if err != nil || len(c.Accounts) != 1 || c.Accounts[0].State != StateLimited {
		t.Fatalf("cache = %+v, %v", c, err)
	}
}
