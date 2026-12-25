package chats

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pratikbhadane24/multiclaude/internal/handoff"
	"github.com/pratikbhadane24/multiclaude/internal/paths"
)

// ArchiveDir holds, per project, the archived conversations; it is in the
// accounts root.
const ArchiveDir = "chat-archive"

var idRE = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// Requested is the conversation claude args name by --resume or --session-id
// ("" if none; it can also be a search term).
func Requested(args []string) string {
	for i, a := range args {
		name, value, inline := strings.Cut(a, "=")
		if name != "--resume" && name != "-r" && name != "--session-id" {
			continue
		}
		if !inline && i+1 < len(args) {
			value = args[i+1]
		}
		return value
	}
	return ""
}

// RecallFor moves the conversation that args ask for, in a launch from cwd,
// back from the archive, so an id someone kept always works.
func RecallFor(p paths.Paths, cwd string, args []string) error {
	slug := handoff.Slug(cwd)
	_, err := Recall(filepath.Join(p.ClaudeDir, "projects", slug), filepath.Join(p.AccountsRoot, ArchiveDir, slug), Requested(args))
	return err
}

// Recall moves conversation id from archive back to dir when only archive
// has it, and reports whether it did.
func Recall(dir, archive, id string) (bool, error) {
	if !idRE.MatchString(id) {
		return false, nil
	}
	name := id + jsonlExt
	if _, err := os.Lstat(filepath.Join(archive, name)); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
		return false, nil
	}
	if err := move(archive, dir, name); err != nil {
		return false, err
	}
	return true, nil
}
