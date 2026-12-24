package pdfcore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"unsafe"
)

// Most of these tests read the annotation fields of the image index through
// its JSON form (annotationCount and annotations on each entry, annotation on
// each page-group use); the copy and walk-switch tests use the Go fields.

// annotationOwner mirrors one element of an entry's annotations, and a
// page-group use's annotation.
type annotationOwner struct {
	ObjNum     int    `json:"objNum"`
	Gen        int    `json:"gen"`
	NodeID     string `json:"nodeId"`
	Subtype    string `json:"subtype"`
	FieldName  string `json:"fieldName"`
	Appearance string `json:"appearance"`
	State      string `json:"state"`
	PageNum    int    `json:"pageNum"`
	PageNodeID string `json:"pageNodeId"`
}

// annotatedEntry mirrors the fields of an image index entry these tests read.
type annotatedEntry struct {
	ObjNum           int               `json:"objNum"`
	Gen              int               `json:"gen"`
	NodeID           string            `json:"nodeId"`
	FirstPage        int               `json:"firstPage"`
	PageCount        int               `json:"pageCount"`
	FirstPages       []int             `json:"firstPages"`
	FirstPageNodeIDs []string          `json:"firstPageNodeIds"`
	Err              string            `json:"error"`
	AnnotationCount  int               `json:"annotationCount"`
	Annotations      []annotationOwner `json:"annotations"`
}

// annotatedUse mirrors one page-group image use.
type annotatedUse struct {
	ObjNum     int              `json:"objNum"`
	Gen        int              `json:"gen"`
	Path       []string         `json:"path"`
	Annotation *annotationOwner `json:"annotation"`
}

// annotatedGroup mirrors one page group.
type annotatedGroup struct {
	PageNum    int            `json:"pageNum"`
	NodeID     string         `json:"nodeId"`
	Images     []annotatedUse `json:"images"`
	Incomplete bool           `json:"incomplete"`
}

// owner builds the expected owner of an indirect annotation objNum on page
// pageNum whose /Page is object pageObj; objNum 0 is a direct annotation.
func owner(objNum int, subtype, fieldName, appearance, state string, pageNum, pageObj int) annotationOwner {
	o := annotationOwner{ObjNum: objNum, Subtype: subtype, FieldName: fieldName, Appearance: appearance, State: state,
		PageNum: pageNum, PageNodeID: fmt.Sprintf("obj:0:%d", pageObj)}
	if objNum != 0 {
		o.NodeID = fmt.Sprintf("obj:0:%d", objNum)
	}
	return o
}

