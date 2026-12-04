package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// plainValue returns the value of the plain-text row whose label, after
// leading spaces, is label followed by a colon.
func plainValue(out, label string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(strings.TrimLeft(line, " "), label+":")
		if ok {
			return strings.TrimSpace(rest), true
		}
	}
	return "", false
}

// checkRows fails for every label whose row is missing or has another value.
func checkRows(t *testing.T, out string, rows [][2]string) {
	t.Helper()
	for _, r := range rows {
		got, ok := plainValue(out, r[0])
		if !ok {
			t.Errorf("no %q row in:\n%s", r[0], out)
			continue
		}
		if got != r[1] {
			t.Errorf("%s = %q, want %q", r[0], got, r[1])
		}
	}
}

// checkASCII fails when out has a byte outside printable ASCII and newline.
func checkASCII(t *testing.T, out string) {
	t.Helper()
	for i := 0; i < len(out); i++ {
		if c := out[i]; c != '\n' && (c < 0x20 || c > 0x7e) {
			t.Fatalf("plain text has non-ASCII byte 0x%02x at %d:\n%s", c, i, out)
		}
	}
}

func TestEncryptionDump_CommandSpec(t *testing.T) {
	names := make([]string, len(commandSpecs))
	for i, s := range commandSpecs {
		names[i] = s.name
	}
	if len(commandSpecs) != 20 {
		t.Errorf("commandSpecs has %d commands, want 20", len(commandSpecs))
	}
	i := slices.Index(names, "dump encryption")
	if i < 0 {
		t.Fatalf("commandSpecs has no dump encryption: %v", names)
	}
	if i == 0 || names[i-1] != "dump metadata" {
		t.Errorf("dump encryption is not right after dump metadata: %v", names)
	}
	if got, want := commandSpecs[i].synopsis, "[--json] [--pretty] [--password[=VALUE]] <file>"; got != want {
		t.Errorf("synopsis = %q, want %q", got, want)
	}
	if _, ok := requiredArgs["dump encryption"]; ok {
		t.Error("dump encryption has a requiredArgs entry; it needs none")
	}
	var help bytes.Buffer
	printUsage(&help)
	if !strings.Contains(help.String(), "pdfdebug dump encryption file.pdf") {
		t.Error("help Examples block has no `pdfdebug dump encryption file.pdf` line")
	}
	meta := strings.Index(help.String(), "pdfdebug dump metadata file.pdf")
	enc := strings.Index(help.String(), "pdfdebug dump encryption file.pdf")
	if meta < 0 || enc < meta {
		t.Error("the dump encryption example does not follow the dump metadata example")
	}
}

func TestEncryptionDump_PlainTextUserPassword(t *testing.T) {
	stdout, stderr, code := runDispatch(t, "dump", "encryption", "--password=userpw", encryptionFixturePath(t, "aes-256-r6-user-owner.pdf"))
	if code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr)
	}
	if w := warningLines(stderr); !slices.Equal(w, []string{inlinePasswordWarning}) {
		t.Errorf("stderr warnings = %q, want only the inline password warning", w)
	}
	checkASCII(t, stdout)
	checkRows(t, stdout, [][2]string{
		{"Encrypted", "yes"},
		{"Object", "5 0 R"},
		{"Filter", "Standard"},
		{"V", "5"},
		{"R", "6"},
		{"Length", "256"},
		{"Crypt filters", ""},
		{"StdCF", "CFM AESV3, AuthEvent DocOpen, Length 32"},
		{"StmF", "StdCF"},
		{"StrF", "StdCF"},
		{"Stream method", "AESV3"},
		{"String method", "AESV3"},
		{"File method", "AESV3"},
		{"EncryptMetadata", "true"},
		{"P", "-4 (0xFFFFFFFC)"},
		{"Permissions", ""},
		{"print (bit 3)", "allowed"},
		{"modify (bit 4)", "allowed"},
		{"copy (bit 5)", "allowed"},
		{"annotate (bit 6)", "allowed"},
		{"fill forms (bit 9)", "allowed"},
		{"extract for accessibility (bit 10)", "allowed"},
		{"assemble (bit 11)", "allowed"},
		{"high-quality print (bits 3, 12)", "allowed"},
		{"Authenticated as", "user password"},
	})
	for _, absent := range []string{"SubFilter", "EFF", "Warning"} {
		if _, ok := plainValue(stdout, absent); ok {
			t.Errorf("plain text has a %s row for an absent entry", absent)
		}
	}
	if strings.Contains(stdout, "userpw") || strings.Contains(stdout, "ownerpw") {
		t.Errorf("plain text carries a password:\n%s", stdout)
	}
}

