package encrypted_pdf_open_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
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
		dir, err := os.MkdirTemp("", "pdfdebug-encrypted-open-")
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

// runColocated runs the named tests in pkg in one go test invocation and
// requires a PASS line for every one of them.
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

// fixtureVariants maps each testdata/encryption file to the inline password
// that opens it, empty when the empty password does.
func fixtureVariants() map[string]string {
	out := map[string]string{"rc4-128-r3-user-owner.pdf": "userpw"}
	for _, alg := range []string{"rc4-40", "rc4-128", "aes-128", "aes-256-r5", "aes-256-r6"} {
		out[alg+"-user-owner.pdf"] = "userpw"
		out[alg+"-owner-only.pdf"] = "ownerpw"
		out[alg+"-empty-owner.pdf"] = ""
	}
	return out
}
