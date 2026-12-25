// Command ccm-shim is installed as ~/.claude-accounts/bin/claude. It syncs
// MCP servers into the active account and then execs the real claude.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"

	"github.com/pratikbhadane24/multiclaude/internal/links"
	"github.com/pratikbhadane24/multiclaude/internal/paths"
	"github.com/pratikbhadane24/multiclaude/internal/sdkproxy"
	"github.com/pratikbhadane24/multiclaude/internal/shim"
	"github.com/pratikbhadane24/multiclaude/internal/usageshare"
)

// exitCannotStart is the shell's "command not found" status.
const exitCannotStart = 127

type superviseFunc func(args, env []string, prepare func(dir string)) (int, bool)

// sharingUsage makes supervise share usage with the workers while it runs
// claude (SDK and T3 sessions have no status line or dashboard to do it).
func sharingUsage(p paths.Paths, supervise superviseFunc) superviseFunc {
	return func(args, env []string, prepare func(dir string)) (int, bool) {
		ctx, stop := context.WithCancel(context.Background())
		defer stop()
		go usageshare.NewHub(p).Keep(ctx)
		return supervise(args, env, prepare)
	}
}

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		fmt.Fprintf(os.Stderr, "ccm: cannot start claude: home dir: %v\n", err)
		os.Exit(exitCannotStart)
	}
	p := paths.Resolve(os.Getenv, home)
	deps := shim.Deps{
		Paths:     p,
		Exec:      syscall.Exec,
		Stderr:    os.Stderr,
		Inspect:   links.Inspect,
		Self:      os.Executable,
		Supervise: sharingUsage(p, sdkproxy.Supervisor(p, os.Stderr)),
		Exit:      os.Exit,
	}
	err = shim.Main(os.Args[1:], os.Environ(), deps)
	if err == nil {
		return
	}
	if errors.Is(err, shim.ErrSelfExec) {
		fmt.Fprintln(os.Stderr, err)
	} else {
		fmt.Fprintf(os.Stderr, "ccm: cannot start claude: %v\n", err)
	}
	os.Exit(exitCannotStart)
}
