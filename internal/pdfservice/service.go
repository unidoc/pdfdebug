package pdfservice

import (
	"context"
	"fmt"
	"log"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"unicode"

	"github.com/google/uuid"
	"github.com/wailsapp/wails/v3/pkg/application"

	"unidoc-pdf-debugger/internal/filewatch"
	"unidoc-pdf-debugger/internal/pdfcore"
	"unidoc-pdf-debugger/internal/pendingopen"
)

// inspectorAPI is the method set PDFService uses from the inspector backend.
// Declaring it as an unexported interface (rather than holding a concrete
// pointer) is the test seam: tests inject a stub that panics with a synthetic
// runtime.Error to drive the recoverRuntimePanic path without needing a real
// malformed PDF.
//
// All methods that PDFService binds to Wails are listed here. The plaintext
// methods are included even though they are NOT wrapped by
// recoverRuntimePanic (they do not touch the PDF backend) so the production
// pdfcore.Inspector satisfies the interface.
type inspectorAPI interface {
	Open(tabID, filePath string) (*pdfcore.DocumentInfo, error)
	OpenWithPassword(tabID, filePath, password string) (*pdfcore.DocumentInfo, error)
	Close(tabID string) error
	GetTreeRoot(tabID string) (*pdfcore.TreeNode, error)
	GetChildren(tabID string, nodeID string) ([]*pdfcore.TreeNode, error)
	GetObjectDetail(tabID string, nodeID string) (*pdfcore.ObjectDetail, error)
	GetAncestorPath(tabID string, nodeID string) ([]string, error)
	GetContentStream(tabID string, nodeID string) (*pdfcore.ContentStreamData, error)
	GetImageData(ctx context.Context, tabID string, nodeID string) (*pdfcore.ImageData, error)
	DescribeImage(tabID string, nodeID string) (*pdfcore.ImageDescription, error)
	GetImageBytes(tabID string, nodeID string) ([]byte, string, error)
	GetFontDetail(tabID string, nodeID string) (*pdfcore.FontDetail, error)
	GetFontResourceMap(tabID string, nodeID string) (*pdfcore.FontResourceMap, error)
	GetFontView(tabID string, nodeID string) (*pdfcore.FontView, error)
	GetObjectSource(tabID string, nodeID string) (string, error)
	GetReverseRefs(tabID string, nodeID string) ([]pdfcore.ReverseRef, error)
	GetObjectIndex(tabID string) ([]*pdfcore.ObjectIndexEntry, error)
	GetPageIndex(tabID string) ([]*pdfcore.PageIndexEntry, error)
	GetImageIndex(tabID string) ([]*pdfcore.ImageIndexEntry, error)
	GetImagePages(tabID string, objNum int) ([]pdfcore.ImagePageRef, error)
	GetImagePageGroups(tabID string) ([]pdfcore.ImagePageGroup, error)
	GetXRefTable(tabID string) (*pdfcore.XRefTable, error)
	GetPlainText(ctx context.Context, tabID string) (*pdfcore.PlainTextDocument, error)
	GetPlainTextSize(tabID string) (int64, error)
	GetEmbeddedFiles(tabID string) (*pdfcore.EmbeddedFileList, error)
	GetEmbeddedFileBytes(tabID string, nodeID string) ([]byte, error)
	GetDocumentMetadata(tabID string) (*pdfcore.DocumentMetadata, error)
	GetEncryptionSummary(tabID string) (*pdfcore.EncryptionSummary, error)
	GetSignatures(tabID string) (*pdfcore.SignatureList, error)
	DocumentProblems(tabID string) ([]pdfcore.DocumentProblem, error)
	Validate(tabID, profile string) (*pdfcore.ValidationResult, error)
	DiffDocuments(leftTabID, rightTabID string) (*pdfcore.DiffResult, error)
	TabIDs() []string
	DiskStatus(tabID string) (pdfcore.DiskStatus, error)
}

