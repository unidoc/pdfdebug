package pdfcore

import (
	"strings"
	"testing"
)

// objr-struct-parent: the object each OBJR names links back to the element
// holding the OBJR through its /StructParent and the ParentTree. Also the
// committed fixtures of both structure-type and OBJR rules.

// uaLinkPDF is a tagged document with a Link annotation 13 0 R on page 3
// (/StructParent 1) and a Link element 14 0 R under Document 10 0 R whose OBJR
// names the annotation; the ParentTree 6 0 R maps key 1 to 14 0 R. over
// replaces object bodies by number; an empty body drops the object.
func uaLinkPDF(over map[int]string) []byte {
	objs := map[int]string{
		1:  "<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en-US) /StructTreeRoot 5 0 R >>",
		2:  "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		3:  "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [13 0 R] /Tabs /S >>",
		5:  "<< /Type /StructTreeRoot /K [10 0 R] /ParentTree 6 0 R /ParentTreeNextKey 2 >>",
		6:  "<< /Nums [1 14 0 R] >>",
		10: "<< /Type /StructElem /S /Document /P 5 0 R /K [14 0 R] >>",
		13: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /P 3 0 R /StructParent 1 >>",
		14: "<< /Type /StructElem /S /Link /P 10 0 R /Pg 3 0 R /Alt (link) /K << /Type /OBJR /Obj 13 0 R >> >>",
	}
	for n, body := range over {
		if body == "" {
			delete(objs, n)
		} else {
			objs[n] = body
		}
	}
	all := make([]rawObj, 0, len(objs))
	for n, body := range objs {
		all = append(all, rawObj{n, body})
	}
	return rawPDF(all...)
}

// uaLinkFinding is the start of every finding about the annotation 13 0 R
// named by the OBJR of element owner.
func uaLinkFinding(owner string) string {
	return "Annot/Link 13 0 R, named by an OBJR of structure element " + owner + ","
}

// uaOBJRFindings runs the profile on pdf, checks that objr-struct-parent is
// the only structure rule with findings and that it has n error findings, and
// returns them.
func uaOBJRFindings(t *testing.T, pdf []byte, n int) []Problem {
	t.Helper()
	res, _ := uaRun(t, pdf)
	want := map[string]int{}
	if n > 0 {
		want["objr-struct-parent"] = n
	}
	uaExpect(t, res, want)
	ps := uaFindings(res, "objr-struct-parent")
	for _, p := range ps {
		if p.Severity != "error" {
			t.Errorf("finding %q severity %q, want error", p.Message, p.Severity)
		}
	}
	return ps
}

// uaRequireOnAnnotation checks that p points at the annotation 13 0 R and its
// message contains every part.
func uaRequireOnAnnotation(t *testing.T, p Problem, parts ...string) {
	t.Helper()
	if p.ObjRef != "13 0 R" || p.ObjNodeID != "obj:0:13" {
		t.Errorf("finding %q objRef %q objNodeId %q, want the annotation 13 0 R obj:0:13", p.Message, p.ObjRef, p.ObjNodeID)
	}
	for _, s := range parts {
		if !strings.Contains(p.Message, s) {
			t.Errorf("message %q does not contain %q", p.Message, s)
		}
	}
}

func TestValidateUA_LinkedAnnotationIsNotAFinding(t *testing.T) {
	uaOBJRFindings(t, uaLinkPDF(nil), 0)
}

func TestValidateUA_IndirectIntegerStructParentIsNotAFinding(t *testing.T) {
	uaOBJRFindings(t, uaLinkPDF(map[int]string{
		13: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /P 3 0 R /StructParent 20 0 R >>",
		20: "1",
	}), 0)
}

