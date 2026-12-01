package main

import (
	"errors"
	"flag"
	"io"
	"os"
	"slices"
	"strings"
	"testing"
)

// passwordCommandArgs builds the arguments of one run of name: the flags the
// command needs to get past argument checks, then extra, then the file (twice
// for diff).
func passwordCommandArgs(name string, extra []string, file string) []string {
	args := strings.Fields(name)
	args = append(args, requiredArgs[name]...)
	args = append(args, extra...)
	args = append(args, file)
	if name == "diff" {
		args = append(args, file)
	}
	return args
}

// checkOpened fails when the run stopped at the password, at argument checks
// or at any other error instead of opening the file: a dump command exits 0,
// and validate and diff exit 0 or 1 with a verdict.
func checkOpened(t *testing.T, name string, code int, stderr string) {
	t.Helper()
	verdict := name == "validate" || name == "diff"
	if code != 0 && (!verdict || code != 1) {
		t.Errorf("exit %d, want a successful run\nstderr: %s", code, stderr)
	}
	if e := encryptionError(stderr); e != nil {
		t.Errorf("run did not open the file: %v", e)
	}
	if strings.Contains(stderr, "Usage: pdfdebug ") {
		t.Errorf("run stopped at a usage error:\n%s", stderr)
	}
	if strings.Contains(stderr, "password prompt:") {
		t.Errorf("run stopped at the prompt:\n%s", stderr)
	}
}

// checkEncryptionError fails unless stderr carries the encryption error want.
func checkEncryptionError(t *testing.T, code int, stderr, want string) {
	t.Helper()
	if code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	e := encryptionError(stderr)
	if e == nil || e["error"] != want {
		t.Errorf("encryption error = %v, want %q\nstderr: %s", e, want, stderr)
	}
}

// Every command that opens a PDF takes --password in each of its forms, and
// the file path is never taken as its value.
func TestPasswordFlag_FormsOnEveryCommand(t *testing.T) {
	if len(commandSpecs) != 19 {
		t.Fatalf("commandSpecs has %d commands, want 19", len(commandSpecs))
	}
	enc := encryptedCopy(t, "userpw", "ownerpw")
	for _, spec := range commandSpecs {
		name := spec.name
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(spec.synopsis, "[--password[=VALUE]]") {
				t.Errorf("synopsis %q does not list [--password[=VALUE]]", spec.synopsis)
			}

			t.Run("no flag", func(t *testing.T) {
				_, stderr, code := runDispatch(t, passwordCommandArgs(name, nil, enc)...)
				if name == "validate" {
					if code != 1 || encryptionError(stderr) != nil {
						t.Errorf("exit %d stderr %q, want the encrypted verdict (exit 1, no error object)", code, stderr)
					}
					return
				}
				checkEncryptionError(t, code, stderr, passwordRequiredError)
			})

			for _, form := range []string{"--password=userpw", "-password=userpw"} {
				t.Run(form, func(t *testing.T) {
					ft := &fakeTerminal{terminal: true, input: "unused"}
					installTerminal(t, ft)
					_, stderr, code := runDispatch(t, passwordCommandArgs(name, []string{form}, enc)...)
					checkOpened(t, name, code, stderr)
					if w := warningLines(stderr); !slices.Equal(w, []string{inlinePasswordWarning}) {
						t.Errorf("warnings = %q, want exactly the inline password warning", w)
					}
					if opens, _ := ft.counts(); opens != 0 {
						t.Errorf("inline value opened the terminal %d times", opens)
					}
				})
			}

			for _, form := range []string{"--password=", "--password=true"} {
				t.Run(form, func(t *testing.T) {
					ft := &fakeTerminal{terminal: true, input: "userpw"}
					installTerminal(t, ft)
					_, stderr, code := runDispatch(t, passwordCommandArgs(name, []string{form}, enc)...)
					checkEncryptionError(t, code, stderr, wrongPasswordError)
					if opens, _ := ft.counts(); opens != 0 {
						t.Errorf("%s is a value, but the terminal was opened %d times", form, opens)
					}
					if w := warningLines(stderr); !slices.Equal(w, []string{inlinePasswordWarning}) {
						t.Errorf("warnings = %q, want exactly the inline password warning", w)
					}
				})
			}

			t.Run("bare before the file", func(t *testing.T) {
				ft := &fakeTerminal{terminal: true, input: "userpw"}
				installTerminal(t, ft)
				_, stderr, code := runDispatch(t, passwordCommandArgs(name, []string{"--password"}, enc)...)
				checkOpened(t, name, code, stderr)
				if got := ft.prompts(); got != passwordPrompt+"\n" {
					t.Errorf("terminal got %q, want the prompt %q and a newline", got, passwordPrompt)
				}
				if strings.Contains(stderr, passwordPrompt) {
					t.Errorf("prompt went to stderr:\n%s", stderr)
				}
				if opens, reads := ft.counts(); opens != 1 || reads != 1 {
					t.Errorf("terminal opened %d and read %d times, want once each", opens, reads)
				}
				if w := warningLines(stderr); len(w) != 0 {
					t.Errorf("prompted run printed warnings %q", w)
				}
			})

			t.Run("bare after the file", func(t *testing.T) {
				ft := &fakeTerminal{terminal: true, input: "userpw"}
				installTerminal(t, ft)
				args := append(passwordCommandArgs(name, nil, enc), "--password")
				_, stderr, code := runDispatch(t, args...)
				if code != usageExitCode(name) {
					t.Errorf("exit %d, want the usage code %d", code, usageExitCode(name))
				}
				if !strings.Contains(stderr, "Usage: pdfdebug "+name+" ") {
					t.Errorf("stderr has no usage line:\n%s", stderr)
				}
				if opens, _ := ft.counts(); opens != 0 {
					t.Errorf("terminal opened %d times on a usage error", opens)
				}
			})
		})
	}
}

