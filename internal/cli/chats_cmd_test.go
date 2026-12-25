package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pratikbhadane24/multiclaude/internal/chats"
	"github.com/pratikbhadane24/multiclaude/internal/handoff"
)

const chatsCwd = "/Users/x/Work/chats-proj"

// chatsEnv seeds shared history with an original chat and its copy on
// another account, titled the way Claude Code titles copies.
func chatsEnv(t *testing.T) (*cliEnv, string) {
	t.Helper()
	prev := getwd
	getwd = func() (string, error) { return chatsCwd, nil }
	t.Cleanup(func() { getwd = prev })
	e := newCLI(t, "")
	dir := filepath.Join(e.p.ClaudeDir, "projects", handoff.Slug(chatsCwd))
	mustWrite(t, filepath.Join(dir, "orig.jsonl"),
		`{"type":"session-owner","accountUuid":"A"}`+"\n"+
			`{"type":"user","uuid":"u1","origin":{"kind":"human"}}`+"\n"+
			`{"type":"ai-title","aiTitle":"Original topic"}`+"\n")
	mustWrite(t, filepath.Join(dir, "copy.jsonl"),
		`{"type":"session-owner","accountUuid":"B"}`+"\n"+
			`{"type":"system","forkedFrom":{"sessionId":"orig","messageUuid":"u1"}}`+"\n"+
			`{"type":"custom-title","customTitle":"go on (Branch)"}`+"\n")
	return e, dir
}

func TestChatsDryRunChangesNothing(t *testing.T) {
	e, dir := chatsEnv(t)

	code := e.main("chats", "--dry-run")

	if code != ExitOK {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
	out := e.out.String()
	if !strings.Contains(out, "archive orig (continued in copy)") || !strings.Contains(out, `"Original topic"`) {
		t.Fatalf("out=%q", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "orig.jsonl")); err != nil {
		t.Fatalf("dry run moved orig: %v", err)
	}
}

func TestChatsArchivesAndRestores(t *testing.T) {
	e, dir := chatsEnv(t)

	code := e.main("chats")

	if code != ExitOK {
		t.Fatalf("code=%d err=%s", code, e.err)
	}
	archived := filepath.Join(e.p.AccountsRoot, chats.ArchiveDir, handoff.Slug(chatsCwd), "orig.jsonl")
	if _, err := os.Stat(archived); err != nil {
		t.Fatalf("orig not archived: %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "copy.jsonl"))
	if !strings.Contains(string(b), `"customTitle":"Original topic"`) {
		t.Fatalf("copy not retitled: %s", b)
	}

	if code := e.main("chats", "restore"); code != ExitOK {
		t.Fatalf("restore code=%d err=%s", code, e.err)
	}
	if _, err := os.Stat(filepath.Join(dir, "orig.jsonl")); err != nil {
		t.Fatalf("orig not restored: %v", err)
	}
}

func TestChatsRejectsRestoreDryRun(t *testing.T) {
	e, _ := chatsEnv(t)

	if code := e.main("chats", "restore", "--dry-run"); code != ExitUsage {
		t.Fatalf("code=%d", code)
	}
}
