package pdfcore

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Permissions is the /P entry decoded into the eight user access permissions
// of ISO 32000-1 Table 22, with the R2 and R3+ bit rules qpdf uses.
type Permissions struct {
	// Print is bit 3.
	Print bool `json:"print"`
	// Modify is bit 4.
	Modify bool `json:"modify"`
	// Copy is bit 5.
	Copy bool `json:"copy"`
	// Annotate is bit 6.
	Annotate bool `json:"annotate"`
	// FillForms is bit 6 for R2, bit 9 from R3 on.
	FillForms bool `json:"fillForms"`
	// ExtractForAccessibility is bit 5 for R2, bit 10 from R3 on.
	ExtractForAccessibility bool `json:"extractForAccessibility"`
	// Assemble is bit 4 for R2, bit 11 from R3 on.
	Assemble bool `json:"assemble"`
	// PrintHighQuality is bit 3 for R2, bits 3 and 12 from R3 on.
	PrintHighQuality bool `json:"printHighQuality"`
}

// CryptFilter is one entry of the /CF dictionary, with names as written.
type CryptFilter struct {
	// Name is the /CF key.
	Name string `json:"name"`
	// CFM is the /CFM name, empty when absent.
	CFM string `json:"cfm,omitempty"`
	// AuthEvent is the /AuthEvent name, empty when absent.
	AuthEvent string `json:"authEvent,omitempty"`
	// Length is the /Length entry, nil when absent.
	Length *int `json:"length,omitempty"`
}

// EncryptionSummary describes the /Encrypt dictionary of an open document,
// its decoded permissions and how the open authenticated. An unencrypted
// document has only Encrypted false. No password is part of it.
type EncryptionSummary struct {
	// Encrypted is true when the trailer has an /Encrypt entry.
	Encrypted bool `json:"encrypted"`
	// Object is the "N G R" reference of the /Encrypt dictionary.
	Object string `json:"object,omitempty"`
	// Filter is the security handler name, such as Standard.
	Filter string `json:"filter,omitempty"`
	// SubFilter is the /SubFilter name, empty when absent.
	SubFilter string `json:"subFilter,omitempty"`
	// V is the algorithm version.
	V int `json:"v,omitempty"`
	// R is the standard security handler revision.
	R int `json:"r,omitempty"`
	// Length is the key length in bits, nil when absent.
	Length *int `json:"length,omitempty"`
	// CryptFilters lists the /CF entries sorted by name.
	CryptFilters []CryptFilter `json:"cryptFilters,omitempty"`
	// StmF is the /StmF name, empty when absent.
	StmF string `json:"stmF,omitempty"`
	// StrF is the /StrF name, empty when absent.
	StrF string `json:"strF,omitempty"`
	// EFF is the /EFF name, empty when absent.
	EFF string `json:"eff,omitempty"`
	// StreamMethod is the method that encrypts streams.
	StreamMethod string `json:"streamMethod,omitempty"`
	// StringMethod is the method that encrypts strings.
	StringMethod string `json:"stringMethod,omitempty"`
	// FileMethod is the method that encrypts embedded files.
	FileMethod string `json:"fileMethod,omitempty"`
	// EncryptMetadata is /EncryptMetadata, true when absent.
	EncryptMetadata *bool `json:"encryptMetadata,omitempty"`
	// P is /P as a signed 32-bit value, nil when it cannot be read.
	P *int32 `json:"p,omitempty"`
	// Permissions is P decoded for R, nil when P is nil.
	Permissions *Permissions `json:"permissions,omitempty"`
	// AuthenticatedAs is AuthenticatedAsUser or AuthenticatedAsOwner.
	AuthenticatedAs string `json:"authenticatedAs,omitempty"`
	// EmptyPassword is true when the empty password opened the file.
	EmptyPassword *bool `json:"emptyPassword,omitempty"`
	// Warning is a non-fatal note about an entry that could not be read.
	Warning string `json:"warning,omitempty"`
}

// normalizeP returns /P as a signed 32-bit value. A value written unsigned
// (2^31 to 2^32-1) is folded to its signed form; ok is false outside the
// signed and unsigned 32-bit ranges.
func normalizeP(v int64) (int32, bool) {
	switch {
	case v >= math.MinInt32 && v <= math.MaxInt32:
		return int32(v), true
	case v > math.MaxInt32 && v <= math.MaxUint32:
		return int32(uint32(v)), true
	}
	return 0, false
}