// A bare --password after a value-taking flag prompts, and one before it does
// not swallow the flag.
func TestPasswordFlag_BareAroundAValueTakingFlag(t *testing.T) {
	enc := encryptedCopy(t, "userpw", "ownerpw")
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"after --ref", []string{"dump", "object", "--ref", "1 0 R", "--password", enc}},
		{"before --ref", []string{"dump", "object", "--password", "--ref", "1 0 R", enc}},
		{"after --profile", []string{"validate", "--profile", "pdfua-1-structural", "--password", enc}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ft := &fakeTerminal{terminal: true, input: "userpw"}
			installTerminal(t, ft)
			_, stderr, code := runDispatch(t, tc.args...)
			checkOpened(t, tc.args[0], code, stderr)
			if opens, reads := ft.counts(); opens != 1 || reads != 1 {
				t.Errorf("terminal opened %d and read %d times, want once each", opens, reads)
			}
		})
	}
}

// On an unencrypted file a password changes nothing but the warning line.
func TestPasswordFlag_UnencryptedOutputUnchanged(t *testing.T) {
	minimal := testdataPath(t, "minimal.pdf")
	for _, spec := range commandSpecs {
		name := spec.name
		t.Run(name, func(t *testing.T) {
			baseOut, baseErr, baseCode := runDispatch(t, passwordCommandArgs(name, nil, minimal)...)
			out, stderr, code := runDispatch(t, passwordCommandArgs(name, []string{"--password=x"}, minimal)...)
			if code != baseCode {
				t.Errorf("exit %d with a password, %d without", code, baseCode)
			}
			if out != baseOut {
				t.Errorf("stdout differs with a password:\nwith:    %q\nwithout: %q", out, baseOut)
			}
			var rest []string
			for _, line := range strings.SplitAfter(stderr, "\n") {
				if strings.Contains(line, inlinePasswordWarning) {
					continue
				}
				rest = append(rest, line)
			}
			if strings.Join(rest, "") != baseErr {
				t.Errorf("stderr differs beyond the warning:\nwith:    %q\nwithout: %q", stderr, baseErr)
			}
		})
	}
}

// The no-flag password-required error is byte-identical on every command but
// validate's pdfa-1b verdict.
func TestPasswordFlag_PasswordRequiredBytesUnchanged(t *testing.T) {
	enc := encryptedCopy(t, "userpw", "ownerpw")
	for _, args := range [][]string{
		{"dump", "xref", "--json", enc},
		{"validate", "--profile", "pdfua-1-structural", "--json", enc},
		{"diff", "--json", enc, enc},
	} {
		_, stderr, code := runDispatch(t, args...)
		if code != 2 || stderr != `{"error":"encrypted PDF: password required"}`+"\n" {
			t.Errorf("%v: exit %d stderr %q, want exit 2 and the single-key password required object", args, code, stderr)
		}
	}
}

// stdinWithBytes replaces os.Stdin with a pipe holding data and returns a
// function that reports what is left in it.
func stdinWithBytes(t *testing.T, data string) func() string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.WriteString(data); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	saved := os.Stdin
	os.Stdin = r
	t.Cleanup(func() { os.Stdin = saved; _ = r.Close() })
	return func() string {
		b, _ := io.ReadAll(r)
		return string(b)
	}
}

