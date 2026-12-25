package textfit

import (
	"reflect"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

func TestPackBreaksBetweenParts(t *testing.T) {
	parts := []string{"one", "two", "three"}
	for width, want := range map[int][]string{
		80: {"one · two · three"},
		10: {"one · two", "three"},
		5:  {"one", "two", "three"},
	} {
		if got := Pack(parts, " · ", width); !reflect.DeepEqual(got, want) {
			t.Errorf("width %d: got %q want %q", width, got, want)
		}
	}
	if got := Pack(nil, " ", 10); !reflect.DeepEqual(got, []string{""}) {
		t.Errorf("no parts: %q", got)
	}
}

func TestPackBreaksAPartWiderThanALine(t *testing.T) {
	got := Pack([]string{"a", "bbb ccc ddd", "e"}, "+", 7)

	if want := []string{"a", "bbb ccc", "ddd+e"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestBreakIndentsAndSplitsLongWords(t *testing.T) {
	if got, want := Break("aaa bbb ccc", 7, 2), []string{"aaa", "  bbb", "  ccc"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %q want %q", got, want)
	}
	for _, l := range Break(strings.Repeat("x", 25), 10, 0) {
		if lipgloss.Width(l) > 10 {
			t.Errorf("too wide: %q", l)
		}
	}
	if got := Break("anything", 0, 0); !reflect.DeepEqual(got, []string{"anything"}) {
		t.Errorf("unknown width must not wrap: %q", got)
	}
}

func TestBreakKeepsColorsInsideEachLine(t *testing.T) {
	got := Break("\x1b[31maaaa bbbb\x1b[0m", 5, 0)

	if len(got) != 2 {
		t.Fatalf("got %q", got)
	}
	for _, l := range got {
		if !strings.Contains(l, "\x1b[31m") || !strings.Contains(l, "\x1b[m") && !strings.Contains(l, "\x1b[0m") {
			t.Errorf("color must open and close on every line: %q", l)
		}
	}
}
