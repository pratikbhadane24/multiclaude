// Package chats keeps conversation history tidy when Claude Code copies a
// conversation to another account.
//
// Claude Code (2.1.345+) ties every conversation to the account that started
// it (a "session-owner" record). Resumed on another account, the
// conversation is copied into a new session (its first records carry
// "forkedFrom") and the copy is titled "<first prompt> (Branch)". With
// several accounts sharing one history this leaves a trail of near-identical
// chats whose titles no longer say what they were about. This package hides
// the replaced originals (moving them to an archive, never deleting) and
// gives each copy back the conversation's original title, so Claude Code's own
// chat list shows each conversation once, under a name that says what it is.
package chats

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"time"
)

const (
	// headLines is how many records ReadHead looks at: the owner and
	// forkedFrom records are written first.
	headLines = 12
	// maxLineBytes bounds one transcript record; longer records are skipped.
	maxLineBytes = 16 << 20
	scanBufBytes = 64 * 1024
	jsonlExt     = ".jsonl"
	// humanOrigin marks the messages a person sent.
	humanOrigin = "human"
)

// Head is what the first records of a transcript say.
type Head struct {
	ID, Path string
	// Owner is the accountUuid of the account the conversation belongs to.
	Owner string
	// ForkedFrom is the session this one was copied from ("" when none) and
	// ForkPoint the first message copied from it.
	ForkedFrom, ForkPoint string
	// ModTime is when the transcript was last written.
	ModTime time.Time
}

// Body is what the whole transcript says about titles.
type Body struct {
	// CustomTitle and AITitle are the last of each kind of title record.
	CustomTitle, AITitle string
}

type record struct {
	Type        string `json:"type"`
	AccountUUID string `json:"accountUuid"`
	ForkedFrom  *struct {
		SessionID   string `json:"sessionId"`
		MessageUUID string `json:"messageUuid"`
	} `json:"forkedFrom"`
	UUID       string `json:"uuid"`
	ParentUUID string `json:"parentUuid"`
	// LogicalParentUUID links the first message after a compaction to the
	// one before it.
	LogicalParentUUID string    `json:"logicalParentUuid"`
	Timestamp         time.Time `json:"timestamp"`
	Cwd               string    `json:"cwd"`
	IsMeta            bool      `json:"isMeta"`
	IsSidechain       bool      `json:"isSidechain"`
	// IsCompactSummary marks the summary written in a person's place when a
	// long conversation is compacted.
	IsCompactSummary bool   `json:"isCompactSummary"`
	CustomTitle      string `json:"customTitle"`
	AITitle          string `json:"aiTitle"`
	LastPrompt       string `json:"lastPrompt"`
	Message          *struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
	Origin *struct {
		Kind string `json:"kind"`
	} `json:"origin"`
	IsAPIError bool `json:"isApiErrorMessage"`
	Attachment *struct {
		Type        string `json:"type"`
		CommandMode string `json:"commandMode"`
	} `json:"attachment"`
}

// eachRecord calls fn with every record of path that parses, stopping when
// fn returns false. With markers set, only records containing one of them
// are parsed. Records longer than maxLineBytes are skipped.
func eachRecord(path string, markers [][]byte, fn func(r record) bool) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	rd := bufio.NewReaderSize(f, scanBufBytes)
	for {
		line, err := readLine(rd)
		if len(line) > 0 && hasAny(line, markers) {
			var r record
			if json.Unmarshal(line, &r) == nil && !fn(r) {
				return nil
			}
		}
		if err != nil {
			return nil // EOF or a truncated tail: what was read stands
		}
	}
}

// hasAny reports whether line contains one of markers (true when none given).
func hasAny(line []byte, markers [][]byte) bool {
	if len(markers) == 0 {
		return true
	}
	for _, m := range markers {
		if bytes.Contains(line, m) {
			return true
		}
	}
	return false
}

// readLine returns the next line without its newline; an over-long line is
// consumed and returned empty.
func readLine(rd *bufio.Reader) ([]byte, error) {
	var buf []byte
	tooLong := false
	for {
		part, err := rd.ReadSlice('\n')
		if !tooLong {
			if len(buf)+len(part) > maxLineBytes {
				tooLong, buf = true, nil
			} else {
				buf = append(buf, part...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		if tooLong {
			return nil, err
		}
		return bytes.TrimRight(buf, "\r\n"), err
	}
}

// ReadHead reads the owner and copy source of path.
func ReadHead(id, path string) (Head, error) {
	h := Head{ID: id, Path: path}
	info, err := os.Stat(path)
	if err != nil {
		return Head{}, fmt.Errorf("read %s: %w", path, err)
	}
	h.ModTime = info.ModTime()
	n := 0
	err = eachRecord(path, nil, func(r record) bool {
		if r.Type == "session-owner" && h.Owner == "" {
			h.Owner = r.AccountUUID
		}
		if r.ForkedFrom != nil && h.ForkedFrom == "" {
			h.ForkedFrom, h.ForkPoint = r.ForkedFrom.SessionID, r.ForkedFrom.MessageUUID
		}
		n++
		return n < headLines
	})
	if err != nil {
		return Head{}, fmt.Errorf("read %s: %w", path, err)
	}
	return h, nil
}

// Markers that make a record worth parsing in ReadBody.
var bodyMarkers = [][]byte{[]byte(`"custom-title"`), []byte(`"ai-title"`)}

// ReadBody reads the titles of path.
func ReadBody(path string) (Body, error) {
	var b Body
	err := eachRecord(path, bodyMarkers, func(r record) bool {
		b = b.with(r)
		return true
	})
	if err != nil {
		return Body{}, fmt.Errorf("read %s: %w", path, err)
	}
	return b, nil
}

// HoldsAll reports whether path has a record for every uuid in uuids.
func HoldsAll(path string, uuids []string) (bool, error) {
	missing, err := notIn(path, uuids)
	return err == nil && len(missing) == 0, err
}

var uuidMarkers = [][]byte{[]byte(`"uuid"`)}

// notIn lists the uuids path has no record for.
func notIn(path string, uuids []string) ([]string, error) {
	if len(uuids) == 0 {
		return nil, nil
	}
	want := make(map[string]bool, len(uuids))
	for _, u := range uuids {
		want[u] = true
	}
	err := eachRecord(path, uuidMarkers, func(r record) bool {
		delete(want, r.UUID)
		return len(want) > 0
	})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return sortedKeys(want), nil
}
