package pdfcore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	pdfcpu_api "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// The syntax profile re-reads every in-use object with pdfcpu's strict parser
// on a separate parse of the file and reports objects pdfcpu cannot parse,
// reads only by skipping or replacing part of them, reads as null, or finds
// under another object's header, and cross-reference entries pdfcpu reads
// around.

const syntaxProfile = "syntax"

var syntaxRuleIDs = []string{"object-unreadable", "object-syntax", "object-header", "object-null", "xref-entry"}

const (
	syntaxSyntaxSuffix = "); the relaxed reading pdfdebug shows skips or replaces part of it"
	syntaxUnreadSuffix = ") and shows it as null"
	syntaxNullSuffix   = " reads as null: it is empty, written as null, or holds tokens pdfcpu reads as null"
)

func syntaxFixturePath(t *testing.T, name string) string {
	t.Helper()
	return filepath.Join(testdataDir(t), "object-syntax", name)
}

// validateSyntaxAt opens path under tabID and runs the syntax profile.
func validateSyntaxAt(t *testing.T, path, tabID string) (*ValidationResult, *Inspector) {
	t.Helper()
	ins := NewInspector()
	if _, err := ins.Open(tabID, path); err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	t.Cleanup(func() { _ = ins.Close(tabID) })
	res, err := ins.Validate(tabID, syntaxProfile)
	if err != nil {
		t.Fatalf("Validate(%s, syntax): %v", filepath.Base(path), err)
	}
	return res, ins
}

// validateSyntaxBytes writes pdf to a temp file, opens it and runs the syntax
// profile.
func validateSyntaxBytes(t *testing.T, tabID string, pdf []byte) *ValidationResult {
	t.Helper()
	ins, _ := openParsedFile(t, tabID, pdf)
	res, err := ins.Validate(tabID, syntaxProfile)
	if err != nil {
		t.Fatalf("Validate(syntax): %v", err)
	}
	return res
}

// assertSyntaxRulesEvaluated checks the five rules in registry order, each
// evaluated.
func assertSyntaxRulesEvaluated(t *testing.T, res *ValidationResult) {
	t.Helper()
	var ids []string
	for _, r := range res.Rules {
		ids = append(ids, r.RuleID)
		if !r.Evaluated {
			t.Errorf("rule %q not evaluated: %+v", r.RuleID, r)
		}
	}
	if !slices.Equal(ids, syntaxRuleIDs) {
		t.Errorf("rules = %v, want %v", ids, syntaxRuleIDs)
	}
	if res.Profile != syntaxProfile {
		t.Errorf("profile = %q, want syntax", res.Profile)
	}
}

// assertSyntaxClean checks a result with every rule evaluated and no problem.
func assertSyntaxClean(t *testing.T, res *ValidationResult) {
	t.Helper()
	assertSyntaxRulesEvaluated(t, res)
	if len(res.Problems) != 0 {
		t.Errorf("problems = %+v, want none", res.Problems)
	}
}