func TestValidateUA_OBJRLinkFaultsAreOneFindingOnTheAnnotation(t *testing.T) {
	cases := []struct {
		name string
		over map[int]string
		want []string
	}{
		{
			"no StructParent",
			map[int]string{13: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /P 3 0 R >>"},
			[]string{uaLinkFinding("14 0 R") + " has no /StructParent"},
		},
		{
			"StructParent is a real",
			map[int]string{13: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /P 3 0 R /StructParent 1.0 >>"},
			[]string{uaLinkFinding("14 0 R"), "/StructParent is ", ", not an integer"},
		},
		{
			"StructParent is a name",
			map[int]string{13: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /P 3 0 R /StructParent /One >>"},
			[]string{uaLinkFinding("14 0 R"), "/StructParent is a name, not an integer"},
		},
		{
			"no ParentTree",
			map[int]string{5: "<< /Type /StructTreeRoot /K [10 0 R] >>", 6: ""},
			[]string{uaLinkFinding("14 0 R"), "/StructParent 1 but the document has no ParentTree"},
		},
		{
			"key missing",
			map[int]string{13: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /P 3 0 R /StructParent 7 >>"},
			[]string{uaLinkFinding("14 0 R"), "/StructParent 7 is not a ParentTree key"},
		},
		{
			"null slot",
			map[int]string{6: "<< /Nums [1 null] >>"},
			[]string{uaLinkFinding("14 0 R"), "ParentTree key 1: ", "not a reference to an element"},
		},
		{
			"array slot",
			map[int]string{6: "<< /Nums [1 [14 0 R]] >>"},
			[]string{uaLinkFinding("14 0 R"), "ParentTree key 1 holds an array, not a structure element"},
		},
		{
			"dangling slot",
			map[int]string{6: "<< /Nums [1 99 0 R] >>"},
			[]string{uaLinkFinding("14 0 R"), "ParentTree key 1: 99 0 R does not resolve to an object"},
		},
		{
			"slot names another element",
			map[int]string{
				6:  "<< /Nums [1 11 0 R] >>",
				10: "<< /Type /StructElem /S /Document /P 5 0 R /K [11 0 R 14 0 R] >>",
				11: "<< /Type /StructElem /S /P /P 10 0 R >>",
			},
			[]string{uaLinkFinding("14 0 R"), "ParentTree key 1 names 11 0 R, not 14 0 R"},
		},
		{
			"slot names another element of the same type",
			map[int]string{
				6:  "<< /Nums [1 15 0 R] >>",
				10: "<< /Type /StructElem /S /Document /P 5 0 R /K [14 0 R 15 0 R] >>",
				15: "<< /Type /StructElem /S /Link /P 10 0 R /Alt (other link) >>",
			},
			[]string{uaLinkFinding("14 0 R"), "ParentTree key 1 names 15 0 R, not 14 0 R"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ps := uaOBJRFindings(t, uaLinkPDF(tc.over), 1)
			if len(ps) == 1 {
				uaRequireOnAnnotation(t, ps[0], tc.want...)
			}
		})
	}
}

func TestValidateUA_OBJRWithoutUsableObjIsAFindingOnTheOwningElement(t *testing.T) {
	cases := []struct {
		name, objr, cause string
	}{
		{"no Obj", "<< /Type /OBJR >>", "OBJR has no /Obj"},
		{"direct Obj", "<< /Type /OBJR /Obj << /Type /Annot /Subtype /Link >> >>", "OBJR /Obj is a dictionary, not a reference"},
		{"dangling Obj", "<< /Type /OBJR /Obj 99 0 R >>", "OBJR /Obj 99 0 R does not resolve to an object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ps := uaOBJRFindings(t, uaLinkPDF(map[int]string{
				14: "<< /Type /StructElem /S /Link /P 10 0 R /Pg 3 0 R /Alt (link) /K " + tc.objr + " >>",
			}), 1)
			if len(ps) != 1 {
				return
			}
			p := ps[0]
			if want := "OBJR at /K index 0 of 14 0 R has no usable /Obj (" + tc.cause + ")"; p.Message != want {
				t.Errorf("message = %q, want %q", p.Message, want)
			}
			if p.ObjRef != "14 0 R" || p.ObjNodeID != "obj:0:14" {
				t.Errorf("objRef %q objNodeId %q, want the owning element 14 0 R", p.ObjRef, p.ObjNodeID)
			}
		})
	}
}

func TestValidateUA_OBJRWithoutUsableObjUnderDirectElementIsDocumentLevel(t *testing.T) {
	ps := uaOBJRFindings(t, uaLinkPDF(map[int]string{
		10: "<< /Type /StructElem /S /Document /P 5 0 R /K [<< /Type /StructElem /S /Link /K << /Type /OBJR >> >>] >>",
		14: "",
		6:  "<< /Nums [] >>",
		13: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /P 3 0 R >>",
	}), 1)
	if len(ps) != 1 {
		return
	}
	p := ps[0]
	if !strings.Contains(p.Message, "has no usable /Obj (OBJR has no /Obj)") || !strings.Contains(p.Message, "/K index 0 of 10 0 R") {
		t.Errorf("message = %q, want the /Obj problem and the direct element's position", p.Message)
	}
	if p.ObjRef != "" || p.ObjNodeID != "" {
		t.Errorf("objRef %q objNodeId %q, want a document-level finding", p.ObjRef, p.ObjNodeID)
	}
}

