package pdfcore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// The pdfua-2-structural profile: its registry entries, the rules it shares
// with pdfua-1-structural, its fixtures and what it does when part of the
// document cannot be read.

// ua2Profile is the --profile value of the PDF/UA-2 structural subset.
const ua2Profile = "pdfua-2-structural"

// ua2RuleIDs is every rule of the profile in registry order.
var ua2RuleIDs = []string{
	"marked", "struct-tree-root", "lang",
	"marked-content-balance", "mcid-unique", "mcid-in-parent-tree", "mcid-not-nested",
	"struct-elem-type", "struct-type-standard", "struct-namespace", "objr-struct-parent",
}

// ua2StructureRuleIDs are the rules that read the structure report.
var ua2StructureRuleIDs = ua2RuleIDs[3:]

// ua2TreeRuleIDs are the rules that need a readable structure tree root.
var ua2TreeRuleIDs = ua2RuleIDs[7:]

// ua2Validate runs the profile on the document in tabID.
func ua2Validate(t *testing.T, ins *Inspector, tabID string) *ValidationResult {
	t.Helper()
	res, err := ins.Validate(tabID, ua2Profile)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return res
}

// ua2Run validates pdf under the profile.
func ua2Run(t *testing.T, pdf []byte) *ValidationResult {
	t.Helper()
	ins, _ := openUnvalidated(t, pdf)
	return ua2Validate(t, ins, "raw")
}

// ua2Expect checks that every rule of the profile was evaluated, that the
// rules in want have exactly that many findings, and that every other rule
// has none.
func ua2Expect(t *testing.T, res *ValidationResult, want map[string]int) {
	t.Helper()
	ids := make([]string, len(res.Rules))
	for i, r := range res.Rules {
		ids[i] = r.RuleID
		if !r.Evaluated || r.Findings != want[r.RuleID] || len(uaFindings(res, r.RuleID)) != want[r.RuleID] {
			t.Errorf("rule %s = %+v, want evaluated with %d findings: %q", r.RuleID, r, want[r.RuleID], uaMessages(res, r.RuleID))
		}
	}
	if !slices.Equal(ids, ua2RuleIDs) {
		t.Errorf("rules = %v, want %v", ids, ua2RuleIDs)
	}
}

// ua2NotEvaluated checks that rule id was not evaluated and has one info
// problem containing why.
func ua2NotEvaluated(t *testing.T, res *ValidationResult, id, why string) {
	t.Helper()
	if r := uaRuleOf(t, res, id); r.Evaluated || r.Findings != 0 {
		t.Errorf("rule %s = %+v, want not evaluated", id, r)
	}
	if p := uaOnlyMessage(t, res, id); p.Severity != "info" || !strings.Contains(p.Message, why) {
		t.Errorf("rule %s problem = %+v, want an info problem naming %q", id, p, why)
	}
}

// ua2Check returns the structure check registered for rule id.
func ua2Check(t *testing.T, id string) func(*DocumentState, *StructureReport) ([]ruleHit, error) {
	t.Helper()
	for _, r := range registryFor(ua2Profile) {
		if r.id == id && r.checkStructure != nil {
			return r.checkStructure
		}
	}
	t.Fatalf("no structure rule %s registered for %s", id, ua2Profile)
	return nil
}

// ---------------------------------------------------------------------------
// Registry and scope
// ---------------------------------------------------------------------------

