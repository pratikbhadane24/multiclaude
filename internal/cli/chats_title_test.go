package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/pratikbhadane24/multiclaude/internal/config"
	"github.com/pratikbhadane24/multiclaude/internal/handoff"
	"github.com/pratikbhadane24/multiclaude/internal/status"
)

// hookInput is what Claude Code gives a UserPromptSubmit hook in chat id.
func hookInput(dir, id, shown string) string {
	b, _ := json.Marshal(map[string]string{"hook_event_name": "UserPromptSubmit", "session_id": id,
		"transcript_path": filepath.Join(dir, id+".jsonl"), "session_title": shown, "prompt": "x"})
	return string(b)
}

func TestTitleHookGivesACopyItsOriginalName(t *testing.T) {
	e, dir := chatsEnv(t)
	e.app.In = strings.NewReader(hookInput(dir, "copy", "go on (Branch)"))

	code := e.main("chats", "title-hook")

	want := `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","sessionTitle":"Original topic"}}`
	if code != ExitOK || strings.TrimSpace(e.out.String()) != want {
		t.Fatalf("code=%d out=%s err=%s", code, e.out, e.err)
	}
}

func TestTitleHookLeavesOtherChatsAlone(t *testing.T) {
	for _, shown := range []string{"", "Garden plan"} {
		e, dir := chatsEnv(t)
		e.app.In = strings.NewReader(hookInput(dir, "copy", shown))

		if code := e.main("chats", "title-hook"); code != ExitOK || e.out.Len() != 0 {
			t.Fatalf("%q: code=%d out=%s", shown, code, e.out)
		}
	}
}

// Exit code 2 would make Claude Code throw the prompt away.
func TestTitleHookNeverBlocksThePrompt(t *testing.T) {
	for _, in := range []string{"", "not json", hookInput("/nowhere", "gone", "x (Branch)"), hookInput("/nowhere", "../x", "x (Branch)")} {
		e, _ := chatsEnv(t)
		e.app.In = strings.NewReader(in)

		if code := e.main("chats", "title-hook"); code == 2 || e.out.Len() != 0 {
			t.Fatalf("%q: code=%d out=%s", in, code, e.out)
		}
	}
}

func TestWithTitleHook(t *testing.T) {
	e := newCLI(t, "")
	e.app.SelfExe = "/Applications/my ccm"

	got := e.app.withTitleHook([]string{"--d", "--resume", "x"})

	var s struct {
		Hooks map[string][]struct {
			Hooks []struct{ Type, Command string }
		}
	}
	if len(got) != 5 || got[0] != "--settings" || json.Unmarshal([]byte(got[1]), &s) != nil {
		t.Fatalf("args = %q", got)
	}
	if h := s.Hooks["UserPromptSubmit"]; len(h) != 1 || h[0].Hooks[0].Command != "test ! -x '/Applications/my ccm' || '/Applications/my ccm' chats title-hook" {
		t.Fatalf("settings = %s", got[1])
	}
	for _, own := range [][]string{{"--settings", "x.json"}, {"--settings=x.json"}} {
		if got := e.app.withTitleHook(own); !slices.Equal(got, own) {
			t.Fatalf("replaced the user's settings: %q", got)
		}
	}
	e.app.SelfExe = ""
	if got := e.app.withTitleHook([]string{"--d"}); !slices.Equal(got, []string{"--d"}) {
		t.Fatalf("no ccm path: %q", got)
	}
}

func TestTidyRefusesWhenOpenChatsAreUnknown(t *testing.T) {
	e, dir := chatsEnv(t)
	mustWrite(t, filepath.Join(e.p.AccountsRoot, "accounts.json"), "{broken")

	code := e.main("chats")

	if _, err := os.Stat(filepath.Join(dir, "orig.jsonl")); err != nil || code == ExitOK {
		t.Fatalf("code=%d err=%v", code, err)
	}
}

// A switch names the relaunched chat, and once claude has copied it the
// original leaves the chat list while the new claude is still running.
func TestAutoSwitchNamesTheChatAndArchivesTheOriginalWhileRunning(t *testing.T) {
	prev := chatWatchPacing
	chatWatchPacing = watchPacing{poll: 5 * time.Millisecond, retry: 5 * time.Millisecond, tries: 200}
	t.Cleanup(func() { chatWatchPacing = prev })
	e := newCLI(t, "")
	cwd := useCwd(t)
	shared := filepath.Join(e.p.ClaudeDir, "projects")
	mustMkdir(t, shared)
	if err := os.Symlink(shared, filepath.Join(e.workDir, "projects")); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(shared, handoff.Slug(cwd))
	rec := enableAutoSwitch(t, e, config.Config{})
	fetched, low := testNow.Add(-time.Minute), 10.0
	writeUsageCache(t, e, status.CacheAccount{Name: "main", FiveHourUsed: &low, FetchedAt: &fetched, State: "ok"},
		status.CacheAccount{Name: "work", FiveHourUsed: &low, FetchedAt: &fetched, State: "ok"})
	const copyID = "99999999-2222-4333-8444-555555555555"
	archived := make(chan bool, 1)
	rec.onStart = func(i int, c procCall, p *cliProc) {
		if i == 0 {
			mustWrite(t, filepath.Join(dir, flagValue(c.args, "--session-id")+".jsonl"),
				`{"type":"user","uuid":"u1","origin":{"kind":"human"},"message":{"content":"plan the garden"}}`+"\n"+
					`{"type":"assistant","isApiErrorMessage":true,"error":"rate_limit","message":{"content":[{"type":"text","text":"You've hit your 5-hour limit · resets 3pm (UTC)"}]}}`+"\n")
			return
		}
		orig := flagValue(c.args, "--resume")
		go func() {
			path := filepath.Join(dir, copyID+".jsonl")
			body := `{"type":"user","uuid":"u1","forkedFrom":{"sessionId":"` + orig + `","messageUuid":"u1"}}` + "\n" +
				`{"type":"custom-title","customTitle":"plan the garden (Branch)"}` + "\n"
			_ = os.WriteFile(path, []byte(body), 0o600)
			old := time.Now().Add(-time.Minute)
			_ = os.Chtimes(path, old, old)
			sess, _ := json.Marshal(map[string]any{"pid": fakePid(i), "sessionId": copyID})
			_ = os.MkdirAll(filepath.Join(e.p.ClaudeDir, "sessions"), 0o700)
			_ = os.WriteFile(filepath.Join(e.p.ClaudeDir, "sessions", "4201.json"), sess, 0o600)
			archived <- gone(filepath.Join(dir, orig+".jsonl"), 5*time.Second)
			_ = p.Signal(syscall.SIGTERM)
		}()
	}

	e.main("work")

	if len(rec.calls) != 2 || !slices.Contains(rec.calls[1].args, "--name=Plan the garden") {
		t.Fatalf("calls=%+v err=%s", rec.calls, e.err)
	}
	if !<-archived {
		t.Fatalf("original still listed; err=%s", e.err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, copyID+".jsonl"))
	if !strings.Contains(string(b), `"customTitle":"Plan the garden"`) {
		t.Fatalf("copy not renamed: %s", b)
	}
}

// gone waits up to d for path to disappear.
func gone(path string, d time.Duration) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(path); os.IsNotExist(err) {
			return true
		}
	}
	return false
}
