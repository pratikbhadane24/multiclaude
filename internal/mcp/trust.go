package mcp

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/pratikbhadane24/multiclaude/internal/paths"
)

const (
	projectsKey = "projects"
	trustKey    = "hasTrustDialogAccepted"
	// trustTries is how often a write is tried while claude keeps changing
	// the account file.
	trustTries = 3
)

// CarryTrust marks folder cwd as trusted in toDir/.claude.json when the
// account whose .claude.json is fromJSON trusts it (itself or through a
// parent folder), and reports whether it wrote. Claude Code asks about trust
// once per account, which would stop a chat that moves to another account
// unattended. Only cwd is trusted, never the parent, and like Sync it
// refuses to write main's file.
func CarryTrust(p paths.Paths, fromJSON, toDir, cwd string) (bool, error) {
	dir := filepath.Clean(toDir)
	if err := checkTarget(p, dir); err != nil {
		return false, err
	}
	if !filepath.IsAbs(cwd) {
		return false, nil
	}
	from, err := readAccount(fromJSON)
	if err != nil {
		return false, err
	}
	trusted, err := trusts(from.members, cwd)
	if err != nil || !trusted {
		return false, err
	}
	unlock, err := acquireLock(filepath.Join(p.AccountsRoot, lockFileName))
	if err != nil {
		return false, err
	}
	defer unlock()
	path := filepath.Join(dir, claudeJSON)
	for try := 1; ; try++ {
		done, err := trustIn(path, cwd)
		if !errors.Is(err, ErrAccountChanged) || try == trustTries {
			return done, err
		}
	}
}

// trustIn marks cwd as trusted in the account file at path.
func trustIn(path, cwd string) (bool, error) {
	acc, err := readAccount(path)
	if err != nil {
		return false, err
	}
	already, err := trusts(acc.members, cwd)
	if err != nil || already {
		return false, err
	}
	projects, err := object(acc.members, projectsKey)
	if err != nil {
		return false, fmt.Errorf("%s (left untouched): %w", path, err)
	}
	project, err := object(projects, cwd)
	if err != nil {
		return false, fmt.Errorf("%s (left untouched): %w", path, err)
	}
	val, err := renderObject(withMember(project, trustKey, json.RawMessage("true")))
	if err != nil {
		return false, fmt.Errorf("encode %s: %w", path, err)
	}
	if val, err = renderObject(withMember(projects, cwd, val)); err != nil {
		return false, fmt.Errorf("encode %s: %w", path, err)
	}
	err = writeMembers(path, withMember(acc.members, projectsKey, val), acc.stamp)
	return err == nil, err
}

// trusts reports whether an account file trusts cwd or a parent of it.
func trusts(members []member, cwd string) (bool, error) {
	projects, err := object(members, projectsKey)
	if err != nil {
		return false, err
	}
	for dir := filepath.Clean(cwd); ; dir = filepath.Dir(dir) {
		project, err := object(projects, dir)
		if err != nil {
			return false, err
		}
		if raw, ok := lookup(project, trustKey); ok && string(raw) == "true" {
			return true, nil
		}
		if dir == filepath.Dir(dir) {
			return false, nil
		}
	}
}

// object is the members of the object under key; absent or null means empty.
func object(members []member, key string) ([]member, error) {
	raw, ok := lookup(members, key)
	if !ok || string(raw) == "null" {
		return nil, nil
	}
	out, err := parseObject(raw)
	if err != nil {
		return nil, fmt.Errorf("%s is not an object: %w", key, err)
	}
	return out, nil
}
