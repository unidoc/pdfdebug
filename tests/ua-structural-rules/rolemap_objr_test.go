package ua_structural_rules_test

import (
	"slices"
	"strings"
	"testing"
)

// cleanVariantFixtures are ua-structural fixtures that add an OBJR or a
// /RoleMap chain to the clean document without a fault.
var cleanVariantFixtures = []string{"ua-structural-objr-linked.pdf", "ua-structural-rolemap-chain.pdf"}

// newRuleIDs are the role-mapping and OBJR link rules.
var newRuleIDs = []string{"struct-type-standard", "objr-struct-parent"}

func TestValidateUAJSON_CleanVariantFixturesHaveNoFinding(t *testing.T) {
	for _, file := range cleanVariantFixtures {
		t.Run(file, func(t *testing.T) {
			r, code := validateJSON(t, fixture(t, file))
			if code != 0 {
				t.Errorf("exit = %d, want 0", code)
			}
			requireRuleList(t, r)
			for _, ri := range r.Rules {
				if !ri.Evaluated || ri.Findings != 0 {
					t.Errorf("rule %+v on %s, want evaluated with 0 findings", ri, file)
				}
			}
			if len(r.Problems) != 0 || r.Summary != (summary{}) {
				t.Errorf("problems %+v summary %+v, want none", r.Problems, r.Summary)
			}
		})
	}
}

func TestValidateUAJSON_OtherFixturesGetNoRoleMapOrOBJRFinding(t *testing.T) {
	for _, file := range []string{
		"structure.pdf", "tagged.pdf", "untagged.pdf", "structure-broken.pdf",
		"ua-structural-clean.pdf", "ua-structural-unbalanced.pdf", "ua-structural-duplicate-mcid.pdf",
		"ua-structural-orphan-mcid.pdf", "ua-structural-nested-mcid.pdf", "ua-structural-empty-s.pdf",
	} {
		t.Run(file, func(t *testing.T) {
			r, _ := validateJSON(t, fixture(t, file))
			requireRuleList(t, r)
			for _, id := range newRuleIDs {
				if ri := ruleByID(t, r, id); !ri.Evaluated || ri.Findings != 0 {
					t.Errorf("rule %s on %s = %+v, want evaluated with 0 findings: %+v", id, file, ri, problemsOf(r, id))
				}
			}
		})
	}
}

func TestValidateUAJSON_RemappedStandardTypeIsOneFindingPerElement(t *testing.T) {
	path := fixture(t, "ua-structural-standard-remapped.pdf")
	r, code := validateJSON(t, path)
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	requireRuleList(t, r)
	rep := dumpStructure(t, path)
	var pRefs []string
	eachElement(rep.Elements, func(e *structElem) {
		if e.S == "P" {
			pRefs = append(pRefs, e.Ref)
		}
	})
	if len(pRefs) != 2 {
		t.Fatalf("elements with /S /P = %v, want 2", pRefs)
	}
	for _, ri := range r.Rules {
		want := 0
		if ri.RuleID == "struct-type-standard" {
			want = 2
		}
		if !ri.Evaluated || ri.Findings != want {
			t.Errorf("rule %s = %+v, want evaluated with %d findings", ri.RuleID, ri, want)
		}
	}
	ps := problemsOf(r, "struct-type-standard")
	if len(ps) != 2 || len(r.Problems) != 2 || r.Summary != (summary{Errors: 2}) {
		t.Fatalf("problems %+v summary %+v, want two struct-type-standard errors and nothing else", r.Problems, r.Summary)
	}
	spec := structureRuleSpec["struct-type-standard"]
	for i, p := range ps {
		ref := pRefs[i]
		if want := "structure element " + ref + " /S /P reaches the standard structure type /P, which /RoleMap remaps to /Span"; p.Message != want {
			t.Errorf("finding %d = %q, want %q", i, p.Message, want)
		}
		if p.Severity != "error" || p.Profile != uaProfile || p.SpecRef != spec.specRef {
			t.Errorf("finding %d severity %q profile %q specRef %q, want error %q %q", i, p.Severity, p.Profile, p.SpecRef, uaProfile, spec.specRef)
		}
		if p.ObjRef != ref || p.ObjNodeID != nodeIDOf(t, ref) {
			t.Errorf("finding %d objRef %q objNodeId %q, want %q", i, p.ObjRef, p.ObjNodeID, ref)
		}
	}
}

