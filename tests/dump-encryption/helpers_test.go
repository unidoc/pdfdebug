// Acceptance harness for `pdfdebug dump encryption`.
//
// Black-box: the CLI is built once and run as a subprocess over the committed
// fixtures in testdata/encryption and testdata/encryption-summary. The qpdf
// oracle test skips when qpdf is not on PATH. The colocated pdfcore, cmd/cli
// and pdfservice tests are run from here as well.
//
// Run: cd tests/dump-encryption && go test -count=1 ./...
package dump_encryption_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// inlineWarning is the stderr line every --password=VALUE run prints.
const inlineWarning = `{"warning":"a password on the command line can be seen by other users; use --password with no value to be prompted"}`

// projectRoot walks up from the working directory to the main module.
func projectRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for {
		if data, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
			if strings.Contains(string(data), "module unidoc-pdf-debugger") {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not find project root (no go.mod with module unidoc-pdf-debugger)")
		}
		dir = parent
	}
}

// readSource reads a file relative to the project root.
func readSource(t *testing.T, relPath string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(projectRoot(t), relPath))
	if err != nil {
		t.Fatalf("read %s: %v", relPath, err)
	}
	return string(b)
}

var (
	cliBuildOnce sync.Once
	cliBinPath   string
	cliBuildErr  string
)

// buildCLI compiles the pdfdebug CLI once per run and returns its path.
func buildCLI(t *testing.T) string {
	t.Helper()
	root := projectRoot(t)
	cliBuildOnce.Do(func() {
		name := "pdfdebug"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		dir, err := os.MkdirTemp("", "pdfdebug-dump-encryption-")
		if err != nil {
			cliBuildErr = err.Error()
			return
		}
		bin := filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", bin, "./cmd/cli/")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			cliBuildErr = "go build ./cmd/cli/: " + err.Error() + "\n" + string(out)
			return
		}
		cliBinPath = bin
	})
	if cliBuildErr != "" {
		t.Fatal(cliBuildErr)
	}
	return cliBinPath
}

// runCLI runs the CLI from the project root with the update check off and
// returns stdout, stderr and the exit code.
func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(buildCLI(t), args...)
	cmd.Dir = projectRoot(t)
	cmd.Env = append(os.Environ(), "PDFDEBUG_NO_UPDATE_CHECK=1")
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return stdout.String(), stderr.String(), 0
	case errors.As(err, &ee):
		return stdout.String(), stderr.String(), ee.ExitCode()
	}
	t.Fatalf("run %v: %v", args, err)
	return "", "", 0
}

// runColocated runs the named tests in pkg and requires a PASS line for
// every one of them.
func runColocated(t *testing.T, pkg string, names ...string) {
	t.Helper()
	args := []string{"test", "-v", "-count=1", "-run", "^(" + strings.Join(names, "|") + ")$", pkg}
	cmd := exec.Command("go", args...)
	cmd.Dir = projectRoot(t)
	output, err := cmd.CombinedOutput()
	out := string(output)
	if err != nil {
		t.Fatalf("go %s failed:\n%s", strings.Join(args, " "), out)
	}
	for _, name := range names {
		if !strings.Contains(out, "--- PASS: "+name+" ") {
			t.Errorf("colocated test %s in %s did not run and pass", name, pkg)
		}
	}
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
}

// fixture is one encrypted test file with the password that opens it and
// the dictionary values its summary must report.
type fixture struct {
	path        string // relative to the project root
	password    string // "" opens with no password
	ownerOpens  bool   // ownerpw also opens it
	object      string
	v, r        int
	length      int // 0: /Length absent
	cfm         string
	cfLength    int
	method      string
	p           int32
	emd         bool
	role        string // with password
	emptyPW     bool
	permissions permissions
}

func allPermissions(v bool) permissions {
	return permissions{v, v, v, v, v, v, v, v}
}

