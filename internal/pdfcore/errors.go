package pdfcore

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
)

// Sentinel errors for PDF processing failures.
var (
	// ErrDocumentNotFound indicates a requested document or tab does not exist.
	ErrDocumentNotFound = errors.New("document not found")
	// ErrMalformedPDF indicates the PDF structure is invalid or corrupt.
	ErrMalformedPDF = errors.New("malformed PDF")
	// ErrEncryptedPDF indicates the PDF requires a password to open.
	ErrEncryptedPDF = errors.New("encrypted PDF: password required")
	// ErrWrongPassword indicates a supplied password, the empty one included,
	// is neither the owner nor the user password of an encrypted PDF.
	ErrWrongPassword = errors.New("encrypted PDF: wrong password")
	// ErrUnsupportedEncryption indicates the PDF is encrypted with a security
	// handler or encryption method pdfcpu does not support. The error text
	// carries pdfcpu's reason.
	ErrUnsupportedEncryption = errors.New("encrypted PDF: unsupported security handler")
	// ErrUnsupportedPDF indicates the PDF uses a version or feature not handled.
	ErrUnsupportedPDF = errors.New("unsupported PDF version or feature")
	// ErrReverseRefIndexUnavailable indicates the reverse-reference index could
	// not be built for the document (e.g. a panic during BFS). Distinct from
	// "empty list" because the latter is the orphan-hunt signal and must not
	// be confused with a build failure.
	ErrReverseRefIndexUnavailable = errors.New("reverse-ref index unavailable")
	// ErrNotAFont indicates the resolved dict does not carry /Type /Font.
	// Used by GetFontDetail so the frontend can silently fall back to the
	// generic DictView when iconHint='font' fires on a non-Font dict (the
	// /Resources /Font resource-map false positive).
	ErrNotAFont = errors.New("not a font")
	// ErrFileChanged indicates the file on disk no longer matches the one
	// parsed at Open (size, mtime or file identity differ, or it is gone).
	// The text carries the marker the frontend matches.
	ErrFileChanged = errors.New("file changed on disk since it was opened")
	// ErrFileBusy indicates another process holds the file without read
	// sharing or holds a byte-range lock over it (Windows sharing or lock
	// violation). The text carries the marker the frontend matches.
	ErrFileBusy = errors.New("file is busy: another process has it open")
)

// safeCall executes fn inside a panic-recovery wrapper. pdfcpu can panic on
// malformed input (string panics from internal validation and the os.Exit ->
// panic library-safety fix), so every call into the library goes through this.
//
// A runtime.Error (nil deref, slice OOB, bad type assertion) signals a genuine
// Go bug in our code path, not a malformed PDF. It is re-panicked so it
// surfaces loudly instead of being laundered into ErrMalformedPDF.
func safeCall(fn func() error) error {
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				if _, ok := r.(runtime.Error); ok {
					panic(r)
				}
				err = fmt.Errorf("pdf parsing panic: %v", r)
			}
		}()
		err = fn()
	}()
	return err
}

// wrapPDFError classifies a raw parse error into the appropriate sentinel
// category (unsupported encryption, malformed) so callers can match with
// errors.Is. Password mismatches are classified by the open, which knows
// whether a password was supplied.
func wrapPDFError(err error) error {
	if errors.Is(err, pdfcpu.ErrUnsupportedEncryptionFeature) {
		return fmt.Errorf("%w: %v", ErrUnsupportedEncryption, err)
	}
	return fmt.Errorf("%w: %v", ErrMalformedPDF, err)
}
