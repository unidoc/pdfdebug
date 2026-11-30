package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// decodeStrict unmarshals s into v, rejecting fields v does not have.
func decodeStrict(t *testing.T, what, s string, v any) {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Errorf("%s: stdout does not unmarshal into its type: %v\n%s", what, err, s)
	}
}

// With a password, stdout keeps each command's JSON shape.
func TestPasswordOutput_JSONShapeUnchanged(t *testing.T) {
	r6 := encryptionFixturePath(t, "aes-256-r6-user-owner.pdf")
	t.Run("dump xref", func(t *testing.T) {
		stdout, stderr, code := runDispatch(t, "dump", "xref", "--json", "--password=userpw", r6)
		if code != 0 {
			t.Fatalf("exit %d\nstderr: %s", code, stderr)
		}
		var v pdfcore.XRefTable
		decodeStrict(t, "dump xref", stdout, &v)
	})
	t.Run("dump tree", func(t *testing.T) {
		stdout, stderr, code := runDispatch(t, "dump", "tree", "--json", "--depth", "1", "--password=userpw", r6)
		if code != 0 {
			t.Fatalf("exit %d\nstderr: %s", code, stderr)
		}
		var v treeNodeOutput
		decodeStrict(t, "dump tree", stdout, &v)
	})
	t.Run("validate", func(t *testing.T) {
		stdout, stderr, code := runDispatch(t, "validate", "--json", "--password=userpw", r6)
		if code != 1 {
			t.Fatalf("exit %d, want 1\nstderr: %s", code, stderr)
		}
		var v pdfcore.ValidationResult
		decodeStrict(t, "validate", stdout, &v)
	})
	t.Run("diff", func(t *testing.T) {
		stdout, stderr, code := runDispatch(t, "diff", "--json", "--password=userpw", r6, testdataPath(t, "content-stream.pdf"))
		if code != 0 && code != 1 {
			t.Fatalf("exit %d\nstderr: %s", code, stderr)
		}
		var v pdfcore.DiffResult
		decodeStrict(t, "diff", stdout, &v)
	})
}

// openErrorOf returns the one open error object on stderr, typed.
func openErrorOf(t *testing.T, stderr string) (openErrorJSON, map[string]json.RawMessage) {
	t.Helper()
	var line string
	for _, l := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(l, `{"error"`) {
			line = l
		}
	}
	if line == "" {
		t.Fatalf("stderr has no error object:\n%s", stderr)
	}
	var e openErrorJSON
	if err := json.Unmarshal([]byte(line), &e); err != nil {
		t.Fatalf("error object: %v\n%s", err, line)
	}
	var keys map[string]json.RawMessage
	_ = json.Unmarshal([]byte(line), &keys)
	return e, keys
}

// The three encryption errors keep their texts; only diff names the file, and
// only for wrong password and unsupported handler.
func TestPasswordOutput_EncryptionErrorObjects(t *testing.T) {
	r6 := encryptionFixturePath(t, "aes-256-r6-user-owner.pdf")
	pubsec := pubSecFile(t)
	minimal := testdataPath(t, "minimal.pdf")
	for _, tc := range []struct {
		name     string
		args     []string
		want     string
		file     string
		detail   bool
		keyCount int
	}{
		{"dump xref password required", []string{"dump", "xref", "--json", r6}, passwordRequiredError, "", false, 1},
		{"dump xref wrong password", []string{"dump", "xref", "--json", "--password=nope", r6}, wrongPasswordError, "", false, 1},
		{"dump xref unsupported", []string{"dump", "xref", "--json", pubsec}, unsupportedError, "", true, 2},
		{"validate password required", []string{"validate", "--profile", "pdfua-1-structural", "--json", r6}, passwordRequiredError, "", false, 1},
		{"validate wrong password", []string{"validate", "--profile", "pdfua-1-structural", "--json", "--password=nope", r6}, wrongPasswordError, "", false, 1},
		{"validate unsupported", []string{"validate", "--profile", "pdfua-1-structural", "--json", pubsec}, unsupportedError, "", true, 2},
		{"diff password required", []string{"diff", "--json", minimal, r6}, passwordRequiredError, "", false, 1},
		{"diff wrong password right", []string{"diff", "--json", "--password=nope", minimal, r6}, wrongPasswordError, r6, false, 2},
		{"diff wrong password left", []string{"diff", "--json", "--password=nope", r6, minimal}, wrongPasswordError, r6, false, 2},
		{"diff unsupported", []string{"diff", "--json", minimal, pubsec}, unsupportedError, pubsec, true, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, stderr, code := runDispatch(t, tc.args...)
			if code != 2 {
				t.Errorf("exit %d, want 2", code)
			}
			e, keys := openErrorOf(t, stderr)
			if e.Error != tc.want {
				t.Errorf("error = %q, want %q", e.Error, tc.want)
			}
			if e.File != tc.file {
				t.Errorf("file = %q, want %q", e.File, tc.file)
			}
			if tc.detail && !strings.Contains(e.Detail, "Adobe.PubSec") {
				t.Errorf("detail = %q, want pdfcpu's reason naming Adobe.PubSec", e.Detail)
			}
			if len(keys) != tc.keyCount {
				t.Errorf("keys = %v, want %d", keys, tc.keyCount)
			}
		})
	}
}

// validateProblems returns the rule IDs of the problems in validate's JSON.
func validateProblems(t *testing.T, stdout string) []string {
	t.Helper()
	var res pdfcore.ValidationResult
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("validate stdout: %v\n%s", err, stdout)
	}
	var ids []string
	for _, p := range res.Problems {
		ids = append(ids, p.RuleID)
	}
	return ids
}