// fixtures lists the 18 encrypted files.
func fixtures() []fixture {
	type family struct {
		alg, object, cfm, method string
		v, r, length, cfLength   int
		p                        int32
		perms                    permissions
	}
	none, all := allPermissions(false), allPermissions(true)
	families := []family{
		{"rc4-40", "6 0 R", "", "RC4", 1, 2, 0, 0, -3901, none},
		{"rc4-128", "6 0 R", "V2", "RC4", 4, 4, 128, 16, -3901, none},
		{"aes-128", "6 0 R", "AESV2", "AESV2", 4, 4, 128, 16, -3901, none},
		{"aes-256-r5", "6 0 R", "AESV3", "AESV3", 5, 5, 256, 32, -3901, none},
		{"aes-256-r6", "5 0 R", "AESV3", "AESV3", 5, 6, 256, 32, -4, all},
	}
	var out []fixture
	for _, f := range families {
		base := fixture{object: f.object, v: f.v, r: f.r, length: f.length, cfm: f.cfm, cfLength: f.cfLength, method: f.method, p: f.p, emd: true, permissions: f.perms}
		uo := base
		uo.path, uo.password, uo.ownerOpens, uo.role = "testdata/encryption/"+f.alg+"-user-owner.pdf", "userpw", true, "user"
		oo := base
		oo.path, oo.ownerOpens, oo.role, oo.emptyPW = "testdata/encryption/"+f.alg+"-owner-only.pdf", true, "user", true
		eo := base
		eo.path, eo.role, eo.emptyPW = "testdata/encryption/"+f.alg+"-empty-owner.pdf", "owner", true
		out = append(out, uo, oo, eo)
	}
	out = append(out,
		fixture{path: "testdata/encryption/rc4-128-r3-user-owner.pdf", password: "userpw", ownerOpens: true, object: "5 0 R", v: 2, r: 3, length: 128, method: "RC4", p: -4, emd: true, role: "user", permissions: all},
		fixture{path: "testdata/encryption-summary/aes-256-r6-restricted.pdf", password: "userpw", ownerOpens: true, object: "5 0 R", v: 5, r: 6, length: 256, cfm: "AESV3", cfLength: 32, method: "AESV3", p: -2108, emd: false, role: "user",
			permissions: permissions{Print: true, FillForms: true, ExtractForAccessibility: true, Assemble: true}},
		fixture{path: "testdata/encryption-summary/rc4-128-r3-restricted.pdf", password: "userpw", ownerOpens: true, object: "5 0 R", v: 2, r: 3, length: 128, method: "RC4", p: -2588, emd: true, role: "user",
			permissions: permissions{Print: true, Annotate: true, FillForms: true, Assemble: true}},
	)
	return out
}

// passwordArgs is the --password flag for pw, none for "".
func passwordArgs(pw string) []string {
	if pw == "" {
		return nil
	}
	return []string{"--password=" + pw}
}

// permissions mirrors the permissions object of `dump encryption --json`.
type permissions struct {
	Print                   bool `json:"print"`
	Modify                  bool `json:"modify"`
	Copy                    bool `json:"copy"`
	Annotate                bool `json:"annotate"`
	FillForms               bool `json:"fillForms"`
	ExtractForAccessibility bool `json:"extractForAccessibility"`
	Assemble                bool `json:"assemble"`
	PrintHighQuality        bool `json:"printHighQuality"`
}

// cryptFilter mirrors one cryptFilters entry.
type cryptFilter struct {
	Name      string `json:"name"`
	CFM       string `json:"cfm"`
	AuthEvent string `json:"authEvent"`
	Length    *int   `json:"length"`
}

// summary mirrors the whole `dump encryption --json` object.
type summary struct {
	Encrypted       bool          `json:"encrypted"`
	Object          string        `json:"object"`
	Filter          string        `json:"filter"`
	SubFilter       string        `json:"subFilter"`
	V               int           `json:"v"`
	R               int           `json:"r"`
	Length          *int          `json:"length"`
	CryptFilters    []cryptFilter `json:"cryptFilters"`
	StmF            string        `json:"stmF"`
	StrF            string        `json:"strF"`
	EFF             string        `json:"eff"`
	StreamMethod    string        `json:"streamMethod"`
	StringMethod    string        `json:"stringMethod"`
	FileMethod      string        `json:"fileMethod"`
	EncryptMetadata *bool         `json:"encryptMetadata"`
	P               *int32        `json:"p"`
	Permissions     *permissions  `json:"permissions"`
	AuthenticatedAs string        `json:"authenticatedAs"`
	EmptyPassword   *bool         `json:"emptyPassword"`
	Warning         string        `json:"warning"`
}

// dumpJSON runs `dump encryption --json` with pw, requires exit 0, and
// decodes stdout strictly into the mirror struct.
func dumpJSON(t *testing.T, path, pw string) (summary, string) {
	t.Helper()
	args := append([]string{"dump", "encryption", "--json"}, passwordArgs(pw)...)
	stdout, stderr, code := runCLI(t, append(args, path)...)
	if code != 0 {
		t.Fatalf("dump encryption --json %s exit %d\nstderr: %s", path, code, stderr)
	}
	checkStderr(t, stderr, pw)
	dec := json.NewDecoder(bytes.NewReader([]byte(stdout)))
	dec.DisallowUnknownFields()
	var s summary
	if err := dec.Decode(&s); err != nil {
		t.Fatalf("--json output does not decode into the summary: %v\n%s", err, stdout)
	}
	return s, stdout
}

// checkStderr allows only the inline-password warning line, and only when a
// password was passed.
func checkStderr(t *testing.T, stderr, pw string) {
	t.Helper()
	want := ""
	if pw != "" {
		want = inlineWarning
	}
	if strings.TrimSpace(stderr) != want {
		t.Errorf("stderr = %q, want %q", stderr, want)
	}
}

// plainValue returns the value of the plain-text row labelled label.
func plainValue(out, label string) (string, bool) {
	for line := range strings.SplitSeq(out, "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimLeft(line, " "), label+":"); ok {
			return strings.TrimSpace(rest), true
		}
	}
	return "", false
}