// syntaxDoc lays out catalog 1, pages 2 and page 3 with extra objects.
func syntaxDoc(extra ...rawObj) []byte {
	objs := []rawObj{
		{1, "<< /Type /Catalog /Pages 2 0 R >>"},
		{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
	}
	return rawPDF(append(objs, extra...)...)
}

// rawObjOffset returns the byte offset of "n 0 obj" in b.
func rawObjOffset(t *testing.T, b []byte, n int) int {
	t.Helper()
	i := bytes.Index(b, fmt.Appendf(nil, "\n%d 0 obj\n", n))
	if i < 0 {
		t.Fatalf("fixture: no object %d", n)
	}
	return i + 1
}

// repointEntry rewrites the in-use xref row holding offset from to offset to.
func repointEntry(t *testing.T, b []byte, from, to int) []byte {
	t.Helper()
	old := fmt.Appendf(nil, "%010d 00000 n", from)
	if bytes.Count(b, old) != 1 {
		t.Fatalf("fixture: xref row %q is not unique", old)
	}
	return bytes.Replace(b, old, fmt.Appendf(nil, "%010d 00000 n", to), 1)
}

// noticesOf parses pdf the way Open does and returns pdfcpu's report notices.
func noticesOf(t *testing.T, pdf []byte) []pdfcpu_model.ValidationNotice {
	t.Helper()
	ctx, err := pdfcpu_api.ReadContext(context.Background(), bytes.NewReader(pdf), pdfcpu_model.NewStatelessConfiguration())
	if err != nil {
		t.Fatalf("fixture: ReadContext: %v", err)
	}
	return ctx.ValidationReport().Notices()
}

// displayedOffset returns the offset dump xref shows for objNr.
func displayedOffset(t *testing.T, ins *Inspector, tabID string, objNr int) int64 {
	t.Helper()
	tbl, err := ins.GetXRefTable(tabID)
	if err != nil {
		t.Fatalf("GetXRefTable: %v", err)
	}
	for _, e := range tbl.Entries {
		if e.ObjNum == objNr && e.Status == "in-use" {
			return e.Offset
		}
	}
	t.Fatalf("object %d is not an in-use xref entry", objNr)
	return 0
}

func assertASCIIMessages(t *testing.T, res *ValidationResult) {
	t.Helper()
	for _, p := range res.Problems {
		for i := 0; i < len(p.Message); i++ {
			if p.Message[i] > 0x7e || (p.Message[i] < 0x20 && p.Message[i] != '\t') {
				t.Errorf("message of %s has byte 0x%02x at %d: %q", p.RuleID, p.Message[i], i, p.Message)
				break
			}
		}
	}
}

// assertFindingMessage checks prefix and suffix of a message and that the
// text pdfcpu gave as the reason holds reason.
func assertFindingMessage(t *testing.T, p Problem, prefix, reason, suffix string) {
	t.Helper()
	if !strings.HasPrefix(p.Message, prefix) || !strings.HasSuffix(p.Message, suffix) {
		t.Errorf("%s message = %q\nwant prefix %q and suffix %q", p.RuleID, p.Message, prefix, suffix)
		return
	}
	if inner := p.Message[len(prefix) : len(p.Message)-len(suffix)]; !strings.Contains(inner, reason) {
		t.Errorf("%s reason = %q, want it to contain %q", p.RuleID, inner, reason)
	}
}

func TestSyntaxProfile_IsListedAfterPdfcpu(t *testing.T) {
	want := []string{ProfilePDFA1B, ProfilePDFUA1Structural, "pdfua-2-structural", ProfilePdfcpu, "syntax"}
	if !slices.Equal(ValidProfiles, want) {
		t.Errorf("ValidProfiles = %v, want %v", ValidProfiles, want)
	}
}

func TestSyntaxProfile_RulesSeveritiesAndSpecRefs(t *testing.T) {
	want := []struct{ id, severity, specRef string }{
		{"object-unreadable", "error", "ISO 32000-1:2008, 7.3, 7.3.10"},
		{"object-syntax", "error", "ISO 32000-1:2008, 7.3.7"},
		{"object-header", "error", "ISO 32000-1:2008, 7.3.10, 7.5.4"},
		{"object-null", "warning", "ISO 32000-1:2008, 7.3.9, 7.3.10"},
		{"xref-entry", "warning", "ISO 32000-1:2008, 7.5.4"},
	}
	rules := ProfileRules(syntaxProfile)
	if len(rules) != len(want) {
		t.Fatalf("syntax rules = %+v, want %d rules", rules, len(want))
	}
	for i, w := range want {
		r := rules[i]
		if r.RuleID != w.id || r.Severity != w.severity || r.SpecRef != w.specRef {
			t.Errorf("rule %d = %s / %s / %q, want %s / %s / %q", i, r.RuleID, r.Severity, r.SpecRef, w.id, w.severity, w.specRef)
		}
		assertHonestText(t, "checks for "+r.RuleID, r.Checks)
	}
}

// Each checks phrase names its coverage bound: object-stream members and
// comment-only bodies for object-unreadable, the two strict-only faults for
// object-syntax, object streams having no header for object-header, the
// empty body for object-null, and the two entries pdfcpu reads around plus
// the undetected table rebuild for xref-entry.
func TestSyntaxProfile_ChecksNameTheirCoverageBound(t *testing.T) {
	want := map[string][]string{
		"object-unreadable": {"object stream", "comment", "null"},
		"object-syntax":     {"object stream", "not a name", "duplicate key", "strict"},
		"object-header":     {"header", "object streams", "not checked"},
		"object-null":       {"null", "empty"},
		"xref-entry":        {"offset 0", "startxref", "scanning", "not detected"},
	}
	got := map[string]string{}
	for _, r := range ProfileRules(syntaxProfile) {
		got[r.RuleID] = strings.ToLower(r.Checks)
	}
	for id, phrases := range want {
		checks, ok := got[id]
		if !ok {
			t.Errorf("rule %s missing from the syntax profile", id)
			continue
		}
		for _, p := range phrases {
			if !strings.Contains(checks, p) {
				t.Errorf("checks of %s must mention %q: %q", id, p, checks)
			}
		}
	}
}

func TestSyntaxProfile_StandardAndScope(t *testing.T) {
	if got, want := ProfileStandard(syntaxProfile), "pdfcpu object parser (strict mode)"; got != want {
		t.Errorf("ProfileStandard(syntax) = %q, want %q", got, want)
	}
	scope := ProfileScope(syntaxProfile)
	low := strings.ToLower(scope)
	for _, want := range []string{
		"subset", "strict parser", "separate parse", "object streams", "object header",
		"stream data", "content streams", "rebuilt by scanning", "whole objects", "not a conformance check",
	} {
		if !strings.Contains(low, want) {
			t.Errorf("syntax scope must mention %q: %q", want, scope)
		}
	}
	assertHonestText(t, "syntax scope", scope)
}

// Every testdata file outside object-syntax that opens, encrypted ones with
// their password, gets every rule evaluated and no finding: the R5/R6
// /Encrypt dictionaries, the AES file's cross-reference stream and the
// object streams of xref-stream-checksum.pdf included.
func TestSyntaxCheck_CleanFixturesHaveNoFinding(t *testing.T) {
	root := testdataDir(t)
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "object-syntax" {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".pdf") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"minimal.pdf", "xref-stream-checksum.pdf", "encryption/aes-256-r6-owner-only.pdf", "encryption-xref-stream/aes-128-xref-stream.pdf"} {
		if !slices.Contains(files, filepath.Join(root, filepath.FromSlash(want))) {
			t.Fatalf("fixture %s missing from the clean set", want)
		}
	}
	for i, path := range files {
		rel, _ := filepath.Rel(root, path)
		t.Run(filepath.ToSlash(rel), func(t *testing.T) {
			ins := NewInspector()
			tabID := fmt.Sprintf("clean-%d", i)
			_, err := ins.Open(tabID, path)
			for _, pw := range []string{"userpw", "testpass"} {
				if !errors.Is(err, ErrEncryptedPDF) && !errors.Is(err, ErrWrongPassword) {
					break
				}
				_, err = ins.OpenWithPassword(tabID, path, pw)
			}
			if err != nil {
				if filepath.Base(path) == "malformed.pdf" {
					return
				}
				t.Skipf("does not open: %v", err)
			}
			t.Cleanup(func() { _ = ins.Close(tabID) })
			res, err := ins.Validate(tabID, syntaxProfile)
			if err != nil {
				t.Fatalf("Validate(syntax): %v", err)
			}
			assertSyntaxClean(t, res)
		})
	}
}

// want is one finding of a fault fixture: its rule, the object it names (0
// for a document-level finding) and its location text when the object is in
// an object stream ("" for an object at a table offset).
type syntaxWant struct {
	rule   string
	objNr  int
	stream string
	reason string
}