func TestEncryptionDump_PlainTextEmptyOwner(t *testing.T) {
	stdout, stderr, code := runDispatch(t, "dump", "encryption", encryptionFixturePath(t, "aes-256-r6-empty-owner.pdf"))
	if code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
	checkRows(t, stdout, [][2]string{{"Authenticated as", "owner password (empty)"}})
}

func TestEncryptionDump_PlainTextR2Labels(t *testing.T) {
	stdout, stderr, code := runDispatch(t, "dump", "encryption", "--password=userpw", encryptionFixturePath(t, "rc4-40-user-owner.pdf"))
	if code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr)
	}
	checkASCII(t, stdout)
	checkRows(t, stdout, [][2]string{
		{"V", "1"},
		{"R", "2"},
		{"Stream method", "RC4"},
		{"String method", "RC4"},
		{"File method", "RC4"},
		{"P", "-3901 (0xFFFFF0C3)"},
		{"print (bit 3)", "denied"},
		{"modify (bit 4)", "denied"},
		{"copy (bit 5)", "denied"},
		{"annotate (bit 6)", "denied"},
		{"fill forms (bit 6)", "denied"},
		{"extract for accessibility (bit 5)", "denied"},
		{"assemble (bit 4)", "denied"},
		{"high-quality print (bit 3)", "denied"},
		{"Authenticated as", "user password"},
	})
	for _, absent := range []string{"Length", "Crypt filters", "StmF", "StrF", "fill forms (bit 9)"} {
		if _, ok := plainValue(stdout, absent); ok {
			t.Errorf("plain text has a %s row, want none on this V1 file", absent)
		}
	}
}

func TestEncryptionDump_PlainTextRestricted(t *testing.T) {
	stdout, stderr, code := runDispatch(t, "dump", "encryption", "--password=userpw", testdataPath(t, "encryption-summary/aes-256-r6-restricted.pdf"))
	if code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr)
	}
	checkRows(t, stdout, [][2]string{
		{"EncryptMetadata", "false"},
		{"P", "-2108 (0xFFFFF7C4)"},
		{"print (bit 3)", "allowed"},
		{"copy (bit 5)", "denied"},
		{"fill forms (bit 9)", "allowed"},
		{"high-quality print (bits 3, 12)", "denied"},
	})
}

func TestEncryptionDump_JSON(t *testing.T) {
	stdout, stderr, code := runDispatch(t, "dump", "encryption", "--json", "--password=userpw", encryptionFixturePath(t, "aes-256-r6-user-owner.pdf"))
	if code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr)
	}
	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.DisallowUnknownFields()
	var s pdfcore.EncryptionSummary
	if err := dec.Decode(&s); err != nil {
		t.Fatalf("--json output is not an EncryptionSummary: %v\n%s", err, stdout)
	}
	if !s.Encrypted || s.Object != "5 0 R" || s.V != 5 || s.R != 6 || s.StreamMethod != "AESV3" || s.AuthenticatedAs != "user" {
		t.Errorf("summary = %+v", s)
	}
	if s.P == nil || *s.P != -4 || s.Permissions == nil || !s.Permissions.PrintHighQuality {
		t.Errorf("p %v permissions %+v, want -4 and all allowed", s.P, s.Permissions)
	}
	if s.EmptyPassword == nil || *s.EmptyPassword {
		t.Errorf("emptyPassword = %v, want false", s.EmptyPassword)
	}
	if strings.Contains(stdout, "\n  ") {
		t.Errorf("--json without --pretty is indented:\n%s", stdout)
	}
	if strings.Contains(stdout, "userpw") {
		t.Error("JSON carries the password")
	}
}

