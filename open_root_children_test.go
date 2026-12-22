package main

import (
	"errors"
	"sync"
	"testing"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// childrenOpener is a pdfOpener whose OpenFile, GetTreeRoot and GetChildren
// fail with openErr, rootErr and childrenErr when set, and that records
// closes and Open Recent calls.
type childrenOpener struct {
	info        pdfcore.DocumentInfo
	openErr     error
	rootErr     error
	childrenErr error
	mu          sync.Mutex
	closed      []string
	recorded    []string
}

func (o *childrenOpener) OpenFile(path string) (*pdfcore.DocumentInfo, error) {
	if o.openErr != nil {
		return nil, o.openErr
	}
	info := o.info
	info.FilePath = path
	return &info, nil
}

func (o *childrenOpener) GetTreeRoot(string) (*pdfcore.TreeNode, error) {
	if o.rootErr != nil {
		return nil, o.rootErr
	}
	return &pdfcore.TreeNode{ID: "root"}, nil
}

func (o *childrenOpener) GetChildren(string, string) ([]*pdfcore.TreeNode, error) {
	if o.childrenErr != nil {
		return nil, o.childrenErr
	}
	return []*pdfcore.TreeNode{}, nil
}

func (o *childrenOpener) CloseDocument(tabID string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.closed = append(o.closed, tabID)
	return nil
}

func (o *childrenOpener) RecordRecentFile(p string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.recorded = append(o.recorded, p)
}

func runGoSideOpen(opener *childrenOpener, extraWarning string) *payloadEmitter {
	emitter := &payloadEmitter{}
	var wg sync.WaitGroup
	wg.Add(1)
	openFileAndEmitWithWarning(opener, emitter, "/docs/a.pdf", extraWarning, &wg)
	wg.Wait()
	return emitter
}

func payloadOf(e *payloadEmitter, name string) (map[string]any, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, n := range e.names {
		if n == name {
			return e.payloads[i], true
		}
	}
	return nil, false
}

func TestGoSideOpen_RootChildrenFailureFailsTheOpen(t *testing.T) {
	opener := &childrenOpener{
		info:        pdfcore.DocumentInfo{TabID: "tab-a", FileName: "a.pdf"},
		childrenErr: errors.New("root children unreadable"),
	}
	emitter := runGoSideOpen(opener, "")

	if _, ok := payloadOf(emitter, eventDocumentOpened); ok {
		t.Errorf("%s was emitted for an open whose root children failed; events %v", eventDocumentOpened, emitter.names)
	}
	payload, ok := payloadOf(emitter, eventDocumentError)
	if !ok {
		t.Fatalf("no %s event; events %v", eventDocumentError, emitter.names)
	}
	if payload["message"] != "root children unreadable" {
		t.Errorf("error message = %v, want the GetChildren error", payload["message"])
	}
	if len(opener.closed) != 1 || opener.closed[0] != "tab-a" {
		t.Errorf("closed %v, want the opened tab closed once", opener.closed)
	}
	if len(opener.recorded) != 0 {
		t.Errorf("Open Recent recorded %v, want nothing", opener.recorded)
	}
}

func TestGoSideOpen_StructuralWarningIsNotSentAsTheOpenWarning(t *testing.T) {
	const structural = "This PDF has structural errors. Some objects may display incorrectly."
	const advisory = "2 unsupported files could not be opened"

	t.Run("without an advisory", func(t *testing.T) {
		opener := &childrenOpener{info: pdfcore.DocumentInfo{TabID: "tab-s", FileName: "a.pdf", Error: structural}}
		payload, ok := payloadOf(runGoSideOpen(opener, ""), eventDocumentOpened)
		if !ok {
			t.Fatalf("no %s event", eventDocumentOpened)
		}
		if w, has := payload["warning"]; has {
			t.Errorf("warning = %v, want none: the structural warning is reported by the document problems call", w)
		}
	})

	t.Run("with an advisory", func(t *testing.T) {
		opener := &childrenOpener{info: pdfcore.DocumentInfo{TabID: "tab-t", FileName: "a.pdf", Error: structural}}
		payload, ok := payloadOf(runGoSideOpen(opener, advisory), eventDocumentOpened)
		if !ok {
			t.Fatalf("no %s event", eventDocumentOpened)
		}
		if payload["warning"] != advisory {
			t.Errorf("warning = %v, want only the advisory %q", payload["warning"], advisory)
		}
	})
}

func TestGoSideOpen_FailedOpenKeepsTheAdvisory(t *testing.T) {
	const advisory = "1 unsupported file could not be opened"
	info := pdfcore.DocumentInfo{TabID: "tab-w", FileName: "a.pdf"}
	cases := []struct {
		name   string
		opener *childrenOpener
	}{
		{"open fails", &childrenOpener{info: info, openErr: errors.New("malformed PDF")}},
		{"tree root fails", &childrenOpener{info: info, rootErr: errors.New("no catalog")}},
		{"root children fail", &childrenOpener{info: info, childrenErr: errors.New("root children unreadable")}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			payload, ok := payloadOf(runGoSideOpen(c.opener, advisory), eventDocumentError)
			if !ok {
				t.Fatalf("no %s event", eventDocumentError)
			}
			if payload["warning"] != advisory {
				t.Errorf("warning = %v, want the advisory %q", payload["warning"], advisory)
			}
		})
		t.Run(c.name+" without an advisory", func(t *testing.T) {
			payload, ok := payloadOf(runGoSideOpen(c.opener, ""), eventDocumentError)
			if !ok {
				t.Fatalf("no %s event", eventDocumentError)
			}
			if w, has := payload["warning"]; has {
				t.Errorf("warning = %v, want none", w)
			}
		})
	}
}