func TestValidateUA_OBJRUnderTheRootIsNotHeldByAnElement(t *testing.T) {
	ps := uaOBJRFindings(t, uaLinkPDF(map[int]string{
		5:  "<< /Type /StructTreeRoot /K [10 0 R << /Type /OBJR /Obj 13 0 R >>] /ParentTree 6 0 R /ParentTreeNextKey 2 >>",
		10: "<< /Type /StructElem /S /Document /P 5 0 R >>",
		14: "",
		6:  "<< /Nums [1 10 0 R] >>",
	}), 1)
	if len(ps) == 1 {
		uaRequireOnAnnotation(t, ps[0], "OBJR 13 0 R at /K index 1 of the structure tree root is not held by a structure element")
	}
}

func TestValidateUA_OBJRUnderDirectElementCannotBeLinked(t *testing.T) {
	ps := uaOBJRFindings(t, uaLinkPDF(map[int]string{
		10: "<< /Type /StructElem /S /Document /P 5 0 R /K [<< /Type /StructElem /S /Link /Alt (link) /K << /Type /OBJR /Obj 13 0 R >> >>] >>",
		14: "",
		6:  "<< /Nums [1 10 0 R] >>",
	}), 1)
	if len(ps) == 1 {
		uaRequireOnAnnotation(t, ps[0], "OBJR 13 0 R at /K index 0 of ", "/K index 0 of 10 0 R",
			"is held by a direct structure element, which no ParentTree entry can reference")
	}
}

func TestValidateUA_OBJRWithBadPgAndLinkedAnnotationIsNotAnOBJRFinding(t *testing.T) {
	res, rep := uaRun(t, uaLinkPDF(map[int]string{
		14: "<< /Type /StructElem /S /Link /P 10 0 R /Pg 3 0 R /Alt (link) /K << /Type /OBJR /Obj 13 0 R /Pg (not a page) >> >>",
	}))
	var objr *StructKid
	eachKid(rep.Elements, func(k *StructKid) {
		if k.Kind == "objr" {
			objr = k
		}
	})
	if objr == nil || objr.Err == "" || objr.ObjRef != "13 0 R" {
		t.Fatalf("precondition: OBJR kid %+v, want a /Pg error with /Obj 13 0 R", objr)
	}
	if r := uaRuleOf(t, res, "objr-struct-parent"); !r.Evaluated || r.Findings != 0 {
		t.Errorf("objr-struct-parent = %+v, want evaluated with 0 findings: %q", r, uaMessages(res, "objr-struct-parent"))
	}
}

func TestValidateUA_TwoOBJRsNamingOneAnnotationReportTheUnlinkedOne(t *testing.T) {
	ps := uaOBJRFindings(t, uaLinkPDF(map[int]string{
		10: "<< /Type /StructElem /S /Document /P 5 0 R /K [14 0 R 15 0 R] >>",
		15: "<< /Type /StructElem /S /Link /P 10 0 R /Pg 3 0 R /Alt (again) /K << /Type /OBJR /Obj 13 0 R >> >>",
	}), 1)
	if len(ps) == 1 {
		uaRequireOnAnnotation(t, ps[0], uaLinkFinding("15 0 R"), "ParentTree key 1 names 14 0 R, not 15 0 R")
	}
}

func TestValidateUA_OBJRNamingLinkedFormXObjectIsNotAFinding(t *testing.T) {
	uaOBJRFindings(t, uaLinkPDF(map[int]string{
		6:  "<< /Nums [1 14 0 R 2 15 0 R] >>",
		5:  "<< /Type /StructTreeRoot /K [10 0 R] /ParentTree 6 0 R /ParentTreeNextKey 3 >>",
		10: "<< /Type /StructElem /S /Document /P 5 0 R /K [14 0 R 15 0 R] >>",
		15: "<< /Type /StructElem /S /Figure /P 10 0 R /Pg 3 0 R /Alt (form) /K << /Type /OBJR /Obj 16 0 R >> >>",
		16: rawStreamObj("/Type /XObject /Subtype /Form /BBox [0 0 1 1] /StructParent 2", "0 0 m"),
	}), 0)
}

