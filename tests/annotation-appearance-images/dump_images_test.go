package annotation_appearance_images_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const (
	signedFixture = "signed-incremental-ltv.pdf"
	imagesFixture = "annotation-appearances/appearance-images.pdf"
	boundsFixture = "annotation-appearances/appearance-bounds.pdf"
)

// ---------------------------------------------------------------------------
// The UniPDF-signed file: five signature widgets whose appearances draw an
// image, and no image in the page's resources.
// ---------------------------------------------------------------------------

func TestSignedWidgetImagesAreListedWithTheirWidgets(t *testing.T) {
	entries := dumpImagesJSON(t, testdataFile(t, signedFixture))
	if got := objNums(entries); !reflect.DeepEqual(got, []int{9, 17, 24, 31, 38}) {
		t.Fatalf("entries %v, want the five widget images 9, 17, 24, 31, 38 in that order", got)
	}
	widgets := []int{7, 15, 22, 29, 36}
	fields := []string{"Signature1", "Signature2", "Signature3", "Signature4", "Signature5"}
	for i, e := range entries {
		if e.Gen != 0 || e.FirstPage != 1 || e.PageCount != 1 || !reflect.DeepEqual(e.FirstPages, []int{1}) ||
			!reflect.DeepEqual(e.FirstPageNodeIDs, []string{nodeID(3)}) {
			t.Errorf("image %d: %+v, want generation 0, used on page 1 (3 0 R) only", e.ObjNum, e)
		}
		want := []annotationRef{owner(widgets[i], "Widget", fields[i], "N", "", 1, 3)}
		if e.AnnotationCount != 1 || !reflect.DeepEqual(e.Annotations, want) {
			t.Errorf("image %d: annotationCount %d annotations %+v, want %+v", e.ObjNum, e.AnnotationCount, e.Annotations, want)
		}
	}
}

func TestSignedWidgetSoftMaskIsNamedByItsImageAndNotListed(t *testing.T) {
	entries := dumpImagesJSON(t, testdataFile(t, signedFixture))
	if len(entries) != 5 {
		t.Fatalf("entries %v, want five", objNums(entries))
	}
	if e := entries[0]; e.SMask == nil || *e.SMask != "10 0 R" {
		t.Errorf("image 9 smask %v, want 10 0 R", e.SMask)
	}
	for _, e := range entries[1:] {
		if e.SMask != nil {
			t.Errorf("image %d smask %q, want null", e.ObjNum, *e.SMask)
		}
	}
	for _, e := range entries {
		if e.ObjNum == 10 {
			t.Errorf("the soft mask 10 0 R is listed as its own entry: %+v", e)
		}
	}
}

func TestSignedWidgetImagesPlainText(t *testing.T) {
	rows := parseTable(t, dumpImagesPlain(t, testdataFile(t, signedFixture)))
	if len(rows) != 5 {
		t.Fatalf("%d rows, want 5: %+v", len(rows), rows)
	}
	want := []struct{ ref, annots string }{
		{"9 0 R", "1: 7 0 R Widget Signature1 /N p1"},
		{"17 0 R", "1: 15 0 R Widget Signature2 /N p1"},
		{"24 0 R", "1: 22 0 R Widget Signature3 /N p1"},
		{"31 0 R", "1: 29 0 R Widget Signature4 /N p1"},
		{"38 0 R", "1: 36 0 R Widget Signature5 /N p1"},
	}
	for i, w := range want {
		r := rows[i]
		if r["REF"] != w.ref || r["ANNOTS"] != w.annots {
			t.Errorf("row %d REF %q ANNOTS %q, want %q and %q", i+1, r["REF"], r["ANNOTS"], w.ref, w.annots)
		}
		hasSMask := strings.Contains(r["FLAGS"], "SMask")
		if hasSMask != (i == 0) {
			t.Errorf("row %d FLAGS %q, want SMask on the first row only", i+1, r["FLAGS"])
		}
	}
}

// ---------------------------------------------------------------------------
// appearance-images.pdf: images A to E (objects 10 to 14) reached from page
// resources, a stamp listed on pages 1 and 3, a checkbox widget's states and
// down appearance, and a direct FreeText annotation.
// ---------------------------------------------------------------------------

