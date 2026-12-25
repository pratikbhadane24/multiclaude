package cli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pratikbhadane24/multiclaude/internal/keychain"
	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
)

const securityBin = "/usr/bin/security"

const removeUsage = "remove <name> [--purge] [--yes]"

// cmdRemove handles `ccm remove <name> [--purge] [--yes]`: the account is
// removed here and on every worker that has it.
func (a *App) cmdRemove(ctx context.Context, args []string) int {
	fs := a.newFlags("remove")
	purge := fs.Bool("purge", false, "also delete the account dir and its Keychain item (here and on workers)")
	yes := fs.Bool("yes", false, "do not ask for confirmation")
	pos, code, ok := a.parseArgs(fs, args, 1, removeUsage)
	if !ok {
		return code
	}
	accts, err := registry.Load(a.Paths)
	if err != nil {
		return a.errorf("%v", err)
	}
	acct, found := registry.Find(accts, pos[0])
	switch {
	case !found:
		return a.errorf("unknown account %q", pos[0])
	case acct.IsMain():
		return a.errorf("the main account cannot be removed")
	}
	if *purge {
		if err := purgeAllowed(a.Paths, acct.Dir); err != nil {
			return a.errorf("refusing --purge: %v", err)
		}
	}
	if !*yes {
		if code, ok := a.confirmRemove(ctx, acct.Name); !ok {
			return code
		}
	}
	if err := registry.Save(a.Paths, registry.Without(accts, acct.Name)); err != nil {
		return a.errorf("%v", err)
	}
	a.printf("Removed account %q.\n", acct.Name)
	if !*purge {
		a.printf("Its files are kept in %s (use --purge to delete them).\n", acct.Dir)
	} else if code := a.purge(ctx, acct); code != ExitOK {
		return code
	}
	a.printf("Its T3 Code instance (claude-%s) is not removed; delete it in T3 Code, then run ccm t3-sync.\n", acct.Name)
	return a.removeOnWorkers(ctx, acct.Name, *purge)
}

// confirmRemove asks before removing; ok is false (with the exit code) when
// the user declines or interrupts.
func (a *App) confirmRemove(ctx context.Context, name string) (int, bool) {
	yes, interrupted := a.confirm(ctx, fmt.Sprintf("Remove account %q? [y/N] ", name))
	if yes {
		return ExitOK, true
	}
	a.printf("Cancelled.\n")
	if interrupted {
		return ExitInterrupted, false
	}
	return ExitError, false
}

// confirm asks a y/N question; interrupted reports a Ctrl-C while waiting.
func (a *App) confirm(ctx context.Context, prompt string) (yes, interrupted bool) {
	answer, err := a.promptLine(ctx, prompt)
	if err != nil {
		a.printf("\n")
		return false, ctx.Err() != nil
	}
	answer = strings.ToLower(answer)
	return answer == "y" || answer == "yes", false
}

// resolved returns p with symlinks evaluated; a missing tail is kept as-is
// after resolving its deepest existing ancestor.
func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	parent := filepath.Dir(p)
	if parent == p {
		return filepath.Clean(p)
	}
	return filepath.Join(resolved(parent), filepath.Base(p))
}

// sameFile reports whether a and b exist and are the same file (case- and symlink-proof).
func sameFile(a, b string) bool {
	ia, err := os.Stat(a)
	if err != nil {
		return false
	}
	ib, err := os.Stat(b)
	return err == nil && os.SameFile(ia, ib)
}

// pathOrAncestorIs reports whether path or any of its ancestors is the same file as other.
func pathOrAncestorIs(path, other string) bool {
	for p := resolved(path); ; p = filepath.Dir(p) {
		if sameFile(p, other) {
			return true
		}
		if filepath.Dir(p) == p {
			return false
		}
	}
}

// rootOverlaps reports whether the accounts root is Home, ClaudeDir, or inside ClaudeDir.
func rootOverlaps(p paths.Paths) bool {
	return sameFile(p.AccountsRoot, p.Home) || pathOrAncestorIs(p.AccountsRoot, p.ClaudeDir)
}

// purgeAllowed accepts only a real (non-symlink) direct child of the accounts
// root. Everything is compared by file identity so case variants (APFS) and
// symlinks cannot alias the shim dir, the Claude dir, home or their ancestors.
func purgeAllowed(p paths.Paths, dir string) error {
	if dir == "" || !filepath.IsAbs(dir) {
		return fmt.Errorf("account dir %q is not an absolute path", dir)
	}
	if rootOverlaps(p) {
		return fmt.Errorf("accounts root overlaps your home or ~/.claude")
	}
	clean := filepath.Clean(dir)
	if !sameFile(filepath.Dir(clean), p.AccountsRoot) {
		return fmt.Errorf("%s is outside %s (must be a direct child)", clean, p.AccountsRoot)
	}
	fi, err := os.Lstat(clean)
	if err != nil {
		return nil // nothing there, nothing to delete
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("%s is a symlink", clean)
	}
	if sameFile(clean, filepath.Dir(p.ShimPath)) {
		return fmt.Errorf("%s is the shim directory", clean)
	}
	for _, protected := range []string{p.ClaudeDir, p.Home} {
		if protected != "" && pathOrAncestorIs(protected, clean) {
			return fmt.Errorf("%s is or contains %s", clean, protected)
		}
	}
	return nil
}

// purge deletes the account dir and its Keychain item.
func (a *App) purge(ctx context.Context, acct registry.Account) int {
	code := ExitOK
	if err := os.RemoveAll(acct.Dir); err != nil {
		code = a.errorf("could not fully delete %s: %v\nLeftover files remain; remove them with: rm -rf %q", acct.Dir, err, acct.Dir)
	} else {
		a.printf("Deleted %s.\n", acct.Dir)
	}
	svc := keychain.Service(acct.Dir)
	res, err := a.Runner.Run(ctx, securityBin, []string{"delete-generic-password", "-s", svc}, nil, false)
	if err != nil {
		return a.errorf("delete Keychain item %q: %v", svc, err)
	}
	if res.Code != 0 {
		a.warnf("no Keychain item %q deleted (security exited %d)", svc, res.Code)
		return code
	}
	a.printf("Deleted Keychain item %q.\n", svc)
	return code
}
