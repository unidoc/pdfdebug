//go:build darwin || linux

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// syncBuffer is a bytes.Buffer safe for one writer and concurrent readers.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// waitFor polls cond every 10ms until it holds or d passes.
func waitFor(d time.Duration, cond func() bool) bool {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if cond() {
			return true
		}
		time.Sleep(10 * time.Millisecond)
	}
	return cond()
}

// pipeHolding returns the read end of a pipe that holds data and whose write
// end is closed. The caller's copy stays open so the test can read what is
// left after the child exits.
func pipeHolding(t *testing.T, data string) *os.File {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(data); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	t.Cleanup(func() { _ = r.Close() })
	return r
}

// ptyRun is what one run of the binary on a pseudo-terminal produced.
type ptyRun struct {
	stdout, stderr, terminal string
	code                     int
	stdinLeft                string
}

const pipedStdin = "piped-stdin-bytes\n"

// runOnPTY runs bin in a new session whose controlling terminal is a
// pseudo-terminal, with stdin a pipe holding bytes and stdout and stderr as
// pipes. Once the prompt is on the terminal and its echo is off, it types
// typed and a newline on the terminal.
func runOnPTY(t *testing.T, bin, typed string, args ...string) ptyRun {
	t.Helper()
	master, tty := openPTYPair(t)
	stdin := pipeHolding(t, pipedStdin)

	var stdout bytes.Buffer
	var stderr, terminal syncBuffer
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "PDFDEBUG_NO_UPDATE_CHECK=1")
	cmd.Stdin = stdin
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.ExtraFiles = []*os.File{tty}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 3}
	go func() { _, _ = io.Copy(&terminal, master) }()

	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	if !waitFor(10*time.Second, func() bool { return strings.Contains(terminal.String(), passwordPrompt) }) {
		_ = cmd.Process.Kill()
		t.Fatalf("no prompt on the terminal within 10s (%v)\nstderr: %s", <-done, stderr.String())
	}
	echoOff := waitFor(5*time.Second, func() bool {
		tio, err := unix.IoctlGetTermios(int(tty.Fd()), getTermiosRequest)
		return err == nil && tio.Lflag&unix.ECHO == 0
	})
	if !echoOff {
		_ = cmd.Process.Kill()
		t.Fatalf("the terminal's echo is still on after the prompt (%v)", <-done)
	}
	if _, err := master.WriteString(typed + "\n"); err != nil {
		t.Fatalf("type on the terminal: %v", err)
	}

	var err error
	select {
	case err = <-done:
	case <-time.After(30 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("the command did not exit within 30s of the password being typed (%v)", <-done)
	}
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("wait: %v", err)
	}
	// Let the terminal reader drain what the child wrote to the terminal.
	time.Sleep(200 * time.Millisecond)
	left, _ := io.ReadAll(stdin)
	return ptyRun{stdout.String(), stderr.String(), terminal.String(), code, string(left)}
}

// The bare form prompts on the controlling terminal, reads it with echo off
// and never reads stdin; stderr gets no prompt text.
func TestPasswordTerminal_PromptOpensTheFileWithEchoOff(t *testing.T) {
	bin := buildCLIBinary(t)
	r6 := encryptionFixturePath(t, "aes-256-r6-user-owner.pdf")
	run := runOnPTY(t, bin, "userpw", "dump", "xref", "--json", "--password", r6)
	if run.code != 0 {
		t.Fatalf("exit %d, want 0\nstderr: %s", run.code, run.stderr)
	}
	if !strings.HasPrefix(run.terminal, passwordPrompt) {
		t.Errorf("terminal = %q, want the prompt first", run.terminal)
	}
	if strings.Contains(run.stderr, passwordPrompt) {
		t.Errorf("prompt went to stderr: %q", run.stderr)
	}
	if !strings.HasPrefix(strings.TrimSpace(run.stdout), "{") {
		t.Errorf("stdout is not the xref JSON: %q", run.stdout)
	}
	if strings.Contains(run.terminal, "userpw") {
		t.Errorf("the terminal echoed the password: %q", run.terminal)
	}
	if run.stdinLeft != pipedStdin {
		t.Errorf("stdin left = %q, want %q untouched", run.stdinLeft, pipedStdin)
	}
	if w := warningLines(run.stderr); len(w) != 0 {
		t.Errorf("prompted run printed warnings %q", w)
	}
}

