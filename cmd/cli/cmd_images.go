package main

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// runImagesDump parses flags and dispatches the document-level image-index
// dump. NOTE: this is the PLURAL command (every image XObject referenced from
// page resources or annotation appearances); the SINGULAR `dump image --ref`
// extracts one image.
func runImagesDump(args []string) int {
	filePath, f, ok := parseDocViewFlags("images", args)
	if !ok {
		return 1
	}
	return execImagesDump(filePath, f)
}

// execImagesDump opens the PDF and renders its image index.
func execImagesDump(filePath string, f docViewFlags) (exitCode int) {
	defer func() {
		if r := recover(); r != nil {
			writeJSONError(os.Stderr, fmt.Sprintf("internal error: %v", r))
			exitCode = 2
		}
	}()

	ins, _, code := openForCLI(filePath)
	if code != 0 {
		return code
	}
	defer func() { _ = ins.Close("cli") }()

	index, err := ins.GetImageIndex("cli")
	if err != nil {
		writeJSONError(os.Stderr, err.Error())
		return 2
	}
	return writeImagesDump(os.Stdout, os.Stderr, index, f)
}

// writeImagesDump writes the image index to stdout: the JSON entry array with
// --json, a table otherwise. Error rows and per-image errors are findings, so
// the exit code stays 0. A failed write exits 2 with the error object alone
// on stderr.
func writeImagesDump(stdout, stderr io.Writer, index []*pdfcore.ImageIndexEntry, f docViewFlags) int {
	var err error
	if f.json {
		err = emit(stdout, index, f.pretty)
	} else {
		err = printImagesPlain(stdout, index)
	}
	if err != nil {
		writeJSONError(stderr, fmt.Sprintf("failed to write output: %v", err))
		return 2
	}
	return 0
}

// printImagesPlain renders the image index as an aligned table, one row per
// entry. ANNOTS, the last column so a long owner list pads no other cell,
// lists the annotation uses the entry carries. NON-CONTRACTUAL;
// use --json to parse.
func printImagesPlain(out io.Writer, index []*pdfcore.ImageIndexEntry) error {
	t := newTable("REF", "SIZE", "BPC", "COLORSPACE", "FILTERS", "FLAGS", "EST", "PAGES", "ERROR", "ANNOTS")
	for _, e := range index {
		if e.NodeID == "" {
			t.AddRow("-", "-", "-", "-", "-", "-", "-", "-", dashIfEmpty(asciiSafe(e.Err)), "-")
			continue
		}
		pages := make([]string, len(e.FirstPages))
		for i, p := range e.FirstPages {
			pages[i] = strconv.Itoa(p)
		}
		pagesCell := fmt.Sprintf("%d: %s", e.PageCount, strings.Join(pages, ","))
		if e.PageCount > len(e.FirstPages) {
			pagesCell += ", ..."
		}
		errCell := e.Err
		if e.Warning != "" {
			if errCell != "" {
				errCell += "; "
			}
			errCell += "warning: " + e.Warning
		}
		t.AddRow(
			fmt.Sprintf("%d %d R", e.ObjNum, e.Gen),
			fmt.Sprintf("%dx%d", e.Width, e.Height),
			strconv.Itoa(e.BitsPerComponent),
			dashIfEmpty(asciiSafe(e.ColorSpace)),
			dashIfEmpty(asciiSafe(strings.Join(e.Filters, ","))),
			dashIfEmpty(strings.Join(imageFlags(e), ",")),
			strconv.FormatInt(e.EstimatedBytes, 10),
			pagesCell,
			dashIfEmpty(asciiSafe(errCell)),
			annotsCell(e),
		)
	}
	return t.Render(out)
}

// annotsCell renders the plain ANNOTS cell: "-" when the image has no
// annotation use, else the count and the listed owners, with ", ..." when the
// count is larger.
func annotsCell(e *pdfcore.ImageIndexEntry) string {
	if e.AnnotationCount == 0 {
		return "-"
	}
	owners := make([]string, len(e.Annotations))
	for i, a := range e.Annotations {
		owners[i] = annotationOwnerText(a)
	}
	cell := fmt.Sprintf("%d: %s", e.AnnotationCount, strings.Join(owners, ", "))
	if e.AnnotationCount > len(e.Annotations) {
		cell += ", ..."
	}
	return cell
}

// annotationOwnerText renders one annotation use as "<ref> <Subtype>
// [<fieldName>] /<appearance>[/<state>] p<page>", with "direct" for the ref
// of a direct dictionary, e.g. "7 0 R Widget Signature1 /N p1".
func annotationOwnerText(a pdfcore.ImageAnnotationRef) string {
	parts := []string{"direct"}
	if a.ObjNum != 0 {
		parts[0] = fmt.Sprintf("%d %d R", a.ObjNum, a.Gen)
	}
	if a.Subtype != "" {
		parts = append(parts, asciiSafe(a.Subtype))
	}
	if a.FieldName != "" {
		parts = append(parts, asciiSafe(a.FieldName))
	}
	ap := "/" + a.Appearance
	if a.State != "" {
		ap += "/" + asciiSafe(a.State)
	}
	return strings.Join(append(parts, ap, "p"+strconv.Itoa(a.PageNum)), " ")
}

// imageFlags returns the badge words for the plain FLAGS column, in display
// order. A warning is not a flag here: its full text is in the ERROR column.
func imageFlags(e *pdfcore.ImageIndexEntry) []string {
	var flags []string
	if e.ImageMask {
		flags = append(flags, "mask")
	}
	if e.SMask != nil {
		flags = append(flags, "SMask")
	}
	if e.DecodeNonDefault {
		flags = append(flags, "Decode")
	}
	if e.AdobeMarker == pdfcore.AdobeMarkerPresent {
		if e.AdobeTransform != nil {
			flags = append(flags, fmt.Sprintf("APP14 t=%d", *e.AdobeTransform))
		} else {
			flags = append(flags, "APP14")
		}
	}
	return flags
}
