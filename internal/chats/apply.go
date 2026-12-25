package chats

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const dirPerm = 0o700

// Apply carries out the plan: archived chats move to the archive (only their
// transcripts: copies refer to the files saved in the folder beside one) and
// titles are appended. Items that fail are reported in Result.Errs; the rest
// still go ahead.
func (p Plan) Apply() Result {
	var r Result
	hide := p.Hide
	if len(hide) > 0 {
		if err := os.MkdirAll(p.Archive, dirPerm); err != nil {
			r.Errs = append(r.Errs, fmt.Errorf("create %s: %w", p.Archive, err))
			hide = nil
		}
	}
	for _, h := range hide {
		if err := move(p.Dir, p.Archive, h.ID+jsonlExt); err != nil {
			r.Errs = append(r.Errs, err)
			continue
		}
		r.Hidden++
	}
	for _, id := range p.Return {
		if err := move(p.Archive, p.Dir, id); err != nil {
			r.Errs = append(r.Errs, err)
		}
	}
	for _, t := range p.Retitle {
		done, err := appendTitle(filepath.Join(p.Dir, t.ID+jsonlExt), t)
		if err != nil {
			r.Errs = append(r.Errs, err)
		}
		if done {
			r.Retitled++
		}
	}
	return r
}

// Restore moves every archived conversation of a project back into dir and
// returns how many it moved. One already back in dir is left in the archive.
func Restore(dir, archive string) (int, []error) {
	heads, err := readHeads(archive)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, []error{err}
	}
	var errs []error
	for _, id := range foldersToReturn(heads, dir, archive) {
		if err := move(archive, dir, id); err != nil {
			errs = append(errs, err)
		}
	}
	n := 0
	for _, id := range sortedKeys(heads) {
		if err := move(archive, dir, id+jsonlExt); err != nil {
			errs = append(errs, err)
			continue
		}
		n++
	}
	return n, errs
}

// foldersToReturn lists the archived conversations whose folder of saved
// files is in archive and not in dir.
func foldersToReturn(archived map[string]Head, dir, archive string) []string {
	var out []string
	for _, id := range sortedKeys(archived) {
		if info, err := os.Lstat(filepath.Join(archive, id)); err != nil || !info.IsDir() {
			continue
		}
		if _, err := os.Lstat(filepath.Join(dir, id)); errors.Is(err, os.ErrNotExist) {
			out = append(out, id)
		}
	}
	return out
}

// move moves name from one directory to another, never replacing anything.
func move(from, to, name string) error {
	src, dst := filepath.Join(from, name), filepath.Join(to, name)
	if _, err := os.Lstat(dst); err == nil {
		return fmt.Errorf("move %s: %s already exists", src, dst)
	}
	if err := os.Rename(src, dst); err != nil {
		return fmt.Errorf("move %s: %w", src, err)
	}
	return nil
}

// appendTitle appends t's title to the transcript at path: for the chat list
// and window (custom-title) and for the prompt box (agent-name). A closed
// chat keeps its date, which the chat list sorts by. An open one is left
// alone (done is false) when claude is halfway through writing a record.
func appendTitle(path string, t Retitle) (done bool, err error) {
	rec, err := titleRecords(t.ID, t.To)
	if err != nil {
		return false, fmt.Errorf("retitle %s: %w", path, err)
	}
	info, err := os.Stat(path)
	if err != nil {
		return false, fmt.Errorf("retitle %s: %w", path, err)
	}
	prefix, err := newlinePrefix(path)
	if err != nil {
		return false, fmt.Errorf("retitle %s: %w", path, err)
	}
	if t.Live && len(prefix) > 0 {
		return false, nil
	}
	if err := appendTo(path, append(prefix, rec...)); err != nil {
		return false, fmt.Errorf("retitle %s: %w", path, err)
	}
	if t.Live {
		return true, nil
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		return true, fmt.Errorf("keep the date of %s: %w", path, err)
	}
	return true, nil
}

// titleRecords are the records Claude Code writes for a renamed chat.
func titleRecords(id, title string) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf) // one record per line
	enc.SetEscapeHTML(false)
	for _, r := range []any{
		struct {
			Type        string `json:"type"`
			CustomTitle string `json:"customTitle"`
			SessionID   string `json:"sessionId"`
		}{"custom-title", title, id},
		struct {
			Type      string `json:"type"`
			AgentName string `json:"agentName"`
			SessionID string `json:"sessionId"`
		}{"agent-name", title, id},
	} {
		if err := enc.Encode(r); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// appendTo appends data to path in one write.
func appendTo(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		return errors.Join(err, f.Close())
	}
	return f.Close()
}

// newlinePrefix is "\n" when path is non-empty and does not end in one.
func newlinePrefix(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || info.Size() == 0 {
		return nil, err
	}
	last := make([]byte, 1)
	if _, err := f.ReadAt(last, info.Size()-1); err != nil {
		return nil, err
	}
	if last[0] == '\n' {
		return nil, nil
	}
	return []byte{'\n'}, nil
}
