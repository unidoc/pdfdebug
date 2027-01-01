package pdfcore

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/flate"
	"compress/zlib"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/adler32"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	pdfcpu_api "github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/filter"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// DocumentState holds the parsed pdfcpu context and metadata for one open PDF.
//
// Lock ordering:
//
//   - pdfMu is the OUTER lock for every pdfcpu-touching Inspector method.
//     pdfcpu's XRefTable is not concurrent-read-safe (Dereference mutates the
//     object-stream resolution cache), so every method that calls into pdfcpu
//     acquires pdfMu for the duration of the pdfcpu call sequence.
//
//   - pdfMu MUST be acquired BEFORE any per-feature mutex (streamMu,
//     xrefTableMu, and the mutexes inside the objectIndex and pageIndex lazy
//     caches) when the feature path calls into pdfcpu.
//
//   - The imageIndex cache mutex is the one exception: it is taken BEFORE
//     pdfMu. imageTree holds it for the whole image walk, so concurrent
//     callers wait on one build, and the build takes and releases pdfMu
//     itself for the page-walk fetch and then for one page at a time, so
//     other calls on the document run between pages. Nothing takes the
//     imageIndex mutex while holding pdfMu, and a built image walk is read
//     without pdfMu. Order: imageIndex mutex, then pdfMu, then the pageIndex
//     cache mutex.
//
//   - The pdfcpuCheck cache mutex is the second exception: it is taken BEFORE
//     pdfMu and held for the whole check. The check waits on the package
//     pdfcpu check semaphore, parses and validates a separate copy of the
//     file without pdfMu, and takes pdfMu only at the end, briefly, to look
//     up generations in the displayed cross-reference table, after the
//     semaphore is released. Order: pdfcpuCheck mutex, then the semaphore;
//     pdfMu is taken under the pdfcpuCheck mutex alone. Nothing takes the
//     pdfcpuCheck mutex or waits on the semaphore while holding pdfMu.
//
//   - The syntaxCheck cache mutex follows the same order: it is taken BEFORE
//     the pdfcpu check semaphore and held for the whole check, which parses
//     and walks a separate copy of the file and never takes pdfMu. Nothing
//     takes the syntaxCheck mutex while holding pdfMu.
//
//   - plainTextMu is DISJOINT from pdfMu; the plaintext path does not call
//     into pdfcpu inside its critical section.
//
//   - Document close is signalled by cancelling doc.closeCtx (a per-document
//     context set at Open). closeDocLocked calls doc.closeCancel, which never
//     acquires plainTextMu, so a close preempts an in-flight read without
//     contending against the mutex the read holds for the entire I/O.
type DocumentState struct {
	FilePath   string
	PDFContext *pdfcpu_model.Context
	PageCount  int
	// FileSize is the byte size of FilePath captured ONCE at Open via os.Stat.
	// Surfaced by Inspector.GetPlainTextSize directly (no re-stat) and threaded
	// into readPlainText for the buffer pre-size. If the underlying file is
	// moved or deleted after Open, this value is unchanged.
	FileSize int64

	// fingerprint is the size, mtime and file identity of FilePath from the
	// pre-parse stat at Open. Reads of the file after Open check their handle
	// against it and refuse bytes from a file that changed.
	fingerprint FileFingerprint

	// unreadable says, by object number, why pdfcpu could not parse an object
	// it holds as null. Read-only after Open.
	unreadable map[int]error

	// openWarning is the structural warning Open reported in
	// DocumentInfo.Error, "" when none. Read-only after Open.
	openWarning string

	// pdfMu serializes pdfcpu access for this DocumentState. Acquired by every
	// Inspector.GetX method that calls into pdfcpu, immediately after
	// GetDocument returns. Methods that do NOT call pdfcpu (GetPlainText,
	// GetPlainTextSize, Open, Close, GetDocument) are exempt.
	// See lock-ordering note on the struct doc comment.
	pdfMu sync.Mutex

	// revBuildOnce gates the lazy reverse-refs build. Open does not build the
	// reverse-ref index; the first GetReverseRefs call triggers
	// buildReverseRefsOnce, which runs the BFS under pdfMu inside the Once's
	// inner function.
	revBuildOnce sync.Once

	streamMu    sync.Mutex
	streamCache map[string]*ContentStreamData

	// reverseRefs maps (objNum, gen) -> inbound dict-graph references. Built
	// lazily on the first GetReverseRefs call via revBuildOnce; Open does not
	// build it. The trailer's /Root pointer is NOT recorded as a reverse ref
	// (the catalog is treated as having no incoming edges by construction).
	// Nil means the build has not yet run OR the build failed -- check
	// revRefsBuildFailed to distinguish.
	reverseRefs        map[[2]int][]ReverseRef
	revRefsBuildFailed bool

	// objectIndex caches the per-tab GetObjectIndex result, pageIndex the
	// page-tree walk behind GetPageIndex and page-number lookups, and
	// imageIndex the image walk behind GetImageIndex, GetImagePages and
	// GetImagePageGroups. All are lazy on first call; a re-Open under the same
	// tabID replaces this DocumentState, so the new one starts empty.
	objectIndex lazyCache[[]*ObjectIndexEntry]
	pageIndex   lazyCache[*pageTree]
	imageIndex  lazyCache[*imageTree]

	// pdfcpuCheck caches the pdfcpu profile's result, built on a separate
	// parse of the file without pdfMu (see validatePdfcpu). A failed run is
	// not cached.
	pdfcpuCheck lazyCache[*ValidationResult]
	// syntaxCheck caches the syntax profile's result, built on a separate
	// parse of the file without pdfMu (see validateSyntax). A failed run is
	// not cached.
	syntaxCheck lazyCache[*ValidationResult]

	// xrefTableCache caches the per-tab GetXRefTable result. Lazy on first
	// call; invalidated implicitly when the DocumentState pointer is replaced
	// by a re-Open under the same tabID.
	xrefTableMu    sync.Mutex
	xrefTableCache *XRefTable

	// plainTextCache caches the per-tab GetPlainText result. Lazy on first
	// call; mutex coverage includes the I/O so concurrent callers share one
	// disk read. There is no size cap.
	plainTextMu    sync.Mutex
	plainTextCache *PlainTextDocument

	// closeCtx is cancelled when the document is closed or re-Opened under the
	// same tabID (closeDocLocked -> closeCancel). GetPlainText merges it into
	// the read context so an in-flight chunked read bails within one chunk-read
	// cycle and releases its file handle; DiffDocuments polls it per visited
	// node, and the image walk build before every page. Set once at Open and
	// never reassigned; closeCancel is goroutine-safe and idempotent, so
	// cancelling it needs no mutex and never touches plainTextMu.
	closeCtx    context.Context
	closeCancel context.CancelFunc

	// role is how the open authenticated: AuthenticatedAsNone for an
	// unencrypted file, else AuthenticatedAsUser or AuthenticatedAsOwner.
	role string
	// credentials are the passwords of the attempt that opened the file. The
	// pdfcpu check parses with them. They are never logged or marshalled.
	credentials credentials
}

