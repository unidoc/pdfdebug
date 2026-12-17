// Package annotation_appearance_images_test checks `dump images` as a black
// box on files whose annotation appearance streams draw images: the entries,
// their owners and page lists, the error rows, the plain-text ANNOTS column
// and the exit codes. Page groups are not printed by the CLI, so the page
// group checks run the root module's unit tests.
//
// Run: cd tests/annotation-appearance-images && go test -count=1 ./...
package annotation_appearance_images_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// cliTimeout bounds one CLI run, so a walk that never terminates fails the
// case instead of hanging the suite.
const cliTimeout = 2 * time.Minute

// projectRoot walks up from the test directory to find the main module's go.mod.
func projectRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("failed to get working directory: %v", err)
	}
	for {
		if content, err := os.ReadFile(filepath.Join(dir, "go.mod")); err == nil {
			if strings.Contains(string(content), "module unidoc-pdf-debugger") {
				return dir
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatalf("could not find project root (no go.mod with module unidoc-pdf-debugger found)")
		}
		dir = parent
	}
}

var (
	cliBuildOnce sync.Once
	cliBinPath   string
	cliBuildErr  string
)

// buildCLI compiles the CLI binary once per test package and returns its path.
// The root is resolved outside the Once, because a t.Fatalf inside it would
// mark the Once done with no binary built.
func buildCLI(t *testing.T) string {
	t.Helper()
	root := projectRoot(t)
	cliBuildOnce.Do(func() {
		binName := "pdfdebug"
		if runtime.GOOS == "windows" {
			binName += ".exe"
		}
		tmpDir, err := os.MkdirTemp("", "pdfdebug-annotation-images-")
		if err != nil {
			cliBuildErr = "failed to create temp dir: " + err.Error()
			return
		}
		binPath := filepath.Join(tmpDir, binName)
		cmd := exec.Command("go", "build", "-o", binPath, "./cmd/cli/")
		cmd.Dir = root
		if output, err := cmd.CombinedOutput(); err != nil {
			cliBuildErr = "failed to build CLI binary: " + err.Error() + "\n" + string(output)
			return
		}
		cliBinPath = binPath
	})
	if cliBuildErr != "" {
		t.Fatalf("%s", cliBuildErr)
	}
	return cliBinPath
}

// runCLI executes the CLI binary with args and returns stdout, stderr and the
// exit code. A run past cliTimeout fails the test.
func runCLI(t *testing.T, args ...string) (stdout, stderr string, exitCode int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), cliTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, buildCLI(t), args...)
	var outBuf, errBuf strings.Builder
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("pdfdebug %s did not finish within %s", strings.Join(args, " "), cliTimeout)
	}
	if err != nil {
		exitErr, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("failed to run CLI: %v", err)
		}
		exitCode = exitErr.ExitCode()
	}
	return outBuf.String(), errBuf.String(), exitCode
}

// runGoTest runs the root module's in-package tests matching runPattern and
// fails when none match or any fails.
func runGoTest(t *testing.T, runPattern, pkgPath string) {
	t.Helper()
	cmd := exec.Command("go", "test", "-v", "-count=1", "-run", runPattern, pkgPath)
	cmd.Dir = projectRoot(t)
	output, err := cmd.CombinedOutput()
	out := string(output)
	if err != nil {
		t.Fatalf("delegated test failed:\n%s", out)
	}
	if strings.Contains(out, "no tests to run") || !strings.Contains(out, "--- PASS") {
		t.Fatalf("no unit tests matched pattern %q in %s:\n%s", runPattern, pkgPath, out)
	}
}

// testdataFile returns the absolute path of a committed testdata/ file.
func testdataFile(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(projectRoot(t), "testdata", filepath.FromSlash(name))
}

// annotationRef mirrors one element of an entry's annotations.
type annotationRef struct {
	ObjNum     int    `json:"objNum"`
	Gen        int    `json:"gen"`
	NodeID     string `json:"nodeId"`
	Subtype    string `json:"subtype"`
	FieldName  string `json:"fieldName"`
	Appearance string `json:"appearance"`
	State      string `json:"state"`
	PageNum    int    `json:"pageNum"`
	PageNodeID string `json:"pageNodeId"`
}

