package autoswitch

import (
	"errors"
	"reflect"
	"testing"
)

const (
	idA = "11111111-2222-4333-8444-555555555555"
	idB = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
)

func newIDFn() string { return idB }

func noLatest() (string, error) { return "", errors.New("unused") }

func TestResolveSessionAddsNewID(t *testing.T) {
	// Arrange
	in := []string{"--model", "opus"}

	// Act
	out, id, err := ResolveSession(in, newIDFn, noLatest)

	// Assert
	if err != nil || id != idB || !reflect.DeepEqual(out, []string{"--model", "opus", "--session-id", idB}) {
		t.Fatalf("out=%q id=%s err=%v", out, id, err)
	}
	if len(in) != 2 {
		t.Fatal("input mutated")
	}
}

func TestResolveSessionKeepsExplicitIDs(t *testing.T) {
	cases := [][]string{
		{"--resume", idA},
		{"-r", idA, "hi"},
		{"--resume=" + idA},
		{"--session-id", idA},
		{"--session-id=" + idA},
	}
	for _, in := range cases {
		out, id, err := ResolveSession(in, newIDFn, noLatest)
		if err != nil || id != idA || !reflect.DeepEqual(out, in) {
			t.Errorf("in=%q out=%q id=%s err=%v", in, out, id, err)
		}
	}
}

func TestResolveSessionContinueBecomesResume(t *testing.T) {
	for _, flag := range []string{"--continue", "-c"} {
		out, id, err := ResolveSession([]string{"--x", flag, "go"}, newIDFn, func() (string, error) { return idA, nil })
		if err != nil || id != idA || !reflect.DeepEqual(out, []string{"--x", "--resume", idA, "go"}) {
			t.Errorf("flag=%s out=%q id=%s err=%v", flag, out, id, err)
		}
	}
}

func TestResolveSessionContinueWithoutConversation(t *testing.T) {
	if _, _, err := ResolveSession([]string{"-c"}, newIDFn, noLatest); err == nil {
		t.Fatal("want error")
	}
}

func TestResolveSessionUnknown(t *testing.T) {
	for _, in := range [][]string{{"--resume"}, {"--resume", "search words"}, {"-r", "--model"}, {"--resume", idA, "--fork-session"}} {
		if _, _, err := ResolveSession(in, newIDFn, noLatest); !errors.Is(err, ErrUnknownSession) {
			t.Errorf("in=%q err=%v", in, err)
		}
	}
}

func TestRelaunchArgsStripsSessionFlags(t *testing.T) {
	base := []string{"--d", "--session-id", idA, "-c", "--resume=" + idA, "--fork-session", "-r", idA, "--model", "x"}

	got := RelaunchArgs(base, idB, "", "go on")

	want := []string{"--d", "--model", "x", "--resume", idB, "go on"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
	if base[1] != "--session-id" {
		t.Fatal("input mutated")
	}
}

func TestRelaunchArgsNamesTheChat(t *testing.T) {
	got := RelaunchArgs([]string{"--d"}, idB, "Garden plan", "go on")

	want := []string{"--d", "--name=Garden plan", "--resume", idB, "go on"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestRelaunchArgsKeepsAConfiguredName(t *testing.T) {
	for _, base := range [][]string{{"-n", "mine"}, {"--name", "mine"}, {"--name=mine"}} {
		got := RelaunchArgs(base, idB, "Garden plan", "go on")

		want := append(append([]string{}, base...), "--resume", idB, "go on")
		if !reflect.DeepEqual(got, want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
