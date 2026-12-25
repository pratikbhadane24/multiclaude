package dash

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/pratikbhadane24/multiclaude/internal/status"
)

var (
	screenWidths  = []int{40, 44, 50, 60, 72, 80, 98, 120, 159}
	screenHeights = []int{15, 24, 55}
)

const longName = "a-very-long-account-name-of-32ch"

// rowFacts is what must be readable about one account at any size.
type rowFacts struct {
	name  string
	facts []string
}

var demoFacts = []rowFacts{
	{"main (= admin)", []string{"42%", "63%", "2h10m", "3d0h", "ok"}},
	{"work", []string{"8%", "21%", "4h0m", "5d0h", "ok"}},
	{"fresh ★", []string{"idle", "4%", "6d0h", "ok · stale 4m"}},
	{"tight", []string{"97%", "71%", "35m", "2d0h", "low (5h)"}},
	{"side", []string{"100%", "92%", "47m", "1d2h", "limited (5h)"}},
	{"old", []string{"logged out", "n/a"}},
}

// staleDemo is the demo data with one stale account.
func staleDemo() (Deps, Snapshot) {
	d := Demo(newTestDeps(&recorder{}))
	snap := d.Collect(context.Background(), CollectOptions{})
	snap.Rows[2].Stale, snap.Rows[2].StaleFor = true, 4*time.Minute
	return d, snap
}

func screen(t *testing.T, d Deps, snap Snapshot, w, h int) Model {
	t.Helper()
	m := New(context.Background(), d)
	m = update(t, m, tea.WindowSizeMsg{Width: w, Height: h})
	return update(t, m, snapshotMsg{snap: snap, at: testNow})
}

// flat is v without borders, on one line, with runs of spaces collapsed, so
// text wrapped over several lines still matches.
func flat(v string) string {
	return strings.Join(strings.Fields(strings.NewReplacer("│", " ", "▌", " ").Replace(v)), " ")
}

// selectedBlock is the text of the lines lit as the selected account.
func selectedBlock(v string) string {
	var out []string
	for _, l := range strings.Split(v, "\n") {
		if strings.Contains(l, strings.TrimSpace(markerText)) {
			out = append(out, l)
		}
	}
	return flat(strings.Join(out, "\n"))
}

func wantAll(t *testing.T, where, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s: missing %q in %q", where, want, text)
		}
	}
}

func eachSize(t *testing.T, fn func(t *testing.T, w, h int)) {
	for _, w := range screenWidths {
		for _, h := range screenHeights {
			t.Run(fmt.Sprintf("%dx%d", w, h), func(t *testing.T) { fn(t, w, h) })
		}
	}
}

func TestSelectedAccountIsCompleteAtEverySize(t *testing.T) {
	d, snap := staleDemo()
	eachSize(t, func(t *testing.T, w, h int) {
		m := screen(t, d, snap, w, h)
		for i, f := range demoFacts {
			if i > 0 {
				m, _ = press(t, m, "j")
			}
			v := m.View()
			assertFits(t, v, w, h)
			wantAll(t, f.name, selectedBlock(v), append([]string{f.name}, f.facts...)...)
		}
	})
}

func TestNothingIsCutAndBestAndCapacityStayVisible(t *testing.T) {
	d, snap := staleDemo()
	snap.AutoSwitch = true
	eachSize(t, func(t *testing.T, w, h int) {
		m := screen(t, d, snap, w, h)
		wantAll(t, "title", flat(m.View()), "skip-perm")
		for range snap.Rows {
			v := m.View()
			if strings.Contains(v, ellipsis) {
				t.Errorf("text cut:\n%s", v)
			}
			wantAll(t, "view", flat(v), "★", "fresh", "2.5/5 (51%)", "2.5/5 (50%)", "auto", "q quit", "? help", "live")
			m, _ = press(t, m, "j")
		}
	})
}

func TestTallScreenShowsEveryAccountAtOnce(t *testing.T) {
	d, snap := staleDemo()
	for _, w := range screenWidths {
		v := flat(screen(t, d, snap, w, 55).View())
		for _, f := range demoFacts {
			wantAll(t, fmt.Sprint(w), v, append([]string{f.name}, f.facts...)...)
		}
	}
}

