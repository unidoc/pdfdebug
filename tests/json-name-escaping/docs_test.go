package json_name_escaping_test

import (
	"strings"
	"testing"
)

// mdSection returns the text of the section headed heading in md, up to the
// next heading of the same level, or "".
func mdSection(md, heading string) string {
	i := strings.Index(md, "\n"+heading+"\n")
	if i < 0 {
		return ""
	}
	sec := md[i+len(heading)+2:]
	level := heading[:strings.Index(heading, " ")+1]
	if j := strings.Index(sec, "\n"+level); j >= 0 {
		sec = sec[:j]
	}
	return sec
}

func TestScriptingDocDescribesNameEscaping(t *testing.T) {
	sec := mdSection(readSource(t, "docs/cli/scripting.md"), "## Machine output")
	if sec == "" {
		t.Fatal("docs/cli/scripting.md has no `## Machine output` section")
	}
	for _, want := range []string{"UTF-8", "#xx", "#23", "qpdf", "n:", "--xobject", "pdfcpu"} {
		if !strings.Contains(sec, want) {
			t.Errorf("scripting.md Machine output does not mention %q", want)
		}
	}
}

func TestScriptingDocDescribesStreamNameTokens(t *testing.T) {
	sec := mdSection(readSource(t, "docs/cli/scripting.md"), "## Machine output")
	if sec == "" {
		t.Fatal("docs/cli/scripting.md has no `## Machine output` section")
	}
	sec = strings.Join(strings.Fields(sec), " ")
	for _, want := range []string{"`tokenized`", "`raw`", "`/Im#41 Do`"} {
		if !strings.Contains(sec, want) {
			t.Errorf("scripting.md Machine output does not mention %s", want)
		}
	}
}

func TestChangelogRecordsNameEscaping(t *testing.T) {
	s := readSource(t, "CHANGELOG.md")
	rel := mdSection(s, "## [Unreleased]")
	if rel == "" {
		t.Fatal("CHANGELOG.md has no Unreleased section")
	}
	fixed, changed := mdSection(rel, "### Fixed"), mdSection(rel, "### Changed")
	for _, want := range []string{"U+FFFD", "#xx", "--xobject", "--ops", "Do"} {
		if !strings.Contains(fixed, want) {
			t.Errorf("Unreleased Fixed does not mention %q", want)
		}
	}
	for _, want := range []string{"/Val#ff", "#23", "A#23c2"} {
		if !strings.Contains(changed, want) {
			t.Errorf("Unreleased Changed does not mention %q", want)
		}
	}
}