// Inspector manages open PDF documents keyed by tab ID. All methods are
// safe for concurrent use; the internal mutex serializes document map access.
type Inspector struct {
	mu        sync.Mutex
	documents map[string]*DocumentState
}

// NewInspector creates an Inspector with an empty document map.
func NewInspector() *Inspector {
	return &Inspector{
		documents: make(map[string]*DocumentState),
	}
}

// decodeObjectStreamObjects replaces every object pdfcpu left as a lazy
// object-stream placeholder with the decoded object, so walkers that read
// XRefTable entries directly see the object and not the placeholder. Objects
// are decoded in object-number order, so pdfcpu's cumulative object-stream
// decode budget reaches the same objects on every open. An entry that fails to
// decode keeps its placeholder; dereferencing it later reports the same error.
// It returns the object numbers of the object streams, in ascending order,
// whose objects failed on a broken Adler-32 checksum.
func decodeObjectStreamObjects(xrt *pdfcpu_model.XRefTable) (checksumFailed []int) {
	for _, objNr := range slices.Sorted(maps.Keys(xrt.Table)) {
		entry := xrt.Table[objNr]
		if entry == nil || entry.Free {
			continue
		}
		if _, lazy := entry.Object.(pdfcpu_types.LazyObjectStreamObject); !lazy {
			continue
		}
		gen := 0
		if entry.Generation != nil {
			gen = *entry.Generation
		}
		err := safeCall(func() error {
			_, err := xrt.Dereference(*pdfcpu_types.NewIndirectRef(objNr, gen))
			return err
		})
		if errors.Is(err, zlib.ErrChecksum) && entry.ObjectStream != nil && !slices.Contains(checksumFailed, *entry.ObjectStream) {
			checksumFailed = append(checksumFailed, *entry.ObjectStream)
		}
	}
	slices.Sort(checksumFailed)
	return checksumFailed
}

// pdfReadAttempts counts the pdfcpu reads readPDF starts.
var pdfReadAttempts atomic.Int64

// credentials is one password attempt: the owner and user passwords pdfcpu
// is given, and the role an encrypted file opened with them authenticates as.
type credentials struct {
	ownerPW string
	userPW  string
	role    string
}

const (
	// emptyOwnerPadded is the 32-byte password padding string, which is the
	// empty password after padding. As an R2-R4 owner password pdfcpu hashes
	// it as the empty password and does not replace it with the user password.
	emptyOwnerPadded = "\x28\xbf\x4e\x5e\x4e\x75\x8a\x41\x64\x00\x4e\x56\xff\xfa\x01\x08" +
		"\x2e\x2e\x00\xb6\xd0\x68\x3e\x80\x2f\x0c\xa9\xfe\x64\x53\x69\x7a"
	// emptyOwnerSASLprep is a soft hyphen, which SASLprep maps to nothing, so
	// as an R5/R6 owner password it is the empty password. pdfcpu skips an
	// owner password that is empty before SASLprep.
	emptyOwnerSASLprep = "\u00ad"
	// noUserPassword is not valid UTF-8, so R5/R6 fail it in SASLprep. R2-R4
	// compare any bytes, so it is long and arbitrary enough that no real user
	// password equals it. An attempt with it succeeds on the owner password
	// only.
	noUserPassword = "\xff\xfepdfdebug: no user password\xfe\xff"
)

// emptyPassword reports whether the attempt used the empty password: as the
// owner password in either of its forms, or as the user password.
func (c credentials) emptyPassword() bool {
	switch c.role {
	case AuthenticatedAsOwner:
		return c.ownerPW == emptyOwnerPadded || c.ownerPW == emptyOwnerSASLprep
	case AuthenticatedAsUser:
		return c.userPW == ""
	}
	return false
}

// passwordAttempts returns the credential attempts an open tries in order.
// Owner attempts come first, since pdfcpu checks the owner password before
// the user password within each attempt. With no password, or an empty one,
// the empty password is tried as the owner password, in its R2-R4 and R5/R6
// forms, then as the user password. Any other password is tried as the owner
// password, then as the user password. A non-ASCII password that Latin-1
// can encode is then tried the same way in Latin-1, the encoding R2-R4
// writers use for it.
func passwordAttempts(password string) []credentials {
	if password == "" {
		return []credentials{
			{ownerPW: emptyOwnerPadded, userPW: noUserPassword, role: AuthenticatedAsOwner},
			{ownerPW: emptyOwnerSASLprep, userPW: noUserPassword, role: AuthenticatedAsOwner},
			{role: AuthenticatedAsUser},
		}
	}
	attempts := []credentials{
		{ownerPW: password, userPW: noUserPassword, role: AuthenticatedAsOwner},
		{userPW: password, role: AuthenticatedAsUser},
	}
	if l, ok := latin1Password(password); ok {
		attempts = append(attempts,
			credentials{ownerPW: l, userPW: noUserPassword, role: AuthenticatedAsOwner},
			credentials{userPW: l, role: AuthenticatedAsUser})
	}
	return attempts
}

// latin1Password returns password encoded as Latin-1 when it has a non-ASCII
// character and every character is ASCII or in U+00A1-U+00FF, where Latin-1
// and PDFDocEncoding agree. ok is false otherwise, invalid UTF-8 included.
func latin1Password(password string) (l string, ok bool) {
	b := make([]byte, 0, len(password))
	for _, r := range password {
		switch {
		case r < 0x80:
		case r >= 0xa1 && r <= 0xff:
			ok = true
		default:
			return "", false
		}
		b = append(b, byte(r))
	}
	if !ok {
		return "", false
	}
	return string(b), true
}

// isPasswordMismatch reports whether err is pdfcpu refusing the attempt's
// passwords: a wrong password, or an R5/R6 password SASLprep rejects. pdfcpu
// has no sentinel for the SASLprep case, so it is matched on the texts pdfcpu
// ("pdfcpu: SASLprep:") and xdg-go/stringprep ("(rune: '\u") write. Any other
// failure inside password validation is a damaged encryption dictionary.
func isPasswordMismatch(err error) bool {
	if errors.Is(err, pdfcpu.ErrWrongPassword) {
		return true
	}
	msg := err.Error()
	if !strings.Contains(msg, "validate owner password") && !strings.Contains(msg, "validate user password") {
		return false
	}
	return strings.Contains(msg, "pdfcpu: SASLprep:") || strings.Contains(msg, "(rune: '\\u")
}

