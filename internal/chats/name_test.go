package chats

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// age makes the transcript of c in dir look last written d ago.
func age(t *testing.T, dir, id string, d time.Duration) time.Time {
	t.Helper()
	at := time.Now().Add(-d).Truncate(time.Second)
	if err := os.Chtimes(filepath.Join(dir, id+jsonlExt), at, at); err != nil {
		t.Fatal(err)
	}
	return at
}

func titleFor(t *testing.T, dir, archive, id string) string {
	t.Helper()
	got, err := TitleFor(dir, archive, id)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func TestTitleFor_FollowsChainIntoArchive(t *testing.T) {
	dir, archive := dirs(t)
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}
	newChat("root", "A", "", t0).human(t0, "go").aiTitle("Garden plan").write(t, archive)
	newChat("c1", "B", "root", t0).customTitle("Branched session (Branch 2)").write(t, archive)
	newChat("c2", "C", "c1", t0).customTitle("continue (Branch 3)").write(t, dir)

	if got := titleFor(t, dir, archive, "c2"); got != "Garden plan" {
		t.Fatalf("title = %q", got)
	}
}

func TestTitleFor_FallsBackToFirstRealPrompt(t *testing.T) {
	dir, archive := dirs(t)
	newChat("root", "A", "", t0).human(t0, "continue").human(t0, "[ccm] Your previous turn was cut off").
		human(t0, "rework the payment form").human(t0, "later").write(t, dir)
	newChat("c1", "B", "root", t0).customTitle("continue (Branch)").write(t, dir)

	if got := titleFor(t, dir, archive, "c1"); got != "Rework the payment form" {
		t.Fatalf("title = %q", got)
	}
}

func TestTitleFor_NeverUsesTheResumePrompt(t *testing.T) {
	for _, c := range []struct{ custom, ai string }{
		{resumePrompt + " (Branch 3)", ""}, {resumePrompt, ""}, {"", "Continue where you left off"},
		{"[ccm] Your previous turn was cut off because the account hit its usage limit. Usage is available aga (Branch 5)", ""},
	} {
		dir, archive := dirs(t)
		newChat("root", "A", "", t0).human(t0, resumePrompt).human(t0, "rework the payment form").write(t, dir)
		cp := newChat("c1", "B", "root", t0).human(t0, resumePrompt)
		if c.custom != "" {
			cp.customTitle(c.custom)
		}
		if c.ai != "" {
			cp.aiTitle(c.ai)
		}
		cp.write(t, dir)

		if got := titleFor(t, dir, archive, "c1"); got != "Rework the payment form" {
			t.Errorf("%+v: title = %q", c, got)
		}
	}
}

func TestTitleFor_NamesAChatOfFillersAfterItsFolder(t *testing.T) {
	dir, archive := dirs(t)
	c := newChat("root", "A", "", t0)
	c.lines[1]["cwd"] = "/Users/x/Work/garden"
	c.human(t0, "continue").customTitle("continue (Branch)").write(t, dir)

	if got := titleFor(t, dir, archive, "root"); got != "garden chat, 17 Dec 2026" {
		t.Fatalf("title = %q", got)
	}
}

func TestTitleFor_SkipsCompactionSummaries(t *testing.T) {
	dir, archive := dirs(t)
	newChat("root", "A", "", t0).add(map[string]any{"type": "user", "isCompactSummary": true,
		"message": map[string]any{"content": "The summarized conversation so far"}}).
		human(t0, "check the invoices").write(t, dir)

	if got := titleFor(t, dir, archive, "root"); got != "Check the invoices" {
		t.Fatalf("title = %q", got)
	}
}

func TestTitleFor_KeepsAGoodTitle(t *testing.T) {
	dir, archive := dirs(t)
	newChat("root", "A", "", t0).human(t0, "x y z words").customTitle("My name").write(t, dir)

	if got := titleFor(t, dir, archive, "root"); got != "My name" {
		t.Fatalf("title = %q", got)
	}
}

func TestTitleFor_RejectsPathsAsIDs(t *testing.T) {
	dir, archive := dirs(t)
	if _, err := TitleFor(dir, archive, "../secret"); err == nil {
		t.Fatal("want error")
	}
}

func TestPlanDir_NamesChatsThePickerWouldShowBadly(t *testing.T) {
	dir, archive := dirs(t)
	newChat("untitled", "A", "", t0).human(t0, "continue").human(t0, "fix the tax report").reply("r").write(t, dir)
	newChat("bare", "A", "", t0).human(t0, "sort the photos").reply("r").aiTitle("continue").write(t, dir)
	newChat("good", "A", "", t0).human(t0, "hello there").reply("r").aiTitle("Greeting").write(t, dir)
	sdk := newChat("sdk", "A", "", t0).human(t0, "machine run").reply("r")
	sdk.lines[1]["entrypoint"] = "sdk-cli"
	sdk.write(t, dir)

	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	got := map[string]string{}
	for _, r := range plan.Retitle {
		got[r.ID] = r.To
	}
	if len(got) != 2 || got["untitled"] != "Fix the tax report" || got["bare"] != "Sort the photos" {
		t.Fatalf("retitle = %v", got)
	}
}

func TestPlanDir_LeavesAnUntitledLiveChatForClaudeToName(t *testing.T) {
	dir, archive := dirs(t)
	newChat("new", "A", "", t0).human(t0, "fix the tax report").reply("r").write(t, dir)
	age(t, dir, "new", time.Hour)

	plan, err := PlanDir(dir, archive, map[string]bool{"new": true})
	if err != nil {
		t.Fatal(err)
	}

	if !plan.Empty() {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestPlanDir_RenamesALiveCopyOnlyOnceItIsQuiet(t *testing.T) {
	for name, c := range map[string]struct {
		age  time.Duration
		want int
	}{"just written": {0, 0}, "quiet": {time.Minute, 1}} {
		t.Run(name, func(t *testing.T) {
			dir, archive := dirs(t)
			newChat("orig", "A", "", t0).human(t0, "x").aiTitle("Garden plan").write(t, dir)
			newChat("copy", "B", "orig", t0).human(t0, "[ccm] go").customTitle("x (Branch)").write(t, dir)
			age(t, dir, "copy", c.age)

			plan, err := PlanDir(dir, archive, map[string]bool{"copy": true})
			if err != nil {
				t.Fatal(err)
			}

			if len(plan.Retitle) != c.want {
				t.Fatalf("retitle = %+v", plan.Retitle)
			}
		})
	}
}

func TestApply_KeepsTheDateOfAClosedChatAndNamesItsPromptBox(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "A", "", t0).human(t0, "x").aiTitle("Garden plan").write(t, dir)
	path := newChat("copy", "B", "orig@orig-x", t0).customTitle("x (Branch)").write(t, dir)
	want := age(t, dir, "copy", 48*time.Hour)
	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}

	if res := plan.Apply(); len(res.Errs) > 0 || res.Retitled != 1 {
		t.Fatalf("result = %+v", res)
	}

	info, err := os.Stat(path)
	if err != nil || !info.ModTime().Equal(want) {
		t.Fatalf("mtime = %v, want %v (%v)", info.ModTime(), want, err)
	}
	b, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(b), `"agentName":"Garden plan"`) {
		t.Fatalf("no agent name: %s, %v", b, err)
	}
}
