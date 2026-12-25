package chats

import (
	"fmt"
	"slices"
)

// threadMarkers select the records that make up a conversation's thread.
var threadMarkers = [][]byte{[]byte(`"parentUuid"`)}

// replaced lists the originals in dir that a copy replaced: one in dir, or
// one that was itself replaced and archived, as long as its latest copy is
// in dir.
func (k *planner) replaced(hidden map[string]bool) []Hide {
	copies := map[string][]Head{}
	for _, id := range sortedKeys(k.all) {
		if h := k.all[id]; h.ForkedFrom != "" && !hidden[id] && k.settled(h) {
			copies[h.ForkedFrom] = append(copies[h.ForkedFrom], h)
		}
	}
	var out []Hide
	for _, id := range sortedKeys(copies) {
		if _, ok := k.inDir[id]; !ok || k.live[id] || hidden[id] {
			continue
		}
		if program, err := madeByProgram(k.all[id].Path); err != nil || program {
			continue
		}
		if by, ok := k.replacedBy(id, copies); ok {
			out = append(out, Hide{ID: id, By: by})
		}
	}
	return out
}

// replacedBy names the chat in dir to open instead of id. (The prompt that
// made Claude Code copy the conversation is written to both.)
func (k *planner) replacedBy(id string, copies map[string][]Head) (string, bool) {
	for _, c := range copies[id] {
		by, ok := k.listed(c.ID, copies, 0)
		if !ok || c.ForkPoint == "" {
			continue
		}
		if holds, err := holdsThread(k.all[id].Path, c); err == nil && holds {
			return by, true
		}
	}
	return "", false
}

// listed is id when it is in dir, else the first of its copies' copies that is.
func (k *planner) listed(id string, copies map[string][]Head, depth int) (string, bool) {
	if _, ok := k.inDir[id]; ok {
		return id, true
	}
	if depth >= maxChainDepth {
		return "", false
	}
	for _, c := range copies[id] {
		if by, ok := k.listed(c.ID, copies, depth+1); ok {
			return by, true
		}
	}
	return "", false
}

// holdsThread reports whether cp has all the work done in the chat at
// original (see laterWork) that opening it would show. A prompt that was taken back
// (rewound and typed again) is not shown there and Claude Code does not copy
// it; it stays in the archived original.
func holdsThread(original string, cp Head) (bool, error) {
	later, found, err := laterWork(original, cp.ForkPoint)
	if err != nil || !found {
		return false, err
	}
	missing, err := notIn(cp.Path, later)
	if err != nil || len(missing) == 0 {
		return err == nil, err
	}
	shown, whole, err := thread(original, cp.ForkPoint)
	if err != nil || !whole {
		return false, err
	}
	return !slices.ContainsFunc(missing, func(u string) bool { return shown[u] }), nil
}

// thread is the uuids of the messages opening path shows, from the last one
// back to message since; whole is false when the way back is broken.
func thread(path, since string) (shown map[string]bool, whole bool, err error) {
	parents := map[string]string{}
	last := ""
	err = eachRecord(path, threadMarkers, func(r record) bool {
		if r.UUID == "" || r.IsSidechain {
			return true
		}
		parents[r.UUID] = r.ParentUUID
		if r.ParentUUID == "" {
			parents[r.UUID] = r.LogicalParentUUID // the start of a compacted part
		}
		last = r.UUID
		return true
	})
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	shown = map[string]bool{}
	for u := last; u != "" && !shown[u]; u = parents[u] {
		shown[u] = true
	}
	return shown, shown[since], nil
}
