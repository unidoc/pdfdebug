package pdfcore

import (
	"fmt"
	"strings"
	"testing"
)

// struct-type-standard: every element's /S, followed through /RoleMap, reaches
// a standard structure type of ISO 32000-1 14.8.4.

// uaStandardStructTypes is the ISO 32000-1 14.8.4 standard structure type list.
var uaStandardStructTypes = []string{
	"Document", "Part", "Art", "Sect", "Div", "BlockQuote", "Caption", "TOC", "TOCI", "Index", "NonStruct", "Private",
	"P", "H", "H1", "H2", "H3", "H4", "H5", "H6", "L", "LI", "Lbl", "LBody", "Table", "TR", "TH", "TD", "THead", "TBody", "TFoot",
	"Span", "Quote", "Note", "Reference", "BibEntry", "Code", "Link", "Annot", "Ruby", "RB", "RT", "RP", "Warichu", "WT", "WP",
	"Figure", "Formula", "Form",
}

// uaRoleMapPDF is a tagged document whose structure tree root carries roleMap
// (a /RoleMap dictionary body, or "" for none) and a Document element 10 with
// the elements 11, 12, ... whose /S are the given raw names.
func uaRoleMapPDF(roleMap string, types ...string) []byte {
	kids := make([]string, len(types))
	objs := make([]rawObj, 0, len(types)+1)
	for i, s := range types {
		kids[i] = fmt.Sprintf("%d 0 R", 11+i)
		objs = append(objs, rawObj{11 + i, "<< /Type /StructElem /S /" + s + " /P 10 0 R >>"})
	}
	root := "<< /Type /StructTreeRoot /K [10 0 R] "
	if roleMap != "" {
		root += "/RoleMap << " + roleMap + " >> "
	}
	root += ">>"
	objs = append(objs, rawObj{10, "<< /Type /StructElem /S /Document /P 5 0 R /K [" + strings.Join(kids, " ") + "] >>"})
	return uaTreePDF(root, objs...)
}

// uaTypeFindings runs the profile on pdf, checks that struct-type-standard is
// the only structure rule with findings and that it has n, and returns them.
func uaTypeFindings(t *testing.T, pdf []byte, n int) []Problem {
	t.Helper()
	res, _ := uaRun(t, pdf)
	want := map[string]int{}
	if n > 0 {
		want["struct-type-standard"] = n
	}
	uaExpect(t, res, want)
	ps := uaFindings(res, "struct-type-standard")
	for _, p := range ps {
		if p.Severity != "error" {
			t.Errorf("finding %q severity %q, want error", p.Message, p.Severity)
		}
	}
	return ps
}

// uaRequireElementFinding checks that p is msg on the element ref.
func uaRequireElementFinding(t *testing.T, p Problem, ref, msg string) {
	t.Helper()
	if p.Message != msg {
		t.Errorf("message = %q, want %q", p.Message, msg)
	}
	if p.ObjRef != ref || p.ObjNodeID != uaNodeID(t, ref) {
		t.Errorf("finding %q objRef %q objNodeId %q, want the element %s", p.Message, p.ObjRef, p.ObjNodeID, ref)
	}
}

func TestProfileRules_StructElemTypePhraseHandsRoleMappingToStructTypeStandard(t *testing.T) {
	for _, r := range ProfileRules(ProfilePDFUA1Structural) {
		if r.RuleID != "struct-elem-type" {
			continue
		}
		c := strings.ToLower(r.Checks)
		if strings.Contains(c, "role mapping to standard types is not checked") {
			t.Errorf("struct-elem-type checks %q still says role mapping is not checked", r.Checks)
		}
		if !strings.Contains(c, "struct-type-standard") {
			t.Errorf("struct-elem-type checks %q must say role mapping is checked by struct-type-standard", r.Checks)
		}
		return
	}
	t.Fatal("struct-elem-type missing from the pdfua-1-structural rules")
}

func TestProfileRules_TypeAndOBJRRulesNameTheirCoverageBound(t *testing.T) {
	phrases := map[string]string{}
	for _, r := range ProfileRules(ProfilePDFUA1Structural) {
		phrases[r.RuleID] = strings.ToLower(r.Checks)
	}
	c, ok := phrases["struct-type-standard"]
	if !ok {
		t.Fatal("struct-type-standard missing from the pdfua-1-structural rules")
	}
	for _, w := range []string{"/s", "/rolemap", "standard structure type", "14.8.4", "cycle", "struct-elem-type", "not checked"} {
		if !strings.Contains(c, w) {
			t.Errorf("struct-type-standard checks %q does not mention %q", c, w)
		}
	}
	c, ok = phrases["objr-struct-parent"]
	if !ok {
		t.Fatal("objr-struct-parent missing from the pdfua-1-structural rules")
	}
	for _, w := range []string{"objr", "/structparent", "parenttree", "/obj", "not checked"} {
		if !strings.Contains(c, w) {
			t.Errorf("objr-struct-parent checks %q does not mention %q", c, w)
		}
	}
}

