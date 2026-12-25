package chats

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)

// chat builds transcript records for tests.
type chat struct {
	id, owner, forkedFrom string
	created               time.Time
	lines                 []map[string]any
}

// newChat starts a transcript; forkedFrom is "parent" or "parent@uuid" (the
// copy holds parent up to message uuid; default "<parent>-0").
func newChat(id, owner, forkedFrom string, created time.Time) *chat {
	c := &chat{id: id, owner: owner, forkedFrom: forkedFrom, created: created}
	c.add(map[string]any{"type": "session-owner", "accountUuid": owner, "sessionId": id})
	first := map[string]any{"type": "system", "timestamp": created.Format(time.RFC3339Nano), "uuid": id + "-0"}
	if forkedFrom != "" {
		parent, point, ok := strings.Cut(forkedFrom, "@")
		if !ok {
			point = parent + "-0"
		}
		c.forkedFrom = parent
		first["forkedFrom"] = map[string]any{"sessionId": parent, "messageUuid": point}
	}
	return c.add(first)
}

func (c *chat) add(rec map[string]any) *chat { c.lines = append(c.lines, rec); return c }

func (c *chat) human(at time.Time, text string) *chat {
	return c.add(map[string]any{"type": "user", "timestamp": at.Format(time.RFC3339Nano), "uuid": c.id + "-" + text,
		"origin": map[string]any{"kind": "human"}, "message": map[string]any{"content": text}})
}

func (c *chat) notification(at time.Time) *chat {
	return c.add(map[string]any{"type": "user", "timestamp": at.Format(time.RFC3339Nano),
		"origin": map[string]any{"kind": "task-notification"}, "message": map[string]any{"content": "<task-notification>"}})
}

// reply adds an answer from Claude.
func (c *chat) reply(text string) *chat {
	return c.add(map[string]any{"type": "assistant", "uuid": c.id + "-re-" + text,
		"message": map[string]any{"content": []any{map[string]any{"type": "text", "text": text}}}})
}

// copied adds message uuid of parent as Claude Code writes it into a copy.
func (c *chat) copied(parent, uuid string) *chat {
	return c.add(map[string]any{"type": "user", "uuid": uuid,
		"forkedFrom": map[string]any{"sessionId": parent, "messageUuid": uuid}})
}

func (c *chat) customTitle(t string) *chat {
	return c.add(map[string]any{"type": "custom-title", "customTitle": t, "sessionId": c.id})
}

func (c *chat) aiTitle(t string) *chat {
	return c.add(map[string]any{"type": "ai-title", "aiTitle": t, "sessionId": c.id})
}

func (c *chat) write(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	for _, l := range c.lines {
		j, err := json.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(j)
		b.WriteByte('\n')
	}
	path := filepath.Join(dir, c.id+jsonlExt)
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func dirs(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "projects", "-work")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir, filepath.Join(root, "archive", "-work")
}

// realChain mirrors a chain seen in real history: the first chat, then three
// copies made by account switches, each titled after its first prompt.
func realChain(t *testing.T, dir string) {
	t.Helper()
	newChat("root", "acctA", "", t0).human(t0, "compare strategies").aiTitle("Clay beds vs raised strategies").write(t, dir)
	// each copy holds its parent up to the parent's last message
	newChat("c1", "acctB", "root@root-compare strategies", t0.Add(time.Hour)).customTitle("Branched session (Branch 4)").write(t, dir)
	newChat("c2", "acctC", "c1@c1-0", t0.Add(2*time.Hour)).human(t0.Add(2*time.Hour), "[ccm] Your previous turn was cut off").
		customTitle("[ccm] Your previous turn was cut off (Branch)").write(t, dir)
	newChat("c3", "acctD", "c2@c2-[ccm] Your previous turn was cut off", t0.Add(3*time.Hour)).human(t0.Add(3*time.Hour), "rerun S1").
		customTitle("rerun S1 (Branch)").write(t, dir)
}

