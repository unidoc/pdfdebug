package pdfcore

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Objects that exist but cannot be parsed: the PDF/UA profiles and the
// structure report say what could not be read and never take such an object for
// a missing one.

// ua2DamagedRun validates pdf with object num unreadable, by an error or by a
// panic.
func ua2DamagedRun(t *testing.T, pdf []byte, num int, panics bool) *ValidationResult {
	t.Helper()
	ins, doc := openUnvalidated(t, pdf)
	damagedObject(t, doc, num, errors.New("object stream damaged"), panics)
	return ua2Validate(t, ins, "raw")
}

// ua2RequireNotChecked checks that p is on ref and says that the read failed.
func ua2RequireNotChecked(t *testing.T, p Problem, ref string) {
	t.Helper()
	if p.ObjRef != ref || !strings.Contains(p.Message, "object stream damaged") || !strings.Contains(p.Message, "not checked") {
		t.Errorf("finding %+v, want %s reported as not checked with the read error", p, ref)
	}
}

func TestValidateUA2_UnreadableRoleMapIsNotTakenForAnAbsentOne(t *testing.T) {
	for name, tree := range map[string]ua2Tree{
		"RoleMap": {namespaces: "/Namespaces [20 0 R 22 0 R] /RoleMap 30 0 R "},
		"value":   {roleMap: "/Custom 30 0 R /Other /P"},
	} {
		t.Run(name, func(t *testing.T) {
			tree.elems = []string{"/S /Custom", "/S /Title /NS 20 0 R", "/S /Foo /NS 22 0 R"}
			if name == "value" {
				tree.elems = append(tree.elems, "/S /Other")
			}
			tree.extra = []rawObj{{30, "<< >>"}}
			res := ua2DamagedRun(t, tree.pdf(), 30, false)
			ps := uaFindings(res, "struct-type-standard")
			if len(ps) != 2 || ps[1].ObjRef != "13 0 R" {
				t.Fatalf("struct-type-standard findings %+v, want one on 11 0 R and one on 13 0 R", ps)
			}
			ua2RequireNotChecked(t, ps[0], "11 0 R")
			if strings.Contains(ps[1].Message, "damaged") {
				t.Errorf("message %q: a type outside the default namespace does not need /RoleMap", ps[1].Message)
			}
		})
	}
}

func TestValidateUA2_UnreadableElementIsReportedAndItsSiblingsAreChecked(t *testing.T) {
	for _, panics := range []bool{false, true} {
		t.Run(fmt.Sprintf("panics %v", panics), func(t *testing.T) {
			res := ua2DamagedRun(t, ua2Tree{elems: []string{"/S /P /NS 20 0 R", "/S /Foo /NS 22 0 R"}}.pdf(), 11, panics)
			ua2Expect(t, res, map[string]int{"struct-elem-type": 1, "struct-type-standard": 1})
			p := uaOnlyMessage(t, res, "struct-elem-type")
			ua2RequireNotChecked(t, p, "11 0 R")
			if p.Severity != "error" || !strings.Contains(p.Message, "/K index 0 of 10 0 R") {
				t.Errorf("finding %+v, want an error that names the /K entry", p)
			}
			if p := uaOnlyMessage(t, res, "struct-type-standard"); p.ObjRef != "12 0 R" {
				t.Errorf("finding %+v, want it on 12 0 R", p)
			}
		})
	}
}

// Every way a /K can be lost gives one finding, on the object to look at.
func TestValidateUA2_UnreadableKidsAreReported(t *testing.T) {
	doc := func(k string) rawObj {
		return rawObj{10, "<< /Type /StructElem /S /Document /P 5 0 R " + k + " >>"}
	}
	kid := rawObj{11, "<< /Type /StructElem /S /Foo /P 10 0 R >>"}
	for _, tc := range []struct {
		name   string
		root   string
		objs   []rawObj
		panics bool
		ref    string
	}{
		{"kid of the root", "/K [30 0 R]", nil, false, "30 0 R"},
		{"kid of the root, panics", "/K [30 0 R]", nil, true, "30 0 R"},
		{"/K array", "/K 10 0 R", []rawObj{doc("/K 30 0 R")}, false, "30 0 R"},
		{"/K array, panics", "/K 10 0 R", []rawObj{doc("/K 30 0 R")}, true, "10 0 R"},
		{"/Type of a kid, panics", "/K 10 0 R", []rawObj{doc("/K 12 0 R"), {12, "<< /Type 30 0 R /S /P >>"}}, true, "12 0 R"},
		{"/Alt before /K, panics", "/K 10 0 R", []rawObj{doc("/Alt 30 0 R /K 11 0 R"), kid}, true, "10 0 R"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pdf := uaTreePDF("<< /Type /StructTreeRoot "+tc.root+" >>", append(tc.objs, rawObj{30, "<< >>"})...)
			res := ua2DamagedRun(t, pdf, 30, tc.panics)
			ua2Expect(t, res, map[string]int{"struct-elem-type": 1})
			ua2RequireNotChecked(t, uaOnlyMessage(t, res, "struct-elem-type"), tc.ref)
		})
	}
}

