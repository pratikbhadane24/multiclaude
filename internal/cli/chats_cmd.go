package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pratikbhadane24/multiclaude/internal/chats"
	"github.com/pratikbhadane24/multiclaude/internal/consts"
	"github.com/pratikbhadane24/multiclaude/internal/handoff"
	"github.com/pratikbhadane24/multiclaude/internal/registry"
)

const (
	chatsUsage    = "chats [--all] [--dry-run] | chats restore [--all]"
	maxTitleShown = 60
)

// chatProject is one project directory of shared history and its archive.
type chatProject struct{ dir, archive string }

// chatsProjectsDir is the shared projects dir (main's; every account links it).
func (a *App) chatsProjectsDir() string {
	return filepath.Join(a.Paths.ClaudeDir, "projects")
}

// chatProjectFor is the project of the conversations started in cwd.
func (a *App) chatProjectFor(cwd string) chatProject {
	slug := handoff.Slug(cwd)
	return chatProject{dir: filepath.Join(a.chatsProjectsDir(), slug), archive: a.chatArchive(slug)}
}

// chatArchive is where the archived chats of project directory slug go.
func (a *App) chatArchive(slug string) string {
	return filepath.Join(a.Paths.AccountsRoot, chats.ArchiveDir, slug)
}

// allChatProjects lists every project directory of shared history.
func (a *App) allChatProjects() ([]chatProject, error) {
	entries, err := os.ReadDir(a.chatsProjectsDir())
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", a.chatsProjectsDir(), err)
	}
	var out []chatProject
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, chatProject{dir: filepath.Join(a.chatsProjectsDir(), e.Name()), archive: a.chatArchive(e.Name())})
		}
	}
	return out, nil
}

// cmdChats tidies Claude Code's chat list: originals replaced by a copy on
// another account and chats without a message are archived, and every chat
// gets a name that says what it is about.
func (a *App) cmdChats(_ context.Context, args []string) int {
	if len(args) == 1 && args[0] == titleHookCmd {
		return a.cmdTitleHook()
	}
	restore := len(args) > 0 && args[0] == "restore"
	if restore {
		args = args[1:]
	}
	fs := a.newFlags("chats")
	all := fs.Bool("all", false, "every project folder, not just this one")
	dry := fs.Bool("dry-run", false, "show what would change, change nothing")
	if _, code, ok := a.parseArgs(fs, args, 0, chatsUsage); !ok {
		return code
	}
	if restore && *dry {
		return a.usageErr(chatsUsage)
	}
	projects, code, ok := a.chatsTargets(*all)
	if !ok {
		return code
	}
	if restore {
		return a.restoreChats(projects)
	}
	return a.tidyChats(projects, *dry)
}

// chatsTargets is every project (all) or the working directory's.
func (a *App) chatsTargets(all bool) ([]chatProject, int, bool) {
	if all {
		ps, err := a.allChatProjects()
		if err != nil {
			return nil, a.errorf("%v", err), false
		}
		return ps, ExitOK, true
	}
	cwd, err := realWd()
	if err != nil {
		return nil, a.errorf("%v", err), false
	}
	return []chatProject{a.chatProjectFor(cwd)}, ExitOK, true
}

// liveChats is the conversations open in a running claude right now. Without
// the account list that is unknown, and nothing may be archived.
func (a *App) liveChats() (map[string]bool, error) {
	accts, err := registry.Load(a.Paths)
	if err != nil {
		return nil, fmt.Errorf("which chats are open: %w", err)
	}
	if _, ok := registry.Find(accts, consts.MainName); !ok {
		accts = append(accts, registry.Account{Name: consts.MainName})
	}
	return handoff.LiveSessions(a.Paths, accts), nil
}

func (a *App) tidyChats(projects []chatProject, dry bool) int {
	live, err := a.liveChats()
	if err != nil {
		return a.errorf("%v", err)
	}
	hidden, retitled, failed := 0, 0, 0
	for _, p := range projects {
		plan, err := chats.PlanDir(p.dir, p.archive, live)
		if err != nil {
			if !os.IsNotExist(err) {
				a.warnf("%v", err)
				failed++
			}
			continue
		}
		a.printPlan(plan)
		if dry {
			hidden, retitled = hidden+len(plan.Hide), retitled+len(plan.Retitle)
			continue
		}
		res := plan.Apply()
		hidden, retitled, failed = hidden+res.Hidden, retitled+res.Retitled, failed+len(res.Errs)
		for _, e := range res.Errs {
			a.warnf("%v", e)
		}
	}
	if dry {
		a.printf("Would archive %d replaced or empty chat(s) and fix %d title(s).\n", hidden, retitled)
	} else {
		a.printf("Archived %d replaced or empty chat(s) and fixed %d title(s).\n", hidden, retitled)
	}
	if failed > 0 {
		return ExitError
	}
	return ExitOK
}

// printPlan lists what a project's plan changes.
func (a *App) printPlan(p chats.Plan) {
	if p.Empty() {
		return
	}
	a.printf("%s\n", filepath.Base(p.Dir))
	for _, h := range p.Hide {
		if h.By == "" {
			a.printf("  archive %s (empty)\n", h.ID)
			continue
		}
		a.printf("  archive %s (continued in %s)\n", h.ID, h.By)
	}
	for _, id := range p.Return {
		a.printf("  return  %s: saved files its copies refer to\n", id)
	}
	for _, t := range p.Retitle {
		a.printf("  title   %s: %q -> %q\n", t.ID, clip(t.From), clip(t.To))
	}
}

func (a *App) restoreChats(projects []chatProject) int {
	total, failed := 0, 0
	for _, p := range projects {
		n, errs := chats.Restore(p.dir, p.archive)
		total, failed = total+n, failed+len(errs)
		for _, e := range errs {
			a.warnf("%v", e)
		}
	}
	a.printf("Restored %d chat(s).\n", total)
	if failed > 0 {
		return ExitError
	}
	return ExitOK
}

// autoTidyChats quietly tidies the project of cwd (before and after a
// launch); problems are reported as warnings and never stop the launch.
// Conversation keep ("" for none) is about to be opened and stays.
func (a *App) autoTidyChats(cwd, keep string) {
	for _, e := range a.tidyFolder(cwd, keep).Errs {
		a.warnf("tidy chats: %v", e)
	}
}

// tidyFolder tidies the project of cwd without printing anything, treating
// conversation keep ("" for none) as open.
func (a *App) tidyFolder(cwd, keep string) chats.Result {
	p := a.chatProjectFor(cwd)
	if _, err := os.Stat(p.dir); errors.Is(err, os.ErrNotExist) {
		return chats.Result{} // no chats here yet
	}
	live, err := a.liveChats()
	if err != nil {
		return chats.Result{Errs: []error{err}}
	}
	if keep != "" {
		live[keep] = true
	}
	plan, err := chats.PlanDir(p.dir, p.archive, live)
	if err != nil {
		return chats.Result{Errs: []error{err}}
	}
	return plan.Apply()
}

// clip shortens a title for display.
func clip(s string) string {
	s = strings.TrimSpace(s)
	if r := []rune(s); len(r) > maxTitleShown {
		return string(r[:maxTitleShown-1]) + "…"
	}
	return s
}