func TestPlanDir_HidesReplacedOriginalsAndRestoresTitle(t *testing.T) {
	dir, archive := dirs(t)
	realChain(t, dir)

	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	gotHide := map[string]string{}
	for _, h := range plan.Hide {
		gotHide[h.ID] = h.By
	}
	want := map[string]string{"root": "c1", "c1": "c2", "c2": "c3"}
	if len(gotHide) != len(want) {
		t.Fatalf("hide = %v, want %v", gotHide, want)
	}
	for id, by := range want {
		if gotHide[id] != by {
			t.Errorf("hide[%s] = %q, want %q", id, gotHide[id], by)
		}
	}
	if len(plan.Retitle) != 1 || plan.Retitle[0].ID != "c3" || plan.Retitle[0].To != "Clay beds vs raised strategies" {
		t.Fatalf("retitle = %+v", plan.Retitle)
	}
}

func TestApply_MovesOriginalsAndAppendsTitle(t *testing.T) {
	dir, archive := dirs(t)
	realChain(t, dir)
	if err := os.MkdirAll(filepath.Join(dir, "root", "subagents"), 0o700); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	res := plan.Apply()

	if len(res.Errs) > 0 || res.Hidden != 3 || res.Retitled != 1 {
		t.Fatalf("result = %+v", res)
	}
	for _, id := range []string{"root", "c1", "c2"} {
		if _, err := os.Stat(filepath.Join(archive, id+jsonlExt)); err != nil {
			t.Errorf("%s not archived: %v", id, err)
		}
	}
	// copies still point at files saved beside the original
	if _, err := os.Stat(filepath.Join(dir, "root", "subagents")); err != nil {
		t.Errorf("side folder moved away: %v", err)
	}
	b, err := ReadBody(filepath.Join(dir, "c3"+jsonlExt))
	if err != nil || b.CustomTitle != "Clay beds vs raised strategies" {
		t.Fatalf("c3 title = %q, %v", b.CustomTitle, err)
	}
	again, err := PlanDir(dir, archive, nil)
	if err != nil || !again.Empty() {
		t.Fatalf("second plan not empty: %+v, %v", again, err)
	}
}

func TestPlanDir_KeepsOriginalWrittenInAfterCopy(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "acctA", "", t0).human(t0, "start").human(t0.Add(2*time.Hour), "kept going here").write(t, dir)
	newChat("copy", "acctB", "orig@orig-start", t0.Add(time.Hour)).human(t0.Add(time.Hour), "went on here too").
		customTitle("start (Branch)").write(t, dir)

	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Hide) != 0 {
		t.Fatalf("hid a real branch: %+v", plan.Hide)
	}
}

func TestPlanDir_IgnoresBackgroundReportsAfterCopy(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "acctA", "", t0).human(t0, "start").notification(t0.Add(2*time.Hour)).write(t, dir)
	newChat("copy", "acctB", "orig@orig-start", t0.Add(time.Hour)).write(t, dir)

	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Hide) != 1 || plan.Hide[0].ID != "orig" {
		t.Fatalf("hide = %+v", plan.Hide)
	}
}

func TestPlanDir_HidesOriginalWhenCopyHoldsTheTriggeringPrompt(t *testing.T) {
	dir, archive := dirs(t)
	orig := newChat("orig", "acctA", "", t0).human(t0, "start").human(t0.Add(time.Hour), "continue")
	orig.write(t, dir)
	cp := newChat("copy", "acctB", "orig@orig-start", t0.Add(time.Hour))
	cp.add(map[string]any{"type": "user", "uuid": "orig-continue", "origin": map[string]any{"kind": "human"}})
	cp.write(t, dir)

	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Hide) != 1 || plan.Hide[0].ID != "orig" {
		t.Fatalf("hide = %+v", plan.Hide)
	}
}