func TestValidateUA2_UnreadableSIsNotCalledMissing(t *testing.T) {
	res := ua2DamagedRun(t, ua2Tree{elems: []string{"/S 30 0 R /NS 20 0 R"}, extra: []rawObj{{30, "<< >>"}}}.pdf(), 30, false)
	ua2Expect(t, res, map[string]int{"struct-elem-type": 1})
	if m := uaOnlyMessage(t, res, "struct-elem-type").Message; !strings.Contains(m, "object stream damaged") || strings.Contains(m, "no /S") {
		t.Errorf("message %q, want the read error and no claim that /S is missing", m)
	}
}

func TestValidateUA2_UnreadableStructTreeRootIsNotTakenForAnAbsentOne(t *testing.T) {
	pdf := uaTreePDF("<< /Type /StructTreeRoot /K [10 0 R] >>", rawObj{10, "<< /Type /StructElem /S /Bogus /P 5 0 R >>"})
	res := ua2DamagedRun(t, pdf, 5, false)
	for _, id := range append([]string{"struct-tree-root", "mcid-in-parent-tree"}, ua2TreeRuleIDs...) {
		ua2NotEvaluated(t, res, id, "object stream damaged")
	}
}

func TestValidateUA2_UnreadableCatalogEntryIsNotTakenForAnAbsentOne(t *testing.T) {
	for id, entry := range map[string]string{
		"marked": "/MarkInfo 30 0 R /Lang (en)",
		"lang":   "/MarkInfo << /Marked true >> /Lang 30 0 R",
	} {
		t.Run(id, func(t *testing.T) {
			res := ua2DamagedRun(t, rawPDF(
				rawObj{1, "<< /Type /Catalog /Pages 2 0 R " + entry + " >>"},
				rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
				rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>"},
				rawObj{30, "<< >>"},
			), 30, false)
			ua2NotEvaluated(t, res, id, "object stream damaged")
		})
	}
}

// An unreadable element named by every /K entry is parsed once.
func TestValidateUA2_UnreadableKidIsParsedOnce(t *testing.T) {
	ins, doc := openUnvalidated(t, uaTreePDF("<< /Type /StructTreeRoot /K ["+strings.Repeat("30 0 R ", 500)+"] >>", rawObj{30, "<< >>"}))
	parses := 0
	osd := pdfcpu_types.NewObjectStreamDict()
	osd.Content = []byte("x")
	entry, ok := doc.PDFContext.Find(30)
	if !ok {
		t.Fatal("object 30 is not in the xref table")
	}
	entry.Object = pdfcpu_types.NewLazyObjectStreamObject(osd, 0, -1, func(context.Context, string) (pdfcpu_types.Object, error) {
		parses++
		return nil, errors.New("damaged")
	})
	res := ua2Validate(t, ins, "raw")
	if n := len(uaFindings(res, "struct-elem-type")); n != 500 {
		t.Errorf("%d findings, want one per /K entry", n)
	}
	if parses != 1 {
		t.Errorf("object parsed %d times, want once", parses)
	}
}

// ua1DamagedRun is ua2DamagedRun under pdfua-1-structural.
func ua1DamagedRun(t *testing.T, pdf []byte, num int, panics bool) *ValidationResult {
	t.Helper()
	ins, doc := openUnvalidated(t, pdf)
	damagedObject(t, doc, num, errors.New("object stream damaged"), panics)
	res, err := ins.Validate("raw", ProfilePDFUA1Structural)
	if err != nil {
		t.Fatalf("Validate: %v", err)
	}
	return res
}

func TestValidateUA1_UnreadableRoleMapIsNotTakenForAnAbsentOne(t *testing.T) {
	kids := []rawObj{
		{10, "<< /Type /StructElem /S /Custom /P 5 0 R >>"},
		{11, "<< /Type /StructElem /S /Other /P 5 0 R >>"},
		{30, "<< >>"},
	}
	for _, tc := range []struct {
		name, roleMap string
		refs          []string
	}{
		{"RoleMap", "30 0 R", []string{"10 0 R", "11 0 R"}},
		{"value", "<< /Custom 30 0 R /Other /P >>", []string{"10 0 R"}},
		{"value further on", "<< /Custom /Mid /Mid 30 0 R /Other /P >>", []string{"10 0 R"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := ua1DamagedRun(t, uaTreePDF("<< /Type /StructTreeRoot /K [10 0 R 11 0 R] /RoleMap "+tc.roleMap+" >>", kids...), 30, false)
			ps := uaFindings(res, "struct-type-standard")
			if len(ps) != len(tc.refs) {
				t.Fatalf("findings %+v, want one on each of %v", ps, tc.refs)
			}
			for i, p := range ps {
				ua2RequireNotChecked(t, p, tc.refs[i])
			}
		})
	}
}