// The bare form prompts on the terminal and reads it, never stdin; stdout and
// stderr get no prompt text.
func TestPasswordPrompt_ReadsTheTerminalNotStdin(t *testing.T) {
	enc := encryptedCopy(t, "userpw", "ownerpw")
	left := stdinWithBytes(t, "userpw\n")
	ft := &fakeTerminal{terminal: true, input: "userpw"}
	installTerminal(t, ft)
	stdout, stderr, code := runDispatch(t, "dump", "xref", "--json", "--password", enc)
	if code != 0 {
		t.Fatalf("exit %d, want 0\nstderr: %s", code, stderr)
	}
	if got := ft.prompts(); got != passwordPrompt+"\n" {
		t.Errorf("terminal got %q, want the prompt %q and a newline", got, passwordPrompt)
	}
	if strings.Contains(stdout, passwordPrompt) || strings.Contains(stderr, passwordPrompt) {
		t.Errorf("prompt went to stdout or stderr\nstdout: %s\nstderr: %s", stdout, stderr)
	}
	if _, reads := ft.counts(); reads != 1 {
		t.Errorf("terminal reads = %d, want 1", reads)
	}
	if ft.closes != 1 {
		t.Errorf("terminal closed %d times, want once after the read", ft.closes)
	}
	if got := left(); got != "userpw\n" {
		t.Errorf("stdin left = %q, want the piped bytes untouched", got)
	}
}

// diff takes one password for both sides and prompts once.
func TestPasswordPrompt_DiffPromptsOnce(t *testing.T) {
	left := encryptedCopy(t, "userpw", "ownerpw")
	right := encryptedCopy(t, "userpw", "ownerpw")
	ft := &fakeTerminal{terminal: true, input: "userpw"}
	installTerminal(t, ft)
	_, stderr, code := runDispatch(t, "diff", "--json", "--password", left, right)
	checkOpened(t, "diff", code, stderr)
	if opens, reads := ft.counts(); opens != 1 || reads != 1 {
		t.Errorf("terminal opened %d and read %d times, want once each", opens, reads)
	}
	if n := strings.Count(ft.prompts(), passwordPrompt); n != 1 {
		t.Errorf("prompt printed %d times, want once", n)
	}
}

// With no terminal the bare form is a usage error that names the inline form,
// and nothing is read.
func TestPasswordPrompt_NoTerminalIsAUsageError(t *testing.T) {
	enc := encryptedCopy(t, "userpw", "ownerpw")
	for _, name := range []string{"dump xref", "validate", "diff"} {
		t.Run(name+"/cannot open", func(t *testing.T) {
			opens := countNoTerminal(t)
			_, stderr, code := runDispatch(t, passwordCommandArgs(name, []string{"--password"}, enc)...)
			if code != usageExitCode(name) {
				t.Errorf("exit %d, want the usage code %d", code, usageExitCode(name))
			}
			if !strings.Contains(stderr, noTerminalUsage) {
				t.Errorf("stderr does not name the inline form:\n%s", stderr)
			}
			if *opens != 1 {
				t.Errorf("terminal open attempts = %d, want 1", *opens)
			}
		})
		t.Run(name+"/not a terminal", func(t *testing.T) {
			ft := &fakeTerminal{terminal: false, input: "userpw"}
			installTerminal(t, ft)
			_, stderr, code := runDispatch(t, passwordCommandArgs(name, []string{"--password"}, enc)...)
			if code != usageExitCode(name) {
				t.Errorf("exit %d, want the usage code %d", code, usageExitCode(name))
			}
			if !strings.Contains(stderr, "--password=VALUE") {
				t.Errorf("stderr does not name the inline form:\n%s", stderr)
			}
			if _, reads := ft.counts(); reads != 0 {
				t.Errorf("terminal reads = %d, want none", reads)
			}
		})
	}
}

// The prompt runs after the argument checks: a bad --profile is reported
// without a prompt.
func TestPasswordPrompt_RunsAfterArgumentChecks(t *testing.T) {
	enc := encryptedCopy(t, "userpw", "ownerpw")
	ft := &fakeTerminal{terminal: true, input: "userpw"}
	installTerminal(t, ft)
	_, _, code := runDispatch(t, "validate", "--profile", "nope", "--password", enc)
	if code != 2 {
		t.Errorf("exit %d, want 2", code)
	}
	if opens, _ := ft.counts(); opens != 0 {
		t.Errorf("terminal opened %d times before the profile check failed", opens)
	}
	if ft.prompts() != "" {
		t.Errorf("prompt printed before the profile check: %q", ft.prompts())
	}
}

