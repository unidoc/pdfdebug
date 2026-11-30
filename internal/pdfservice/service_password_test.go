package pdfservice

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"unidoc-pdf-debugger/internal/pdfcore"
)

const servicePassword = "userpw"

func r6Fixture(t *testing.T) string {
	t.Helper()
	p := filepath.Join("..", "..", "testdata", "encryption", "aes-256-r6-user-owner.pdf")
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture testdata/encryption/aes-256-r6-user-owner.pdf is required: %v", err)
	}
	return p
}

// captureLog sends the standard logger to a buffer for the length of the
// test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prevOut, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(&buf)
	t.Cleanup(func() {
		log.SetOutput(prevOut)
		log.SetFlags(prevFlags)
	})
	return &buf
}

func TestOpenFileWithPassword_OpensAsUser(t *testing.T) {
	path := r6Fixture(t)
	logs := captureLog(t)
	svc := NewPDFService(nil)
	info, err := svc.OpenFileWithPassword(path, servicePassword)
	if err != nil {
		t.Fatalf("OpenFileWithPassword: %v", err)
	}
	defer func() { _ = svc.CloseDocument(info.TabID) }()
	if info.AuthenticatedAs != "user" {
		t.Errorf("AuthenticatedAs = %q, want user", info.AuthenticatedAs)
	}
	if info.TabID == "" {
		t.Error("no tab ID assigned")
	}
	if logs.Len() != 0 {
		t.Errorf("the open logged %q, want nothing", logs.String())
	}
}

func TestOpenFileWithPassword_WrongPassword(t *testing.T) {
	path := r6Fixture(t)
	logs := captureLog(t)
	svc := NewPDFService(nil)
	_, err := svc.OpenFileWithPassword(path, "nope")
	if !errors.Is(err, pdfcore.ErrWrongPassword) {
		t.Fatalf("error = %v, want ErrWrongPassword", err)
	}
	if strings.Contains(err.Error(), "nope") {
		t.Errorf("error %q carries the password", err.Error())
	}
	if logs.Len() != 0 {
		t.Errorf("the failed open logged %q, want nothing", logs.String())
	}
}

func TestOpenFileWithPassword_EachOpenGetsANewTab(t *testing.T) {
	path := r6Fixture(t)
	svc := NewPDFService(nil)
	a, err := svc.OpenFileWithPassword(path, servicePassword)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.CloseDocument(a.TabID) }()
	b, err := svc.OpenFileWithPassword(path, servicePassword)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = svc.CloseDocument(b.TabID) }()
	if a.TabID == b.TabID {
		t.Errorf("two opens share tab ID %q", a.TabID)
	}
}

// panickingPasswordInspector panics with a runtime.Error inside the
// password open.
type panickingPasswordInspector struct {
	pdfcore.Inspector
}

func (p *panickingPasswordInspector) OpenWithPassword(_, _, _ string) (*pdfcore.DocumentInfo, error) {
	var doc *pdfcore.DocumentState
	_ = doc.PDFContext
	return nil, nil
}

func TestOpenFileWithPassword_RecoversARuntimePanicWithoutLoggingThePassword(t *testing.T) {
	const secret = "Zq7-leak-check-9x"
	logs := captureLog(t)
	svc := NewPDFService(nil)
	svc.inspector = &panickingPasswordInspector{}
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("OpenFileWithPassword propagated a panic: %v", r)
		}
	}()
	info, err := svc.OpenFileWithPassword("/any/path.pdf", secret)
	if !errors.Is(err, pdfcore.ErrMalformedPDF) {
		t.Fatalf("error = %v, want ErrMalformedPDF: internal error", err)
	}
	if info != nil {
		t.Errorf("info = %+v, want nil", info)
	}
	out := logs.String()
	if !strings.Contains(out, "OpenFileWithPassword") {
		t.Errorf("panic log %q does not name the method", out)
	}
	if strings.Contains(out, secret) {
		t.Errorf("panic log carries the password: %q", out)
	}
}