func TestPlanDir_KeepsOriginalWhenForkPointMissing(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "acctA", "", t0).human(t0, "start").write(t, dir)
	newChat("copy", "acctB", "orig@unknown", t0.Add(time.Hour)).write(t, dir)

	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Hide) != 0 {
		t.Fatalf("hid without proof: %+v", plan.Hide)
	}
}

func TestPlanDir_LeavesLiveChatsAlone(t *testing.T) {
	dir, archive := dirs(t)
	realChain(t, dir)

	plan, err := PlanDir(dir, archive, map[string]bool{"c2": true, "c3": true})
	if err != nil {
		t.Fatal(err)
	}

	for _, h := range plan.Hide {
		if h.ID == "c2" {
			t.Errorf("hid live chat c2")
		}
	}
	for _, r := range plan.Retitle {
		if r.ID == "c2" || r.ID == "c3" {
			t.Errorf("retitled a live chat that is being written: %+v", r)
		}
	}
}

func TestPlanDir_KeepsTitleSomeoneSet(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "acctA", "", t0).aiTitle("Old topic").write(t, dir)
	newChat("copy", "acctB", "orig", t0.Add(time.Hour)).customTitle("x (Branch)").customTitle("My rename").write(t, dir)

	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Retitle) != 0 {
		t.Fatalf("overrode a rename: %+v", plan.Retitle)
	}
}

func TestPlanDir_UsesArchivedAncestorsForTitle(t *testing.T) {
	dir, archive := dirs(t)
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}
	newChat("orig", "acctA", "", t0).aiTitle("Original topic").write(t, archive)
	newChat("copy", "acctB", "orig", t0.Add(time.Hour)).customTitle("go on (Branch)").write(t, dir)

	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Retitle) != 1 || plan.Retitle[0].To != "Original topic" {
		t.Fatalf("retitle = %+v", plan.Retitle)
	}
}

func TestRestore_MovesArchivedChatsBack(t *testing.T) {
	dir, archive := dirs(t)
	realChain(t, dir)
	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}
	plan.Apply()

	n, errs := Restore(dir, archive)

	if len(errs) > 0 || n != 3 {
		t.Fatalf("restore = %d, %v", n, errs)
	}
	for _, id := range []string{"root", "c1", "c2"} {
		if _, err := os.Stat(filepath.Join(dir, id+jsonlExt)); err != nil {
			t.Errorf("%s not restored", id)
		}
	}
}

func TestAppendTitle_AddsMissingNewline(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"system"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := appendTitle(path, Retitle{ID: "x", To: "T"}); err != nil {
		t.Fatal(err)
	}

	b, _ := os.ReadFile(path)
	if got := strings.Count(string(b), "\n"); got != 3 {
		t.Fatalf("content = %q", b)
	}
}

func TestIsMadeTitle(t *testing.T) {
	cases := map[string]bool{
		"":                                              true,
		"merge all now (Branch)":                        true,
		"Branched session (Branch 4)":                   true,
		"[ccm] Your previous turn":                      true,
		"Clay beds vs raised":                           false,
		"Continue where you left off.":                  true,
		"Continue where you left off":                   true,
		"Continue where you left off. (Branch)":         true,
		"Continue where you left off. (Branch 3)":       true,
		"continue where you left off…":                  true,
		"Continue previous session":                     true,
		"Resuming previous task":                        true,
		"Continue where you left off on the tax report": false,
		"Branch cleanup plan":                           false,
	}
	for in, want := range cases {
		if got := IsMadeTitle(in); got != want {
			t.Errorf("IsMadeTitle(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestReadHead_SkipsOverlongLines(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "x.jsonl")
	long := `{"type":"x","pad":"` + strings.Repeat("a", maxLineBytes+10) + `"}`
	body := `{"type":"session-owner","accountUuid":"A"}` + "\n" + long + "\n" +
		`{"type":"system","forkedFrom":{"sessionId":"P"}}` + "\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	h, err := ReadHead("x", path)

	if err != nil || h.Owner != "A" || h.ForkedFrom != "P" {
		t.Fatalf("head = %+v, %v", h, err)
	}
}
