//go:build windows

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

// detachedProcess starts a child with no console, so it has no CONIN$.
const detachedProcess = 0x00000008

// A run with no console refuses the bare form at once and reads nothing from
// stdin.
func TestPasswordTerminal_NoConsoleIsAUsageError(t *testing.T) {
	bin := buildCLIBinary(t)
	enc := encryptedCopy(t, "userpw", "ownerpw")
	const piped = "piped-stdin-bytes\n"
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(piped); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	defer func() { _ = r.Close() }()

	var stdout, stderr bytes.Buffer
	cmd := exec.Command(bin, "dump", "xref", "--password", enc)
	cmd.Env = append(os.Environ(), "PDFDEBUG_NO_UPDATE_CHECK=1")
	cmd.Stdin = r
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: detachedProcess}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("bare --password with no console did not exit within 10s (%v)", <-done)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Errorf("exit = %v, want the dump usage code 1\nstderr: %s", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--password=VALUE") {
		t.Errorf("stderr does not name the inline form:\n%s", stderr.String())
	}
	if left, _ := io.ReadAll(r); string(left) != piped {
		t.Errorf("stdin left = %q, want %q untouched", left, piped)
	}
}
