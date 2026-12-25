package chats

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// glanceBytes is how much of each end of a transcript glance reads. Claude
// Code repeats the titles near the end, where its chat list looks for them.
const glanceBytes = 256 << 10

// sdkMark is in the records of chats made by a program (claude -p, an SDK),
// which Claude Code leaves out of its chat list.
var sdkMark = []byte(`"entrypoint":"sdk`)

// TitleFor is the name conversation id should carry, following the copies it
// was made from through dir and archive: the title it was given, else one
// made from its first real prompt. It is "" when nothing usable is known.
func TitleFor(dir, archive, id string) (string, error) {
	if id == "" || id != filepath.Base(id) {
		return "", fmt.Errorf("not a conversation id: %q", id)
	}
	k := &planner{dir: dir, archive: archive, all: map[string]Head{}, bodies: map[string]Body{}}
	for cur := id; cur != "" && len(k.all) < maxChainDepth; {
		if _, seen := k.all[cur]; seen {
			break
		}
		h, err := findHead(cur, dir, archive)
		if err != nil && cur == id {
			return "", err
		}
		if err != nil {
			break // an ancestor cleaned up long ago: use what is left
		}
		k.all[cur] = h
		cur = h.ForkedFrom
	}
	return k.title(id), nil
}

// findHead reads the head of id from the first of dirs that has it.
func findHead(id string, dirs ...string) (Head, error) {
	var first error
	for _, d := range dirs {
		h, err := ReadHead(id, filepath.Join(d, filepath.Base(id)+jsonlExt))
		if err == nil {
			return h, nil
		}
		if first == nil {
			first = err
		}
	}
	return Head{}, first
}

// title is the name conversation id should carry ("" when unknown).
func (k *planner) title(id string) string {
	ids := k.chain(id)
	bodies := make([]Body, 0, len(ids))
	for _, c := range ids {
		b, _ := k.body(c) // chain holds only readable ones
		bodies = append(bodies, b)
	}
	if t := originalTitle(bodies); t != "" {
		return t
	}
	return k.madeUpTitle(ids, bodies)
}

// madeUpTitle names a conversation nobody titled: after its first real
// prompt (the oldest chat of the chain knows it best), after what is left of
// a copy's title, or after its folder and date.
func (k *planner) madeUpTitle(ids []string, bodies []Body) string {
	folder := ""
	for i := len(ids) - 1; i >= 0; i-- {
		o, err := readOpening(k.all[ids[i]].Path)
		if err != nil {
			continue
		}
		if o.Title != "" {
			return o.Title
		}
		if folder == "" && o.Cwd != "" {
			folder = fmt.Sprintf("%s chat, %s", filepath.Base(o.Cwd), o.At.Local().Format(chatDateLayout))
		}
	}
	for i := len(bodies) - 1; i >= 0; i-- {
		if t := promptTitle(bodies[i].CustomTitle); t != "" {
			return t
		}
	}
	return folder
}

// glance reads the titles near both ends of path, which is what Claude
// Code's chat list shows; sdk is true for chats that list leaves out.
func glance(path string) (b Body, sdk bool, err error) {
	head, tail, err := ends(path)
	if err != nil {
		return Body{}, false, err
	}
	return newer(titlesIn(head), titlesIn(tail)), bytes.Contains(head, sdkMark), nil
}

// ends reads the first and the last glanceBytes of path; tail is what head
// does not cover.
func ends(path string) (head, tail []byte, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	size := info.Size()
	if head, err = readAt(f, 0, min(size, glanceBytes)); err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	if size <= glanceBytes {
		return head, nil, nil
	}
	if tail, err = readAt(f, max(glanceBytes, size-glanceBytes), glanceBytes); err != nil {
		return nil, nil, fmt.Errorf("read %s: %w", path, err)
	}
	return head, tail, nil
}

func readAt(f *os.File, off, n int64) ([]byte, error) {
	buf := make([]byte, n)
	got, err := f.ReadAt(buf, off)
	if err != nil && err != io.EOF {
		return nil, err
	}
	return buf[:got], nil
}

// titlesIn reads the titles in a piece of a transcript; lines cut off at its
// ends do not parse and are passed over.
func titlesIn(data []byte) Body {
	var b Body
	for _, line := range bytes.Split(data, []byte("\n")) {
		var r record
		if hasAny(line, bodyMarkers) && json.Unmarshal(line, &r) == nil {
			b = b.with(r)
		}
	}
	return b
}

// newer is a with the titles b has.
func newer(a, b Body) Body {
	if b.CustomTitle != "" {
		a.CustomTitle = b.CustomTitle
	}
	if b.AITitle != "" {
		a.AITitle = b.AITitle
	}
	return a
}

// with is b after record r.
func (b Body) with(r record) Body {
	switch r.Type {
	case "custom-title":
		b.CustomTitle = strings.TrimSpace(r.CustomTitle)
	case "ai-title":
		b.AITitle = strings.TrimSpace(r.AITitle)
	}
	return b
}
