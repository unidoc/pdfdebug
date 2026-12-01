package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/term"

	"unidoc-pdf-debugger/internal/pdfcore"
)

const (
	passwordPromptText   = "Enter PDF password: "
	passwordWarningText  = "a password on the command line can be seen by other users; use --password with no value to be prompted"
	passwordNoTerminal   = "--password needs a terminal to prompt; pass the password as --password=VALUE"
	passwordNotReadError = "password prompt: no password read"
	passwordInterrupted  = "password prompt: interrupted"
)

// passwordTerminal is the terminal the password prompt writes to and reads
// from.
type passwordTerminal interface {
	// IsTerminal reports whether the handle is a terminal.
	IsTerminal() bool
	// Write writes the prompt text to the terminal.
	Write(p []byte) (int, error)
	// ReadPassword reads one line with echo off and returns it without the
	// line ending.
	ReadPassword() ([]byte, error)
	// Close releases the handle.
	Close() error
}

// openPasswordTerminal opens the terminal the prompt reads from. Tests
// replace it.
var openPasswordTerminal = openTerminalDevice

// errPromptInterrupted reports an interrupt during the password read.
var errPromptInterrupted = errors.New("interrupted")

// deviceTerminal is the terminal device the password is read from, and the
// device the prompt is written to (the same file on Unix, CONOUT$ on Windows).
type deviceTerminal struct {
	f   *os.File
	out *os.File
	// abandoned is set when an interrupt ended ReadPassword while its read
	// was still blocked on the device.
	abandoned bool
}