func TestSyntaxCheck_FaultFixturesTripTheirRule(t *testing.T) {
	cases := []struct {
		file             string
		want             []syntaxWant
		errors, warnings int
	}{
		{"missing-dict-value.pdf", []syntaxWant{
			{rule: "object-unreadable", objNr: 7, reason: "unterminated dictionary"},
			{rule: "object-syntax", objNr: 5, reason: "corrupt dictionary key"},
			{rule: "object-syntax", objNr: 6, reason: "corrupt dictionary key"},
		}, 3, 0},
		{"duplicate-key.pdf", []syntaxWant{
			{rule: "object-syntax", objNr: 5, reason: `duplicate key: "Rect"`},
		}, 1, 0},
		{"unterminated.pdf", []syntaxWant{
			{rule: "object-unreadable", objNr: 5, reason: "unterminated dictionary"},
			{rule: "object-unreadable", objNr: 6, reason: "unterminated array"},
		}, 2, 0},
		{"null-objects.pdf", []syntaxWant{
			{rule: "object-null", objNr: 5},
			{rule: "object-null", objNr: 6},
			{rule: "object-null", objNr: 7},
		}, 0, 3},
		{"header-mismatch.pdf", []syntaxWant{{rule: "object-header", objNr: 5}}, 1, 0},
		{"shifted-offsets.pdf", []syntaxWant{{rule: "xref-entry"}}, 0, 1},
		{"offset-zero-entry.pdf", []syntaxWant{{rule: "xref-entry"}}, 0, 1},
		{"objstm-broken-object.pdf", []syntaxWant{
			{rule: "object-unreadable", objNr: 6, stream: "in object stream 4 at index 1", reason: "unterminated dictionary"},
		}, 1, 0},
		{"objstm-non-name-key.pdf", []syntaxWant{
			{rule: "object-syntax", objNr: 6, stream: "in object stream 4 at index 1", reason: "corrupt dictionary key"},
		}, 1, 0},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			tabID := "syntax-" + c.file
			res, ins := validateSyntaxAt(t, syntaxFixturePath(t, c.file), tabID)
			assertSyntaxRulesEvaluated(t, res)
			assertASCIIMessages(t, res)
			if len(res.Problems) != len(c.want) {
				t.Fatalf("problems = %+v, want %d", res.Problems, len(c.want))
			}
			for i, w := range c.want {
				p := res.Problems[i]
				if p.RuleID != w.rule {
					t.Errorf("problem %d rule = %s, want %s (%+v)", i, p.RuleID, w.rule, p)
					continue
				}
				if p.Profile != syntaxProfile {
					t.Errorf("problem %d profile = %q, want syntax", i, p.Profile)
				}
				wantRef, wantNode := "", ""
				if w.objNr > 0 {
					wantRef, wantNode = fmt.Sprintf("%d 0 R", w.objNr), fmt.Sprintf("obj:0:%d", w.objNr)
				}
				if p.ObjRef != wantRef || p.ObjNodeID != wantNode {
					t.Errorf("problem %d object = %q / %q, want %q / %q", i, p.ObjRef, p.ObjNodeID, wantRef, wantNode)
				}
				loc := ""
				if w.objNr > 0 {
					if w.stream != "" {
						loc = fmt.Sprintf("object %d 0 %s", w.objNr, w.stream)
					} else {
						loc = fmt.Sprintf("object %d 0 at offset %d", w.objNr, displayedOffset(t, ins, tabID, w.objNr))
					}
				}
				switch w.rule {
				case "object-unreadable":
					assertFindingMessage(t, p, loc+": pdfcpu cannot parse it (", w.reason, syntaxUnreadSuffix)
				case "object-syntax":
					assertFindingMessage(t, p, loc+": pdfcpu's strict parser rejects it (", w.reason, syntaxSyntaxSuffix)
				case "object-null":
					if p.Message != loc+syntaxNullSuffix {
						t.Errorf("object-null message = %q, want %q", p.Message, loc+syntaxNullSuffix)
					}
				case "object-header":
					want := loc + ": the object header there names 4 0"
					if p.Message != want {
						t.Errorf("object-header message = %q, want %q", p.Message, want)
					}
				}
			}
			if res.Summary.Errors != c.errors || res.Summary.Warnings != c.warnings || res.Summary.Info != 0 {
				t.Errorf("summary = %+v, want %d errors, %d warnings, 0 info", res.Summary, c.errors, c.warnings)
			}
		})
	}
}

// The header-mismatch fixture points entry 5 at object 4's header, so the
// printed offset of object 5 is object 4's.
func TestSyntaxCheck_HeaderMismatchOffsetIsTheTableOffset(t *testing.T) {
	res, ins := validateSyntaxAt(t, syntaxFixturePath(t, "header-mismatch.pdf"), "syntax-header-offset")
	if off4, off5 := displayedOffset(t, ins, "syntax-header-offset", 4), displayedOffset(t, ins, "syntax-header-offset", 5); off4 != off5 {
		t.Fatalf("fixture: entries 4 and 5 at %d and %d, want the same offset", off4, off5)
	}
	if len(res.Problems) != 1 || res.Problems[0].RuleID != "object-header" {
		t.Fatalf("problems = %+v, want one object-header finding", res.Problems)
	}
	if want := fmt.Sprintf("object 5 0 at offset %d: ", displayedOffset(t, ins, "syntax-header-offset", 4)); !strings.HasPrefix(res.Problems[0].Message, want) {
		t.Errorf("message = %q, want it to start with %q", res.Problems[0].Message, want)
	}
}

func TestSyntaxCheck_OffsetZeroEntryIsOneDocumentLevelXrefEntry(t *testing.T) {
	res, _ := validateSyntaxAt(t, syntaxFixturePath(t, "offset-zero-entry.pdf"), "syntax-offset-zero")
	if len(res.Problems) != 1 {
		t.Fatalf("problems = %+v, want one", res.Problems)
	}
	if want := "object 5: in-use xref entry has offset 0; pdfcpu skips it"; res.Problems[0].Message != want {
		t.Errorf("message = %q, want %q", res.Problems[0].Message, want)
	}
}

