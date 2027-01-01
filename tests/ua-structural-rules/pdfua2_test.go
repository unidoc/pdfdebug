package ua_structural_rules_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

const ua2Profile = "pdfua-2-structural"

// ua2Rules is every pdfua-2-structural rule in registry order with its
// severity and spec reference.
var ua2Rules = []struct{ id, severity, specRef string }{
	{"marked", "warning", "ISO 14289-2:2024, 6.2; ISO 32000-2:2020, 14.8.1"},
	{"struct-tree-root", "warning", "ISO 14289-2:2024, 8.2.1; ISO 32000-2:2020, 14.7.2"},
	{"lang", "warning", "ISO 14289-2:2024, 8.4.4"},
	{"marked-content-balance", "warning", "ISO 14289-2:2024, 6.2; ISO 32000-2:2020, 14.6.1"},
	{"mcid-unique", "warning", "ISO 14289-2:2024, 6.2; ISO 32000-2:2020, 14.7.5.2"},
	{"mcid-in-parent-tree", "error", "ISO 14289-2:2024, 8.2.2; ISO 32000-2:2020, 14.7.5.4"},
	{"mcid-not-nested", "warning", "ISO 14289-2:2024, 6.2; ISO 32000-2:2020, 14.7.5.1.1"},
	{"struct-elem-type", "error", "ISO 14289-2:2024, 8.2.4; ISO 32000-2:2020, 14.7.2"},
	{"struct-type-standard", "error", "ISO 14289-2:2024, 8.2.4; ISO 32000-2:2020, 14.7.3, 14.7.4.2, 14.8.4, 14.8.6"},
	{"struct-namespace", "warning", "ISO 14289-2:2024, 6.2, 8.2.4; ISO 32000-2:2020, 14.7.2, 14.7.4.2, 14.8.6.2"},
	{"objr-struct-parent", "error", "ISO 14289-2:2024, 6.2, 8.9.2.1; ISO 32000-2:2020, 14.7.5.3, 14.7.5.4"},
}

// ua2CleanFixtures are the ua2-structural fixtures without a fault.
var ua2CleanFixtures = []string{
	"ua2-structural-clean.pdf", "ua2-structural-pdf2-types.pdf",
	"ua2-structural-namespace-chain.pdf", "ua2-structural-mathml.pdf",
	"ua2-structural-objr-linked.pdf",
}

// ua2FaultFixtures are the ua2-structural fixtures with a fault: the one rule
// each trips, the object the finding is on, text its message has, and the
// failed rule its veraPDF golden adds over the clean one, or noSignal.
var ua2FaultFixtures = []struct {
	file, rule, objRef, message, signal string
}{
	{"ua2-structural-unmapped-type.pdf", "struct-type-standard", "12 0 R", "/S /Foo in namespace http://example.com/a", "8.2.4-1"},
	{"ua2-structural-type-of-other-namespace.pdf", "struct-type-standard", "12 0 R", "/S /Title in the default namespace", "8.2.4-1"},
	{"ua2-structural-namespace-cycle.pdf", "struct-type-standard", "12 0 R", "role mapping returns to /Foo in namespace http://example.com/a", "8.2.4-2"},
	{"ua2-structural-same-namespace-mapping.pdf", "struct-type-standard", "12 0 R", "is role mapped to /Bar in the same namespace", "8.2.4-3"},
	{"ua2-structural-standard-to-custom.pdf", "struct-type-standard", "12 0 R", "is a standard structure type that role mapping takes to /Foo", "8.2.4-4"},
	{"ua2-structural-namespace-not-listed.pdf", "struct-namespace", "14 0 R", "http://example.com/a", noSignal},
	{"ua2-structural-default-namespace.pdf", "struct-namespace", "12 0 R", "has no /NS", noSignal},
	{"ua2-structural-standard-remapped.pdf", "struct-namespace", "14 0 R", "has no /NS", noSignal},
	{"ua2-structural-empty-s.pdf", "struct-elem-type", "12 0 R", "has no usable /S", "8.2.4-1"},
	{"ua2-structural-orphan-mcid.pdf", "mcid-in-parent-tree", "3 0 R", "page 1: MCID 2", "8.2.2-1"},
	{"ua2-structural-objr-no-struct-parent.pdf", "objr-struct-parent", "14 0 R", "has no /StructParent", noSignal},
	{"ua2-structural-objr-wrong-element.pdf", "objr-struct-parent", "14 0 R", "names 11 0 R, not 15 0 R", "8.2.5.20-1"},
}

