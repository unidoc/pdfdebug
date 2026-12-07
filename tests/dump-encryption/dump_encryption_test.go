package dump_encryption_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The two restricted-permission files are committed next to, not inside,
// testdata/encryption and carry their qpdf provenance.
func TestEncryptionSummaryFixturesOnDisk(t *testing.T) {
	dir := filepath.Join(projectRoot(t), "testdata", "encryption-summary")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("testdata/encryption-summary: %v", err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	want := []string{"aes-256-r6-restricted.pdf", "rc4-128-r3-restricted.pdf"}
	if !slices.Equal(names, want) {
		t.Errorf("testdata/encryption-summary holds %v, want %v", names, want)
	}
	for _, name := range want {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(b) >= 4096 || !strings.HasPrefix(string(b), "%PDF-") || !strings.Contains(string(b), "/Encrypt") {
			t.Errorf("%s is not a small encrypted PDF (%d bytes)", name, len(b))
		}
	}
	gen := readSource(t, "testdata/generate_test.go")
	for _, needle := range []string{"encryption-summary/aes-256-r6-restricted.pdf", "encryption-summary/rc4-128-r3-restricted.pdf", "--cleartext-metadata", "--modify=annotate"} {
		if !strings.Contains(gen, needle) {
			t.Errorf("testdata/generate_test.go provenance does not mention %q", needle)
		}
	}
}

// Every encrypted fixture's --json output decodes strictly and reports the
// dictionary, the decoded permissions and the role.
func TestDumpEncryptionJSONOnEveryFixture(t *testing.T) {
	for _, f := range fixtures() {
		t.Run(filepath.Base(f.path), func(t *testing.T) {
			s, raw := dumpJSON(t, f.path, f.password)
			if !s.Encrypted || s.Object != f.object || s.Filter != "Standard" || s.SubFilter != "" {
				t.Errorf("encrypted %v object %q filter %q subFilter %q; want true, %q, Standard, none", s.Encrypted, s.Object, s.Filter, s.SubFilter, f.object)
			}
			if s.V != f.v || s.R != f.r {
				t.Errorf("v, r = %d, %d; want %d, %d", s.V, s.R, f.v, f.r)
			}
			if (f.length == 0) != (s.Length == nil) || (s.Length != nil && *s.Length != f.length) {
				t.Errorf("length = %v, want %d (0 = absent)", s.Length, f.length)
			}
			if f.cfm == "" {
				if s.CryptFilters != nil || s.StmF != "" || s.StrF != "" {
					t.Errorf("cryptFilters %v stmF %q strF %q, want absent", s.CryptFilters, s.StmF, s.StrF)
				}
			} else {
				if len(s.CryptFilters) != 1 {
					t.Fatalf("cryptFilters = %v, want one StdCF entry", s.CryptFilters)
				}
				cf := s.CryptFilters[0]
				if cf.Name != "StdCF" || cf.CFM != f.cfm || cf.AuthEvent != "DocOpen" || cf.Length == nil || *cf.Length != f.cfLength {
					t.Errorf("crypt filter = %+v, want StdCF %s DocOpen %d", cf, f.cfm, f.cfLength)
				}
				if s.StmF != "StdCF" || s.StrF != "StdCF" {
					t.Errorf("stmF, strF = %q, %q; want StdCF", s.StmF, s.StrF)
				}
			}
			if s.EFF != "" {
				t.Errorf("eff = %q, want absent", s.EFF)
			}
			if s.StreamMethod != f.method || s.StringMethod != f.method || s.FileMethod != f.method {
				t.Errorf("methods %q %q %q, want %s", s.StreamMethod, s.StringMethod, s.FileMethod, f.method)
			}
			if s.EncryptMetadata == nil || *s.EncryptMetadata != f.emd {
				t.Errorf("encryptMetadata = %v, want %v", s.EncryptMetadata, f.emd)
			}
			if s.P == nil || *s.P != f.p {
				t.Errorf("p = %v, want %d", s.P, f.p)
			}
			if s.Permissions == nil || *s.Permissions != f.permissions {
				t.Errorf("permissions = %+v, want %+v", s.Permissions, f.permissions)
			}
			if s.AuthenticatedAs != f.role {
				t.Errorf("authenticatedAs = %q, want %q", s.AuthenticatedAs, f.role)
			}
			if s.EmptyPassword == nil || *s.EmptyPassword != f.emptyPW {
				t.Errorf("emptyPassword = %v, want %v", s.EmptyPassword, f.emptyPW)
			}
			if s.Warning != "" {
				t.Errorf("warning = %q, want none", s.Warning)
			}
			for _, pw := range []string{"userpw", "ownerpw"} {
				if strings.Contains(raw, pw) {
					t.Errorf("JSON carries %q", pw)
				}
			}
		})
	}
}

// ownerpw opens every file whose owner password it is, as owner and not
// empty.
func TestDumpEncryptionOwnerPassword(t *testing.T) {
	for _, f := range fixtures() {
		if !f.ownerOpens {
			continue
		}
		t.Run(filepath.Base(f.path), func(t *testing.T) {
			s, _ := dumpJSON(t, f.path, "ownerpw")
			if s.AuthenticatedAs != "owner" || s.EmptyPassword == nil || *s.EmptyPassword {
				t.Errorf("authenticatedAs %q emptyPassword %v, want owner and false", s.AuthenticatedAs, s.EmptyPassword)
			}
		})
	}
}

func TestDumpEncryptionPlainText(t *testing.T) {
	stdout, stderr, code := runCLI(t, "dump", "encryption", "--password=userpw", "testdata/encryption/aes-256-r6-user-owner.pdf")
	if code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr)
	}
	checkStderr(t, stderr, "userpw")
	for i := 0; i < len(stdout); i++ {
		if c := stdout[i]; c != '\n' && (c < 0x20 || c > 0x7e) {
			t.Fatalf("plain text has non-ASCII byte 0x%02x", c)
		}
	}
	rows := [][2]string{
		{"Encrypted", "yes"},
		{"Object", "5 0 R"},
		{"Filter", "Standard"},
		{"V", "5"},
		{"R", "6"},
		{"Length", "256"},
		{"StdCF", "CFM AESV3, AuthEvent DocOpen, Length 32"},
		{"StmF", "StdCF"},
		{"StrF", "StdCF"},
		{"Stream method", "AESV3"},
		{"String method", "AESV3"},
		{"File method", "AESV3"},
		{"EncryptMetadata", "true"},
		{"P", "-4 (0xFFFFFFFC)"},
		{"print (bit 3)", "allowed"},
		{"modify (bit 4)", "allowed"},
		{"copy (bit 5)", "allowed"},
		{"annotate (bit 6)", "allowed"},
		{"fill forms (bit 9)", "allowed"},
		{"extract for accessibility (bit 10)", "allowed"},
		{"assemble (bit 11)", "allowed"},
		{"high-quality print (bits 3, 12)", "allowed"},
		{"Authenticated as", "user password"},
	}
	for _, r := range rows {
		if got, ok := plainValue(stdout, r[0]); !ok || got != r[1] {
			t.Errorf("%s row = %q (present %v), want %q", r[0], got, ok, r[1])
		}
	}

	stdout, _, code = runCLI(t, "dump", "encryption", "testdata/encryption/aes-256-r6-empty-owner.pdf")
	if got, _ := plainValue(stdout, "Authenticated as"); code != 0 || got != "owner password (empty)" {
		t.Errorf("empty-owner file: exit %d, Authenticated as %q, want owner password (empty)", code, got)
	}

	stdout, _, code = runCLI(t, "dump", "encryption", "--password=userpw", "testdata/encryption-summary/rc4-128-r3-restricted.pdf")
	if code != 0 {
		t.Fatalf("restricted R3 file: exit %d", code)
	}
	for _, r := range [][2]string{
		{"P", "-2588 (0xFFFFF5E4)"},
		{"copy (bit 5)", "denied"},
		{"annotate (bit 6)", "allowed"},
		{"extract for accessibility (bit 10)", "denied"},
		{"high-quality print (bits 3, 12)", "denied"},
	} {
		if got, ok := plainValue(stdout, r[0]); !ok || got != r[1] {
			t.Errorf("restricted R3 %s row = %q (present %v), want %q", r[0], got, ok, r[1])
		}
	}
}