// annotatedIndex returns the image index of tab through its JSON form,
// failing when an entry lacks the annotationCount or annotations key.
func annotatedIndex(t *testing.T, ins *Inspector, tab string) []annotatedEntry {
	t.Helper()
	entries, err := ins.GetImageIndex(tab)
	if err != nil {
		t.Fatalf("GetImageIndex: %v", err)
	}
	b := mustJSON(t, entries)
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for i, r := range raw {
		for _, k := range []string{"annotationCount", "annotations"} {
			if _, ok := r[k]; !ok {
				t.Fatalf("entry %d has no %q key: %s", i, k, b)
			}
		}
	}
	var out []annotatedEntry
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// annotatedGroups returns the page groups of tab through their JSON form,
// failing when a use lacks the annotation key.
func annotatedGroups(t *testing.T, ins *Inspector, tab string) []annotatedGroup {
	t.Helper()
	groups, err := ins.GetImagePageGroups(tab)
	if err != nil {
		t.Fatalf("GetImagePageGroups: %v", err)
	}
	b := mustJSON(t, groups)
	var raw []struct {
		Images []map[string]json.RawMessage `json:"images"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, g := range raw {
		for _, u := range g.Images {
			if _, ok := u["annotation"]; !ok {
				t.Fatalf("a page-group use has no \"annotation\" key: %s", b)
			}
		}
	}
	var out []annotatedGroup
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func annotatedObjNums(entries []annotatedEntry) []int {
	out := make([]int, len(entries))
	for i, e := range entries {
		out[i] = e.ObjNum
	}
	return out
}

func annotatedEntryFor(t *testing.T, entries []annotatedEntry, objNum int) annotatedEntry {
	t.Helper()
	for _, e := range entries {
		if e.NodeID != "" && e.ObjNum == objNum {
			return e
		}
	}
	t.Fatalf("no entry for object %d in %+v", objNum, entries)
	return annotatedEntry{}
}

func annotatedGroupFor(t *testing.T, groups []annotatedGroup, page int) annotatedGroup {
	t.Helper()
	for _, g := range groups {
		if g.PageNum == page {
			return g
		}
	}
	t.Fatalf("no group for page %d in %+v", page, groups)
	return annotatedGroup{}
}

func ownerPtr(o annotationOwner) *annotationOwner { return &o }

// annotPage is a /Page under obj 2 with /Annots [annots] and, when xobjects
// is not empty, a /Resources /XObject holding xobjects.
func annotPage(xobjects, annots string) string {
	res := "/Resources << >>"
	if xobjects != "" {
		res = "/Resources << /XObject << " + xobjects + " >> >>"
	}
	return "<< /Type /Page /Parent 2 0 R " + box + " " + res + " /Annots [" + annots + "] >>"
}

// stampAnnot is a /Stamp annotation dictionary whose /AP is ap.
func stampAnnot(ap string) string {
	return "<< /Type /Annot /Subtype /Stamp /Rect [0 0 10 10] /AP " + ap + " >>"
}

// ---------------------------------------------------------------------------
// Appearance shapes.
// ---------------------------------------------------------------------------

func TestImageIndexAnnotationNormalAppearanceListsItsImageWithTheOwner(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, formXObj("/Im 9 0 R")},
		rawObj{9, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{9}) {
		t.Fatalf("entries %v, want the appearance image 9 alone", got)
	}
	e := entries[0]
	stamp := owner(7, "Stamp", "", "N", "", 1, 3)
	if e.FirstPage != 1 || e.PageCount != 1 || !reflect.DeepEqual(e.FirstPages, []int{1}) || !reflect.DeepEqual(e.FirstPageNodeIDs, []string{"obj:0:3"}) {
		t.Errorf("entry %+v, want first page 1 on one page", e)
	}
	if e.AnnotationCount != 1 || !reflect.DeepEqual(e.Annotations, []annotationOwner{stamp}) {
		t.Errorf("annotationCount %d annotations %+v, want the stamp /N on page 1", e.AnnotationCount, e.Annotations)
	}
	groups := annotatedGroups(t, ins, "raw")
	want := []annotatedGroup{{PageNum: 1, NodeID: "obj:0:3", Images: []annotatedUse{{ObjNum: 9, Path: []string{"Im"}, Annotation: ownerPtr(stamp)}}}}
	if !reflect.DeepEqual(groups, want) {
		t.Errorf("groups %+v, want %+v", groups, want)
	}
}

func TestImageIndexAnnotationStatesAndRolloverAndDownAppearancesAreWalkedInOrder(t *testing.T) {
	// The /AP entries are written D, R, N to show the order comes from the
	// rule (N, R, D, then states sorted), not from the dictionary.
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{7, "<< /Type /Annot /Subtype /Widget /FT /Btn /T (Box) /Rect [0 0 10 10] /AS /Off /AP << /D << /On 13 0 R >> /R 12 0 R /N << /On 10 0 R /Off 11 0 R >> >> >>"},
		rawObj{10, formXObj("/Im 20 0 R")},
		rawObj{11, formXObj("/Im 20 0 R /OffOnly 21 0 R")},
		rawObj{12, formXObj("/Im 20 0 R")},
		rawObj{13, formXObj("/Im 20 0 R")},
		rawObj{20, grayImg("")},
		rawObj{21, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	shared := annotatedEntryFor(t, entries, 20)
	want := []annotationOwner{
		owner(7, "Widget", "Box", "N", "Off", 1, 3),
		owner(7, "Widget", "Box", "N", "On", 1, 3),
		owner(7, "Widget", "Box", "R", "", 1, 3),
		owner(7, "Widget", "Box", "D", "On", 1, 3),
	}
	if shared.AnnotationCount != 4 || !reflect.DeepEqual(shared.Annotations, want) {
		t.Errorf("image 20: annotationCount %d annotations %+v, want %+v", shared.AnnotationCount, shared.Annotations, want)
	}
	if shared.PageCount != 1 {
		t.Errorf("image 20 on %d pages, want 1: four appearances on one page count that page once", shared.PageCount)
	}
	offOnly := annotatedEntryFor(t, entries, 21)
	if offOnly.AnnotationCount != 1 || !reflect.DeepEqual(offOnly.Annotations, want[:1]) {
		t.Errorf("image 21: annotations %+v, want the /N /Off state only", offOnly.Annotations)
	}
}

func TestImageIndexAnnotationImageTwoFormsDeepHasTheFullPath(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, formXObj("/Fm1 10 0 R")},
		rawObj{10, formXObj("/Fm2 11 0 R")},
		rawObj{11, formXObj("/Im 9 0 R")},
		rawObj{9, grayImg("")},
	))
	groups := annotatedGroups(t, ins, "raw")
	if len(groups) != 1 || len(groups[0].Images) != 1 {
		t.Fatalf("groups %+v, want one use on page 1", groups)
	}
	if got := groups[0].Images[0].Path; !reflect.DeepEqual(got, []string{"Fm1", "Fm2", "Im"}) {
		t.Errorf("path %v, want the names from the appearance stream's /XObject down to the image", got)
	}
}

func TestImageIndexAnnotationAppearanceStreamWithoutSubtypeIsWalked(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, imgStream("/BBox [0 0 10 10] /Resources << /XObject << /Im 9 0 R >> >>", "q Q")},
		rawObj{9, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{9}) || entries[0].AnnotationCount != 1 {
		t.Errorf("entries %+v, want image 9 with one owner", entries)
	}
}

func TestImageIndexAnnotationFieldNameJoinsTheParentChain(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "21 0 R 22 0 R 23 0 R")},
		rawObj{18, "(Group)"},
		rawObj{19, "<< /T 18 0 R /Parent 20 0 R /Kids [21 0 R 22 0 R] >>"},
		rawObj{20, "<< /T (Form) /Kids [19 0 R] >>"},
		rawObj{21, "<< /Type /Annot /Subtype /Widget /Parent 19 0 R /Rect [0 0 10 10] /AP << /N 30 0 R >> >>"},
		rawObj{22, "<< /Type /Annot /Subtype /Widget /T (Kid) /Parent 19 0 R /Rect [0 0 10 10] /AP << /N 31 0 R >> >>"},
		rawObj{23, "<< /Type /Annot /Subtype /Stamp /T (Note) /Rect [0 0 10 10] /AP << /N 32 0 R >> >>"},
		rawObj{30, formXObj("/Im 40 0 R")},
		rawObj{31, formXObj("/Im 41 0 R")},
		rawObj{32, formXObj("/Im 42 0 R")},
		rawObj{40, grayImg("")},
		rawObj{41, grayImg("")},
		rawObj{42, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	for _, c := range []struct {
		img       int
		fieldName string
		why       string
	}{
		{40, "Form.Group", "a kid with no /T takes its parent's name, the parent's indirect /T dereferenced"},
		{41, "Form.Group.Kid", "a kid's own /T is the last part"},
		{42, "", "a stamp is not a field, whatever /T it carries"},
	} {
		e := annotatedEntryFor(t, entries, c.img)
		if len(e.Annotations) != 1 || e.Annotations[0].FieldName != c.fieldName {
			t.Errorf("image %d: annotations %+v, want fieldName %q (%s)", c.img, e.Annotations, c.fieldName, c.why)
		}
	}
}

func TestImageIndexAnnotationFieldNameStopsAtAParentCycle(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "21 0 R")},
		rawObj{21, "<< /Type /Annot /Subtype /Widget /T (A) /Parent 25 0 R /Rect [0 0 10 10] /AP << /N 30 0 R >> >>"},
		rawObj{25, "<< /T (B) /Parent 26 0 R >>"},
		rawObj{26, "<< /T (C) /Parent 25 0 R >>"},
		rawObj{30, formXObj("/Im 40 0 R")},
		rawObj{40, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{40}) {
		t.Fatalf("entries %v, want image 40 and no error row", got)
	}
	if a := entries[0].Annotations; len(a) != 1 || a[0].FieldName != "C.B.A" {
		t.Errorf("annotations %+v, want fieldName C.B.A: the chain stops when it reaches a dictionary already on it and keeps the parts read", a)
	}
}

func TestImageIndexDirectAnnotationsHaveNoObjectNumberAndStayDistinct(t *testing.T) {
	direct := "<< /Type /Annot /Subtype /FreeText /Rect [0 0 10 10] /DA (/Helv 10 Tf) /AP << /N 8 0 R >> >>"
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", direct+" "+direct)},
		rawObj{8, formXObj("/Im 9 0 R")},
		rawObj{9, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if len(entries) != 1 {
		t.Fatalf("entries %+v, want image 9 alone", entries)
	}
	freeText := owner(0, "FreeText", "", "N", "", 1, 3)
	if e := entries[0]; e.AnnotationCount != 2 || !reflect.DeepEqual(e.Annotations, []annotationOwner{freeText, freeText}) {
		t.Errorf("annotationCount %d annotations %+v, want two direct owners with objNum 0 and no node id", e.AnnotationCount, e.Annotations)
	}
}

func TestImageIndexAnnotationValuesThatAreNotAppearancesContributeNothing(t *testing.T) {
	annots := strings.Join([]string{
		"<< /Type /Annot /Subtype /Stamp /Rect [0 0 10 10] >>",
		stampAnnot("null"),
		stampAnnot("99 0 R"),
		stampAnnot("5"),
		stampAnnot("<< /N 5 >>"),
		stampAnnot("<< /N 99 0 R >>"),
		stampAnnot("<< /N << /On 5 /Off 99 0 R >> >>"),
		"42",
		"98 0 R",
		"7 0 R",
	}, " ")
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4)},
		rawObj{3, annotPage("/ImP 6 0 R", annots)},
		rawObj{4, "<< /Type /Page /Parent 2 0 R " + box + " /Annots 5 >>"},
		rawObj{6, grayImg("")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, formXObj("/Im 9 0 R")},
		rawObj{9, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{6, 9}) {
		t.Fatalf("entries %v, want the page image 6 and the image of the one real appearance, and no error row", got)
	}
	if e := annotatedEntryFor(t, entries, 9); e.AnnotationCount != 1 || len(e.Annotations) != 1 || e.Annotations[0].ObjNum != 7 {
		t.Errorf("image 9 annotations %+v, want stamp 7 alone", e.Annotations)
	}
	groups := annotatedGroups(t, ins, "raw")
	if len(groups) != 1 || groups[0].PageNum != 1 || groups[0].Incomplete {
		t.Errorf("groups %+v, want page 1 alone and complete; a non-array /Annots on page 2 adds nothing", groups)
	}
}

// ---------------------------------------------------------------------------
// One entry for page and appearance uses.
// ---------------------------------------------------------------------------

func TestImageIndexImageOnAPageAndInAnAnnotationOnAnotherPageIsOneEntry(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4)},
		rawObj{3, imgPage("/Im 9 0 R")},
		rawObj{4, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, formXObj("/Logo 9 0 R")},
		rawObj{9, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if len(entries) != 1 {
		t.Fatalf("entries %+v, want one entry for image 9", entries)
	}
	stamp := owner(7, "Stamp", "", "N", "", 2, 4)
	e := entries[0]
	if e.FirstPage != 1 || e.PageCount != 2 || !reflect.DeepEqual(e.FirstPages, []int{1, 2}) || !reflect.DeepEqual(e.FirstPageNodeIDs, []string{"obj:0:3", "obj:0:4"}) {
		t.Errorf("entry %+v, want first page 1 on pages 1 and 2", e)
	}
	if e.AnnotationCount != 1 || !reflect.DeepEqual(e.Annotations, []annotationOwner{stamp}) {
		t.Errorf("annotations %+v, want the stamp on page 2", e.Annotations)
	}
	pages, err := ins.GetImagePages("raw", 9)
	if err != nil || !reflect.DeepEqual(pageNums(pages), []int{1, 2}) {
		t.Errorf("GetImagePages %v (%v), want pages 1 and 2", pages, err)
	}
	groups := annotatedGroups(t, ins, "raw")
	want := []annotatedGroup{
		{PageNum: 1, NodeID: "obj:0:3", Images: []annotatedUse{{ObjNum: 9, Path: []string{"Im"}}}},
		{PageNum: 2, NodeID: "obj:0:4", Images: []annotatedUse{{ObjNum: 9, Path: []string{"Logo"}, Annotation: ownerPtr(stamp)}}},
	}
	if !reflect.DeepEqual(groups, want) {
		t.Errorf("groups %+v, want %+v", groups, want)
	}
}

func TestImageIndexImageOnAPageAndInAnAnnotationOnThatPageListsTheResourceUseFirst(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("/Im 9 0 R", "7 0 R")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, formXObj("/Logo 9 0 R")},
		rawObj{9, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if len(entries) != 1 || entries[0].PageCount != 1 || entries[0].AnnotationCount != 1 {
		t.Fatalf("entries %+v, want image 9 once, on one page, with one owner", entries)
	}
	groups := annotatedGroups(t, ins, "raw")
	stamp := owner(7, "Stamp", "", "N", "", 1, 3)
	want := []annotatedUse{{ObjNum: 9, Path: []string{"Im"}}, {ObjNum: 9, Path: []string{"Logo"}, Annotation: ownerPtr(stamp)}}
	if len(groups) != 1 || !reflect.DeepEqual(groups[0].Images, want) {
		t.Errorf("groups %+v, want page 1 listing the resource use, then the stamp use", groups)
	}
}

func TestImageIndexAnnotationListedOnTwoPagesOwnsItsImageOnBoth(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4, 5)},
		rawObj{3, annotPage("", "7 0 R 7 0 R")},
		rawObj{4, "<< /Type /Page /Parent 2 0 R " + box + " >>"},
		rawObj{5, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, formXObj("/Im 9 0 R")},
		rawObj{9, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if len(entries) != 1 {
		t.Fatalf("entries %+v, want image 9 alone", entries)
	}
	e := entries[0]
	want := []annotationOwner{owner(7, "Stamp", "", "N", "", 1, 3), owner(7, "Stamp", "", "N", "", 3, 5)}
	if e.AnnotationCount != 2 || !reflect.DeepEqual(e.Annotations, want) {
		t.Errorf("annotationCount %d annotations %+v, want one owner per page, the twice-listed annotation once on page 1", e.AnnotationCount, e.Annotations)
	}
	if !reflect.DeepEqual(e.FirstPages, []int{1, 3}) {
		t.Errorf("firstPages %v, want [1 3]", e.FirstPages)
	}
}

func TestImageIndexAppearanceOnlyImageSortsByItsAnnotationPage(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4, 5, 6, 7)},
		rawObj{3, imgPage("/Im 30 0 R")},
		rawObj{4, "<< /Type /Page /Parent 2 0 R " + box + " >>"},
		rawObj{5, "<< /Type /Page /Parent 2 0 R " + box + " >>"},
		rawObj{6, annotPage("", "20 0 R")},
		rawObj{7, imgPage("/Im 31 0 R")},
		rawObj{20, stampAnnot("<< /N 21 0 R >>")},
		rawObj{21, formXObj("/Im 8 0 R")},
		rawObj{8, grayImg("")},
		rawObj{30, grayImg("")},
		rawObj{31, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{30, 8, 31}) {
		t.Fatalf("entries %v, want [30 8 31]: the appearance-only image sorts by its annotation's page 4", got)
	}
	if e := entries[1]; e.FirstPage != 4 || e.PageCount != 1 {
		t.Errorf("entry %+v, want first page 4 on one page", e)
	}
}

// ---------------------------------------------------------------------------
// Bounds.
// ---------------------------------------------------------------------------

func TestImageIndexAnnotationFormThatPointsBackToTheAppearanceIsWalkedOnce(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, formXObj("/Im 9 0 R /Fm 10 0 R")},
		rawObj{10, formXObj("/Back 8 0 R")},
		rawObj{9, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{9}) || entries[0].AnnotationCount != 1 {
		t.Errorf("entries %+v, want image 9 once with one owner and no error row", entries)
	}
}

// appearanceChainObjs gives page 1 one stamp (7) whose /AP /N stream 8 heads
// a chain of n nested forms (objs 10..): the first names image 5, the last
// names image 6. Page 2 names image 90 in its resources.
func appearanceChainObjs(n int) []rawObj {
	objs := []rawObj{
		{1, rawCatalog}, {2, imgPages("", 3, 4)},
		{3, annotPage("", "7 0 R")}, {4, imgPage("/ImH 90 0 R")},
		{5, grayImg("")}, {6, grayImg("")}, {90, grayImg("")},
		{7, stampAnnot("<< /N 8 0 R >>")}, {8, formXObj("/Fm 10 0 R")},
	}
	for i := range n {
		num := 10 + i
		var x string
		switch i {
		case 0:
			x = fmt.Sprintf("/ImTop 5 0 R /Fm %d 0 R", num+1)
		case n - 1:
			x = "/ImDeep 6 0 R"
		default:
			x = fmt.Sprintf("/Fm %d 0 R", num+1)
		}
		objs = append(objs, rawObj{num, formXObj(x)})
	}
	return objs
}

func TestImageIndexAppearanceStreamCountsAsOneFormLevelForTheNestingCap(t *testing.T) {
	// The appearance stream is depth 0 and the k-th nested form depth k, so
	// 31 nested forms are walked to the end and the 32nd is the first not
	// walked, as the 33rd form of a chain in a page's /XObject is.
	ins, _ := openUnvalidated(t, rawPDF(appearanceChainObjs(maxFormWalkDepth)...))
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{5, 90, 0}) {
		t.Fatalf("entries %v, want image 5 (form 1), image 90 (page 2), then one error row", got)
	}
	want := fmt.Sprintf("Form XObject nesting deeper than 32 at %d 0 R on page 1; deeper forms were not walked", 10+maxFormWalkDepth-1)
	if entries[2].Err != want {
		t.Errorf("error row %q, want %q", entries[2].Err, want)
	}
	groups := annotatedGroups(t, ins, "raw")
	if g := annotatedGroupFor(t, groups, 1); !g.Incomplete {
		t.Errorf("page 1 group %+v, want incomplete", g)
	}
	if g := annotatedGroupFor(t, groups, 2); g.Incomplete {
		t.Errorf("page 2 group %+v, want complete: the walk goes on after the cap", g)
	}

	ins, _ = openUnvalidated(t, rawPDF(appearanceChainObjs(maxFormWalkDepth-1)...))
	entries = annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{5, 6, 90}) {
		t.Errorf("an appearance with %d nested forms: entries %v, want [5 6 90] and no error row", maxFormWalkDepth-1, got)
	}
}

func TestImageIndexAppearanceSharedByAThousandWidgetsIsWalkedOnce(t *testing.T) {
	objs := []rawObj{{1, rawCatalog}, {2, imgPages("", 3)}, {8, formXObj("/Im 9 0 R")}, {9, grayImg("")}}
	refs := make([]string, 1000)
	for i := range refs {
		num := 100 + i
		refs[i] = fmt.Sprintf("%d 0 R", num)
		objs = append(objs, rawObj{num, fmt.Sprintf("<< /Type /Annot /Subtype /Widget /FT /Btn /T (W%d) /Rect [0 0 10 10] /AP << /N 8 0 R >> >>", i)})
	}
	objs = append(objs, rawObj{3, annotPage("", strings.Join(refs, " "))})
	ins, doc := openUnvalidated(t, rawPDF(objs...))
	w := buildWithBudget(t, doc, maxImageWalkEntries)
	// 1,000 /Annots elements, 1,000 appearance visits, the stream's one
	// /XObject entry once.
	if w.examined != 2001 || w.stopped {
		t.Errorf("examined %d, stopped %v; want 2001 and the walk finished", w.examined, w.stopped)
	}
	entries := annotatedIndex(t, ins, "raw")
	if len(entries) != 1 {
		t.Fatalf("entries %+v, want image 9 alone", entries)
	}
	e := entries[0]
	if e.AnnotationCount != 1000 || len(e.Annotations) != maxImageFirstPages {
		t.Fatalf("annotationCount %d with %d owners listed, want 1000 and %d", e.AnnotationCount, len(e.Annotations), maxImageFirstPages)
	}
	if first := e.Annotations[0]; first != owner(100, "Widget", "W0", "N", "", 1, 3) {
		t.Errorf("first owner %+v, want widget 100 (W0)", first)
	}
	groups := annotatedGroups(t, ins, "raw")
	if len(groups) != 1 || len(groups[0].Images) != 1000 {
		t.Errorf("page 1 lists %d uses, want 1000: the groups carry every owner", len(groups[0].Images))
	}
}

// widgetPage returns the objects of a one-page document with n widgets, each
// carrying entries.
func widgetPage(n int, entries string) []rawObj {
	objs := []rawObj{{1, rawCatalog}, {2, imgPages("", 3)}, {8, formXObj("/Im 9 0 R")}, {9, grayImg("")}}
	refs := make([]string, n)
	for i := range refs {
		refs[i] = fmt.Sprintf("%d 0 R", 100+i)
		objs = append(objs, rawObj{100 + i, "<< /Type /Annot /Subtype /Widget /Rect [0 0 10 10] /AP << /N 8 0 R >> " + entries + " >>"})
	}
	return append(objs, rawObj{3, annotPage("", strings.Join(refs, " "))})
}

func TestImageIndexFieldNameStringSharedByManyWidgetsIsDecodedOnce(t *testing.T) {
	const size = 1 << 20
	objs := append(widgetPage(200, "/T 7 0 R"), rawObj{7, "(" + strings.Repeat("a", size) + ")"})
	ins, doc := openUnvalidated(t, rawPDF(objs...))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	buildWithBudget(t, doc, maxImageWalkEntries)
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > 50*size {
		t.Errorf("the walk allocated %d MB for one 1 MB name shared by 200 widgets", got>>20)
	}
	want := strings.Repeat("a", maxFieldNameBytes) + "..."
	for _, a := range annotatedIndex(t, ins, "raw")[0].Annotations {
		if a.FieldName != want {
			t.Fatalf("widget %d has a field name of %d bytes, want the cut name", a.ObjNum, len(a.FieldName))
		}
	}
}

func TestImageIndexCloseStopsTheWalkInsideAPage(t *testing.T) {
	_, doc := openUnvalidated(t, rawPDF(widgetPage(1000, "/T (W)")...))
	pt, _ := doc.pageTree()
	w := newImageWalker(doc.PDFContext)
	w.closed = func() bool { return w.examined >= 10 }
	if _, err := w.build(pt); !errors.Is(err, errImageIndexCanceled) {
		t.Errorf("build error %v, want errImageIndexCanceled", err)
	}
	if w.examined > 20 {
		t.Errorf("examined %d entries, want the walk to stop soon after the close at 10", w.examined)
	}
}

func TestImageIndexBudgetSpentInTheAnnotationWalkStopsTheWalk(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4)},
		rawObj{3, annotPage("", "20 0 R 21 0 R 22 0 R")},
		rawObj{4, imgPage("/ImH 43 0 R")},
		rawObj{20, stampAnnot("<< /N 30 0 R >>")},
		rawObj{21, stampAnnot("<< /N 31 0 R >>")},
		rawObj{22, stampAnnot("<< /N 32 0 R >>")},
		rawObj{30, formXObj("/Im 40 0 R")},
		rawObj{31, formXObj("/Im 41 0 R")},
		rawObj{32, formXObj("/Im 42 0 R")},
		rawObj{40, grayImg("")}, rawObj{41, grayImg("")}, rawObj{42, grayImg("")}, rawObj{43, grayImg("")},
	))
	// Element 20, its appearance, the appearance's entry, element 21; the
	// visit of 21's appearance is refused.
	w := buildWithBudget(t, doc, 4)
	if !w.stopped || w.examined != 4 {
		t.Errorf("stopped %v after %d, want stopped after 4", w.stopped, w.examined)
	}
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{40, 0}) {
		t.Fatalf("entries %v, want the image reached before the stop, then the stop row", got)
	}
	if want := "image walk stopped after 4 resource entries at page 1; page 2 was not walked"; entries[1].Err != want {
		t.Errorf("stop row %q, want %q", entries[1].Err, want)
	}
	groups := annotatedGroups(t, ins, "raw")
	if len(groups) != 1 || !groups[0].Incomplete {
		t.Errorf("groups %+v, want page 1 alone and incomplete", groups)
	}
}

func TestImageIndexUseLimitCountsAnnotationUses(t *testing.T) {
	objs := []rawObj{{1, rawCatalog}, {2, imgPages("", 3, 4)}}
	for p, page := range []int{3, 4} {
		var refs []string
		for i := range 3 {
			annot, ap, img := 20+10*p+i, 50+10*p+i, 80+10*p+i
			refs = append(refs, fmt.Sprintf("%d 0 R", annot))
			objs = append(objs,
				rawObj{annot, stampAnnot(fmt.Sprintf("<< /N %d 0 R >>", ap))},
				rawObj{ap, formXObj(fmt.Sprintf("/Im %d 0 R", img))},
				rawObj{img, grayImg("")})
		}
		objs = append(objs, rawObj{page, annotPage("", strings.Join(refs, " "))})
	}
	ins, doc := openUnvalidated(t, rawPDF(objs...))
	pt, _ := doc.pageTree()
	w := newImageWalker(doc.PDFContext)
	w.useLimit = 3
	if _, err := doc.imageIndex.get(func() (*imageTree, error) { return w.build(pt) }); err != nil {
		t.Fatal(err)
	}
	if !w.stopped || w.uses > 3 {
		t.Errorf("stopped %v with %d uses, want the walk stopped within 3 annotation uses", w.stopped, w.uses)
	}
	entries := annotatedIndex(t, ins, "raw")
	if len(entries) == 0 {
		t.Fatal("empty index, want the annotation images and the use-limit stop row")
	}
	last := entries[len(entries)-1]
	if last.NodeID != "" || !strings.HasPrefix(last.Err, "image walk stopped at the limit of 3 image uses at page ") {
		t.Errorf("last row %+v, want the use-limit stop row", last)
	}
}

// ---------------------------------------------------------------------------
// Failures.
// ---------------------------------------------------------------------------

func TestImageIndexAnnotationValuesThatFailToResolveAreErrorRows(t *testing.T) {
	cases := []struct {
		name    string
		annots  string
		annot7  string
		extra   []rawObj
		damaged int
		want    []int
		row     string
	}{
		{"/Annots", "40 0 R", stampAnnot("<< /N 8 0 R >>"), []rawObj{{40, "[7 0 R 12 0 R]"}}, 40, []int{6, 0},
			"/Annots (40 0 R) of page 1 could not be read: object stream damaged"},
		{"annotation", "[7 0 R 12 0 R]", "<< >>", nil, 7, []int{14, 6, 0},
			"annotation /Annots[0] (7 0 R) on page 1 could not be read: object stream damaged"},
		{"/AP", "[7 0 R 12 0 R]", stampAnnot("41 0 R"), []rawObj{{41, "<< /N 8 0 R >>"}}, 41, []int{14, 6, 0},
			"/AP (41 0 R) of annotation 7 0 R on page 1 could not be read: object stream damaged"},
		{"/N", "[7 0 R 12 0 R]", stampAnnot("<< /N 42 0 R >>"), []rawObj{{42, "<< >>"}}, 42, []int{14, 6, 0},
			"/AP /N (42 0 R) of annotation 7 0 R on page 1 could not be read: object stream damaged"},
		{"state", "[7 0 R 12 0 R]", stampAnnot("<< /N << /On 43 0 R >> >>"), []rawObj{{43, "<< >>"}}, 43, []int{14, 6, 0},
			"/AP /N /On (43 0 R) of annotation 7 0 R on page 1 could not be read: object stream damaged"},
		{"appearance /Resources", "[7 0 R 12 0 R]", stampAnnot("<< /N 8 0 R >>"), []rawObj{{44, "<< >>"}}, 44, []int{14, 6, 0},
			"/AP /N (8 0 R) of annotation 7 0 R on page 1 could not be read: /Resources: object stream damaged"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			appearance := formXObj("/Im 9 0 R")
			if c.name == "appearance /Resources" {
				appearance = imgStream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources 44 0 R", "q Q")
			}
			objs := []rawObj{
				{1, rawCatalog},
				{2, imgPages("", 3, 4)},
				{3, "<< /Type /Page /Parent 2 0 R " + box + " /Resources << >> /Annots " + c.annots + " >>"},
				{4, imgPage("/ImP 6 0 R")},
				{6, grayImg("")},
				{7, c.annot7},
				{8, appearance},
				{9, grayImg("")},
				{12, stampAnnot("<< /N 13 0 R >>")},
				{13, formXObj("/Im 14 0 R")},
				{14, grayImg("")},
			}
			ins, doc := openUnvalidated(t, rawPDF(append(objs, c.extra...)...))
			damagedObject(t, doc, c.damaged, errors.New("object stream damaged"), false)

			entries := annotatedIndex(t, ins, "raw")
			if got := annotatedObjNums(entries); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("entries %v, want %v", got, c.want)
			}
			if last := entries[len(entries)-1]; last.NodeID != "" || last.Err != c.row {
				t.Errorf("error row %q, want %q", last.Err, c.row)
			}
			groups := annotatedGroups(t, ins, "raw")
			if g := annotatedGroupFor(t, groups, 1); !g.Incomplete {
				t.Errorf("page 1 group %+v, want incomplete", g)
			}
			if g := annotatedGroupFor(t, groups, 2); g.Incomplete || len(g.Images) != 1 {
				t.Errorf("page 2 group %+v, want complete with its image: later pages are still walked", g)
			}
		})
	}
}

func TestImageIndexAnnotationFailureNamesEveryPageItCutShort(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{4, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("41 0 R")},
		rawObj{41, "<< >>"},
	))
	damagedObject(t, doc, 41, errors.New("object stream damaged"), false)
	entries := annotatedIndex(t, ins, "raw")
	if len(entries) != 1 {
		t.Fatalf("entries %+v, want one error row", entries)
	}
	if want := "/AP (41 0 R) of annotation 7 0 R on pages 1-2 could not be read: object stream damaged"; entries[0].Err != want {
		t.Errorf("error row %q, want %q", entries[0].Err, want)
	}
	groups := annotatedGroups(t, ins, "raw")
	if len(groups) != 2 || !groups[0].Incomplete || !groups[1].Incomplete {
		t.Errorf("groups %+v, want pages 1 and 2 both incomplete", groups)
	}
}

func TestImageIndexAnnotationThatPanicsOnResolveIsAnErrorRowAndTheNextIsWalked(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R 12 0 R")},
		rawObj{7, "<< >>"},
		rawObj{12, stampAnnot("<< /N 13 0 R >>")},
		rawObj{13, formXObj("/Im 14 0 R")},
		rawObj{14, grayImg("")},
	))
	damagedObject(t, doc, 7, errors.New("object stream damaged"), true)
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{14, 0}) {
		t.Fatalf("entries %v, want the next annotation's image and one error row", got)
	}
	if want := "annotation /Annots[0] (7 0 R) on page 1 could not be read: pdf parsing panic: object stream damaged"; entries[1].Err != want {
		t.Errorf("error row %q, want %q", entries[1].Err, want)
	}
}

func TestImageIndexDirectAnnotationThatPanicsIsAnErrorRowKeyedByIndex(t *testing.T) {
	direct := "<< /Type /Annot /Subtype /Stamp /Rect [0 0 10 10] /AP 41 0 R >>"
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", direct+" 12 0 R")},
		rawObj{12, stampAnnot("<< /N 13 0 R >>")},
		rawObj{13, formXObj("/Im 14 0 R")},
		rawObj{14, grayImg("")},
		rawObj{41, "<< >>"},
	))
	damagedObject(t, doc, 41, errors.New("object stream damaged"), true)
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{14, 0}) {
		t.Fatalf("entries %v, want the next annotation's image and one error row", got)
	}
	if want := "annotation /Annots[0] on page 1 could not be read: pdf parsing panic: object stream damaged"; entries[1].Err != want {
		t.Errorf("error row %q, want %q", entries[1].Err, want)
	}
}

// ---------------------------------------------------------------------------
// The committed fixtures.
// ---------------------------------------------------------------------------

// openTestdataFile opens a testdata file under tab through Inspector.Open.
func openTestdataFile(t *testing.T, rel string) *Inspector {
	t.Helper()
	ins := NewInspector()
	if _, err := ins.Open("fx", filepath.Join("..", "..", "testdata", filepath.FromSlash(rel))); err != nil {
		t.Fatalf("open %s: %v", rel, err)
	}
	t.Cleanup(func() { _ = ins.Close("fx") })
	return ins
}

func TestImageIndexAnnotationFixtureSignedWidgets(t *testing.T) {
	ins := openTestdataFile(t, "signed-incremental-ltv.pdf")
	entries := annotatedIndex(t, ins, "fx")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{9, 17, 24, 31, 38}) {
		t.Fatalf("entries %v, want the five widget images", got)
	}
	for i, widget := range []int{7, 15, 22, 29, 36} {
		e := entries[i]
		want := owner(widget, "Widget", fmt.Sprintf("Signature%d", i+1), "N", "", 1, 3)
		if e.PageCount != 1 || e.AnnotationCount != 1 || !reflect.DeepEqual(e.Annotations, []annotationOwner{want}) {
			t.Errorf("image %d: %+v, want one page and owner %+v", e.ObjNum, e, want)
		}
	}
}

func TestImageIndexAnnotationFixturePageGroups(t *testing.T) {
	t.Run("appearance-images", func(t *testing.T) {
		ins := openTestdataFile(t, "annotation-appearances/appearance-images.pdf")
		stamp := func(page, pageObj int) *annotationOwner {
			return ownerPtr(owner(30, "Stamp", "", "N", "", page, pageObj))
		}
		widget := func(ap, state string) *annotationOwner {
			return ownerPtr(owner(21, "Widget", "Group", ap, state, 2, 4))
		}
		freeText := ownerPtr(owner(0, "FreeText", "", "N", "", 3, 5))
		want := []annotatedGroup{
			{PageNum: 1, NodeID: "obj:0:3", Images: []annotatedUse{
				{ObjNum: 10, Path: []string{"ImA"}},
				{ObjNum: 11, Path: []string{"Fm", "ImB"}, Annotation: stamp(1, 3)},
				{ObjNum: 10, Path: []string{"ImA"}, Annotation: stamp(1, 3)},
			}},
			{PageNum: 2, NodeID: "obj:0:4", Images: []annotatedUse{
				{ObjNum: 13, Path: []string{"ImD"}, Annotation: widget("N", "Off")},
				{ObjNum: 12, Path: []string{"ImC"}, Annotation: widget("N", "On")},
				{ObjNum: 12, Path: []string{"ImC"}, Annotation: widget("D", "On")},
			}},
			{PageNum: 3, NodeID: "obj:0:5", Images: []annotatedUse{
				{ObjNum: 11, Path: []string{"Fm", "ImB"}, Annotation: stamp(3, 5)},
				{ObjNum: 10, Path: []string{"ImA"}, Annotation: stamp(3, 5)},
				{ObjNum: 14, Path: []string{"ImE"}, Annotation: freeText},
			}},
		}
		if got := annotatedGroups(t, ins, "fx"); !reflect.DeepEqual(got, want) {
			t.Errorf("groups\n %s\nwant\n %s", mustJSON(t, got), mustJSON(t, want))
		}
	})
	t.Run("appearance-bounds", func(t *testing.T) {
		ins := openTestdataFile(t, "annotation-appearances/appearance-bounds.pdf")
		want := []annotatedGroup{
			{PageNum: 1, NodeID: "obj:0:3", Incomplete: true, Images: []annotatedUse{
				{ObjNum: 10, Path: []string{"ImF"}, Annotation: ownerPtr(owner(20, "Stamp", "", "N", "", 1, 3))},
				{ObjNum: 11, Path: []string{"Fm", "ImG1"}, Annotation: ownerPtr(owner(21, "Stamp", "", "N", "", 1, 3))},
			}},
			{PageNum: 2, NodeID: "obj:0:4", Images: []annotatedUse{{ObjNum: 12, Path: []string{"ImH"}}}},
		}
		if got := annotatedGroups(t, ins, "fx"); !reflect.DeepEqual(got, want) {
			t.Errorf("groups\n %s\nwant\n %s", mustJSON(t, got), mustJSON(t, want))
		}
	})
}

// ---------------------------------------------------------------------------
// Files with no image in an annotation appearance.
// ---------------------------------------------------------------------------

// annotationFreeFixtures lists every testdata PDF that opens with the empty
// password, other than the files whose appearances draw images.
func annotationFreeFixtures(t *testing.T) []string {
	t.Helper()
	root := filepath.Join("..", "..", "testdata")
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "annotation-appearances" {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".pdf") && d.Name() != "signed-incremental-ltv.pdf" {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) < 50 {
		t.Fatalf("found %d testdata PDFs, want the whole tree", len(files))
	}
	return files
}

func TestImageIndexFilesWithoutAppearanceImagesCarryEmptyAnnotationFields(t *testing.T) {
	opened := 0
	for i, path := range annotationFreeFixtures(t) {
		ins := NewInspector()
		tab := fmt.Sprintf("fx-%d", i)
		if _, err := ins.Open(tab, path); err != nil {
			continue
		}
		opened++
		for _, e := range annotatedIndex(t, ins, tab) {
			if e.AnnotationCount != 0 || e.Annotations == nil || len(e.Annotations) != 0 {
				t.Errorf("%s: entry %d has annotationCount %d annotations %v, want 0 and []", path, e.ObjNum, e.AnnotationCount, e.Annotations)
			}
		}
		for _, g := range annotatedGroups(t, ins, tab) {
			for _, u := range g.Images {
				if u.Annotation != nil {
					t.Errorf("%s: page %d use of %d has annotation %+v, want null", path, g.PageNum, u.ObjNum, *u.Annotation)
				}
			}
		}
		_ = ins.Close(tab)
	}
	if opened < 40 {
		t.Errorf("opened %d files, want most of testdata", opened)
	}
}

func TestImageIndexAnnotationResultsAreCopies(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("/Im0 5 0 R", "7 0 R")},
		rawObj{5, grayImg("")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, formXObj("/Logo 5 0 R")},
	))
	entries, _ := ins.GetImageIndex("raw")
	wantEntries := mustJSON(t, entries)
	groups, _ := ins.GetImagePageGroups("raw")
	wantGroups := mustJSON(t, groups)

	e := imageEntryFor(t, entries, 5)
	if len(e.Annotations) != 1 || len(groups) != 1 || len(groups[0].Images) != 2 || groups[0].Images[1].Annotation == nil {
		t.Fatalf("entry %+v groups %+v, want one owner and two page uses, the second from the stamp", *e, groups)
	}
	e.AnnotationCount = 99
	e.Annotations[0].FieldName = "X"
	e.Annotations = append(e.Annotations, ImageAnnotationRef{ObjNum: 99})
	groups[0].Images[1].Annotation.Subtype = "X"
	groups[0].Images[1].Annotation.PageNum = 99

	if got, _ := ins.GetImageIndex("raw"); !reflect.DeepEqual(mustJSON(t, got), wantEntries) {
		t.Errorf("index after mutating a result:\n%s\nwant\n%s", mustJSON(t, got), wantEntries)
	}
	if got, _ := ins.GetImagePageGroups("raw"); !reflect.DeepEqual(mustJSON(t, got), wantGroups) {
		t.Errorf("groups after mutating a result:\n%s\nwant\n%s", mustJSON(t, got), wantGroups)
	}
}

func TestImageIndexAnnotationWalkChangesNothingOnFilesWithoutAppearanceImages(t *testing.T) {
	compared := 0
	for i, path := range annotationFreeFixtures(t) {
		ins := NewInspector()
		tab := fmt.Sprintf("fx-%d", i)
		if _, err := ins.Open(tab, path); err != nil {
			continue
		}
		doc, err := ins.GetDocument(tab)
		if err != nil {
			t.Fatal(err)
		}
		with, err := doc.buildImageTree(newImageWalker(doc.PDFContext))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		off := newImageWalker(doc.PDFContext)
		off.skipAnnotations = true
		without, err := doc.buildImageTree(off)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		for _, c := range []struct {
			what      string
			got, want any
		}{
			{"entries", with.entries, without.entries},
			{"pages", with.pages, without.pages},
			{"groups", with.groups, without.groups},
			{"page node ids", with.pageNodeIDs, without.pageNodeIDs},
		} {
			g, _ := json.Marshal(c.got)
			w, _ := json.Marshal(c.want)
			if string(g) != string(w) {
				t.Errorf("%s: %s differ with the annotation walk on\n on: %s\noff: %s", path, c.what, g, w)
			}
		}
		for _, e := range with.entries {
			if e.AnnotationCount != 0 || e.Annotations == nil || len(e.Annotations) != 0 {
				t.Errorf("%s: entry %d annotationCount %d annotations %v, want 0 and empty", path, e.ObjNum, e.AnnotationCount, e.Annotations)
			}
		}
		for _, g := range with.groups {
			for _, u := range g.Images {
				if u.Annotation != nil {
					t.Errorf("%s: page %d use of %d has an annotation", path, g.PageNum, u.ObjNum)
				}
			}
		}
		compared++
		_ = ins.Close(tab)
	}
	if compared < 40 {
		t.Errorf("compared %d files, want most of testdata", compared)
	}
}

// ---------------------------------------------------------------------------
// Shared and oversized annotation values.
// ---------------------------------------------------------------------------

func TestImageIndexStateDictionaryEntriesAreChargedToTheBudget(t *testing.T) {
	states := []string{"/On 8 0 R"}
	for i := range 99 {
		states = append(states, fmt.Sprintf("/S%02d %d", i, i))
	}
	objs := []rawObj{
		{1, rawCatalog}, {2, imgPages("", 3)},
		{8, formXObj("/Im 9 0 R")}, {9, grayImg("")},
		{50, "<< " + strings.Join(states, " ") + " >>"},
	}
	refs := make([]string, 10)
	for i := range refs {
		refs[i] = fmt.Sprintf("%d 0 R", 100+i)
		objs = append(objs, rawObj{100 + i, stampAnnot("<< /N 50 0 R >>")})
	}
	objs = append(objs, rawObj{3, annotPage("", strings.Join(refs, " "))})
	_, doc := openUnvalidated(t, rawPDF(objs...))
	w := buildWithBudget(t, doc, maxImageWalkEntries)
	// 10 /Annots elements, 100 state entries per annotation, the appearance
	// stream's one /XObject entry once.
	if w.examined != 1011 || w.stopped {
		t.Errorf("examined %d, stopped %v; want 1011 and the walk finished: every state entry costs one budget entry, a stream or not", w.examined, w.stopped)
	}

	_, doc = openUnvalidated(t, rawPDF(objs...))
	w = buildWithBudget(t, doc, 150)
	if !w.stopped || w.examined != 150 {
		t.Errorf("stopped %v after %d, want a shared state dictionary to spend the budget of 150 and stop the walk", w.stopped, w.examined)
	}
}

func TestImageIndexStopInsideAStateDictionaryReadsNoFurtherState(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N << /A 8 0 R /B 10 0 R /C 41 0 R >> >>")},
		rawObj{8, formXObj("/Im 9 0 R")},
		rawObj{9, grayImg("")},
		rawObj{10, formXObj("/Im 9 0 R")},
		rawObj{41, "<< >>"},
	))
	damagedObject(t, doc, 41, errors.New("object stream damaged"), false)
	// The element, state A, A's /XObject entry; state B is refused.
	w := buildWithBudget(t, doc, 3)
	if !w.stopped || w.examined != 3 {
		t.Fatalf("stopped %v after %d, want stopped after 3", w.stopped, w.examined)
	}
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{9, 0}) {
		t.Fatalf("entries %+v, want image 9 and the stop row alone: state C is not read once the walk stopped", entries)
	}
	if want := "image walk stopped after 3 resource entries at page 1"; entries[1].Err != want {
		t.Errorf("stop row %q, want %q", entries[1].Err, want)
	}
}

func TestImageIndexAnnotationSubtypeAndStateAreCapped(t *testing.T) {
	sub, state := strings.Repeat("S", 5000), strings.Repeat("A", 5000)
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R 17 0 R")},
		rawObj{7, fmt.Sprintf("<< /Type /Annot /Subtype /%s /Rect [0 0 10 10] /AP << /N 10 0 R >> >>", sub)},
		rawObj{17, fmt.Sprintf("<< /Type /Annot /Subtype /%s /Rect [0 0 10 10] /AP << /N 10 0 R >> >>", sub)},
		rawObj{10, fmt.Sprintf("<< /%s 8 0 R >>", state)},
		rawObj{8, formXObj("/Im 9 0 R")},
		rawObj{9, grayImg("")},
	))
	e := annotatedEntryFor(t, annotatedIndex(t, ins, "raw"), 9)
	if len(e.Annotations) != 2 {
		t.Fatalf("annotations %d, want the two annotations", len(e.Annotations))
	}
	for _, o := range e.Annotations {
		if o.Subtype != sub[:maxFieldNameBytes]+"..." || o.State != state[:maxFieldNameBytes]+"..." {
			t.Errorf("owner %d subtype %d bytes, state %d bytes; want each cut to %d bytes then ...", o.ObjNum, len(o.Subtype), len(o.State), maxFieldNameBytes)
		}
	}
}

func TestImageIndexAnnotationFieldNameIsCappedAtAUTF8Boundary(t *testing.T) {
	long := strings.Repeat("p", 3000)
	// "x" then 1,000 U+00E9 as UTF-16BE: byte 1024 of the UTF-8 text falls
	// inside a character.
	accented := "<FEFF0078" + strings.Repeat("00E9", 1000) + ">"
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "21 0 R 22 0 R 23 0 R")},
		rawObj{19, "<< /T (" + long + ") /Kids [21 0 R] >>"},
		rawObj{21, "<< /Type /Annot /Subtype /Widget /T (Kid) /Parent 19 0 R /Rect [0 0 10 10] /AP << /N 30 0 R >> >>"},
		rawObj{22, "<< /Type /Annot /Subtype /Widget /T " + accented + " /Rect [0 0 10 10] /AP << /N 31 0 R >> >>"},
		rawObj{23, "<< /Type /Annot /Subtype /Widget /T (Short) /Parent 19 0 R /Rect [0 0 10 10] /AP << /N 32 0 R >> >>"},
		rawObj{30, formXObj("/Im 40 0 R")},
		rawObj{31, formXObj("/Im 41 0 R")},
		rawObj{32, formXObj("/Im 42 0 R")},
		rawObj{40, grayImg("")},
		rawObj{41, grayImg("")},
		rawObj{42, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	capped := strings.Repeat("p", maxFieldNameBytes) + "..."
	for _, c := range []struct {
		img  int
		want string
	}{
		{40, capped},
		{41, "x" + strings.Repeat("\u00e9", 511) + "..."},
		{42, capped},
	} {
		e := annotatedEntryFor(t, entries, c.img)
		if len(e.Annotations) != 1 || e.Annotations[0].FieldName != c.want {
			got := ""
			if len(e.Annotations) == 1 {
				got = e.Annotations[0].FieldName
			}
			t.Errorf("image %d: fieldName of %d bytes %.40q..., want %d bytes %.40q...", c.img, len(got), got, len(c.want), c.want)
		}
	}
}

func TestImageIndexAnnotationMetOnManyPagesSharesItsNames(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4)},
		rawObj{3, annotPage("", "21 0 R 22 0 R")},
		rawObj{4, annotPage("", "21 0 R")},
		rawObj{19, "<< /T (Form) /Kids [21 0 R] >>"},
		rawObj{21, "<< /Type /Annot /Subtype /Widget /T (Kid) /Parent 19 0 R /Rect [0 0 10 10] /AP << /N 50 0 R >> >>"},
		rawObj{22, stampAnnot("<< /N 50 0 R >>")},
		rawObj{50, "<< /On#FF 8 0 R >>"},
		rawObj{8, formXObj("/Im 9 0 R")},
		rawObj{9, grayImg("")},
	))
	buildWithBudget(t, doc, maxImageWalkEntries)
	entries, err := ins.GetImageIndex("raw")
	if err != nil {
		t.Fatal(err)
	}
	a := imageEntryFor(t, entries, 9).Annotations
	if len(a) != 3 || a[0].ObjNum != 21 || a[1].ObjNum != 22 || a[2].ObjNum != 21 {
		t.Fatalf("annotations %+v, want widget 21, stamp 22 on page 1, widget 21 on page 2", a)
	}
	if a[0].FieldName != "Form.Kid" || unsafe.StringData(a[0].FieldName) != unsafe.StringData(a[2].FieldName) {
		t.Errorf("widget 21 field names %q and %q, want Form.Kid built once and shared by both pages", a[0].FieldName, a[2].FieldName)
	}
	if a[0].State != "On#ff" || unsafe.StringData(a[0].State) != unsafe.StringData(a[1].State) || unsafe.StringData(a[0].State) != unsafe.StringData(a[2].State) {
		t.Errorf("states %q %q %q, want On#ff converted once and shared by every use", a[0].State, a[1].State, a[2].State)
	}
}

func TestImageIndexFieldDictionaryTitleIsReadOnce(t *testing.T) {
	_, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "21 0 R 22 0 R")},
		rawObj{21, "<< /Type /Annot /Subtype /Widget /T (A1) /Parent 25 0 R /Rect [0 0 10 10] /AP << /N 30 0 R >> >>"},
		rawObj{22, "<< /Type /Annot /Subtype /Widget /T (A2) /Parent 25 0 R /Rect [0 0 10 10] /AP << /N 30 0 R >> >>"},
		rawObj{25, "<< /T (B) /Parent 26 0 R >>"},
		rawObj{26, "<< /T (C) /Parent 25 0 R >>"},
		rawObj{30, formXObj("/Im 40 0 R")},
		rawObj{40, grayImg("")},
	))
	w := buildWithBudget(t, doc, maxImageWalkEntries)
	// A cycle-cut chain is not memoised by name, so each widget climbs it;
	// each dictionary's /T is still read once.
	if len(w.partNames) != 4 {
		t.Errorf("%d /T reads memoised, want 4: the two widgets and the two parents", len(w.partNames))
	}
	r := w.records[40]
	if r == nil || len(r.annotations) != 2 || r.annotations[0].FieldName != "C.B.A1" || r.annotations[1].FieldName != "C.B.A2" {
		t.Errorf("record %+v, want owners C.B.A1 and C.B.A2", r)
	}
}

func TestImageIndexAnnotationParentNameOfExactlyTheCapIsCutWithTheChild(t *testing.T) {
	parent := strings.Repeat("p", maxFieldNameBytes)
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "21 0 R")},
		rawObj{19, "<< /T (" + parent + ") /Kids [21 0 R] >>"},
		rawObj{21, "<< /Type /Annot /Subtype /Widget /T (Kid) /Parent 19 0 R /Rect [0 0 10 10] /AP << /N 30 0 R >> >>"},
		rawObj{30, formXObj("/Im 40 0 R")},
		rawObj{40, grayImg("")},
	))
	e := annotatedEntryFor(t, annotatedIndex(t, ins, "raw"), 40)
	want := parent + "..."
	if len(e.Annotations) != 1 || e.Annotations[0].FieldName != want {
		t.Fatalf("annotations %d, want one owner named the parent then \"...\": the child part was cut", len(e.Annotations))
	}
}

func TestClipFieldNameOfBytesWithNoCharacterStartCutsAtTheLimit(t *testing.T) {
	got := clipFieldName(strings.Repeat("\xbf", 3000))
	if want := strings.Repeat("\xbf", maxFieldNameBytes) + "..."; got.s != want || !got.clipped {
		t.Errorf("clipped to %d bytes (clipped %v), want %d bytes ending in \"...\"", len(got.s), got.clipped, len(want))
	}
}

func TestImageIndexBrokenFormReachedAsXObjectAndAsAppearanceGetsARowPerRoute(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4, 5)},
		rawObj{3, imgPage("/Fm 8 0 R")},
		rawObj{4, annotPage("", "7 0 R")},
		rawObj{5, imgPage("/Fm 8 0 R")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, imgStream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources 44 0 R", "q Q")},
		rawObj{44, "<< >>"},
	))
	damagedObject(t, doc, 44, errors.New("object stream damaged"), false)
	entries := annotatedIndex(t, ins, "raw")
	var rows []string
	for _, e := range entries {
		rows = append(rows, e.Err)
	}
	want := []string{
		"/XObject entry /Fm (8 0 R) on pages 1, 3 could not be read: /Resources: object stream damaged",
		"/AP /N (8 0 R) of annotation 7 0 R on page 2 could not be read: /Resources: object stream damaged",
	}
	if !reflect.DeepEqual(rows, want) {
		t.Errorf("error rows %q, want %q", rows, want)
	}
	for _, g := range annotatedGroups(t, ins, "raw") {
		if !g.Incomplete {
			t.Errorf("page %d group %+v, want incomplete", g.PageNum, g)
		}
	}
}

func TestImageIndexAppearanceReachingAnImageTwiceCountsOneUse(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, formXObj("/Im1 10 0 R /Im2 10 0 R /Fa 11 0 R /Fb 12 0 R")},
		rawObj{10, grayImg("")},
		rawObj{11, formXObj("/Im 10 0 R")},
		rawObj{12, formXObj("/Im 10 0 R")},
	))
	e := annotatedEntryFor(t, annotatedIndex(t, ins, "raw"), 10)
	if e.AnnotationCount != 1 || len(e.Annotations) != 1 {
		t.Errorf("annotationCount %d, annotations %+v, want one use by the stamp's /N", e.AnnotationCount, e.Annotations)
	}
	g := annotatedGroupFor(t, annotatedGroups(t, ins, "raw"), 1)
	if len(g.Images) != 1 {
		t.Errorf("page 1 uses %+v, want image 10 once", g.Images)
	}
}

func TestImageIndexBudgetSpentReadsNoFurtherAppearanceEntry(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N 8 0 R /R 41 0 R >>")},
		rawObj{8, formXObj("/Im 9 0 R")},
		rawObj{9, grayImg("")},
		rawObj{41, "<< >>"},
	))
	damagedObject(t, doc, 41, errors.New("object stream damaged"), false)
	// The element, /N, /N's /XObject entry; /R is refused.
	w := buildWithBudget(t, doc, 3)
	if !w.stopped || w.examined != 3 {
		t.Fatalf("stopped %v after %d, want stopped after 3", w.stopped, w.examined)
	}
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{9, 0}) {
		t.Fatalf("entries %+v, want image 9 and the stop row alone: /R is not read once the budget is spent", entries)
	}
	if want := "image walk stopped after 3 resource entries at page 1"; entries[1].Err != want {
		t.Errorf("stop row %q, want %q", entries[1].Err, want)
	}
}

func TestImageIndexAnnotationFieldNameDoesNotDependOnWalkOrder(t *testing.T) {
	// Fields 101 to 170, each the /Parent of the one before. Widget 21's
	// chain reaches past maxNodeIDDepth; widget 22's starts at field 110 and
	// fits.
	objs := []rawObj{
		{1, rawCatalog},
		{2, imgPages("", 3)},
		{21, "<< /Type /Annot /Subtype /Widget /T (W1) /Parent 101 0 R /Rect [0 0 10 10] /AP << /N 30 0 R >> >>"},
		{22, "<< /Type /Annot /Subtype /Widget /T (W2) /Parent 110 0 R /Rect [0 0 10 10] /AP << /N 31 0 R >> >>"},
		{30, formXObj("/Im 40 0 R")},
		{31, formXObj("/Im 41 0 R")},
		{40, grayImg("")},
		{41, grayImg("")},
	}
	for n := 101; n <= 170; n++ {
		parent := ""
		if n < 170 {
			parent = fmt.Sprintf(" /Parent %d 0 R", n+1)
		}
		objs = append(objs, rawObj{n, fmt.Sprintf("<< /T (P%d)%s >>", n, parent)})
	}
	widgetName := func(annots string) string {
		ins, _ := openUnvalidated(t, rawPDF(append(slices.Clone(objs), rawObj{3, annotPage("", annots)})...))
		e := annotatedEntryFor(t, annotatedIndex(t, ins, "raw"), 40)
		if len(e.Annotations) != 1 {
			t.Fatalf("annotations %+v, want widget 21 alone", e.Annotations)
		}
		return e.Annotations[0].FieldName
	}
	alone, after := widgetName("21 0 R"), widgetName("22 0 R 21 0 R")
	if alone != after {
		t.Errorf("widget 21 is %d parts walked alone and %d parts after widget 22, want the same name", strings.Count(alone, ".")+1, strings.Count(after, ".")+1)
	}
	if parts := strings.Count(alone, ".") + 1; parts != maxNodeIDDepth+1 {
		t.Errorf("widget 21 has %d parts, want %d: its own /T and the parents up to maxNodeIDDepth", parts, maxNodeIDDepth+1)
	}
}

// deepFieldChainObjs returns ten widgets on page 3, objects 21 to 30, sharing
// appearance 31 (image 40), each with /Parent 101 on a field chain 101 to 170
// that reaches past maxNodeIDDepth, so no widget's chain is memoised.
func deepFieldChainObjs() []rawObj {
	objs := []rawObj{{1, rawCatalog}, {2, imgPages("", 3)}, {31, formXObj("/Im 40 0 R")}, {40, grayImg("")}}
	var refs []string
	for n := 21; n <= 30; n++ {
		refs = append(refs, fmt.Sprintf("%d 0 R", n))
		objs = append(objs, rawObj{n, fmt.Sprintf("<< /Type /Annot /Subtype /Widget /T (W%d) /Parent 101 0 R /Rect [0 0 10 10] /AP << /N 31 0 R >> >>", n)})
	}
	for n := 101; n <= 170; n++ {
		parent := ""
		if n < 170 {
			parent = fmt.Sprintf(" /Parent %d 0 R", n+1)
		}
		objs = append(objs, rawObj{n, fmt.Sprintf("<< /T (P%d)%s >>", n, parent)})
	}
	return append(objs, rawObj{3, annotPage("", strings.Join(refs, " "))})
}

func TestImageIndexFieldNameParentReadsAreChargedToTheBudget(t *testing.T) {
	_, doc := openUnvalidated(t, rawPDF(deepFieldChainObjs()...))
	w := buildWithBudget(t, doc, maxImageWalkEntries)
	// Per widget: its /Annots element, 64 parent reads, its appearance visit;
	// then the stream's one /XObject entry once.
	if want := 10*(1+maxNodeIDDepth+1) + 1; w.examined != want || w.stopped {
		t.Errorf("examined %d, stopped %v; want %d and the walk finished", w.examined, w.stopped, want)
	}
}

func TestImageIndexBudgetSpentOnFieldNamesStopsTheWalk(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(deepFieldChainObjs()...))
	w := buildWithBudget(t, doc, 100)
	if !w.stopped || w.examined != 100 {
		t.Fatalf("stopped %v after %d entries, want the walk stopped at the budget of 100", w.stopped, w.examined)
	}
	entries := annotatedIndex(t, ins, "raw")
	last := entries[len(entries)-1]
	if last.Err != "image walk stopped after 100 resource entries at page 1" {
		t.Errorf("last row %q, want the budget stop row", last.Err)
	}
}

func TestImageIndexSharedFailingAppearanceCostsOneUseForItsIssue(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4)},
		rawObj{3, annotPage("/ImP 6 0 R", "7 0 R 17 0 R 27 0 R")},
		rawObj{4, imgPage("/ImQ 9 0 R")},
		rawObj{6, grayImg("")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{17, stampAnnot("<< /N 8 0 R >>")},
		rawObj{27, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, imgStream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources 44 0 R", "q Q")},
		rawObj{9, grayImg("")},
		rawObj{44, "<< >>"},
	))
	damagedObject(t, doc, 44, errors.New("object stream damaged"), false)
	// Image 6, the issue's one page range, image 9: three uses, however many
	// annotations meet the failing appearance.
	w := buildWithUseLimit(t, doc, 3)
	if w.stopped || w.uses != 3 {
		t.Fatalf("stopped %v with %d uses, want the walk finished at three uses", w.stopped, w.uses)
	}
	if got := annotatedObjNums(annotatedIndex(t, ins, "raw")); !reflect.DeepEqual(got, []int{6, 9, 0}) {
		t.Errorf("entries %v, want images 6 and 9 and the appearance row", got)
	}
}

// ---------------------------------------------------------------------------
// Error-row labels and stops between annotation values.
// ---------------------------------------------------------------------------

// buildWithUseLimit builds doc's image index with the use limit set to limit
// and returns the walker.
func buildWithUseLimit(t *testing.T, doc *DocumentState, limit int) *imageWalker {
	t.Helper()
	pt, _ := doc.pageTree()
	w := newImageWalker(doc.PDFContext)
	w.useLimit = limit
	if _, err := doc.imageIndex.get(func() (*imageTree, error) { return w.build(pt) }); err != nil {
		t.Fatal(err)
	}
	return w
}

func TestImageIndexDirectAnnotationAppearanceFailureNamesItsAnnotsIndex(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", stampAnnot("<< /N 42 0 R >>")+" 12 0 R")},
		rawObj{12, stampAnnot("<< /N 13 0 R >>")},
		rawObj{13, formXObj("/Im 14 0 R")},
		rawObj{14, grayImg("")},
		rawObj{42, "<< >>"},
	))
	damagedObject(t, doc, 42, errors.New("object stream damaged"), false)
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{14, 0}) {
		t.Fatalf("entries %v, want the next annotation's image and one error row", got)
	}
	if want := "/AP /N (42 0 R) of annotation /Annots[0] on page 1 could not be read: object stream damaged"; entries[1].Err != want {
		t.Errorf("error row %q, want %q", entries[1].Err, want)
	}
}

func TestImageIndexStateAppearanceWhoseResourcesFailNamesTheState(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N << /On 8 0 R >> >>")},
		rawObj{8, imgStream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources 44 0 R", "q Q")},
		rawObj{44, "<< >>"},
	))
	damagedObject(t, doc, 44, errors.New("object stream damaged"), false)
	entries := annotatedIndex(t, ins, "raw")
	if len(entries) != 1 {
		t.Fatalf("entries %+v, want one error row", entries)
	}
	if want := "/AP /N /On (8 0 R) of annotation 7 0 R on page 1 could not be read: /Resources: object stream damaged"; entries[0].Err != want {
		t.Errorf("error row %q, want %q", entries[0].Err, want)
	}
	if g := annotatedGroupFor(t, annotatedGroups(t, ins, "raw"), 1); !g.Incomplete {
		t.Errorf("page 1 group %+v, want incomplete", g)
	}
}

func TestImageIndexBudgetSpentBetweenAnnotationsStopsBeforeTheNext(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4)},
		rawObj{3, annotPage("", "20 0 R 21 0 R")},
		rawObj{4, imgPage("/ImH 43 0 R")},
		rawObj{20, stampAnnot("<< /N 30 0 R >>")},
		rawObj{21, stampAnnot("<< /N 31 0 R >>")},
		rawObj{30, formXObj("/Im 40 0 R")},
		rawObj{31, formXObj("/Im 41 0 R")},
		rawObj{40, grayImg("")}, rawObj{41, grayImg("")}, rawObj{43, grayImg("")},
	))
	// Element 20, its /N, the appearance's /XObject entry; element 21 is
	// refused before it is charged.
	w := buildWithBudget(t, doc, 3)
	if !w.stopped || w.examined != 3 {
		t.Errorf("stopped %v after %d, want stopped after 3", w.stopped, w.examined)
	}
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{40, 0}) {
		t.Fatalf("entries %v, want the first annotation's image, then the stop row", got)
	}
	if want := "image walk stopped after 3 resource entries at page 1; page 2 was not walked"; entries[1].Err != want {
		t.Errorf("stop row %q, want %q", entries[1].Err, want)
	}
	groups := annotatedGroups(t, ins, "raw")
	if len(groups) != 1 || !groups[0].Incomplete {
		t.Errorf("groups %+v, want page 1 alone and incomplete", groups)
	}
}

func TestImageIndexUseLimitInsideAStateReadsNoFurtherState(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "7 0 R")},
		rawObj{7, stampAnnot("<< /N << /A 8 0 R /B 41 0 R >> >>")},
		rawObj{8, formXObj("/Im1 9 0 R /Im2 10 0 R")},
		rawObj{9, grayImg("")},
		rawObj{10, grayImg("")},
		rawObj{41, "<< >>"},
	))
	damagedObject(t, doc, 41, errors.New("object stream damaged"), false)
	w := buildWithUseLimit(t, doc, 1)
	if !w.stopped || w.uses != 1 {
		t.Fatalf("stopped %v with %d uses, want the walk stopped at one use", w.stopped, w.uses)
	}
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{9, 0}) {
		t.Fatalf("entries %+v, want image 9 and the stop row alone: state B is not read once the walk stopped", entries)
	}
	if want := "image walk stopped at the limit of 1 image uses at page 1"; entries[1].Err != want {
		t.Errorf("stop row %q, want %q", entries[1].Err, want)
	}
	if g := annotatedGroupFor(t, annotatedGroups(t, ins, "raw"), 1); !g.Incomplete || len(g.Images) != 1 {
		t.Errorf("page 1 group %+v, want incomplete with image 9 alone", g)
	}
}

func TestImageIndexUseLimitReachedByAnAppearanceFailureStopsTheWalk(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3, 4)},
		rawObj{3, annotPage("/ImP 6 0 R", "7 0 R")},
		rawObj{4, imgPage("/ImQ 9 0 R")},
		rawObj{6, grayImg("")},
		rawObj{7, stampAnnot("<< /N 8 0 R >>")},
		rawObj{8, imgStream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources 44 0 R", "q Q")},
		rawObj{9, grayImg("")},
		rawObj{44, "<< >>"},
	))
	damagedObject(t, doc, 44, errors.New("object stream damaged"), false)
	w := buildWithUseLimit(t, doc, 1)
	if !w.stopped || w.uses != 1 {
		t.Fatalf("stopped %v with %d uses, want the walk stopped at one use", w.stopped, w.uses)
	}
	entries := annotatedIndex(t, ins, "raw")
	var rows []string
	for _, e := range entries {
		rows = append(rows, e.Err)
	}
	want := []string{
		"",
		"/AP /N (8 0 R) of annotation 7 0 R on page 1 could not be read: /Resources: object stream damaged",
		"image walk stopped at the limit of 1 image uses at page 1; page 2 was not walked",
	}
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{6, 0, 0}) || !reflect.DeepEqual(rows, want) {
		t.Fatalf("entries %v with errors %q, want image 6, the appearance row and the stop row %q", got, rows, want)
	}
	groups := annotatedGroups(t, ins, "raw")
	if len(groups) != 1 || !groups[0].Incomplete {
		t.Errorf("groups %+v, want page 1 alone and incomplete", groups)
	}
}

func TestImageIndexAnnotationFieldNameSkipsAParentThatIsNotADictionary(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, annotPage("", "21 0 R 22 0 R 23 0 R")},
		rawObj{18, "(not a field)"},
		rawObj{21, "<< /Type /Annot /Subtype /Widget /T (W1) /Parent 18 0 R /Rect [0 0 10 10] /AP << /N 30 0 R >> >>"},
		rawObj{22, "<< /Type /Annot /Subtype /Widget /T (W2) /Parent 99 0 R /Rect [0 0 10 10] /AP << /N 31 0 R >> >>"},
		rawObj{23, "<< /Type /Annot /Subtype /Widget /T (W3) /Parent 5 /Rect [0 0 10 10] /AP << /N 32 0 R >> >>"},
		rawObj{30, formXObj("/Im 40 0 R")},
		rawObj{31, formXObj("/Im 41 0 R")},
		rawObj{32, formXObj("/Im 42 0 R")},
		rawObj{40, grayImg("")},
		rawObj{41, grayImg("")},
		rawObj{42, grayImg("")},
	))
	entries := annotatedIndex(t, ins, "raw")
	if got := annotatedObjNums(entries); !reflect.DeepEqual(got, []int{40, 41, 42}) {
		t.Fatalf("entries %v, want images 40, 41, 42 and no error row", got)
	}
	for _, c := range []struct {
		img       int
		fieldName string
		why       string
	}{
		{40, "W1", "a /Parent that resolves to a string adds no part"},
		{41, "W2", "a dangling /Parent adds no part"},
		{42, "W3", "a direct number /Parent adds no part"},
	} {
		e := annotatedEntryFor(t, entries, c.img)
		if len(e.Annotations) != 1 || e.Annotations[0].FieldName != c.fieldName {
			t.Errorf("image %d: annotations %+v, want fieldName %q (%s)", c.img, e.Annotations, c.fieldName, c.why)
		}
	}
}