// requireUA2Rules checks that r lists every rule of the profile in order, all
// evaluated, with n findings on rule, one on each rule in also and none on the
// others.
func requireUA2Rules(t *testing.T, r validationResult, rule string, n int, also ...string) {
	t.Helper()
	if r.Profile != ua2Profile || len(r.Rules) != len(ua2Rules) {
		t.Fatalf("result of %q lists %d rules, want %s with %d", r.Profile, len(r.Rules), ua2Profile, len(ua2Rules))
	}
	for i, w := range ua2Rules {
		g := r.Rules[i]
		if g.RuleID != w.id || g.Severity != w.severity || g.SpecRef != w.specRef {
			t.Errorf("rule %d = %s %s %q, want %s %s %q", i, g.RuleID, g.Severity, g.SpecRef, w.id, w.severity, w.specRef)
		}
		want := 0
		if g.RuleID == rule {
			want = n
		} else if slices.Contains(also, g.RuleID) {
			want = 1
		}
		if !g.Evaluated || g.Findings != want {
			t.Errorf("rule %s = %+v, want evaluated with %d findings: %+v", g.RuleID, g, want, problemsOf(r, g.RuleID))
		}
	}
}

func ua2Severity(rule string) string {
	for _, r := range ua2Rules {
		if r.id == rule {
			return r.severity
		}
	}
	return ""
}

func TestValidateUA2_CleanFixturesHaveNoFindingAndExitZero(t *testing.T) {
	for _, file := range ua2CleanFixtures {
		t.Run(file, func(t *testing.T) {
			r, code := validateProfileJSON(t, ua2Profile, fixture(t, file))
			if code != 0 {
				t.Errorf("exit = %d, want 0", code)
			}
			requireUA2Rules(t, r, "", 0)
			if len(r.Problems) != 0 || r.Summary != (summary{}) {
				t.Errorf("problems %+v summary %+v, want none", r.Problems, r.Summary)
			}
		})
	}
}

func TestValidateUA2_FaultFixturesTripOneRule(t *testing.T) {
	for _, tc := range ua2FaultFixtures {
		t.Run(tc.file, func(t *testing.T) {
			path := fixture(t, tc.file)
			r, code := validateProfileJSON(t, ua2Profile, path)
			severity, wantCode, wantSummary := ua2Severity(tc.rule), 1, summary{Errors: 1}
			if severity == "warning" {
				wantCode, wantSummary = 0, summary{Warnings: 1}
			}
			if code != wantCode || r.Summary != wantSummary {
				t.Errorf("exit %d summary %+v, want %d %+v", code, r.Summary, wantCode, wantSummary)
			}
			requireUA2Rules(t, r, tc.rule, 1)
			if len(r.Problems) != 1 {
				t.Fatalf("problems = %+v, want exactly one", r.Problems)
			}
			p := r.Problems[0]
			if p.RuleID != tc.rule || p.Profile != ua2Profile || p.Severity != severity {
				t.Errorf("problem %+v, want a %s of %s", p, severity, tc.rule)
			}
			if p.ObjRef != tc.objRef || p.ObjNodeID != nodeIDOf(t, tc.objRef) || !strings.Contains(p.Message, tc.message) {
				t.Errorf("problem %+v, want it on %s with %q", p, tc.objRef, tc.message)
			}

			stdout, _, plainCode := runCLI(t, "validate", "--profile", ua2Profile, path)
			if plainCode != wantCode || !strings.Contains(stdout, tc.message) || !strings.Contains(stdout, "PDF/UA-2") {
				t.Errorf("plain exit %d, want %d and output naming PDF/UA-2 and %q:\n%s", plainCode, wantCode, tc.message, stdout)
			}
		})
	}
}

// A type both profiles judge gets each profile's own answer.
func TestValidateUA2_AcceptsWhatOnlyPDF20MakesStandard(t *testing.T) {
	for _, file := range []string{"ua2-structural-pdf2-types.pdf", "ua2-structural-namespace-chain.pdf", "ua2-structural-standard-remapped.pdf"} {
		t.Run(file, func(t *testing.T) {
			if _, code := validateJSON(t, fixture(t, file)); code != 1 {
				t.Errorf("%s exit = %d, want 1", uaProfile, code)
			}
			if _, code := validateProfileJSON(t, ua2Profile, fixture(t, file)); code != 0 {
				t.Errorf("%s exit = %d, want 0", ua2Profile, code)
			}
		})
	}
}