// readPDF parses r with pdfcpu, without its validator, with cred's passwords,
// and decodes every object-stream object. It uses pdfcpu's built-in
// configuration, so a config.yml in the user's config directory changes
// nothing and none is written. On success it also returns the object streams
// whose objects failed on a broken Adler-32 checksum. Cancelling ctx stops the
// parse.
func readPDF(ctx context.Context, r io.ReadSeeker, cred credentials) (pctx *pdfcpu_model.Context, checksumFailed []int, err error) {
	pdfReadAttempts.Add(1)
	err = safeCall(func() error {
		conf := pdfcpu_model.NewStatelessConfiguration()
		conf.OwnerPW, conf.UserPW = cred.ownerPW, cred.userPW
		var e error
		pctx, e = pdfcpu_api.ReadContext(ctx, r, conf)
		return e
	})
	if err != nil {
		return nil, nil, err
	}
	return pctx, decodeObjectStreamObjects(pctx.XRefTable), nil
}

// pdfName returns a pattern for the PDF name /name in which any character may
// be written as a #hh escape.
func pdfName(name string) string {
	p := "/"
	for _, c := range []byte(name) {
		p += fmt.Sprintf("(?:%c|#(?i:%02x))", c, c)
	}
	return p
}

// checksumStreamType matches the /Type entry of an object stream or a
// cross-reference stream dictionary. Key and value may be #-escaped and may be
// separated by white space, NUL and comments; the value must end at a
// delimiter.
var checksumStreamType = regexp.MustCompile(pdfName("Type") +
	`(?:[\x00\t\n\f\r ]|%[^\r\n]*)*` +
	`(?:` + pdfName("ObjStm") + `|` + pdfName("XRef") + `)` +
	`(?:[\x00\t\n\f\r ()<>\[\]{}/%]|$)`)

// streamDataStart returns the offset of the stream data that follows the
// stream keyword at kw, past any ASCII spaces and its end-of-line marker, as
// pdfcpu's parser reads it.
func streamDataStart(data []byte, kw int) int {
	start := kw + len("stream")
	for start < len(data) && data[start] == ' ' {
		start++
	}
	if start < len(data) && data[start] == '\r' {
		start++
	}
	if start < len(data) && data[start] == '\n' {
		start++
	}
	return start
}

// fixTypedStreamChecksums corrects in place the Adler-32 trailer of every
// zlib-wrapped object stream or cross-reference stream in data, found by its
// /Type entry, whose inflated bytes are intact but whose trailer is wrong.
// Only the four checksum bytes change, so every offset stays valid. ok is
// false when no trailer was changed. Each stream is inflated at most once, and
// the bytes inflated are taken from budget; the scan stops once it is spent.
func fixTypedStreamChecksums(data []byte, budget *int64) (ok bool) {
	// Each search starts past the stream keyword, rewritten trailer or endobj
	// the previous match resolved to, so every byte is scanned a bounded number
	// of times, a rewritten trailer is never scanned again, and a stream is
	// reached once however many /Type entries precede it.
	for pos := 0; pos < len(data) && *budget > 0; {
		loc := checksumStreamType.FindIndex(data[pos:])
		if loc == nil {
			break
		}
		after := pos + loc[1]
		rest := data[after:]
		kw := bytes.Index(rest, []byte("stream"))
		if kw < 0 {
			break
		}
		if end := bytes.LastIndex(rest[:kw], []byte("endobj")); end >= 0 {
			pos = after + end + len("endobj")
			continue
		}
		start := streamDataStart(data, after+kw)
		pos = start
		n, end := fixZlibChecksum(data[start:], *budget)
		*budget -= n
		if end > 0 {
			ok = true
			pos = start + end
		}
	}
	return ok
}

// fixChecksumsAt corrects in place the Adler-32 trailer of the zlib stream
// whose data starts at each offset in starts, as fixTypedStreamChecksums does,
// taking the bytes inflated from budget.
func fixChecksumsAt(data []byte, starts []int64, budget *int64) (ok bool) {
	for _, start := range starts {
		if *budget <= 0 {
			break
		}
		if start < 0 || start >= int64(len(data)) {
			continue
		}
		n, end := fixZlibChecksum(data[start:], *budget)
		*budget -= n
		ok = ok || end > 0
	}
	return ok
}

// objectStreamDataOffsets returns the file offsets of the stream data of the
// given object streams, as the parsed cross-reference table records them.
func objectStreamDataOffsets(xrt *pdfcpu_model.XRefTable, objNrs []int) []int64 {
	var starts []int64
	for _, objNr := range objNrs {
		entry := xrt.Table[objNr]
		if entry == nil {
			continue
		}
		switch sd := entry.Object.(type) {
		case pdfcpu_types.ObjectStreamDict:
			starts = append(starts, sd.StreamOffset)
		case pdfcpu_types.StreamDict:
			starts = append(starts, sd.StreamOffset)
		}
	}
	return starts
}

// fixZlibChecksum rewrites the Adler-32 trailer of the zlib stream at the
// start of b when the deflate data inflates cleanly to at most limit bytes and
// the trailer does not match. A stream whose deflate data runs straight into
// the endstream keyword has no trailer and is left alone. It returns the
// number of bytes inflated and, when it changed b, the offset just past the
// rewritten trailer, else 0.
func fixZlibChecksum(b []byte, limit int64) (inflated int64, end int) {
	if len(b) < 2 || b[0]&0x0f != 8 || b[1]&0x20 != 0 || (uint16(b[0])<<8|uint16(b[1]))%31 != 0 {
		return 0, 0
	}
	// bytes.Reader is an io.ByteReader, so flate reads no further than the
	// end of the deflate data and br.Len() locates the trailer.
	br := bytes.NewReader(b[2:])
	h := adler32.New()
	n, err := io.Copy(h, io.LimitReader(flate.NewReader(br), limit+1))
	if err != nil || n > limit {
		return n, 0
	}
	trailer := len(b) - br.Len()
	if trailer+4 > len(b) || binary.BigEndian.Uint32(b[trailer:]) == h.Sum32() {
		return n, 0
	}
	// A stream written without its trailer has the endstream keyword, or the
	// EOL before it, where the trailer would be; those bytes are left alone.
	if kw := bytes.Index(b[trailer:min(len(b), trailer+4+len("endstream"))], []byte("endstream")); kw >= 0 && kw < 4 {
		return n, 0
	}
	binary.BigEndian.PutUint32(b[trailer:], h.Sum32())
	return n, trailer + 4
}

