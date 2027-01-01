package pdfcore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"sync/atomic"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// syntaxCheckParses counts the parses the syntax check starts.
var syntaxCheckParses atomic.Int64

// syntaxCheckParseHook, when set, is called once the syntax check has opened
// the file, right before its parse starts. Tests set it; it is nil otherwise.
var syntaxCheckParseHook func()

// syntaxCheckObjectHook, when set, is called with each in-use object number
// the syntax check is about to read, inside the safeCall that wraps that
// object's reads. Tests set it; it is nil otherwise.
var syntaxCheckObjectHook func(objNr int)

// syntaxHeaderReadSize is how many bytes at an object's offset are handed to
// pdfcpu's object header parser.
const syntaxHeaderReadSize = 1024

// syntaxReadAllowance is the bytes each in-use entry may read on top of the
// walk's file-size budget: up to three object reads (strict, relaxed and
// strict again past RepairOffset), each of which fills pdfcpu's 4 KiB read
// buffer however small the object, and a header read.
const syntaxReadAllowance = 3*(4<<10) + syntaxHeaderReadSize

// errSyntaxReadBudget stops the walk's reads once its budget is spent.
var errSyntaxReadBudget = errors.New("read budget spent")

// syntaxRun is what one syntax check run produced: the hits per rule id, or
// degraded, the reason no rule could be evaluated.
type syntaxRun struct {
	hits     map[string][]ruleHit
	degraded error
}

// validateSyntax returns the syntax profile's result for doc, built once per
// DocumentState. A run that failed (close, ErrFileChanged, ErrFileBusy) is
// returned as an error and not cached; a degraded run is a cached result.
func validateSyntax(doc *DocumentState) (*ValidationResult, error) {
	return doc.syntaxCheck.get(func() (*ValidationResult, error) {
		run, err := runSyntaxCheck(doc)
		if err != nil {
			return nil, err
		}
		res := newValidationResult(ProfileSyntax)
		for _, r := range ruleRegistry {
			if r.profile == ProfileSyntax {
				addRuleOutcome(res, r, run.hits[r.id], run.degraded)
			}
		}
		res.Summary = summarize(res.Problems)
		return res, nil
	})
}

// runSyntaxCheck parses doc's file again through the read guard, as the
// pdfcpu check does, and re-reads every in-use object of that parse with
// pdfcpu's strict parser while the file is still open. It waits for the
// pdfcpu check semaphore before opening the file, never holds doc.pdfMu and
// does not touch the displayed context. Closing the document cancels the
// wait, the parse and the walk, and returns an error satisfying
// errors.Is(err, context.Canceled). A read refused by another process's lock
// returns ErrFileBusy.
func runSyntaxCheck(doc *DocumentState) (syntaxRun, error) {
	ctx := doc.closeCtx
	select {
	case pdfcpuCheckSem <- struct{}{}:
	case <-ctx.Done():
		return syntaxRun{}, ctx.Err()
	}
	defer func() { <-pdfcpuCheckSem }()
	if err := ctx.Err(); err != nil {
		return syntaxRun{}, err
	}

	f, err := openVerified(doc.FilePath, doc.fingerprint)
	if err != nil {
		return syntaxRun{}, err
	}
	defer func() { _ = f.Close() }()
	syntaxCheckParses.Add(1)
	if syntaxCheckParseHook != nil {
		syntaxCheckParseHook()
	}

	var run syntaxRun
	var pctx *pdfcpu_model.Context
	rs := &busySeeker{f: f}
	panicErr := recoverAll(func() {
		var err error
		pctx, _, _, err = parseFile(ctx, rs, func() ([]byte, error) {
			if _, err := rs.Seek(0, io.SeekStart); err != nil {
				return nil, err
			}
			return io.ReadAll(rs)
		}, []credentials{doc.credentials})
		if err != nil {
			pctx = nil
			if ctx.Err() == nil {
				run.degraded = fmt.Errorf("pdfcpu could not parse the file: %w", err)
			}
		}
	})
	if panicErr != nil {
		pctx, run = nil, syntaxRun{degraded: panicErr}
	}
	if pctx != nil && ctx.Err() == nil && !rs.busy {
		budget := syntaxReadBudget(pctx)
		w := &syntaxWalk{ctx: ctx, pctx: pctx, rs: &budgetSeeker{rs: rs, left: budget, limit: budget}, hits: map[string][]ruleHit{}}
		var walkErr error
		panicErr = recoverAll(func() { walkErr = w.run() })
		switch {
		case panicErr != nil:
			run = syntaxRun{degraded: panicErr}
		case walkErr != nil:
			run = syntaxRun{degraded: walkErr}
		case w.rs.spent:
			run = syntaxRun{degraded: fmt.Errorf("the check stopped after reading %d bytes, its limit for this file (eight times the file size plus room per object)", w.rs.limit)}
		default:
			run = syntaxRun{hits: w.hits}
		}
	}
	// pdfcpu returns a cancel as a parse error, so a close is checked before
	// the outcome is read.
	if err := ctx.Err(); err != nil {
		return syntaxRun{}, err
	}
	// A read refused by another process's lock is not a fault of the file.
	if rs.busy {
		return syntaxRun{}, ErrFileBusy
	}
	if err := verifyHandle(f, doc.fingerprint); err != nil {
		return syntaxRun{}, err
	}
	return run, nil
}