func TestValidateUA2_ContentWarningsExitZero(t *testing.T) {
	for _, tc := range []struct{ file, rule string }{
		{"ua-structural-unbalanced.pdf", "marked-content-balance"},
		{"ua-structural-duplicate-mcid.pdf", "mcid-unique"},
		{"ua-structural-nested-mcid.pdf", "mcid-not-nested"},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			r, code := validateProfileJSON(t, ua2Profile, fixture(t, tc.file))
			if code != 0 || r.Summary != (summary{Warnings: 2}) {
				t.Errorf("exit %d summary %+v, want 0 with 2 warnings", code, r.Summary)
			}
			// The elements of these files have no /NS.
			requireUA2Rules(t, r, tc.rule, 1, "struct-namespace")
		})
	}
}

func TestValidateUA2_UntaggedFileHasOnlyWarnings(t *testing.T) {
	r, code := validateProfileJSON(t, ua2Profile, fixture(t, "untagged.pdf"))
	if code != 0 || r.Summary != (summary{Warnings: 3}) {
		t.Errorf("exit %d summary %+v, want 0 with 3 warnings", code, r.Summary)
	}
}

func TestValidateUA2_EncryptedFileIsOperationalError(t *testing.T) {
	_, stderr, code := runCLI(t, "validate", "--profile", ua2Profile, fixture(t, "encrypted.pdf"))
	if code != 2 || strings.Contains(stderr, "unknown profile") {
		t.Errorf("exit = %d stderr %q, want 2 for the file, not the profile", code, stderr)
	}
}

func TestValidateUA2_ErrorRuleNotEvaluatedExitsOne(t *testing.T) {
	r, code := validateProfileJSON(t, ua2Profile, writeTemp(t, "incomplete-parent-tree.pdf", incompleteParentTreePDF()))
	if ri := ruleByID(t, r, "objr-struct-parent"); code != 1 || ri.Evaluated {
		t.Errorf("exit %d with %+v, want 1 with the rule not evaluated", code, ri)
	}
}

// longRoleMapNSPDF is a tagged document whose structure element 7 has /S /C0
// in a namespace dictionary without an /NS string, which maps /C0 to /C1 and
// so on for n steps and the last type to loop, or to PDF 2.0 /P when loop is
// "".
func longRoleMapNSPDF(n int, loop string) []byte {
	var m strings.Builder
	for i := 0; i < n-1; i++ {
		fmt.Fprintf(&m, "/C%d [/C%d 8 0 R] ", i, i+1)
	}
	last := "[/P 9 0 R]"
	if loop != "" {
		last = "[" + loop + " 8 0 R]"
	}
	fmt.Fprintf(&m, "/C%d %s", n-1, last)
	return pdfDoc([]string{
		// 1 catalog
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en-US) /StructTreeRoot 5 0 R /ViewerPreferences << /DisplayDocTitle true >> /Metadata 4 0 R >>",
		// 2 pages
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		// 3 page
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> >>",
		// 4 metadata
		streamObj("/Type /Metadata /Subtype /XML", xmpPacket),
		// 5 structure tree root
		"<< /Type /StructTreeRoot /K [6 0 R] /Namespaces [8 0 R 9 0 R] >>",
		// 6 Document
		"<< /Type /StructElem /S /Document /NS 9 0 R /P 5 0 R /K [7 0 R] >>",
		// 7 element at the start of the chain
		"<< /Type /StructElem /S /C0 /NS 8 0 R /P 6 0 R >>",
		// 8 namespace without an /NS string
		"<< /Type /Namespace /RoleMapNS << " + m.String() + " >> >>",
		// 9 PDF 2.0 namespace
		"<< /Type /Namespace /NS (http://iso.org/pdf2/ssn) >>",
		// 10 info
		"<< /Title (Many MCIDs) >>",
	})
}