func TestDumpEncryptionNotEncrypted(t *testing.T) {
	stdout, stderr, code := runCLI(t, "dump", "encryption", "testdata/minimal.pdf")
	if code != 0 || stdout != "not encrypted\n" || stderr != "" {
		t.Errorf("plain: exit %d stdout %q stderr %q, want exit 0 and `not encrypted`", code, stdout, stderr)
	}
	stdout, stderr, code = runCLI(t, "dump", "encryption", "--json", "testdata/minimal.pdf")
	if code != 0 || strings.TrimSpace(stdout) != `{"encrypted":false}` || stderr != "" {
		t.Errorf("--json: exit %d stdout %q stderr %q, want exit 0 and {\"encrypted\":false}", code, stdout, stderr)
	}
}

func TestDumpEncryptionPasswordRequired(t *testing.T) {
	stdout, stderr, code := runCLI(t, "dump", "encryption", "--json", "testdata/encryption/aes-256-r6-user-owner.pdf")
	if code != 2 || stderr != `{"error":"encrypted PDF: password required"}`+"\n" || stdout != "" {
		t.Errorf("exit %d stdout %q stderr %q, want exit 2 and the password required object", code, stdout, stderr)
	}
	stdout, stderr, code = runCLI(t, "dump", "encryption", "--password=nope", "testdata/encryption/aes-256-r6-user-owner.pdf")
	if code != 2 || !strings.Contains(stderr, `{"error":"encrypted PDF: wrong password"}`) || stdout != "" {
		t.Errorf("wrong password: exit %d stdout %q stderr %q", code, stdout, stderr)
	}
}