func TestAppearanceImagesFixtureEntries(t *testing.T) {
	entries := dumpImagesJSON(t, testdataFile(t, imagesFixture))
	if got := objNums(entries); !reflect.DeepEqual(got, []int{10, 11, 12, 13, 14}) {
		t.Fatalf("entries %v, want A to E (10 to 14) by first page then object number, and no error row", got)
	}
	stamp := func(page, pageObj int) annotationRef { return owner(30, "Stamp", "", "N", "", page, pageObj) }
	widget := func(ap, state string) annotationRef { return owner(21, "Widget", "Group", ap, state, 2, 4) }
	cases := []struct {
		name       string
		objNum     int
		firstPages []int
		owners     []annotationRef
	}{
		{"A, in page 1's resources and the stamp", 10, []int{1, 3}, []annotationRef{stamp(1, 3), stamp(3, 5)}},
		{"B, two forms down the stamp", 11, []int{1, 3}, []annotationRef{stamp(1, 3), stamp(3, 5)}},
		{"C, the widget's /N /On and /D /On", 12, []int{2}, []annotationRef{widget("N", "On"), widget("D", "On")}},
		{"D, the widget's /N /Off", 13, []int{2}, []annotationRef{widget("N", "Off")}},
		{"E, the direct FreeText", 14, []int{3}, []annotationRef{owner(0, "FreeText", "", "N", "", 3, 5)}},
	}
	for _, c := range cases {
		e := entryFor(t, entries, c.objNum)
		if !reflect.DeepEqual(e.FirstPages, c.firstPages) || e.PageCount != len(c.firstPages) || e.FirstPage != c.firstPages[0] {
			t.Errorf("%s: firstPages %v pageCount %d, want %v", c.name, e.FirstPages, e.PageCount, c.firstPages)
		}
		if e.AnnotationCount != len(c.owners) || !reflect.DeepEqual(e.Annotations, c.owners) {
			t.Errorf("%s: annotationCount %d annotations %+v, want %+v", c.name, e.AnnotationCount, e.Annotations, c.owners)
		}
	}
}