// incompleteParentTreePDF is a tagged document whose ParentTree has a second
// /Kids entry that does not resolve, so the tree is read only in part, and
// whose Link annotation has a /StructParent key the part that was read lacks.
func incompleteParentTreePDF() []byte {
	return pdfDoc([]string{
		// 1 catalog
		"<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en-US) /StructTreeRoot 6 0 R /ViewerPreferences << /DisplayDocTitle true >> /Metadata 10 0 R >>",
		// 2 pages
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		// 3 page
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> /Annots [7 0 R] /Tabs /S >>",
		// 4 parent tree, second kid dangling
		"<< /Kids [5 0 R 99 0 R] >>",
		// 5 parent tree leaf
		"<< /Limits [1 1] /Nums [1 8 0 R] >>",
		// 6 structure tree root
		"<< /Type /StructTreeRoot /K [9 0 R] /ParentTree 4 0 R /ParentTreeNextKey 3 >>",
		// 7 link annotation
		"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /Contents (link) /P 3 0 R /StructParent 2 >>",
		// 8 Link element
		"<< /Type /StructElem /S /Link /P 9 0 R /Pg 3 0 R /Alt (link) /K << /Type /OBJR /Obj 7 0 R >> >>",
		// 9 Document
		"<< /Type /StructElem /S /Document /P 6 0 R /K [8 0 R] >>",
		// 10 metadata
		streamObj("/Type /Metadata /Subtype /XML", xmpPacket),
		// 11 info
		"<< /Title (Many MCIDs) >>",
	})
}

func TestValidateUA_OBJRRuleNotEvaluatedOnPartlyReadParentTreeExitsOne(t *testing.T) {
	path := writeTemp(t, "incomplete-parent-tree.pdf", incompleteParentTreePDF())
	r, code := validateJSON(t, path)
	if code != 1 {
		t.Errorf("exit = %d, want 1", code)
	}
	ri := ruleByID(t, r, "objr-struct-parent")
	if ri.Evaluated || ri.Findings != 0 {
		t.Errorf("objr-struct-parent = %+v, want not evaluated", ri)
	}
	ps := problemsOf(r, "objr-struct-parent")
	if len(ps) != 1 || ps[0].Severity != "info" || !strings.Contains(ps[0].Message, "ParentTree could not be read in full") {
		t.Errorf("objr-struct-parent problems %+v, want one info problem naming the ParentTree", ps)
	}
	if ri := ruleByID(t, r, "struct-type-standard"); !ri.Evaluated || ri.Findings != 0 {
		t.Errorf("struct-type-standard = %+v, want evaluated with 0 findings", ri)
	}
	stdout, _, plainCode := runCLI(t, "validate", "--profile", uaProfile, path)
	if plainCode != 1 {
		t.Errorf("plain exit = %d, want 1", plainCode)
	}
	if !strings.Contains(stdout, "objr-struct-parent") {
		t.Errorf("plain output does not name objr-struct-parent:\n%s", stdout)
	}
}

func TestVeraPDFGoldens_CleanVariantsAddNoSignal(t *testing.T) {
	base := signals(readGolden(t, "ua1", "ua-structural-clean.pdf"))
	for _, file := range cleanVariantFixtures {
		t.Run(file, func(t *testing.T) {
			g := readGolden(t, "ua1", file)
			if !g.Compliant {
				t.Errorf("%s golden is not compliant", file)
			}
			for _, s := range signals(g) {
				if !slices.Contains(base, s) {
					t.Errorf("%s golden adds %q over the clean golden", file, s)
				}
			}
			r, _ := validateJSON(t, fixture(t, file))
			for _, ri := range r.Rules {
				if ri.Findings != 0 {
					t.Errorf("rule %s fires on %s: %+v", ri.RuleID, file, problemsOf(r, ri.RuleID))
				}
			}
		})
	}
}

func TestVeraPDFGoldens_RemappedStandardTypeMapsToTypeRule(t *testing.T) {
	const file = "ua-structural-standard-remapped.pdf"
	base := signals(readGolden(t, "ua1", "ua-structural-clean.pdf"))
	var added []string
	for _, s := range signals(readGolden(t, "ua1", file)) {
		if !slices.Contains(base, s) {
			added = append(added, s)
		}
	}
	want := veraSignalForFixture[file]
	if want == "" || want == unrecorded || len(added) == 0 || slices.ContainsFunc(added, func(s string) bool { return !strings.Contains(s, want) }) {
		t.Errorf("%s golden adds %q over the clean golden, want only signals containing %q", file, added, want)
	}
	r, _ := validateJSON(t, fixture(t, file))
	if ri := ruleByID(t, r, "struct-type-standard"); !ri.Evaluated || ri.Findings == 0 {
		t.Errorf("struct-type-standard = %+v on %s, want it to fire", ri, file)
	}
}