func TestProfileRules_PDFUA2RulesInOrder(t *testing.T) {
	want := []struct{ id, severity, specRef string }{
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
	got := ProfileRules(ua2Profile)
	if len(got) != len(want) {
		t.Fatalf("%s has %d rules, want %d: %+v", ua2Profile, len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.RuleID != w.id || g.Severity != w.severity || g.SpecRef != w.specRef {
			t.Errorf("rule %d = %s %s %q, want %s %s %q", i, g.RuleID, g.Severity, g.SpecRef, w.id, w.severity, w.specRef)
		}
		if strings.TrimSpace(g.Checks) == "" {
			t.Errorf("rule %s has no checks phrase", g.RuleID)
		}
		assertHonestText(t, "checks of "+g.RuleID, g.Checks)
	}
}

func TestProfileScope_PDFUA2NamesNamespacesAndWhatIsNotExamined(t *testing.T) {
	if got := ProfileStandard(ua2Profile); got != "PDF/UA-2" {
		t.Errorf("ProfileStandard = %q, want PDF/UA-2", got)
	}
	s := ProfileScope(ua2Profile)
	low := strings.ToLower(s)
	for _, w := range []string{
		"structural subset of pdf/ua-2", "limited to the rules listed", "catalog entries", "/s of each structure element", "role mapping", "pdf 1.7", "pdf 2.0", "mathml", "namespace",
		"/structparent", "marked-content balance", "mcid uniqueness", "mcid nesting", "parenttree reachability",
		"document element", "which types may contain which", "(h, note)", "content outside marked content",
		"form xobject and annotation content", "annotations no objr names", "alternate text", "fonts", "metadata",
		"rest of the structure tree", "are not examined", "not a pdf/ua-2 conformance check",
	} {
		if !strings.Contains(low, w) {
			t.Errorf("scope %q does not mention %q", s, w)
		}
	}
	if strings.Contains(low, "pdf/ua-1") {
		t.Errorf("scope %q names PDF/UA-1", s)
	}
	assertHonestText(t, "scope", s)
}

func TestValidProfiles_PDFUA2FollowsPDFUA1(t *testing.T) {
	want := []string{"pdfa-1b", "pdfua-1-structural", "pdfua-2-structural", "pdfcpu", "syntax"}
	if !slices.Equal(ValidProfiles, want) {
		t.Errorf("ValidProfiles = %v, want %v", ValidProfiles, want)
	}
}

// ---------------------------------------------------------------------------
// Rules shared with pdfua-1-structural
// ---------------------------------------------------------------------------

func TestValidateUA2_MarkedContentRules(t *testing.T) {
	cases := []struct {
		name, rule, severity string
		pdf                  []byte
	}{
		{"unbalanced EMC", "marked-content-balance", "warning", uaContentPDF("EMC /P <</MCID 0>> BDC EMC")},
		{"duplicate MCID", "mcid-unique", "warning", uaContentPDF("/P <</MCID 0>> BDC EMC /P <</MCID 0>> BDC EMC")},
		{"nested MCID", "mcid-not-nested", "warning", uaContentPDF("/P <</MCID 0>> BDC /P <</MCID 1>> BDC EMC EMC")},
		{"MCID with no ParentTree slot", "mcid-in-parent-tree", "error", uaStreamsPDF(uaSlots(1), "/StructParents 0", "/P <</MCID 3>> BDC EMC")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := ua2Run(t, tc.pdf)
			// The elements of the page have no /NS.
			ua2Expect(t, res, map[string]int{tc.rule: 1, "struct-namespace": 1})
			p := uaOnlyMessage(t, res, tc.rule)
			if p.Severity != tc.severity || p.Profile != ua2Profile {
				t.Errorf("problem %+v, want severity %s under %s", p, tc.severity, ua2Profile)
			}
			uaOnPage(t, p)
		})
	}
}

func TestValidateUA2_UnusableSIsLeftToStructElemType(t *testing.T) {
	for _, s := range []string{"/S /", "/S (P)", ""} {
		t.Run(s, func(t *testing.T) {
			res := ua2Run(t, ua2Tree{elems: []string{s + " /NS 20 0 R"}}.pdf())
			ua2Expect(t, res, map[string]int{"struct-elem-type": 1})
			p := uaOnlyMessage(t, res, "struct-elem-type")
			if p.Severity != "error" || p.ObjRef != "11 0 R" || p.ObjNodeID != "obj:0:11" {
				t.Errorf("problem %+v, want an error on 11 0 R", p)
			}
		})
	}
}

func TestValidateUA2_BrokenOBJRLinksAreErrors(t *testing.T) {
	annot := func(structParent string) map[int]string {
		return map[int]string{13: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /P 3 0 R " + structParent + " >>"}
	}
	cases := []struct {
		name string
		over map[int]string
		want int
	}{
		{"linked", nil, 0},
		{"no StructParent", annot(""), 1},
		{"StructParent is not a key", annot("/StructParent 7"), 1},
		{"null slot", map[int]string{6: "<< /Nums [1 null] >>"}, 1},
		{"slot names another element", map[int]string{6: "<< /Nums [1 10 0 R] >>"}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := ua2Run(t, uaLinkPDF(tc.over))
			ua2Expect(t, res, map[string]int{"objr-struct-parent": tc.want, "struct-namespace": 1})
			for _, p := range uaFindings(res, "objr-struct-parent") {
				if p.Severity != "error" {
					t.Errorf("finding %q severity %q, want error", p.Message, p.Severity)
				}
				uaRequireOnAnnotation(t, p, uaLinkFinding("14 0 R"))
			}
		})
	}
}

func TestValidateUA2_MissingCatalogEntriesAreWarnings(t *testing.T) {
	res := ua2Run(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>"},
	))
	ua2Expect(t, res, map[string]int{"marked": 1, "struct-tree-root": 1, "lang": 1})
	if res.Summary != (ValidationSummary{Warnings: 3}) {
		t.Errorf("summary = %+v, want 3 warnings", res.Summary)
	}
}