func TestDumpEncryptionUsageErrors(t *testing.T) {
	for label, args := range map[string][]string{
		"no file":             {"dump", "encryption"},
		"flag after the file": {"dump", "encryption", "testdata/minimal.pdf", "--json"},
	} {
		t.Run(label, func(t *testing.T) {
			stdout, stderr, code := runCLI(t, args...)
			if code != 1 || !strings.Contains(stderr, "Usage: pdfdebug dump encryption") || stdout != "" {
				t.Errorf("exit %d stdout %q stderr %q, want exit 1 and the usage line", code, stdout, stderr)
			}
		})
	}
}

func TestDumpEncryptionInHelp(t *testing.T) {
	stdout, stderr, _ := runCLI(t, "--help")
	help := stdout + stderr
	if !strings.Contains(help, "dump encryption [--json] [--pretty] [--password[=VALUE]] <file>") {
		t.Error("--help Commands block does not list dump encryption with its synopsis")
	}
	if !strings.Contains(help, "pdfdebug dump encryption file.pdf") {
		t.Error("--help Examples block does not show dump encryption")
	}
}

func docsMention(t *testing.T, relPath string, needles ...string) {
	t.Helper()
	src := readSource(t, relPath)
	for _, n := range needles {
		if !strings.Contains(src, n) {
			t.Errorf("%s does not mention %q", relPath, n)
		}
	}
}

func TestDumpEncryptionDocumented(t *testing.T) {
	docsMention(t, "docs/cli/document-data.md",
		"### `dump encryption`",
		"pdfdebug dump encryption [--json] [--pretty] [--password[=VALUE]] <file>",
		"emptyPassword",
		"authenticatedAs",
		"printHighQuality",
		"encryptMetadata",
		"R2",
		"password required",
	)
	docsMention(t, "docs/cli-usage.md", "`dump encryption`", "cli/document-data.md#dump-encryption")
	docsMention(t, "cmd/cli/doc.go", "dump encryption")
}

// unreleasedAdded returns the body of the ### Added block under
// ## [Unreleased] in CHANGELOG.md.
func unreleasedAdded(t *testing.T) string {
	t.Helper()
	var inUnreleased, inAdded bool
	var b strings.Builder
	for line := range strings.SplitSeq(readSource(t, "CHANGELOG.md"), "\n") {
		switch {
		case strings.HasPrefix(line, "## "):
			inUnreleased = strings.HasPrefix(line, "## [Unreleased]")
			inAdded = false
		case strings.HasPrefix(line, "### "):
			inAdded = inUnreleased && strings.TrimSpace(line) == "### Added"
		case inAdded:
			b.WriteString(line + "\n")
		}
	}
	return b.String()
}

func TestDumpEncryptionInChangelog(t *testing.T) {
	added := unreleasedAdded(t)
	for _, n := range []string{"dump encryption", "Encryption section", "permissions"} {
		if !strings.Contains(added, n) {
			t.Errorf("the Unreleased Added section does not mention %q", n)
		}
	}
}

// The colocated pdfcore tests: the permission decode, the fixture summaries,
// the role, the pdfcpu cross-check, the JSON shape and the method rules.
func TestPdfcoreEncryptionUnitTests(t *testing.T) {
	runColocated(t, "./internal/pdfcore/",
		"TestNormalizeP",
		"TestDecodePermissions",
		"TestEffectiveMethods",
		"TestEncryptionSummary_Fixtures",
		"TestEncryptionSummary_MatchesPdfcpuEnc",
		"TestEncryptionSummary_RoleAndEmptyPassword",
		"TestEncryptionSummary_FalseValuesStayInTheJSON",
		"TestEncryptionSummary_ZeroPStaysInTheJSON",
		"TestEncryptionSummary_JSONKeys",
		"TestEncryptionSummary_Unencrypted",
		"TestEncryptionSummary_UnknownTab",
		"TestEncryptionSummary_ConcurrentCalls",
	)
}

// The colocated CLI tests: the command spec, plain text, JSON, errors and
// usage errors.
func TestCLIEncryptionUnitTests(t *testing.T) {
	runColocated(t, "./cmd/cli/",
		"TestEncryptionDump_CommandSpec",
		"TestEncryptionDump_PlainTextUserPassword",
		"TestEncryptionDump_PlainTextEmptyOwner",
		"TestEncryptionDump_PlainTextR2Labels",
		"TestEncryptionDump_PlainTextRestricted",
		"TestEncryptionDump_JSON",
		"TestEncryptionDump_Pretty",
		"TestEncryptionDump_Unencrypted",
		"TestEncryptionDump_OpenErrors",
		"TestEncryptionDump_UsageErrors",
		"TestPasswordFlag_FormsOnEveryCommand",
	)
}

// The colocated GUI service tests.
func TestGUIServiceEncryptionUnitTests(t *testing.T) {
	runColocated(t, "./internal/pdfservice/",
		"TestGetEncryptionSummary_OpenedFixture",
		"TestGetEncryptionSummary_UnknownTab",
		"TestGetEncryptionSummary_RecoversARuntimePanic",
	)
}