func TestEncryptionDump_Pretty(t *testing.T) {
	stdout, stderr, code := runDispatch(t, "dump", "encryption", "--json", "--pretty", "--password=userpw", encryptionFixturePath(t, "aes-256-r6-user-owner.pdf"))
	if code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr)
	}
	if !strings.Contains(stdout, "\n  \"encrypted\": true") {
		t.Errorf("--pretty output is not indented:\n%s", stdout)
	}
	var s pdfcore.EncryptionSummary
	if err := json.Unmarshal([]byte(stdout), &s); err != nil || !s.Encrypted {
		t.Errorf("--pretty output does not decode to an encrypted summary: %v", err)
	}
}

func TestEncryptionDump_Unencrypted(t *testing.T) {
	path := testdataPath(t, "minimal.pdf")
	stdout, stderr, code := runDispatch(t, "dump", "encryption", path)
	if code != 0 || strings.TrimSpace(stdout) != "not encrypted" {
		t.Errorf("plain: exit %d stdout %q stderr %q, want exit 0 and `not encrypted`", code, stdout, stderr)
	}
	stdout, stderr, code = runDispatch(t, "dump", "encryption", "--json", path)
	if code != 0 || strings.TrimSpace(stdout) != `{"encrypted":false}` {
		t.Errorf("--json: exit %d stdout %q stderr %q, want exit 0 and {\"encrypted\":false}", code, stdout, stderr)
	}
}

func TestEncryptionDump_OpenErrors(t *testing.T) {
	r6 := encryptionFixturePath(t, "aes-256-r6-user-owner.pdf")

	stdout, stderr, code := runDispatch(t, "dump", "encryption", r6)
	checkEncryptionError(t, code, stderr, passwordRequiredError)
	if stdout != "" {
		t.Errorf("password required printed to stdout: %q", stdout)
	}

	stdout, stderr, code = runDispatch(t, "dump", "encryption", "--password=nope", r6)
	checkEncryptionError(t, code, stderr, wrongPasswordError)
	if stdout != "" || strings.Contains(stderr, "nope") {
		t.Errorf("wrong password: stdout %q stderr %q", stdout, stderr)
	}

	stdout, stderr, code = runDispatch(t, "dump", "encryption", "--json", pubSecFile(t))
	checkEncryptionError(t, code, stderr, unsupportedError)
	if e := encryptionError(stderr); e == nil || e["detail"] == "" {
		t.Errorf("unsupported handler error has no detail: %q", stderr)
	}
	if stdout != "" {
		t.Errorf("unsupported handler printed to stdout: %q", stdout)
	}
}

func TestEncryptionDump_UsageErrors(t *testing.T) {
	want := "Usage: pdfdebug dump encryption [--json] [--pretty] [--password[=VALUE]] <file>"
	cases := map[string][]string{
		"no file":             {"dump", "encryption"},
		"flag after the file": {"dump", "encryption", testdataPath(t, "minimal.pdf"), "--json"},
		"two files":           {"dump", "encryption", testdataPath(t, "minimal.pdf"), testdataPath(t, "minimal.pdf")},
	}
	for label, args := range cases {
		t.Run(label, func(t *testing.T) {
			stdout, stderr, code := runDispatch(t, args...)
			if code != 1 {
				t.Errorf("exit %d, want 1", code)
			}
			if !strings.Contains(stderr, want) {
				t.Errorf("stderr does not carry the usage line %q; first line: %q", want, strings.SplitN(stderr, "\n", 2)[0])
			}
			if stdout != "" {
				t.Errorf("usage error printed to stdout: %q", stdout)
			}
		})
	}
}