// PDFService is the Wails-bound service that exposes PDF inspection to the
// frontend. It delegates to the inspector backend for all PDF operations.
//
// The inspector field is typed as the inspectorAPI interface (the test seam)
// rather than the concrete *pdfcore.Inspector; the production constructor
// injects a *pdfcore.Inspector via pdfcore.NewInspector() and tests inject a
// stub that panics with a runtime.Error to drive the recoverRuntimePanic path.
type PDFService struct {
	inspector inspectorAPI
	app       *application.App
	// pendingOpens buffers cold-start file-association paths until the
	// frontend drains them. Injected from main.go via
	// SetPendingOpens; nil in tests that do not exercise the cold-start path.
	pendingOpens *pendingopen.Queue
	// diskStatusRecorded receives every GetDiskStatus result so the watcher
	// treats it as the tab's last reported status. Set by WatchDiskStatus;
	// nil in tests that do not run a watcher.
	diskStatusRecorded func(tabID string, st pdfcore.DiskStatus)
	// watched holds the tab ids the frontend shows in its tab strip; the
	// disk watcher polls only these.
	watched *watchedTabs
	// recordRecent adds a user-opened file to Open Recent. Injected from
	// main.go via SetRecentFileRecorder; nil means recording is a no-op.
	recordRecent func(path string)
	// openStarted is called as every OpenFile starts and returns the call
	// made when it ends, so Open Recent waits for opens in flight before it
	// saves. Injected via SetOpenTracker; nil is a no-op.
	openStarted func() (ended func())
}

// watchedTabs is the set of tab ids shown in the frontend tab strip. Backend-only
// documents (a Diff right side) are never in it.
type watchedTabs struct {
	mu  sync.Mutex
	ids map[string]bool
}

// watchSource is the disk watcher's view of the inspector: only watched tabs
// that are still open.
type watchSource struct {
	inspector inspectorAPI
	watched   *watchedTabs
}

// TabIDs returns the open documents whose tab ids are in the watched set.
func (w watchSource) TabIDs() []string {
	open := w.inspector.TabIDs()
	w.watched.mu.Lock()
	defer w.watched.mu.Unlock()
	var ids []string
	for _, id := range open {
		if w.watched.ids[id] {
			ids = append(ids, id)
		}
	}
	return ids
}

// DiskStatus delegates to the inspector.
func (w watchSource) DiskStatus(tabID string) (pdfcore.DiskStatus, error) {
	return w.inspector.DiskStatus(tabID)
}

// NewPDFService creates a PDFService backed by a fresh Inspector.
func NewPDFService(app *application.App) PDFService {
	return PDFService{
		inspector: pdfcore.NewInspector(),
		app:       app,
		watched:   &watchedTabs{ids: map[string]bool{}},
	}
}

// recoverRuntimePanic is the deferred recover invoked at the top of every
// PDF-backend-touching PDFService method. It catches runtime.Error panics
// that the inspector's safeCall re-panics across the pdfservice boundary,
// converts them to ErrMalformedPDF: internal error, and logs the stack
// trace. Non-runtime.Error panics are re-panicked (preserves the
// test-binary-crash diagnostic for genuine bugs not in the inspector's
// documented panic surface).
//
// Each wrapper invokes the inspector call inside an anonymous closure that
// owns the deferred recover; the closure writes its result and error into
// outer locals (via shadow) and the recover overwrites the error local via
// pointer if a runtime.Error fires. This pattern keeps the method signatures
// stable -- the signature-preservation contract continues to hold, with no
// named returns -- while still letting the recover replace the returned error.
func recoverRuntimePanic(methodName string, errOut *error) {
	if r := recover(); r != nil {
		if _, ok := r.(runtime.Error); !ok {
			panic(r)
		}
		// Defense in depth: if a future caller forgets to pass &err, re-panic
		// rather than nil-deref inside the deferred recover (which would mask
		// the original runtime.Error and crash the goroutine with a less
		// informative stack).
		if errOut == nil {
			panic(r)
		}
		log.Printf("pdfservice: runtime.Error in %s: %v\n%s", methodName, r, debug.Stack())
		*errOut = fmt.Errorf("%w: internal error", pdfcore.ErrMalformedPDF)
	}
}