func TestValidateUA2_LongAndCyclicNamespaceMappings(t *testing.T) {
	cases := []struct {
		name    string
		pdf     []byte
		exit    int
		message string
	}{
		{"within the step limit", longRoleMapNSPDF(1000, ""), 0, ""},
		{"over the step limit", longRoleMapNSPDF(20000, ""), 1, "role mapping has more than 1000 steps; not followed further"},
		{"cycle", longRoleMapNSPDF(500, "/C0"), 1, "role mapping returns to /C0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, code := validateProfileJSON(t, ua2Profile, writeTemp(t, "chain.pdf", tc.pdf))
			if code != tc.exit {
				t.Errorf("exit = %d, want %d", code, tc.exit)
			}
			ps := problemsOf(r, "struct-type-standard")
			if tc.message == "" {
				if len(ps) != 0 {
					t.Errorf("findings = %+v, want none", ps)
				}
				return
			}
			if len(ps) != 1 || ps[0].ObjRef != "7 0 R" || !strings.Contains(ps[0].Message, tc.message) {
				t.Errorf("findings = %+v, want one on 7 0 R with %q", ps, tc.message)
			}
		})
	}
}

// ua2AddedSignals returns the signals the ua2 golden of file adds over the
// clean fixture's.
func ua2AddedSignals(t *testing.T, file string) []string {
	t.Helper()
	base := signals(readGolden(t, "ua2", "ua2-structural-clean.pdf"))
	var added []string
	for _, s := range signals(readGolden(t, "ua2", file)) {
		if !slices.Contains(base, s) {
			added = append(added, s)
		}
	}
	return added
}

func TestVeraPDFUA2Goldens_CleanFixturesAreCompliant(t *testing.T) {
	for _, file := range ua2CleanFixtures {
		if g := readGolden(t, "ua2", file); !g.Compliant || len(signals(g)) != 0 {
			t.Errorf("%s golden = %+v, want compliant with no failed rule or log", file, g)
		}
	}
}

func TestVeraPDFUA2Goldens_FaultSignalsMapToTheirRule(t *testing.T) {
	for _, tc := range ua2FaultFixtures {
		t.Run(tc.file, func(t *testing.T) {
			var want []string
			if tc.signal != noSignal {
				want = []string{tc.signal}
			}
			if added := ua2AddedSignals(t, tc.file); !slices.Equal(added, want) {
				t.Errorf("golden adds %q over the clean golden, want %q", added, want)
			}
			r, _ := validateProfileJSON(t, ua2Profile, fixture(t, tc.file))
			if ri := ruleByID(t, r, tc.rule); !ri.Evaluated || ri.Findings == 0 {
				t.Errorf("rule %s = %+v, want it to fire", tc.rule, ri)
			}
		})
	}
}

func TestDocsNameThePDFUA2Profile(t *testing.T) {
	for _, file := range []string{
		"README.md", "docs/cli-usage.md", "docs/cli/validate-and-diff.md", "docs/cli/scripting.md", "CHANGELOG.md",
	} {
		mustMention(t, file, docText(t, file), ua2Profile)
	}
	mustMention(t, "docs/cli/scripting.md", docText(t, "docs/cli/scripting.md"), "`struct-namespace`")
	mustMention(t, "docs/cli/validate-and-diff.md", docText(t, "docs/cli/validate-and-diff.md"), "`/RoleMapNS`")
}

// The docs say which files the profile is for, which of its rules decide the
// exit code and what it leaves unchecked.
func TestDocsDescribeThePDFUA2Profile(t *testing.T) {
	mustMention(t, "docs/cli/scripting.md", docText(t, "docs/cli/scripting.md"),
		"`pdfua-2-structural` they are the same four",
		"`struct-namespace` report warnings",
	)
	mustMention(t, "docs/cli-usage.md", docText(t, "docs/cli-usage.md"),
		"PDF 2.0 file tagged for PDF/UA-2",
		"`pdfua-2-structural` has the same error rules",
	)
	mustMention(t, "docs/cli/validate-and-diff.md", docText(t, "docs/cli/validate-and-diff.md"),
		"PDF 2.0 file tagged for PDF/UA-2",
		"`struct-namespace`, a warning",
		"the root's only child is a PDF 2.0 `Document`",
		"which types may contain which",
		"(`H`, `Note`)",
		"not a PDF/UA-2 conformance check",
	)
	log := docText(t, "CHANGELOG.md")
	added := unreleased(t, log, "Added")
	mustMention(t, "Unreleased Added", added, "`struct-namespace`", "not a PDF/UA-2 conformance check")
	if n := strings.Count(added, "- `validate --profile "+ua2Profile+"`"); n != 1 {
		t.Errorf("Unreleased Added has %d entries for the profile, want 1", n)
	}
	if strings.Contains(unreleased(t, log, "Changed"), ua2Profile) {
		t.Error("Unreleased Changed names the profile, which is new and belongs under Added")
	}
}
