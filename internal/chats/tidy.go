package chats

import (
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	maxChainDepth = 64
	// liveQuiet is how long the transcript of an open chat must have been
	// untouched before anything is added to it.
	liveQuiet = 3 * time.Second
)

// Hide is a conversation to archive: By holds everything said in it, or By is
// "" because nothing was.
type Hide struct{ ID, By string }

// Retitle gives conversation ID the title To in place of From. Live is true
// when a running claude has it open.
type Retitle struct {
	ID, From, To string
	Live         bool
}

// Plan is what Tidy would change in one project directory.
type Plan struct {
	Dir, Archive string
	Hide         []Hide
	Retitle      []Retitle
	// Return are archived conversations whose folder of saved files goes
	// back to Dir: the copies still refer to the files by that path.
	Return []string
}

// Empty reports whether the plan changes nothing.
func (p Plan) Empty() bool { return len(p.Hide)+len(p.Retitle)+len(p.Return) == 0 }

// Result is what Apply changed; Errs holds the items it could not change.
type Result struct {
	Hidden, Retitled int
	Errs             []error
}

// planner holds the transcripts of one project directory and its archive.
type planner struct {
	dir, archive string
	live         map[string]bool
	inDir, all   map[string]Head
	bodies       map[string]Body
}

// PlanDir works out how to tidy the project directory dir, whose replaced
// conversations go to archive.
//
// An original is replaced when a copy holds all the work done in it that
// opening it would show (see laterWork); chats a program wrote in stay. A copy nobody used
// is replaced by any other chat holding what was copied. A chat without any
// message is archived too. What remains gets a title when Claude Code's chat
// list would show none, or one that copying made.
//
// Conversations in live (open in a running claude) are never archived. A live
// copy is renamed only while its transcript is quiet; claude then adopts the
// new title. A live chat without a title is left for claude to name.
func PlanDir(dir, archive string, live map[string]bool) (Plan, error) {
	k := &planner{dir: dir, archive: archive, live: live, bodies: map[string]Body{}}
	var err error
	if k.inDir, err = readHeads(dir); err != nil {
		return Plan{}, err
	}
	archived, err := readHeads(archive)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Plan{}, err
	}
	k.all = merged(archived, k.inDir)
	hide := k.empties()
	hide = append(hide, k.replaced(hiddenSet(hide))...)
	hide = append(hide, k.unused(hiddenSet(hide))...)
	return Plan{Dir: dir, Archive: archive, Hide: hide, Retitle: k.retitles(hiddenSet(hide)),
		Return: foldersToReturn(archived, dir, archive)}, nil
}

// settled reports whether h is not being written: closed, or open but quiet.
// Claude Code writes a new copy in several steps, and only after the last of
// them may anything be decided from (or added to) it.
func (k *planner) settled(h Head) bool {
	return !k.live[h.ID] || time.Since(h.ModTime) >= liveQuiet
}

// empties lists the closed chats in dir without any message.
func (k *planner) empties() []Hide {
	var out []Hide
	for _, id := range sortedKeys(k.inDir) {
		h := k.inDir[id]
		if !k.live[id] && time.Since(h.ModTime) >= emptyAge && isEmptyChat(h.Path) {
			out = append(out, Hide{ID: id})
		}
	}
	return out
}

// unused lists the copies in dir that nobody used, when another chat of the
// same conversation in dir holds all that was copied.
func (k *planner) unused(hidden map[string]bool) []Hide {
	gone := hidden
	var out []Hide
	for _, id := range sortedKeys(k.inDir) {
		h := k.inDir[id]
		if h.ForkedFrom == "" || gone[id] || k.live[id] {
			continue
		}
		rest := k.relatives(id, gone)
		if len(rest) == 0 {
			continue
		}
		last, unused, err := unusedCopy(h.Path)
		if err != nil || !unused {
			continue
		}
		for _, r := range rest {
			if ok, err := HoldsAll(r.Path, []string{last}); err == nil && ok {
				out = append(out, Hide{ID: id, By: r.ID})
				gone = hiddenSet(append(out, asHides(hidden)...))
				break
			}
		}
	}
	return out
}

// relatives are the settled chats in dir, other than id and those in gone,
// that began as the same conversation as id.
func (k *planner) relatives(id string, gone map[string]bool) []Head {
	root := k.root(id)
	var out []Head
	for _, other := range sortedKeys(k.inDir) {
		if h := k.inDir[other]; other != id && !gone[other] && k.settled(h) && k.root(other) == root {
			out = append(out, h)
		}
	}
	return out
}

// root is the conversation id was first copied from (it may no longer exist).
func (k *planner) root(id string) string {
	for range maxChainDepth {
		from := k.all[id].ForkedFrom
		if from == "" {
			break
		}
		id = from
	}
	return id
}

// retitles lists the chats in dir (not hidden, not being written) that the
// chat list shows without a title that says something.
func (k *planner) retitles(hidden map[string]bool) []Retitle {
	var out []Retitle
	for _, id := range sortedKeys(k.inDir) {
		h := k.inDir[id]
		if hidden[id] || !k.settled(h) || (k.live[id] && h.ForkedFrom == "") {
			continue
		}
		shown, sdk, err := glance(h.Path)
		if err != nil || sdk || !IsMadeTitle(shownTitle(shown)) || isEmptyChat(h.Path) {
			continue
		}
		if want := k.title(id); want != "" && want != shownTitle(shown) {
			out = append(out, Retitle{ID: id, From: shownTitle(shown), To: want, Live: k.live[id]})
		}
	}
	return out
}

// chain is id and the conversations it was copied from, as far as their
// transcripts can be read (in dir or the archive).
func (k *planner) chain(id string) []string {
	var out []string
	seen := map[string]bool{}
	for id != "" && !seen[id] && len(out) < maxChainDepth {
		seen[id] = true
		if _, ok := k.body(id); !ok {
			break
		}
		out = append(out, id)
		id = k.all[id].ForkedFrom
	}
	return out
}

// body reads (once) the body of transcript id; false when unreadable.
func (k *planner) body(id string) (Body, bool) {
	if b, ok := k.bodies[id]; ok {
		return b, true
	}
	h, ok := k.all[id]
	if !ok {
		return Body{}, false
	}
	b, err := ReadBody(h.Path)
	if err != nil {
		return Body{}, false
	}
	k.bodies[id] = b
	return b, true
}

// readHeads reads the head of every transcript (*.jsonl) in dir; unreadable
// transcripts are skipped.
func readHeads(dir string) (map[string]Head, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	out := map[string]Head{}
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasSuffix(name, jsonlExt) {
			continue
		}
		id := strings.TrimSuffix(name, jsonlExt)
		if h, err := ReadHead(id, filepath.Join(dir, name)); err == nil {
			out[id] = h
		}
	}
	return out, nil
}

// merged returns a new map with every entry of a, then of b (b wins).
func merged(a, b map[string]Head) map[string]Head {
	out := make(map[string]Head, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

func hiddenSet(hs []Hide) map[string]bool {
	out := make(map[string]bool, len(hs))
	for _, h := range hs {
		out[h.ID] = true
	}
	return out
}

func asHides(set map[string]bool) []Hide {
	out := make([]Hide, 0, len(set))
	for id := range set {
		out = append(out, Hide{ID: id})
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
