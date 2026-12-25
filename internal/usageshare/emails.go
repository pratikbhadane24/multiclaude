package usageshare

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

const claudeJSONName = ".claude.json"

// emailFiller returns a func that completes a cache entry without an email:
// from the registry, else from the login Claude Code recorded in the
// account's .claude.json. Accounts are matched between Macs by email, so an
// entry that stays without one is not shared.
func emailFiller(p paths.Paths) func(status.CacheAccount) status.CacheAccount {
	accts, err := registry.Load(p)
	if err != nil {
		accts = nil // unreadable registry: every ccm command reports it
	}
	return func(e status.CacheAccount) status.CacheAccount {
		if e.Email != "" || e.State == string(usage.StateLoggedOut) {
			return e
		}
		a, ok := registry.Find(accts, e.Name)
		if !ok {
			return e
		}
		out := e
		out.Email = a.Email
		if out.Email == "" {
			out.Email = recordedEmail(p, a, e.LoginID)
		}
		return out
	}
}

// recordedEmail is the email in a's .claude.json; "" when it cannot be read
// or belongs to another login than loginID.
func recordedEmail(p paths.Paths, a registry.Account, loginID string) string {
	path := p.ClaudeJSON
	if !a.IsMain() {
		path = filepath.Join(a.Dir, claudeJSONName)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var f struct {
		OAuthAccount struct {
			Email string `json:"emailAddress"`
			ID    string `json:"accountUuid"`
		} `json:"oauthAccount"`
	}
	if json.Unmarshal(data, &f) != nil {
		return ""
	}
	if id := f.OAuthAccount.ID; id != "" && loginID != "" && id != loginID {
		return ""
	}
	return f.OAuthAccount.Email
}
