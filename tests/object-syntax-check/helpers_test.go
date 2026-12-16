// Package object_syntax_check_test checks `validate --profile syntax` as a
// black box: the JSON rule list, which rule each object-syntax fixture trips
// and with which object and offset, the exit codes, the clean in-repo files,
// the help line and the reference docs.
//
// Run: cd tests/object-syntax-check && go test -count=1 ./...
package object_syntax_check_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

const profileSyntax = "syntax"

var syntaxRuleIDs = []string{"object-unreadable", "object-syntax", "object-header", "object-null", "xref-entry"}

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

func fixture(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(projectRoot(t), "testdata", filepath.FromSlash(name))
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture %s missing: %v", name, err)
	}
	return p
}

var (
	cliBuildOnce sync.Once
	cliBinPath   string
	cliBuildErr  string
)

// buildCLI compiles the pdfdebug CLI once per run and returns its path.
func buildCLI(t *testing.T) string {
	t.Helper()
	cliBuildOnce.Do(func() {
		name := "pdfdebug"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		dir, err := os.MkdirTemp("", "pdfdebug-object-syntax-")
		if err != nil {
			cliBuildErr = err.Error()
			return
		}
		bin := filepath.Join(dir, name)
		cmd := exec.Command("go", "build", "-o", bin, "./cmd/cli/")
		cmd.Dir = projectRoot(t)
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

// runCLI runs the CLI and returns stdout, stderr and the exit code.
func runCLI(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(buildCLI(t), args...)
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("run %v: %v", args, err)
		}
		return stdout.String(), stderr.String(), ee.ExitCode()
	}
	return stdout.String(), stderr.String(), 0
}

type ruleInfo struct {
	RuleID    string `json:"ruleId"`
	SpecRef   string `json:"specRef"`
	Severity  string `json:"severity"`
	Checks    string `json:"checks"`
	Evaluated bool   `json:"evaluated"`
	Findings  int    `json:"findings"`
}

type problem struct {
	RuleID    string `json:"ruleId"`
	Profile   string `json:"profile"`
	Severity  string `json:"severity"`
	Message   string `json:"message"`
	ObjRef    string `json:"objRef"`
	ObjNodeID string `json:"objNodeId"`
	SpecRef   string `json:"specRef"`
}

type result struct {
	Profile string `json:"profile"`
	Summary struct {
		Errors   int `json:"errors"`
		Warnings int `json:"warnings"`
		Info     int `json:"info"`
	} `json:"summary"`
	Problems   []problem  `json:"problems"`
	Disclaimer string     `json:"disclaimer"`
	Scope      string     `json:"scope"`
	Rules      []ruleInfo `json:"rules"`
}

// runSyntaxJSON runs `validate --profile syntax --json` with args before the
// file and checks the exit code.
func runSyntaxJSON(t *testing.T, path string, wantExit int, args ...string) result {
	t.Helper()
	all := append(append([]string{"validate", "--profile", profileSyntax, "--json"}, args...), path)
	stdout, stderr, ec := runCLI(t, all...)
	if ec != wantExit {
		t.Fatalf("validate --profile syntax --json %s: exit %d, want %d\nstdout: %s\nstderr: %s", filepath.Base(path), ec, wantExit, stdout, stderr)
	}
	var res result
	if err := json.Unmarshal([]byte(stdout), &res); err != nil {
		t.Fatalf("decode JSON for %s: %v\n%s", filepath.Base(path), err, stdout)
	}
	return res
}

type xrefEntry struct {
	ObjNum int    `json:"objNum"`
	Status string `json:"status"`
	Offset int64  `json:"offset"`
}

// xrefOffsets returns the offset `dump xref --json` gives each in-use object.
func xrefOffsets(t *testing.T, path string) map[int]int64 {
	t.Helper()
	stdout, stderr, ec := runCLI(t, "dump", "xref", "--json", path)
	if ec != 0 {
		t.Fatalf("dump xref --json %s: exit %d\n%s", filepath.Base(path), ec, stderr)
	}
	var tbl struct {
		Entries []xrefEntry `json:"entries"`
	}
	if err := json.Unmarshal([]byte(stdout), &tbl); err != nil {
		t.Fatalf("decode dump xref JSON: %v\n%s", err, stdout)
	}
	out := map[int]int64{}
	for _, e := range tbl.Entries {
		if e.Status == "in-use" {
			out[e.ObjNum] = e.Offset
		}
	}
	return out
}

// verdictPhrases are authoritative conformance verdicts no output may contain.
var verdictPhrases = []string{
	"pdf/a compliant", "pdf/a-compliant", "pdf/ua compliant", "is compliant",
	"fully compliant", "conformant", "is valid", "valid pdf/a", "pdf/a valid",
	"passed validation", "validation passed", "compliance: pass",
}

func assertNoVerdict(t *testing.T, label, s string) {
	t.Helper()
	low := strings.ToLower(s)
	for _, p := range verdictPhrases {
		if strings.Contains(low, p) {
			t.Errorf("%s contains verdict %q:\n%s", label, p, s)
		}
	}
}

func assertASCII(t *testing.T, label, s string) {
	t.Helper()
	for i := 0; i < len(s); i++ {
		if s[i] > 0x7e {
			t.Errorf("%s has non-ASCII byte 0x%02x at %d", label, s[i], i)
			return
		}
	}
}
