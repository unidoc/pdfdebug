package pdfcore

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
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
			want := map[string]int{"struct-elem-type": 1}
			if tc.objs != nil {
				want["struct-namespace"] = 1 // /Document has no /NS
			}
			ua2Expect(t, res, want)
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

// uaDamageObjects is a tagged file with no finding. Every object in
// uaDamageRules matters to the rule named there.
func uaDamageObjects() []rawObj {
	content := "/P << /MCID 0 >> BDC EMC /P /M0 BDC EMC"
	return []rawObj{
		{1, "<< /Type /Catalog /Pages 2 0 R /MarkInfo 17 0 R /Lang 18 0 R /StructTreeRoot 5 0 R >>"},
		{2, "<< /Type /Pages /Kids 21 0 R /Count 2 >>"},
		{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /StructParents 20 0 R /Contents 8 0 R /Resources 22 0 R >>"},
		{5, "<< /Type /StructTreeRoot /Namespaces [32 0 R] /RoleMap 7 0 R /ParentTree 9 0 R /K [10 0 R 11 0 R 12 0 R 26 0 R 90 0 R] >>"},
		{7, "<< /Custom 19 0 R >>"},
		{8, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content)},
		{9, "<< /Nums 27 0 R >>"},
		{10, "<< /Type /StructElem /S /Custom /NS 32 0 R /P 5 0 R >>"},
		{11, "<< /Type /StructElem /S 14 0 R /NS 32 0 R /P 5 0 R /Pg 3 0 R /K 15 0 R >>"},
		{12, "null"},
		{13, "[10 0 R 11 0 R]"},
		{14, "/P"},
		{15, "[0 1 28 0 R]"},
		{16, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>"},
		{17, "<< /Marked 29 0 R >>"},
		{18, "(en)"},
		{19, "/P"},
		{20, "0"},
		{21, "[3 0 R 16 0 R]"},
		{22, "<< /Properties 23 0 R >>"},
		{23, "<< /M0 24 0 R >>"},
		{24, "<< /MCID 25 0 R >>"},
		{25, "1"},
		{26, "% nothing but a comment"},
		{27, "[0 13 0 R 1 11 0 R]"},
		{28, "<< /Type /OBJR /Obj 30 0 R >>"},
		{29, "true"},
		{30, "<< /Type /Annot /StructParent 31 0 R >>"},
		{31, "1"},
		{32, "<< /Type /Namespace /NS (http://iso.org/pdf/ssn) >>"},
	}
}

// uaDamageRules names, per object of uaDamageObjects, a rule that has to say it
// could not read the object.
var uaDamageRules = map[int]string{
	2: "mcid-in-parent-tree", 3: "mcid-in-parent-tree", 5: "struct-tree-root", 7: "struct-type-standard",
	8: "mcid-in-parent-tree", 9: "mcid-in-parent-tree", 10: "struct-elem-type", 11: "struct-elem-type",
	13: "mcid-in-parent-tree", 14: "struct-elem-type", 15: "struct-elem-type", 16: "mcid-in-parent-tree",
	17: "marked", 18: "lang", 19: "struct-type-standard", 20: "mcid-in-parent-tree", 21: "mcid-in-parent-tree",
	22: "mcid-in-parent-tree", 23: "mcid-in-parent-tree", 24: "mcid-in-parent-tree", 25: "mcid-in-parent-tree",
	27: "mcid-in-parent-tree", 28: "struct-elem-type", 29: "marked", 30: "objr-struct-parent", 31: "objr-struct-parent",
}

// uaMemberPDF lays out objs with object num inside object stream 50, indexed by
// cross-reference stream 51.
func uaMemberPDF(objs []rawObj, num int) []byte {
	const size = 52
	rows := [size][3]int{0: {0, 0, 255}}
	out := []byte("%PDF-1.7\n")
	add := func(n int, body string) {
		rows[n] = [3]int{1, len(out), 0}
		out = fmt.Appendf(out, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	for _, o := range objs {
		if o.num != num {
			add(o.num, o.body)
			continue
		}
		head := fmt.Sprintf("%d 0 ", num)
		add(50, fmt.Sprintf("<< /Type /ObjStm /N 1 /First %d /Length %d >>\nstream\n%s%s\nendstream", len(head), len(head)+len(o.body), head, o.body))
		rows[num] = [3]int{2, 50, 0}
	}
	start := len(out)
	rows[51] = [3]int{1, start, 0}
	var x []byte
	for _, r := range rows {
		x = append(x, byte(r[0]), byte(r[1]>>8), byte(r[1]), byte(r[2]))
	}
	return fmt.Appendf(out, "51 0 obj\n<< /Type /XRef /Size %d /W [1 2 1] /Root 1 0 R /Length %d >>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", size, len(x), x, start)
}

// Whatever damages an object, and wherever it is stored, a profile run says it
// could not be read. A missing object, an empty one and one written as null are
// not damaged.
func TestValidateUA_EveryDamagedObjectIsReported(t *testing.T) {
	layouts := map[string]func([]rawObj, int) []byte{
		"ordinary":      func(objs []rawObj, _ int) []byte { return rawPDF(objs...) },
		"object stream": uaMemberPDF,
	}
	for _, profile := range []string{ProfilePDFUA1Structural, ProfilePDFUA2Structural} {
		for layout, build := range layouts {
			t.Run(profile+" "+layout, func(t *testing.T) {
				for _, num := range []int{12, 26} {
					if res := uaRunFile(t, profile, build(uaDamageObjects(), num)); len(res.Problems) != 0 {
						t.Fatalf("intact file, object %d apart: problems %+v, want none", num, res.Problems)
					}
				}
				for num, rule := range uaDamageRules {
					if num == 8 && layout == "object stream" {
						continue // a stream is never a member
					}
					for _, damaged := range []string{"<< /T (abc >>", "[ 1 2", "(abc", "foo bar baz", "nul", "nullx"} {
						objs := uaDamageObjects()
						for i := range objs {
							if objs[i].num == num {
								objs[i].body = damaged
							}
						}
						found := false
						res := uaRunFile(t, profile, build(objs, num))
						for _, p := range res.Problems {
							found = found || p.RuleID == rule && (strings.Contains(p.Message, "could not be read") || strings.Contains(p.Message, "could not be decoded"))
						}
						if !found {
							t.Errorf("object %d as %q: no %s problem says it could not be read: %+v", num, damaged, rule, res.Problems)
						}
					}
				}
			})
		}
	}
}

// The keywords around a null object need no white space between them.
func TestIsNullBody(t *testing.T) {
	for text, want := range map[string]bool{
		"1 0 obj\nnull\nendobj": true, "1 0 obj\nendobj": true, "1 0 obj null": true, "1 0 obj % c\n null % d\nendobj": true,
		"1 0 obj\nnullendobj": true, "1 0 objnull endobj": true, "1 0 objendobj": true, "1 0 objnullendobj": true,
		"1 0 obj": false, "1 0 obj\nnullx\nendobj": false, "1 0 obj foo endobj": false, "1 0 obj << >> endobj": false,
		"1 0 objfoo endobj": false, "1 0 R null": false, "": false,
	} {
		if got := isNullBody(bufio.NewReader(strings.NewReader(text)), false); got != want {
			t.Errorf("isNullBody(%q) = %v, want %v", text, got, want)
		}
	}
}

// Two index entries with one offset leave the first member without text, which
// is damage and not a null object.
func TestValidateUA_ObjectStreamMemberWithoutTextIsUnreadable(t *testing.T) {
	head, body := "10 0 11 0 ", "<< /Type /StructElem /S /P /P 5 0 R >>"
	pdf := rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en) /StructTreeRoot 5 0 R >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] >>"},
		rawObj{5, "<< /Type /StructTreeRoot /K [10 0 R 11 0 R] >>"},
	)
	pdf = pdf[:bytes.LastIndex(pdf, []byte("xref\n0 "))]
	rows := make([]byte, 0, 13*4)
	row := func(typ, a, b int) { rows = append(rows, byte(typ), byte(a>>8), byte(a), byte(b)) }
	at := func(n int) int { return bytes.Index(pdf, fmt.Appendf(nil, "\n%d 0 obj", n)) + 1 }
	pdf = fmt.Appendf(pdf, "\n12 0 obj\n<< /Type /ObjStm /N 2 /First %d /Length %d >>\nstream\n%s%s\nendstream\nendobj\n", len(head), len(head)+len(body), head, body)
	start := len(pdf)
	for n := range 14 {
		switch n {
		case 1, 2, 3, 5, 12:
			row(1, at(n), 0)
		case 10, 11:
			row(2, 12, n-10)
		case 13:
			row(1, start, 0)
		default:
			row(0, 0, 0)
		}
	}
	pdf = fmt.Appendf(pdf, "13 0 obj\n<< /Type /XRef /Size 14 /W [1 2 1] /Root 1 0 R /Length %d >>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", len(rows), rows, start)
	for _, profile := range []string{ProfilePDFUA1Structural, ProfilePDFUA2Structural} {
		if p := uaOnlyMessage(t, uaRunFile(t, profile, pdf), "struct-elem-type"); p.ObjRef != "10 0 R" || !strings.Contains(p.Message, "could not be read") {
			t.Errorf("%s: finding %+v, want 10 0 R as unreadable", profile, p)
		}
	}
}