// decodePermissions decodes p for revision r. Bit n, numbered from 1, is
// p & (1 << (n-1)). R2 uses the R2 rules, any other revision the R3+ rules.
func decodePermissions(p int32, r int) Permissions {
	bit := func(n int) bool { return uint32(p)&(1<<(n-1)) != 0 }
	perms := Permissions{
		Print:    bit(3),
		Modify:   bit(4),
		Copy:     bit(5),
		Annotate: bit(6),
	}
	if r == 2 {
		perms.FillForms = bit(6)
		perms.ExtractForAccessibility = bit(5)
		perms.Assemble = bit(4)
		perms.PrintHighQuality = bit(3)
	} else {
		perms.FillForms = bit(9)
		perms.ExtractForAccessibility = bit(10)
		perms.Assemble = bit(11)
		perms.PrintHighQuality = bit(3) && bit(12)
	}
	return perms
}

// directName returns the name stored under key in d, or "" when it is absent
// or not a name.
func directName(d pdfcpu_types.Dict, key string) string {
	if n, ok := d[key].(pdfcpu_types.Name); ok {
		return n.Value()
	}
	return ""
}

// directInt returns the integer stored under key in d, or nil when it is
// absent or not an integer.
func directInt(d pdfcpu_types.Dict, key string) *int {
	if i, ok := d[key].(pdfcpu_types.Integer); ok {
		v := i.Value()
		return &v
	}
	return nil
}

// effectiveMethods returns the methods that encrypt streams, strings and
// embedded files for an /Encrypt dictionary of version v whose values are
// direct. V1-V3 use RC4 throughout. From V4 on each is the /CFM of the crypt
// filter named by /StmF, /StrF and /EFF: Identity for the Identity name or an
// absent entry (an absent /EFF uses the /StmF name), RC4 for V2, None for an
// absent /CFM, and any other /CFM as written. A name with no /CF entry is
// reported as "unknown filter <name>", and a /StmF, /StrF, /EFF or /CFM that
// is not a name as "unknown".
func effectiveMethods(encrypt pdfcpu_types.Dict, v int) (stream, str, file string) {
	if v < 4 {
		return "RC4", "RC4", "RC4"
	}
	cf, _ := encrypt["CF"].(pdfcpu_types.Dict)
	// filterName returns the name under key, "" when absent, and ok false when
	// the entry is present but not a name.
	filterName := func(key string) (name string, ok bool) {
		obj := encrypt[key]
		if obj == nil {
			return "", true
		}
		n, ok := obj.(pdfcpu_types.Name)
		return n.Value(), ok
	}
	method := func(name string, ok bool) string {
		if !ok {
			return "unknown"
		}
		if name == "" || name == "Identity" {
			return "Identity"
		}
		entry, ok := cf[name].(pdfcpu_types.Dict)
		if !ok {
			return "unknown filter " + nameText(name)
		}
		if cfm := entry["CFM"]; cfm != nil {
			if _, isName := cfm.(pdfcpu_types.Name); !isName {
				return "unknown"
			}
		}
		switch cfm := directName(entry, "CFM"); cfm {
		case "":
			return "None"
		case "V2":
			return "RC4"
		default:
			return nameText(cfm)
		}
	}
	stmF, stmOK := filterName("StmF")
	eff, effOK := filterName("EFF")
	if eff == "" && effOK {
		eff, effOK = stmF, stmOK
	}
	return method(stmF, stmOK), method(filterName("StrF")), method(eff, effOK)
}

// directDict returns obj, dereferenced, as a dictionary whose top-level
// values are dereferenced once. A value whose reference resolves to nothing
// keeps its IndirectRef so the caller can report it. It returns nil when obj
// is not a dictionary. Caller must hold doc.pdfMu.
func directDict(doc *DocumentState, obj pdfcpu_types.Object) pdfcpu_types.Dict {
	if ref, ok := obj.(pdfcpu_types.IndirectRef); ok {
		var err error
		obj, err = doc.PDFContext.Dereference(ref)
		if err != nil {
			return nil
		}
	}
	d, ok := obj.(pdfcpu_types.Dict)
	if !ok {
		return nil
	}
	out := make(pdfcpu_types.Dict, len(d))
	for k := range d {
		out[k] = derefDictEntry(doc, d, k)
		if out[k] == nil {
			out[k] = d[k]
		}
	}
	return out
}