// ---------------------------------------------------------------------------
// Fail closed
// ---------------------------------------------------------------------------

// uaIncompleteParentTree is a ParentTree whose second kid dangles, so the
// tree is read only in part; its first kid maps only key 0, so the
// annotation's key 1 may be in the part that was not read.
var uaIncompleteParentTree = map[int]string{
	6: "<< /Kids [7 0 R 99 0 R] >>",
	7: "<< /Limits [0 0] /Nums [0 []] >>",
}

func TestValidateUA_ParentTreeNotReadInFullLeavesOBJRRuleNotEvaluated(t *testing.T) {
	res, _ := uaRun(t, uaLinkPDF(uaIncompleteParentTree))
	r := uaRuleOf(t, res, "objr-struct-parent")
	if r.Evaluated || r.Findings != 0 {
		t.Errorf("objr-struct-parent = %+v, want not evaluated", r)
	}
	p := uaOnlyMessage(t, res, "objr-struct-parent")
	if p.Severity != "info" || !strings.Contains(p.Message, "the ParentTree could not be read in full, so its entries are unknown") {
		t.Errorf("problem = %+v, want an info problem naming the ParentTree", p)
	}
	if r := uaRuleOf(t, res, "struct-type-standard"); !r.Evaluated || r.Findings != 0 {
		t.Errorf("struct-type-standard = %+v, want evaluated with 0 findings", r)
	}
}

func TestValidateUA_ParentTreeNotReadInFullStillJudgesAKeyItRead(t *testing.T) {
	res, _ := uaRun(t, uaLinkPDF(map[int]string{
		6:  "<< /Kids [7 0 R 99 0 R] >>",
		7:  "<< /Limits [1 1] /Nums [1 11 0 R] >>",
		10: "<< /Type /StructElem /S /Document /P 5 0 R /K [11 0 R 14 0 R] >>",
		11: "<< /Type /StructElem /S /P /P 10 0 R >>",
	}))
	if r := uaRuleOf(t, res, "objr-struct-parent"); !r.Evaluated || r.Findings != 1 {
		t.Fatalf("objr-struct-parent = %+v, want evaluated with 1 finding", r)
	}
	ps := uaFindings(res, "objr-struct-parent")
	if len(ps) == 1 {
		if ps[0].Severity != "error" {
			t.Errorf("finding %q severity %q, want error", ps[0].Message, ps[0].Severity)
		}
		uaRequireOnAnnotation(t, ps[0], uaLinkFinding("14 0 R"), "ParentTree key 1 names 11 0 R, not 14 0 R")
	}
}

func TestValidateUA_ParentTreeNotReadInFullWithoutOBJRIsEvaluated(t *testing.T) {
	over := map[int]string{
		3:  "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		13: "",
		14: "<< /Type /StructElem /S /P /P 10 0 R >>",
	}
	for n, body := range uaIncompleteParentTree {
		over[n] = body
	}
	res, _ := uaRun(t, uaLinkPDF(over))
	if r := uaRuleOf(t, res, "objr-struct-parent"); !r.Evaluated || r.Findings != 0 {
		t.Errorf("objr-struct-parent = %+v, want evaluated with 0 findings when no OBJR needs a lookup", r)
	}
}

func TestValidateUA_StructTreeRootNotADictionaryLeavesTypeAndOBJRRulesNotEvaluated(t *testing.T) {
	res, _ := uaRun(t, uaTreePDF("[1 2 3]"))
	for _, id := range []string{"struct-type-standard", "objr-struct-parent"} {
		r := uaRuleOf(t, res, id)
		if r.Evaluated || r.Findings != 0 {
			t.Errorf("%s = %+v, want not evaluated", id, r)
		}
		p := uaOnlyMessage(t, res, id)
		if p.Severity != "info" || !strings.Contains(p.Message, "structure tree root could not be read") {
			t.Errorf("%s problem = %+v, want an info problem naming the structure tree root", id, p)
		}
	}
}

// ---------------------------------------------------------------------------
// Committed fixtures
// ---------------------------------------------------------------------------