// shifted-offsets.pdf has "%x\n" after its header line, so startxref lands 3
// bytes short of the xref keyword. pdfcpu's RepairOffset is 2 there, object 1
// still parses at its table offset (the comment is skipped), and objects 2, 3
// and 4 parse only 2 bytes further on. The message gives RepairOffset as the
// distance pdfcpu read past the table offsets, not as where startxref points.
func TestSyntaxCheck_ShiftedOffsetsNameRepairOffsetAndCount(t *testing.T) {
	b, err := os.ReadFile(syntaxFixturePath(t, "shifted-offsets.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`startxref\n(\d+)\n`).FindSubmatch(b)
	if m == nil {
		t.Fatal("fixture: no startxref")
	}
	if sx, _ := strconv.Atoi(string(m[1])); bytes.Index(b, []byte("\nxref\n"))+1-sx != 3 {
		t.Fatalf("fixture: startxref %d is not 3 bytes short of the xref keyword", sx)
	}
	res, _ := validateSyntaxAt(t, syntaxFixturePath(t, "shifted-offsets.pdf"), "syntax-shifted")
	if len(res.Problems) != 1 {
		t.Fatalf("problems = %+v, want one", res.Problems)
	}
	want := "startxref lands before the cross-reference section; pdfcpu read 3 objects 2 bytes past their table offsets"
	if p := res.Problems[0]; p.RuleID != "xref-entry" || p.Message != want || p.ObjRef != "" {
		t.Errorf("problem = %+v, want document-level xref-entry %q", p, want)
	}
}

// pdfcpu records a parse notice for a non-name key and its strict parser
// rejects the object too; the object gets one finding, not two.
func TestSyntaxCheck_NoticeAndStrictErrorOnOneObjectGiveOneFinding(t *testing.T) {
	pdf := syntaxDoc(rawObj{5, "<< /Type /Annot /Subtype /Link /Rect /Border [0 0 0] >>"})
	var noticed bool
	for _, n := range noticesOf(t, pdf) {
		noticed = noticed || (n.ObjectNumber == 5 && n.Phase == pdfcpu_model.NoticePhaseParse)
	}
	if !noticed {
		t.Fatal("fixture: pdfcpu records no parse notice on object 5")
	}
	res := validateSyntaxBytes(t, "syntax-notice-and-strict", pdf)
	assertSyntaxRulesEvaluated(t, res)
	if len(res.Problems) != 1 || res.Problems[0].RuleID != "object-syntax" || res.Problems[0].ObjRef != "5 0 R" {
		t.Fatalf("problems = %+v, want one object-syntax finding on 5 0 R", res.Problems)
	}
	prefix := fmt.Sprintf("object 5 0 at offset %d: pdfcpu's strict parser rejects it (", rawObjOffset(t, pdf, 5))
	assertFindingMessage(t, res.Problems[0], prefix, "corrupt dictionary key", syntaxSyntaxSuffix)
}

// A duplicate key gets no pdfcpu notice; only the strict parser rejects it.
func TestSyntaxCheck_DuplicateKeyWithoutNoticeIsObjectSyntax(t *testing.T) {
	pdf := syntaxDoc(rawObj{5, "<< /Rect [0 0 10 10] /Rect [1 1 2 2] >>"})
	if n := noticesOf(t, pdf); len(n) != 0 {
		t.Fatalf("fixture: pdfcpu records notices %+v, want none", n)
	}
	res := validateSyntaxBytes(t, "syntax-dupkey", pdf)
	if len(res.Problems) != 1 || res.Problems[0].RuleID != "object-syntax" || res.Problems[0].ObjNodeID != "obj:0:5" {
		t.Fatalf("problems = %+v, want one object-syntax finding on obj:0:5", res.Problems)
	}
	prefix := fmt.Sprintf("object 5 0 at offset %d: pdfcpu's strict parser rejects it (", rawObjOffset(t, pdf, 5))
	assertFindingMessage(t, res.Problems[0], prefix, `duplicate key: "Rect"`, syntaxSyntaxSuffix)
}

// pdfcpu quotes the duplicate key with %q, so a name byte that is not valid
// UTF-8 reaches the message Go-escaped and the message stays ASCII.
func TestSyntaxCheck_DuplicateKeyWithInvalidUTF8NameStaysASCII(t *testing.T) {
	pdf := syntaxDoc(rawObj{5, "<< /K#ff 1 /K#ff 2 >>"})
	res := validateSyntaxBytes(t, "syntax-dupkey-ff", pdf)
	assertASCIIMessages(t, res)
	if len(res.Problems) != 1 || res.Problems[0].RuleID != "object-syntax" {
		t.Fatalf("problems = %+v, want one object-syntax finding", res.Problems)
	}
	if want := `duplicate key: "K\xff"`; !strings.Contains(res.Problems[0].Message, want) {
		t.Errorf("message = %q, want it to contain %s", res.Problems[0].Message, want)
	}
}

// Entry 5 points at object 4's header: one object-header finding on 5 and
// nothing for 4.
func TestSyntaxCheck_HeaderNamingAnotherObjectIsObjectHeaderOnly(t *testing.T) {
	pdf := syntaxDoc(rawObj{4, "<< /A 1 >>"}, rawObj{5, "<< /B 2 >>"})
	off4 := rawObjOffset(t, pdf, 4)
	pdf = repointEntry(t, pdf, rawObjOffset(t, pdf, 5), off4)
	res := validateSyntaxBytes(t, "syntax-header", pdf)
	assertSyntaxRulesEvaluated(t, res)
	if len(res.Problems) != 1 {
		t.Fatalf("problems = %+v, want one", res.Problems)
	}
	want := fmt.Sprintf("object 5 0 at offset %d: the object header there names 4 0", off4)
	if p := res.Problems[0]; p.RuleID != "object-header" || p.ObjRef != "5 0 R" || p.Message != want {
		t.Errorf("problem = %+v, want object-header on 5 0 R with %q", p, want)
	}
}

// Entry 5 points 3 bytes into "5 0 obj"; pdfcpu answers "can't find object
// number" without rebuilding the table, so the object is unreadable and the
// header is not reported a second time.
func TestSyntaxCheck_UnparseableHeaderIsObjectUnreadableOnly(t *testing.T) {
	pdf := syntaxDoc(rawObj{5, "<< /B 2 >>"})
	off := rawObjOffset(t, pdf, 5) + 3
	pdf = repointEntry(t, pdf, off-3, off)
	ctl, err := pdfcpu_api.ReadContext(context.Background(), bytes.NewReader(pdf), pdfcpu_model.NewStatelessConfiguration())
	if err != nil {
		t.Fatalf("fixture: ReadContext: %v", err)
	}
	if e := ctl.Table[5]; e == nil || e.Offset == nil || *e.Offset != int64(off) || e.Object != nil {
		t.Fatalf("fixture: entry 5 = %+v, want offset %d and no object (a rebuilt table is another case)", e, off)
	}
	res := validateSyntaxBytes(t, "syntax-bad-header", pdf)
	if len(res.Problems) != 1 || res.Problems[0].RuleID != "object-unreadable" || res.Problems[0].ObjRef != "5 0 R" {
		t.Fatalf("problems = %+v, want one object-unreadable finding on 5 0 R", res.Problems)
	}
	prefix := fmt.Sprintf("object 5 0 at offset %d: pdfcpu cannot parse it (", off)
	assertFindingMessage(t, res.Problems[0], prefix, "can't find object number", syntaxUnreadSuffix)
}

// pdfcpu fails a body holding only a comment and reads a white-space body as
// null, though qpdf calls both an empty object.
func TestSyntaxCheck_CommentOnlyBodyIsUnreadableAndWhitespaceBodyIsNull(t *testing.T) {
	pdf := syntaxDoc(rawObj{5, "% empty object"}, rawObj{6, "  "})
	res := validateSyntaxBytes(t, "syntax-empty", pdf)
	assertSyntaxRulesEvaluated(t, res)
	if len(res.Problems) != 2 {
		t.Fatalf("problems = %+v, want two", res.Problems)
	}
	if p := res.Problems[0]; p.RuleID != "object-unreadable" || p.ObjRef != "5 0 R" {
		t.Errorf("first problem = %+v, want object-unreadable on 5 0 R", p)
	}
	want := fmt.Sprintf("object 6 0 at offset %d%s", rawObjOffset(t, pdf, 6), syntaxNullSuffix)
	if p := res.Problems[1]; p.RuleID != "object-null" || p.ObjRef != "6 0 R" || p.Message != want {
		t.Errorf("second problem = %+v, want object-null on 6 0 R with %q", p, want)
	}
}

var shiftMessage = regexp.MustCompile(`^startxref lands before the cross-reference section; pdfcpu read (\d+) objects (\d+) bytes past their table offsets$`)

// Bytes inserted after the header line leave startxref short of the xref
// keyword; the objects pdfcpu reads past their table offsets give one
// document-level finding and none per object.
func TestSyntaxCheck_StartxrefShortOfXrefGivesOneXrefEntry(t *testing.T) {
	pdf := syntaxDoc()
	pdf = append([]byte("%PDF-1.7\n%x\n"), pdf[len("%PDF-1.7\n"):]...)
	res := validateSyntaxBytes(t, "syntax-shift", pdf)
	assertSyntaxRulesEvaluated(t, res)
	if len(res.Problems) != 1 {
		t.Fatalf("problems = %+v, want one", res.Problems)
	}
	p := res.Problems[0]
	m := shiftMessage.FindStringSubmatch(p.Message)
	if p.RuleID != "xref-entry" || p.ObjRef != "" || m == nil {
		t.Fatalf("problem = %+v, want a document-level xref-entry matching %s", p, shiftMessage)
	}
	if count, _ := strconv.Atoi(m[1]); m[2] == "0" || count == 0 {
		t.Errorf("message = %q, want a non-zero byte count and a non-zero object count", p.Message)
	}
}

// Every in-use table offset 3 short with startxref right: pdfcpu rebuilds
// the table by scanning the file and records nothing, so nothing is reported.
func TestSyntaxCheck_TableRebuiltByScanningGivesNoFinding(t *testing.T) {
	pdf := syntaxDoc()
	for n := 1; n <= 3; n++ {
		off := rawObjOffset(t, pdf, n)
		pdf = repointEntry(t, pdf, off, off-3)
	}
	ctl, err := pdfcpu_api.ReadContext(context.Background(), bytes.NewReader(pdf), pdfcpu_model.NewStatelessConfiguration())
	if err != nil {
		t.Fatalf("fixture: ReadContext: %v", err)
	}
	if ctl.Read.RepairOffset != 0 {
		t.Fatalf("fixture: RepairOffset = %d, want 0 (this is the rebuild case, not the startxref one)", ctl.Read.RepairOffset)
	}
	assertSyntaxClean(t, validateSyntaxBytes(t, "syntax-rebuilt", pdf))
}

// pdfcpu never decrypts the strings of the /Encrypt dictionary, so its strict
// re-read would fail on /O, /U and /Perms of an R5 or R6 file.
func TestSyntaxCheck_EncryptDictionaryOfR5AndR6FilesGivesNothing(t *testing.T) {
	for _, name := range []string{"aes-256-r5-owner-only.pdf", "aes-256-r6-owner-only.pdf"} {
		t.Run(name, func(t *testing.T) {
			res, _ := validateSyntaxAt(t, filepath.Join(testdataDir(t), "encryption", name), "syntax-"+name)
			assertSyntaxClean(t, res)
		})
	}
}

// pdfcpu never decrypts the /ID strings of a cross-reference stream
// dictionary. pdfcpu writes encrypted files with an xref table only, so the
// file is a committed qpdf output.
func TestSyntaxCheck_AESFileWithXRefStreamGivesNothing(t *testing.T) {
	path := filepath.Join(testdataDir(t), "encryption-xref-stream", "aes-128-xref-stream.pdf")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte("/Type /XRef")) || !bytes.Contains(b, []byte("/Encrypt")) {
		t.Fatal("fixture: want an encrypted file with a cross-reference stream")
	}
	res, _ := validateSyntaxAt(t, path, "syntax-aes-xref-stream")
	assertSyntaxClean(t, res)
}

func TestSyntaxCheck_CleanObjectStreamGivesNothing(t *testing.T) {
	b, _ := objectStreamFile(t)
	assertSyntaxClean(t, validateSyntaxBytes(t, "syntax-objstm-clean", b))
}

func TestSyntaxCheck_FreeEntryGivesNothing(t *testing.T) {
	pdf := syntaxDoc(rawObj{5, "<< /A 1 >>"})
	if !bytes.Contains(pdf, []byte("0000000000 00000 f \n")) {
		t.Fatal("fixture: object 4 is not a free entry")
	}
	assertSyntaxClean(t, validateSyntaxBytes(t, "syntax-free", pdf))
}

// Only pdfcpu's read-phase skipped notice is an xref-entry finding; the
// read-phase notice for a trailer /Size it repairs is the pdfcpu profile's.
func TestSyntaxCheck_TrailerSizeRepairIsNotAnXrefEntry(t *testing.T) {
	pdf := syntaxDoc()
	pdf = bytes.Replace(pdf, []byte("/Size 4 "), []byte("/Size 0 "), 1)
	var repaired bool
	for _, n := range noticesOf(t, pdf) {
		repaired = repaired || (n.Phase == pdfcpu_model.NoticePhaseRead && n.Disposition == pdfcpu_model.NoticeRepaired)
	}
	if !repaired {
		t.Fatal("fixture: pdfcpu records no read-phase repaired notice for /Size 0")
	}
	assertSyntaxClean(t, validateSyntaxBytes(t, "syntax-size", pdf))
}

// The run uses its own parse: the displayed context keeps its validation
// mode, reader and every table entry.
func TestSyntaxCheck_LeavesTheDisplayedContextUntouched(t *testing.T) {
	ins := NewInspector()
	openFixtureTab(t, ins, "syntax-untouched", filepath.Join("object-syntax", "missing-dict-value.pdf"))
	doc, err := ins.GetDocument("syntax-untouched")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := func() (int, any, map[int]string) {
		doc.pdfMu.Lock()
		defer doc.pdfMu.Unlock()
		entries := map[int]string{}
		for nr, e := range doc.PDFContext.XRefTable.Table {
			off := int64(-1)
			if e.Offset != nil {
				off = *e.Offset
			}
			entries[nr] = fmt.Sprintf("free=%v off=%d gen=%v obj=%v", e.Free, off, e.Generation, e.Object)
		}
		return doc.PDFContext.XRefTable.ValidationMode, doc.PDFContext.Read.RS, entries
	}
	mode, rs, entries := snapshot()
	if _, err := ins.Validate("syntax-untouched", syntaxProfile); err != nil {
		t.Fatalf("Validate(syntax): %v", err)
	}
	mode2, rs2, entries2 := snapshot()
	if mode2 != mode {
		t.Errorf("displayed ValidationMode = %d after the run, was %d", mode2, mode)
	}
	if rs2 != rs {
		t.Errorf("displayed Read.RS changed by the run")
	}
	if !maps.Equal(entries, entries2) {
		t.Errorf("displayed table entries changed by the run:\nbefore %v\nafter  %v", entries, entries2)
	}
}

// The run never takes pdfMu, so it completes while another goroutine holds it.
func TestSyntaxCheck_RunsWithoutHoldingPdfMu(t *testing.T) {
	ins := NewInspector()
	openFixtureTab(t, ins, "syntax-nolock", "minimal.pdf")
	doc, err := ins.GetDocument("syntax-nolock")
	if err != nil {
		t.Fatal(err)
	}
	doc.pdfMu.Lock()
	done := make(chan error, 1)
	go func() {
		_, err := ins.Validate("syntax-nolock", syntaxProfile)
		done <- err
	}()
	select {
	case err := <-done:
		doc.pdfMu.Unlock()
		if err != nil {
			t.Errorf("Validate(syntax) while pdfMu is held: %v", err)
		}
	case <-time.After(10 * time.Second):
		doc.pdfMu.Unlock()
		t.Fatalf("Validate(syntax) did not finish while another goroutine held pdfMu (once released it returned %v)", <-done)
	}
}

// The run waits on the semaphore the pdfcpu check uses; a close during that
// wait returns the cancel.
func TestSyntaxCheck_CloseDuringSemaphoreWaitReturnsCanceled(t *testing.T) {
	ins := NewInspector()
	if _, err := ins.Open("syntax-queued", filepath.Join(testdataDir(t), "minimal.pdf")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ins.Close("syntax-queued") })
	pdfcpuCheckSem <- struct{}{}
	released := false
	release := func() {
		if !released {
			released = true
			<-pdfcpuCheckSem
		}
	}
	defer release()

	done := make(chan error, 1)
	go func() {
		_, err := ins.Validate("syntax-queued", syntaxProfile)
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("Validate(syntax) returned while the semaphore was held: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := ins.Close("syntax-queued"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Validate(syntax) after Close: err = %v, want context.Canceled", err)
		}
	case <-time.After(10 * time.Second):
		release()
		t.Fatal("a syntax run queued for a closed document still waits on the semaphore")
	}
}