// tryCredentials parses r with each attempt in turn, rewinding r between
// them, and stops at the first that parses or that fails on anything but a
// password mismatch. It returns the index of the last attempt run.
func tryCredentials(ctx context.Context, r io.ReadSeeker, attempts []credentials) (pctx *pdfcpu_model.Context, checksumFailed []int, i int, err error) {
	for i = range attempts {
		if i > 0 {
			if _, err = r.Seek(0, io.SeekStart); err != nil {
				return nil, nil, i, err
			}
		}
		pctx, checksumFailed, err = readPDF(ctx, r, attempts[i])
		if err == nil || !isPasswordMismatch(err) {
			return pctx, checksumFailed, i, err
		}
	}
	return nil, nil, i, err
}

// reparse parses data, a corrected in-memory copy of the file, trying the
// attempts in turn as tryCredentials does. The returned context's reader is
// emptied, since the parse is over, so the copy can be freed.
func reparse(ctx context.Context, data []byte, attempts []credentials) (*pdfcpu_model.Context, []int, int, error) {
	pctx, checksumFailed, i, err := tryCredentials(ctx, bytes.NewReader(data), attempts)
	if err == nil {
		pctx.Read.RS = bytes.NewReader(nil)
	}
	return pctx, checksumFailed, i, err
}

// parseFileReadAlls counts the calls parseFile makes to its readAll callback.
var parseFileReadAlls atomic.Int64

// parseFile parses the PDF read from r without pdfcpu's validator, trying the
// credential attempts in order: a password mismatch moves on to the next
// attempt, and the first attempt that parses or fails on anything else ends
// the trial. pdfcpu refuses a zlib stream whose Adler-32 trailer is wrong
// although its data inflates. A file that fails to parse on anything but a
// password mismatch is parsed again with the trailers of its object streams
// and cross-reference streams corrected, found by their /Type, continuing the
// trial from the attempt that failed. A file that parses but has
// object-stream objects that fail on the checksum is parsed again with the
// trailers of those object streams corrected, found by their offsets in the
// parsed cross-reference table, with the attempt that parsed. Both
// corrections apply to one in-memory copy of the file, taken from readAll,
// and share one inflate budget. A file refused on its password is never
// copied or reparsed. The error is the first parse's, or the password
// mismatch the repaired trial ended on. A cancelled ctx returns its error
// without reading the copy or repairing. Each correction that let a reparse
// succeed is returned as a repaired parse notice; an object stream whose
// objects still fail after the reparse gets none. On success it returns the
// attempt that parsed and clears the passwords on the returned context's
// configuration. Open and the pdfcpu check both parse through here, so they
// see the same objects.
func parseFile(ctx context.Context, r io.ReadSeeker, readAll func() ([]byte, error), attempts []credentials) (*pdfcpu_model.Context, []pdfcpu_model.ValidationNotice, credentials, error) {
	pctx, checksumFailed, i, err := tryCredentials(ctx, r, attempts)
	if cerr := ctx.Err(); cerr != nil {
		return nil, nil, credentials{}, cerr
	}
	var repairs []pdfcpu_model.ValidationNotice
	if (err != nil && !isPasswordMismatch(err)) || len(checksumFailed) > 0 {
		parseFileReadAlls.Add(1)
		if data, e := readAll(); e == nil {
			budget := filter.DefaultMaxDecodeBytes
			if err != nil && fixTypedStreamChecksums(data, &budget) {
				c, cf, j, e := reparse(ctx, data, attempts[i:])
				if e == nil {
					repairs = append(repairs, checksumRepair(0, fmt.Sprintf(
						"pdfcpu refuses the file as written (%v); pdfdebug corrected broken Adler-32 checksums of object or cross-reference streams before pdfcpu read it", err)))
					pctx, checksumFailed, i, err = c, cf, i+j, nil
				} else if isPasswordMismatch(e) {
					err = e
				}
			}
			if err == nil && len(checksumFailed) > 0 && fixChecksumsAt(data, objectStreamDataOffsets(pctx.XRefTable, checksumFailed), &budget) {
				if c, stillFailed, _, e := reparse(ctx, data, attempts[i:i+1]); e == nil {
					for _, objNr := range checksumFailed {
						// A stream the correction skipped still fails and is not reported.
						if slices.Contains(stillFailed, objNr) {
							continue
						}
						repairs = append(repairs, checksumRepair(objNr, fmt.Sprintf(
							"pdfcpu cannot read the objects of object stream %d as written; pdfdebug corrected its broken Adler-32 checksum before pdfcpu read it", objNr)))
					}
					pctx = c
				}
			}
		}
	}
	if err != nil {
		return pctx, repairs, credentials{}, err
	}
	pctx.OwnerPW, pctx.UserPW = "", ""
	return pctx, repairs, attempts[i], nil
}

// errNotNull is why an object that pdfcpu reads as null, without an error, is
// unreadable when it holds something else.
var errNotNull = errors.New("it holds tokens that are not a PDF object")

// unreadableObjects reads every in-use object that pdfcpu holds as null again
// and returns why those that are not empty or written as null are: pdfcpu keeps
// an object it cannot parse, or that starts with an unknown token, as null with
// no error. Members of object streams whose parse fails are left out: resolving
// them returns the error. The objects are read from file, the open file, each
// offset once and all of them within syntaxReadBudget; an object left when that
// is spent is unreadable with errSyntaxReadBudget.
func unreadableObjects(pctx *pdfcpu_model.Context, file io.ReadSeeker) map[int]error {
	xrt := pctx.XRefTable
	budget := syntaxReadBudget(pctx)
	rs := &budgetSeeker{rs: file, left: budget, limit: budget}
	type member struct{ stream, index int }
	type memberRead struct {
		null bool
		err  error // why the member is unreadable when it is not null
	}
	members := map[member]memberRead{}
	offsets := map[int64]error{}
	prevRS, mode := pctx.Read.RS, xrt.ValidationMode
	pctx.Read.RS, xrt.ValidationMode = rs, pdfcpu_model.ValidationStrict
	defer func() { pctx.Read.RS, xrt.ValidationMode = prevRS, mode }()
	failed := map[int]error{}
	for objNr, entry := range xrt.Table {
		if objNr == 0 || entry == nil || entry.Free {
			continue
		}
		_, unresolved := entry.Object.(pdfcpu_types.LazyObjectStreamObject)
		if entry.Object != nil && !unresolved {
			continue
		}
		if entry.ObjectStream != nil {
			m := member{*entry.ObjectStream, derefInt(entry.ObjectStreamInd)}
			read, seen := members[m]
			if !seen {
				if rs.left <= 0 {
					if !unresolved {
						failed[objNr] = errSyntaxReadBudget
					}
					continue
				}
				text, err := objectStreamMember(xrt, m.stream, m.index)
				rs.left -= int64(len(text))
				// A member with no text at all comes from a damaged index.
				read.null = len(text) > 0 && isNullBody(bufio.NewReader(bytes.NewReader(text)), true)
				if read.err = err; text != nil {
					read.err = errNotNull
				}
				members[m] = read
			}
			switch {
			case read.null:
				// pdfcpu fails on a member that is empty but for comments.
				entry.Object = nil
			case read.err != nil && !unresolved:
				failed[objNr] = read.err
			}
			continue
		}
		if entry.Offset == nil || *entry.Offset <= 0 {
			continue
		}
		readAt := func(offset int64) (err error) {
			if rs.left <= 0 {
				return errSyntaxReadBudget
			}
			if _, err := rs.Seek(offset, io.SeekStart); err != nil {
				return err
			}
			if isNullBody(bufio.NewReaderSize(rs, 256), false) {
				return nil
			}
			if p := recoverAll(func() {
				_, err = pdfcpu.ParseObject(context.Background(), pctx, offset, objNr, derefInt(entry.Generation))
			}); p != nil {
				return p
			}
			return cmp.Or(err, errNotNull)
		}
		err, seen := offsets[*entry.Offset]
		if !seen {
			err = readAt(*entry.Offset)
			if rep := pctx.Read.RepairOffset; err != nil && rep > 0 {
				err = readAt(*entry.Offset + rep)
			}
			offsets[*entry.Offset] = err
		}
		if err != nil {
			failed[objNr] = err
		}
	}
	return failed
}

