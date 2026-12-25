package worker

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	// maxPipeOutput bounds what a worker may send back.
	maxPipeOutput = 1 << 20
	// maxControlPath keeps a control socket inside macOS's 104-byte limit,
	// with room for the suffix ssh adds while creating it.
	maxControlPath  = 86
	pipeWaitDelay   = time.Second
	sshFailed       = 255
	shellNotFound   = 127
	ccmUnknown      = 64 // cli.ExitUsage, for a command ccm does not know
	unknownCCMText  = "unknown command"
	controlNameHash = 8
)

// ErrNoSuchCommand means the worker's ccm is missing or too old for the
// command.
var ErrNoSuchCommand = errors.New("this ccm command is not available there")

var errTooMuchOutput = errors.New("too much output")

// PipeOptions tune PipeCCM. With ControlDir set (a private directory), calls
// to one host share an SSH connection that is kept for a few minutes.
type PipeOptions struct{ ControlDir string }

// PipeCCM runs `ccm command` on host with in as its stdin and returns its
// stdout. It never prompts and ends with ctx.
func PipeCCM(ctx context.Context, o PipeOptions, host, command string, in []byte) ([]byte, error) {
	args := []string{"-T", "-o", "BatchMode=yes", "-o", "ConnectTimeout=5", "-o", "ServerAliveInterval=5", "-o", "ServerAliveCountMax=2"}
	args = append(append(args, controlArgs(o.ControlDir, host)...), host, remoteCCM+" "+command)
	cmd := exec.CommandContext(ctx, "ssh", args...)
	// Its own session: a Ctrl-C in this terminal is not meant for it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.WaitDelay = pipeWaitDelay
	stdout, stderr := &cappedBuffer{}, &cappedBuffer{}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(in), stdout, stderr
	err := cmd.Run()
	switch {
	case stdout.full || stderr.full:
		return nil, fmt.Errorf("ssh %s: %w", host, errTooMuchOutput)
	case err != nil:
		return nil, pipeError(ctx, host, err, stderr.buf.String())
	}
	return stdout.buf.Bytes(), nil
}

func pipeError(ctx context.Context, host string, err error, stderr string) error {
	var exit *exec.ExitError
	text := strings.TrimSpace(stderr)
	switch {
	case ctx.Err() != nil:
		return fmt.Errorf("ssh %s: no answer in time: %w", host, ctx.Err())
	case !errors.As(err, &exit):
		return fmt.Errorf("ssh %s: %w", host, err)
	case exit.ExitCode() == sshFailed:
		return fmt.Errorf("ssh %s: cannot connect: %s", host, text)
	case exit.ExitCode() == shellNotFound, exit.ExitCode() == ccmUnknown && strings.Contains(text, unknownCCMText):
		return ErrNoSuchCommand
	}
	return fmt.Errorf("ccm on %s: exit %d: %s", host, exit.ExitCode(), text)
}

// controlArgs are the ssh options that reuse one connection per host; none
// when there is no directory for the socket or its path would be too long.
func controlArgs(dir, host string) []string {
	if dir == "" {
		return nil
	}
	sum := sha256.Sum256([]byte(host))
	path := filepath.Join(dir, "ssh-"+hex.EncodeToString(sum[:])[:controlNameHash])
	if len(path) > maxControlPath || strings.ContainsAny(path, "%\" ") {
		return nil
	}
	return []string{"-o", "ControlMaster=auto", "-o", "ControlPath=" + path, "-o", "ControlPersist=180"}
}

// cappedBuffer collects at most maxPipeOutput bytes, then refuses more. The
// buffer is not embedded: its ReadFrom would get around the limit.
type cappedBuffer struct {
	buf  bytes.Buffer
	full bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > maxPipeOutput {
		b.full = true
		return 0, errTooMuchOutput
	}
	return b.buf.Write(p)
}
