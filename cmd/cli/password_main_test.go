package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	pdfcpu_api "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// The password prompt seam the CLI provides: openPasswordTerminal opens the
// terminal device (/dev/tty or CONIN$) and returns a passwordTerminal with
// IsTerminal, ReadPassword (echo off) and Close.

var errNoTestTerminal = errors.New("no terminal in tests")

// TestMain makes every test in the package see no terminal, so no test opens
// the real /dev/tty or CONIN$ and a run from a terminal never waits for input.
func TestMain(m *testing.M) {
	openPasswordTerminal = func() (passwordTerminal, error) { return nil, errNoTestTerminal }
	os.Exit(m.Run())
}

// fakeTerminal is a passwordTerminal that answers ReadPassword with input and
// records every call and what was written to it.
type fakeTerminal struct {
	mu       sync.Mutex
	written  strings.Builder
	terminal bool
	input    string
	readErr  error
	writeErr error
	opens    int
	reads    int
	closes   int
}

func (f *fakeTerminal) IsTerminal() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.terminal
}

func (f *fakeTerminal) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.writeErr != nil {
		return 0, f.writeErr
	}
	return f.written.Write(p)
}

// prompts returns what the prompt wrote to the terminal.
func (f *fakeTerminal) prompts() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.written.String()
}

func (f *fakeTerminal) ReadPassword() ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.readErr != nil {
		return nil, f.readErr
	}
	return []byte(f.input), nil
}

func (f *fakeTerminal) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closes++
	return nil
}

func (f *fakeTerminal) counts() (opens, reads int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opens, f.reads
}

// installTerminal makes the prompt open ft for the length of the test.
func installTerminal(t *testing.T, ft *fakeTerminal) {
	t.Helper()
	prev := openPasswordTerminal
	openPasswordTerminal = func() (passwordTerminal, error) {
		ft.mu.Lock()
		ft.opens++
		ft.mu.Unlock()
		return ft, nil
	}
	t.Cleanup(func() { openPasswordTerminal = prev })
}

// countNoTerminal keeps the no-terminal opener and counts its calls.
func countNoTerminal(t *testing.T) *int {
	t.Helper()
	prev := openPasswordTerminal
	var n int
	openPasswordTerminal = func() (passwordTerminal, error) {
		n++
		return nil, errNoTestTerminal
	}
	t.Cleanup(func() { openPasswordTerminal = prev })
	return &n
}

// runDispatch runs one CLI invocation in process and returns stdout, stderr
// and the exit code.
func runDispatch(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	var code int
	var stdout string
	stderr := captureStderr(t, func() {
		stdout = captureStdout(t, func() {
			code = dispatch(append([]string{"pdfdebug"}, args...))
		})
	})
	return stdout, stderr, code
}

// encryptedCopy writes content-stream.pdf encrypted with AES-256 and the given
// passwords into a temporary directory and returns its path.
func encryptedCopy(t *testing.T, userPW, ownerPW string) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "encrypted.pdf")
	conf := pdfcpu_model.NewAESConfiguration(userPW, ownerPW, 256)
	if err := pdfcpu_api.EncryptFile(context.Background(), testdataPath(t, "content-stream.pdf"), out, conf); err != nil {
		t.Fatalf("encrypt content-stream.pdf: %v", err)
	}
	return out
}

// pubSecFile writes a PDF 1.7 file whose /Encrypt dictionary names the
// public-key security handler into a temporary directory.
func pubSecFile(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /Filter /Adobe.PubSec /SubFilter /adbe.pkcs7.s5 /V 4 /R 4 /Length 128 >>",
	}
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R /Encrypt 4 0 R /ID [<0123456789ABCDEF0123456789ABCDEF> <0123456789ABCDEF0123456789ABCDEF>] >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	p := filepath.Join(t.TempDir(), "pubsec.pdf")
	if err := os.WriteFile(p, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// encryptionFixturePath returns a file in testdata/encryption, failing when it
// is missing.
func encryptionFixturePath(t *testing.T, name string) string {
	t.Helper()
	p := testdataPath(t, filepath.Join("encryption", name))
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture testdata/encryption/%s is required: %v", name, err)
	}
	return p
}

const (
	passwordRequiredError = "encrypted PDF: password required"
	wrongPasswordError    = "encrypted PDF: wrong password"
	unsupportedError      = "encrypted PDF: unsupported security handler"
	inlinePasswordWarning = "a password on the command line can be seen by other users; use --password with no value to be prompted"
	passwordPrompt        = "Enter PDF password: "
	noTerminalUsage       = "--password needs a terminal to prompt; pass the password as --password=VALUE"
)

// stderrObjects decodes every JSON object line of stderr; other lines (usage
// text) are skipped.
func stderrObjects(stderr string) []map[string]string {
	var out []map[string]string
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var m map[string]string
		if json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

// warningLines returns the warning texts written to stderr.
func warningLines(stderr string) []string {
	var out []string
	for _, m := range stderrObjects(stderr) {
		if w, ok := m["warning"]; ok {
			out = append(out, w)
		}
	}
	return out
}

// encryptionError returns the first stderr error object whose error text
// starts with "encrypted PDF", or nil.
func encryptionError(stderr string) map[string]string {
	for _, m := range stderrObjects(stderr) {
		if strings.HasPrefix(m["error"], "encrypted PDF") {
			return m
		}
	}
	return nil
}

// usageExitCode is the exit code a command uses for a usage error.
func usageExitCode(name string) int {
	if name == "validate" || name == "diff" {
		return 2
	}
	return 1
}