// objectStreamMember returns the text of member i of the object stream with
// object number stream; nil when the stream does not hold it. An
// error means the stream does not decode or ends before the member.
func objectStreamMember(xrt *pdfcpu_model.XRefTable, stream, i int) ([]byte, error) {
	entry := xrt.Table[stream]
	if entry == nil {
		return nil, nil
	}
	osd, isStream := entry.Object.(pdfcpu_types.ObjectStreamDict)
	if !isStream || i < 0 || i >= len(osd.ObjArray) {
		return nil, nil
	}
	member, isMember := osd.ObjArray[i].(pdfcpu_types.LazyObjectStreamObject)
	if !isMember {
		return nil, nil
	}
	return member.GetData()
}

// isNullBody reports whether the object that starts at r is empty or the
// keyword null, comments aside. Like pdfcpu it takes obj, null and endobj
// written without white space between them. The body of an object-stream member
// has no header and ends with the text.
func isNullBody(r *bufio.Reader, member bool) bool {
	if member {
		tok := nextToken(r)
		return tok == "" || tok == "null"
	}
	// The header: object number, generation, obj.
	nextToken(r)
	nextToken(r)
	tok, ok := strings.CutPrefix(nextToken(r), "obj")
	if !ok {
		return false
	}
	if tok == "" {
		tok = nextToken(r)
	}
	return tok == "null" || tok == "endobj" || tok == "nullendobj"
}

// nextToken returns the next run of regular characters in r, cut at 16 bytes,
// or the next delimiter, with white space and comments skipped; "" at the end.
func nextToken(r *bufio.Reader) string {
	var tok []byte
	for comment := false; ; {
		c, err := r.ReadByte()
		switch {
		case err != nil:
			return string(tok)
		case comment:
			comment = c != '\r' && c != '\n'
		case strings.IndexByte("\x00\t\n\f\r ", c) >= 0:
			if len(tok) > 0 {
				return string(tok)
			}
		case strings.IndexByte("()<>[]{}/%", c) >= 0:
			if len(tok) > 0 {
				_ = r.UnreadByte()
				return string(tok)
			}
			if c != '%' {
				return string(c)
			}
			comment = true
		default:
			if tok = append(tok, c); len(tok) == 16 {
				return string(tok)
			}
		}
	}
}

// resolve resolves o in PDFContext, with an error when o names an object that
// cannot be read. Callers hold pdfMu.
func (d *DocumentState) resolve(o pdfcpu_types.Object) (pdfcpu_types.Object, error) {
	v, err := d.PDFContext.Dereference(o)
	if ref, ok := o.(pdfcpu_types.IndirectRef); ok && v == nil && err == nil {
		err = d.unreadable[ref.ObjectNumber.Value()]
	}
	return v, err
}

// checksumRepair returns the repaired parse notice for a checksum correction,
// naming objNr when it is above 0.
func checksumRepair(objNr int, message string) pdfcpu_model.ValidationNotice {
	return pdfcpu_model.ValidationNotice{
		Severity:     pdfcpu_model.NoticeSeverityWarning,
		Disposition:  pdfcpu_model.NoticeRepaired,
		Phase:        pdfcpu_model.NoticePhaseParse,
		Message:      message,
		ObjectNumber: objNr,
	}
}

// Open parses a PDF file and registers it under the given tab ID. Returns
// document metadata including page count and file size. An encrypted file
// opens when the empty password is its owner or user password; otherwise
// the error matches ErrEncryptedPDF.
func (ins *Inspector) Open(tabID, filePath string) (*DocumentInfo, error) {
	return ins.open(tabID, filePath, "", false)
}

// OpenWithPassword opens a PDF file as Open does, trying password as the
// owner password and then as the user password. When password matches
// neither, the error matches ErrWrongPassword. An unencrypted file ignores
// the password.
func (ins *Inspector) OpenWithPassword(tabID, filePath, password string) (*DocumentInfo, error) {
	return ins.open(tabID, filePath, password, true)
}

