package chats

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

const (
	taskReport    = "task-notification"
	queuedCommand = "queued_command"
	queuedPrompt  = "prompt"
)

// workMarkers select the records laterWork judges.
var workMarkers = [][]byte{[]byte(`"type":"user"`), []byte(`"type":"assistant"`), []byte(`"` + queuedCommand + `"`)}

// laterWork lists the uuids of what was done in path after the message with
// uuid point: prompts (also ones queued while Claude was busy) and Claude's
// answers. Left out are prompts ccm sent, error messages, and answers that
// only acknowledge a background task's report. found is false when path has
// no such message.
func laterWork(path, point string) (uuids []string, found bool, err error) {
	reporting := false // Claude is answering a background task's report
	err = eachRecord(path, append([][]byte{[]byte(point)}, workMarkers...), func(r record) bool {
		if !found {
			found = r.UUID == point
			return true
		}
		if r.Type == "user" && !r.IsMeta && strings.TrimSpace(r.text()) != "" {
			reporting = r.originKind() == taskReport
		}
		if r.UUID != "" && !r.IsSidechain && (isPrompt(r) || isAnswer(r, reporting)) {
			uuids = append(uuids, r.UUID)
		}
		return true
	})
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	return uuids, found, nil
}

// isPrompt reports whether r is something a person asked. Claude Code marks
// those typed in its own window; programs such as Orca leave the mark out.
func isPrompt(r record) bool {
	if a := r.Attachment; a != nil && a.Type == queuedCommand {
		return a.CommandMode == queuedPrompt
	}
	if !isTyped(r) {
		return false
	}
	text := strings.TrimSpace(r.text())
	if r.Origin != nil {
		return !isCcmPrompt(text)
	}
	return text != "" && !strings.HasPrefix(text, "<") && !strings.HasPrefix(text, "[Request interrupted") && !isCcmPrompt(text)
}

// isAnswer reports whether r is work by Claude; in answer to a report only
// using a tool counts.
func isAnswer(r record, reporting bool) bool {
	if r.Type != "assistant" || r.IsAPIError {
		return false
	}
	return !reporting || r.usesTool()
}

func (r record) originKind() string {
	if r.Origin == nil {
		return ""
	}
	return r.Origin.Kind
}

func (r record) usesTool() bool {
	var blocks []struct {
		Type string `json:"type"`
	}
	if r.Message == nil || json.Unmarshal(r.Message.Content, &blocks) != nil {
		return false
	}
	for _, b := range blocks {
		if b.Type == "tool_use" {
			return true
		}
	}
	return false
}

const (
	entrypointKey      = `"entrypoint":"`
	terminalEntrypoint = "cli"
)

// madeByProgram reports whether a program (an SDK, T3, Orca) wrote in the
// chat at path, judged from both its ends. It may go on using the chat by id
// without Claude Code listing it as open.
func madeByProgram(path string) (bool, error) {
	head, tail, err := ends(path)
	if err != nil {
		return false, err
	}
	for _, data := range [][]byte{head, tail} {
		for _, part := range bytes.Split(data, []byte(entrypointKey))[1:] {
			if !bytes.HasPrefix(part, []byte(terminalEntrypoint+`"`)) {
				return true, nil
			}
		}
	}
	return false, nil
}