// validate with a password: pdfcpu gets its verdict, pdfa-1b fails on the
// in-run encryption rule, and the reconciliation covers password required and
// unsupported handlers only.
func TestPasswordOutput_Validate(t *testing.T) {
	r6 := encryptionFixturePath(t, "aes-256-r6-user-owner.pdf")
	pubsec := pubSecFile(t)

	t.Run("pdfcpu with password", func(t *testing.T) {
		stdout, stderr, code := runDispatch(t, "validate", "--profile", "pdfcpu", "--json", "--password=userpw", r6)
		if code != 0 && code != 1 {
			t.Fatalf("exit %d, want a verdict\nstderr: %s", code, stderr)
		}
		if strings.Contains(stdout, "pdfcpu could not parse") {
			t.Errorf("pdfcpu check degraded on a password-opened file:\n%s", stdout)
		}
	})
	t.Run("pdfa-1b with password", func(t *testing.T) {
		stdout, stderr, code := runDispatch(t, "validate", "--json", "--password=userpw", r6)
		if code != 1 {
			t.Fatalf("exit %d, want 1\nstderr: %s", code, stderr)
		}
		ids := validateProblems(t, stdout)
		if !slices.Contains(ids, "no-encryption") {
			t.Errorf("problems %v, want no-encryption", ids)
		}
		var res pdfcore.ValidationResult
		_ = json.Unmarshal([]byte(stdout), &res)
		if strings.Contains(res.Scope, "could not be opened") {
			t.Errorf("scope %q: the run should have happened in full", res.Scope)
		}
	})
	t.Run("pdfa-1b without password", func(t *testing.T) {
		stdout, _, code := runDispatch(t, "validate", "--json", r6)
		if code != 1 {
			t.Fatalf("exit %d, want 1", code)
		}
		want, _ := json.Marshal(pdfcore.EncryptedResult())
		if strings.TrimSpace(stdout) != string(want) {
			t.Errorf("stdout = %s, want the encrypted result %s", stdout, want)
		}
	})
	t.Run("pdfa-1b wrong password", func(t *testing.T) {
		_, stderr, code := runDispatch(t, "validate", "--json", "--password=nope", r6)
		checkEncryptionError(t, code, stderr, wrongPasswordError)
	})
	t.Run("pdfa-1b unsupported handler", func(t *testing.T) {
		stdout, stderr, code := runDispatch(t, "validate", "--json", pubsec)
		if code != 1 {
			t.Fatalf("exit %d, want 1 through the encrypted result\nstderr: %s", code, stderr)
		}
		if ids := validateProblems(t, stdout); !slices.Equal(ids, []string{"no-encryption"}) {
			t.Errorf("problems %v, want [no-encryption]", ids)
		}
	})
	for _, profile := range []string{"pdfua-1-structural", "pdfcpu"} {
		t.Run(profile+" unsupported handler", func(t *testing.T) {
			_, stderr, code := runDispatch(t, "validate", "--profile", profile, "--json", pubsec)
			checkEncryptionError(t, code, stderr, unsupportedError)
		})
	}
}

// leakPassword is a value that appears nowhere in pdfdebug's output unless the
// password leaks.
const leakPassword = "Zq7-leak-check-9x"

// The password never appears on stdout or stderr, inline runs print exactly
// one warning, and every run goes through the built binary.
func TestPasswordOutput_NeverLeaksThePassword(t *testing.T) {
	bin := buildCLIBinary(t)
	opens := encryptedCopy(t, leakPassword, "ownerpw")
	other := encryptedCopy(t, "userpw", "ownerpw")
	minimal := testdataPath(t, "minimal.pdf")
	inline := "--password=" + leakPassword
	for _, tc := range []struct {
		name string
		args []string
		code int
	}{
		{"dump xref json opens", []string{"dump", "xref", "--json", inline, opens}, 0},
		{"dump xref plain opens", []string{"dump", "xref", inline, opens}, 0},
		{"dump xref json wrong", []string{"dump", "xref", "--json", inline, other}, 2},
		{"dump xref plain wrong", []string{"dump", "xref", inline, other}, 2},
		{"dump tree plain opens", []string{"dump", "tree", "--depth", "1", inline, opens}, 0},
		{"validate json opens", []string{"validate", "--json", inline, opens}, 1},
		{"validate plain wrong", []string{"validate", inline, other}, 2},
		{"diff json wrong", []string{"diff", "--json", inline, minimal, other}, 2},
		{"diff plain opens", []string{"diff", inline, opens, minimal}, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stdout, stderr, code := runBin(t, bin, tc.args...)
			if code != tc.code {
				t.Errorf("exit %d, want %d\nstderr: %s", code, tc.code, stderr)
			}
			if strings.Contains(stdout, leakPassword) || strings.Contains(stderr, leakPassword) {
				t.Errorf("the password appears in the output\nstdout: %s\nstderr: %s", stdout, stderr)
			}
			if w := warningLines(stderr); !slices.Equal(w, []string{inlinePasswordWarning}) {
				t.Errorf("warnings = %q, want exactly the inline password warning", w)
			}
		})
	}
	t.Run("usage text", func(t *testing.T) {
		stdout, stderr, _ := runBin(t, bin, "dump", "xref", opens, inline)
		if strings.Contains(stdout+stderr, leakPassword) {
			t.Errorf("the password appears in the usage error:\n%s", stderr)
		}
	})
	if bytes.Contains([]byte(usageText(t)), []byte(leakPassword)) {
		t.Error("help text carries the password")
	}
}
