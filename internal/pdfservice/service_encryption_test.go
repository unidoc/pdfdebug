package pdfservice

import (
	"errors"
	"strings"
	"testing"

	"unidoc-pdf-debugger/internal/pdfcore"
)

func TestGetEncryptionSummary_OpenedFixture(t *testing.T) {
	svc := NewPDFService(nil)
	info, err := svc.OpenFileWithPassword(r6Fixture(t), servicePassword)
	if err != nil {
		t.Fatalf("OpenFileWithPassword: %v", err)
	}
	defer func() { _ = svc.CloseDocument(info.TabID) }()
	s, err := svc.GetEncryptionSummary(info.TabID)
	if err != nil {
		t.Fatalf("GetEncryptionSummary: %v", err)
	}
	if s == nil || !s.Encrypted {
		t.Fatalf("summary = %+v, want an encrypted summary", s)
	}
	if s.R != 6 || s.StreamMethod != "AESV3" || s.AuthenticatedAs != "user" {
		t.Errorf("R %d stream method %q role %q, want 6, AESV3, user", s.R, s.StreamMethod, s.AuthenticatedAs)
	}
	if s.EmptyPassword == nil || *s.EmptyPassword {
		t.Errorf("EmptyPassword = %v, want false", s.EmptyPassword)
	}
}

func TestGetEncryptionSummary_UnknownTab(t *testing.T) {
	svc := NewPDFService(nil)
	if _, err := svc.GetEncryptionSummary("no-such-tab"); err == nil {
		t.Error("GetEncryptionSummary on an unknown tab returned no error")
	}
}

// panickingEncryptionInspector panics with a runtime.Error inside the
// encryption summary.
type panickingEncryptionInspector struct {
	pdfcore.Inspector
}

func (p *panickingEncryptionInspector) GetEncryptionSummary(string) (*pdfcore.EncryptionSummary, error) {
	var doc *pdfcore.DocumentState
	_ = doc.PDFContext
	return nil, nil
}

func TestGetEncryptionSummary_RecoversARuntimePanic(t *testing.T) {
	logs := captureLog(t)
	svc := NewPDFService(nil)
	svc.inspector = &panickingEncryptionInspector{}
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("GetEncryptionSummary propagated a panic: %v", r)
		}
	}()
	s, err := svc.GetEncryptionSummary("tab")
	if !errors.Is(err, pdfcore.ErrMalformedPDF) {
		t.Fatalf("error = %v, want ErrMalformedPDF: internal error", err)
	}
	if s != nil {
		t.Errorf("summary = %+v, want nil", s)
	}
	if !strings.Contains(logs.String(), "GetEncryptionSummary") {
		t.Errorf("panic log %q does not name the method", logs.String())
	}
}
