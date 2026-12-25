package chats

import (
	"testing"
)

// says adds a message a person typed as uuid, answering message parent.
func (c *chat) says(uuid, parent string) *chat {
	return c.add(map[string]any{"type": "user", "uuid": uuid, "parentUuid": parent,
		"origin": map[string]any{"kind": "human"}, "message": map[string]any{"content": "text of " + uuid}})
}

func hiddenBy(t *testing.T, dir, archive string) map[string]string {
	t.Helper()
	plan, err := PlanDir(dir, archive, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, h := range plan.Hide {
		out[h.ID] = h.By
	}
	return out
}

// Claude Code copies only the thread it would show, so a prompt that was
// rewound and typed again is not in the copy.
func TestPlanDir_HidesOriginalWhoseMissingPromptWasRewound(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "A", "", t0).says("m1", "orig-0").says("typo", "m1").says("m2", "m1").write(t, dir)
	newChat("copy", "B", "orig@m1", t0).copied("orig", "m1").copied("orig", "m2").says("own", "m2").write(t, dir)

	if got := hiddenBy(t, dir, archive); len(got) != 1 || got["orig"] != "copy" {
		t.Fatalf("hide = %v", got)
	}
}

func TestPlanDir_KeepsOriginalWhenAShownPromptIsMissing(t *testing.T) {
	for name, orig := range map[string]*chat{
		"later prompt":     newChat("orig", "A", "", t0).says("m1", "orig-0").says("m2", "m1").says("m3", "m2"),
		"untraceable path": newChat("orig", "A", "", t0).says("m1", "orig-0").says("typo", "m1").says("m2", "lost"),
	} {
		t.Run(name, func(t *testing.T) {
			dir, archive := dirs(t)
			orig.write(t, dir)
			newChat("copy", "B", "orig@m1", t0).copied("orig", "m1").copied("orig", "m2").says("own", "m2").write(t, dir)

			if got := hiddenBy(t, dir, archive); len(got) != 0 {
				t.Fatalf("hide = %v", got)
			}
		})
	}
}

func TestPlanDir_HidesOriginalWhoseCopyWasReplacedAndArchived(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "A", "", t0).says("m1", "orig-0").write(t, dir)
	newChat("mid", "B", "orig@m1", t0).copied("orig", "m1").says("m2", "m1").write(t, archive2(t, archive))
	newChat("gone", "B", "orig@m1", t0).copied("orig", "m1").write(t, archive)
	newChat("last", "C", "mid@m1", t0).copied("mid", "m1").copied("mid", "m2").says("m3", "m2").write(t, dir)

	if got := hiddenBy(t, dir, archive); len(got) != 1 || got["orig"] != "last" {
		t.Fatalf("hide = %v", got)
	}
}

func TestPlanDir_KeepsOriginalWhoseOnlyCopiesAreArchived(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "A", "", t0).says("m1", "orig-0").write(t, dir)
	newChat("mid", "B", "orig@m1", t0).copied("orig", "m1").says("m2", "m1").write(t, archive2(t, archive))

	if got := hiddenBy(t, dir, archive); len(got) != 0 {
		t.Fatalf("hide = %v", got)
	}
}

// answers adds Claude's reply uuid to message parent; blocks are the types of
// its content.
func (c *chat) answers(uuid, parent string, blocks ...string) *chat {
	content := []any{}
	for _, b := range blocks {
		content = append(content, map[string]any{"type": b, "text": "reply " + uuid})
	}
	return c.add(map[string]any{"type": "assistant", "uuid": uuid, "parentUuid": parent, "message": map[string]any{"content": content}})
}

func (c *chat) user(uuid, parent, text string, extra map[string]any) *chat {
	rec := map[string]any{"type": "user", "uuid": uuid, "parentUuid": parent, "message": map[string]any{"content": text}}
	for k, v := range extra {
		rec[k] = v
	}
	return c.add(rec)
}

func TestPlanDir_KeepsOriginalWithWorkTheCopyLacks(t *testing.T) {
	report := map[string]any{"origin": map[string]any{"kind": "task-notification"}}
	start := func() *chat { return newChat("orig", "A", "", t0).says("m1", "orig-0") }
	for name, orig := range map[string]*chat{
		"work after ccm's resume prompt": start().user("p", "m1", resumePrompt, nil).answers("r", "p", "text"),
		"prompt without origin":          start().user("p", "m1", "typed in Orca", nil),
		"queued prompt": start().add(map[string]any{"type": "attachment", "uuid": "q", "parentUuid": "m1",
			"attachment": map[string]any{"type": "queued_command", "commandMode": "prompt", "prompt": "also this"}}),
		"work after a background report": start().user("n", "m1", "<task-notification>done", report).answers("r", "n", "tool_use"),
		"made by a program":              newChat("orig", "A", "", t0).says("m1", "orig-0").add(map[string]any{"type": "system", "entrypoint": "sdk-ts"}),
	} {
		t.Run(name, func(t *testing.T) {
			dir, archive := dirs(t)
			orig.write(t, dir)
			newChat("copy", "B", "orig@m1", t0).copied("orig", "m1").says("own", "m1").write(t, dir)

			if got := hiddenBy(t, dir, archive); len(got) != 0 {
				t.Fatalf("hide = %v", got)
			}
		})
	}
}

func TestPlanDir_HidesOriginalWhoseLaterRecordsAreNotWork(t *testing.T) {
	dir, archive := dirs(t)
	newChat("orig", "A", "", t0).says("m1", "orig-0").answers("r1", "m1", "text").
		add(map[string]any{"type": "assistant", "uuid": "limit", "parentUuid": "r1", "isApiErrorMessage": true, "message": map[string]any{"content": []any{}}}).
		user("cmd", "limit", "<command-name>/exit</command-name>", nil).
		user("n", "cmd", "<task-notification>done", map[string]any{"origin": map[string]any{"kind": "task-notification"}}).
		answers("ok", "n", "text").write(t, dir)
	newChat("copy", "B", "orig@m1", t0).copied("orig", "m1").copied("orig", "r1").says("own", "r1").write(t, dir)

	if got := hiddenBy(t, dir, archive); len(got) != 1 || got["orig"] != "copy" {
		t.Fatalf("hide = %v", got)
	}
}
