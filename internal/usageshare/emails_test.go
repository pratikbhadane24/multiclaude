package usageshare

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
)

func macPaths(t *testing.T) paths.Paths {
	t.Helper()
	root := t.TempDir()
	return paths.Paths{Home: root, ClaudeDir: filepath.Join(root, ".claude"), ClaudeJSON: filepath.Join(root, ".claude.json"),
		AccountsRoot: filepath.Join(root, "accts")}
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestFillEmail(t *testing.T) {
	p := macPaths(t)
	workDir, oldDir := filepath.Join(p.AccountsRoot, "work"), filepath.Join(p.AccountsRoot, "old")
	accts := []registry.Account{{Name: "reg", Dir: "/x", Email: "reg@x.io"}, {Name: "work", Dir: workDir}, {Name: "old", Dir: oldDir}}
	if err := registry.Save(p, accts); err != nil {
		t.Fatal(err)
	}
	put(t, p.ClaudeJSON, `{"oauthAccount":{"emailAddress":"Main@x.io","accountUuid":"id-main"}}`)
	put(t, filepath.Join(workDir, ".claude.json"), `{"oauthAccount":{"emailAddress":"work@x.io"}}`)
	put(t, filepath.Join(oldDir, ".claude.json"), `not json`)
	cases := []struct {
		name string
		in   status.CacheAccount
		want string
	}{
		{"known email is kept", status.CacheAccount{Name: "reg", Email: "have@x.io"}, "have@x.io"},
		{"registry email", status.CacheAccount{Name: "reg"}, "reg@x.io"},
		{"main's claude.json", status.CacheAccount{Name: "main", LoginID: "id-main"}, "Main@x.io"},
		{"claude.json of another login", status.CacheAccount{Name: "main", LoginID: "id-other"}, ""},
		{"account's claude.json", status.CacheAccount{Name: "work"}, "work@x.io"},
		{"unreadable claude.json", status.CacheAccount{Name: "old"}, ""},
		{"unregistered name", status.CacheAccount{Name: "gone"}, ""},
		{"logged out", status.CacheAccount{Name: "main", State: "logged-out"}, ""},
	}
	fill := emailFiller(p)
	for _, c := range cases {
		if got := fill(c.in).Email; got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
}
