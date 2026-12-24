package wails_version_contract_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

const (
	bumpScript   = "scripts/bump-wails.sh"
	contractFile = "tests/wails-version-contract/version_contract_test.go"

	// A made-up release: the stubs answer for it, so nothing reaches the network.
	bumpVersion = "v3.99.0"
	bumpRuntime = "3.99.0"

	// The lockfile records the registry a package came from.
	npmRegistry = "--registry=https://registry.npmjs.org/"
)

// toolStub stands in for go and npm. It logs each call with the name of the
// directory it ran in, fails when that log line contains $STUB_FAIL, and answers
// `npm view` with the requested version unless $STUB_UNPUBLISHED is set.
const toolStub = `#!/bin/sh
call="$(basename "$0") $*"
line="$(basename "$PWD"): $call"
echo "$line" >>"$STUB_LOG"
if [ -n "$STUB_FAIL" ]; then
  case "$line" in *"$STUB_FAIL"*) echo "stub failure: $call" >&2; exit 1 ;; esac
fi
case "$call" in
  "npm view "*)
    [ -n "$STUB_UNPUBLISHED" ] && exit 0
    for arg in "$@"; do
      case "$arg" in @wailsio/runtime@*) echo "${arg##*@}" ;; esac
    done ;;
esac
exit 0
`

// bumpTree is a temp copy of the bump script and the files that carry a Wails
// pin, with stub go and npm commands kept outside the copy.
type bumpTree struct {
	root, bin, log string
}

