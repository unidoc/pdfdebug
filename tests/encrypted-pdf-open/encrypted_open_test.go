package encrypted_pdf_open_test

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const inlineWarning = `{"warning":"a password on the command line can be seen by other users; use --password with no value to be prompted"}`

// The 16 encryption fixtures are committed, small and encrypted; the pdfcpu
// ones have generator subtests and the qpdf ones carry their provenance.
func TestEncryptionFixturesOnDisk(t *testing.T) {
	dir := filepath.Join(projectRoot(t), "testdata", "encryption")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("testdata/encryption: %v", err)
	}
	var names []string
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".pdf") {
			names = append(names, e.Name())
		}
	}
	var want []string
	for name := range fixtureVariants() {
		want = append(want, name)
	}
	slices.Sort(names)
	slices.Sort(want)
	if !slices.Equal(names, want) {
		t.Errorf("testdata/encryption holds %v, want %v", names, want)
	}
	for _, name := range want {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(b) >= 4096 {
			t.Errorf("%s is %d bytes, want under 4 KB", name, len(b))
		}
		if !strings.HasPrefix(string(b), "%PDF-") || !strings.Contains(string(b), "/Encrypt") {
			t.Errorf("%s is not an encrypted PDF", name)
		}
	}

	gen := readSource(t, "testdata/generate_test.go")
	for name := range fixtureVariants() {
		if !strings.Contains(gen, name) {
			t.Errorf("testdata/generate_test.go does not name %s", name)
		}
	}
	if !strings.Contains(gen, "built with qpdf, not regenerated here") {
		t.Error("testdata/generate_test.go has no provenance comment for the qpdf-built files")
	}
}

// Every fixture opens through the CLI with the password that opens it, and
// its page content stream decrypts to the plaintext.
func TestEveryFixtureOpensAndDecryptsThroughTheCLI(t *testing.T) {
	for name, pw := range fixtureVariants() {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join("testdata", "encryption", name)
			args := []string{"dump", "stream", "--page", "1", "--raw"}
			if pw != "" {
				args = append(args, "--password="+pw)
			}
			stdout, stderr, code := runCLI(t, append(args, path)...)
			if code != 0 {
				t.Fatalf("exit %d\nstderr: %s", code, stderr)
			}
			if !strings.Contains(stdout, "(Hello World) Tj") {
				t.Errorf("page 1 content stream = %q, want the decrypted operators", stdout)
			}
			if strings.Contains(stdout, pw) && pw != "" {
				t.Errorf("stdout carries the password")
			}
		})
	}
}

// The AES-256 file whose owner password is empty opens with no password.
func TestEmptyOwnerAES256OpensWithNoPassword(t *testing.T) {
	stdout, stderr, code := runCLI(t, "dump", "xref", "--json", filepath.Join("testdata", "encryption", "aes-256-r6-empty-owner.pdf"))
	if code != 0 {
		t.Fatalf("exit %d\nstderr: %s", code, stderr)
	}
	if stderr != "" {
		t.Errorf("stderr = %q, want empty", stderr)
	}
	if !strings.HasPrefix(stdout, "{") {
		t.Errorf("stdout is not JSON: %q", stdout)
	}
}

// With no password, a file the empty password does not open fails as it does
// today, and an inline password opens it after one warning line.
func TestInlinePasswordThroughTheCLI(t *testing.T) {
	path := filepath.Join("testdata", "encryption", "aes-256-r6-user-owner.pdf")
	_, stderr, code := runCLI(t, "dump", "xref", "--json", path)
	if code != 2 || stderr != `{"error":"encrypted PDF: password required"}`+"\n" {
		t.Errorf("no password: exit %d stderr %q, want exit 2 and the password required object", code, stderr)
	}
	_, stderr, code = runCLI(t, "dump", "xref", "--json", "--password=userpw", path)
	if code != 0 {
		t.Fatalf("--password=userpw: exit %d\nstderr: %s", code, stderr)
	}
	if strings.TrimSpace(stderr) != inlineWarning {
		t.Errorf("stderr = %q, want exactly the inline password warning", stderr)
	}
	_, stderr, code = runCLI(t, "dump", "xref", "--json", "--password=nope", path)
	if code != 2 || !strings.Contains(stderr, `{"error":"encrypted PDF: wrong password"}`) {
		t.Errorf("--password=nope: exit %d stderr %q, want the wrong password error", code, stderr)
	}
	if strings.Contains(stderr, "nope") {
		t.Errorf("stderr carries the password: %q", stderr)
	}
}

