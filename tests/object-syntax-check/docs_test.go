package object_syntax_check_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// docText returns the repo file rel with every run of white space folded to
// one space, so a phrase matches across line wraps.
func docText(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(projectRoot(t), rel))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return strings.Join(strings.Fields(string(b)), " ")
}

// unreleasedAdded returns the "### Added" block of the Unreleased section of
// the folded CHANGELOG text.
func unreleasedAdded(t *testing.T, changelog string) string {
	t.Helper()
	i := strings.Index(changelog, "## [Unreleased]")
	if i < 0 {
		t.Fatal("CHANGELOG.md has no Unreleased section")
	}
	rel := changelog[i+len("## [Unreleased]"):]
	if j := strings.Index(rel, "## ["); j >= 0 {
		rel = rel[:j]
	}
	k := strings.Index(rel, "### Added ")
	if k < 0 {
		t.Fatal("Unreleased has no Added block")
	}
	sec := rel[k+len("### Added "):]
	if j := strings.Index(sec, "### "); j >= 0 {
		sec = sec[:j]
	}
	return sec
}

func mustMention(t *testing.T, where, text string, phrases ...string) {
	t.Helper()
	for _, p := range phrases {
		if !strings.Contains(text, p) {
			t.Errorf("%s does not mention %q", where, p)
		}
	}
}

// The validate reference names the five rules with their severities, says
// the offset is where the object starts and why qpdf's differs, and gives the
// exit codes, including exit 2 for a file changed or locked after the open.
func TestDocs_ValidateGuideDescribesTheSyntaxProfile(t *testing.T) {
	mustMention(t, "docs/cli/validate-and-diff.md", docText(t, "docs/cli/validate-and-diff.md"),
		"`--profile syntax` lists the objects pdfcpu cannot read as written.",
		"`object-unreadable` (error) is an object pdfcpu cannot parse at all",
		"`object-syntax` (error) is an object pdfcpu reads only by skipping or replacing part of it",
		"`object-header` (error) is an entry whose offset points at another object's header",
		"pdfcpu repairs some faults without an error even in strict mode, and those are not reported",
		"`object-null` (warning) is an object that reads as null with no parse error",
		"`xref-entry` (warning) is cross-reference data pdfcpu reads around",
		"The offset is where the object (`5 0 obj`) starts, as the cross-reference table gives it",
		"`qpdf --check`, which prints the token's offset, gives a larger number for the same object",
		"join the findings' `objRef` with the `offset` of each entry in `dump xref --json`",
		"The profile exits 1 on an `object-unreadable`, `object-syntax` or `object-header` finding, and when the check could not run after the open",
		"A file that does not open, a file that changed on disk and a file locked by another app exit 2",
		"\"Object syntax (pdfcpu parser)\"",
	)
}

func TestDocs_CLIUsageListsTheSyntaxProfile(t *testing.T) {
	mustMention(t, "docs/cli-usage.md", docText(t, "docs/cli-usage.md"),
		"### Find objects that fail to parse",
		"pdfdebug validate --profile syntax file.pdf",
		"`--profile syntax` for every object re-read with pdfcpu's strict parser",
	)
}

// The scripting guide's exit-code list names the three error rules and the
// exit 2 cases of the profile.
func TestDocs_ScriptingExitCodesCoverTheSyntaxProfile(t *testing.T) {
	mustMention(t, "docs/cli/scripting.md", docText(t, "docs/cli/scripting.md"),
		"Under `syntax` the error rules are `object-unreadable`",
		"`object-null` and `xref-entry` report warnings",
		"under `pdfcpu` or `syntax`, a file that changed on disk or was locked between the open and the check",
	)
}

func TestDocs_ChangelogRecordsTheSyntaxProfile(t *testing.T) {
	mustMention(t, "CHANGELOG.md Unreleased Added", unreleasedAdded(t, docText(t, "CHANGELOG.md")),
		"`validate --profile syntax` lists the objects pdfcpu cannot read as written",
		"`object-unreadable` (error)",
		"`object-null` (warning)",
		"`xref-entry` (warning)",
		"\"Object syntax (pdfcpu parser)\"",
	)
}