func TestSyntaxCheck_ChangedFileReturnsErrFileChanged(t *testing.T) {
	ins, path := openTempCopy(t, "minimal.pdf", "syntax-changed")
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	overwriteWithFixture(t, path, "multipage.pdf")
	res, err := ins.Validate("syntax-changed", syntaxProfile)
	if !errors.Is(err, ErrFileChanged) || res != nil {
		t.Fatalf("Validate(syntax) after overwrite = %+v, %v; want ErrFileChanged and no result", res, err)
	}
	if err := os.WriteFile(path, original, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	res, err = ins.Validate("syntax-changed", syntaxProfile)
	if err != nil {
		t.Fatalf("Validate(syntax) after restoring the file: %v", err)
	}
	assertSyntaxClean(t, res)
}

// A syntax run racing Close and GetObjectIndex on the same document returns a
// result or the cancel; run with -race.
func TestSyntaxCheck_ConcurrentWithCloseAndObjectIndex(t *testing.T) {
	for i := range 5 {
		ins := NewInspector()
		tabID := fmt.Sprintf("syntax-race-%d", i)
		if _, err := ins.Open(tabID, syntaxFixturePath(t, "missing-dict-value.pdf")); err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			_, err := ins.Validate(tabID, syntaxProfile)
			if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, ErrDocumentNotFound) {
				t.Errorf("Validate(syntax) racing Close: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			for range 10 {
				_, _ = ins.GetObjectIndex(tabID)
			}
		}()
		go func() {
			defer wg.Done()
			time.Sleep(time.Duration(i) * time.Millisecond)
			_ = ins.Close(tabID)
		}()
		wg.Wait()
	}
}