// OpenFileDialog shows a native file picker filtered to PDF files and returns
// every selected path. An empty slice means the user cancelled. Multi-select
// is enabled so users can open several PDFs into multiple tabs in one gesture
// (parity with the drag-and-drop multi-file flow). In a build with the mcp
// tag, paths queued through QueueDialogPaths are returned instead of showing
// the picker.
func (s *PDFService) OpenFileDialog() ([]string, error) {
	if queued := takeQueuedDialogPaths(); len(queued) > 0 {
		return queued, nil
	}
	if s.app == nil {
		return nil, fmt.Errorf("app not initialized")
	}
	paths, err := s.app.Dialog.OpenFile().
		SetTitle("Open PDF").
		AddFilter("PDF Files", "*.pdf").
		AddFilter("All Files", "*.*").
		PromptForMultipleSelection()
	// On Windows, cancelling the dialog returns an ole.Error instead of nil.
	// Treat an empty selection as cancel regardless of error.
	if len(paths) == 0 {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	return paths, nil
}

// OpenFile parses a PDF at path and assigns it a new tab ID.
func (s *PDFService) OpenFile(path string) (*pdfcore.DocumentInfo, error) {
	if s.openStarted != nil {
		defer s.openStarted()()
	}
	var result *pdfcore.DocumentInfo
	var err error
	func() {
		defer recoverRuntimePanic("OpenFile", &err)
		result, err = s.inspector.Open(uuid.New().String(), path)
	}()
	return result, err
}

// OpenFileWithPassword parses an encrypted PDF at path with password, tried
// as the owner password and then as the user password, and assigns it a new
// tab ID. It logs nothing of its own. The service keeps no copy of the
// password; the open document holds it in memory until its tab closes, so the
// background validation check can parse the file again, and never saves it.
func (s *PDFService) OpenFileWithPassword(path, password string) (*pdfcore.DocumentInfo, error) {
	if s.openStarted != nil {
		defer s.openStarted()()
	}
	var result *pdfcore.DocumentInfo
	var err error
	func() {
		defer recoverRuntimePanic("OpenFileWithPassword", &err)
		result, err = s.inspector.OpenWithPassword(uuid.New().String(), path, password)
	}()
	return result, err
}

// CloseDocument releases resources for the given tab.
func (s *PDFService) CloseDocument(tabID string) error {
	return s.inspector.Close(tabID)
}

// GetTreeRoot returns the catalog root node for the document in tabID.
func (s *PDFService) GetTreeRoot(tabID string) (*pdfcore.TreeNode, error) {
	var result *pdfcore.TreeNode
	var err error
	func() {
		defer recoverRuntimePanic("GetTreeRoot", &err)
		result, err = s.inspector.GetTreeRoot(tabID)
	}()
	return result, err
}

// GetChildren returns child nodes for the specified tree node.
func (s *PDFService) GetChildren(tabID string, nodeID string) ([]*pdfcore.TreeNode, error) {
	var result []*pdfcore.TreeNode
	var err error
	func() {
		defer recoverRuntimePanic("GetChildren", &err)
		result, err = s.inspector.GetChildren(tabID, nodeID)
	}()
	return result, err
}

// GetObjectDetail returns the full detail view for a PDF object node.
func (s *PDFService) GetObjectDetail(tabID string, nodeID string) (*pdfcore.ObjectDetail, error) {
	var result *pdfcore.ObjectDetail
	var err error
	func() {
		defer recoverRuntimePanic("GetObjectDetail", &err)
		result, err = s.inspector.GetObjectDetail(tabID, nodeID)
	}()
	return result, err
}

// GetAncestorPath returns the path from root to the given node ID.
func (s *PDFService) GetAncestorPath(tabID string, nodeID string) ([]string, error) {
	var result []string
	var err error
	func() {
		defer recoverRuntimePanic("GetAncestorPath", &err)
		result, err = s.inspector.GetAncestorPath(tabID, nodeID)
	}()
	return result, err
}

// GetContentStream returns decoded content stream data for the given node.
func (s *PDFService) GetContentStream(tabID string, nodeID string) (*pdfcore.ContentStreamData, error) {
	var result *pdfcore.ContentStreamData
	var err error
	func() {
		defer recoverRuntimePanic("GetContentStream", &err)
		result, err = s.inspector.GetContentStream(tabID, nodeID)
	}()
	return result, err
}

// GetImageData extracts and encodes a downsampled preview of an image from the
// given node. The full-resolution bytes never cross the IPC boundary. ctx is the
// Wails per-call request context; cancelling the bound call (on navigation)
// aborts the decode at its next checkpoint.
func (s *PDFService) GetImageData(ctx context.Context, tabID string, nodeID string) (*pdfcore.ImageData, error) {
	var result *pdfcore.ImageData
	var err error
	func() {
		defer recoverRuntimePanic("GetImageData", &err)
		result, err = s.inspector.GetImageData(ctx, tabID, nodeID)
	}()
	return result, err
}

// DescribeImage returns the decode-free pre-decode estimate for an image node:
// its geometry and the decoded size that geometry implies, so the frontend can
// warn before an expensive decode without any byte being inflated.
func (s *PDFService) DescribeImage(tabID string, nodeID string) (*pdfcore.ImageDescription, error) {
	var result *pdfcore.ImageDescription
	var err error
	func() {
		defer recoverRuntimePanic("DescribeImage", &err)
		result, err = s.inspector.DescribeImage(tabID, nodeID)
	}()
	return result, err
}

// GetFontDetail returns the consolidated font inspection payload for a
// /Type /Font dict node. Returns pdfcore.ErrNotAFont when the resolved dict
// is not a Font dict (e.g. the iconHint='font' false positive on the
// /Resources /Font resource map); the frontend treats this sentinel as a
// signal to silently render the generic DictView.
func (s *PDFService) GetFontDetail(tabID string, nodeID string) (*pdfcore.FontDetail, error) {
	var result *pdfcore.FontDetail
	var err error
	func() {
		defer recoverRuntimePanic("GetFontDetail", &err)
		result, err = s.inspector.GetFontDetail(tabID, nodeID)
	}()
	return result, err
}

// GetObjectSource returns the reserialized PDF-syntax representation of an
// indirect object. Inline-node selections return ("", nil) so the frontend
// can render the empty state.
func (s *PDFService) GetObjectSource(tabID string, nodeID string) (string, error) {
	var result string
	var err error
	func() {
		defer recoverRuntimePanic("GetObjectSource", &err)
		result, err = s.inspector.GetObjectSource(tabID, nodeID)
	}()
	return result, err
}

// GetFontResourceMap returns the per-font roster summary for a /Resources
// /Font dict. Returns pdfcore.ErrNotAFont when the resolved dict is not a
// font resource map (no entry resolves to a /Type /Font dict); the frontend
// falls back to the generic DictView in that case.
//
// Deprecated: the running app uses GetFontView; GetFontResourceMap remains
// bound only because the Go unit tests pin its sentinel contract.
func (s *PDFService) GetFontResourceMap(tabID string, nodeID string) (*pdfcore.FontResourceMap, error) {
	var result *pdfcore.FontResourceMap
	var err error
	func() {
		defer recoverRuntimePanic("GetFontResourceMap", &err)
		result, err = s.inspector.GetFontResourceMap(tabID, nodeID)
	}()
	return result, err
}

// GetFontView returns the unified font-inspection payload for a node. The
// FontView Kind field disambiguates the three outcomes ("detail" / "roster" /
// "neither") server-side so the frontend issues one call per click and the
// non-font case never produces a Wails error log.
func (s *PDFService) GetFontView(tabID string, nodeID string) (*pdfcore.FontView, error) {
	var result *pdfcore.FontView
	var err error
	func() {
		defer recoverRuntimePanic("GetFontView", &err)
		result, err = s.inspector.GetFontView(tabID, nodeID)
	}()
	return result, err
}

// GetReverseRefs returns the inbound dict-graph references for the indirect
// object identified by nodeID, sourced from the per-document reverse-ref
// index built lazily on first call. Returns
// pdfcore.ErrReverseRefIndexUnavailable when the index could not be built.
//
// Returns []*pdfcore.ReverseRef so the Wails-generated TS binding produces a
// nullable element type that mirrors Go's pointer semantics (the per-row
// ParentType is already *string).
func (s *PDFService) GetReverseRefs(tabID string, nodeID string) ([]*pdfcore.ReverseRef, error) {
	var result []*pdfcore.ReverseRef
	var err error
	func() {
		defer recoverRuntimePanic("GetReverseRefs", &err)
		refs, e := s.inspector.GetReverseRefs(tabID, nodeID)
		if e != nil {
			err = e
			return
		}
		out := make([]*pdfcore.ReverseRef, len(refs))
		for i := range refs {
			rr := refs[i]
			out[i] = &rr
		}
		result = out
	}()
	return result, err
}

// GetObjectIndex returns the full xref-derived object index for the document
// in tabID. Powers the Cmd+K command palette. Lazy on first call,
// cached per document state.
func (s *PDFService) GetObjectIndex(tabID string) ([]*pdfcore.ObjectIndexEntry, error) {
	var result []*pdfcore.ObjectIndexEntry
	var err error
	func() {
		defer recoverRuntimePanic("GetObjectIndex", &err)
		result, err = s.inspector.GetObjectIndex(tabID)
	}()
	return result, err
}

// GetPageIndex returns the page index for the document in tabID: one entry per
// page leaf in document order, plus unnumbered rows for page-tree entries that
// are not pages. Powers the Pages navigator. Lazy on first call, cached per
// document state.
func (s *PDFService) GetPageIndex(tabID string) ([]*pdfcore.PageIndexEntry, error) {
	var result []*pdfcore.PageIndexEntry
	var err error
	func() {
		defer recoverRuntimePanic("GetPageIndex", &err)
		result, err = s.inspector.GetPageIndex(tabID)
	}()
	return result, err
}

// GetImageIndex returns the image index for the document in tabID: one entry
// per image XObject referenced from page resources or annotation appearances,
// deduplicated by object reference, then error rows where the walk stopped. Powers the Images
// navigator. Lazy on first call, cached per document state.
func (s *PDFService) GetImageIndex(tabID string) ([]*pdfcore.ImageIndexEntry, error) {
	var result []*pdfcore.ImageIndexEntry
	var err error
	func() {
		defer recoverRuntimePanic("GetImageIndex", &err)
		result, err = s.inspector.GetImageIndex(tabID)
	}()
	return result, err
}

// GetImagePages returns every page, ascending, whose resources or annotation
// appearances reference the image with object number objNum, each with its
// /Page node id. The Images
// navigator calls it to list the pages past an entry's capped FirstPages.
// Read from the cached image walk.
func (s *PDFService) GetImagePages(tabID string, objNum int) ([]pdfcore.ImagePageRef, error) {
	var result []pdfcore.ImagePageRef
	var err error
	func() {
		defer recoverRuntimePanic("GetImagePages", &err)
		result, err = s.inspector.GetImagePages(tabID, objNum)
	}()
	return result, err
}

// GetImagePageGroups returns the images of every numbered page that uses one
// or that the walk did not finish, in document order, each with its
// resource-name path, the annotation appearance it is reached from when there
// is one, and the page's node id. Powers the Images navigator's
// by-page view. Read from the cached image walk.
func (s *PDFService) GetImagePageGroups(tabID string) ([]pdfcore.ImagePageGroup, error) {
	var result []pdfcore.ImagePageGroup
	var err error
	func() {
		defer recoverRuntimePanic("GetImagePageGroups", &err)
		result, err = s.inspector.GetImagePageGroups(tabID)
	}()
	return result, err
}

// GetXRefTable returns the cross-reference table view for the document in
// tabID. Lazy on first call, cached per document state.
func (s *PDFService) GetXRefTable(tabID string) (*pdfcore.XRefTable, error) {
	var result *pdfcore.XRefTable
	var err error
	func() {
		defer recoverRuntimePanic("GetXRefTable", &err)
		result, err = s.inspector.GetXRefTable(tabID)
	}()
	return result, err
}

// GetPlainText returns the Latin-1-decoded file bytes for the document in
// tabID. There is no size cap and no two-tier "Load all" step: a single
// uncapped lazy load feeds a cancellable chunked read. The read is cancelled by
// aborting the bound call from the frontend (the Wails-injected ctx propagates
// to the read) or by closing the document; cancellation surfaces an error
// satisfying errors.Is(err, context.Canceled).
//
// NOT wrapped by recoverRuntimePanic. GetPlainText reads raw
// disk bytes and never calls into the PDF backend; a runtime.Error here is a
// Go bug in our non-backend code and SHOULD crash loudly rather than be
// laundered as "malformed PDF" (which would mislead the user).
func (s *PDFService) GetPlainText(ctx context.Context, tabID string) (*pdfcore.PlainTextDocument, error) {
	return s.inspector.GetPlainText(ctx, tabID)
}

// GetPlainTextSize returns the on-disk byte size of the PDF backing tabID.
// Powers the loading-card size disclosure on PlainTextView.
//
// NOT wrapped by recoverRuntimePanic (non-backend code path).
func (s *PDFService) GetPlainTextSize(tabID string) (int64, error) {
	return s.inspector.GetPlainTextSize(tabID)
}

// SetPendingOpens injects the cold-start file-association queue from main.go.
// The queue is constructed in main.go (app-shell state) and wired
// here so the bound ConsumePendingOpenFiles method can drain it.
func (s *PDFService) SetPendingOpens(q *pendingopen.Queue) {
	s.pendingOpens = q
}

// SetRecentFileRecorder injects the Open Recent recorder from main.go, which
// owns the File menu the list is shown in. Not exposed to the frontend.
//
//wails:ignore
func (s *PDFService) SetRecentFileRecorder(record func(path string)) {
	s.recordRecent = record
}

// SetOpenTracker injects the call made as an OpenFile starts, which returns
// the call made when it ends. Not exposed to the frontend.
//
//wails:ignore
func (s *PDFService) SetOpenTracker(started func() (ended func())) {
	s.openStarted = started
}

// RecordRecentFile adds a file the user opened as a tab to Open Recent. The
// frontend calls it after a successful open from its own open paths; reload,
// compare and the diff picker do not. A no-op when no recorder is injected.
func (s *PDFService) RecordRecentFile(path string) {
	if s.recordRecent == nil {
		return
	}
	s.recordRecent(path)
}

// ConsumePendingOpenFiles drains and returns any file-association paths that
// were buffered before the frontend was ready (cold start). A thin
// delegation to Queue.Drain -- the frontend calls this immediately after
// registering its document:opened listener. Returns nil when no queue is wired
// (the unwired-or-empty case marshals to JSON null, which the frontend treats
// as an empty list).
func (s *PDFService) ConsumePendingOpenFiles() []string {
	if s.pendingOpens == nil {
		return nil
	}
	return s.pendingOpens.Drain()
}

// GetEmbeddedFiles enumerates the embedded/associated files for the document in
// tabID (catalog /AF + /Names/EmbeddedFiles, merged and deduped).
func (s *PDFService) GetEmbeddedFiles(tabID string) (*pdfcore.EmbeddedFileList, error) {
	var result *pdfcore.EmbeddedFileList
	var err error
	func() {
		defer recoverRuntimePanic("GetEmbeddedFiles", &err)
		result, err = s.inspector.GetEmbeddedFiles(tabID)
	}()
	return result, err
}

// GetEmbeddedFileBytes returns the decoded bytes of one embedded file, addressed
// by the obj:G:N nodeID of its /EmbeddedFile stream. Wails marshals the []byte
// as a base64 string to the frontend.
func (s *PDFService) GetEmbeddedFileBytes(tabID string, nodeID string) ([]byte, error) {
	var result []byte
	var err error
	func() {
		defer recoverRuntimePanic("GetEmbeddedFileBytes", &err)
		result, err = s.inspector.GetEmbeddedFileBytes(tabID, nodeID)
	}()
	return result, err
}

// GetDocumentMetadata returns the document's XMP packet and /Info dictionary
// fields for the document in tabID.
func (s *PDFService) GetDocumentMetadata(tabID string) (*pdfcore.DocumentMetadata, error) {
	var result *pdfcore.DocumentMetadata
	var err error
	func() {
		defer recoverRuntimePanic("GetDocumentMetadata", &err)
		result, err = s.inspector.GetDocumentMetadata(tabID)
	}()
	return result, err
}

// GetEncryptionSummary returns the /Encrypt dictionary, the decoded
// permissions and the role the open authenticated as for the document in
// tabID. An unencrypted document gives {encrypted:false}.
func (s *PDFService) GetEncryptionSummary(tabID string) (*pdfcore.EncryptionSummary, error) {
	var result *pdfcore.EncryptionSummary
	var err error
	func() {
		defer recoverRuntimePanic("GetEncryptionSummary", &err)
		result, err = s.inspector.GetEncryptionSummary(tabID)
	}()
	return result, err
}

// GetDocumentProblems returns the document-wide problems of the document in
// tabID: the open's structural warning, a root /Count that disagrees with the
// page leaves, and page-tree entries that are not pages. Empty when none.
func (s *PDFService) GetDocumentProblems(tabID string) ([]pdfcore.DocumentProblem, error) {
	var result []pdfcore.DocumentProblem
	var err error
	func() {
		defer recoverRuntimePanic("GetDocumentProblems", &err)
		result, err = s.inspector.DocumentProblems(tabID)
	}()
	return result, err
}

// GetSignatures returns the decomposed digital-signature fields for the
// document in tabID as a flat array (the frontend consumes the entry list
// directly; an empty document yields an empty array). Structural
// decomposition only - no trust verdict of any kind.
func (s *PDFService) GetSignatures(tabID string) ([]pdfcore.SignatureField, error) {
	var result []pdfcore.SignatureField
	var err error
	func() {
		defer recoverRuntimePanic("GetSignatures", &err)
		list, e := s.inspector.GetSignatures(tabID)
		if e != nil {
			err = e
			return
		}
		result = list.Signatures
	}()
	return result, err
}

// Validate runs the named subset of structural checks for profile against
// the document in tabID and returns the problem list, tally,
// disclaimer, the profile's scope sentence and the rules that ran with their
// outcomes. Structural checks only - not authoritative conformance.
func (s *PDFService) Validate(tabID, profile string) (*pdfcore.ValidationResult, error) {
	var result *pdfcore.ValidationResult
	var err error
	func() {
		defer recoverRuntimePanic("Validate", &err)
		result, err = s.inspector.Validate(tabID, profile)
	}()
	return result, err
}

// DiffDocuments computes the path-aligned structural delta between two already
// open documents (both tab IDs must be open in this service's inspector). It is
// a read-only walk over both documents aligned by structural path, NOT object
// number.
func (s *PDFService) DiffDocuments(leftTabID, rightTabID string) (*pdfcore.DiffResult, error) {
	var result *pdfcore.DiffResult
	var err error
	func() {
		defer recoverRuntimePanic("DiffDocuments", &err)
		result, err = s.inspector.DiffDocuments(leftTabID, rightTabID)
	}()
	return result, err
}

// GetDiskStatus stats the file behind tabID and compares it with the
// fingerprint taken when it was opened: current, changed or missing. The
// result is recorded in the disk watcher as the tab's last reported status.
func (s *PDFService) GetDiskStatus(tabID string) (*pdfcore.DiskStatus, error) {
	var result *pdfcore.DiskStatus
	var err error
	func() {
		defer recoverRuntimePanic("GetDiskStatus", &err)
		var st pdfcore.DiskStatus
		st, err = s.inspector.DiskStatus(tabID)
		if err != nil {
			return
		}
		result = &st
		if s.diskStatusRecorded != nil {
			s.diskStatusRecorded(tabID, st)
		}
	}()
	return result, err
}

// SetWatchedTabs replaces the set of tab ids the disk watcher polls with the
// ids in the frontend tab strip. Documents opened backend-only are left out,
// so they are not polled and no status is recorded for them.
func (s *PDFService) SetWatchedTabs(tabIDs []string) {
	if s.watched == nil {
		return
	}
	ids := make(map[string]bool, len(tabIDs))
	for _, id := range tabIDs {
		ids[id] = true
	}
	s.watched.mu.Lock()
	s.watched.ids = ids
	s.watched.mu.Unlock()
}

// WatchDiskStatus builds a disk watcher over the documents in s whose tab ids
// were passed to SetWatchedTabs, and wires GetDiskStatus results into it. A
// package function rather than a method so it adds no frontend binding. The
// caller starts and stops the watcher.
func WatchDiskStatus(s *PDFService, emit filewatch.Emitter, clk filewatch.Clock) *filewatch.Watcher {
	if s.watched == nil {
		s.watched = &watchedTabs{ids: map[string]bool{}}
	}
	w := filewatch.New(watchSource{inspector: s.inspector, watched: s.watched}, emit, clk)
	s.diskStatusRecorded = w.RecordReported
	return w
}

// SaveEmbeddedFileToFile reads one embedded file, addressed by the obj:G:N
// nodeID of its /EmbeddedFile stream, shows a native Save-file dialog seeded
// with suggestedName and writes the bytes to the chosen path, returning it. An
// empty path (user cancelled) returns ("", nil). The bytes never round-trip
// through the frontend, so a file near the extraction ceiling stays under the
// runtime's request size limit. A read error, including the ceiling, is
// returned before any dialog opens.
func (s *PDFService) SaveEmbeddedFileToFile(tabID, nodeID, suggestedName string) (string, error) {
	if s.app == nil {
		return "", fmt.Errorf("app not initialized")
	}
	return saveEmbeddedFile(s.inspector, tabID, nodeID, suggestedName, func(name string) (string, error) {
		return s.app.Dialog.SaveFile().
			SetFilename(name).
			PromptForSingleSelection()
	})
}

// saveEmbeddedFile reads the embedded file bytes first, then asks choosePath
// for a destination and writes the bytes there. choosePath returning "" means
// the user cancelled.
func saveEmbeddedFile(ins inspectorAPI, tabID, nodeID, suggestedName string, choosePath func(name string) (string, error)) (string, error) {
	var data []byte
	var err error
	func() {
		defer recoverRuntimePanic("SaveEmbeddedFileToFile", &err)
		data, err = ins.GetEmbeddedFileBytes(tabID, nodeID)
	}()
	if err != nil {
		return "", err
	}
	path, err := choosePath(embeddedSaveName(suggestedName))
	if err != nil {
		return "", err
	}
	if path == "" {
		return "", nil
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// embeddedSaveName reduces an embedded file name, which comes from the PDF, to
// a plain file name in the folder the save dialog shows. It keeps the last
// path element and turns every character Windows does not allow in a file name
// (control characters and <>:"|?*) into an underscore, so neither a drive
// prefix ("C:evil.bat") nor an NTFS stream ("a.pdf:data") survives. Bidi
// controls, such as the right-to-left override that makes
// "invoice\u202etxt.exe" display as "invoiceexe.txt", and the line and
// paragraph separators become underscores too; joiners that real names use
// (ZWJ, ZWNJ) stay. A Windows
// device name (CON, NUL, COM1.xml and the like) gets a leading underscore so
// the save writes a file. A name with nothing usable left becomes
// "embedded-file".
func embeddedSaveName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control, unicode.Zl, unicode.Zp) || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(name)
	if name == "" || name == "." || name == ".." {
		return "embedded-file"
	}
	if windowsDeviceName(name) {
		return "_" + name
	}
	return name
}

// windowsDeviceName reports whether Windows reads name as a device rather than
// a file: CON, PRN, AUX, NUL, COM0-9 or LPT0-9 (superscript 1-3 included),
// alone or followed by an extension, in any case, with trailing dots and
// spaces ignored.
func windowsDeviceName(name string) bool {
	base := strings.TrimRight(name, ". ")
	if i := strings.IndexByte(base, '.'); i >= 0 {
		base = base[:i]
	}
	base = strings.ToUpper(strings.TrimRight(base, " "))
	switch base {
	case "CON", "PRN", "AUX", "NUL":
		return true
	}
	if len(base) > 3 && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) {
		switch base[3:] {
		case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9", "\u00b9", "\u00b2", "\u00b3":
			return true
		}
	}
	return false
}