// ---------------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------------

// ua2Fixture validates a testdata fixture under the profile.
func ua2Fixture(t *testing.T, name string) *ValidationResult {
	t.Helper()
	return ua2Validate(t, openStructureFixture(t, name), "s")
}

func TestValidateUA2_CleanFixturesHaveNoFinding(t *testing.T) {
	for _, name := range []string{
		"clean", "pdf2-types", "namespace-chain", "mathml", "objr-linked",
	} {
		t.Run(name, func(t *testing.T) {
			res := ua2Fixture(t, "ua2-structural-"+name+".pdf")
			ua2Expect(t, res, nil)
			if len(res.Problems) != 0 || res.Summary != (ValidationSummary{}) {
				t.Errorf("problems %+v summary %+v, want none", res.Problems, res.Summary)
			}
		})
	}
}

func TestValidateUA2_EachFaultFixtureTripsOneRule(t *testing.T) {
	const nsA = "namespace http://example.com/a"
	cases := []struct {
		name, rule, severity, ref string
		message                   []string
	}{
		{"unmapped-type", "struct-type-standard", "error", "12 0 R",
			[]string{"structure element 12 0 R /S /Foo in " + nsA, "is not a standard structure type and is not role mapped"}},
		{"type-of-other-namespace", "struct-type-standard", "error", "12 0 R",
			[]string{"structure element 12 0 R /S /Title in the default namespace", "is not a standard structure type and is not role mapped"}},
		{"namespace-cycle", "struct-type-standard", "error", "12 0 R",
			[]string{"structure element 12 0 R /S /Foo in " + nsA, "role mapping returns to /Foo in " + nsA}},
		{"same-namespace-mapping", "struct-type-standard", "error", "12 0 R",
			[]string{"structure element 12 0 R /S /Foo in " + nsA, "is role mapped to /Bar in the same namespace"}},
		{"standard-to-custom", "struct-type-standard", "error", "12 0 R",
			[]string{"structure element 12 0 R /S /P in the default namespace", "is a standard structure type that role mapping takes to /Foo in the default namespace, which is not one"}},
		{"namespace-not-listed", "struct-namespace", "warning", "14 0 R",
			[]string{"http://example.com/a", "/Namespaces"}},
		{"default-namespace", "struct-namespace", "warning", "12 0 R",
			[]string{"structure element 12 0 R has no /NS", "maps to /P,", "by type: /P: 1)"}},
		{"standard-remapped", "struct-namespace", "warning", "14 0 R",
			[]string{"structure element 14 0 R has no /NS", "maps to /Sect,", "by type: /Sect: 1)"}},
		{"empty-s", "struct-elem-type", "error", "12 0 R",
			[]string{"structure element 12 0 R has no usable /S"}},
		{"orphan-mcid", "mcid-in-parent-tree", "error", "3 0 R",
			[]string{"page 1: MCID 2", "has no structure element in ParentTree key 0"}},
		{"objr-no-struct-parent", "objr-struct-parent", "error", "14 0 R",
			[]string{"Annot/Link 14 0 R, named by an OBJR of structure element 15 0 R,", "has no /StructParent"}},
		{"objr-wrong-element", "objr-struct-parent", "error", "14 0 R",
			[]string{"Annot/Link 14 0 R, named by an OBJR of structure element 15 0 R,", "ParentTree key 1 names 11 0 R, not 15 0 R"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := ua2Fixture(t, "ua2-structural-"+tc.name+".pdf")
			ua2Expect(t, res, map[string]int{tc.rule: 1})
			if len(res.Problems) != 1 {
				t.Fatalf("problems = %+v, want exactly one", res.Problems)
			}
			p := res.Problems[0]
			if p.Severity != tc.severity || p.ObjRef != tc.ref || p.ObjNodeID != uaNodeID(t, tc.ref) {
				t.Errorf("problem %+v, want %s on %s", p, tc.severity, tc.ref)
			}
			for _, m := range tc.message {
				if !strings.Contains(p.Message, m) {
					t.Errorf("message %q does not contain %q", p.Message, m)
				}
			}
			assertHonestText(t, "message", p.Message)
		})
	}
}