// An object pdfcpu reads only past its table offset, and that its strict
// parser rejects there, is reported at that offset with the strict reason and
// counted among the shifted objects.
func TestSyntaxCheck_ShiftedObjectWithDuplicateKeyIsReportedAtTheShiftedOffset(t *testing.T) {
	shift := func(pdf []byte) []byte {
		return append([]byte("%PDF-1.7\n%x\n"), pdf[len("%PDF-1.7\n"):]...)
	}
	clean := validateSyntaxBytes(t, "syntax-shift-clean", shift(syntaxDoc(rawObj{5, "<< /Rect [0 0 10 10] >>"})))
	if len(clean.Problems) != 1 {
		t.Fatalf("fixture: clean shifted file problems = %+v, want one xref-entry", clean.Problems)
	}
	plain := syntaxDoc(rawObj{5, "<< /Rect [0 0 10 10] /Rect [1 1 2 2] >>"})
	res := validateSyntaxBytes(t, "syntax-shift-dupkey", shift(plain))
	if len(res.Problems) != 2 {
		t.Fatalf("problems = %+v, want object-syntax and xref-entry", res.Problems)
	}
	m := shiftMessage.FindStringSubmatch(res.Problems[1].Message)
	if res.Problems[1].RuleID != "xref-entry" || m == nil {
		t.Fatalf("second problem = %+v, want the shifted-offsets xref-entry", res.Problems[1])
	}
	if res.Problems[1].Message != clean.Problems[0].Message {
		t.Errorf("shifted count differs from the clean file: %q vs %q", res.Problems[1].Message, clean.Problems[0].Message)
	}
	k, _ := strconv.Atoi(m[2])
	prefix := fmt.Sprintf("object 5 0 at offset %d: pdfcpu's strict parser rejects it (", rawObjOffset(t, plain, 5)+k)
	assertFindingMessage(t, res.Problems[0], prefix, `duplicate key: "Rect"`, syntaxSyntaxSuffix)
}