func TestImageInPageResourcesAndAnAppearanceIsOneEntry(t *testing.T) {
	entries := dumpImagesJSON(t, testdataFile(t, imagesFixture))
	n := 0
	for _, e := range entries {
		if e.ObjNum == 10 {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("image A (10 0 R) listed %d times, want once for its page and appearance uses together", n)
	}
	if e := entryFor(t, entries, 10); e.PageCount != 2 || e.AnnotationCount != 2 {
		t.Errorf("image A: pageCount %d annotationCount %d, want 2 pages (1 and 3) and 2 stamp uses", e.PageCount, e.AnnotationCount)
	}
}

func TestAppearanceImagesPlainTextAnnotsCells(t *testing.T) {
	rows := parseTable(t, dumpImagesPlain(t, testdataFile(t, imagesFixture)))
	want := map[string]string{
		"10 0 R": "2: 30 0 R Stamp /N p1, 30 0 R Stamp /N p3",
		"11 0 R": "2: 30 0 R Stamp /N p1, 30 0 R Stamp /N p3",
		"12 0 R": "2: 21 0 R Widget Group /N/On p2, 21 0 R Widget Group /D/On p2",
		"13 0 R": "1: 21 0 R Widget Group /N/Off p2",
		"14 0 R": "1: direct FreeText /N p3",
	}
	if len(rows) != len(want) {
		t.Fatalf("%d rows, want %d: %+v", len(rows), len(want), rows)
	}
	for _, r := range rows {
		if w, ok := want[r["REF"]]; !ok || r["ANNOTS"] != w {
			t.Errorf("%s ANNOTS %q, want %q", r["REF"], r["ANNOTS"], w)
		}
	}
	if got := rows[0]["PAGES"]; got != "2: 1,3" {
		t.Errorf("10 0 R PAGES %q, want 2: 1,3 (page resources and annotation pages together)", got)
	}
}

// ---------------------------------------------------------------------------
// appearance-bounds.pdf: a form cycle back to an appearance stream, a chain of
// nested forms under an appearance past the nesting cap, and a later page.
// Images F, G1, H, G are objects 10 to 13.
// ---------------------------------------------------------------------------

func TestAppearanceBoundsFixtureEntries(t *testing.T) {
	entries := dumpImagesJSON(t, testdataFile(t, boundsFixture))
	if got := objNums(entries); !reflect.DeepEqual(got, []int{10, 11, 12, 0}) {
		t.Fatalf("entries %v, want F, G1, H, then one error row; G (13) past the cap is not an entry", got)
	}
	if e := entryFor(t, entries, 10); e.AnnotationCount != 1 || !reflect.DeepEqual(e.Annotations, []annotationRef{owner(20, "Stamp", "", "N", "", 1, 3)}) {
		t.Errorf("F: annotations %+v, want stamp 20 once: the cycle back to the appearance is walked once", e.Annotations)
	}
	if e := entryFor(t, entries, 11); e.AnnotationCount != 1 || !reflect.DeepEqual(e.Annotations, []annotationRef{owner(21, "Stamp", "", "N", "", 1, 3)}) {
		t.Errorf("G1: annotations %+v, want stamp 21", e.Annotations)
	}
	if e := entryFor(t, entries, 12); !reflect.DeepEqual(e.FirstPages, []int{2}) || e.AnnotationCount != 0 || len(e.Annotations) != 0 {
		t.Errorf("H: %+v, want page 2 and no annotation owner", e)
	}
	row := entries[3]
	want := "Form XObject nesting deeper than 32 at 62 0 R on page 1; deeper forms were not walked"
	if row.NodeID != "" || row.Err != want || row.AnnotationCount != 0 || len(row.Annotations) != 0 {
		t.Errorf("error row %+v, want error %q with annotationCount 0 and annotations []", row, want)
	}
}

func TestAppearanceBoundsPlainTextShowsDashForPageOnlyAndErrorRows(t *testing.T) {
	rows := parseTable(t, dumpImagesPlain(t, testdataFile(t, boundsFixture)))
	if len(rows) != 4 {
		t.Fatalf("%d rows, want 4: %+v", len(rows), rows)
	}
	if got := rows[2]["ANNOTS"]; rows[2]["REF"] != "12 0 R" || got != "-" {
		t.Errorf("H row REF %q ANNOTS %q, want 12 0 R and -", rows[2]["REF"], got)
	}
	if got := rows[3]["ANNOTS"]; rows[3]["REF"] != "-" || got != "-" {
		t.Errorf("error row REF %q ANNOTS %q, want - and -", rows[3]["REF"], got)
	}
}

func TestPageGroupsOfTheAppearanceFixtures(t *testing.T) {
	runGoTest(t, "^(TestImageIndexAnnotationFixturePageGroups|TestImageIndexAnnotationFixtureSignedWidgets)$", "./internal/pdfcore/")
}

// ---------------------------------------------------------------------------
// Exit codes and help.
// ---------------------------------------------------------------------------

func TestDumpImagesExitsZeroOnTheAppearanceFixtures(t *testing.T) {
	for _, name := range []string{signedFixture, imagesFixture, boundsFixture} {
		for _, args := range [][]string{{"dump", "images"}, {"dump", "images", "--json"}} {
			_, stderr, code := runCLI(t, append(args, testdataFile(t, name))...)
			if code != 0 {
				t.Errorf("%s %s exited %d, want 0 (findings never change the exit code)\nstderr: %s", strings.Join(args, " "), name, code, stderr)
			}
		}
	}
}

func TestDumpImagesHelpNamesAnnotationAppearances(t *testing.T) {
	want := "every image XObject referenced from page resources or annotation appearances (/AP), deduplicated"
	stdout, stderr, _ := runCLI(t, "--help")
	if !strings.Contains(stdout+stderr, want) {
		t.Errorf("pdfdebug --help does not contain %q:\n%s%s", want, stdout, stderr)
	}
}

func TestTopLevelFixturesCarryEmptyAnnotationFields(t *testing.T) {
	matches, err := filepath.Glob(testdataFile(t, "*.pdf"))
	if err != nil || len(matches) < 20 {
		t.Fatalf("found %d top-level testdata PDFs (%v), want the whole set", len(matches), err)
	}
	checked := 0
	for _, path := range matches {
		if filepath.Base(path) == signedFixture {
			continue
		}
		stdout, _, code := runCLI(t, "dump", "images", "--json", path)
		if code != 0 || !strings.HasPrefix(strings.TrimSpace(stdout), "[") {
			continue
		}
		for _, e := range dumpImagesJSON(t, path) {
			if e.AnnotationCount != 0 || len(e.Annotations) != 0 {
				t.Errorf("%s: entry %d annotationCount %d annotations %+v, want 0 and []", filepath.Base(path), e.ObjNum, e.AnnotationCount, e.Annotations)
			}
		}
		checked++
	}
	if checked < 20 {
		t.Errorf("checked %d files, want most of the top-level testdata", checked)
	}
}