// GetEncryptionSummary returns the /Encrypt dictionary of the document in
// tabID as written, its decoded permissions and the role the open
// authenticated as. An unencrypted document gives a summary with only
// Encrypted false.
func (ins *Inspector) GetEncryptionSummary(tabID string) (*EncryptionSummary, error) {
	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	doc.pdfMu.Lock()
	encrypted := doc.PDFContext.XRefTable.Encrypt != nil
	doc.pdfMu.Unlock()
	if !encrypted {
		// pdfcpu reads /Encrypt only as an indirect reference, so a direct
		// dictionary leaves the file opened but not decrypted. The file read
		// runs outside pdfMu.
		direct, err := directEncryptInFile(doc)
		if err != nil {
			return nil, err
		}
		if direct {
			return nil, fmt.Errorf("%w: the trailer /Encrypt is a direct dictionary, which pdfcpu does not decrypt", ErrUnsupportedEncryption)
		}
		return &EncryptionSummary{}, nil
	}

	doc.pdfMu.Lock()
	defer doc.pdfMu.Unlock()
	xrt := doc.PDFContext.XRefTable
	s := &EncryptionSummary{
		Encrypted:       true,
		Object:          refString(*xrt.Encrypt),
		AuthenticatedAs: doc.role,
	}
	empty := doc.credentials.emptyPassword()
	s.EmptyPassword = &empty

	err = safeCall(func() error {
		raw, err := xrt.EncryptDict()
		if err != nil {
			return err
		}
		fillEncryptionSummary(s, directDict(doc, raw), doc)
		return nil
	})
	if err != nil {
		return nil, wrapPDFError(err)
	}
	return s, nil
}

// pdfSpace matches PDF white space and comments between tokens.
const pdfSpace = `(?:[\x00\t\n\f\r ]|%[^\r\n]*)*`

var (
	// directEncryptKey matches an /Encrypt key, #-escapes allowed, followed
	// by a dictionary.
	directEncryptKey = regexp.MustCompile(pdfName("Encrypt") + pdfSpace + `<<`)
	// sectionOffsetKey matches a /Prev or /XRefStm key and its offset.
	sectionOffsetKey = regexp.MustCompile(`(?:` + pdfName("Prev") + `|` + pdfName("XRefStm") + `)` + pdfSpace + `(\d{1,19})`)
	// lastStartxref matches the startxref keyword and its offset.
	lastStartxref = regexp.MustCompile(`startxref` + pdfSpace + `(\d{1,19})`)
	// xrefStreamStart matches the "N G obj" header of a cross-reference stream.
	xrefStreamStart = regexp.MustCompile(`^` + pdfSpace + `\d+` + pdfSpace + `\d+` + pdfSpace + `obj`)
	// classicXrefStart matches the xref keyword of a cross-reference table.
	classicXrefStart = regexp.MustCompile(`^` + pdfSpace + `xref`)
)

// maxXrefSections bounds the sections directEncryptInFile visits.
const maxXrefSections = 1024

// sectionDictWindow is how many bytes of a trailer or cross-reference
// stream dictionary directEncryptInFile reads.
const sectionDictWindow = 64 << 10

// xrefWalkBudget bounds the bytes directEncryptInFile reads over the whole
// walk, so a crafted chain cannot make it read the file many times over.
const xrefWalkBudget = 64 << 20