// syntaxWalk re-reads the objects of one throwaway parse and collects the
// syntax profile's hits.
type syntaxWalk struct {
	ctx  context.Context
	pctx *pdfcpu_model.Context
	rs   *budgetSeeker
	hits map[string][]ruleHit
	// shifted counts the objects read at their table offset plus RepairOffset.
	shifted int
}

// run walks the cross-reference table in ascending object number, then turns
// pdfcpu's read-phase skipped notices and its RepairOffset into xref-entry
// hits. It returns the cancel when ctx is done, and an error when the
// per-object step panicked with anything but a runtime.Error, which
// re-panics.
func (w *syntaxWalk) run() error {
	xrt := w.pctx.XRefTable
	// The strict re-read applies to this throwaway context only.
	w.pctx.Read.RS = w.rs
	xrt.ValidationMode = pdfcpu_model.ValidationStrict

	encryptNr := -1
	if xrt.Encrypt != nil {
		encryptNr = xrt.Encrypt.ObjectNumber.Value()
	}
	notices := w.pctx.ValidationReport().Notices()
	parseNotice := map[int]string{}
	for _, n := range notices {
		if n.Phase != pdfcpu_model.NoticePhaseParse || n.ObjectNumber <= 0 {
			continue
		}
		if _, seen := parseNotice[n.ObjectNumber]; seen {
			continue
		}
		parseNotice[n.ObjectNumber] = n.Message
		if n.Cause != nil {
			parseNotice[n.ObjectNumber] = n.Cause.Error()
		}
	}

	// pdfcpu drops an offset-0 entry of a classic table with a notice, but
	// keeps one from a cross-reference stream silently and reads it as null.
	offsetZero := map[int]bool{}
	for _, objNr := range slices.Sorted(maps.Keys(xrt.Table)) {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		entry := xrt.Table[objNr]
		if objNr == 0 || entry == nil || entry.Free {
			continue
		}
		if entry.ObjectStream == nil && entry.Offset != nil && *entry.Offset == 0 {
			offsetZero[objNr] = true
			continue
		}
		if entry.ObjectStream == nil && (entry.Offset == nil || *entry.Offset < 0) {
			continue
		}
		// pdfcpu reads cross-reference stream dictionaries and /Encrypt
		// without decrypting their strings, so in a file whose strings are
		// encrypted a strict re-read would fail on strings that were never
		// encrypted; for those only pdfcpu's parse notice and the header are
		// checked.
		_, xrefStream := entry.Object.(pdfcpu_types.XRefStreamDict)
		strict := xrt.EncKey == nil || (!xrefStream && objNr != encryptNr)
		gen := 0
		if entry.Generation != nil {
			gen = *entry.Generation
		}
		// pdfcpu panics are caught per read below; an error here is a panic
		// outside them.
		if err := safeCall(func() error {
			if syntaxCheckObjectHook != nil {
				syntaxCheckObjectHook(objNr)
			}
			w.object(objNr, gen, entry, strict, parseNotice)
			return nil
		}); err != nil {
			return fmt.Errorf("the check stopped at object %d: %w", objNr, err)
		}
	}

	for _, n := range notices {
		if n.Phase == pdfcpu_model.NoticePhaseRead && n.Disposition == pdfcpu_model.NoticeSkipped && n.ObjectNumber > 0 {
			delete(offsetZero, n.ObjectNumber)
			w.add("xref-entry", ruleHit{message: invalidBytesText(fmt.Sprintf("object %d: %s; pdfcpu skips it", n.ObjectNumber, n.Message))})
		}
	}
	for _, objNr := range slices.Sorted(maps.Keys(offsetZero)) {
		w.add("xref-entry", ruleHit{message: fmt.Sprintf("object %d: in-use xref stream entry has offset 0; pdfcpu reads it as null", objNr)})
	}
	// RepairOffset leaves out the end of line before the xref keyword, so it
	// is not where startxref points and the message does not say it is.
	if k := w.pctx.Read.RepairOffset; k > 0 {
		w.add("xref-entry", ruleHit{message: fmt.Sprintf(
			"startxref lands before the cross-reference section; pdfcpu read %d objects %d bytes past their table offsets", w.shifted, k)})
	}
	return nil
}

