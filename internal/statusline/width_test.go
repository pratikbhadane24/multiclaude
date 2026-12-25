package statusline

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// renderAt renders with COLUMNS=cols, as Claude Code sets it.
func (h *harness) renderAt(t *testing.T, cols string) []string {
	t.Helper()
	var out bytes.Buffer
	env := func(k string) string { return map[string]string{columnsEnv: cols}[k] }
	if code := Render(strings.NewReader("{}"), env, h.deps, &out); code != 0 {
		t.Fatalf("code=%d", code)
	}
	return strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
}

func TestRenderMovesUsageToItsOwnLineWhenItDoesNotFit(t *testing.T) {
	const prefix, ccm = "\x1b[36m[CAVEMAN]\x1b[0m some/long/dir main", "ccm: main 5h 76% · 7d 12%"
	oneLine := []string{prefix + " │ " + ccm}
	for cols, want := range map[string][]string{
		"":     oneLine,
		"junk": oneLine,
		"0":    oneLine,
		"120":  oneLine,
		"60":   oneLine, // 56 columns of text + 4 of Claude Code's margin
		"59":   {prefix, ccm},
		"40":   {prefix, ccm},
		"28":   {prefix, "ccm: main", "5h 76% · 7d 12%"},
	} {
		h := newHarness(t, freshCache())
		h.deps.Wrap = "x"
		h.deps.RunWrap = func(string, []byte) (string, error) { return prefix, nil }
		if got := h.renderAt(t, cols); strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("COLUMNS=%q: got %q want %q", cols, got, want)
		}
	}
}

func TestRenderWorstCaseFitsFortyColumns(t *testing.T) {
	c := freshCache()
	name := strings.Repeat("n", 32)
	c.Accounts[0].Name, c.Accounts[0].Stale = name, true
	c.Accounts[0].FiveHourUsed, c.Accounts[0].SevenDayUsed = pct(100), pct(100)
	h := newHarness(t, c)
	h.deps.Paths.ClaudeDir = "/nowhere"
	var out bytes.Buffer
	env := func(k string) string {
		return map[string]string{columnsEnv: "40", configDirEnv: "/x/" + name}[k]
	}

	Render(strings.NewReader("{}"), env, h.deps, &out)

	for _, l := range strings.Split(out.String(), "\n") {
		if ansi.StringWidth(l) > 36 {
			t.Errorf("line would be cut: %q", l)
		}
	}
	for _, want := range []string{name, "5h 100% ⛔ · 7d 100% ⛔ ~"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}
}