func TestValidateUA_CleanVariantFixturesHaveNoFinding(t *testing.T) {
	for _, name := range []string{"ua-structural-objr-linked.pdf", "ua-structural-rolemap-chain.pdf"} {
		t.Run(name, func(t *testing.T) {
			res, _ := uaFixture(t, name)
			if len(res.Rules) != 10 {
				t.Errorf("got %d rules, want 10", len(res.Rules))
			}
			for _, r := range res.Rules {
				if !r.Evaluated || r.Findings != 0 {
					t.Errorf("rule %+v, want evaluated with 0 findings", r)
				}
			}
			if len(res.Problems) != 0 || res.Summary != (ValidationSummary{}) {
				t.Errorf("problems %+v summary %+v, want none", res.Problems, res.Summary)
			}
		})
	}
}

func TestValidateUA_OtherFixturesGetNoRoleMapOrOBJRFinding(t *testing.T) {
	for _, name := range []string{
		"structure.pdf", "tagged.pdf", "untagged.pdf", "structure-broken.pdf",
		"ua-structural-clean.pdf", "ua-structural-unbalanced.pdf", "ua-structural-duplicate-mcid.pdf",
		"ua-structural-orphan-mcid.pdf", "ua-structural-nested-mcid.pdf", "ua-structural-empty-s.pdf",
	} {
		t.Run(name, func(t *testing.T) {
			res, _ := uaFixture(t, name)
			for _, id := range []string{"struct-type-standard", "objr-struct-parent"} {
				if r := uaRuleOf(t, res, id); !r.Evaluated || r.Findings != 0 {
					t.Errorf("%s = %+v, want evaluated with 0 findings: %q", id, r, uaMessages(res, id))
				}
			}
		})
	}
}

func TestValidateUA_RoleMapAndOBJRFaultFixturesTripOneRule(t *testing.T) {
	cases := []struct {
		name, rule string
		refs       []string
		messages   []string
	}{
		{"ua-structural-objr-no-struct-parent.pdf", "objr-struct-parent", []string{"13 0 R"},
			[]string{uaLinkFinding("14 0 R") + " has no /StructParent"}},
		{"ua-structural-objr-missing-key.pdf", "objr-struct-parent", []string{"13 0 R"},
			[]string{uaLinkFinding("14 0 R") + " /StructParent 7 is not a ParentTree key"}},
		{"ua-structural-objr-wrong-element.pdf", "objr-struct-parent", []string{"13 0 R"},
			[]string{uaLinkFinding("14 0 R"), "ParentTree key 1 names 11 0 R, not 14 0 R"}},
		{"ua-structural-unmapped-type.pdf", "struct-type-standard", []string{"12 0 R"},
			[]string{"structure element 12 0 R /S /Custom is not a standard structure type and /RoleMap does not map it"}},
		{"ua-structural-rolemap-to-custom.pdf", "struct-type-standard", []string{"12 0 R"},
			[]string{"structure element 12 0 R /S /Custom maps to /Other, which is not a standard structure type"}},
		{"ua-structural-rolemap-cycle.pdf", "struct-type-standard", []string{"12 0 R"},
			[]string{"structure element 12 0 R /S /Custom: /RoleMap cycle: Custom -> Other -> Custom"}},
		{"ua-structural-standard-remapped.pdf", "struct-type-standard", []string{"11 0 R", "12 0 R"},
			[]string{"reaches the standard structure type /P, which /RoleMap remaps to /Span"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _ := uaFixture(t, tc.name)
			uaExpect(t, res, map[string]int{tc.rule: len(tc.refs)})
			for _, id := range uaCatalogRuleIDs {
				if r := uaRuleOf(t, res, id); !r.Evaluated || r.Findings != 0 {
					t.Errorf("catalog rule %s = %+v, want evaluated with 0 findings", id, r)
				}
			}
			if len(res.Problems) != len(tc.refs) {
				t.Fatalf("problems = %+v, want %d", res.Problems, len(tc.refs))
			}
			if res.Summary != (ValidationSummary{Errors: len(tc.refs)}) {
				t.Errorf("summary = %+v, want %d errors", res.Summary, len(tc.refs))
			}
			for i, p := range res.Problems {
				if p.RuleID != tc.rule || p.Severity != "error" {
					t.Errorf("problem %+v, want an error from %s", p, tc.rule)
				}
				if p.ObjRef != tc.refs[i] || p.ObjNodeID != uaNodeID(t, tc.refs[i]) {
					t.Errorf("problem %q objRef %q objNodeId %q, want %s", p.Message, p.ObjRef, p.ObjNodeID, tc.refs[i])
				}
				for _, s := range tc.messages {
					if !strings.Contains(p.Message, s) {
						t.Errorf("message %q does not contain %q", p.Message, s)
					}
				}
			}
		})
	}
}