// SaveImageToFile renders the FULL-resolution image for the given node
// server-side and writes it to a path chosen via the native Save-file dialog,
// returning the saved path. An empty path (user cancelled) returns ("", nil).
// The full-resolution bytes never round-trip through the frontend: this is the
// backend-direct save that keeps the transport cost the preview removes from
// coming back for the save. suggestedName seeds the dialog filename; its
// extension is replaced with the rendered image's actual extension.
func (s *PDFService) SaveImageToFile(tabID, nodeID, suggestedName string) (string, error) {
	if s.app == nil {
		return "", fmt.Errorf("app not initialized")
	}
	var data []byte
	var ext string
	var err error
	func() {
		defer recoverRuntimePanic("SaveImageToFile", &err)
		data, ext, err = s.inspector.GetImageBytes(tabID, nodeID)
	}()
	if err != nil {
		return "", err
	}
	path, err := s.app.Dialog.SaveFile().
		SetFilename(suggestedImageName(suggestedName, ext)).
		PromptForSingleSelection()
	if err != nil {
		return "", err
	}
	if path == "" {
		// User cancelled the dialog.
		return "", nil
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return "", err
	}
	return path, nil
}

// suggestedImageName replaces any extension on suggested with ext, defaulting to
// "image" when suggested is empty.
func suggestedImageName(suggested, ext string) string {
	if suggested == "" {
		suggested = "image"
	}
	if i := strings.LastIndex(suggested, "."); i > 0 {
		suggested = suggested[:i]
	}
	return suggested + ext
}
