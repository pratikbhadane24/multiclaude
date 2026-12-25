package status

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/pratikbhadane24/multiclaude/internal/tokens"
	"github.com/pratikbhadane24/multiclaude/internal/usage"
)

func widthRows() ([]Row, usage.Combined) {
	soon, week := now.Add(130*time.Minute), now.Add(72*time.Hour)
	mk := func(name, email string, five, seven float64) Row {
		return Row{AccountUsage: usage.AccountUsage{Account: name, Email: email, Plan: "max", State: usage.StateOK, Usage: &usage.Usage{
			FiveHour: usage.Window{UsedPct: f(five), ResetsAt: &soon},
			SevenDay: usage.Window{UsedPct: f(seven), ResetsAt: &week},
		}}}
	}
	main, side, old := mk("main", "me@example.com", 42, 63), mk("side", "side@example.com", 100, 92), mk("stale", "s@example.com", 7, 13)
	main.Aliases = []string{"admin"}
	main.Usage.SevenDayOpus = &usage.Window{UsedPct: f(31)}
	old.Stale, old.StaleFor = true, 4*time.Minute
	side.LinkWarnings = []string{"rules"}
	rows := []Row{main, side, old, {AccountUsage: usage.AccountUsage{Account: "old", Email: "old@example.com", State: usage.StateLoggedOut}}}
	list := make([]usage.AccountUsage, len(rows))
	for i, r := range rows {
		list[i] = r.AccountUsage
	}
	c := usage.Aggregate(list)
	c.Today = tokens.Tokens{Input: 20_500, Output: 61_900, CacheRead: 4_100_000}
	return rows, c
}

func TestRenderWidthKeepsEverythingAndNeverWraps(t *testing.T) {
	rows, c := widthRows()
	for _, w := range []int{40, 50, 60, 80, 98, 120, 159} {
		out := RenderWidth(rows, c, now, w)
		for _, l := range strings.Split(out, "\n") {
			if ansi.StringWidth(l) > w {
				t.Errorf("width %d: line of %d: %q", w, ansi.StringWidth(l), l)
			}
		}
		text := strings.Join(strings.Fields(out), " ")
		for _, want := range []string{
			"main (= admin)", "me@example.com", "42%", "58%", "2h10m", "63%", "37%", "3d0h", "31%",
			"side", "100%", "0%", "limited (5h)", "ok · stale 4m", "logged out → ccm login old",
			"available now 2", "excluded: old", "20.5k/61.9k", "rules is no longer shared — run ccm doctor",
		} {
			if !strings.Contains(text, want) {
				t.Errorf("width %d: missing %q in:\n%s", w, want, out)
			}
		}
	}
}

func TestRenderWidthNarrowLabelsFiguresAndMarksBest(t *testing.T) {
	rows, c := widthRows()

	out := RenderWidth(rows, c, now, 40)

	for _, want := range []string{"stale ★ best", "  5h  42% used   58% left  resets 2h10m\n", "  7d  63% used   37% left  resets 3d0h\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestRenderWidthIsTheTableWhenUnknownOrWide(t *testing.T) {
	rows, c := widthRows()
	want := Render(rows, c, now)
	for _, w := range []int{0, -1, 1000} {
		if got := RenderWidth(rows, c, now, w); got != want {
			t.Errorf("width %d changed the table:\n%s", w, got)
		}
	}
	if !strings.HasPrefix(RenderWidth(rows, c, now, 159), "ACCOUNT ") {
		t.Error("the table fits 159 columns and must be kept")
	}
	if strings.Contains(want, bestMark) {
		t.Error("piped output must stay as it was")
	}
}

func TestRenderWidthShowsNoLimitAndIdle(t *testing.T) {
	rows, c := widthRows()
	rows[0].Usage.FiveHour = usage.Window{}
	rows[2].Usage.FiveHour, rows[2].Plan = usage.Window{}, "pro"

	out := RenderWidth(rows, c, now, 40)

	for _, want := range []string{"100% left  " + NoLimitText, "100% left  idle"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, fmt.Sprint(out))
		}
	}
}
