package main

import (
	"errors"
	"fmt"
	"sync"
	"testing"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// failingOpener is a pdfOpener whose OpenFile returns err and that records
// every Open Recent call.
type failingOpener struct {
	err      error
	mu       sync.Mutex
	recorded []string
}

func (f *failingOpener) OpenFile(string) (*pdfcore.DocumentInfo, error) { return nil, f.err }
func (f *failingOpener) GetTreeRoot(string) (*pdfcore.TreeNode, error) {
	return nil, errors.New("GetTreeRoot not expected")
}
func (f *failingOpener) GetChildren(string, string) ([]*pdfcore.TreeNode, error) {
	return nil, errors.New("GetChildren not expected")
}
func (f *failingOpener) CloseDocument(string) error { return nil }
func (f *failingOpener) RecordRecentFile(p string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.recorded = append(f.recorded, p)
}

// payloadEmitter records each event's name and map payload.
type payloadEmitter struct {
	mu       sync.Mutex
	names    []string
	payloads []map[string]any
}

func (p *payloadEmitter) Emit(name string, data ...any) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.names = append(p.names, name)
	var m map[string]any
	if len(data) > 0 {
		m, _ = data[0].(map[string]any)
	}
	p.payloads = append(p.payloads, m)
	return true
}

// errorPayload runs one Go-side open that fails with err and returns the
// document:error payload and what was recorded in Open Recent.
func errorPayload(t *testing.T, err error, extraWarning string) (map[string]any, []string) {
	t.Helper()
	opener := &failingOpener{err: err}
	emitter := &payloadEmitter{}
	var wg sync.WaitGroup
	wg.Add(1)
	openFileAndEmitWithWarning(opener, emitter, "/docs/locked.pdf", extraWarning, &wg)
	wg.Wait()
	emitter.mu.Lock()
	defer emitter.mu.Unlock()
	var found map[string]any
	for i, n := range emitter.names {
		if n == eventDocumentError {
			found = emitter.payloads[i]
		}
	}
	if found == nil {
		t.Fatalf("no %s event; events %v", eventDocumentError, emitter.names)
	}
	return found, opener.recorded
}

func TestGoSideOpen_PasswordRequiredAsksTheFrontend(t *testing.T) {
	payload, recorded := errorPayload(t, fmt.Errorf("%w: encryption setup", pdfcore.ErrEncryptedPDF), "")
	if payload["passwordRequired"] != true {
		t.Errorf("passwordRequired = %v, want true; payload %v", payload["passwordRequired"], payload)
	}
	if payload["filePath"] != "/docs/locked.pdf" {
		t.Errorf("filePath = %v, want /docs/locked.pdf", payload["filePath"])
	}
	if _, ok := payload["message"].(string); !ok {
		t.Errorf("message missing: %v", payload)
	}
	if len(recorded) != 0 {
		t.Errorf("Open Recent recorded %v, want nothing", recorded)
	}
	if _, ok := payload["warning"]; ok {
		t.Errorf("warning = %v, want none when no advisory rode on the open", payload["warning"])
	}
}

// A batch advisory that rode on a file needing a password goes to the
// frontend with it, which shows it once the file opens.
func TestGoSideOpen_PasswordRequiredKeepsTheBatchAdvisory(t *testing.T) {
	const advisory = "2 unsupported files could not be opened"
	payload, _ := errorPayload(t, pdfcore.ErrEncryptedPDF, advisory)
	if payload["passwordRequired"] != true || payload["warning"] != advisory {
		t.Errorf("payload = %v, want passwordRequired and warning %q", payload, advisory)
	}
}

// Other open errors carry the message and the batch advisory, and no
// password fields.
func TestGoSideOpen_OtherErrorsCarryTheMessageAndAdvisory(t *testing.T) {
	const advisory = "2 unsupported files could not be opened"
	for _, err := range []error{
		pdfcore.ErrWrongPassword,
		pdfcore.ErrUnsupportedEncryption,
		fmt.Errorf("%w: bad xref", pdfcore.ErrMalformedPDF),
	} {
		t.Run(err.Error(), func(t *testing.T) {
			payload, recorded := errorPayload(t, err, advisory)
			if len(payload) != 2 || payload["message"] != err.Error() || payload["warning"] != advisory {
				t.Errorf("payload = %v, want the message %q and the advisory, and no password fields", payload, err.Error())
			}
			if len(recorded) != 0 {
				t.Errorf("Open Recent recorded %v, want nothing", recorded)
			}
		})
	}
}

// Inside a multi-file batch a password-required error carries inBatch, so
// the frontend holds its prompt until the batch completes.
// Other errors and other events pass through unchanged.
func TestBatchEmitter_MarksOnlyPasswordRequiredErrors(t *testing.T) {
	inner := &payloadEmitter{}
	b := batchEmitter{inner}
	b.Emit(eventDocumentError, map[string]any{"message": "locked", "passwordRequired": true})
	b.Emit(eventDocumentError, map[string]any{"message": "bad xref"})
	b.Emit(eventDocumentOpened, map[string]any{"tabId": "t1"})

	if got := inner.payloads[0]["inBatch"]; got != true {
		t.Errorf("password-required error inBatch = %v, want true", got)
	}
	if _, ok := inner.payloads[1]["inBatch"]; ok {
		t.Errorf("other error carries inBatch: %v", inner.payloads[1])
	}
	if _, ok := inner.payloads[2]["inBatch"]; ok {
		t.Errorf("document:opened carries inBatch: %v", inner.payloads[2])
	}
}