func TestProfileScope_PDFUANamesRoleMappingAndOBJRLinks(t *testing.T) {
	low := strings.ToLower(ProfileScope(ProfilePDFUA1Structural))
	for _, w := range []string{"role mapping", "/structparent", "objr"} {
		if !strings.Contains(low, w) {
			t.Errorf("scope %q does not mention %q", low, w)
		}
	}
	for _, sentence := range strings.Split(low, ". ") {
		if strings.Contains(sentence, "not examined") && strings.Contains(sentence, "role mapping") {
			t.Errorf("scope sentence %q lists role mapping as not examined", sentence)
		}
	}
}

func TestValidateUA_EveryStandardStructureTypeIsAccepted(t *testing.T) {
	if len(uaStandardStructTypes) != 49 {
		t.Fatalf("standard type list has %d names, want 49", len(uaStandardStructTypes))
	}
	uaTypeFindings(t, uaRoleMapPDF("", uaStandardStructTypes...), 0)
}

func TestValidateUA_NonStandardTypesWithoutRoleMapAreFindings(t *testing.T) {
	for _, s := range []string{"Title", "Artifact", "Strong"} {
		t.Run(s, func(t *testing.T) {
			ps := uaTypeFindings(t, uaRoleMapPDF("", "P", s), 1)
			if len(ps) != 1 {
				return
			}
			uaRequireElementFinding(t, ps[0], "12 0 R", "structure element 12 0 R /S /"+s+" is not a standard structure type and /RoleMap does not map it")
		})
	}
}

func TestValidateUA_CustomTypeMappedToStandardIsAccepted(t *testing.T) {
	uaTypeFindings(t, uaRoleMapPDF("/Custom /P", "Custom"), 0)
	uaTypeFindings(t, uaRoleMapPDF("/Custom /Other /Other /P", "Custom"), 0)
}

func TestValidateUA_CustomTypeMappedToCustomNamesBoth(t *testing.T) {
	ps := uaTypeFindings(t, uaRoleMapPDF("/Custom /Other", "P", "Custom"), 1)
	if len(ps) == 1 {
		uaRequireElementFinding(t, ps[0], "12 0 R", "structure element 12 0 R /S /Custom maps to /Other, which is not a standard structure type")
	}
}

func TestValidateUA_RoleMapCycleIsOneFindingWithThePath(t *testing.T) {
	ps := uaTypeFindings(t, uaRoleMapPDF("/Custom /Other /Other /Custom", "P", "Custom"), 1)
	if len(ps) == 1 {
		uaRequireElementFinding(t, ps[0], "12 0 R", "structure element 12 0 R /S /Custom: /RoleMap cycle: Custom -> Other -> Custom")
	}
}

func TestValidateUA_RoleMapToEmptyNameIsAFinding(t *testing.T) {
	ps := uaTypeFindings(t, uaRoleMapPDF("/Custom /", "P", "Custom"), 1)
	if len(ps) == 1 {
		uaRequireElementFinding(t, ps[0], "12 0 R", "structure element 12 0 R /S /Custom: /RoleMap maps /Custom to an empty name")
	}
}

func TestValidateUA_RemappedStandardTypeIsOneFindingPerElement(t *testing.T) {
	cases := []struct{ roleMap, next string }{
		{"/P /Span", "Span"},
		{"/P /Custom", "Custom"},
	}
	for _, tc := range cases {
		t.Run(tc.roleMap, func(t *testing.T) {
			ps := uaTypeFindings(t, uaRoleMapPDF(tc.roleMap, "P", "P"), 2)
			for i, ref := range []string{"11 0 R", "12 0 R"} {
				if i >= len(ps) {
					break
				}
				uaRequireElementFinding(t, ps[i], ref, "structure element "+ref+" /S /P reaches the standard structure type /P, which /RoleMap remaps to /"+tc.next)
			}
		})
	}
}

func TestValidateUA_CustomTypeReachingARemappedStandardTypeNamesTheRemap(t *testing.T) {
	cases := []struct{ roleMap, std, next string }{
		{"/Custom /Span /Span /P", "Span", "P"},
		{"/Custom /P /P /Other", "P", "Other"},
	}
	for _, tc := range cases {
		t.Run(tc.roleMap, func(t *testing.T) {
			ps := uaTypeFindings(t, uaRoleMapPDF(tc.roleMap, "Custom"), 1)
			if len(ps) != 1 {
				return
			}
			uaRequireElementFinding(t, ps[0], "11 0 R", "structure element 11 0 R /S /Custom reaches the standard structure type /"+tc.std+", which /RoleMap remaps to /"+tc.next)
			if strings.Contains(ps[0].Message, "is not a standard structure type") {
				t.Errorf("message %q reports a non-standard type where the walk reached a remapped standard type", ps[0].Message)
			}
		})
	}
}

func TestValidateUA_StandardTypeMappedToItselfIsACycle(t *testing.T) {
	ps := uaTypeFindings(t, uaRoleMapPDF("/P /P", "P", "P"), 2)
	for i, ref := range []string{"11 0 R", "12 0 R"} {
		if i < len(ps) {
			uaRequireElementFinding(t, ps[i], ref, "structure element "+ref+" /S /P: /RoleMap cycle: P -> P")
		}
	}
}