// open runs Open and OpenWithPassword; supplied tells whether password was
// given, the empty password included.
func (ins *Inspector) open(tabID, filePath, password string, supplied bool) (*DocumentInfo, error) {
	if tabID == "" {
		return nil, fmt.Errorf("%w: empty tab ID", ErrDocumentNotFound)
	}
	if filePath == "" {
		return nil, fmt.Errorf("%w: empty file path", ErrDocumentNotFound)
	}

	// The fingerprint comes from the stat before the parse. A save that lands
	// during the parse leaves the document reading as changed, so the read
	// guard refuses its bytes and the watcher marks the tab.
	fi, err := os.Stat(filePath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: %v", ErrDocumentNotFound, err)
		}
		return nil, err
	}
	if fi.IsDir() {
		return nil, fmt.Errorf("%w: path is a directory", ErrDocumentNotFound)
	}
	fingerprint := newFileFingerprint(fi)

	// The file is parsed without pdfcpu's validator: the validator refuses
	// files that parse and repairs objects in place, and the inspector shows
	// the file as written. ReadContext reads every object into memory, object
	// streams included, so the handle is not used once unreadableObjects is done.
	var ctx *pdfcpu_model.Context
	var unreadable map[int]error
	var cred credentials
	f, err := os.Open(filePath)
	if err == nil {
		ctx, _, cred, err = parseFile(context.Background(), f, func() ([]byte, error) { return os.ReadFile(filePath) }, passwordAttempts(password))
		if err == nil {
			unreadable = unreadableObjects(ctx, f)
		}
		_ = f.Close()
	}
	if err != nil {
		// The file vanished between the stat and the parse (a delete-then-write
		// save), or another process holds it without read sharing.
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %w", ErrDocumentNotFound, err)
		}
		if isFileBusy(err) {
			return nil, fmt.Errorf("%w: %w", ErrFileBusy, err)
		}
		// A file the process may not read is not a malformed PDF.
		if errors.Is(err, fs.ErrPermission) {
			return nil, err
		}
		// The sentinel alone: pdfcpu's text adds nothing for a mismatch.
		if isPasswordMismatch(err) {
			if supplied {
				return nil, ErrWrongPassword
			}
			return nil, ErrEncryptedPDF
		}
		return nil, wrapPDFError(err)
	}
	fileSize := fi.Size()
	// An unencrypted file ignored the passwords, so none is kept.
	role := cred.role
	if ctx.Encrypt == nil {
		role, cred = AuthenticatedAsNone, credentials{}
	}

	var warning string
	pageCount := 0
	// EnsurePageCount reads the root /Count as written; a negative one is as
	// unusable as a missing one.
	err = safeCall(func() error {
		if e := ctx.XRefTable.EnsurePageCount(); e != nil {
			return e
		}
		if ctx.PageCount < 0 {
			return fmt.Errorf("root /Count is %d", ctx.PageCount)
		}
		return nil
	})
	if err != nil {
		warning = "This PDF has structural errors. Some objects may display incorrectly."
	} else {
		pageCount = ctx.PageCount
	}

	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return nil, fmt.Errorf("failed to resolve absolute path: %w", err)
	}

	closeCtx, closeCancel := context.WithCancel(context.Background())
	doc := &DocumentState{
		FilePath:   absPath,
		PDFContext: ctx,
		PageCount:  pageCount,

		FileSize: fileSize,

		fingerprint: fingerprint,
		openWarning: warning,
		unreadable:  unreadable,

		streamCache: make(map[string]*ContentStreamData),

		closeCtx:    closeCtx,
		closeCancel: closeCancel,

		role:        role,
		credentials: cred,
	}

	// The reverse-refs build is deferred to the first GetReverseRefs call via
	// revBuildOnce; Open does not touch the index. The build-failure log line
	// lives in buildReverseRefsOnce.

	ins.mu.Lock()
	// If a document is already registered under this tabID, release the
	// prior DocumentState's per-doc resources (cancel an in-flight plaintext
	// load via its closeCtx) BEFORE inserting the new entry. Without this, a
	// tabID collision would let the prior plaintext read complete naturally.
	// closeDocLocked does NOT acquire ins.mu (we hold it); calling the public
	// Close would self-deadlock since Go mutexes are not reentrant.
	prior, ok := ins.documents[tabID]
	if ok && prior != nil {
		closeDocLocked(prior)
	}
	ins.documents[tabID] = doc
	ins.mu.Unlock()

	return &DocumentInfo{
		TabID:     tabID,
		FileName:  filepath.Base(filePath),
		FilePath:  absPath,
		PageCount: pageCount,
		FileSize:  fileSize,
		Error:     warning,

		AuthenticatedAs: role,
	}, nil
}

// Close removes the document associated with tabID from the inspector. If a
// GetPlainText load is in flight for this tab, cancelling doc.closeCtx makes
// the read return context.Canceled within one chunk-read cycle and release its
// file handle before the document is dropped. An in-flight DiffDocuments that
// walks this document stops at its next visited node and releases both pdfMu
// locks.
//
// Critical: cancelling closeCtx never acquires plainTextMu (which the read
// goroutine holds for the entire I/O), so a close cannot deadlock against the
// active read.
func (ins *Inspector) Close(tabID string) error {
	ins.mu.Lock()
	doc, ok := ins.documents[tabID]
	if !ok {
		ins.mu.Unlock()
		return fmt.Errorf("%w: tab %q", ErrDocumentNotFound, tabID)
	}
	delete(ins.documents, tabID)
	ins.mu.Unlock()

	// Release per-doc resources outside ins.mu so a slow cancel callback
	// cannot block other Inspector calls. The same helper is invoked by
	// Inspector.Open against a prior entry on tabID collision, but in that
	// path the caller holds ins.mu and must not drop it (would race with the
	// concurrent map insert).
	closeDocLocked(doc)
	return nil
}

// closeDocLocked releases per-DocumentState resources: it cancels doc.closeCtx,
// which preempts an in-flight GetPlainText read within one chunk-read cycle. It
// takes no lock of its own (closeCancel is goroutine-safe and idempotent and
// never touches plainTextMu); the caller controls whether ins.mu is held.
//
// Naming: "Locked" follows the Go convention "the caller is responsible for
// the higher-level lock". Inspector.Close holds ins.mu briefly to delete the
// map entry, drops it, then calls closeDocLocked. Inspector.Open holds ins.mu
// across the closeDocLocked + map-insert pair to keep the lifecycle atomic.
func closeDocLocked(doc *DocumentState) {
	if doc == nil {
		return
	}
	if doc.closeCancel != nil {
		doc.closeCancel()
	}
}

// GetDocument returns the DocumentState for a tab, or ErrDocumentNotFound.
func (ins *Inspector) GetDocument(tabID string) (*DocumentState, error) {
	ins.mu.Lock()
	defer ins.mu.Unlock()
	doc, ok := ins.documents[tabID]
	if !ok {
		return nil, fmt.Errorf("%w: tab %q", ErrDocumentNotFound, tabID)
	}
	return doc, nil
}

