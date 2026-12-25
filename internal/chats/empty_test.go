package chats

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const clearCommand = "<command-name>/clear</command-name>\n<command-message>clear</command-message>"

// command adds a local slash command as Claude Code records it.
func (c *chat) command(text string) *chat {
	return c.add(map[string]any{"type": "user", "uuid": c.id + "-cmd", "message": map[string]any{"content": text}})
}

func TestPlanDir_ArchivesOnlyProvablyEmptyChats(t *testing.T) {
	dir, archive := dirs(t)
	old := []string{"titleonly", "cleared", "typed", "answered", "skill", "unknown", "open", "tools"}
	c := &chat{id: "titleonly"}
	c.customTitle("ghost").write(t, dir)
	newChat("cleared", "A", "", t0).command(clearCommand).customTitle("continue (Branch)").write(t, dir)
	newChat("tools", "A", "", t0).command(clearCommand).add(map[string]any{"type": "tools-used", "tools": []string{"Bash"}}).write(t, dir)
	newChat("typed", "A", "", t0).human(t0, "hello garden").write(t, dir)
	newChat("answered", "A", "", t0).command(clearCommand).reply("r").write(t, dir)
	newChat("skill", "A", "", t0).command("<command-message>rex</command-message>\n<command-name>/rex</command-name>").write(t, dir)
	newChat("unknown", "A", "", t0).add(map[string]any{"type": "brand-new-record"}).write(t, dir)
	newChat("open", "A", "", t0).command(clearCommand).write(t, dir)
	for _, id := range old {
		age(t, dir, id, 2*time.Hour)
	}
	newChat("starting", "A", "", t0).write(t, dir)

	plan, err := PlanDir(dir, archive, map[string]bool{"open": true})
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]bool{}
	for _, h := range plan.Hide {
		got[h.ID] = h.By == ""
	}
	if len(got) != 3 || !got["tools"] || !got["titleonly"] || !got["cleared"] {
		t.Fatalf("hide = %+v", plan.Hide)
	}
}

func TestPlanDir_TreatsABrokenTranscriptAsNotEmpty(t *testing.T) {
	dir, archive := dirs(t)
	path := newChat("cut", "A", "", t0).command(clearCommand).write(t, dir)
	b, _ := os.ReadFile(path)
	if err := os.WriteFile(path, append(b, []byte(`{"type":"us`)...), 0o600); err != nil {
		t.Fatal(err)
	}
	age(t, dir, "cut", 2*time.Hour)

	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Hide) != 0 {
		t.Fatalf("hide = %+v", plan.Hide)
	}
}

func TestPlanDir_HidesAnUnusedSiblingCopy(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "A", "", t0).human(t0, "start").write(t, archive2(t, archive))
	newChat("used", "B", "orig@orig-start", t0).copied("orig", "orig-start").human(t0, "go deeper").reply("r").write(t, dir)
	newChat("unused", "C", "orig@orig-start", t0).copied("orig", "orig-start").write(t, dir)

	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	if len(plan.Hide) != 1 || plan.Hide[0] != (Hide{ID: "unused", By: "used"}) {
		t.Fatalf("hide = %+v", plan.Hide)
	}
}

func TestPlanDir_KeepsOneOfTwoUnusedCopiesAndEveryUsedOne(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "A", "", t0).human(t0, "start").write(t, archive2(t, archive))
	for _, id := range []string{"u1", "u2"} {
		newChat(id, "C", "orig@orig-start", t0).copied("orig", "orig-start").write(t, dir)
	}
	plan, err := PlanDir(dir, archive, nil)
	if err != nil || len(plan.Hide) != 1 {
		t.Fatalf("unused: hide = %+v, %v", plan.Hide, err)
	}

	dir2, _ := dirs(t)
	for _, id := range []string{"b1", "b2"} {
		newChat(id, "C", "orig@orig-start", t0).copied("orig", "orig-start").human(t0, "own "+id).write(t, dir2)
	}
	plan, err = PlanDir(dir2, archive, nil)
	if err != nil || len(plan.Hide) != 0 {
		t.Fatalf("branches: hide = %+v, %v", plan.Hide, err)
	}
}

func TestPlanDir_IgnoresCcmPromptsWhenLookingForLostMessages(t *testing.T) {
	for _, prompt := range []string{resumePrompt, "[ccm] Your previous turn was cut off"} {
		dir, archive := dirs(t)
		newChat("orig", "A", "", t0).human(t0, "start").human(t0, prompt).write(t, dir)
		newChat("copy", "B", "orig@orig-start", t0).write(t, dir)

		plan, err := PlanDir(dir, archive, nil)
		if err != nil {
			t.Fatal(err)
		}

		if len(plan.Hide) != 1 || plan.Hide[0].ID != "orig" {
			t.Errorf("%q: hide = %+v", prompt, plan.Hide)
		}
	}
}

func TestPlanDir_WaitsForALiveCopyToSettleBeforeArchivingItsOriginal(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "A", "", t0).human(t0, "start").write(t, dir)
	newChat("copy", "B", "orig@orig-start", t0).write(t, dir)
	live := map[string]bool{"copy": true}

	plan, err := PlanDir(dir, archive, live)
	if err != nil || len(plan.Hide) != 0 {
		t.Fatalf("copy still being written: hide = %+v, %v", plan.Hide, err)
	}

	age(t, dir, "copy", time.Minute)
	plan, err = PlanDir(dir, archive, live)
	if err != nil || len(plan.Hide) != 1 {
		t.Fatalf("settled: hide = %+v, %v", plan.Hide, err)
	}
}

func TestApply_BringsBackSideFoldersArchivedBefore(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "A", "", t0).human(t0, "start").write(t, archive2(t, archive))
	saved := filepath.Join("orig", "tool-results", "x.txt")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(archive, saved)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(archive, saved), []byte("out"), 0o600); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	if res := plan.Apply(); len(res.Errs) > 0 {
		t.Fatalf("result = %+v", res)
	}

	if _, err := os.Stat(filepath.Join(dir, saved)); err != nil {
		t.Fatalf("saved output still archived: %v", err)
	}
	if n, errs := Restore(dir, archive); n != 1 || len(errs) > 0 {
		t.Fatalf("restore = %d, %v", n, errs)
	}
}

// archive2 creates the archive directory and returns it.
func archive2(t *testing.T, archive string) string {
	t.Helper()
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}
	return archive
}