// ---------------------------------------------------------------------------
// Unreadable input
// ---------------------------------------------------------------------------

func TestValidateUA2_StructTreeRootNotADictionaryLeavesTreeRulesNotEvaluated(t *testing.T) {
	res := ua2Run(t, uaTreePDF("[1 2 3]"))
	for _, id := range ua2TreeRuleIDs {
		ua2NotEvaluated(t, res, id, "structure tree root could not be read")
	}
}

func TestValidateUA2_StructTreeRootReadFailureLeavesTreeRulesNotEvaluated(t *testing.T) {
	ins, doc := openUnvalidated(t, uaTreePDF("<< /Type /StructTreeRoot /K [10 0 R] /RoleMap 30 0 R >>",
		rawObj{10, "<< /Type /StructElem /S /Document /P 5 0 R >>"}, rawObj{30, "<< >>"}))
	damagedObject(t, doc, 30, errors.New("object stream damaged"), true)
	res := ua2Validate(t, ins, "raw")
	for _, id := range ua2TreeRuleIDs {
		ua2NotEvaluated(t, res, id, "object stream damaged")
	}
}

func TestValidateUA2_NoStructTreeRootEvaluatesTreeRulesWithNoFinding(t *testing.T) {
	res := ua2Fixture(t, "untagged.pdf")
	for _, id := range ua2TreeRuleIDs {
		if r := uaRuleOf(t, res, id); !r.Evaluated || r.Findings != 0 {
			t.Errorf("rule %s = %+v, want evaluated with 0 findings", id, r)
		}
	}
}

func TestValidateUA2_PartlyReadParentTreeLeavesParentTreeRulesNotEvaluated(t *testing.T) {
	res := ua2Run(t, uaLinkPDF(uaIncompleteParentTree))
	for _, id := range []string{"mcid-in-parent-tree", "objr-struct-parent"} {
		ua2NotEvaluated(t, res, id, "the ParentTree could not be read in full")
	}
	for id, want := range map[string]int{"struct-elem-type": 0, "struct-type-standard": 0, "struct-namespace": 1} {
		if r := uaRuleOf(t, res, id); !r.Evaluated || r.Findings != want {
			t.Errorf("rule %s = %+v, want evaluated with %d findings", id, r, want)
		}
	}
}