// The GUI open does not log the password: the bound method has no log call
// and the Wails log level stays above Debug, where bound call arguments are
// logged.
func TestGUIOpenDoesNotLogThePassword(t *testing.T) {
	src := readSource(t, "internal/pdfservice/service.go")
	const sig = "func (s *PDFService) OpenFileWithPassword("
	start := strings.Index(src, sig)
	if start < 0 {
		t.Fatal("service.go has no PDFService.OpenFileWithPassword")
	}
	body := src[start:]
	open := strings.Index(body, "{")
	depth, end := 0, -1
	for i := open; i < len(body); i++ {
		switch body[i] {
		case '{':
			depth++
		case '}':
			depth--
		}
		if depth == 0 {
			end = i
			break
		}
	}
	if end < 0 {
		t.Fatal("could not find the end of OpenFileWithPassword")
	}
	body = body[:end]
	if strings.Contains(body, "log.") {
		t.Errorf("OpenFileWithPassword calls the logger:\n%s", body)
	}
	if !strings.Contains(body, `defer recoverRuntimePanic("OpenFileWithPassword", &err)`) {
		t.Errorf("OpenFileWithPassword is not wrapped by recoverRuntimePanic")
	}

	mainSrc := readSource(t, "main.go")
	if regexp.MustCompile(`LogLevel\s*:\s*slog\.LevelDebug`).MatchString(mainSrc) {
		t.Error("main.go sets the Wails LogLevel to Debug, which logs bound call arguments")
	}
}

// golang.org/x/term is a direct requirement.
func TestTermModuleIsADirectRequirement(t *testing.T) {
	gomod := readSource(t, "go.mod")
	re := regexp.MustCompile(`(?m)^\s*(require\s+)?golang\.org/x/term v(\S+)(.*)$`)
	m := re.FindStringSubmatch(gomod)
	if m == nil {
		t.Fatal("go.mod does not require golang.org/x/term")
	}
	if strings.Contains(m[3], "// indirect") {
		t.Errorf("golang.org/x/term is marked indirect: %q", m[0])
	}
}

// docsMention fails for each needle missing from the file.
func docsMention(t *testing.T, relPath string, needles ...string) {
	t.Helper()
	src := readSource(t, relPath)
	for _, n := range needles {
		if !strings.Contains(src, n) {
			t.Errorf("%s does not mention %q", relPath, n)
		}
	}
}

// The CLI docs describe the flag, its errors and the prompt.
func TestPasswordDocumented(t *testing.T) {
	docsMention(t, "cmd/cli/doc.go",
		"encrypted PDF: wrong password",
		"encrypted PDF: unsupported security handler",
		"a password on the command line can be seen by other users",
		"--password needs a terminal to prompt",
		"password prompt: no password read",
		"password prompt: interrupted",
	)
	docsMention(t, "docs/cli/scripting.md",
		"--password=VALUE",
		"encrypted PDF: wrong password",
		"encrypted PDF: unsupported security handler",
		"stdin",
	)
	docsMention(t, "docs/cli/validate-and-diff.md",
		"--password",
		"wrong password",
		"unsupported security handler",
	)
	docsMention(t, "docs/cli-usage.md", "--password")
}

// changelogSections returns the body of each "### heading" block in any
// version section of CHANGELOG.md, keyed by heading.
func changelogSections(t *testing.T) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	var heading string
	var body strings.Builder
	flush := func() {
		if heading != "" {
			out[heading] = append(out[heading], body.String())
		}
		body.Reset()
	}
	for _, line := range strings.Split(readSource(t, "CHANGELOG.md"), "\n") {
		switch {
		case strings.HasPrefix(line, "## "):
			flush()
			heading = ""
		case strings.HasPrefix(line, "### "):
			flush()
			heading = strings.TrimSpace(strings.TrimPrefix(line, "### "))
		default:
			body.WriteString(line + "\n")
		}
	}
	flush()
	return out
}

func anyContains(blocks []string, needle string) bool {
	for _, b := range blocks {
		if strings.Contains(b, needle) {
			return true
		}
	}
	return false
}

