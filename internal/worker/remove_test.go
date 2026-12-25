package worker

import (
	"context"
	"strings"
	"testing"

	"github.com/pratikbhadane24/multiclaude/internal/run"
)

const listWithWork = `[{"name":"main"},{"name":"work","email":"w@x.com","loggedIn":true}]`

func TestRemoveAccountRemovesPresentAccount(t *testing.T) {
	r := newFakeRemote()
	r.respond["list --json"] = run.Result{Stdout: listWithWork}
	s := newSetup(t, r)

	removed, err := s.RemoveAccount(context.Background(), "work", true)

	if err != nil || !removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	last := r.scripts[len(r.scripts)-1]
	if !strings.Contains(last, "printf 'y\\n' | "+remoteCCM+" remove 'work' --purge") {
		t.Fatalf("remove script = %q", last)
	}
}

func TestRemoveAccountWithoutPurgeKeepsFiles(t *testing.T) {
	r := newFakeRemote()
	r.respond["list --json"] = run.Result{Stdout: listWithWork}
	s := newSetup(t, r)

	if _, err := s.RemoveAccount(context.Background(), "work", false); err != nil {
		t.Fatal(err)
	}
	if last := r.scripts[len(r.scripts)-1]; strings.Contains(last, "--purge") {
		t.Fatalf("unexpected --purge: %q", last)
	}
}

func TestRemoveAccountSkipsMissingAccount(t *testing.T) {
	r := newFakeRemote()
	r.respond["list --json"] = run.Result{Stdout: `[{"name":"main"}]`}
	s := newSetup(t, r)

	removed, err := s.RemoveAccount(context.Background(), "work", true)

	if err != nil || removed {
		t.Fatalf("removed=%v err=%v", removed, err)
	}
	if len(r.scripts) != 1 {
		t.Fatalf("scripts = %v", r.scripts)
	}
}

func TestRemoveAccountReportsRemoteFailure(t *testing.T) {
	r := newFakeRemote()
	r.onScript = func(script string) (run.Result, bool) {
		if strings.Contains(script, " remove ") {
			return run.Result{Code: 1, Stderr: "boom"}, true
		}
		return run.Result{}, false
	}
	r.respond["list --json"] = run.Result{Stdout: listWithWork}
	s := newSetup(t, r)

	_, err := s.RemoveAccount(context.Background(), "work", true)

	if err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("err = %v", err)
	}
}

func TestRemoveAccountRefusesMainAndBadNames(t *testing.T) {
	for _, name := range []string{"main", "a b", "x;rm"} {
		s := newSetup(t, newFakeRemote())
		if _, err := s.RemoveAccount(context.Background(), name, true); err == nil {
			t.Fatalf("%q: want error", name)
		}
	}
}

func TestWithoutAccountDropsNameEverywhere(t *testing.T) {
	ws := []Worker{{Name: "w1", Accounts: []string{"a", "b"}}, {Name: "w2", Accounts: []string{"b"}}}

	got := WithoutAccount(ws, "b")

	if len(got[0].Accounts) != 1 || got[0].Accounts[0] != "a" || len(got[1].Accounts) != 0 {
		t.Fatalf("got %+v", got)
	}
	if len(ws[0].Accounts) != 2 {
		t.Fatal("input mutated")
	}
}
