package chats

import (
	"regexp"
	"strings"

	"github.com/pratikbhadane24/multiclaude/internal/consts"
)

// copyTitleRE matches the titles Claude Code gives a copied conversation:
// "<first prompt> (Branch)" or "... (Branch 4)".
var copyTitleRE = regexp.MustCompile(`\s\(Branch(?: \d+)?\)$`)

// The prompts ccm sends when it resumes a conversation: resumePrompt, and
// before that ones starting with ccmPromptPrefix. A copy made then is titled
// after that prompt.
const (
	resumePrompt    = consts.ResumePrompt
	ccmPromptPrefix = "[ccm]"
)

// isCcmPrompt reports whether ccm, not a person, sent text.
func isCcmPrompt(text string) bool {
	return strings.TrimSpace(text) == resumePrompt || strings.HasPrefix(text, ccmPromptPrefix)
}

// IsMadeTitle reports whether t was made by copying, or is empty or only
// filler ("continue"), so it says nothing about what the conversation is about.
func IsMadeTitle(t string) bool {
	t = strings.TrimSpace(t)
	return t == "" || copyTitleRE.MatchString(t) || isCcmPrompt(t) || isFiller(t)
}

// shownTitle is the title the chat list shows: a custom title wins.
func shownTitle(b Body) string {
	if b.CustomTitle != "" {
		return b.CustomTitle
	}
	return b.AITitle
}

// originalTitle picks the title a copied conversation should carry from
// chain, the bodies from the copy itself up to the first conversation. A
// title someone set (the newest one along the chain) wins; otherwise the
// oldest generated title, which describes what the conversation began as.
// It is "" when the chain has no usable title.
func originalTitle(chain []Body) string {
	for _, b := range chain {
		if !IsMadeTitle(b.CustomTitle) {
			return strings.TrimSpace(b.CustomTitle)
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		if !IsMadeTitle(chain[i].AITitle) {
			return strings.TrimSpace(chain[i].AITitle)
		}
	}
	return ""
}