func TestValidateUA1_UnreadableElementIsReportedAndItsSiblingsAreChecked(t *testing.T) {
	pdf := uaTreePDF("<< /Type /StructTreeRoot /K [10 0 R 11 0 R] >>",
		rawObj{10, "<< /Type /StructElem /S /P /P 5 0 R >>"}, rawObj{11, "<< /Type /StructElem /S /Bogus /P 5 0 R >>"})
	for _, panics := range []bool{false, true} {
		res := ua1DamagedRun(t, pdf, 10, panics)
		ua2RequireNotChecked(t, uaOnlyMessage(t, res, "struct-elem-type"), "10 0 R")
		if p := uaOnlyMessage(t, res, "struct-type-standard"); p.ObjRef != "11 0 R" {
			t.Errorf("panics %v: finding %+v, want it on 11 0 R", panics, p)
		}
	}
}

func TestValidateUA1_UnreadableRootAndCatalogEntriesAreNotEvaluated(t *testing.T) {
	root := ua1DamagedRun(t, uaTreePDF("<< /Type /StructTreeRoot /K [10 0 R] >>", rawObj{10, "<< /Type /StructElem /S /Bogus /P 5 0 R >>"}), 5, false)
	for _, id := range []string{"struct-tree-root", "mcid-in-parent-tree", "struct-elem-type", "struct-type-standard", "objr-struct-parent"} {
		ua2NotEvaluated(t, root, id, "object stream damaged")
	}
	catalog := ua1DamagedRun(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /MarkInfo 30 0 R /Lang 30 0 R >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>"},
		rawObj{30, "<< >>"},
	), 30, false)
	for _, id := range []string{"marked", "lang"} {
		ua2NotEvaluated(t, catalog, id, "object stream damaged")
	}
}

func TestGetStructure_UnreadableObjectsAreNotCalledMissing(t *testing.T) {
	ins, doc := openUnvalidated(t, uaTreePDF("<< /Type /StructTreeRoot /K [10 0 R 11 0 R] /RoleMap 30 0 R >>",
		rawObj{10, "<< /Type /StructElem /S /P /P 5 0 R /K << /Type /OBJR /Obj 31 0 R >> >>"}, rawObj{11, "<< >>"}, rawObj{30, "<< >>"}, rawObj{31, "<< >>"}))
	for _, n := range []int{11, 30, 31} {
		damagedObject(t, doc, n, errors.New("object stream damaged"), false)
	}
	rep, err := ins.GetStructure("raw")
	if err != nil {
		t.Fatal(err)
	}
	const why = "could not be read: object stream damaged"
	if len(rep.Problems) != 1 || rep.Problems[0].Message != "/RoleMap "+why {
		t.Errorf("problems %+v, want the unreadable /RoleMap", rep.Problems)
	}
	if len(rep.Elements) != 2 || rep.Elements[1].Err != "11 0 R "+why {
		t.Fatalf("elements %+v, want 11 0 R as an unreadable kid", rep.Elements)
	}
	if k := rep.Elements[0].Element.Kids[0]; k.Err != "OBJR /Obj 31 0 R "+why {
		t.Errorf("OBJR error %q, want the read error", k.Err)
	}
}

func TestGetStructure_UnreadableRootIsNamed(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /StructParents 0 >>"},
		rawObj{5, "<< >>"},
	))
	damagedObject(t, doc, 5, errors.New("object stream damaged"), false)
	rep, err := ins.GetStructure("raw")
	if err != nil {
		t.Fatal(err)
	}
	if rep.RootRef != "5 0 R" || !rep.ParentTreeUnread() {
		t.Errorf("RootRef %q ParentTreeUnread %v, want 5 0 R and true", rep.RootRef, rep.ParentTreeUnread())
	}
	if len(rep.Problems) != 1 || rep.Problems[0].Where != "StructTreeRoot 5 0 R" {
		t.Errorf("problems %+v, want one on StructTreeRoot 5 0 R", rep.Problems)
	}
	if got, want := rep.Pages[0].ParentTreeErr, "/StructParents 0 was not looked up: the structure tree root could not be read"; got != want {
		t.Errorf("page error %q, want %q", got, want)
	}
}