// The changelog records the flag and dialog as added, and the separate
// errors and the pdfa-1b reconciliation as changed.
func TestPasswordInChangelog(t *testing.T) {
	sections := changelogSections(t)
	for _, n := range []string{"--password", "password dialog"} {
		if !anyContains(sections["Added"], n) {
			t.Errorf("no Added section mentions %q", n)
		}
	}
	for _, n := range []string{"wrong password", "unsupported security handler", "pdfa-1b"} {
		if !anyContains(sections["Changed"], n) {
			t.Errorf("no Changed section mentions %q", n)
		}
	}
}

// The colocated pdfcore tests: the role matrix, attempt cost, sentinels, the
// pdfcpu check's credentials and SASLprep.
func TestPdfcorePasswordUnitTests(t *testing.T) {
	runColocated(t, "./internal/pdfcore/",
		"TestPasswordOpen_RoleMatrix",
		"TestPasswordOpen_UnencryptedOpensAsNone",
		"TestPasswordOpen_ExistingEncryptedFixtureOpensWithEitherPassword",
		"TestPasswordOpen_RoleIsInTheDocumentInfoJSON",
		"TestPasswordOpen_NoPasswordOnEncryptedFileRunsThreeAttemptsAndNoRepair",
		"TestPasswordOpen_UnencryptedFileOpensInOneAttempt",
		"TestPasswordOpen_BrokenXRefStreamChecksumRepairsOnceAndKeepsTheTrial",
		"TestPasswordOpen_SentinelsAreDistinct",
		"TestPasswordOpen_UnsupportedSecurityHandler",
		"TestPasswordOpen_MalformedStaysMalformed",
		"TestWrapPDFErrorPasswordTextStaysMalformed",
		"TestWrapPDFErrorOwnerPasswordTextStaysMalformed",
		"TestPasswordOpen_PdfcpuCheckParsesWithTheStoredCredentials",
		"TestPasswordOpen_SASLprepMapsZeroWidthSpaceToNothing",
	)
}

// The colocated CLI tests: flag forms, the prompt seam, error objects, JSON
// shape, the leak scan and the usage-line checks.
func TestCLIPasswordUnitTests(t *testing.T) {
	names := []string{
		"TestPasswordFlag_FormsOnEveryCommand",
		"TestPasswordFlag_BareAroundAValueTakingFlag",
		"TestPasswordFlag_UnencryptedOutputUnchanged",
		"TestPasswordFlag_PasswordRequiredBytesUnchanged",
		"TestPasswordPrompt_ReadsTheTerminalNotStdin",
		"TestPasswordPrompt_DiffPromptsOnce",
		"TestPasswordPrompt_NoTerminalIsAUsageError",
		"TestPasswordPrompt_RunsAfterArgumentChecks",
		"TestPasswordPrompt_EmptyLineAndEOF",
		"TestPasswordOutput_JSONShapeUnchanged",
		"TestPasswordOutput_EncryptionErrorObjects",
		"TestPasswordOutput_Validate",
		"TestPasswordOutput_NeverLeaksThePassword",
		"TestUsageLineListsExactlyTheAcceptedFlags",
		"TestHelpLineAndUsageLineListSameFlags",
	}
	switch runtime.GOOS {
	case "darwin", "linux":
		names = append(names,
			"TestPasswordTerminal_PromptOpensTheFileWithEchoOff",
			"TestPasswordTerminal_NoControllingTerminalIsAUsageError",
			"TestPasswordTerminal_TypedPasswordNeverLeaks",
		)
	case "windows":
		names = append(names, "TestPasswordTerminal_NoConsoleIsAUsageError")
	}
	runColocated(t, "./cmd/cli/", names...)
}

// The colocated GUI backend tests: the bound password open and the Go-side
// open event.
func TestGUIBackendPasswordUnitTests(t *testing.T) {
	runColocated(t, "./internal/pdfservice/",
		"TestOpenFileWithPassword_OpensAsUser",
		"TestOpenFileWithPassword_WrongPassword",
		"TestOpenFileWithPassword_EachOpenGetsANewTab",
		"TestOpenFileWithPassword_RecoversARuntimePanicWithoutLoggingThePassword",
	)
	runColocated(t, ".",
		"TestGoSideOpen_PasswordRequiredAsksTheFrontend",
		"TestGoSideOpen_PasswordRequiredKeepsTheBatchAdvisory",
		"TestGoSideOpen_OtherErrorsCarryTheMessageAndAdvisory",
	)
}
