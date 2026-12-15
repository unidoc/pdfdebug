package pdfcore

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// Walker facts behind struct-type-standard and objr-struct-parent: the OBJR
// link of each OBJR kid and the role walk of each element, read in the one
// structure walk, plus the not-evaluated paths of both checks on hand-built
// reports.

// uaOBJRKid returns the one OBJR kid of the report.
func uaOBJRKid(t *testing.T, rep *StructureReport) *StructKid {
	t.Helper()
	var found []*StructKid
	var walk func(kids []*StructKid)
	walk = func(kids []*StructKid) {
		for _, k := range kids {
			if k.Kind == "objr" {
				found = append(found, k)
			}
			if k.Element != nil {
				walk(k.Element.Kids)
			}
		}
	}
	walk(rep.Elements)
	if len(found) != 1 {
		t.Fatalf("report has %d OBJR kids, want 1", len(found))
	}
	return found[0]
}

// uaLinkReport walks uaLinkPDF(over) and returns its structure report.
func uaLinkReport(t *testing.T, over map[int]string) *StructureReport {
	t.Helper()
	ins, _ := openUnvalidated(t, uaLinkPDF(over))
	return getStructure(t, ins, "raw")
}

func TestStructureWalk_OBJRLinkFacts(t *testing.T) {
	cases := []struct {
		name string
		over map[int]string
		link string
	}{
		{"linked", nil, ""},
		{"no StructParent", map[int]string{13: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] >>"}, "has no /StructParent"},
		{"key missing", map[int]string{13: "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /StructParent 7 >>"}, "/StructParent 7 is not a ParentTree key"},
		{"array slot", map[int]string{6: "<< /Nums [1 [14 0 R]] >>"}, "ParentTree key 1 holds an array, not a structure element"},
		{"other element", map[int]string{
			6:  "<< /Nums [1 11 0 R] >>",
			10: "<< /Type /StructElem /S /Document /P 5 0 R /K [11 0 R 14 0 R] >>",
			11: "<< /Type /StructElem /S /P /P 10 0 R >>",
		}, "ParentTree key 1 names 11 0 R, not 14 0 R"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			k := uaOBJRKid(t, uaLinkReport(t, tc.over))
			if k.owner != "14 0 R" || k.objErr != "" || k.objNodeID != "obj:0:13" {
				t.Errorf("OBJR owner %q objErr %q objNodeID %q, want 14 0 R, none, obj:0:13", k.owner, k.objErr, k.objNodeID)
			}
			if !strings.Contains(k.link, tc.link) || (tc.link == "") != (k.link == "") {
				t.Errorf("link = %q, want %q", k.link, tc.link)
			}
		})
	}
}

func TestStructureWalk_OBJRObjErrorIsKeptApartFromPgError(t *testing.T) {
	k := uaOBJRKid(t, uaLinkReport(t, map[int]string{
		14: "<< /Type /StructElem /S /Link /P 10 0 R /Alt (link) /K << /Type /OBJR /Obj 13 0 R /Pg (not a page) >> >>",
	}))
	if k.Err == "" || k.objErr != "" || k.link != "" {
		t.Errorf("OBJR Err %q objErr %q link %q, want a /Pg error only and a linked annotation", k.Err, k.objErr, k.link)
	}
	k = uaOBJRKid(t, uaLinkReport(t, map[int]string{
		14: "<< /Type /StructElem /S /Link /P 10 0 R /Alt (link) /K << /Type /OBJR >> >>",
	}))
	if k.objErr != "OBJR has no /Obj" || k.link != "" {
		t.Errorf("OBJR objErr %q link %q, want the /Obj error and no link", k.objErr, k.link)
	}
}

func TestStructureWalk_OBJROwnerOfTheRootIsEmpty(t *testing.T) {
	k := uaOBJRKid(t, uaLinkReport(t, map[int]string{
		5:  "<< /Type /StructTreeRoot /K [10 0 R << /Type /OBJR /Obj 13 0 R >>] /ParentTree 6 0 R >>",
		10: "<< /Type /StructElem /S /Document /P 5 0 R >>",
		14: "",
	}))
	if k.owner != "" {
		t.Errorf("owner = %q, want empty for the structure tree root", k.owner)
	}
}