// directEncryptInFile reports whether a trailer or cross-reference stream
// dictionary of the file behind doc holds /Encrypt as a direct dictionary.
// It follows the last startxref and each section's /Prev and /XRefStm, so
// bytes in streams, strings or attached files are never matched. Every
// offset is shifted by the offset of the %PDF- header. pdfcpu shifts only
// startxref, so with bytes before the header it misses the older sections
// and falls back to its repair scan, which still reads them. A file that
// cannot be read, whose chain breaks (no startxref, an offset outside the
// file, or a section that is neither a table nor a stream), or that uses up
// the read budget reports false. A file that changed since the open, or that
// another process holds, returns ErrFileChanged or ErrFileBusy.
func directEncryptInFile(doc *DocumentState) (bool, error) {
	f, err := openVerified(doc.FilePath, doc.fingerprint)
	if errors.Is(err, ErrFileChanged) || errors.Is(err, ErrFileBusy) {
		return false, err
	}
	if err != nil {
		return false, nil
	}
	defer func() { _ = f.Close() }()

	w := &xrefWalk{f: f, size: doc.FileSize, budget: xrefWalkBudget}
	header := max(0, w.indexFrom(0, []byte("%PDF-")))
	start := w.lastStartxref()
	if start < 0 {
		return false, nil
	}
	queue := []int64{start + header}
	queued := map[int64]bool{queue[0]: true}
	for len(queue) > 0 && w.budget > 0 {
		off := queue[0]
		queue = queue[1:]
		if off < 0 || off >= w.size {
			continue
		}
		dict := w.sectionDict(off)
		if directEncryptKey.Match(dict) {
			return true, nil
		}
		for _, sm := range sectionOffsetKey.FindAllSubmatch(dict, -1) {
			next := parseOffset(sm[1])
			if next >= 0 {
				next += header
			}
			if !queued[next] && len(queued) < maxXrefSections {
				queued[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false, nil
}

// xrefWalk reads a file for directEncryptInFile within a byte budget.
type xrefWalk struct {
	f      io.ReaderAt
	size   int64
	budget int64
}

// read returns up to n bytes from off, fewer when the budget runs low; a
// short or failed read returns what was read.
func (w *xrefWalk) read(off int64, n int) []byte {
	n = int(min(int64(n), w.budget))
	if n <= 0 {
		return nil
	}
	b := make([]byte, n)
	got, _ := w.f.ReadAt(b, off)
	w.budget -= int64(got)
	return b[:got]
}

// lastStartxref returns the offset written after the last startxref keyword,
// searching back from the end of the file as pdfcpu does, or -1 when none is
// found within the file or the budget.
func (w *xrefWalk) lastStartxref() int64 {
	const step = 64 << 10
	// Each window reaches past its step so a keyword and its offset that
	// straddle a step boundary are still read whole.
	const overlap = 64
	for end := w.size; end > 0 && w.budget > 0; end -= step {
		pos := max(0, end-step)
		b := w.read(pos, int(min(end-pos+overlap, w.size-pos)))
		if m := lastStartxref.FindAllSubmatch(b, -1); len(m) > 0 {
			return parseOffset(m[len(m)-1][1])
		}
	}
	return -1
}

// sectionDict returns the dictionary of the cross-reference section at off,
// with strings and comments blanked: the dictionary after the trailer
// keyword for a table, or after obj for a stream. It returns nil when off
// starts neither or the dictionary does not close within the window.
func (w *xrefWalk) sectionDict(off int64) []byte {
	head := w.read(off, sectionDictWindow)
	switch {
	case xrefStreamStart.Match(head):
		start := bytes.Index(head, []byte("obj")) + len("obj")
		return closedDict(head[start:])
	case classicXrefStart.Match(head):
		kw := int64(bytes.Index(head, []byte("trailer")))
		if kw >= 0 {
			kw += off
		} else if int64(len(head)) == sectionDictWindow {
			kw = w.indexFrom(off+int64(len(head))-int64(len("trailer")), []byte("trailer"))
		}
		if kw < 0 {
			return nil
		}
		return closedDict(w.read(kw+int64(len("trailer")), sectionDictWindow))
	}
	return nil
}

// indexFrom returns the file offset of the first sep at or after off, or -1
// when the file or the budget ends first.
func (w *xrefWalk) indexFrom(off int64, sep []byte) int64 {
	const chunk = 64 << 10
	for pos := off; pos < w.size; pos += chunk - int64(len(sep)) {
		b := w.read(pos, chunk)
		if i := bytes.Index(b, sep); i >= 0 {
			return pos + int64(i)
		}
		if len(b) < chunk {
			break
		}
	}
	return -1
}

// closedDict returns the dictionary that opens at the first << of b, up to
// its balanced >>, with the bytes of literal strings, hex strings, comments
// and the contents of nested dictionaries replaced by spaces, so only its own
// keys can be matched. A nested dictionary keeps its outer << and >>. It
// returns nil when b holds no << or the dictionary does not close within b.
func closedDict(b []byte) []byte {
	start := bytes.Index(b, []byte("<<"))
	if start < 0 {
		return nil
	}
	out := append([]byte(nil), b[start:]...)
	depth := 0
	for i := 0; i < len(out); i++ {
		switch c := out[i]; {
		case c == '%':
			for ; i < len(out) && out[i] != '\r' && out[i] != '\n'; i++ {
				out[i] = ' '
			}
		case c == '(':
			// Literal string: balanced parentheses, a backslash escapes the
			// next byte.
			nest := 0
			for ; i < len(out); i++ {
				ch := out[i]
				out[i] = ' '
				if ch == '\\' {
					if i+1 < len(out) {
						i++
						out[i] = ' '
					}
					continue
				}
				if ch == '(' {
					nest++
				} else if ch == ')' {
					nest--
					if nest == 0 {
						break
					}
				}
			}
		case c == '<' && i+1 < len(out) && out[i+1] == '<':
			depth++
			if depth > 2 {
				out[i], out[i+1] = ' ', ' '
			}
			i++
		case c == '<':
			for ; i < len(out) && out[i] != '>'; i++ {
				out[i] = ' '
			}
			if i < len(out) {
				out[i] = ' '
			}
		case c == '>' && i+1 < len(out) && out[i+1] == '>':
			if depth > 2 {
				out[i], out[i+1] = ' ', ' '
			}
			depth--
			i++
			if depth == 0 {
				return out[:i+1]
			}
		case depth > 1:
			out[i] = ' '
		}
	}
	return nil
}

// parseOffset parses the decimal digits of a file offset, -1 on overflow.
func parseOffset(b []byte) int64 {
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		return -1
	}
	return n
}

// fillEncryptionSummary fills s from enc, whose top-level values are direct
// apart from references that resolve to nothing. An entry present with the
// wrong type, or whose reference resolves to nothing, is left empty and named
// in s.Warning. Caller must hold doc.pdfMu and run inside safeCall.
func fillEncryptionSummary(s *EncryptionSummary, enc pdfcpu_types.Dict, doc *DocumentState) {
	var warnings []string
	dangling := func(d pdfcpu_types.Dict, where, key string) bool {
		ref, ok := d[key].(pdfcpu_types.IndirectRef)
		if ok {
			warnings = append(warnings, fmt.Sprintf("%s/%s %s does not resolve", where, key, refString(ref)))
		}
		return ok
	}
	name := func(d pdfcpu_types.Dict, where, key string) string {
		if d[key] == nil || dangling(d, where, key) {
			return ""
		}
		if n, ok := d[key].(pdfcpu_types.Name); ok {
			return nameText(n.Value())
		}
		warnings = append(warnings, fmt.Sprintf("%s/%s is not a name", where, key))
		return ""
	}
	integer := func(d pdfcpu_types.Dict, where, key string) *int {
		if d[key] == nil || dangling(d, where, key) {
			return nil
		}
		if i := directInt(d, key); i != nil {
			return i
		}
		warnings = append(warnings, fmt.Sprintf("%s/%s is not an integer", where, key))
		return nil
	}
	s.Filter = name(enc, "", "Filter")
	s.SubFilter = name(enc, "", "SubFilter")
	if v := integer(enc, "", "V"); v != nil {
		s.V = *v
	}
	if r := integer(enc, "", "R"); r != nil {
		s.R = *r
	}
	s.Length = integer(enc, "", "Length")
	s.StmF = name(enc, "", "StmF")
	s.StrF = name(enc, "", "StrF")
	s.EFF = name(enc, "", "EFF")

	if cfObj, ok := enc["CF"]; ok && cfObj != nil && !dangling(enc, "", "CF") {
		cf := directDict(doc, cfObj)
		if cf == nil {
			warnings = append(warnings, "/CF is not a dictionary")
		}
		for _, cfName := range slices.Sorted(maps.Keys(cf)) {
			if ref, isRef := cf[cfName].(pdfcpu_types.IndirectRef); isRef {
				warnings = append(warnings, fmt.Sprintf("/CF entry %s %s does not resolve", nameText(cfName), refString(ref)))
				delete(cf, cfName)
				continue
			}
			entry := directDict(doc, cf[cfName])
			if entry == nil {
				warnings = append(warnings, fmt.Sprintf("/CF entry %s is not a dictionary", nameText(cfName)))
				delete(cf, cfName)
				continue
			}
			cf[cfName] = entry
			where := "/CF entry " + nameText(cfName) + " "
			s.CryptFilters = append(s.CryptFilters, CryptFilter{
				Name:      nameText(cfName),
				CFM:       name(entry, where, "CFM"),
				AuthEvent: name(entry, where, "AuthEvent"),
				Length:    integer(entry, where, "Length"),
			})
		}
		enc["CF"] = cf
	}
	s.StreamMethod, s.StringMethod, s.FileMethod = effectiveMethods(enc, s.V)

	emd := true
	if v, ok := enc["EncryptMetadata"]; ok && v != nil && !dangling(enc, "", "EncryptMetadata") {
		if b, isBool := v.(pdfcpu_types.Boolean); isBool {
			emd = b.Value()
		} else {
			warnings = append(warnings, "/EncryptMetadata is not a boolean")
		}
	}
	s.EncryptMetadata = &emd

	switch p := directInt(enc, "P"); {
	case dangling(enc, "", "P"):
	case p == nil:
		warnings = append(warnings, "/P is missing or not an integer")
	default:
		if np, ok := normalizeP(int64(*p)); !ok {
			warnings = append(warnings, fmt.Sprintf("/P %d is outside the 32-bit range", *p))
		} else {
			perms := decodePermissions(np, s.R)
			s.P, s.Permissions = &np, &perms
		}
	}
	s.Warning = strings.Join(warnings, "; ")
}