// openTerminalDevice opens the controlling terminal (/dev/tty, or CONIN$ on
// Windows) read-write, never stdin, and on Windows CONOUT$ for the prompt.
func openTerminalDevice() (passwordTerminal, error) {
	f, err := os.OpenFile(terminalDevice, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	if terminalOutputDevice == terminalDevice {
		return &deviceTerminal{f: f, out: f}, nil
	}
	out, err := os.OpenFile(terminalOutputDevice, os.O_WRONLY, 0)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return &deviceTerminal{f: f, out: out}, nil
}

// IsTerminal reports whether the device is a terminal.
func (d *deviceTerminal) IsTerminal() bool {
	return term.IsTerminal(int(d.f.Fd()))
}

// Write writes p to the prompt's output device.
func (d *deviceTerminal) Write(p []byte) (int, error) {
	return d.out.Write(p)
}

// ReadPassword reads a line with echo off. An interrupt or SIGTERM during the
// read restores the terminal state saved before it and returns
// errPromptInterrupted.
func (d *deviceTerminal) ReadPassword() ([]byte, error) {
	fd := int(d.f.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return nil, err
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(interrupt)

	type result struct {
		b   []byte
		err error
	}
	done := make(chan result, 1)
	go func() {
		b, err := term.ReadPassword(fd)
		done <- result{b, err}
	}()
	select {
	case r := <-done:
		return r.b, r.err
	case <-interrupt:
		_ = term.Restore(fd, state)
		d.abandoned = true
		return nil, errPromptInterrupted
	}
}

// Close closes the devices. After an interrupted read it leaves the input
// device open: the read is still blocked on it, a close would block until that
// read returns on darwin, and the process exits right after.
func (d *deviceTerminal) Close() error {
	if d.out != d.f {
		_ = d.out.Close()
	}
	if d.abandoned {
		return nil
	}
	return d.f.Close()
}

// passwordFlag is the --password flag. It is a boolean flag, so a bare
// --password never takes the next argument as its value; Go's flag package
// sets it to "true" for the bare form and for --password=true alike, and
// passwordForm tells them apart from the arguments.
type passwordFlag struct {
	set   bool
	value string
}

// String returns nothing, so the value never reaches flag output.
func (p *passwordFlag) String() string { return "" }

// Set records the value.
func (p *passwordFlag) Set(s string) error {
	p.set, p.value = true, s
	return nil
}

// IsBoolFlag makes --password valid without a value.
func (p *passwordFlag) IsBoolFlag() bool { return true }

// runPasswordState is this run's --password: registered with the command's
// flag set, resolved on the first open of the run and kept for the others.
type runPasswordState struct {
	fs   *flag.FlagSet
	args []string
	flag *passwordFlag

	resolved bool
	password string
	supplied bool
	code     int
}

// runPassword is the --password of the current run. dispatch resets it.
var runPassword runPasswordState

// addPasswordFlag registers --password on fs, which parses args, and makes it
// this run's password flag.
func addPasswordFlag(fs *flag.FlagSet, args []string) {
	p := &passwordFlag{}
	fs.Var(p, "password", "Password for an encrypted PDF; with no value, prompt for it on the terminal")
	runPassword = runPasswordState{fs: fs, args: args, flag: p}
}

// passwordForm reports whether the last --password among the arguments fs
// consumed was written bare. It walks the consumed prefix token by token,
// stops at "--", and skips the value of a flag that takes one.
func passwordForm(fs *flag.FlagSet, args []string) (bare bool) {
	consumed := args[:len(args)-fs.NArg()]
	for i := 0; i < len(consumed); i++ {
		tok := consumed[i]
		if tok == "--" {
			break
		}
		name := strings.TrimLeft(tok, "-")
		hasValue := strings.Contains(name, "=")
		if hasValue {
			name = name[:strings.Index(name, "=")]
		}
		if name == "password" {
			bare = !hasValue
			continue
		}
		if f := fs.Lookup(name); f != nil && !hasValue {
			if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); !ok || !bf.IsBoolFlag() {
				i++
			}
		}
	}
	return bare
}

// passwordUsageCode is the usage-error exit code of the command fs parses.
func passwordUsageCode(fs *flag.FlagSet) int {
	if fs.Name() == "validate" || fs.Name() == "diff" {
		return 2
	}
	return 1
}

// resolve returns the password for this run's opens and whether one was
// supplied. The first call does the work: an inline value prints the warning,
// and a bare --password prompts on the terminal. A non-zero code is the exit
// code of a failure already written to stderr. Later calls return the first
// call's result.
func (r *runPasswordState) resolve() (password string, supplied bool, code int) {
	if r.resolved {
		return r.password, r.supplied, r.code
	}
	r.resolved = true
	if r.flag == nil || !r.flag.set {
		return "", false, 0
	}
	if !passwordForm(r.fs, r.args) {
		writeJSONWarning(os.Stderr, passwordWarningText)
		r.password, r.supplied = r.flag.value, true
		return r.password, r.supplied, 0
	}
	r.password, r.code = promptPassword(r.fs)
	r.supplied = r.code == 0
	return r.password, r.supplied, r.code
}

// promptPassword prompts on the terminal and reads the password from it with
// echo off, so stderr carries only the JSON lines. With no terminal it writes the usage error for the
// command fs parses and reads nothing.
func promptPassword(fs *flag.FlagSet) (string, int) {
	tty, err := openPasswordTerminal()
	if err == nil && !tty.IsTerminal() {
		_ = tty.Close()
		err = errors.New("not a terminal")
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, passwordNoTerminal)
		fmt.Fprintln(os.Stderr, usageLine(fs.Name()))
		return "", passwordUsageCode(fs)
	}
	// A prompt that cannot be shown must not leave the user at a silent read.
	if _, err := io.WriteString(tty, passwordPromptText); err != nil {
		_ = tty.Close()
		fmt.Fprintln(os.Stderr, passwordNoTerminal)
		fmt.Fprintln(os.Stderr, usageLine(fs.Name()))
		return "", passwordUsageCode(fs)
	}
	b, err := tty.ReadPassword()
	_, _ = io.WriteString(tty, "\n")
	_ = tty.Close()
	switch {
	case errors.Is(err, errPromptInterrupted):
		writeJSONError(os.Stderr, passwordInterrupted)
		return "", 2
	case err != nil:
		writeJSONError(os.Stderr, passwordNotReadError)
		return "", 2
	}
	return string(b), 0
}

// openWithRunPassword opens filePath in ins under tabID with this run's
// password: Open when none was supplied, OpenWithPassword otherwise. With
// emptyFallback, a file the supplied password does not open is tried with the
// empty password before the wrong-password error is returned. A non-zero code
// is the exit code of a password failure already written to stderr.
func openWithRunPassword(ins *pdfcore.Inspector, tabID, filePath string, emptyFallback bool) (info *pdfcore.DocumentInfo, code int, err error) {
	password, supplied, code := runPassword.resolve()
	if code != 0 {
		return nil, code, nil
	}
	if !supplied {
		info, err = ins.Open(tabID, filePath)
		return info, 0, err
	}
	info, err = ins.OpenWithPassword(tabID, filePath, password)
	if emptyFallback && errors.Is(err, pdfcore.ErrWrongPassword) {
		if emptyInfo, emptyErr := ins.Open(tabID, filePath); emptyErr == nil {
			return emptyInfo, 0, nil
		}
	}
	return info, 0, err
}