func TestStructureWalk_ElementRolePath(t *testing.T) {
	cases := []struct {
		roleMap string
		path    []string
		err     string
	}{
		{"", []string{"Custom"}, ""},
		{"/Custom /Other /Other /P", []string{"Custom", "P"}, ""},
		{"/Custom /A /A /B /B /P /P /Span", []string{"Custom", "P", "Span"}, ""},
		{"/Custom /Span /Span /P", []string{"Custom", "Span", "P"}, ""},
		{"/Custom /Other /Other /Custom", []string{"Custom", "Custom"}, "/RoleMap cycle: Custom -> Other -> Custom"},
		{"/Custom /", nil, "/RoleMap maps /Custom to an empty name"},
	}
	for _, tc := range cases {
		t.Run(tc.roleMap, func(t *testing.T) {
			ins, _ := openUnvalidated(t, uaRoleMapPDF(tc.roleMap, "Custom"))
			e := uaElement(t, getStructure(t, ins, "raw"), "11 0 R")
			if tc.path != nil && !slices.Equal(e.roleNames, tc.path) {
				t.Errorf("roleNames = %q, want %q", e.roleNames, tc.path)
			}
			if e.roleErr != tc.err {
				t.Errorf("roleErr = %q, want %q", e.roleErr, tc.err)
			}
			if tc.err != "" && !strings.Contains(e.Err, tc.err) {
				t.Errorf("Err = %q, want it to keep %q", e.Err, tc.err)
			}
		})
	}
}

func TestCheckStructTypeStandard_RootReadFailedPartWayIsNotEvaluated(t *testing.T) {
	rep := &StructureReport{
		rootReadFailed: "the structure tree root could not be read: pdf parsing panic: boom",
		Elements:       []*StructKid{{Kind: "element", Element: &StructElem{Ref: "6 0 R", S: "Custom", roleNames: []string{"Custom"}}}},
	}
	hits, err := checkStructTypeStandard(nil, rep)
	if err == nil || len(hits) != 0 || !strings.Contains(err.Error(), "boom") {
		t.Errorf("hits %+v err %v, want not evaluated naming the root failure", hits, err)
	}
}

func TestCheckOBJRStructParent_NotEvaluatedPaths(t *testing.T) {
	objr := &StructKid{Kind: "objr", ObjRef: "13 0 R", owner: "6 0 R", objNodeID: "obj:0:13", link: "/StructParent 7 is not a ParentTree key", linkMissingKey: true}
	withOBJR := func() []*StructKid {
		return []*StructKid{{Kind: "element", Element: &StructElem{Ref: "6 0 R", S: "Link", Kids: []*StructKid{objr}}}}
	}

	hits, err := checkOBJRStructParent(nil, &StructureReport{rootReadFailed: "pdf parsing panic: boom", Elements: withOBJR()})
	if err == nil || len(hits) != 0 || !strings.Contains(err.Error(), "boom") || !strings.Contains(err.Error(), "structure tree root could not be read") {
		t.Errorf("root read failed: hits %+v err %v, want not evaluated naming the root failure", hits, err)
	}

	hits, err = checkOBJRStructParent(nil, &StructureReport{parentTreeIncomplete: "node could not be read: boom", Elements: withOBJR()})
	if err == nil || len(hits) != 0 || !strings.Contains(err.Error(), "the ParentTree could not be read in full") {
		t.Errorf("ParentTree incomplete with an OBJR: hits %+v err %v, want not evaluated naming the ParentTree", hits, err)
	}

	hits, err = checkOBJRStructParent(nil, &StructureReport{parentTreeIncomplete: "node could not be read: boom",
		Elements: []*StructKid{{Kind: "element", Element: &StructElem{Ref: "6 0 R", S: "P"}}}})
	if err != nil || len(hits) != 0 {
		t.Errorf("ParentTree incomplete without an OBJR: hits %+v err %v, want evaluated with no finding", hits, err)
	}

	hits, err = checkOBJRStructParent(nil, &StructureReport{Elements: withOBJR()})
	if err != nil || len(hits) != 1 || hits[0].objNodeID != "obj:0:13" {
		t.Errorf("readable tree: hits %+v err %v, want one finding on obj:0:13", hits, err)
	}
}

