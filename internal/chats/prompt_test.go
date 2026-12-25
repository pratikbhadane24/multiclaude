package chats

import (
	"strings"
	"testing"
)

func TestPromptTitle(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "fix the login page bug", "Fix the login page bug"},
		{"first sentence", "fix the login page. it breaks on Safari and nobody noticed", "Fix the login page"},
		{"collapses space and images", "[Image #1] [Image #2]\n  web has key\nbut desktop not", "Web has key but desktop not"},
		{"drops reminders", "<system-reminder>\nsecret\n</system-reminder>\nplan the garden", "Plan the garden"},
		{"command arguments", "<command-message>loop</command-message>\n<command-name>/loop</command-name>\n<command-args>watch the deploy</command-args>", "Watch the deploy"},
		{"typed slash command", "/loop watch the deploy", "Watch the deploy"},
		{"repeated question marks", "which are clients using xts ??", "Which are clients using xts"},
		{"markdown", "## Rework the parser", "Rework the parser"},
		{"command only", "<command-name>/clear</command-name>\n<command-message>clear</command-message>", ""},
		{"local output", "<local-command-stdout>ok</local-command-stdout>", ""},
		{"ccm prompt", "[ccm] Your previous turn was cut off", ""},
		{"resume prompt", "Continue where you left off.", ""},
		{"copy named after the resume prompt", "Continue where you left off. (Branch 3)", ""},
		{"proxy prompt", "[multiclaude] resume where you left off", ""},
		{"interrupted", "[Request interrupted by user]", ""},
		{"compaction", "This session is being continued from a previous conversation that ran out of context.", ""},
		{"continue", "continue", ""},
		{"please continue", "ok, please continue!", ""},
		{"go on", "go on", ""},
		{"next", "next?", ""},
		{"branch suffix", "rerun S1 and S2 (Branch 3)", "Rerun S1 and S2"},
		{"continue with a subject", "CEL Upgrade continue", "CEL Upgrade continue"},
		{"path is not a command", "/Users/x/notes.md needs a rewrite", "/Users/x/notes.md needs a rewrite"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := promptTitle(c.in); got != c.want {
				t.Fatalf("promptTitle(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestPromptTitle_CutsLongPromptsAtAWord(t *testing.T) {
	got := promptTitle(strings.Repeat("alpha beta ", 30))

	if n := len([]rune(got)); n > maxTitleRunes {
		t.Fatalf("%d runes: %q", n, got)
	}
	if !strings.HasSuffix(got, "beta…") && !strings.HasSuffix(got, "alpha…") {
		t.Fatalf("cut inside a word: %q", got)
	}
}