// An empty line is the explicit empty password; EOF is a prompt error.
func TestPasswordPrompt_EmptyLineAndEOF(t *testing.T) {
	enc := encryptedCopy(t, "userpw", "ownerpw")
	t.Run("empty line", func(t *testing.T) {
		installTerminal(t, &fakeTerminal{terminal: true, input: ""})
		_, stderr, code := runDispatch(t, "dump", "xref", "--password", enc)
		checkEncryptionError(t, code, stderr, wrongPasswordError)
	})
	t.Run("empty line on an owner-only file", func(t *testing.T) {
		ownerOnly := encryptedCopy(t, "", "ownerpw")
		installTerminal(t, &fakeTerminal{terminal: true, input: ""})
		_, stderr, code := runDispatch(t, "dump", "xref", "--password", ownerOnly)
		if code != 0 {
			t.Errorf("exit %d, want 0: the empty password opens an owner-only file\nstderr: %s", code, stderr)
		}
	})
	t.Run("EOF", func(t *testing.T) {
		installTerminal(t, &fakeTerminal{terminal: true, readErr: io.EOF})
		stdout, stderr, code := runDispatch(t, "dump", "xref", "--password", enc)
		if code != 2 {
			t.Errorf("exit %d, want 2", code)
		}
		if stdout != "" {
			t.Errorf("stdout = %q, want empty", stdout)
		}
		var found bool
		for _, m := range stderrObjects(stderr) {
			if m["error"] == "password prompt: no password read" {
				found = true
			}
		}
		if !found {
			t.Errorf("stderr has no prompt error object:\n%s", stderr)
		}
	})
}

// passwordForm reads the last --password among the parsed flags, skips the
// value of a flag that takes one, and does not skip after a bool flag or an
// inline value.
func TestPasswordForm(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		bare bool
	}{
		{"bare", []string{"--password", "f.pdf"}, true},
		{"inline", []string{"--password=pw", "f.pdf"}, false},
		{"single dash bare", []string{"-password", "f.pdf"}, true},
		{"inline then bare", []string{"--password=pw", "--password", "f.pdf"}, true},
		{"bare then inline", []string{"--password", "--password=pw", "f.pdf"}, false},
		{"after a bool flag", []string{"--json", "--password", "f.pdf"}, true},
		{"after an inline value flag", []string{"--ref=1 0 R", "--password", "f.pdf"}, true},
		{"after a separate value flag", []string{"--ref", "1 0 R", "--password", "f.pdf"}, true},
		{"value flag whose value looks like an inline password", []string{"--password", "--ref", "--password=x", "f.pdf"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := flag.NewFlagSet("dump object", flag.ContinueOnError)
			fs.SetOutput(io.Discard)
			fs.Var(&passwordFlag{}, "password", "")
			fs.Bool("json", false, "")
			fs.String("ref", "", "")
			if err := fs.Parse(tc.args); err != nil {
				t.Fatalf("parse %q: %v", tc.args, err)
			}
			if got := passwordForm(fs, tc.args); got != tc.bare {
				t.Errorf("passwordForm(%q) = %v, want %v", tc.args, got, tc.bare)
			}
		})
	}
}

// diff tries a side the password does not open with the empty password, so a
// file with no user password diffs against one the password opens.
func TestPasswordFlag_DiffFallsBackToTheEmptyPassword(t *testing.T) {
	enc := encryptedCopy(t, "userpw", "ownerpw")
	noUserPW := encryptedCopy(t, "", "other-owner")
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"right side", []string{"diff", "--password=userpw", enc, noUserPW}},
		{"left side", []string{"diff", "--password=userpw", noUserPW, enc}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, code := runDispatch(t, tc.args...)
			checkOpened(t, "diff", code, stderr)
		})
	}
}

// A prompt that cannot be written (as with a write to the Windows console
// input buffer) is a usage error, not a silent read.
func TestPasswordPrompt_UnwritablePromptIsAUsageError(t *testing.T) {
	enc := encryptedCopy(t, "userpw", "ownerpw")
	ft := &fakeTerminal{terminal: true, input: "userpw", writeErr: errors.New("the handle is invalid")}
	installTerminal(t, ft)
	_, stderr, code := runDispatch(t, "dump", "xref", "--json", "--password", enc)
	if code != usageExitCode("dump xref") {
		t.Errorf("exit %d, want the usage code %d", code, usageExitCode("dump xref"))
	}
	if !strings.Contains(stderr, noTerminalUsage) {
		t.Errorf("stderr does not name the inline form:\n%s", stderr)
	}
	if _, reads := ft.counts(); reads != 0 {
		t.Errorf("terminal reads = %d, want none", reads)
	}
	if ft.closes != 1 {
		t.Errorf("terminal closed %d times, want once", ft.closes)
	}
}