func TestValidateUA2_NamespacesReadFailureLeavesOnlyNamespaceRuleNotEvaluated(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(fmt.Sprintf("panics %v", panics), func(t *testing.T) {
			tree := ua2Tree{
				namespaces: "/Namespaces 30 0 R ",
				elems:      []string{"/S /Title /NS 20 0 R", "/S /Foo /NS 22 0 R"},
				extra:      []rawObj{{30, "[20 0 R 22 0 R]"}},
			}
			ins, doc := openUnvalidated(t, tree.pdf())
			damagedObject(t, doc, 30, errors.New("object stream damaged"), panics)
			res := ua2Validate(t, ins, "raw")
			ua2NotEvaluated(t, res, "struct-namespace", "object stream damaged")
			for _, id := range ua2RuleIDs {
				if id == "struct-namespace" {
					continue
				}
				want := 0
				if id == "struct-type-standard" {
					want = 1
				}
				if r := uaRuleOf(t, res, id); !r.Evaluated || r.Findings != want {
					t.Errorf("rule %s = %+v, want evaluated with %d findings: %q", id, r, want, uaMessages(res, id))
				}
			}
			if p := uaOnlyMessage(t, res, "struct-type-standard"); p.ObjRef != "12 0 R" {
				t.Errorf("struct-type-standard finding %+v, want it on 12 0 R", p)
			}
		})
	}
}

func TestValidateUA2_NamespaceReadFailureIsReportedOnThatElementAlone(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(fmt.Sprintf("panics %v", panics), func(t *testing.T) {
			tree := ua2Tree{
				elems: []string{"/S /Title /NS 30 0 R", "/S /Title /NS 20 0 R", "/S /Foo /NS 22 0 R"},
				extra: []rawObj{{30, "<< /Type /Namespace /NS (http://iso.org/pdf2/ssn) >>"}},
			}
			ins, doc := openUnvalidated(t, tree.pdf())
			damagedObject(t, doc, 30, errors.New("object stream damaged"), panics)
			res := ua2Validate(t, ins, "raw")
			ps := uaFindings(res, "struct-type-standard")
			if len(ps) != 2 || ps[0].ObjRef != "11 0 R" || ps[1].ObjRef != "13 0 R" {
				t.Fatalf("struct-type-standard findings %+v, want one on 11 0 R and one on 13 0 R", ps)
			}
			for _, m := range []string{"object stream damaged", "not checked"} {
				if !strings.Contains(ps[0].Message, m) {
					t.Errorf("message %q does not contain %q", ps[0].Message, m)
				}
			}
			if r := uaRuleOf(t, res, "struct-elem-type"); !r.Evaluated || r.Findings != 0 {
				t.Errorf("struct-elem-type = %+v, want evaluated with 0 findings", r)
			}
			if p := uaOnlyMessage(t, res, "struct-namespace"); p.ObjRef != "11 0 R" || p.Severity != "warning" || !strings.Contains(p.Message, "object stream damaged") {
				t.Errorf("struct-namespace finding %+v, want a warning on 11 0 R with the read error", p)
			}
		})
	}
}

// An element with no /S has no type to check, so its unreadable /NS is
// reported by struct-namespace alone.
func TestValidateUA2_UnreadableNSOnAnElementWithoutSIsReported(t *testing.T) {
	tree := ua2Tree{elems: []string{"/NS 30 0 R"}, extra: []rawObj{{30, "<< >>"}}}
	ins, doc := openUnvalidated(t, tree.pdf())
	damagedObject(t, doc, 30, errors.New("object stream damaged"), false)
	res := ua2Validate(t, ins, "raw")
	ua2Expect(t, res, map[string]int{"struct-elem-type": 1, "struct-namespace": 1})
	if p := uaOnlyMessage(t, res, "struct-namespace"); p.ObjRef != "11 0 R" || !strings.Contains(p.Message, "object stream damaged") {
		t.Errorf("finding %+v, want 11 0 R with the read error", p)
	}
}