// imageEntry mirrors the fields of one `dump images --json` element these
// tests read.
type imageEntry struct {
	ObjNum           int             `json:"objNum"`
	Gen              int             `json:"gen"`
	NodeID           string          `json:"nodeId"`
	SMask            *string         `json:"smask"`
	FirstPage        int             `json:"firstPage"`
	PageCount        int             `json:"pageCount"`
	FirstPages       []int           `json:"firstPages"`
	FirstPageNodeIDs []string        `json:"firstPageNodeIds"`
	Err              string          `json:"error"`
	AnnotationCount  int             `json:"annotationCount"`
	Annotations      []annotationRef `json:"annotations"`
}

// dumpImagesJSON runs `dump images --json` on path, requires exit 0, nothing
// on stderr, and every element to carry the annotationCount and annotations
// keys, and returns the entries.
func dumpImagesJSON(t *testing.T, path string) []imageEntry {
	t.Helper()
	stdout, stderr, code := runCLI(t, "dump", "images", "--json", path)
	if code != 0 || stderr != "" {
		t.Fatalf("dump images --json exited %d, want 0 and no stderr\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &raw); err != nil {
		t.Fatalf("stdout is not a JSON array of objects: %v\nraw: %s", err, stdout)
	}
	for i, r := range raw {
		for _, k := range []string{"annotationCount", "annotations"} {
			if _, ok := r[k]; !ok {
				t.Fatalf("element %d has no %q key:\n%s", i, k, stdout)
			}
		}
		if string(r["annotations"]) == "null" {
			t.Fatalf("element %d marshals annotations null, want an array", i)
		}
	}
	var entries []imageEntry
	if err := json.Unmarshal([]byte(stdout), &entries); err != nil {
		t.Fatalf("stdout is not a JSON array of image entries: %v", err)
	}
	return entries
}

// dumpImagesPlain runs `dump images` in its plain-text default and requires
// exit 0.
func dumpImagesPlain(t *testing.T, path string) string {
	t.Helper()
	stdout, stderr, code := runCLI(t, "dump", "images", path)
	if code != 0 {
		t.Fatalf("dump images exited %d, want 0\nstdout: %s\nstderr: %s", code, stdout, stderr)
	}
	return stdout
}

// parseTable splits a plain-text table into rows keyed by header name, using
// the header's column starts; cells are padded to those columns.
func parseTable(t *testing.T, out string) []map[string]string {
	t.Helper()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "REF") {
		t.Fatalf("output does not start with a REF header:\n%s", out)
	}
	header := lines[0]
	names := strings.Fields(header)
	starts := make([]int, len(names))
	from := 0
	for i, n := range names {
		idx := strings.Index(header[from:], n)
		starts[i] = from + idx
		from = starts[i] + len(n)
	}
	var rows []map[string]string
	for _, line := range lines[1:] {
		r := map[string]string{}
		for i, n := range names {
			if starts[i] >= len(line) {
				r[n] = ""
				continue
			}
			end := len(line)
			if i+1 < len(names) && starts[i+1] < end {
				end = starts[i+1]
			}
			r[n] = strings.TrimSpace(line[starts[i]:end])
		}
		rows = append(rows, r)
	}
	return rows
}

// objNums lists the object numbers of entries, error rows as 0.
func objNums(entries []imageEntry) []int {
	out := make([]int, len(entries))
	for i, e := range entries {
		out[i] = e.ObjNum
	}
	return out
}

// entryFor returns the image entry for objNum, failing when there is none.
func entryFor(t *testing.T, entries []imageEntry, objNum int) imageEntry {
	t.Helper()
	for _, e := range entries {
		if e.NodeID != "" && e.ObjNum == objNum {
			return e
		}
	}
	t.Fatalf("no entry for object %d in %+v", objNum, entries)
	return imageEntry{}
}

// owner builds the expected owner of annotation objNum (0 for a direct
// dictionary) on page pageNum, whose /Page is object pageObj.
func owner(objNum int, subtype, fieldName, appearance, state string, pageNum, pageObj int) annotationRef {
	o := annotationRef{ObjNum: objNum, Subtype: subtype, FieldName: fieldName, Appearance: appearance, State: state,
		PageNum: pageNum, PageNodeID: nodeID(pageObj)}
	if objNum != 0 {
		o.NodeID = nodeID(objNum)
	}
	return o
}

func nodeID(objNum int) string {
	return "obj:0:" + strconv.Itoa(objNum)
}
