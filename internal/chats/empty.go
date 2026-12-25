package chats

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"time"
)

const (
	// maxEmptyBytes bounds a transcript worth checking for emptiness; one
	// without messages holds little more than start-up records.
	maxEmptyBytes = 2 << 20
	// emptyAge is how long an empty chat must have been left alone.
	emptyAge = 10 * time.Minute
)

// bookkeeping are the record types Claude Code writes without anyone having
// said anything. A type not listed here counts as content.
var bookkeeping = wordSet("session-owner custom-title agent-name mode permission-mode api-request-route atis-latch " +
	"cost-state system attachment file-history-snapshot data-flow-records derived-from last-prompt tools-used user")

// localCommandPrefixes start the records of commands that run inside Claude
// Code (/clear, /model) and never reach Claude.
var localCommandPrefixes = []string{"<command-name>", "<local-command-"}

// isEmptyChat reports whether the transcript at path provably holds no
// conversation: every record is readable, of a known bookkeeping type, and
// none is a message to or from Claude. Any doubt makes it false.
func isEmptyChat(path string) bool {
	info, err := os.Stat(path)
	if err != nil || info.Size() > maxEmptyBytes {
		return false
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	for _, line := range bytes.Split(data, []byte("\n")) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var r record
		if json.Unmarshal(line, &r) != nil || !isBookkeeping(r, line) {
			return false
		}
	}
	return len(data) > 0
}

func isBookkeeping(r record, line []byte) bool {
	if !bookkeeping[r.Type] || r.ForkedFrom != nil {
		return false
	}
	switch r.Type {
	case "last-prompt":
		return r.LastPrompt == ""
	case "attachment": // a prompt typed while Claude was busy
		return !bytes.Contains(line, []byte(`"queued_command"`))
	case "user":
		return isLocalCommand(r)
	}
	return true
}

func isLocalCommand(r record) bool {
	if r.Origin != nil && r.Origin.Kind == humanOrigin {
		return false
	}
	if r.IsMeta {
		return true
	}
	text := strings.TrimSpace(r.text())
	for _, p := range localCommandPrefixes {
		if strings.HasPrefix(text, p) {
			return true
		}
	}
	return false
}

// unusedCopy reports whether the copy at path holds nothing beyond what was
// copied into it; last is the last copied message.
func unusedCopy(path string) (last string, unused bool, err error) {
	markers := [][]byte{[]byte(`"forkedFrom"`), []byte(`"type":"user"`), []byte(`"type":"assistant"`)}
	unused = true
	err = eachRecord(path, markers, func(r record) bool {
		switch {
		case r.ForkedFrom != nil:
			last = r.ForkedFrom.MessageUUID
		case r.Type == "assistant", r.Type == "user" && !isLocalCommand(r):
			unused = false
		}
		return unused
	})
	return last, unused && last != "", err
}