// object classifies one in-use entry: unreadable, read as null, read only
// by skipping or replacing part of it, or found under another object's
// header. When strict is false an entry outside an object stream is not
// parsed again and only its parse notice and header are checked.
func (w *syntaxWalk) object(objNr, gen int, entry *pdfcpu_model.XRefTableEntry, strict bool, parseNotice map[int]string) {
	xrt := w.pctx.XRefTable
	var loc string
	var strictErr error
	used := int64(-1)

	if entry.ObjectStream != nil {
		loc = fmt.Sprintf("object %d %d in object stream %d at index %d", objNr, gen, *entry.ObjectStream, derefInt(entry.ObjectStreamInd))
		if _, lazy := entry.Object.(pdfcpu_types.LazyObjectStreamObject); lazy {
			// Its relaxed decode failed at the parse; dereferencing repeats it.
			err := safeCall(func() error {
				_, err := xrt.Dereference(*pdfcpu_types.NewIndirectRef(objNr, gen))
				return err
			})
			if err != nil {
				w.unreadable(objNr, gen, loc, err)
				return
			}
		}
		strictErr = safeCall(func() error { return w.strictMember(entry) })
	} else {
		used = *entry.Offset
		if strict {
			strictErr = w.parseAt(used, objNr, gen, pdfcpu_model.ValidationStrict)
		}
		// pdfcpu reads an object at offset + RepairOffset when its relaxed
		// read at the table offset fails; the strict read follows it there.
		if rep := w.pctx.Read.RepairOffset; strictErr != nil && rep > 0 &&
			w.parseAt(used, objNr, gen, pdfcpu_model.ValidationRelaxed) != nil {
			used += rep
			w.shifted++
			strictErr = w.parseAt(used, objNr, gen, pdfcpu_model.ValidationStrict)
		}
		loc = fmt.Sprintf("object %d %d at offset %d", objNr, gen, used)
	}

	// A parse notice can come from an older copy of the object that a
	// rebuilt table still saw, so it only counts where no strict re-read ran.
	notice, noticed := parseNotice[objNr]
	noticed = noticed && !strict
	switch {
	case entry.Object == nil && strictErr != nil:
		w.unreadable(objNr, gen, loc, strictErr)
		return
	case entry.Object == nil:
		w.add("object-null", syntaxHit(objNr, gen, loc+" reads as null: it is empty, written as null, or holds tokens pdfcpu reads as null"))
	case noticed || strictErr != nil:
		reason := notice
		if !noticed {
			reason = strictErr.Error()
		}
		w.add("object-syntax", syntaxHit(objNr, gen, fmt.Sprintf(
			"%s: pdfcpu's strict parser rejects it (%s); the relaxed reading pdfdebug shows skips or replaces part of it", loc, reason)))
		return
	}
	if used < 0 {
		return
	}
	hdrNr, hdrGen, ok := w.header(used)
	if ok && (hdrNr != objNr || hdrGen != gen) {
		w.add("object-header", syntaxHit(objNr, gen, fmt.Sprintf(
			"%s: the object header there names %d %d", loc, hdrNr, hdrGen)))
	}
}

// parseAt parses the object at offset with pdfcpu's own object reader in
// mode, then leaves the throwaway context in strict mode.
func (w *syntaxWalk) parseAt(offset int64, objNr, gen, mode int) error {
	w.pctx.XRefTable.ValidationMode = mode
	defer func() { w.pctx.XRefTable.ValidationMode = pdfcpu_model.ValidationStrict }()
	return safeCall(func() error {
		_, err := pdfcpu.ParseObject(w.ctx, w.pctx, offset, objNr, gen)
		return err
	})
}

