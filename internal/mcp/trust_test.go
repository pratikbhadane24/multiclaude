package mcp

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
)

type trustEnv struct {
	p        paths.Paths
	from, to string // account directories
}

func newTrustEnv(t *testing.T, from, to string) trustEnv {
	t.Helper()
	home := t.TempDir()
	root := filepath.Join(home, ".claude-accounts")
	e := trustEnv{
		p:    paths.Paths{Home: home, ClaudeDir: filepath.Join(home, ".claude"), ClaudeJSON: filepath.Join(home, claudeJSON), AccountsRoot: root},
		from: filepath.Join(root, "a"), to: filepath.Join(root, "b"),
	}
	for dir, data := range map[string]string{e.from: from, e.to: to} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if data == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, claudeJSON), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func (e trustEnv) carry(cwd string) (bool, error) {
	return CarryTrust(e.p, filepath.Join(e.from, claudeJSON), e.to, cwd)
}

func readTo(t *testing.T, e trustEnv) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.to, claudeJSON))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

const trustsWork = `{"projects":{"/work":{"hasTrustDialogAccepted":true,"allowedTools":["Bash"]}}}`

func TestCarryTrust_TrustsOnlyTheFolderAndKeepsTheRest(t *testing.T) {
	e := newTrustEnv(t, trustsWork, `{"userID":"u","projects":{"/other":{"x":1},"/work/app":{"lastCost":2,"hasTrustDialogAccepted":false}},"z":9007199254740993}`)

	done, err := e.carry("/work/app")

	if err != nil || !done {
		t.Fatalf("done=%v err=%v", done, err)
	}
	var got struct {
		UserID   string                                `json:"userID"`
		Z        json.Number                           `json:"z"`
		Projects map[string]map[string]json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal([]byte(readTo(t, e)), &got); err != nil {
		t.Fatal(err)
	}
	app := got.Projects["/work/app"]
	if string(app["hasTrustDialogAccepted"]) != "true" || string(app["lastCost"]) != "2" || len(app) != 2 {
		t.Errorf("app = %s", app)
	}
	if got.UserID != "u" || got.Z != "9007199254740993" || len(got.Projects) != 2 || string(got.Projects["/other"]["x"]) != "1" {
		t.Errorf("rest changed: %s", readTo(t, e))
	}
}

func TestCarryTrust_CreatesMissingEntries(t *testing.T) {
	for name, to := range map[string]string{"no file": "", "no projects": `{"a":1}`, "null projects": `{"projects":null}`} {
		t.Run(name, func(t *testing.T) {
			e := newTrustEnv(t, trustsWork, to)
			if done, err := e.carry("/work"); err != nil || !done {
				t.Fatalf("done=%v err=%v", done, err)
			}
			if done, err := e.carry("/work"); err != nil || done {
				t.Fatalf("second time: done=%v err=%v", done, err)
			}
		})
	}
}

func TestCarryTrust_ChangesNothing(t *testing.T) {
	const plain = `{"projects":{}}`
	for name, c := range map[string]struct{ from, to, cwd string }{
		"source does not trust it": {`{"projects":{"/work":{"hasTrustDialogAccepted":false}}}`, plain, "/work"},
		"source trusts a sibling":  {trustsWork, plain, "/workshop"},
		"source trusts a child":    {`{"projects":{"/work/app":{"hasTrustDialogAccepted":true}}}`, plain, "/work"},
		"source file is missing":   {"", plain, "/work"},
		"target trusts a parent":   {trustsWork, `{"projects":{"/work":{"hasTrustDialogAccepted":true}}}`, "/work/app"},
		"relative folder":          {trustsWork, plain, "work"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newTrustEnv(t, c.from, c.to)
			if done, err := e.carry(c.cwd); err != nil || done {
				t.Fatalf("done=%v err=%v", done, err)
			}
			if got := readTo(t, e); got != c.to {
				t.Fatalf("written: %s", got)
			}
		})
	}
}

func TestCarryTrust_LeavesBrokenFilesAndMainAlone(t *testing.T) {
	e := newTrustEnv(t, trustsWork, `{"projects":`)
	if done, err := e.carry("/work"); err == nil || done {
		t.Fatalf("done=%v err=%v", done, err)
	}
	if got := readTo(t, e); got != `{"projects":` {
		t.Fatalf("written: %s", got)
	}
	if _, err := CarryTrust(e.p, filepath.Join(e.from, claudeJSON), e.p.ClaudeDir, "/work"); !errors.Is(err, ErrMainTarget) {
		t.Fatalf("main: err=%v", err)
	}
}