// A listed namespace whose /RoleMapNS cannot be read still counts as listed.
func TestValidateUA2_UnreadableRoleMapNSDoesNotHideTheListing(t *testing.T) {
	tree := ua2Tree{
		elems:  []string{"/S /P /NS 20 0 R"},
		bodies: map[int]string{22: "<< /NS (http://example.com/a) /RoleMapNS 30 0 R >>"},
		extra:  []rawObj{{30, "<< >>"}},
	}
	ins, doc := openUnvalidated(t, tree.pdf())
	damagedObject(t, doc, 30, errors.New("object stream damaged"), false)
	ua2Expect(t, ua2Validate(t, ins, "raw"), nil)
}

// A role mapping that cannot be read is not taken for an absent one.
func TestValidateUA2_RoleMapNSReadFailureIsReportedAsNotChecked(t *testing.T) {
	for name, tree := range map[string]ua2Tree{
		"RoleMapNS":        {bodies: map[int]string{22: "<< /NS (http://example.com/a) /RoleMapNS 30 0 R >>"}},
		"mapping value":    {roleMapNS: map[int]string{22: "/Foo 30 0 R"}},
		"target namespace": {roleMapNS: map[int]string{22: "/Foo [/P 30 0 R]"}},
		"NS string":        {bodies: map[int]string{22: "<< /NS 30 0 R >>"}},
	} {
		t.Run(name, func(t *testing.T) {
			tree.namespaces = "/Namespaces [20 0 R] "
			tree.elems = []string{"/S /Foo /NS 22 0 R", "/S /P /NS 20 0 R"}
			tree.extra = []rawObj{{30, "<< >>"}}
			ins, doc := openUnvalidated(t, tree.pdf())
			damagedObject(t, doc, 30, errors.New("object stream damaged"), false)
			p := uaOnlyMessage(t, ua2Validate(t, ins, "raw"), "struct-type-standard")
			if p.ObjRef != "11 0 R" || !strings.Contains(p.Message, "object stream damaged") || !strings.Contains(p.Message, "not checked") {
				t.Errorf("finding %+v, want 11 0 R reported as not checked with the read error", p)
			}
			if !strings.Contains(p.Message, "/NS or its role mapping could not be read") {
				t.Errorf("message %q does not say that the namespace or role mapping failed", p.Message)
			}
		})
	}
}

// An element whose read failed after /S and before its /NS is reported as not
// checked by both namespace rules, not judged by its /S alone.
func TestValidateUA2_ElementReadFailedBeforeTypeWalkIsNotChecked(t *testing.T) {
	for _, id := range []string{"struct-type-standard", "struct-namespace"} {
		hits, err := ua2Check(t, id)(nil, &StructureReport{Elements: []*StructKid{
			{Kind: "element", Element: &StructElem{Ref: "6 0 R", NodeID: "obj:0:6", S: "P", readErr: "pdf parsing panic: boom"}},
		}})
		if err != nil || len(hits) != 1 {
			t.Fatalf("%s: hits %+v err %v, want one finding", id, hits, err)
		}
		if h := hits[0]; h.objNodeID != "obj:0:6" || !strings.Contains(h.message, "boom") || !strings.Contains(h.message, "not checked") {
			t.Errorf("%s: hit %+v, want 6 0 R reported as not checked with the read error", id, h)
		}
	}
}

// An unusable target met before the read failed is reported next to it.
func TestValidateUA2_UnusableTargetIsKeptWhenTheWalkFailsLater(t *testing.T) {
	ins, doc := openUnvalidated(t, ua2Tree{
		elems: []string{"/S /Foo /NS << /RoleMapNS << /Foo [/Bar << /RoleMapNS << /Bar 30 0 R >> >>] >> >>"},
		extra: []rawObj{{30, "<< >>"}},
	}.pdf())
	damagedObject(t, doc, 30, errors.New("object stream damaged"), false)
	ps := uaFindings(ua2Validate(t, ins, "raw"), "struct-namespace")
	if len(ps) != 3 || !strings.Contains(ps[1].Message, "/RoleMapNS entry of /Foo") || !strings.Contains(ps[2].Message, "object stream damaged") {
		t.Errorf("findings = %+v, want the direct /NS, the direct target of /Foo and the read error", ps)
	}
}

