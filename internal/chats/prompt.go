package chats

import (
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// maxTitleRunes bounds a title made from a prompt.
	maxTitleRunes = 60
	// minSentenceRunes is the least a first sentence needs to stand alone.
	minSentenceRunes = 12
	chatDateLayout   = "2 Jan 2006"
)

var (
	reminderRE    = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>`)
	commandArgsRE = regexp.MustCompile(`(?s)<command-args>(.*?)</command-args>`)
	placeholderRE = regexp.MustCompile(`\[(?:Image|Pasted text|Screenshot)[^\]]*\]`)
	slashRE       = regexp.MustCompile(`^/[a-zA-Z][\w:-]*(?:\s+|$)`)
	sentenceEndRE = regexp.MustCompile(`[.!?](?:\s|$)`)
)

// notPrompts start texts that are in a person's turn but were not typed as a
// request: ccm's own prompts, Claude Code's notices and copied-chat titles.
var notPrompts = []string{ccmPromptPrefix, "[multiclaude]", "[Request interrupted", "Caveat:",
	"This session is being continued from a previous conversation", "Branched session"}

// fillers are words that say nothing about a conversation; a text made only
// of them ("ok, please continue") is no title.
var fillers = wordSet("continue cont contd keep going go on ahead ok okay k yes yep yeah y no nope sure please pls plz " +
	"thanks thank you proceed resume next do it that this now and then the work working done hi hello hey retry " +
	"again carry with from where left off continuing continued resuming resumed previous session conversation task")

func wordSet(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(s) {
		out[w] = true
	}
	return out
}

// isFiller reports whether t has no word that says what a chat is about.
func isFiller(t string) bool {
	words := strings.FieldsFunc(strings.ToLower(t), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	for _, w := range words {
		if !fillers[w] {
			return false
		}
	}
	return true
}

// promptTitle turns a prompt into a short title: its first sentence, or its
// first words. It is "" when the text says nothing about the conversation.
func promptTitle(text string) string {
	t := reminderRE.ReplaceAllString(text, " ")
	t = strings.TrimSpace(t)
	if strings.HasPrefix(t, "<") {
		m := commandArgsRE.FindStringSubmatch(t)
		if m == nil {
			return ""
		}
		t = m[1]
	}
	t = placeholderRE.ReplaceAllString(t, " ")
	t = strings.Join(strings.Fields(t), " ")
	t = strings.TrimSpace(copyTitleRE.ReplaceAllString(t, ""))
	for _, p := range notPrompts {
		if strings.HasPrefix(t, p) {
			return ""
		}
	}
	t = slashRE.ReplaceAllString(t, "")
	t = shorten(strings.TrimLeft(t, "#*->• "))
	if isFiller(t) {
		return ""
	}
	return capitalized(t)
}

// shorten cuts t to its first sentence when that is long enough to stand
// alone, and to maxTitleRunes at a word otherwise.
func shorten(t string) string {
	if loc := sentenceEndRE.FindStringIndex(t); loc != nil {
		if s := t[:loc[0]]; utf8.RuneCountInString(s) >= minSentenceRunes {
			t = s
		}
	}
	t = strings.TrimRight(t, " .!?")
	r := []rune(t)
	if len(r) <= maxTitleRunes {
		return t
	}
	cut := string(r[:maxTitleRunes-1])
	if i := strings.LastIndexByte(cut, ' '); i > 0 && r[maxTitleRunes-1] != ' ' {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:-") + "…"
}

// capitalized upper-cases the first letter of a word; paths stay as typed.
func capitalized(t string) string {
	r, n := utf8.DecodeRuneInString(t)
	if n == 0 {
		return ""
	}
	return string(unicode.ToUpper(r)) + t[n:]
}

// opening is how a conversation began.
type opening struct {
	// Title is made from the first prompt that says something ("" if none).
	Title string
	Cwd   string
	At    time.Time
}

var userMarkers = [][]byte{[]byte(`"type":"user"`), []byte(`"cwd"`)}

// readOpening reads path up to the first prompt usable as a title.
func readOpening(path string) (opening, error) {
	var o opening
	err := eachRecord(path, userMarkers, func(r record) bool {
		if o.Cwd == "" && r.Cwd != "" {
			o.Cwd, o.At = r.Cwd, r.Timestamp
		}
		if isTyped(r) {
			o.Title = promptTitle(r.text())
		}
		return o.Title == ""
	})
	return o, err
}

// isTyped reports whether r can be a prompt a person typed.
func isTyped(r record) bool {
	return r.Type == "user" && !r.IsMeta && !r.IsSidechain && !r.IsCompactSummary &&
		(r.Origin == nil || r.Origin.Kind == humanOrigin)
}

// text is the text of a message record, without images and tool results.
func (r record) text() string {
	if r.Message == nil {
		return ""
	}
	var s string
	if json.Unmarshal(r.Message.Content, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(r.Message.Content, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, " ")
}