// The plain text of a hand-built summary carrying every optional row, row by
// row, with non-ASCII names escaped and the value column aligned.
func TestPrintEncryptionPlain_EveryOptionalRow(t *testing.T) {
	p := int32(4)
	perms := pdfcore.Permissions{Print: true}
	empty := false
	s := &pdfcore.EncryptionSummary{
		Encrypted: true, Object: "7 0 R", Filter: "Std\u00e9", SubFilter: "adbe.x", V: 4, R: 4,
		CryptFilters: []pdfcore.CryptFilter{{Name: "Bare"}, {Name: "St\u00e9CF", CFM: "AESV2"}},
		StmF:         "StdCF", StrF: "Identity", EFF: "Bare",
		StreamMethod: "AESV2", StringMethod: "Identity", FileMethod: "None",
		P: &p, Permissions: &perms, AuthenticatedAs: "owner", EmptyPassword: &empty,
		Warning: "/CF entry \u00e9 is not a dictionary",
	}
	want := `Encrypted:                            yes
Object:                               7 0 R
Filter:                               "Std\u00e9"
SubFilter:                            adbe.x
V:                                    4
R:                                    4
Crypt filters:
  Bare:                               (empty)
  "St\u00e9CF":                       CFM AESV2
StmF:                                 StdCF
StrF:                                 Identity
EFF:                                  Bare
Stream method:                        AESV2
String method:                        Identity
File method:                          None
P:                                    4 (0x00000004)
Permissions:
  print (bit 3):                      allowed
  modify (bit 4):                     denied
  copy (bit 5):                       denied
  annotate (bit 6):                   denied
  fill forms (bit 9):                 denied
  extract for accessibility (bit 10): denied
  assemble (bit 11):                  denied
  high-quality print (bits 3, 12):    denied
Authenticated as:                     owner password
Warning:                              "/CF entry \u00e9 is not a dictionary"
`
	var b bytes.Buffer
	if err := printEncryptionPlain(&b, s); err != nil {
		t.Fatal(err)
	}
	if b.String() != want {
		t.Errorf("plain text =\n%s\nwant\n%s", b.String(), want)
	}
}

// A summary whose /P could not be read prints no P row and no permissions.
func TestPrintEncryptionPlain_UnreadableP(t *testing.T) {
	emd, empty := true, true
	s := &pdfcore.EncryptionSummary{
		Encrypted: true, Object: "6 0 R", Filter: "Standard", V: 1, R: 2,
		StreamMethod: "RC4", StringMethod: "RC4", FileMethod: "RC4", EncryptMetadata: &emd,
		AuthenticatedAs: "user", EmptyPassword: &empty, Warning: "/P is missing or not an integer",
	}
	want := `Encrypted:        yes
Object:           6 0 R
Filter:           Standard
V:                1
R:                2
Stream method:    RC4
String method:    RC4
File method:      RC4
EncryptMetadata:  true
Authenticated as: user password (empty)
Warning:          /P is missing or not an integer
`
	var b bytes.Buffer
	if err := printEncryptionPlain(&b, s); err != nil {
		t.Fatal(err)
	}
	if b.String() != want {
		t.Errorf("plain text =\n%s\nwant\n%s", b.String(), want)
	}
}

// A trailer /Encrypt written as a direct dictionary exits 2 with the same
// unsupported-handler error object as an open, with the cause in detail.
func TestEncryptionDump_DirectEncryptDictionary(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"}
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	b.WriteString("xref\n0 4\n0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 4 /Root 1 0 R /Encrypt << /Filter /Standard /V 2 /R 3 /Length 128 /P -4 /O <00> /U <00> >> /ID [<01> <01>] >>\nstartxref\n%d\n%%%%EOF\n", xref)
	path := filepath.Join(t.TempDir(), "direct-encrypt.pdf")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	stdout, stderr, code := runDispatch(t, "dump", "encryption", path)
	if code != 2 {
		t.Fatalf("exit %d, want 2\nstderr: %s", code, stderr)
	}
	if stdout != "" {
		t.Errorf("stdout = %q, want empty", stdout)
	}
	errs := stderrObjects(stderr)
	if len(errs) != 1 || errs[0]["error"] != unsupportedError || !strings.Contains(errs[0]["detail"], "direct dictionary") {
		t.Errorf("stderr objects = %v, want one %q error with a detail naming the direct dictionary", errs, unsupportedError)
	}
}