func TestCheckOBJRStructParent_PartlyReadParentTreeKeepsFindingsThatNeedNoLookup(t *testing.T) {
	looked := &StructKid{Kind: "objr", ObjRef: "13 0 R", owner: "6 0 R", objNodeID: "obj:0:13", index: 0, link: "/StructParent 7 is not a ParentTree key", linkMissingKey: true}
	noObj := &StructKid{Kind: "objr", owner: "6 0 R", index: 1, objErr: "OBJR has no /Obj"}
	noKey := &StructKid{Kind: "objr", ObjRef: "15 0 R", owner: "6 0 R", objNodeID: "obj:0:15", index: 2, ObjType: "Annot/Link", link: "has no /StructParent"}
	rep := &StructureReport{
		parentTreeIncomplete: "node could not be read: boom",
		Elements: []*StructKid{{Kind: "element", Element: &StructElem{Ref: "6 0 R", NodeID: "obj:0:6", S: "Link",
			Kids: []*StructKid{looked, noObj, noKey}}}},
	}
	hits, err := checkOBJRStructParent(nil, rep)
	if err != nil {
		t.Fatalf("err %v, want evaluated", err)
	}
	want := []ruleHit{
		{message: "OBJR at /K index 1 of 6 0 R has no usable /Obj (OBJR has no /Obj)", objRef: "6 0 R", objNodeID: "obj:0:6"},
		{message: "Annot/Link 15 0 R, named by an OBJR of structure element 6 0 R, has no /StructParent", objRef: "15 0 R", objNodeID: "obj:0:15"},
		{message: "OBJR 13 0 R at /K index 0 of 6 0 R: its /StructParent link was not checked because the ParentTree could not be read in full (node could not be read: boom)", objRef: "13 0 R", objNodeID: "obj:0:13"},
	}
	if len(hits) != len(want) {
		t.Fatalf("hits %+v, want %d", hits, len(want))
	}
	for i := range want {
		if hits[i] != want[i] {
			t.Errorf("hit %d = %+v, want %+v", i, hits[i], want[i])
		}
	}
}

func TestCheckStructTypeStandard_ElementReadFailedBeforeRoleWalkIsNotChecked(t *testing.T) {
	rep := &StructureReport{Elements: []*StructKid{
		{Kind: "element", Element: &StructElem{Ref: "6 0 R", NodeID: "obj:0:6", S: "Custom", readErr: "pdf parsing panic: boom"}},
		{Kind: "element", Element: &StructElem{Ref: "7 0 R", NodeID: "obj:0:7", S: "P", roleNames: []string{"P"}, readErr: "pdf parsing panic: later"}},
	}}
	hits, err := checkStructTypeStandard(nil, rep)
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits %+v err %v, want one finding for the element whose role walk was not read", hits, err)
	}
	if want := "structure element 6 0 R could not be read (pdf parsing panic: boom); its role mapping was not checked"; hits[0].message != want || hits[0].objNodeID != "obj:0:6" {
		t.Errorf("hit %+v, want %q on obj:0:6", hits[0], want)
	}
}

// An element with /S but no role walk recorded is judged by its /S alone.
func TestCheckStructTypeStandard_ElementWithoutRolePathIsJudgedByItsS(t *testing.T) {
	rep := &StructureReport{Elements: []*StructKid{
		{Kind: "element", Element: &StructElem{Ref: "6 0 R", NodeID: "obj:0:6", S: "P"}},
		{Kind: "element", Element: &StructElem{Ref: "7 0 R", NodeID: "obj:0:7", S: "Custom"}},
	}}
	hits, err := checkStructTypeStandard(nil, rep)
	if err != nil || len(hits) != 1 {
		t.Fatalf("hits %+v err %v, want one finding for /S /Custom only", hits, err)
	}
	if want := "structure element 7 0 R /S /Custom is not a standard structure type and /RoleMap does not map it"; hits[0].message != want || hits[0].objNodeID != "obj:0:7" {
		t.Errorf("hit %+v, want %q on obj:0:7", hits[0], want)
	}
}

