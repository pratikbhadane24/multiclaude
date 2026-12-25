package autoswitch

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEventLogTeeKeepsALineForEachMessage(t *testing.T) {
	path := filepath.Join(t.TempDir(), "logs", "auto-switch.log")
	var out bytes.Buffer
	w := EventLog{Path: path}.Tee(&out)

	fmt.Fprintf(w, "ccm: %s hit its limit\n", "work")
	fmt.Fprintf(w, "ccm: %s has reset\n", "main")

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.HasSuffix(lines[0], "ccm: work hit its limit") {
		t.Fatalf("log = %q", b)
	}
	if out.String() != "ccm: work hit its limit\nccm: main has reset\n" {
		t.Fatalf("out = %q", out.String())
	}
}

func TestEventLogStartsAnewWhenLarge(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.log")
	if err := os.WriteFile(path, make([]byte, maxLogBytes), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (EventLog{Path: path}).Printf("hello"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Size() > 200 {
		t.Fatalf("log not started anew: %v %v", fi, err)
	}
	if _, err := os.Stat(path + ".old"); err != nil {
		t.Fatal(err)
	}
}

func TestEventLogFailureIsReportedOnceAndOutputKept(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	w := EventLog{Path: filepath.Join(file, "x.log")}.Tee(&out)
	fmt.Fprintln(w, "one")
	fmt.Fprintln(w, "two")
	if got := out.String(); strings.Count(got, "warning") != 1 || !strings.Contains(got, "one\n") || !strings.Contains(got, "two\n") {
		t.Fatalf("out = %q", got)
	}
}