func TestInfoKeyShowsEverythingAboutTheAccount(t *testing.T) {
	d, snap := staleDemo()
	eachSize(t, func(t *testing.T, w, h int) {
		m := screen(t, d, snap, w, h)
		m, _ = press(t, m, "i")
		if m.mode != modeInfo {
			t.Fatalf("mode=%v", m.mode)
		}
		seen := ""
		for range 40 {
			assertFits(t, m.View(), w, h)
			seen += " " + flat(m.View())
			m, _ = press(t, m, "down")
		}
		wantAll(t, "info", seen, "main", "me@example.com", "42% used", "58% left", "resets in 2h10m",
			"63% used", "37% left", "resets in 3d0h", "best fresh", "cache write 241.0k", "launch args", "press d")
		if m, _ = press(t, m, "esc"); m.mode != modeList {
			t.Fatal("esc must close the details")
		}
	})
}

func TestLongNamesAreNeverCut(t *testing.T) {
	d, snap := staleDemo()
	snap.Rows[0].Account, snap.Rows[0].Aliases = longName, nil
	snap.Rows[2].Account = longName[:len(longName)-1] + "2"
	eachSize(t, func(t *testing.T, w, h int) {
		m := screen(t, d, snap, w, h)
		wantAll(t, "first", selectedBlock(m.View()), longName, "42%", "63%", "2h10m", "3d0h", "ok")
		wantAll(t, "best", flat(m.View()), snap.Rows[2].Account)
		m, _ = press(t, m, "j")
		m, _ = press(t, m, "j")
		wantAll(t, "stale best", selectedBlock(m.View()), snap.Rows[2].Account, "★", "ok · stale 4m", "6d0h")
	})
}

func TestMaxPlanWithoutFiveHourLimitIsReadable(t *testing.T) {
	d, snap := staleDemo()
	snap.Rows[0].Usage.FiveHour.UsedPct, snap.Rows[0].Usage.FiveHour.ResetsAt = nil, nil
	eachSize(t, func(t *testing.T, w, h int) {
		wantAll(t, "main", selectedBlock(screen(t, d, snap, w, h).View()), status.NoLimitText, "63%", "3d0h")
	})
}

func TestPromptsAndErrorsWrapOnNarrowScreens(t *testing.T) {
	d, snap := staleDemo()
	eachSize(t, func(t *testing.T, w, h int) {
		m := screen(t, d, snap, w, h)
		for range 4 {
			m, _ = press(t, m, "j")
		}
		asked, _ := press(t, m, "enter")
		assertFits(t, asked.View(), w, h)
		wantAll(t, "prompt", flat(asked.View()), "side is limited (resets in 47m). Start on fresh? [y/N]", "y yes", "esc cancel")

		failed := update(t, m, snapshotMsg{snap: Snapshot{Err: errors.New("registry.json: unexpected end of JSON input")}, at: testNow})
		assertFits(t, failed.View(), w, h)
		wantAll(t, "error", flat(failed.View()), "refresh failed: registry.json: unexpected end of JSON input")

		adding, _ := press(t, m, "a")
		assertFits(t, adding.View(), w, h)
		wantAll(t, "add", flat(adding.View()), "New account name:", "name (a-z, 0-9, -)", "⏎ next · esc cancel")
	})
}

func TestHelpWrapsInsteadOfCutting(t *testing.T) {
	d, snap := staleDemo()
	eachSize(t, func(t *testing.T, w, h int) {
		m := screen(t, d, snap, w, h)
		m, _ = press(t, m, "?")
		assertFits(t, m.View(), w, h)
		text := flat(m.paneText())
		wantAll(t, "help", text, "continue the chat on another account", "It is never picked as best.", "Press ? or esc to close.")
		assertFits(t, m.paneText(), w, 1000)
	})
}

func TestOpenPaneRewrapsOnResize(t *testing.T) {
	d, snap := staleDemo()
	m := screen(t, d, snap, 159, 55)
	m, _ = press(t, m, "?")

	m = update(t, m, tea.WindowSizeMsg{Width: 40, Height: 55})

	wantAll(t, "help", flat(m.View()), "move the selection (also j / k)", "you return here when it exits")
}

func TestFooterShortensOnlyWhenAccountsWouldNotFit(t *testing.T) {
	d, snap := staleDemo()
	for size, wantFull := range map[[2]int]bool{{159, 15}: true, {98, 15}: true, {80, 24}: true, {40, 55}: true, {40, 15}: false} {
		v := flat(screen(t, d, snap, size[0], size[1]).View())
		if got := strings.Contains(v, "t t3-sync"); got != wantFull {
			t.Errorf("%v: full footer=%v want %v", size, got, wantFull)
		}
	}
}
