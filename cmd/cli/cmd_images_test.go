package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// imagesIndexForDump has an image carrying every badge with a crafted name in
// its colour space, an image whose facts read failed, and an error row.
func imagesIndexForDump() []*pdfcore.ImageIndexEntry {
	smask := "7 0 R"
	transform := 2
	return []*pdfcore.ImageIndexEntry{
		{ObjNum: 5, NodeID: "obj:0:5", Width: 8, Height: 1, BitsPerComponent: 1, ColorSpace: "Dev\tGray",
			Filters: []string{"FlateDecode", "DCTDecode"}, ImageMask: true, SMask: &smask, DecodeNonDefault: true,
			AdobeMarker: pdfcore.AdobeMarkerPresent, AdobeTransform: &transform, EstimatedBytes: 1,
			FirstPage: 1, PageCount: 17, FirstPages: []int{1, 2, 3}, Warning: "Width metadata: bad"},
		{ObjNum: 6, Gen: 1, NodeID: "obj:1:6", Width: 2, Height: 2, BitsPerComponent: 8, Filters: []string{},
			FirstPage: 2, PageCount: 1, FirstPages: []int{2}, Warning: "Width metadata: bad", Err: "image dictionary could not be read: boom"},
		{Filters: []string{}, FirstPages: []int{}, Err: "image walk stopped"},
	}
}

func TestImagesDumpPlainRows(t *testing.T) {
	var out bytes.Buffer
	if err := printImagesPlain(&out, imagesIndexForDump()); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 4 {
		t.Fatalf("got %d lines, want header plus 3 rows:\n%s", len(lines), out.String())
	}
	for _, want := range []string{"5 0 R", "8x1", `"Dev\tGray"`, "FlateDecode,DCTDecode", "mask,SMask,Decode,APP14 t=2 ", "17: 1,2,3, ...", "warning: Width metadata: bad"} {
		if !strings.Contains(lines[1], want) {
			t.Errorf("row 1 missing %q: %q", want, lines[1])
		}
	}
	if strings.Contains(lines[1], "warn ") || strings.Contains(lines[1], ",warn") {
		t.Errorf("a warning is not a FLAGS word in plain output: %q", lines[1])
	}
	for _, want := range []string{"6 1 R", "1: 2", "image dictionary could not be read: boom; warning: Width metadata: bad"} {
		if !strings.Contains(lines[2], want) {
			t.Errorf("row 2 missing %q: %q", want, lines[2])
		}
	}
	if !strings.HasPrefix(lines[3], "-") || !strings.HasSuffix(lines[3], "image walk stopped") {
		t.Errorf("error row %q, want - for the reference and the error last", lines[3])
	}
}

func TestImagesDumpJSONIsTheEntryArray(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := writeImagesDump(&stdout, &stderr, imagesIndexForDump(), docViewFlags{json: true}); code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	var entries []pdfcore.ImageIndexEntry
	if err := json.Unmarshal(stdout.Bytes(), &entries); err != nil || len(entries) != 3 {
		t.Errorf("stdout %q is not the 3-entry array (%v)", stdout.String(), err)
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr %q, want nothing", stderr.String())
	}
}

func TestImagesDumpEmptyIndexIsAnEmptyArray(t *testing.T) {
	var stdout, stderr bytes.Buffer
	writeImagesDump(&stdout, &stderr, []*pdfcore.ImageIndexEntry{}, docViewFlags{json: true})
	if got := strings.TrimSpace(stdout.String()); got != "[]" {
		t.Errorf("stdout = %q, want []", got)
	}
}

func TestImagesDumpWriteFailureExitsTwoWithOneErrorObject(t *testing.T) {
	for _, jsonMode := range []bool{true, false} {
		var stderr bytes.Buffer
		if code := writeImagesDump(failingWriter{}, &stderr, imagesIndexForDump(), docViewFlags{json: jsonMode}); code != 2 {
			t.Errorf("json=%v: exit %d, want 2", jsonMode, code)
		}
		lines := strings.Split(strings.TrimSpace(stderr.String()), "\n")
		var obj map[string]string
		if len(lines) != 1 || json.Unmarshal([]byte(lines[0]), &obj) != nil || !strings.HasPrefix(obj["error"], "failed to write output") {
			t.Errorf("json=%v: stderr = %q, want one error object", jsonMode, stderr.String())
		}
	}
}

func TestImageFlagsAPP14WithoutATransformAndNoFlags(t *testing.T) {
	marker := &pdfcore.ImageIndexEntry{AdobeMarker: pdfcore.AdobeMarkerPresent}
	if got := strings.Join(imageFlags(marker), ","); got != "APP14" {
		t.Errorf("flags %q, want APP14 alone when the marker carries no transform", got)
	}
	plain := &pdfcore.ImageIndexEntry{AdobeMarker: pdfcore.AdobeMarkerAbsent}
	if got := imageFlags(plain); len(got) != 0 {
		t.Errorf("flags %v, want none for a plain image", got)
	}
}