// The walk's reader stops at its budget and records that it did.
func TestSyntaxCheck_BudgetSeekerStopsAtItsLimit(t *testing.T) {
	f, err := os.Open(filepath.Join(testdataDir(t), "minimal.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	b := &budgetSeeker{rs: &busySeeker{f: f}, left: 10, limit: 10}
	buf := make([]byte, 64)
	if n, err := b.Read(buf); n != 10 || err != nil {
		t.Fatalf("first read = %d, %v; want 10 bytes", n, err)
	}
	if n, err := b.Read(buf); n != 0 || !errors.Is(err, errSyntaxReadBudget) || !b.spent {
		t.Errorf("read past the budget = %d, %v, spent %v; want 0, errSyntaxReadBudget, true", n, err, b.spent)
	}
}

// Every object pdfcpu reads past its table offset costs three object reads,
// each filling pdfcpu's 4 KiB read buffer, and a header read; a clean file
// with many small objects stays within the walk's read budget.
func TestSyntaxCheck_ManySmallShiftedObjectsStayWithinTheReadBudget(t *testing.T) {
	const n = 10000
	extra := make([]rawObj, 0, n)
	for i := 4; i < 4+n; i++ {
		extra = append(extra, rawObj{i, fmt.Sprintf("<< /A %d >>", i)})
	}
	pdf := syntaxDoc(extra...)
	pdf = append([]byte("%PDF-1.7\n%x\n"), pdf[len("%PDF-1.7\n"):]...)
	res := validateSyntaxBytes(t, "syntax-shift-many", pdf)
	assertSyntaxRulesEvaluated(t, res)
	if len(res.Problems) != 1 {
		t.Fatalf("problems = %+v, want one xref-entry", res.Problems)
	}
	if res.Problems[0].RuleID != "xref-entry" || !shiftMessage.MatchString(res.Problems[0].Message) {
		t.Errorf("problem = %+v, want the shifted-offsets xref-entry", res.Problems[0])
	}
}

// A cross-reference stream dictionary is re-read like any other object in a
// file whose strings are not encrypted.
func TestSyntaxCheck_CrossReferenceStreamDictionaryIsChecked(t *testing.T) {
	cases := []struct{ name, extra, reason string }{
		{"non-name key", "/Junk /Foo [0 0]", "corrupt dictionary key"},
		{"duplicate key", "/Root 1 0 R", `duplicate key: "Root"`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pdf := xrefStreamPDF(c.extra)
			res := validateSyntaxBytes(t, "syntax-xref-stream", pdf)
			assertSyntaxRulesEvaluated(t, res)
			if len(res.Problems) != 1 || res.Problems[0].RuleID != "object-syntax" || res.Problems[0].ObjRef != "4 0 R" {
				t.Fatalf("problems = %+v, want one object-syntax on 4 0 R", res.Problems)
			}
			prefix := fmt.Sprintf("object 4 0 at offset %d: pdfcpu's strict parser rejects it (", rawObjOffset(t, pdf, 4))
			assertFindingMessage(t, res.Problems[0], prefix, c.reason, syntaxSyntaxSuffix)
		})
	}
}

// In an encrypted file the cross-reference stream dictionary is not parsed
// again, but the notice pdfcpu records for a non-name key in it is reported.
func TestSyntaxCheck_EncryptedCrossReferenceStreamReportsPdfcpuNoticeOnly(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(testdataDir(t), "encryption-xref-stream", "aes-128-xref-stream.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte("/Type /XRef")) {
		t.Fatal("fixture: want a cross-reference stream")
	}
	nonName := bytes.Replace(b, []byte("/Type /XRef"), []byte("/Type /XRef /Junk /Foo [0 0]"), 1)
	res := validateSyntaxBytes(t, "syntax-aes-xref-nonname", nonName)
	assertSyntaxRulesEvaluated(t, res)
	if len(res.Problems) != 1 || res.Problems[0].RuleID != "object-syntax" || res.Problems[0].ObjRef != "7 0 R" {
		t.Fatalf("problems = %+v, want one object-syntax on 7 0 R", res.Problems)
	}
	prefix := fmt.Sprintf("object 7 0 at offset %d: pdfcpu's strict parser rejects it (", bytes.Index(nonName, []byte("\n7 0 obj\n"))+1)
	assertFindingMessage(t, res.Problems[0], prefix, "corrupt dictionary key", syntaxSyntaxSuffix)

	dupKey := bytes.Replace(b, []byte("/Type /XRef"), []byte("/Type /XRef /Root 1 0 R"), 1)
	assertSyntaxClean(t, validateSyntaxBytes(t, "syntax-aes-xref-dupkey", dupKey))
}

// strictMember reports an object-stream entry whose stream is missing, is not
// an object stream, has no member at the entry's index or holds a member that
// is not lazy, and passes on the error of a member whose stream fails to
// decode.
func TestSyntaxCheck_StrictMemberReportsAMemberItCannotReach(t *testing.T) {
	decodeErr := errors.New("stream decode failed")
	failing := pdfcpu_types.NewLazyObjectStreamObjectWithDecoder(
		&pdfcpu_types.ObjectStreamDict{StreamDict: pdfcpu_types.StreamDict{Dict: pdfcpu_types.NewDict()}}, 0, 1, nil,
		func(*pdfcpu_types.StreamDict) error { return decodeErr })
	objStm := func(members ...pdfcpu_types.Object) *pdfcpu_model.XRefTableEntry {
		return &pdfcpu_model.XRefTableEntry{Object: pdfcpu_types.ObjectStreamDict{ObjArray: members}}
	}
	intp := func(i int) *int { return &i }
	for _, c := range []struct {
		name   string
		stream *pdfcpu_model.XRefTableEntry
		index  *int
		want   string
	}{
		{"stream not in the table", nil, intp(0), "object stream 9 is not in the cross-reference table"},
		{"stream is a plain dictionary", &pdfcpu_model.XRefTableEntry{Object: pdfcpu_types.NewDict()}, intp(0), "object stream 9 has no object at index 0"},
		{"index past the members", objStm(), intp(2), "object stream 9 has no object at index 2"},
		{"negative index", objStm(pdfcpu_types.Integer(1)), intp(-1), "object stream 9 has no object at index -1"},
		{"member is not lazy, no index", objStm(pdfcpu_types.Integer(1)), nil, "object stream 9 has no object at index 0"},
		{"member stream fails to decode", objStm(failing), intp(0), decodeErr.Error()},
	} {
		t.Run(c.name, func(t *testing.T) {
			table := map[int]*pdfcpu_model.XRefTableEntry{}
			if c.stream != nil {
				table[9] = c.stream
			}
			w := &syntaxWalk{ctx: context.Background(), pctx: &pdfcpu_model.Context{XRefTable: &pdfcpu_model.XRefTable{Table: table}}}
			err := w.strictMember(&pdfcpu_model.XRefTableEntry{ObjectStream: intp(9), ObjectStreamInd: c.index})
			if err == nil || err.Error() != c.want {
				t.Errorf("strictMember = %v, want %q", err, c.want)
			}
		})
	}
}

// header returns the object number and generation at an offset, and ok false
// when the seek fails, the read budget is spent or the bytes there are not an
// object header.
func TestSyntaxCheck_HeaderReadsTheObjectHeaderOrNone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.pdf")
	if err := os.WriteFile(path, []byte("<< /A 1 >>\n7 3 obj\n<< >>\nendobj\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	walkOver := func(t *testing.T, budget int64) (*syntaxWalk, *os.File) {
		t.Helper()
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = f.Close() })
		return &syntaxWalk{rs: &budgetSeeker{rs: &busySeeker{f: f}, left: budget, limit: budget}}, f
	}

	t.Run("header at a short file's offset", func(t *testing.T) {
		w, _ := walkOver(t, 1<<20)
		if nr, gen, ok := w.header(11); !ok || nr != 7 || gen != 3 {
			t.Errorf("header(11) = %d %d %v, want 7 3 true", nr, gen, ok)
		}
	})
	t.Run("no header at the offset", func(t *testing.T) {
		w, _ := walkOver(t, 1<<20)
		if nr, gen, ok := w.header(0); ok {
			t.Errorf("header(0) = %d %d true, want ok false on a dictionary", nr, gen)
		}
	})
	t.Run("read budget spent", func(t *testing.T) {
		w, _ := walkOver(t, 0)
		if _, _, ok := w.header(11); ok {
			t.Error("header with the budget spent reported a header")
		}
		if !w.rs.spent {
			t.Error("the spent budget was not recorded")
		}
	})
	t.Run("seek fails", func(t *testing.T) {
		w, f := walkOver(t, 1<<20)
		_ = f.Close()
		if _, _, ok := w.header(11); ok {
			t.Error("header on a closed file reported a header")
		}
	})
}