// strictMember parses the text of an object-stream member, taken from its
// already decoded object stream, with pdfcpu's parser in strict mode.
func (w *syntaxWalk) strictMember(entry *pdfcpu_model.XRefTableEntry) error {
	stream := w.pctx.XRefTable.Table[*entry.ObjectStream]
	if stream == nil {
		return fmt.Errorf("object stream %d is not in the cross-reference table", *entry.ObjectStream)
	}
	osd, ok := stream.Object.(pdfcpu_types.ObjectStreamDict)
	idx := derefInt(entry.ObjectStreamInd)
	if !ok || idx < 0 || idx >= len(osd.ObjArray) {
		return fmt.Errorf("object stream %d has no object at index %d", *entry.ObjectStream, idx)
	}
	member, ok := osd.ObjArray[idx].(pdfcpu_types.LazyObjectStreamObject)
	if !ok {
		return fmt.Errorf("object stream %d has no object at index %d", *entry.ObjectStream, idx)
	}
	data, err := member.GetData()
	if err != nil {
		return err
	}
	text := string(data)
	_, err = pdfcpu_model.ParseObjectWithPolicy(w.ctx, &text, 0, pdfcpu_model.ValidationStrict)
	return err
}

// header reads up to syntaxHeaderReadSize bytes at offset and returns the
// object number and generation pdfcpu's header parser finds there; ok is
// false when it finds none.
func (w *syntaxWalk) header(offset int64) (objNr, gen int, ok bool) {
	if _, err := w.rs.Seek(offset, io.SeekStart); err != nil {
		return 0, 0, false
	}
	buf := make([]byte, syntaxHeaderReadSize)
	n, err := io.ReadFull(w.rs, buf)
	if err != nil && err != io.ErrUnexpectedEOF {
		return 0, 0, false
	}
	line := string(buf[:n])
	var nr, g *int
	if safeCall(func() error {
		var err error
		nr, g, err = pdfcpu_model.ParseObjectAttributes(&line)
		return err
	}) != nil || nr == nil || g == nil {
		return 0, 0, false
	}
	return *nr, *g, true
}

// unreadable adds the object-unreadable hit for an object pdfcpu cannot
// parse.
func (w *syntaxWalk) unreadable(objNr, gen int, loc string, err error) {
	w.add("object-unreadable", syntaxHit(objNr, gen, fmt.Sprintf("%s: pdfcpu cannot parse it (%s) and shows it as null", loc, err)))
}

func (w *syntaxWalk) add(ruleID string, h ruleHit) {
	w.hits[ruleID] = append(w.hits[ruleID], h)
}

// syntaxHit is a hit on object objNr gen. Text from pdfcpu in message goes
// through invalidBytesText.
func syntaxHit(objNr, gen int, message string) ruleHit {
	return ruleHit{
		message:   invalidBytesText(message),
		objRef:    fmt.Sprintf("%d %d R", objNr, gen),
		objNodeID: fmt.Sprintf("obj:%d:%d", gen, objNr),
	}
}

func derefInt(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// syntaxReadBudget is how many bytes the walk may read: eight times the file,
// as pdfcpu budgets its own object reads, plus pdfcpu's largest object and
// syntaxReadAllowance per entry.
func syntaxReadBudget(pctx *pdfcpu_model.Context) int64 {
	maxObject := pctx.Configuration.Limits.MaxObjectBytes
	if maxObject == 0 {
		maxObject = pdfcpu_model.DefaultResourceLimits().MaxObjectBytes
	}
	return maxObject + 8*pctx.Read.FileSize + syntaxReadAllowance*int64(len(pctx.XRefTable.Table))
}

// budgetSeeker reads through rs until limit bytes are read, then fails every
// read with errSyntaxReadBudget, so entries that all point at one huge object
// cannot make the walk read the file once per entry.
type budgetSeeker struct {
	rs    io.ReadSeeker
	left  int64
	limit int64
	spent bool
}

func (b *budgetSeeker) Read(p []byte) (int, error) {
	if b.left <= 0 {
		b.spent = true
		return 0, errSyntaxReadBudget
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.rs.Read(p)
	b.left -= int64(n)
	return n, err
}

func (b *budgetSeeker) Seek(offset int64, whence int) (int64, error) {
	return b.rs.Seek(offset, whence)
}
