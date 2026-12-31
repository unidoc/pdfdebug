// Acceptance harness for how pdfdebug prints PDF names that are not valid
// UTF-8.
//
// Black-box: the CLI is built once and run as a subprocess over the
// committed fixtures in testdata/pdf-names. The colocated pdfcore, cmd/cli
// and pdfservice tests are run from here as well.
//
// Run: cd tests/json-name-escaping && go test -count=1 ./...
package json_name_escaping_test

import (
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

const (
	namesPDF   = "testdata/pdf-names/invalid-utf8-names.pdf"
	changedPDF = "testdata/pdf-names/invalid-utf8-names-changed.pdf"
	tokensPDF  = "testdata/pdf-names/raw-byte-name-tokens.pdf"
)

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

// requireFixtures fails when a names fixture is not on disk.
func requireFixtures(t *testing.T) {
	t.Helper()
	for _, p := range []string{namesPDF, changedPDF, tokensPDF} {
		if _, err := os.Stat(filepath.Join(projectRoot(t), p)); err != nil {
			t.Fatalf("fixture %s is missing: generate it with go test -run TestGenerateFixtures in testdata/ and commit it", p)
		}
	}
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
		dir, err := os.MkdirTemp("", "pdfdebug-json-name-escaping-")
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

// runJSON runs args, requires exit code want, and decodes stdout into any.
func runJSON(t *testing.T, want int, args ...string) any {
	t.Helper()
	stdout, stderr, code := runCLI(t, args...)
	if code != want {
		t.Fatalf("pdfdebug %s: exit %d, want %d\nstderr: %s", strings.Join(args, " "), code, want, stderr)
	}
	var v any
	if err := json.Unmarshal([]byte(stdout), &v); err != nil {
		t.Fatalf("pdfdebug %s: output does not decode: %v\n%s", strings.Join(args, " "), err, stdout)
	}
	return v
}

// runColocated runs the named tests in pkg and requires a PASS line for every
// one of them.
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

// obj returns v as a JSON object, or fails naming what.
func obj(t *testing.T, v any, what string) map[string]any {
	t.Helper()
	m, ok := v.(map[string]any)
	if !ok {
		t.Fatalf("%s is %T, want an object", what, v)
	}
	return m
}

// arr returns v as a JSON array, or fails naming what.
func arr(t *testing.T, v any, what string) []any {
	t.Helper()
	a, ok := v.([]any)
	if !ok {
		t.Fatalf("%s is %T, want an array", what, v)
	}
	return a
}

// str returns m[key] as a string, "" when absent or not a string.
func str(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// walkObjects calls fn for every JSON object inside v, depth first.
func walkObjects(v any, fn func(map[string]any)) {
	switch x := v.(type) {
	case map[string]any:
		fn(x)
		for _, c := range x {
			walkObjects(c, fn)
		}
	case []any:
		for _, c := range x {
			walkObjects(c, fn)
		}
	}
}