func newBumpTree(t *testing.T) *bumpTree {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("scripts/bump-wails.sh runs on macOS and Linux")
	}
	for _, tool := range []string{"bash", "perl"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	src := projectRoot(t)
	tmp := t.TempDir()
	tree := &bumpTree{root: filepath.Join(tmp, "tree"), bin: filepath.Join(tmp, "bin"), log: filepath.Join(tmp, "calls.log")}
	for _, rel := range []string{
		bumpScript, contractFile,
		"go.mod", "go.sum", "frontend/package.json", "frontend/package-lock.json",
		".github/workflows/ci.yml", ".github/workflows/release.yml",
		"README.md", "CONTRIBUTING.md", "CHANGELOG.md",
	} {
		from := filepath.Join(src, filepath.FromSlash(rel))
		info, err := os.Stat(from)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(from)
		if err != nil {
			t.Fatal(err)
		}
		tree.write(t, rel, string(data), info.Mode().Perm())
	}
	if err := os.MkdirAll(filepath.Join(tree.root, "tests", "open-source-docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tree.bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"go", "npm"} {
		if err := os.WriteFile(filepath.Join(tree.bin, name), []byte(toolStub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return tree
}

func (b *bumpTree) write(t *testing.T, rel, content string, mode fs.FileMode) {
	t.Helper()
	path := filepath.Join(b.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// run executes the copied script by its relative path, with the stubs first on
// PATH, and returns its exit code, its output and the stub calls it made.
func (b *bumpTree) run(t *testing.T, env []string, args ...string) (int, string, []string) {
	t.Helper()
	if err := os.RemoveAll(b.log); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.FromSlash(bumpScript), args...)
	cmd.Dir = b.root
	cmd.Env = append(os.Environ(),
		"PATH="+b.bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"STUB_LOG="+b.log, "STUB_FAIL=", "STUB_UNPUBLISHED=")
	cmd.Env = append(cmd.Env, env...)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("run %s: %v", bumpScript, err)
	}
	data, err := os.ReadFile(b.log)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	var calls []string
	if len(data) > 0 {
		calls = strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	return cmd.ProcessState.ExitCode(), string(out), calls
}

// snapshot returns every file of the copy by its slash-separated path.
func (b *bumpTree) snapshot(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(b.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(b.root, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// bumped returns files with every text pin moved to the bump version. The stubs
// leave go.mod, go.sum, package.json and the lockfile alone, so those stay.
func bumped(t *testing.T, files map[string]string) map[string]string {
	t.Helper()
	want := map[string]string{}
	for rel, content := range files {
		want[rel] = content
	}
	for _, r := range []struct{ file, old, new string }{
		{".github/workflows/ci.yml", "wails3@" + goWailsTarget, "wails3@" + bumpVersion},
		{".github/workflows/release.yml", "wails3@" + goWailsTarget, "wails3@" + bumpVersion},
		{"README.md", goWailsTarget, bumpVersion},
		{"CONTRIBUTING.md", goWailsTarget, bumpVersion},
		{contractFile, `const goWailsTarget = "` + goWailsTarget + `"`, `const goWailsTarget = "` + bumpVersion + `"`},
		{contractFile, `const runtimeTarget = "` + runtimeTarget + `"`, `const runtimeTarget = "` + bumpRuntime + `"`},
	} {
		if !strings.Contains(want[r.file], r.old) {
			t.Fatalf("%s does not contain %q", r.file, r.old)
		}
		want[r.file] = strings.ReplaceAll(want[r.file], r.old, r.new)
	}
	return want
}

// expectFiles reports each file and line where got differs from want.
func expectFiles(t *testing.T, got, want map[string]string) {
	t.Helper()
	for rel := range got {
		if _, ok := want[rel]; !ok {
			t.Errorf("unexpected new file %s", rel)
		}
	}
	for rel, content := range want {
		if got[rel] == content {
			continue
		}
		g, w := strings.Split(got[rel], "\n"), strings.Split(content, "\n")
		if len(g) != len(w) {
			t.Errorf("%s has %d lines, want %d", rel, len(g), len(w))
			continue
		}
		for i := range w {
			if g[i] != w[i] {
				t.Errorf("%s:%d = %q, want %q", rel, i+1, g[i], w[i])
			}
		}
	}
}

// callIndex returns the position of the first call holding all of words, or -1.
func callIndex(calls []string, words ...string) int {
	return slices.IndexFunc(calls, func(call string) bool {
		fields := strings.Fields(call)
		for _, w := range words {
			if !slices.Contains(fields, w) {
				return false
			}
		}
		return true
	})
}

func TestBumpScriptMovesEveryPin(t *testing.T) {
	tree := newBumpTree(t)
	want := bumped(t, tree.snapshot(t))

	code, out, calls := tree.run(t, nil, bumpVersion)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, out)
	}
	expectFiles(t, tree.snapshot(t), want)

	last := -1
	for _, words := range [][]string{
		{"npm", "view", "@wailsio/runtime@" + bumpRuntime, npmRegistry},
		{"tree:", "go", "get", "github.com/wailsapp/wails/v3@" + bumpVersion},
		{"tree:", "go", "mod", "tidy"},
		{"npm", "install", "--prefix", "frontend", "--save-exact", "@wailsio/runtime@" + bumpRuntime, npmRegistry, "--legacy-peer-deps=false"},
		{"wails-version-contract:", "go", "test", "-count=1"},
		{"open-source-docs:", "go", "test", "-count=1"},
	} {
		i := callIndex(calls, words...)
		if i < 0 {
			t.Errorf("no call with %q in:\n%s", words, strings.Join(calls, "\n"))
			continue
		}
		if i < last {
			t.Errorf("call %q runs too early in:\n%s", words, strings.Join(calls, "\n"))
		}
		last = i
	}
	// A filter that matches no test passes without checking anything.
	if i := callIndex(calls, "go", "test", "-run"); i >= 0 {
		t.Errorf("call %q filters the pin suites, want them run whole", calls[i])
	}
}

func TestBumpScriptIgnoresCDPATH(t *testing.T) {
	tree, other := newBumpTree(t), newBumpTree(t)
	want, untouched := bumped(t, tree.snapshot(t)), other.snapshot(t)

	code, out, _ := tree.run(t, []string{"CDPATH=" + other.root}, bumpVersion)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, out)
	}
	expectFiles(t, tree.snapshot(t), want)
	expectFiles(t, other.snapshot(t), untouched)
}

func TestBumpScriptKeepsTheTextAroundAPin(t *testing.T) {
	tree := newBumpTree(t)
	const module = "github.com/wailsapp/wails/v3/cmd/wails3@"
	line := func(first, second, third string) string {
		return "\nInstall " + module + first + ", not (" + module + second + "). Then " + module + third + ".\n"
	}
	readme := tree.snapshot(t)["README.md"]
	tree.write(t, "README.md", readme+line("v3.0.0", "v3.0.0-beta.18", "v3.0.0-alpha2.117"), 0o644)

	if code, out, _ := tree.run(t, nil, bumpVersion); code != 0 {
		t.Fatalf("exit code = %d, want 0:\n%s", code, out)
	}
	if got, want := tree.snapshot(t)["README.md"], line(bumpVersion, bumpVersion, bumpVersion); !strings.HasSuffix(got, want) {
		t.Errorf("README.md ends with %q, want %q", got[strings.LastIndex(got, "\nInstall"):], want)
	}
}

func TestBumpScriptRerunChangesNothing(t *testing.T) {
	tree := newBumpTree(t)
	if code, out, _ := tree.run(t, nil, bumpVersion); code != 0 {
		t.Fatalf("first run: exit code = %d, want 0:\n%s", code, out)
	}
	before := tree.snapshot(t)
	if code, out, _ := tree.run(t, nil, bumpVersion); code != 0 {
		t.Fatalf("second run: exit code = %d, want 0:\n%s", code, out)
	}
	expectFiles(t, tree.snapshot(t), before)
}

func TestBumpScriptRejectsBadArguments(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"no argument", nil},
		{"two arguments", []string{bumpVersion, "v3.99.1"}},
		{"latest", []string{"latest"}},
		{"nightly", []string{"v3.99.0-nightly.20261216"}},
		{"v2 tag", []string{"v2.10.0"}},
		{"no v prefix", []string{bumpRuntime}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newBumpTree(t)
			before := tree.snapshot(t)
			code, out, calls := tree.run(t, nil, tc.args...)
			if code != 2 {
				t.Errorf("exit code = %d, want 2:\n%s", code, out)
			}
			if len(calls) != 0 {
				t.Errorf("tools were called before the argument was rejected:\n%s", strings.Join(calls, "\n"))
			}
			expectFiles(t, tree.snapshot(t), before)
		})
	}
}

func TestBumpScriptStopsWhenTheVersionIsNotPublished(t *testing.T) {
	for _, tc := range []struct{ name, env string }{
		{"missing from the Go proxy", "STUB_FAIL=go list"},
		{"npm view prints nothing", "STUB_UNPUBLISHED=1"},
		{"npm view fails", "STUB_FAIL=npm view"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := newBumpTree(t)
			before := tree.snapshot(t)
			code, out, calls := tree.run(t, []string{tc.env}, bumpVersion)
			if code == 0 {
				t.Errorf("exit code = 0, want a failure:\n%s", out)
			}
			if len(calls) == 0 {
				t.Error("the script never looked the version up")
			}
			for _, words := range [][]string{{"go", "get"}, {"go", "mod", "tidy"}, {"npm", "install"}} {
				if callIndex(calls, words...) >= 0 {
					t.Errorf("%q ran for a version that is not published:\n%s", words, strings.Join(calls, "\n"))
				}
			}
			expectFiles(t, tree.snapshot(t), before)
		})
	}
}

