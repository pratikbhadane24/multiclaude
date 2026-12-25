package shim

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pratikbhadane24/multiclaude/internal/chats"
	"github.com/pratikbhadane24/multiclaude/internal/handoff"
)

func TestMainBringsBackAnArchivedChatItResumes(t *testing.T) {
	const id = "0ad1b71e-d96f-4047-adc0-c0e926fce342"
	f := newFixture(t)
	cwd, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	dir := filepath.Join(f.p.ClaudeDir, "projects", handoff.Slug(cwd))
	archive := filepath.Join(f.p.AccountsRoot, chats.ArchiveDir, handoff.Slug(cwd))
	for _, d := range []string{dir, archive} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(archive, id+".jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	if err := Main([]string{"--print", "--resume", id}, nil, f.deps()); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(dir, id+".jsonl")); err != nil || len(f.calls) != 1 {
		t.Fatalf("err=%v calls=%d", err, len(f.calls))
	}
}