func TestImagesDumpPlainImageWithNoFlagsFiltersOrColourSpaceShowsDashes(t *testing.T) {
	var out bytes.Buffer
	index := []*pdfcore.ImageIndexEntry{{ObjNum: 9, NodeID: "obj:0:9", Width: 1, Height: 1, BitsPerComponent: 8,
		Filters: []string{}, FirstPage: 1, PageCount: 1, FirstPages: []int{1}}}
	if err := printImagesPlain(&out, index); err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines, want header plus 1 row:\n%s", len(lines), out.String())
	}
	fields := strings.Fields(lines[1])
	want := []string{"9", "0", "R", "1x1", "8", "-", "-", "-", "0", "1:", "1", "-", "-"}
	if strings.Join(fields, " ") != strings.Join(want, " ") {
		t.Errorf("row fields %q, want %q", fields, want)
	}
}

// imagesIndexWithAnnotations decodes the entries the annotation column tests
// print: one widget owner, two owners listed of three (an indirect widget in a
// state and a direct stamp), a page-only image, an owner whose field name has a
// non-ASCII byte, and an error row. Decoded from JSON so the keys arrive as
// the dump writes them.
func imagesIndexWithAnnotations(t *testing.T) []*pdfcore.ImageIndexEntry {
	t.Helper()
	ref := func(obj int, subtype, field, ap, state string, page int) string {
		nodeID := ""
		if obj != 0 {
			nodeID = "obj:0:" + strconv.Itoa(obj)
		}
		b, _ := json.Marshal(map[string]any{"objNum": obj, "gen": 0, "nodeId": nodeID, "subtype": subtype, "fieldName": field,
			"appearance": ap, "state": state, "pageNum": page, "pageNodeId": "obj:0:" + strconv.Itoa(100+page)})
		return string(b)
	}
	img := func(obj, count int, owners ...string) string {
		return `{"objNum":` + strconv.Itoa(obj) + `,"gen":0,"nodeId":"obj:0:` + strconv.Itoa(obj) + `","width":2,"height":2,"bitsPerComponent":8,` +
			`"colorSpace":"DeviceGray","filters":[],"firstPage":1,"pageCount":1,"firstPages":[1],"firstPageNodeIds":["obj:0:101"],` +
			`"annotationCount":` + strconv.Itoa(count) + `,"annotations":[` + strings.Join(owners, ",") + `]}`
	}
	doc := "[" + strings.Join([]string{
		img(9, 1, ref(7, "Widget", "Signature1", "N", "", 1)),
		img(10, 3, ref(12, "Widget", "Group.Check", "N", "Off", 2), ref(0, "Stamp", "", "N", "", 3)),
		img(11, 0),
		img(13, 1, ref(5, "Widget", "Caf\u00e9", "N", "", 1)),
		`{"filters":[],"firstPages":[],"firstPageNodeIds":[],"annotationCount":0,"annotations":[],"error":"image walk stopped"}`,
	}, ",") + "]"
	var index []*pdfcore.ImageIndexEntry
	if err := json.Unmarshal([]byte(doc), &index); err != nil {
		t.Fatal(err)
	}
	return index
}

// annotsCells returns the ANNOTS cell of each data row, cut at the header's
// column starts.
func annotsCells(t *testing.T, out string) []string {
	t.Helper()
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	start, end := strings.Index(lines[0], "ANNOTS"), strings.Index(lines[0], "ERROR")
	if start < 0 || end < start || start < strings.Index(lines[0], "PAGES") {
		t.Fatalf("header %q, want an ANNOTS column between PAGES and ERROR", lines[0])
	}
	var cells []string
	for _, l := range lines[1:] {
		if len(l) < end {
			t.Fatalf("row %q is shorter than the header's ERROR column", l)
		}
		cells = append(cells, strings.TrimSpace(l[start:end]))
	}
	return cells
}

func TestImagesDumpPlainAnnotsColumn(t *testing.T) {
	var out bytes.Buffer
	if err := printImagesPlain(&out, imagesIndexWithAnnotations(t)); err != nil {
		t.Fatal(err)
	}
	got := annotsCells(t, out.String())
	want := []string{
		"1: 7 0 R Widget Signature1 /N p1",
		"3: 12 0 R Widget Group.Check /N/Off p2, direct Stamp /N p3, ...",
		"-",
		`1: 5 0 R Widget "Caf\u00e9" /N p1`,
		"-",
	}
	if len(got) != len(want) {
		t.Fatalf("ANNOTS cells %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d ANNOTS %q, want %q", i+1, got[i], want[i])
		}
	}
}