// countingReader counts the bytes read through it.
type countingReader struct {
	io.ReadSeeker
	n int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.ReadSeeker.Read(p)
	c.n += int64(n)
	return n, err
}

// A member past the end of its object stream does not hide what the other
// members of the stream hold, whichever is read first.
func TestUnreadableObjects_MemberOutOfRangeLeavesTheOthersRead(t *testing.T) {
	const text = "foo bar null % c"
	for range 20 {
		_, doc := openUnvalidated(t, rawPDF(rawObj{1, rawCatalog}, rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"}))
		pctx := doc.PDFContext
		osd := pdfcpu_types.ObjectStreamDict{}
		osd.Content = []byte(text)
		for _, span := range [][2]int{{0, 8}, {8, 13}, {13, len(text)}, {900, 950}, {950, -1}} {
			osd.ObjArray = append(osd.ObjArray, pdfcpu_types.NewLazyObjectStreamObject(&osd, span[0], span[1], nil))
		}
		stream := 50
		pctx.Table[stream] = &pdfcpu_model.XRefTableEntry{Object: osd}
		for i := range osd.ObjArray {
			pctx.Table[100+i] = &pdfcpu_model.XRefTableEntry{ObjectStream: &stream, ObjectStreamInd: &i}
		}
		// pdfcpu leaves a member it could not decode unresolved.
		pctx.Table[102].Object = osd.ObjArray[2]
		pctx.Table[104].Object = osd.ObjArray[4]
		failed := unreadableObjects(pctx, bytes.NewReader(nil))
		if len(failed) != 2 || !errors.Is(failed[100], errNotNull) || failed[103] == nil {
			t.Fatalf("unreadable = %v, want 100 for its tokens and 103 for its range", failed)
		}
		if pctx.Table[102].Object != nil || pctx.Table[104].Object == nil {
			t.Fatalf("objects 102 and 104 = %v, %v, want null and still unresolved", pctx.Table[102].Object, pctx.Table[104].Object)
		}
	}
}

// Entries that share one huge damaged object, or start at different offsets
// inside it, do not make the second read cost its size for every entry.
func TestUnreadableObjects_ReadsAreBounded(t *testing.T) {
	const entries, size = 400, 1 << 20
	run := func(t *testing.T, pdf []byte, offset func(i int) int) (map[int]error, int64, int64) {
		t.Helper()
		_, doc := openUnvalidated(t, rawPDF(rawObj{1, rawCatalog}, rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"}))
		pctx := doc.PDFContext
		pctx.Read.FileSize = int64(len(pdf))
		for i := range entries {
			off, gen := int64(offset(i)), 0
			pctx.Table[100+i] = &pdfcpu_model.XRefTableEntry{Offset: &off, Generation: &gen}
		}
		r := &countingReader{ReadSeeker: bytes.NewReader(pdf)}
		failed := unreadableObjects(pctx, r)
		if len(failed) != entries {
			t.Errorf("%d entries unreadable, want all %d", len(failed), entries)
		}
		return failed, r.n, syntaxReadBudget(pctx)
	}
	t.Run("one offset", func(t *testing.T) {
		pdf := []byte("%PDF-1.7\n100 0 obj\nendobjx" + strings.Repeat(" ", size) + "\nendobj\n")
		if _, n, _ := run(t, pdf, func(int) int { return 9 }); n > 4*size {
			t.Errorf("read %d bytes for one object of %d", n, size)
		}
	})
	t.Run("one object-stream member", func(t *testing.T) {
		_, doc := openUnvalidated(t, rawPDF(rawObj{1, rawCatalog}, rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"}))
		pctx := doc.PDFContext
		stream := 50
		text := []byte("foo" + strings.Repeat(" ", size))
		osd := pdfcpu_types.ObjectStreamDict{}
		for range entries {
			osd.ObjArray = append(osd.ObjArray, pdfcpu_types.NewLazyObjectStreamObject(&osd, 0, len(text), func(context.Context, string) (pdfcpu_types.Object, error) {
				return nil, nil
			}))
		}
		osd.Content = text
		pctx.Table[stream] = &pdfcpu_model.XRefTableEntry{Object: osd}
		for i := range 2 * entries {
			index := i % entries
			pctx.Table[100+i] = &pdfcpu_model.XRefTableEntry{ObjectStream: &stream, ObjectStreamInd: &index}
		}
		spent := 0
		failed := unreadableObjects(pctx, bytes.NewReader(nil))
		for _, err := range failed {
			if errors.Is(err, errSyntaxReadBudget) {
				spent++
			}
		}
		if most := 2 * int(syntaxReadBudget(pctx)/size+1); len(failed) != 2*entries || spent < 2*entries-most {
			t.Errorf("%d of %d entries unreadable, %d of them for the spent budget, want all and at least %d", len(failed), 2*entries, spent, 2*entries-most)
		}
	})
	t.Run("offsets inside one comment", func(t *testing.T) {
		const head = "100 0 obj %"
		pdf := []byte("%PDF-1.7\n" + strings.Repeat(head, entries) + strings.Repeat("x", size) + "\nfoo\nendobj\n")
		failed, n, budget := run(t, pdf, func(i int) int { return 9 + i*len(head) })
		if n > 2*budget {
			t.Errorf("read %d bytes, want the budget of %d to stop it", n, budget)
		}
		spent := 0
		for _, err := range failed {
			if errors.Is(err, errSyntaxReadBudget) {
				spent++
			}
		}
		if spent == 0 {
			t.Error("no entry says the read budget was spent")
		}
	})
}

// uaRunFile validates pdf after opening it from disk.
func uaRunFile(t *testing.T, profile string, pdf []byte) *ValidationResult {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f.pdf")
	if err := os.WriteFile(path, pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	ins := NewInspector()
	t.Cleanup(func() { _ = ins.Close("f") })
	if _, err := ins.Open("f", path); err != nil {
		t.Fatal(err)
	}
	res, err := ins.Validate("f", profile)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestValidateUA_UnreadablePageLeavesTheOthersChecked(t *testing.T) {
	content := "/P << /MCID 0 >> BDC EMC /P << /MCID 0 >> BDC EMC"
	pdf := rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en) /StructTreeRoot 5 0 R >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 9 9] /Contents 8 0 R >>"},
		rawObj{4, "<< /T (abc >>"},
		rawObj{5, "<< /Type /StructTreeRoot >>"},
		rawObj{8, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content)},
	)
	for _, profile := range []string{ProfilePDFUA1Structural, ProfilePDFUA2Structural} {
		res := uaRunFile(t, profile, pdf)
		if ps := uaFindings(res, "mcid-unique"); len(ps) != 1 || ps[0].ObjRef != "3 0 R" {
			t.Errorf("%s: mcid-unique %+v, want the duplicate on page 1", profile, ps)
		}
		ps := uaFindings(res, "mcid-in-parent-tree")
		if len(ps) != 2 || ps[0].ObjRef != "4 0 R" || !strings.Contains(ps[0].Message, "could not be read") || ps[1].ObjRef != "3 0 R" {
			t.Errorf("%s: mcid-in-parent-tree %+v, want the unreadable page and page 1", profile, ps)
		}
		if ps := uaFindings(res, "marked-content-balance"); len(ps) != 1 || ps[0].ObjRef != "4 0 R" {
			t.Errorf("%s: marked-content-balance %+v, want the unreadable page", profile, ps)
		}
	}
}