func TestValidateUA2_NamespaceIsNotCheckedOnlyWhenTheReadFailedBeforeIt(t *testing.T) {
	for _, tc := range []struct {
		name, elem string
		want       map[string]int
	}{
		{"S", "/S 30 0 R /NS 22 0 R", map[string]int{"struct-elem-type": 1, "struct-namespace": 1}},
		{"Alt, with S", "/S /P /NS 20 0 R /Alt 30 0 R", nil},
		{"Alt, without S", "/NS 20 0 R /Alt 30 0 R", map[string]int{"struct-elem-type": 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ins, doc := openUnvalidated(t, ua2Tree{elems: []string{tc.elem}, extra: []rawObj{{30, "<< >>"}}}.pdf())
			damagedObject(t, doc, 30, errors.New("object stream damaged"), true)
			res := ua2Validate(t, ins, "raw")
			ua2Expect(t, res, tc.want)
			if tc.want["struct-namespace"] == 0 {
				return
			}
			if p := uaOnlyMessage(t, res, "struct-namespace"); p.ObjRef != "11 0 R" || !strings.Contains(p.Message, "object stream damaged") || !strings.Contains(p.Message, "not checked") {
				t.Errorf("finding %+v, want 11 0 R reported as not checked with the read error", p)
			}
		})
	}
}

// A resolve error is shown as pdfcpu words it; only a panic is called one.
func TestValidateUA2_NamespaceReadErrorsAreNotShownAsPanics(t *testing.T) {
	for _, panics := range []bool{false, true} {
		for name, tree := range map[string]ua2Tree{
			"element NS": {elems: []string{"/S /P /NS 30 0 R"}},
			"Namespaces": {namespaces: "/Namespaces 30 0 R ", elems: []string{"/S /P"}},
		} {
			t.Run(fmt.Sprintf("%s, panics %v", name, panics), func(t *testing.T) {
				tree.extra = []rawObj{{30, "<< >>"}}
				ins, doc := openUnvalidated(t, tree.pdf())
				damagedObject(t, doc, 30, errors.New("object stream damaged"), panics)
				m := uaOnlyMessage(t, ua2Validate(t, ins, "raw"), "struct-namespace").Message
				if !strings.Contains(m, "object stream damaged") || strings.Contains(m, "pdf parsing panic: ") != panics {
					t.Errorf("message %q, want the read error, called a panic: %v", m, panics)
				}
			})
		}
	}
}

func TestValidateUA2_UnreadableCatalogLeavesEveryRuleNotEvaluated(t *testing.T) {
	ins, _ := openUnvalidated(t, uaWalkPDF())
	breakCatalog(t, ins, "raw")
	res := ua2Validate(t, ins, "raw")
	if len(res.Rules) != len(ua2RuleIDs) {
		t.Errorf("got %d rules, want %d", len(res.Rules), len(ua2RuleIDs))
	}
	for _, id := range ua2RuleIDs {
		ua2NotEvaluated(t, res, id, "catalog")
	}
}

func TestValidateUA2_WalkPanicLeavesStructureRulesNotEvaluated(t *testing.T) {
	ins, _ := openUnvalidated(t, uaWalkPDF())
	res, err := ins.validate("raw", ua2Profile, walkerWith(func(page int) {
		if page == 1 {
			panic("walk boom")
		}
	}))
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	for _, id := range ua2StructureRuleIDs {
		ua2NotEvaluated(t, res, id, "structure walk failed")
	}
	for _, id := range uaCatalogRuleIDs {
		if r := uaRuleOf(t, res, id); !r.Evaluated || r.Findings != 0 {
			t.Errorf("catalog rule %s = %+v, want evaluated with 0 findings", id, r)
		}
	}
	requireLockFree(t, ins, "raw")
}