func TestImagesDumpPlainLongCellsPadNoOtherRow(t *testing.T) {
	long := strings.Repeat("x", 1024)
	owner := func(n int) pdfcore.ImageAnnotationRef {
		return pdfcore.ImageAnnotationRef{ObjNum: n, NodeID: fmt.Sprintf("obj:0:%d", n), Subtype: "Widget", FieldName: long, Appearance: "N", PageNum: 1}
	}
	image := func(n int, owners ...pdfcore.ImageAnnotationRef) *pdfcore.ImageIndexEntry {
		return &pdfcore.ImageIndexEntry{ObjNum: n, NodeID: fmt.Sprintf("obj:0:%d", n), Width: 1, Height: 1, BitsPerComponent: 8,
			Filters: []string{}, FirstPage: 1, PageCount: 1, FirstPages: []int{1}, AnnotationCount: len(owners), Annotations: owners}
	}
	index := []*pdfcore.ImageIndexEntry{
		image(9, owner(7)),
		image(10, owner(11), owner(12)),
		image(13),
		{Err: "form could not be read: pages " + strings.Repeat("1, ", 2000) + "1", Annotations: []pdfcore.ImageAnnotationRef{}},
	}
	var out bytes.Buffer
	if err := printImagesPlain(&out, index); err != nil {
		t.Fatal(err)
	}
	cells := annotsCells(t, out.String())
	want := []string{
		"1: 7 0 R Widget " + long[:117-len("1: 7 0 R Widget ")] + "...",
		"2: 11 0 R Widget " + long[:117-len("2: 11 0 R Widget ")] + "...",
		"-",
		"-",
	}
	for i := range want {
		if i >= len(cells) || cells[i] != want[i] {
			t.Errorf("row %d ANNOTS %q, want %q", i+1, cells, want[i])
			break
		}
	}
	lines := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	for i, l := range lines[:len(lines)-1] {
		if len(l) > 250 {
			t.Errorf("line %d is %d bytes, padded by a long cell: %q", i+1, len(l), l)
		}
	}
	if !strings.HasSuffix(lines[len(lines)-1], "1, 1") {
		t.Errorf("error row %q, want the long error last and whole", lines[len(lines)-1])
	}
}

func TestImagesAnnotsCellFirstOwnerAtEveryLengthNearTheCapFits(t *testing.T) {
	for _, count := range []int{1, 2, 20, 4000000} {
		for n := 60; n <= 140; n++ {
			owners := []pdfcore.ImageAnnotationRef{{ObjNum: 7, Subtype: "Widget", FieldName: strings.Repeat("x", n), Appearance: "N", PageNum: 1}}
			if count > 1 {
				owners = append(owners, pdfcore.ImageAnnotationRef{ObjNum: 8, Subtype: "Widget", Appearance: "N", PageNum: 1})
			}
			got := annotsCell(&pdfcore.ImageIndexEntry{AnnotationCount: count, Annotations: owners})
			if len(got) > maxAnnotsCellBytes {
				t.Errorf("count %d, field name %d bytes: cell is %d bytes, want at most %d", count, n, len(got), maxAnnotsCellBytes)
			}
			shown := count == len(owners) && strings.HasSuffix(got, "8 0 R Widget /N p1")
			if count > 1 && !shown && !strings.HasSuffix(got, "...") {
				t.Errorf("count %d, field name %d bytes: cell %q does not show that more owners follow", count, n, got)
			}
		}
	}
}

func TestImagesAnnotsCellKeepsWholeOwnersThatFit(t *testing.T) {
	owners := make([]pdfcore.ImageAnnotationRef, 16)
	for i := range owners {
		owners[i] = pdfcore.ImageAnnotationRef{ObjNum: 100 + i, Subtype: "Widget", FieldName: "Sig", Appearance: "N", PageNum: 1}
	}
	got := annotsCell(&pdfcore.ImageIndexEntry{AnnotationCount: 20, Annotations: owners})
	if len(got) > maxAnnotsCellBytes || !strings.HasSuffix(got, "p1, ...") || !strings.HasPrefix(got, "20: 100 0 R Widget Sig /N p1, 101 0 R") {
		t.Errorf("cell %q (%d bytes), want whole owners then , ... within %d bytes", got, len(got), maxAnnotsCellBytes)
	}
}

func TestImagesDumpPlainAnnotsHeaderOnAnEmptyIndex(t *testing.T) {
	var out bytes.Buffer
	if err := printImagesPlain(&out, []*pdfcore.ImageIndexEntry{}); err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(out.String()); strings.Join(got, " ") != "REF SIZE BPC COLORSPACE FILTERS FLAGS EST PAGES ANNOTS ERROR" {
		t.Errorf("header %q, want ANNOTS between PAGES and ERROR", out.String())
	}
}

func TestImagesHelpLineNamesAnnotationAppearances(t *testing.T) {
	want := "Dump the image index (plural: every image XObject referenced from page resources or annotation appearances (/AP), deduplicated; inline BI/ID/EI images are not listed)"
	for _, c := range commandSpecs {
		if c.name == "dump images" {
			if c.summary != want {
				t.Errorf("dump images help line %q, want %q", c.summary, want)
			}
			return
		}
	}
	t.Fatal("no dump images entry in commandSpecs")
}
