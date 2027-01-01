package ua_structural_rules_test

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

// unreleased returns the text of the "### heading" block inside the
// Unreleased section of the folded CHANGELOG text.
func unreleased(t *testing.T, changelog, heading string) string {
	t.Helper()
	i := strings.Index(changelog, "## [Unreleased]")
	if i < 0 {
		t.Fatal("CHANGELOG.md has no Unreleased section")
	}
	rel := changelog[i+len("## [Unreleased]"):]
	if j := strings.Index(rel, "## ["); j >= 0 {
		rel = rel[:j]
	}
	k := strings.Index(rel, "### "+heading+" ")
	if k < 0 {
		t.Fatalf("Unreleased has no %s block", heading)
	}
	sec := rel[k+len("### "+heading+" "):]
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

// The exit-code lists name both role-mapping and OBJR link rules as error rules.
func TestDocsNameRoleMapAndOBJRRulesAsErrors(t *testing.T) {
	mustMention(t, "docs/cli/scripting.md", docText(t, "docs/cli/scripting.md"),
		"`struct-type-standard` (an `/S` that `/RoleMap` does not take to a standard structure type, a `/RoleMap` cycle, a remapped standard type, or a `/RoleMap` entry that cannot be read)",
		"`objr-struct-parent` (an OBJR whose object does not point back to its element through `/StructParent` and the ParentTree)",
	)
	mustMention(t, "docs/cli-usage.md", docText(t, "docs/cli-usage.md"),
		"`struct-type-standard` and `objr-struct-parent` report errors and exit 1",
		"`/RoleMap` takes to a standard structure type",
		"points back to its element through `/StructParent`",
	)
}

// validate-and-diff.md lists role mapping and OBJR links as checked, and keeps
// annotations no OBJR names in the not-read list.
func TestValidateDocListsRoleMappingAsChecked(t *testing.T) {
	doc := docText(t, "docs/cli/validate-and-diff.md")
	mustMention(t, "docs/cli/validate-and-diff.md", doc,
		"its role mapping to a standard structure type",
		"the `/StructParent` link of each object an OBJR names",
		"annotations no OBJR names",
	)
	if strings.Contains(doc, "fonts, role mapping") {
		t.Error("docs/cli/validate-and-diff.md still lists role mapping as not read")
	}
}

func TestChangelogRecordsRoleMapAndOBJRRules(t *testing.T) {
	log := docText(t, "CHANGELOG.md")
	mustMention(t, "Unreleased Added", unreleased(t, log, "Added"),
		"`struct-type-standard` follows each structure element's `/S` through `/RoleMap`",
		"`objr-struct-parent` reports an OBJR whose object has no `/StructParent`",
	)
	mustMention(t, "Unreleased Changed", unreleased(t, log, "Changed"),
		"`validate --profile pdfua-1-structural` now exits 1 on a structure type that is not standard after `/RoleMap`",
		"Either rule not evaluated also exits 1",
	)
}