// GetObjectDetail resolves a node ID to its full object representation,
// including properties for dicts, elements for arrays, or a scalar value.
func (ins *Inspector) GetObjectDetail(tabID, nodeID string) (*ObjectDetail, error) {
	if nodeID == "" {
		return nil, fmt.Errorf("%w: empty node ID", ErrDocumentNotFound)
	}

	if strings.HasPrefix(nodeID, "error:") {
		return &ObjectDetail{
			NodeID: nodeID,
			Type:   "scalar",
			ScalarValue: &ValueEntry{
				Type:    "string",
				Display: "Parse error on this object",
				Raw:     nodeID,
			},
		}, nil
	}

	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	// Serialize pdfcpu access for the duration of the resolve + property
	// extraction. pdfcpu's Dereference is not concurrent-read-safe.
	doc.pdfMu.Lock()
	defer doc.pdfMu.Unlock()

	var obj pdfcpu_types.Object
	err = safeCall(func() error {
		var e error
		obj, e = resolveNodeObject(doc, nodeID)
		return e
	})
	if err != nil {
		return nil, wrapPDFError(err)
	}

	if obj == nil {
		return &ObjectDetail{
			NodeID:    nodeID,
			ObjectRef: objectRefFromNodeID(nodeID),
			Type:      "scalar",
			ScalarValue: &ValueEntry{
				Type:    "null",
				Display: "null",
				Raw:     "null",
			},
		}, nil
	}

	detail := &ObjectDetail{
		NodeID:    nodeID,
		ObjectRef: objectRefFromNodeID(nodeID),
	}

	// Stream types must be matched before Dict because StreamDict embeds Dict.
	switch v := obj.(type) {
	case pdfcpu_types.StreamDict:
		detail.Type = "stream"
		detail.Properties = buildPropertyEntries(v.Dict)
		detail.StreamInfo = extractStreamInfo(doc, obj)
	case pdfcpu_types.ObjectStreamDict:
		detail.Type = "stream"
		detail.Properties = buildPropertyEntries(v.StreamDict.Dict)
		detail.StreamInfo = extractStreamInfo(doc, obj)
	case pdfcpu_types.XRefStreamDict:
		detail.Type = "stream"
		detail.Properties = buildPropertyEntries(v.StreamDict.Dict)
		detail.StreamInfo = extractStreamInfo(doc, obj)
	case pdfcpu_types.Dict:
		detail.Type = "dict"
		detail.Properties = buildPropertyEntries(v)
	case pdfcpu_types.Array:
		detail.Type = "array"
		detail.Elements = buildArrayEntries(v, inheritsBinaryCarveOut(doc, nodeID))
	default:
		// The key is not in scope here, so it is recovered from the node ID:
		// without it a signature /Contents selected directly as a node would
		// decode where the same key inside its parent dict does not.
		detail.Type = "scalar"
		ve := valueEntryFromObject(obj, inheritsBinaryCarveOut(doc, nodeID))
		detail.ScalarValue = &ve
	}

	return detail, nil
}

// valueEntryFromObject renders one PDF value for the detail view. Display
// carries the decoded form and Raw the byte-exact one; they are no longer
// written identically for strings. binary marks a carved-out binary-carrying
// string, whose Display is a fixed-width summary while Raw keeps the bytes.
func valueEntryFromObject(obj pdfcpu_types.Object, binary bool) ValueEntry {
	switch v := obj.(type) {
	case pdfcpu_types.IndirectRef:
		num := v.ObjectNumber.Value()
		gen := v.GenerationNumber.Value()
		d := fmt.Sprintf("%d %d R", num, gen)
		ref := fmt.Sprintf("obj:%d:%d", gen, num)
		return ValueEntry{Type: "reference", Display: d, Raw: d, RefTarget: ref}
	case pdfcpu_types.Dict:
		return ValueEntry{Type: "dict", Display: "<< ... >>", Raw: "<< ... >>"}
	case pdfcpu_types.Array:
		return ValueEntry{Type: "array", Display: "[...]", Raw: "[...]"}
	}

	entry := ValueEntry{Type: valueEntryType(obj), Display: scalarText(obj), Raw: scalarRaw(obj)}
	if binary && isStringObject(obj) {
		entry.Display = binaryStringSummary(obj)
	}
	return entry
}

// valueEntryType classifies a scalar for the detail view's type column. It
// mirrors classifyObject's valueType vocabulary except for the unhandled arm,
// which the detail view has always named "unknown".
func valueEntryType(obj pdfcpu_types.Object) string {
	switch obj.(type) {
	case pdfcpu_types.Name:
		return "name"
	case pdfcpu_types.StringLiteral, pdfcpu_types.HexLiteral:
		return "string"
	case pdfcpu_types.Integer, pdfcpu_types.Float:
		return "number"
	case pdfcpu_types.Boolean:
		return "boolean"
	case nil:
		return "null"
	default:
		return "unknown"
	}
}

// extractStreamInfo distills a StreamInfo IPC payload from a pdfcpu stream
// object. Length resolution order:
//
//  1. sd.StreamLength populated by pdfcpu's reader -- use directly.
//  2. sd.StreamLength nil AND sd.Dict["Length"] is an Integer -- use directly.
//  3. sd.StreamLength nil AND sd.Dict["Length"] is an IndirectRef -- resolve
//     via doc.PDFContext.Dereference (caller MUST hold doc.pdfMu; the only
//     call site is GetObjectDetail, which acquires pdfMu before invoking).
//
// doc is threaded in for case 3 alone: without it there is no way to reach
// pdfcpu's Dereference, and a stream with an indirect /Length whose
// StreamLength field is left nil (a corner the spec permits and pdfcpu's older
// reads occasionally expose) would report Length=0 in the inspector UI.
func extractStreamInfo(doc *DocumentState, obj pdfcpu_types.Object) *StreamInfo {
	var sd pdfcpu_types.StreamDict
	switch v := obj.(type) {
	case pdfcpu_types.StreamDict:
		sd = v
	case pdfcpu_types.ObjectStreamDict:
		sd = v.StreamDict
	case pdfcpu_types.XRefStreamDict:
		sd = v.StreamDict
	default:
		return nil
	}

	info := &StreamInfo{
		Length:  0,
		Filters: []string{},
	}

	if sd.StreamLength != nil {
		info.Length = *sd.StreamLength
	} else if lenObj, ok := sd.Dict["Length"]; ok {
		// Fallback: pdfcpu sometimes leaves StreamLength nil even when the
		// dict carries a usable /Length. Honor the Integer form directly; for
		// the IndirectRef form, dereference via doc.PDFContext.
		switch lv := lenObj.(type) {
		case pdfcpu_types.Integer:
			info.Length = int64(lv)
		case pdfcpu_types.IndirectRef:
			if doc != nil && doc.PDFContext != nil {
				// Wrap Dereference in safeCall: pdfcpu can panic with a string
				// on malformed indirect /Length targets. extractStreamInfo runs
				// OUTSIDE the safeCall in GetObjectDetail, so an uncaught panic
				// here would propagate past the pdfservice boundary (which only
				// catches runtime.Error, not string panics).
				var resolved pdfcpu_types.Object
				_ = safeCall(func() error {
					var derefErr error
					resolved, derefErr = doc.PDFContext.Dereference(lv)
					return derefErr
				})
				if n, ok := resolved.(pdfcpu_types.Integer); ok {
					info.Length = int64(n)
				}
			}
		}
	}

	for _, f := range sd.FilterPipeline {
		info.Filters = append(info.Filters, nameText(f.Name))
	}

	return info
}

func buildPropertyEntries(d pdfcpu_types.Dict) []PropertyEntry {
	entries := make([]PropertyEntry, 0, len(d))
	for key, val := range d {
		entries = append(entries, PropertyEntry{
			Key:   "/" + nameText(key),
			Value: valueEntryFromObject(val, binaryStringKey(d, key)),
		})
	}
	slices.SortFunc(entries, func(a, b PropertyEntry) int {
		return cmp.Compare(a.Key, b.Key)
	})
	return entries
}

