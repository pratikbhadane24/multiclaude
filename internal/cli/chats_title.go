package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/pratikbhadane24/multiclaude/internal/chats"
	"github.com/pratikbhadane24/multiclaude/internal/config"
)

const (
	titleHookCmd   = "title-hook"
	titleHookEvent = "UserPromptSubmit"
	// titleHookSecs is how long claude waits for the hook before going on.
	titleHookSecs = 10
	settingsFlag  = "--settings"
	// maxHookInput bounds the hook input read (it includes the prompt).
	maxHookInput = 32 << 20
)

// hookOutput is the answer of a hook that names the chat.
type hookOutput struct {
	HookSpecificOutput struct {
		HookEventName string `json:"hookEventName"`
		SessionTitle  string `json:"sessionTitle"`
	} `json:"hookSpecificOutput"`
}

// cmdTitleHook is the hook ccm gives the claudes it supervises. When Claude
// Code copies a conversation to another account it names the copy "<first
// prompt> (Branch)" whatever its name was (--name included); on the next
// prompt this hook answers with the original name, which Claude Code applies
// like /rename: chat list, window title and prompt box.
//
// It must never return 2: Claude Code would discard the prompt.
func (a *App) cmdTitleHook() (code int) {
	defer func() {
		if r := recover(); r != nil { // a Go crash exits with 2
			code = a.errorf("%s: %v", titleHookCmd, r)
		}
	}()
	var in struct {
		SessionID      string `json:"session_id"`
		TranscriptPath string `json:"transcript_path"`
		SessionTitle   string `json:"session_title"`
	}
	if err := json.NewDecoder(io.LimitReader(a.In, maxHookInput)).Decode(&in); err != nil {
		return a.errorf("%s: read input: %v", titleHookCmd, err)
	}
	if in.SessionTitle == "" || !chats.IsMadeTitle(in.SessionTitle) {
		return ExitOK // named by claude or by the user
	}
	dir := filepath.Dir(in.TranscriptPath)
	title, err := chats.TitleFor(dir, a.chatArchive(filepath.Base(dir)), in.SessionID)
	if err != nil {
		return a.errorf("%s: %v", titleHookCmd, err)
	}
	if title == "" {
		return ExitOK
	}
	var out hookOutput
	out.HookSpecificOutput.HookEventName = titleHookEvent
	out.HookSpecificOutput.SessionTitle = title
	if err := json.NewEncoder(a.Out).Encode(out); err != nil {
		return a.errorf("%s: %v", titleHookCmd, err)
	}
	return ExitOK
}

// withTitleHook returns args with the title hook added through --settings.
// Claude Code uses only the last --settings, so a launch with its own is left
// as it is; its copies are renamed by the tidying instead.
func (a *App) withTitleHook(args []string) []string {
	if a.SelfExe == "" {
		return args
	}
	for _, arg := range args {
		if arg == settingsFlag || strings.HasPrefix(arg, settingsFlag+"=") {
			return args
		}
	}
	settings, err := titleHookSettings(a.SelfExe)
	if err != nil {
		a.warnf("chat names: %v", err)
		return args
	}
	return append([]string{settingsFlag, settings}, args...)
}

// titleHookSettings is the settings JSON that runs exe as the title hook. A
// ccm that was removed or moved while claude runs is skipped.
func titleHookSettings(exe string) (string, error) {
	type command struct {
		Type    string `json:"type"`
		Command string `json:"command"`
		Timeout int    `json:"timeout"`
	}
	type matcher struct {
		Hooks []command `json:"hooks"`
	}
	bin := config.ShellJoin([]string{exe})
	run := fmt.Sprintf("test ! -x %s || %s chats %s", bin, bin, titleHookCmd)
	b, err := json.Marshal(map[string]map[string][]matcher{"hooks": {
		titleHookEvent: {{Hooks: []command{{Type: "command", Command: run, Timeout: titleHookSecs}}}},
	}})
	return string(b), err
}

// chatTitle is the name conversation id of cwd should be resumed with (""
// when there is none to give).
func (a *App) chatTitle(cwd, id string) string {
	p := a.chatProjectFor(cwd)
	title, err := chats.TitleFor(p.dir, p.archive, id)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		a.warnf("chat name: %v", err)
	}
	return title
}
