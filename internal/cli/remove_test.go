package cli

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pratikbhadane24/multiclaude/internal/keychain"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/run"
	"github.com/pratikbhadane24/multiclaude/internal/worker"
)

func loadAccts(t *testing.T, e *cliEnv) []registry.Account {
	t.Helper()
	accts, err := registry.Load(e.p)
	if err != nil {
		t.Fatal(err)
	}
	return accts
}

func TestRemoveDeclinedLeavesRegistry(t *testing.T) {
	e := newCLI(t, "n\n")
	before := loadAccts(t, e)

	code := e.main("remove", "work")

	if code != ExitError || !strings.Contains(e.out.String(), `Remove account "work"? [y/N] `) || !strings.Contains(e.out.String(), "Cancelled.") {
		t.Fatalf("code=%d out=%s", code, e.out)
	}
	if !reflect.DeepEqual(loadAccts(t, e), before) {
		t.Fatal("registry changed")
	}
}

func TestRemoveConfirmedKeepsDirWithoutPurge(t *testing.T) {
	e := newCLI(t, "y\n")

	code := e.main("remove", "work")

	if code != ExitOK {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
	if _, ok := registry.Find(loadAccts(t, e), "work"); ok {
		t.Fatal("work still registered")
	}
	if _, err := os.Stat(e.workDir); err != nil {
		t.Fatalf("dir removed without --purge: %v", err)
	}
	if len(e.callsTo(securityPath)) != 0 {
		t.Fatal("security must not run without --purge")
	}
}

func TestRemovePurgeDeletesDirAndKeychainItem(t *testing.T) {
	e := newCLI(t, "y\n")

	code := e.main("remove", "work", "--purge")

	if code != ExitOK {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
	if _, err := os.Stat(e.workDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dir still there: %v", err)
	}
	want := []string{"delete-generic-password", "-s", keychain.Service(e.workDir)}
	calls := e.callsTo(securityPath)
	if len(calls) != 1 || !reflect.DeepEqual(calls[0].Args, want) {
		t.Fatalf("security calls=%v", calls)
	}
	if !strings.Contains(e.out.String(), "ccm t3-sync") {
		t.Fatalf("missing t3 hint: %s", e.out)
	}
}

func TestRemovePurgeRefusesDirOutsideAccountsRoot(t *testing.T) {
	e := newCLI(t, "y\n")
	outside := filepath.Join(e.p.Home, "elsewhere")
	mustMkdir(t, outside)
	accts := registry.With(loadAccts(t, e), registry.Account{Name: "odd", Dir: outside})
	if err := registry.Save(e.p, accts); err != nil {
		t.Fatal(err)
	}

	code := e.main("remove", "--purge", "odd")

	if code != ExitError || !strings.Contains(e.err.String(), "outside") {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatalf("outside dir touched: %v", err)
	}
	if _, ok := registry.Find(loadAccts(t, e), "odd"); !ok {
		t.Fatal("registry changed")
	}
	if len(e.callsTo(securityPath)) != 0 {
		t.Fatal("security must not run")
	}
}

func TestRemoveMainRefused(t *testing.T) {
	e := newCLI(t, "y\n")
	if code := e.main("remove", "main"); code != ExitError {
		t.Fatalf("code=%d", code)
	}
}

func TestRemoveUnknownAccount(t *testing.T) {
	e := newCLI(t, "y\n")
	if code := e.main("remove", "nope"); code != ExitError || !strings.Contains(e.err.String(), "unknown account") {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
}

// withWorker registers one worker that lists accounts, and answers its ssh
// `ccm list --json` with listJSON; remove scripts exit removeCode.
func withWorker(t *testing.T, e *cliEnv, accounts []string, listJSON string, removeCode int) {
	t.Helper()
	ws := []worker.Worker{{Name: "w1", SSHHost: "w1", Accounts: accounts}}
	if err := worker.Save(e.p, ws); err != nil {
		t.Fatal(err)
	}
	base := e.fake.Respond
	e.fake.Respond = func(c run.Call) (run.Result, error) {
		if c.Name != "ssh" {
			return base(c)
		}
		script := strings.Join(c.Args, " ")
		switch {
		case strings.Contains(script, "list --json"):
			return run.Result{Stdout: listJSON}, nil
		case strings.Contains(script, " remove "):
			return run.Result{Code: removeCode, Stderr: "remote failed"}, nil
		}
		return run.Result{}, nil
	}
}

func sshScripts(e *cliEnv) []string {
	var out []string
	for _, c := range e.callsTo("ssh") {
		out = append(out, strings.Join(c.Args, " "))
	}
	return out
}

func TestRemoveAlsoRemovesOnWorkers(t *testing.T) {
	e := newCLI(t, "y\n")
	withWorker(t, e, []string{"work", "other"}, `[{"name":"work","loggedIn":true}]`, 0)

	code := e.main("remove", "work", "--purge")

	if code != ExitOK {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
	scripts := sshScripts(e)
	if len(scripts) != 2 || !strings.Contains(scripts[1], "remove") || !strings.Contains(scripts[1], "--purge") {
		t.Fatalf("ssh scripts = %v", scripts)
	}
	ws, err := worker.Load(e.p)
	if err != nil || !reflect.DeepEqual(ws[0].Accounts, []string{"other"}) {
		t.Fatalf("workers = %+v err=%v", ws, err)
	}
	if !strings.Contains(e.out.String(), "w1") {
		t.Fatalf("no worker report: %s", e.out)
	}
}

func TestRemoveYesSkipsPrompt(t *testing.T) {
	e := newCLI(t, "")

	code := e.main("remove", "work", "--yes")

	if code != ExitOK || strings.Contains(e.out.String(), "[y/N]") {
		t.Fatalf("code=%d out=%s err=%s", code, e.out, e.err)
	}
}

func TestRemoveWorkerFailureIsReportedButHubRemoved(t *testing.T) {
	e := newCLI(t, "y\n")
	withWorker(t, e, []string{"work"}, `[{"name":"work"}]`, 1)

	code := e.main("remove", "work")

	if code != ExitError || !strings.Contains(e.err.String(), "w1") {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
	if _, ok := registry.Find(loadAccts(t, e), "work"); ok {
		t.Fatal("hub account should be removed even when a worker fails")
	}
	ws, _ := worker.Load(e.p)
	if !reflect.DeepEqual(ws[0].Accounts, []string{"work"}) {
		t.Fatalf("failed worker must keep the account listed: %+v", ws)
	}
}
