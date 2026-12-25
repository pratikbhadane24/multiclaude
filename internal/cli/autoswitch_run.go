package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pratikbhadane24/multiclaude/internal/auth"
	"github.com/pratikbhadane24/multiclaude/internal/autoswitch"
	"github.com/pratikbhadane24/multiclaude/internal/config"
	"github.com/pratikbhadane24/multiclaude/internal/handoff"
	"github.com/pratikbhadane24/multiclaude/internal/mcp"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
	"github.com/pratikbhadane24/multiclaude/internal/status"
)

// startProc starts claude for the auto-switch supervisor (a fake in tests).
func (a *App) startProc(bin string, args, env []string) (autoswitch.Proc, error) {
	if a.StartProc != nil {
		return a.StartProc(bin, args, env)
	}
	return autoswitch.StartProcess(autoswitch.OSStdio(), bin, a.withTitleHook(args), env)
}

// startRelaunch starts claude for an auto-switch relaunch, answering Claude
// Code's account dialog (a fake in tests, like startProc).
func (a *App) startRelaunch(bin string, args, env []string, log autoswitch.EventLog, name string) (autoswitch.Proc, error) {
	if a.StartProc != nil {
		return a.StartProc(bin, args, env)
	}
	return autoswitch.StartGated(autoswitch.OSStdio(), bin, a.withTitleHook(args), env, func(what string) {
		// claude is on screen now, so a failing log has nowhere to be
		// reported; Tee has already warned about it before the relaunch.
		_ = log.Printf("ccm: %s: %s", name, what)
	})
}

// runSupervised runs claude as acct under the auto-switch supervisor when
// the setting is on; ok is false when it is off or this launch cannot be
// supervised (then the caller launches claude plainly).
func (a *App) runSupervised(ctx context.Context, acct registry.Account, typed []string) (code int, ok bool) {
	cfg, err := config.Load(a.Paths)
	if err != nil || !cfg.AutoSwitch {
		return 0, false
	}
	cwd, err := realWd()
	if err != nil {
		a.warnf("auto-switch off for this launch: %v", err)
		return 0, false
	}
	latest := func() (string, error) { return latestIn(a, acct, cwd) }
	args, id, err := autoswitch.ResolveSession(config.MergedArgs(cfg, acct.Name, typed), newSessionID, latest)
	if err != nil {
		a.warnf("auto-switch off for this launch: %v", err)
		return 0, false
	}
	env, removed := autoswitch.StripCredentialEnv(os.Environ())
	if len(removed) > 0 {
		a.warnf("auto-switch: not passing %s to claude, so each account uses its own login", strings.Join(removed, ", "))
	}
	watch := a.newChatWatcher(cwd)
	defer func() { watch.stop() }()
	return autoswitch.Run(ctx, a.autoSwitchDeps(cfg, cwd, env, watch), acct, args, id), true
}

// realWd is the working directory with symlinks resolved, as claude's own
// getcwd() reports it (and so names its project directory).
func realWd() (string, error) {
	cwd, err := getwd()
	if err != nil {
		return "", fmt.Errorf("current directory: %w", err)
	}
	if real, err := filepath.EvalSymlinks(cwd); err == nil {
		return real, nil
	}
	return cwd, nil
}

// latestIn is the newest conversation for cwd (what --continue would pick).
func latestIn(a *App, acct registry.Account, cwd string) (string, error) {
	s, err := handoff.FindLatest(a.Paths, acct, cwd)
	if err != nil {
		return "", err
	}
	return s.ID, nil
}

// carryTrust makes to trust folder cwd when from does, so a chat that moves
// between them is not stopped by Claude Code's "Trust this folder?". Main's
// own .claude.json is never written, so there the question can still come up.
func (a *App) carryTrust(out io.Writer, from, to registry.Account, cwd string) {
	if to.IsMain() || from.Name == to.Name {
		return
	}
	fromJSON := a.Paths.ClaudeJSON
	if !from.IsMain() {
		fromJSON = filepath.Join(from.Dir, ".claude.json")
	}
	done, err := mcp.CarryTrust(a.Paths, fromJSON, to.Dir, cwd)
	switch {
	case err != nil:
		fmt.Fprintf(out, "ccm: warning: could not check that %s trusts this folder: %v\n", to.Name, err)
	case done:
		fmt.Fprintf(out, "ccm: %s now trusts %s, as %s does\n", to.Name, cwd, from.Name)
	}
}

// autoSwitchDeps wires the supervisor to the usage cache, the config's args
// and the real claude binary, launched with env (credential variables
// already removed) and followed by watch.
func (a *App) autoSwitchDeps(cfg config.Config, cwd string, env []string, watch *chatWatcher) autoswitch.Deps {
	d := autoswitch.NewDeps(a.Paths)
	log := autoswitch.EventLog{Path: filepath.Join(a.Paths.AccountsRoot, "logs", "auto-switch.log")}
	d.Now, d.Err, d.PromptOverride = a.Now, log.Tee(a.Err), cfg.AutoSwitchPrompt
	d.Confirm = autoswitch.ConfirmWith(status.Confirmer{Paths: a.Paths, Fetch: a.fetcher().Fetch, Now: a.Now, HasLogin: a.hasLogin})
	d.ProjectDir = func(acct registry.Account) string {
		return autoswitch.ProjectDir(handoff.ConfigDir(a.Paths, acct), cwd)
	}
	d.RelaunchArgs = func(acct registry.Account, id, prompt string) []string {
		return autoswitch.RelaunchArgs(config.MergedArgs(cfg, acct.Name, nil), id, a.chatTitle(cwd, id), prompt)
	}
	d.SessionOf = func(acct registry.Account, pid int) (string, bool) {
		return autoswitch.SessionOfPid(handoff.ConfigDir(a.Paths, acct), pid)
	}
	type starter func(bin string, args, env []string) (autoswitch.Proc, error)
	var last registry.Account // the account claude last ran on
	launch := func(acct registry.Account, args []string, start starter) (autoswitch.Proc, error) {
		watch.stop()
		last = acct
		proc, err := start(auth.Binary(a.Paths), args, auth.Env(acct, env))
		if err == nil {
			watch.follow(acct, args, proc)
		}
		return proc, err
	}
	d.Start = func(acct registry.Account, args []string) (autoswitch.Proc, error) {
		return launch(acct, args, a.startProc)
	}
	d.StartRelaunch = func(acct registry.Account, args []string) (autoswitch.Proc, error) {
		a.carryTrust(d.Err, last, acct, cwd)
		return launch(acct, args, func(bin string, args, env []string) (autoswitch.Proc, error) {
			return a.startRelaunch(bin, args, env, log, acct.Name)
		})
	}
	return d
}
