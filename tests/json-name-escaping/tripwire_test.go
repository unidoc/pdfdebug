package json_name_escaping_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// jsonRun is one machine-output command run over the names fixture.
type jsonRun struct {
	command string // the command as the help names it, such as "dump tree"
	args    []string
	ndjson  bool // one JSON value per line
	exit    int
}

// jsonRuns lists every machine-output command the tripwire runs over the
// names fixture.
func jsonRuns() []jsonRun {
	f, g := namesPDF, changedPDF
	return []jsonRun{
		{"dump tree", []string{"dump", "tree", "--json", f}, false, 0},
		{"dump tree", []string{"dump", "tree", "--json", "--resolve", f}, false, 0},
		{"dump tree", []string{"dump", "tree", "--json", "--page", "1", f}, false, 0},
		{"dump object", []string{"dump", "object", "--json", "--ref", "1 0 R", f}, false, 0},
		{"dump object", []string{"dump", "object", "--json", "--resolve", "--ref", "1 0 R", f}, false, 0},
		{"dump object", []string{"dump", "object", "--json", "--resolve", "--ref", "10 0 R", f}, false, 0},
		{"dump stream", []string{"dump", "stream", "--json", "--page", "1", f}, false, 0},
		{"dump stream", []string{"dump", "stream", "--ops", "--page", "1", f}, true, 0},
		{"dump page", []string{"dump", "page", "--info", "1", "--json", f}, false, 0},
		{"dump page", []string{"dump", "page", "--info", "1", "--json", "--forms-recursive", f}, false, 0},
		{"dump font", []string{"dump", "font", "--json", "--ref", "7 0 R", f}, false, 0},
		{"dump font", []string{"dump", "font", "--json", "--glyphs", "--ref", "9 0 R", f}, false, 0},
		{"dump image", []string{"dump", "image", "--json", "--metadata", "--ref", "8 0 R", f}, false, 0},
		{"dump source", []string{"dump", "source", "--json", "--ref", "10 0 R", f}, false, 0},
		{"dump reverserefs", []string{"dump", "reverserefs", "--json", "--ref", "10 0 R", f}, false, 0},
		{"dump xref", []string{"dump", "xref", "--json", f}, false, 0},
		{"dump objects", []string{"dump", "objects", "--json", f}, false, 0},
		{"dump pages", []string{"dump", "pages", "--json", f}, false, 0},
		{"dump structure", []string{"dump", "structure", "--json", f}, false, 0},
		{"dump images", []string{"dump", "images", "--json", f}, false, 0},
		{"dump bytes", []string{"dump", "bytes", "--json", f}, false, 0},
		{"dump embedded", []string{"dump", "embedded", "--json", f}, false, 0},
		{"dump metadata", []string{"dump", "metadata", "--json", f}, false, 0},
		{"dump encryption", []string{"dump", "encryption", "--json", f}, false, 0},
		{"dump signatures", []string{"dump", "signatures", "--json", f}, false, 0},
		{"validate", []string{"validate", "--json", f}, false, 1},
		{"validate", []string{"validate", "--json", "--profile", "pdfua-1-structural", f}, false, 0},
		{"validate", []string{"validate", "--json", "--profile", "pdfcpu", f}, false, 1},
		{"validate", []string{"validate", "--json", "--profile", "syntax", f}, false, 0},
		{"diff", []string{"diff", "--json", "--full", f, g}, false, 1},
	}
}

// tripwireExclusions are command modes the tripwire does not run, with the
// reason. They exempt a mode only; the command itself is still run above.
var tripwireExclusions = map[string]string{
	"dump embedded --ref/--name":    "writes the embedded file's raw bytes to stdout, not JSON",
	"dump image without --metadata": "the JSON carries the image data as base64, not names",
}

// replacementPaths returns the JSON path of every string and object key in v
// that holds U+FFFD.
func replacementPaths(v any, path string) []string {
	var out []string
	switch x := v.(type) {
	case map[string]any:
		for k, c := range x {
			p := path + "." + k
			if strings.ContainsRune(k, '\uFFFD') {
				out = append(out, p+" (key)")
			}
			out = append(out, replacementPaths(c, p)...)
		}
	case []any:
		for i, c := range x {
			out = append(out, replacementPaths(c, fmt.Sprintf("%s[%d]", path, i))...)
		}
	case string:
		if strings.ContainsRune(x, '\uFFFD') {
			out = append(out, fmt.Sprintf("%s = %q", path, x))
		}
	}
	return out
}