// A run with no controlling terminal refuses the bare form at once and reads
// nothing from stdin.
func TestPasswordTerminal_NoControllingTerminalIsAUsageError(t *testing.T) {
	bin := buildCLIBinary(t)
	enc := encryptedCopy(t, "userpw", "ownerpw")
	stdin := pipeHolding(t, pipedStdin)
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(bin, "dump", "xref", "--password", enc)
	cmd.Env = append(os.Environ(), "PDFDEBUG_NO_UPDATE_CHECK=1")
	cmd.Stdin = stdin
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("bare --password with no controlling terminal did not exit within 10s (%v)", <-done)
	}
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Errorf("exit = %v, want the dump usage code 1\nstderr: %s", err, stderr.String())
	}
	if !strings.Contains(stderr.String(), "--password=VALUE") {
		t.Errorf("stderr does not name the inline form:\n%s", stderr.String())
	}
	if left, _ := io.ReadAll(stdin); string(left) != pipedStdin {
		t.Errorf("stdin left = %q, want %q untouched", left, pipedStdin)
	}
}

// A typed password never reaches stdout, stderr or the terminal, whether it
// opens the file or not.
func TestPasswordTerminal_TypedPasswordNeverLeaks(t *testing.T) {
	bin := buildCLIBinary(t)
	opens := encryptedCopy(t, leakPassword, "ownerpw")
	other := encryptedCopy(t, "userpw", "ownerpw")
	for _, tc := range []struct {
		name string
		args []string
		code int
	}{
		{"opens json", []string{"dump", "xref", "--json", "--password", opens}, 0},
		{"opens plain", []string{"dump", "xref", "--password", opens}, 0},
		{"wrong json", []string{"dump", "xref", "--json", "--password", other}, 2},
		{"wrong plain", []string{"validate", "--password", other}, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runOnPTY(t, bin, leakPassword, tc.args...)
			if run.code != tc.code {
				t.Errorf("exit %d, want %d\nstderr: %s", run.code, tc.code, run.stderr)
			}
			for what, s := range map[string]string{"stdout": run.stdout, "stderr": run.stderr, "terminal": run.terminal} {
				if strings.Contains(s, leakPassword) {
					t.Errorf("the password appears on %s: %q", what, s)
				}
			}
			if w := warningLines(run.stderr); len(w) != 0 {
				t.Errorf("prompted run printed warnings %q", w)
			}
		})
	}
}

// A SIGINT or SIGTERM while the prompt reads exits 2 with the interrupted
// error and leaves the terminal's echo on.
func TestPasswordTerminal_SignalDuringPromptRestoresEcho(t *testing.T) {
	bin := buildCLIBinary(t)
	enc := encryptedCopy(t, "userpw", "ownerpw")
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			master, tty := openPTYPair(t)
			var stderr, terminal syncBuffer
			cmd := exec.Command(bin, "dump", "xref", "--password", enc)
			cmd.Env = append(os.Environ(), "PDFDEBUG_NO_UPDATE_CHECK=1")
			cmd.Stdin = pipeHolding(t, pipedStdin)
			cmd.Stdout = io.Discard
			cmd.Stderr = &stderr
			cmd.ExtraFiles = []*os.File{tty}
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 3}
			go func() { _, _ = io.Copy(&terminal, master) }()
			if err := cmd.Start(); err != nil {
				t.Fatalf("start: %v", err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()

			echoOff := func() bool {
				tio, err := unix.IoctlGetTermios(int(tty.Fd()), getTermiosRequest)
				return err == nil && tio.Lflag&unix.ECHO == 0
			}
			if !waitFor(10*time.Second, func() bool { return strings.Contains(terminal.String(), passwordPrompt) && echoOff() }) {
				_ = cmd.Process.Kill()
				t.Fatalf("no prompt with echo off within 10s (%v)\nstderr: %s", <-done, stderr.String())
			}
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatalf("signal: %v", err)
			}
			var err error
			select {
			case err = <-done:
			case <-time.After(10 * time.Second):
				_ = cmd.Process.Kill()
				t.Fatalf("the command did not exit within 10s of %v (%v)\nstderr: %q", sig, <-done, stderr.String())
			}
			var ee *exec.ExitError
			if !errors.As(err, &ee) || ee.ExitCode() != 2 {
				t.Errorf("exit = %v, want 2\nstderr: %s", err, stderr.String())
			}
			if !strings.Contains(stderr.String(), passwordInterrupted) {
				t.Errorf("stderr has no %q:\n%s", passwordInterrupted, stderr.String())
			}
			if echoOff() {
				t.Errorf("the terminal's echo is still off after %v", sig)
			}
		})
	}
}
