package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeSSH puts an ssh on PATH that runs script.
func fakeSSH(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
}

func TestPipeCCMSendsStdinAndReturnsStdout(t *testing.T) {
	fakeSSH(t, `echo "$@" > "$OUT_ARGS"; cat; echo noise >&2`)
	argsFile := filepath.Join(t.TempDir(), "args")
	t.Setenv("OUT_ARGS", argsFile)

	out, err := PipeCCM(context.Background(), PipeOptions{ControlDir: "/tmp/x"}, "w1", "usage-exchange", []byte("hello"))

	if err != nil || string(out) != "hello" {
		t.Fatalf("out=%q err=%v", out, err)
	}
	args, _ := os.ReadFile(argsFile)
	for _, want := range []string{"BatchMode=yes", "ControlMaster=auto", "ControlPath=/tmp/x/ssh-", "ConnectTimeout=5", "w1 $HOME/.local/bin/ccm usage-exchange"} {
		if !strings.Contains(string(args), want) {
			t.Errorf("args %q miss %q", args, want)
		}
	}
}

func TestPipeCCMErrors(t *testing.T) {
	cases := []struct {
		name, script, want string
		is                 error
	}{
		{"unreachable", "echo 'no route to host' >&2; exit 255", "no route to host", nil},
		{"old ccm", `echo 'ccm: unknown command "usage-exchange"' >&2; exit 64`, "", ErrNoSuchCommand},
		{"ccm missing", "exit 127", "", ErrNoSuchCommand},
		{"command failed", "echo 'bad cache' >&2; exit 1", "bad cache", nil},
		{"endless output", "yes", "too much output", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fakeSSH(t, c.script)
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := PipeCCM(ctx, PipeOptions{}, "w1", "usage-exchange", nil)
			if err == nil || !strings.Contains(err.Error(), c.want) || (c.is != nil && !errors.Is(err, c.is)) {
				t.Fatalf("err=%v", err)
			}
		})
	}
}

func TestPipeCCMStopsAtTheDeadline(t *testing.T) {
	fakeSSH(t, "sleep 30")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	started := time.Now()
	if _, err := PipeCCM(ctx, PipeOptions{}, "w1", "x", nil); err == nil || time.Since(started) > 10*time.Second {
		t.Fatalf("err=%v after %s", err, time.Since(started))
	}
}

func TestControlSocketIsSkippedWhenItsPathIsTooLong(t *testing.T) {
	if args := controlArgs("/"+strings.Repeat("d", 100), "w1"); slices.ContainsFunc(args, func(a string) bool { return strings.HasPrefix(a, "ControlPath") }) {
		t.Fatalf("args %v", args)
	}
	if strings.Contains(strings.Join(controlArgs("/tmp", "a/../b"), " "), "..") {
		t.Fatal("host name reaches the socket path")
	}
}