func TestJSONOutputHasNoReplacementCharacter(t *testing.T) {
	requireFixtures(t)
	for _, r := range jsonRuns() {
		name := strings.Join(r.args[:len(r.args)-1], " ")
		t.Run(name, func(t *testing.T) {
			stdout, stderr, code := runCLI(t, r.args...)
			if code != r.exit {
				t.Fatalf("exit %d, want %d\nstderr: %s", code, r.exit, stderr)
			}
			docs := []string{stdout}
			if r.ndjson {
				docs = strings.Split(strings.TrimRight(stdout, "\n"), "\n")
			}
			for i, d := range docs {
				var v any
				if err := json.Unmarshal([]byte(d), &v); err != nil {
					t.Fatalf("output line %d does not decode: %v\n%s", i+1, err, d)
				}
				root := "$"
				if r.ndjson {
					root = fmt.Sprintf("line %d", i+1)
				}
				for _, p := range replacementPaths(v, root) {
					t.Errorf("U+FFFD at %s", p)
				}
			}
		})
	}
}

// The raw field of dump stream --json is the stream as text, so it shows
// U+FFFD for a raw byte of a name; nothing else in these outputs does.
func TestNameTokenOutputHasNoReplacementCharacter(t *testing.T) {
	requireFixtures(t)
	t.Run("dump stream --json", func(t *testing.T) {
		v := obj(t, runJSON(t, 0, "dump", "stream", "--json", "--page", "1", tokensPDF), "output")
		if !strings.ContainsRune(str(v, "raw"), '\uFFFD') {
			t.Errorf("raw holds no U+FFFD, want the stream as text: %q", str(v, "raw"))
		}
		delete(v, "raw")
		for _, p := range replacementPaths(v, "$") {
			t.Errorf("U+FFFD at %s", p)
		}
	})
	t.Run("dump stream --ops", func(t *testing.T) {
		stdout, stderr, code := runCLI(t, "dump", "stream", "--ops", "--page", "1", tokensPDF)
		if code != 0 {
			t.Fatalf("exit %d, want 0\nstderr: %s", code, stderr)
		}
		for i, line := range strings.Split(strings.TrimRight(stdout, "\n"), "\n") {
			var v any
			if err := json.Unmarshal([]byte(line), &v); err != nil {
				t.Fatalf("output line %d does not decode: %v\n%s", i+1, err, line)
			}
			for _, p := range replacementPaths(v, fmt.Sprintf("line %d", i+1)) {
				t.Errorf("U+FFFD at %s", p)
			}
		}
	})
	t.Run("dump structure --json", func(t *testing.T) {
		for _, p := range replacementPaths(runJSON(t, 0, "dump", "structure", "--json", tokensPDF), "$") {
			t.Errorf("U+FFFD at %s", p)
		}
	})
}

// helpCommands returns the commands the Commands block of `pdfdebug --help`
// names: "dump <resource>", "validate" and "diff".
func helpCommands(t *testing.T) []string {
	t.Helper()
	stdout, stderr, code := runCLI(t, "--help")
	if code != 0 {
		t.Fatalf("--help exit %d\nstderr: %s", code, stderr)
	}
	// The help text goes to stderr.
	stdout += stderr
	start := strings.Index(stdout, "\nCommands")
	if start < 0 {
		t.Fatalf("--help has no Commands block:\n%s", stdout)
	}
	var out []string
	for _, line := range strings.Split(stdout[start+1:], "\n")[1:] {
		if strings.TrimSpace(line) == "" {
			break
		}
		f := strings.Fields(line)
		switch {
		case len(f) >= 2 && f[0] == "dump":
			out = append(out, "dump "+f[1])
		case len(f) >= 1 && (f[0] == "validate" || f[0] == "diff"):
			out = append(out, f[0])
		}
	}
	if len(out) < 10 {
		t.Fatalf("read only %d commands from the help Commands block: %v", len(out), out)
	}
	return out
}

func TestTripwireRunsEveryHelpCommand(t *testing.T) {
	run := map[string]bool{}
	for _, r := range jsonRuns() {
		run[r.command] = true
	}
	help := helpCommands(t)
	inHelp := map[string]bool{}
	for _, c := range help {
		inHelp[c] = true
		if !run[c] {
			t.Errorf("the help names %q but the tripwire does not run it", c)
		}
	}
	for c := range run {
		if !inHelp[c] {
			t.Errorf("the tripwire runs %q, which the help does not name", c)
		}
	}
	for mode, reason := range tripwireExclusions {
		f := strings.Fields(mode)
		if len(f) < 2 || !inHelp[f[0]+" "+f[1]] || reason == "" {
			t.Errorf("exclusion %q names no help command or has no reason", mode)
		}
	}
}