// buildArrayEntries renders an array's elements. binary is inherited from the
// array's own key: a signature /Cert may hold an array of certificate strings,
// and its elements carry no key of their own.
func buildArrayEntries(arr pdfcpu_types.Array, binary bool) []ValueEntry {
	entries := make([]ValueEntry, 0, len(arr))
	for _, elem := range arr {
		entries = append(entries, valueEntryFromObject(elem, binary))
	}
	return entries
}

// GetAncestorPath returns the sequence of node IDs from the catalog root down
// to nodeID, used by the frontend to expand the tree to a given object.
func (ins *Inspector) GetAncestorPath(tabID, nodeID string) ([]string, error) {
	if nodeID == "" {
		return nil, fmt.Errorf("%w: empty node ID", ErrDocumentNotFound)
	}
	if strings.HasPrefix(nodeID, "error:") {
		return nil, fmt.Errorf("cannot resolve ancestor path for error node %q", nodeID)
	}
	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	// Serialize pdfcpu access for the recursive walk. The recursive helper
	// getAncestorPathDepth calls into pdfcpu (findPathToObject -> Dereference);
	// locking once here covers the whole walk.
	doc.pdfMu.Lock()
	defer doc.pdfMu.Unlock()
	return ins.getAncestorPathDepth(doc, tabID, nodeID, 0)
}

func (ins *Inspector) getAncestorPathDepth(doc *DocumentState, tabID, nodeID string, depth int) ([]string, error) {
	if depth > maxNodeIDDepth {
		return nil, fmt.Errorf("ancestor path nesting too deep (>%d) for %q", maxNodeIDDepth, nodeID)
	}
	if nodeID == "root" {
		return []string{"root"}, nil
	}
	kind, parentID, _ := parseNodeID(nodeID)
	switch kind {
	case "obj":
		var path []string
		err := safeCall(func() error {
			var e error
			path, e = findPathToObject(doc, nodeID)
			return e
		})
		if err != nil {
			return nil, wrapPDFError(err)
		}
		return path, nil
	case "dict", "arr":
		parentPath, err := ins.getAncestorPathDepth(doc, tabID, parentID, depth+1)
		if err != nil {
			return nil, err
		}
		return append(parentPath, nodeID), nil
	default:
		return nil, fmt.Errorf("unknown node ID kind %q", kind)
	}
}

// findPathToObject performs a BFS from the catalog root to locate targetNodeID
// in the PDF object graph, returning the path of node IDs from root to target.
func findPathToObject(doc *DocumentState, targetNodeID string) ([]string, error) {
	type queueEntry struct {
		nodeID string
		obj    pdfcpu_types.Object
		path   []string
		depth  int
	}

	rootDict, err := doc.PDFContext.Catalog()
	if err != nil {
		return nil, fmt.Errorf("failed to get catalog: %w", err)
	}

	visited := map[string]bool{"root": true}
	queue := []queueEntry{{nodeID: "root", obj: rootDict, path: []string{"root"}, depth: 0}}

	// No depth cap: the visited-set already prevents cycles, and a depth guard
	// here would make findPathToObject fail to surface legitimate-but-deep paths
	// in PDFs with page-tree chains over 32 levels.
	for len(queue) > 0 {
		entry := queue[0]
		queue = queue[1:]

		switch v := entry.obj.(type) {
		case pdfcpu_types.Dict:
			for _, val := range v {
				ref, ok := val.(pdfcpu_types.IndirectRef)
				if !ok {
					// Descend into inline dicts/arrays to find nested IndirectRefs
					if isContainer(val) {
						queue = append(queue, queueEntry{
							nodeID: entry.nodeID,
							obj:    val,
							path:   entry.path,
							depth:  entry.depth + 1,
						})
					}
					continue
				}
				childID := fmt.Sprintf("obj:%d:%d", ref.GenerationNumber.Value(), ref.ObjectNumber.Value())
				if childID == targetNodeID {
					return append(entry.path, targetNodeID), nil
				}
				if visited[childID] {
					continue
				}
				visited[childID] = true
				resolved, resolveErr := doc.PDFContext.Dereference(ref)
				if resolveErr != nil || resolved == nil {
					continue
				}
				if isContainer(resolved) {
					queue = append(queue, queueEntry{
						nodeID: childID,
						obj:    resolved,
						path:   append(append([]string{}, entry.path...), childID),
						depth:  entry.depth + 1,
					})
				}
			}
		case pdfcpu_types.Array:
			for _, elem := range v {
				ref, ok := elem.(pdfcpu_types.IndirectRef)
				if !ok {
					// Descend into inline dicts/arrays to find nested IndirectRefs
					if isContainer(elem) {
						queue = append(queue, queueEntry{
							nodeID: entry.nodeID,
							obj:    elem,
							path:   entry.path,
							depth:  entry.depth + 1,
						})
					}
					continue
				}
				childID := fmt.Sprintf("obj:%d:%d", ref.GenerationNumber.Value(), ref.ObjectNumber.Value())
				if childID == targetNodeID {
					return append(entry.path, targetNodeID), nil
				}
				if visited[childID] {
					continue
				}
				visited[childID] = true
				resolved, resolveErr := doc.PDFContext.Dereference(ref)
				if resolveErr != nil || resolved == nil {
					continue
				}
				if isContainer(resolved) {
					queue = append(queue, queueEntry{
						nodeID: childID,
						obj:    resolved,
						path:   append(append([]string{}, entry.path...), childID),
						depth:  entry.depth + 1,
					})
				}
			}
		case pdfcpu_types.StreamDict:
			queue = append(queue, queueEntry{nodeID: entry.nodeID, obj: v.Dict, path: entry.path, depth: entry.depth + 1})
		case pdfcpu_types.ObjectStreamDict:
			queue = append(queue, queueEntry{nodeID: entry.nodeID, obj: v.StreamDict.Dict, path: entry.path, depth: entry.depth + 1})
		case pdfcpu_types.XRefStreamDict:
			queue = append(queue, queueEntry{nodeID: entry.nodeID, obj: v.StreamDict.Dict, path: entry.path, depth: entry.depth + 1})
		}
	}

	return nil, fmt.Errorf("object %s not found in PDF object graph", targetNodeID)
}

func isContainer(obj pdfcpu_types.Object) bool {
	switch obj.(type) {
	case pdfcpu_types.Dict, pdfcpu_types.Array,
		pdfcpu_types.StreamDict, pdfcpu_types.ObjectStreamDict, pdfcpu_types.XRefStreamDict:
		return true
	default:
		return false
	}
}

func objectRefFromNodeID(nodeID string) string {
	if !strings.HasPrefix(nodeID, "obj:") {
		return ""
	}
	kind, genStr, numStr := parseNodeID(nodeID)
	if kind != "obj" {
		return ""
	}
	// genStr is the generation number, numStr is the object number
	return numStr + " " + genStr + " R"
}