func TestValidateUA_CycleThroughStandardTypeIsOneCycleFindingPerElement(t *testing.T) {
	ps := uaTypeFindings(t, uaRoleMapPDF("/Custom /P /P /Custom", "P", "Custom"), 2)
	want := []string{
		"structure element 11 0 R /S /P: /RoleMap cycle: P -> Custom -> P",
		"structure element 12 0 R /S /Custom: /RoleMap cycle: Custom -> P -> Custom",
	}
	for i, ref := range []string{"11 0 R", "12 0 R"} {
		if i < len(ps) {
			uaRequireElementFinding(t, ps[i], ref, want[i])
		}
	}
}

func TestValidateUA_RoleMapEntriesNoElementReachesAreNotChecked(t *testing.T) {
	uaTypeFindings(t, uaRoleMapPDF("/A /B /B /A", "P", "P"), 0)
	uaTypeFindings(t, uaRoleMapPDF("/A /Other", "P", "P"), 0)
}

func TestValidateUA_RoleMapValueNotANameIsNamedInTheFinding(t *testing.T) {
	ps := uaTypeFindings(t, uaRoleMapPDF("/Custom (P)", "P", "Custom"), 1)
	if len(ps) == 1 {
		uaRequireElementFinding(t, ps[0], "12 0 R", "structure element 12 0 R /S /Custom is not a standard structure type and /RoleMap maps /Custom to a string, not a name")
	}
}

func TestValidateUA_ChainEndingAtANonNameRoleMapValueNamesThatEntry(t *testing.T) {
	ps := uaTypeFindings(t, uaRoleMapPDF("/Custom /Other /Other 7", "P", "Custom"), 1)
	if len(ps) == 1 {
		uaRequireElementFinding(t, ps[0], "12 0 R", "structure element 12 0 R /S /Custom is not a standard structure type and /RoleMap maps /Other to an integer, not a name")
	}
}

func TestValidateUA_ElementWithoutSIsLeftToStructElemType(t *testing.T) {
	res, _ := uaRun(t, uaTreePDF("<< /Type /StructTreeRoot /K [10 0 R] >>",
		rawObj{10, "<< /Type /StructElem /S /Document /K [11 0 R] >>"},
		rawObj{11, "<< /Type /StructElem /T (no S) >>"},
	))
	uaExpect(t, res, map[string]int{"struct-elem-type": 1})
}

func TestValidateUA_DirectCustomElementIsADocumentLevelFindingNamingItsPosition(t *testing.T) {
	ps := uaTypeFindings(t, uaTreePDF("<< /Type /StructTreeRoot /K [10 0 R] >>",
		rawObj{10, "<< /Type /StructElem /S /Document /K [11 0 R << /Type /StructElem /S /Custom >>] >>"},
		rawObj{11, "<< /Type /StructElem /S /P >>"},
	), 1)
	if len(ps) != 1 {
		return
	}
	p := ps[0]
	if want := "direct structure element at /K index 1 of 10 0 R /S /Custom is not a standard structure type and /RoleMap does not map it"; p.Message != want {
		t.Errorf("message = %q, want %q", p.Message, want)
	}
	if p.ObjRef != "" || p.ObjNodeID != "" {
		t.Errorf("finding objRef %q objNodeId %q, want a document-level finding", p.ObjRef, p.ObjNodeID)
	}
}

func TestValidateUA_NonUTF8TypeNameIsPrintedEscaped(t *testing.T) {
	ps := uaTypeFindings(t, uaRoleMapPDF("", "P", "Cust#c2"), 1)
	if len(ps) != 1 {
		return
	}
	uaRequireElementFinding(t, ps[0], "12 0 R", "structure element 12 0 R /S /Cust#c2 is not a standard structure type and /RoleMap does not map it")
	for i := 0; i < len(ps[0].Message); i++ {
		if ps[0].Message[i] > 0x7e {
			t.Fatalf("message %q has a non-ASCII byte at %d", ps[0].Message, i)
		}
	}
}

func TestValidateUA_StructTreeRootNotADictionaryLeavesTypeRuleNotEvaluated(t *testing.T) {
	res, _ := uaRun(t, uaTreePDF("[1 2 3]"))
	r := uaRuleOf(t, res, "struct-type-standard")
	if r.Evaluated || r.Findings != 0 {
		t.Errorf("struct-type-standard = %+v, want not evaluated", r)
	}
	p := uaOnlyMessage(t, res, "struct-type-standard")
	if p.Severity != "info" || !strings.Contains(p.Message, "structure tree root could not be read") {
		t.Errorf("problem = %+v, want an info problem naming the structure tree root", p)
	}
}

func TestValidateUA_NoStructTreeRootEvaluatesTypeRuleWithNoFinding(t *testing.T) {
	res, _ := uaRun(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en-US) >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>"},
	))
	for _, id := range []string{"struct-type-standard", "objr-struct-parent"} {
		if r := uaRuleOf(t, res, id); !r.Evaluated || r.Findings != 0 {
			t.Errorf("%s = %+v, want evaluated with 0 findings", id, r)
		}
	}
}