func TestBumpScriptRerunCompletesAFailedBump(t *testing.T) {
	tree := newBumpTree(t)
	before := tree.snapshot(t)
	want := bumped(t, before)

	if code, out, _ := tree.run(t, []string{"STUB_FAIL=npm install"}, bumpVersion); code == 0 {
		t.Fatalf("exit code = 0 with npm install failing, want a failure:\n%s", out)
	}
	// go get has moved go.mod by the time npm install fails; the stub does not.
	moved := regexp.MustCompile(`(github\.com/wailsapp/wails/v3) v\S+`).ReplaceAllString(before["go.mod"], "$1 "+bumpVersion)
	tree.write(t, "go.mod", moved, 0o644)
	want["go.mod"] = moved

	if code, out, _ := tree.run(t, nil, bumpVersion); code != 0 {
		t.Fatalf("rerun: exit code = %d, want 0:\n%s", code, out)
	}
	expectFiles(t, tree.snapshot(t), want)
}

func TestBumpScriptFailsWhenAPinSuiteFails(t *testing.T) {
	for _, suite := range []string{"wails-version-contract", "open-source-docs"} {
		t.Run(suite, func(t *testing.T) {
			tree := newBumpTree(t)
			code, out, calls := tree.run(t, []string{"STUB_FAIL=" + suite + ": go test"}, bumpVersion)
			if callIndex(calls, suite+":", "go", "test") < 0 {
				t.Fatalf("the script did not run %s:\n%s", suite, out)
			}
			if code == 0 {
				t.Errorf("exit code = 0 with %s failing, want a failure:\n%s", suite, out)
			}
		})
	}
}