// ---------------------------------------------------------------------------
// pdfua-1-structural and the structure report ignore namespaces
// ---------------------------------------------------------------------------

// Damaged /Namespaces and /NS objects change neither the pdfua-1-structural
// result nor the structure report.
func TestValidateUA1AndStructureReport_DoNotReadNamespaces(t *testing.T) {
	tree := ua2Tree{
		namespaces: "/Namespaces 30 0 R ",
		roleMap:    "/Custom /P",
		elems:      []string{"/S /P /NS 31 0 R", "/S /Title /NS 20 0 R", "/S /Custom /NS 31 0 R", "/S /Quote /NS 20 0 R"},
		extra:      []rawObj{{30, "[20 0 R 31 0 R]"}, {31, "<< /Type /Namespace /NS (http://example.com/a) >>"}},
	}
	run := func(damage bool) (string, string) {
		ins, doc := openUnvalidated(t, tree.pdf())
		if damage {
			damagedObject(t, doc, 30, errors.New("object stream damaged"), true)
			damagedObject(t, doc, 31, errors.New("object stream damaged"), true)
		}
		rep := getStructure(t, ins, "raw")
		res, err := ins.Validate("raw", ProfilePDFUA1Structural)
		if err != nil {
			t.Fatalf("Validate: %v", err)
		}
		uaExpect(t, res, map[string]int{"struct-type-standard": 1})
		if p := uaOnlyMessage(t, res, "struct-type-standard"); p.Message != "structure element 12 0 R /S /Title is not a standard structure type and /RoleMap does not map it" {
			t.Errorf("pdfua-1-structural message = %q", p.Message)
		}
		if len(rep.Problems) != 0 {
			t.Errorf("structure report problems = %+v, want none", rep.Problems)
		}
		return string(mustJSON(t, res)), string(mustJSON(t, rep))
	}
	res, rep := run(false)
	damagedRes, damagedRep := run(true)
	if res != damagedRes {
		t.Errorf("pdfua-1-structural result changes with damaged namespaces:\n%s\n%s", res, damagedRes)
	}
	if rep != damagedRep {
		t.Errorf("structure report changes with damaged namespaces:\n%s\n%s", rep, damagedRep)
	}
}

// Every element names one namespace object that cannot be parsed.
func TestValidateUA2_UnreadableNamespaceObjectIsParsedOnce(t *testing.T) {
	const elements = 50
	for _, panics := range []bool{false, true} {
		t.Run(fmt.Sprintf("panics %v", panics), func(t *testing.T) {
			tree := ua2Tree{elems: make([]string, elements), extra: []rawObj{{30, "<< >>"}}}
			for i := range tree.elems {
				tree.elems[i] = "/S /P /NS 30 0 R"
			}
			ins, doc := openUnvalidated(t, tree.pdf())
			parses := 0
			osd := pdfcpu_types.NewObjectStreamDict()
			osd.Content = []byte("x")
			entry, ok := doc.PDFContext.Find(30)
			if !ok {
				t.Fatal("object 30 is not in the xref table")
			}
			entry.Object = pdfcpu_types.NewLazyObjectStreamObject(osd, 0, -1, func(context.Context, string) (pdfcpu_types.Object, error) {
				parses++
				if panics {
					panic("damaged")
				}
				return nil, errors.New("damaged")
			})
			res := ua2Validate(t, ins, "raw")
			for _, id := range []string{"struct-type-standard", "struct-namespace"} {
				if ps := uaFindings(res, id); len(ps) != elements || !strings.Contains(ps[elements-1].Message, "damaged") {
					t.Errorf("%s has %d findings, want %d with the read error", id, len(ps), elements)
				}
			}
			if parses != 1 {
				t.Errorf("the object was parsed %d times, want once", parses)
			}
		})
	}
}