func TestStructureWalk_ElementsWithTheSameSShareOneRoleWalk(t *testing.T) {
	ins, _ := openUnvalidated(t, uaRoleMapPDF("/Custom /Other /Other /P", "Custom", "Custom", "Other"))
	rep := getStructure(t, ins, "raw")
	a, b, c := uaElement(t, rep, "11 0 R"), uaElement(t, rep, "12 0 R"), uaElement(t, rep, "13 0 R")
	want := []string{"Custom", "P"}
	if !slices.Equal(a.roleNames, want) || !slices.Equal(b.roleNames, want) {
		t.Fatalf("roleNames = %q and %q, want %q for both", a.roleNames, b.roleNames, want)
	}
	if &a.roleNames[0] != &b.roleNames[0] {
		t.Error("two elements with /S /Custom hold separate roleNames arrays, want one shared walk")
	}
	if !slices.Equal(c.roleNames, []string{"Other", "P"}) || c.MappedS != "P" || a.MappedS != "P" {
		t.Errorf("/S /Other roleNames %q MappedS %q, /S /Custom MappedS %q; want [Other P], P, P", c.roleNames, c.MappedS, a.MappedS)
	}
}

func TestStructureWalk_LongRoleMapChainWithOneElementPerNameStaysLinear(t *testing.T) {
	const chain = 3000
	var rm strings.Builder
	types := make([]string, chain)
	for i := 0; i < chain; i++ {
		fmt.Fprintf(&rm, "/C%d /C%d ", i, i+1)
		types[i] = fmt.Sprintf("C%d", i)
	}
	fmt.Fprintf(&rm, "/C%d /P", chain)
	ins, _ := openUnvalidated(t, uaRoleMapPDF(rm.String(), types...))
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	rep := getStructure(t, ins, "raw")
	runtime.GC()
	runtime.ReadMemStats(&after)
	names, elements := 0, 0
	eachStructKid(rep.Elements, nil, "", func(k *StructKid, _ *StructElem, _ string) {
		if e := k.Element; k.Kind == "element" && e != nil && strings.HasPrefix(e.S, "C") {
			elements++
			names += len(e.roleNames)
			if len(e.roleNames) == 0 || e.roleNames[0] != e.S || e.roleNames[len(e.roleNames)-1] != "P" {
				t.Errorf("/S /%s roleNames do not run from /%s to /P", e.S, e.S)
			}
		}
	})
	if elements != chain || names != 2*chain {
		t.Errorf("%d elements hold %d role names in all, want %d elements with %d", elements, names, chain, 2*chain)
	}
	// Whole role walks kept per element would retain about 88 MB here.
	if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > 40<<20 {
		t.Errorf("structure report retains %d MB, want under 40 MB", grew>>20)
	}
	runtime.KeepAlive(rep)
}

func TestStructureWalk_LongRoleMapChainSharedByManyElementsStaysLinear(t *testing.T) {
	const chain, elements = 2000, 2000
	var rm strings.Builder
	for i := 0; i < chain; i++ {
		fmt.Fprintf(&rm, "/C%d /C%d ", i, i+1)
	}
	fmt.Fprintf(&rm, "/C%d /P", chain)
	types := make([]string, elements)
	for i := range types {
		types[i] = "C0"
	}
	ins, _ := openUnvalidated(t, uaRoleMapPDF(rm.String(), types...))
	rep := getStructure(t, ins, "raw")
	seen := map[*string]bool{}
	eachStructKid(rep.Elements, nil, "", func(k *StructKid, _ *StructElem, _ string) {
		if k.Kind == "element" && k.Element != nil && k.Element.S == "C0" {
			if !slices.Equal(k.Element.roleNames, []string{"C0", "P"}) {
				t.Fatalf("roleNames = %q, want [C0 P]", k.Element.roleNames)
			}
			seen[&k.Element.roleNames[0]] = true
		}
	})
	if len(seen) != 1 {
		t.Errorf("%d elements with /S /C0 hold %d roleNames arrays, want 1", elements, len(seen))
	}
}
