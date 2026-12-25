package autoswitch

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	logDirPerm  = 0o700
	logFilePerm = 0o600
	// maxLogBytes is when the log is moved to <path>.old and started anew.
	maxLogBytes   = 1 << 20
	logTimeLayout = "2006-01-02 15:04:05"
)

// EventLog appends what auto-switch did to a file. The terminal shows these
// lines only until claude redraws, so an unattended switch would otherwise
// leave no trace. The zero EventLog writes nothing.
type EventLog struct{ Path string }

// Printf appends one line stamped with the time and ccm's process id.
func (l EventLog) Printf(format string, args ...any) error {
	if l.Path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(l.Path), logDirPerm); err != nil {
		return fmt.Errorf("auto-switch log: %w", err)
	}
	if fi, err := os.Stat(l.Path); err == nil && fi.Size() >= maxLogBytes {
		if err := os.Rename(l.Path, l.Path+".old"); err != nil {
			return fmt.Errorf("auto-switch log: %w", err)
		}
	}
	f, err := os.OpenFile(l.Path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, logFilePerm)
	if err != nil {
		return fmt.Errorf("auto-switch log: %w", err)
	}
	defer f.Close()
	text := strings.TrimRight(fmt.Sprintf(format, args...), "\n")
	if _, err := fmt.Fprintf(f, "%s [%d] %s\n", time.Now().Format(logTimeLayout), os.Getpid(), text); err != nil {
		return fmt.Errorf("auto-switch log: %w", err)
	}
	return nil
}

// Tee returns a writer that passes everything on to out and logs it too. A
// log that cannot be written is reported on out once.
func (l EventLog) Tee(out io.Writer) io.Writer { return &teeLog{log: l, out: out} }

type teeLog struct {
	log    EventLog
	out    io.Writer
	failed bool
}

func (t *teeLog) Write(p []byte) (int, error) {
	if err := t.log.Printf("%s", p); err != nil && !t.failed {
		t.failed = true
		fmt.Fprintf(t.out, "ccm: warning: %v\n", err)
	}
	return t.out.Write(p)
}