// A configuration with no object size limit budgets pdfcpu's default one.
func TestSyntaxCheck_ReadBudgetWithoutAnObjectLimitUsesPdfcpuDefault(t *testing.T) {
	pctx := &pdfcpu_model.Context{
		Configuration: &pdfcpu_model.Configuration{},
		XRefTable:     &pdfcpu_model.XRefTable{Table: map[int]*pdfcpu_model.XRefTableEntry{0: {}, 1: {}}},
		Read:          &pdfcpu_model.ReadContext{FileSize: 100},
	}
	want := pdfcpu_model.DefaultResourceLimits().MaxObjectBytes + 8*100 + 2*syntaxReadAllowance
	if got := syntaxReadBudget(pctx); got != want {
		t.Errorf("syntaxReadBudget = %d, want %d", got, want)
	}
	if pdfcpu_model.DefaultResourceLimits().MaxObjectBytes <= 0 {
		t.Error("pdfcpu's default object limit is not positive")
	}
}

// An in-use cross-reference stream entry with offset 0, which pdfcpu keeps
// and reads as null without a notice, is one document-level xref-entry.
func TestSyntaxCheck_OffsetZeroXrefStreamEntryIsReported(t *testing.T) {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"}
	var b bytes.Buffer
	b.WriteString("%PDF-1.5\n")
	offsets := writeObjects(&b, objs)
	xref := b.Len()
	row := func(typ byte, off int, gen uint16) []byte {
		return []byte{typ, byte(off >> 24), byte(off >> 16), byte(off >> 8), byte(off), byte(gen >> 8), byte(gen)}
	}
	rows := row(0, 0, 0xFFFF)
	for _, off := range append(offsets, 0, xref) {
		rows = append(rows, row(1, off, 0)...)
	}
	fmt.Fprintf(&b, "5 0 obj\n<< /Type /XRef /Size 6 /W [1 4 2] /Root 1 0 R /Length %d >>\nstream\n", len(rows))
	b.Write(rows)
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xref)

	res := validateSyntaxBytes(t, "syntax-xref-stream-offset-zero", b.Bytes())
	assertSyntaxRulesEvaluated(t, res)
	if len(res.Problems) != 1 || res.Problems[0].RuleID != "xref-entry" {
		t.Fatalf("problems = %+v, want one xref-entry", res.Problems)
	}
	if want := "object 4: in-use xref stream entry has offset 0; pdfcpu reads it as null"; res.Problems[0].Message != want {
		t.Errorf("message = %q, want %q", res.Problems[0].Message, want)
	}
}

// incrementalPDF writes objects 1-5 with obj5 as object 5, then an
// incremental update that rewrites object 5 as newObj5. The last startxref is
// 7 bytes past the update's xref keyword, so pdfcpu rebuilds the table by
// scanning the file and also parses the first copy of object 5.
func incrementalPDF(obj5, newObj5 string) []byte {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R /X 5 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>", "<< /Producer (t) >>", obj5}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := writeObjects(&b, objs)
	x1 := b.Len()
	b.WriteString("xref\n0 6\n0000000000 65535 f \n")
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", x1)
	o5 := b.Len()
	fmt.Fprintf(&b, "5 0 obj\n%s\nendobj\n", newObj5)
	x2 := b.Len()
	fmt.Fprintf(&b, "xref\n0 1\n0000000000 65535 f \n5 1\n%010d 00000 n \n", o5)
	fmt.Fprintf(&b, "trailer\n<< /Size 6 /Root 1 0 R /Prev %d >>\nstartxref\n%d\n%%%%EOF\n", x1, x2+7)
	return b.Bytes()
}

// A parse notice pdfcpu records for an older, broken copy of an object does
// not mark the copy in use; a broken copy in use is still reported.
func TestSyntaxCheck_BrokenOlderCopyOfAnObjectIsNotReported(t *testing.T) {
	res := validateSyntaxBytes(t, "syntax-older-copy-broken", incrementalPDF("<< /A [1] [2] /B 1 >>", "<< /A 1 >>"))
	assertSyntaxRulesEvaluated(t, res)
	if len(res.Problems) != 0 {
		t.Fatalf("problems = %+v, want none for a healthy copy in use", res.Problems)
	}

	res = validateSyntaxBytes(t, "syntax-newer-copy-broken", incrementalPDF("<< /A 1 >>", "<< /A [1] [2] /C 1 >>"))
	assertSyntaxRulesEvaluated(t, res)
	if len(res.Problems) != 1 || res.Problems[0].RuleID != "object-syntax" || res.Problems[0].ObjRef != "5 0 R" {
		t.Fatalf("problems = %+v, want one object-syntax on 5 0 R", res.Problems)
	}
}

// Faults pdfcpu's parser repairs without an error even in strict mode give
// no finding; the rule text and the docs list them as not detected.
func TestSyntaxCheck_FaultsPdfcpuRepairsSilentlyAreNotReported(t *testing.T) {
	for name, dict := range map[string]string{
		"key then line break with no value": "<< /Type /Font\n/Name\n/BaseFont /Helvetica\n>>",
		"last key then line break":          "<< /Type /Font /BaseFont /Helvetica /Name\n>>",
		"unknown tokens used as values":     "<< /Type /Font /A foo /B <zz> /C [1 foo 2] >>",
	} {
		t.Run(name, func(t *testing.T) {
			pdf := rawPDF(
				rawObj{1, "<< /Type /Catalog /Pages 2 0 R /X 4 0 R >>"},
				rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
				rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
				rawObj{4, dict},
			)
			res := validateSyntaxBytes(t, "syntax-silent-repair", pdf)
			assertSyntaxRulesEvaluated(t, res)
			if len(res.Problems) != 0 {
				t.Fatalf("problems = %+v, want none: pdfcpu repairs this without an error", res.Problems)
			}
		})
	}
}
