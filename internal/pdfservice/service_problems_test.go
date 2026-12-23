package pdfservice

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"unidoc-pdf-debugger/internal/pdfcore"
)

func TestGetDocumentProblems_CleanFixtureIsEmpty(t *testing.T) {
	svc := NewPDFService(nil)
	info, err := svc.OpenFile(filepath.Join(testdataDir(t), "minimal.pdf"))
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	defer func() { _ = svc.CloseDocument(info.TabID) }()
	got, err := svc.GetDocumentProblems(info.TabID)
	if err != nil {
		t.Fatalf("GetDocumentProblems: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("problems = %#v, want an empty non-nil slice", got)
	}
}

func TestGetDocumentProblems_UnknownTab(t *testing.T) {
	svc := NewPDFService(nil)
	if _, err := svc.GetDocumentProblems("no-such-tab"); !errors.Is(err, pdfcore.ErrDocumentNotFound) {
		t.Errorf("error = %v, want ErrDocumentNotFound", err)
	}
}

// panickingProblemsInspector panics with a runtime.Error inside the document
// problems summary.
type panickingProblemsInspector struct {
	pdfcore.Inspector
}

func (p *panickingProblemsInspector) DocumentProblems(string) ([]pdfcore.DocumentProblem, error) {
	var doc *pdfcore.DocumentState
	_ = doc.PDFContext
	return nil, nil
}

func TestGetDocumentProblems_RecoversARuntimePanic(t *testing.T) {
	logs := captureLog(t)
	svc := NewPDFService(nil)
	svc.inspector = &panickingProblemsInspector{}
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("GetDocumentProblems propagated a panic: %v", r)
		}
	}()
	got, err := svc.GetDocumentProblems("tab")
	if !errors.Is(err, pdfcore.ErrMalformedPDF) {
		t.Fatalf("error = %v, want ErrMalformedPDF: internal error", err)
	}
	if got != nil {
		t.Errorf("problems = %+v, want nil", got)
	}
	if !strings.Contains(logs.String(), "GetDocumentProblems") {
		t.Errorf("panic log %q does not name the method", logs.String())
	}
}
