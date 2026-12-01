package pdfcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	pdfcpu_api "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Test hooks the password trial provides: pdfReadAttempts counts every pdfcpu
// read the parse path starts (each trial attempt and each reparse), and
// parseFileReadAlls counts the calls of the parse's readAll callback.

const (
	roleNone  = "none"
	roleUser  = "user"
	roleOwner = "owner"
)

// contentStreamOperators is the page 1 content stream of content-stream.pdf,
// the plaintext every encryption fixture was made from.
const contentStreamOperators = "BT /F1 12 Tf 100 700 Td (Hello World) Tj ET"

// encryptionFixture returns the path of a file in testdata/encryption,
// failing when it is missing.
func encryptionFixture(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(testdataDir(t), "encryption", name)
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture testdata/encryption/%s is required: %v", name, err)
	}
	return p
}

// pwInput is one password input of the matrix: none, or a supplied value
// (the empty string included).
type pwInput struct {
	label    string
	supplied bool
	value    string
}

var (
	inputNone          = pwInput{"no password", false, ""}
	inputUser          = pwInput{"userpw", true, "userpw"}
	inputOwner         = pwInput{"ownerpw", true, "ownerpw"}
	inputWrong         = pwInput{"nope", true, "nope"}
	inputExplicitEmpty = pwInput{"explicit empty", true, ""}
	matrixInputs       = []pwInput{inputNone, inputUser, inputOwner, inputWrong, inputExplicitEmpty}
)

// openWith opens path under tabID with no password or with the supplied one.
func openWith(ins *Inspector, tabID, path string, in pwInput) (*DocumentInfo, error) {
	if !in.supplied {
		return ins.Open(tabID, path)
	}
	return ins.OpenWithPassword(tabID, path, in.value)
}

// outcome is a role, or one of the sentinels the open must return.
type outcome struct {
	role string
	err  error
}

// Expected results per fixture variant, by input, as in the fixture table.
var (
	userOwnerOutcomes = map[pwInput]outcome{
		inputNone:          {err: ErrEncryptedPDF},
		inputUser:          {role: roleUser},
		inputOwner:         {role: roleOwner},
		inputWrong:         {err: ErrWrongPassword},
		inputExplicitEmpty: {err: ErrWrongPassword},
	}
	ownerOnlyOutcomes = map[pwInput]outcome{
		inputNone:          {role: roleUser},
		inputUser:          {err: ErrWrongPassword},
		inputOwner:         {role: roleOwner},
		inputWrong:         {err: ErrWrongPassword},
		inputExplicitEmpty: {role: roleUser},
	}
	emptyOwnerOutcomes = map[pwInput]outcome{
		inputNone:          {role: roleOwner},
		inputUser:          {role: roleUser},
		inputOwner:         {err: ErrWrongPassword},
		inputWrong:         {err: ErrWrongPassword},
		inputExplicitEmpty: {role: roleOwner},
	}
)

// encryptionAlgorithms are the file name prefixes of the fixtures that come
// in all three variants.
var encryptionAlgorithms = []string{"rc4-40", "rc4-128", "aes-128", "aes-256-r5", "aes-256-r6"}

type matrixFixture struct {
	name     string
	outcomes map[pwInput]outcome
}

// encryptionMatrix lists the 16 fixtures with their expected outcomes.
func encryptionMatrix() []matrixFixture {
	var out []matrixFixture
	for _, alg := range encryptionAlgorithms {
		out = append(out,
			matrixFixture{alg + "-user-owner.pdf", userOwnerOutcomes},
			matrixFixture{alg + "-owner-only.pdf", ownerOnlyOutcomes},
			matrixFixture{alg + "-empty-owner.pdf", emptyOwnerOutcomes},
		)
	}
	return append(out, matrixFixture{"rc4-128-r3-user-owner.pdf", userOwnerOutcomes})
}

// normalizeOps joins the whitespace-separated tokens of a content stream.
func normalizeOps(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// checkDecrypted checks that the open document has one page whose content
// stream decodes to the plaintext operators.
func checkDecrypted(t *testing.T, ins *Inspector, tabID string, info *DocumentInfo) {
	t.Helper()
	if info.PageCount != 1 {
		t.Errorf("page count = %d, want 1", info.PageCount)
	}
	cs, err := ins.GetPageContentStream(tabID, 1)
	if err != nil {
		t.Errorf("page 1 content stream: %v", err)
		return
	}
	if got := normalizeOps(cs.Raw); got != contentStreamOperators {
		t.Errorf("page 1 content stream = %q, want %q (the file was not decrypted with the right key)", got, contentStreamOperators)
	}
}

// checkPasswordCleared checks that the pdfcpu context the document keeps
// holds no password.
func checkPasswordCleared(t *testing.T, ins *Inspector, tabID string) {
	t.Helper()
	doc, err := ins.GetDocument(tabID)
	if err != nil {
		t.Fatalf("GetDocument: %v", err)
	}
	if doc.PDFContext.UserPW != "" || doc.PDFContext.OwnerPW != "" {
		t.Errorf("PDFContext keeps a password after the open: UserPW %q, OwnerPW %q", doc.PDFContext.UserPW, doc.PDFContext.OwnerPW)
	}
}

func TestPasswordOpen_RoleMatrix(t *testing.T) {
	for _, fx := range encryptionMatrix() {
		path := encryptionFixture(t, fx.name)
		for _, in := range matrixInputs {
			want := fx.outcomes[in]
			t.Run(fx.name+"/"+in.label, func(t *testing.T) {
				ins := NewInspector()
				const tab = "matrix"
				info, err := openWith(ins, tab, path, in)
				if want.err != nil {
					if err == nil {
						_ = ins.Close(tab)
						t.Fatalf("opened as %q, want %v", info.AuthenticatedAs, want.err)
					}
					if !errors.Is(err, want.err) {
						t.Fatalf("error = %v, want %v", err, want.err)
					}
					if in.value != "" && strings.Contains(err.Error(), in.value) {
						t.Errorf("error text %q carries the supplied password", err.Error())
					}
					return
				}
				if err != nil {
					t.Fatalf("open: %v, want role %q", err, want.role)
				}
				t.Cleanup(func() { _ = ins.Close(tab) })
				if info.AuthenticatedAs != want.role {
					t.Errorf("AuthenticatedAs = %q, want %q", info.AuthenticatedAs, want.role)
				}
				if info.Error != "" {
					t.Errorf("open warning = %q, want none", info.Error)
				}
				checkPasswordCleared(t, ins, tab)
				checkDecrypted(t, ins, tab, info)
			})
		}
	}
}

func TestPasswordOpen_UnencryptedOpensAsNone(t *testing.T) {
	path := filepath.Join(testdataDir(t), "minimal.pdf")
	for _, in := range matrixInputs {
		t.Run(in.label, func(t *testing.T) {
			ins := NewInspector()
			info, err := openWith(ins, "plain", path, in)
			if err != nil {
				t.Fatalf("open minimal.pdf: %v", err)
			}
			defer func() { _ = ins.Close("plain") }()
			if info.AuthenticatedAs != roleNone {
				t.Errorf("AuthenticatedAs = %q, want %q", info.AuthenticatedAs, roleNone)
			}
			if info.Error != "" {
				t.Errorf("open warning = %q, want none", info.Error)
			}
		})
	}
}

func TestPasswordOpen_ExistingEncryptedFixtureOpensWithEitherPassword(t *testing.T) {
	path := filepath.Join(testdataDir(t), "encrypted.pdf")
	for _, tc := range []struct{ pw, role string }{
		{"testpass", roleUser},
		{"ownerpass", roleOwner},
	} {
		t.Run(tc.pw, func(t *testing.T) {
			ins := NewInspector()
			info, err := ins.OpenWithPassword("enc", path, tc.pw)
			if err != nil {
				t.Fatalf("OpenWithPassword: %v", err)
			}
			defer func() { _ = ins.Close("enc") }()
			if info.AuthenticatedAs != tc.role {
				t.Errorf("AuthenticatedAs = %q, want %q", info.AuthenticatedAs, tc.role)
			}
			checkPasswordCleared(t, ins, "enc")
		})
	}
	ins := NewInspector()
	if _, err := ins.Open("enc", path); !errors.Is(err, ErrEncryptedPDF) {
		t.Errorf("Open with no password = %v, want ErrEncryptedPDF", err)
	}
}

func TestPasswordOpen_RoleIsInTheDocumentInfoJSON(t *testing.T) {
	ins := NewInspector()
	info, err := ins.OpenWithPassword("json", encryptionFixture(t, "aes-256-r6-user-owner.pdf"), "ownerpw")
	if err != nil {
		t.Fatalf("OpenWithPassword: %v", err)
	}
	defer func() { _ = ins.Close("json") }()
	b, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if m["authenticatedAs"] != roleOwner {
		t.Errorf("authenticatedAs in JSON = %v, want %q; JSON %s", m["authenticatedAs"], roleOwner, b)
	}
	if strings.Contains(string(b), "ownerpw") {
		t.Errorf("DocumentInfo JSON carries the password: %s", b)
	}
}

func TestPasswordOpen_NoPasswordOnEncryptedFileRunsThreeAttemptsAndNoRepair(t *testing.T) {
	path := encryptionFixture(t, "aes-256-r5-user-owner.pdf")
	attempts, readAlls := pdfReadAttempts.Load(), parseFileReadAlls.Load()
	ins := NewInspector()
	if _, err := ins.Open("cost", path); !errors.Is(err, ErrEncryptedPDF) {
		t.Fatalf("Open = %v, want ErrEncryptedPDF", err)
	}
	if n := pdfReadAttempts.Load() - attempts; n != 3 {
		t.Errorf("pdfcpu reads = %d, want 3 (the three empty-password attempts, no reparse)", n)
	}
	if n := parseFileReadAlls.Load() - readAlls; n != 0 {
		t.Errorf("readAll calls = %d, want 0: a password mismatch must not trigger the checksum repair", n)
	}
}

func TestPasswordOpen_UnencryptedFileOpensInOneAttempt(t *testing.T) {
	attempts, readAlls := pdfReadAttempts.Load(), parseFileReadAlls.Load()
	ins := NewInspector()
	if _, err := ins.Open("cost", filepath.Join(testdataDir(t), "minimal.pdf")); err != nil {
		t.Fatalf("Open minimal.pdf: %v", err)
	}
	defer func() { _ = ins.Close("cost") }()
	if n := pdfReadAttempts.Load() - attempts; n != 1 {
		t.Errorf("pdfcpu reads = %d, want 1", n)
	}
	if n := parseFileReadAlls.Load() - readAlls; n != 0 {
		t.Errorf("readAll calls = %d, want 0", n)
	}
}

// encryptedXRefStreamFile writes content-stream.pdf encrypted with the user
// password userpw and owner password ownerpw, indexed by a cross-reference
// stream, and returns its bytes. The source is rewritten with a
// cross-reference stream first, since pdfcpu keeps the source's xref form
// when it encrypts. The catalog's /Type /Catalog entry is blanked out with
// spaces of the same length: the trailer's /Root still finds the catalog, but
// pdfcpu's object scan, which rebuilds a cross-reference table it cannot
// read, finds no catalog and fails, as it does when the catalog sits inside an
// object stream.
func encryptedXRefStreamFile(t *testing.T) []byte {
	t.Helper()
	dir := t.TempDir()
	mid := filepath.Join(dir, "xref-stream.pdf")
	conf := pdfcpu_model.NewDefaultConfiguration()
	conf.WriteXRefStream = true
	conf.WriteObjectStream = true
	if err := pdfcpu_api.OptimizeFile(context.Background(), filepath.Join(testdataDir(t), "content-stream.pdf"), mid, conf, nil); err != nil {
		t.Fatalf("rewrite with a cross-reference stream: %v", err)
	}
	out := filepath.Join(dir, "encrypted.pdf")
	if err := pdfcpu_api.EncryptFile(context.Background(), mid, out, pdfcpu_model.NewAESConfiguration("userpw", "ownerpw", 256)); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte("/Type/XRef")) {
		t.Fatalf("encrypted file has no cross-reference stream")
	}
	catalog := []byte("/Type/Catalog")
	if bytes.Count(b, catalog) != 1 {
		t.Fatalf("encrypted file has %d %s entries, want 1", bytes.Count(b, catalog), catalog)
	}
	return bytes.Replace(b, catalog, bytes.Repeat([]byte(" "), len(catalog)), 1)
}

// breakXRefStreamChecksum flips the last byte of the cross-reference stream's
// Flate data, which is the last byte of its Adler-32 trailer. Cross-reference
// streams are not encrypted, so the edit is the same as on a plain file.
func breakXRefStreamChecksum(t *testing.T, b []byte) []byte {
	t.Helper()
	i := bytes.Index(b, []byte("/Type/XRef"))
	if i < 0 {
		t.Fatal("no cross-reference stream")
	}
	s := bytes.Index(b[i:], []byte("stream")) + i
	e := bytes.Index(b[s:], []byte("endstream")) + s
	k := e - 1
	for b[k] == '\n' || b[k] == '\r' {
		k--
	}
	out := bytes.Clone(b)
	out[k] ^= 0xFF
	return out
}

func TestPasswordOpen_BrokenXRefStreamChecksumRepairsOnceAndKeepsTheTrial(t *testing.T) {
	data := breakXRefStreamChecksum(t, encryptedXRefStreamFile(t))
	conf := pdfcpu_model.NewStatelessConfiguration()
	conf.UserPW = "userpw"
	if _, err := pdfcpu_api.ReadContext(context.Background(), bytes.NewReader(data), conf); err == nil {
		t.Fatal("pdfcpu reads the file with the broken cross-reference stream checksum as written; " +
			"the case needs a file whose broken checksum stops pdfcpu's first parse")
	}
	path := filepath.Join(t.TempDir(), "broken-xref-checksum.pdf")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	readAlls := parseFileReadAlls.Load()
	ins := NewInspector()
	info, err := ins.OpenWithPassword("broken", path, "userpw")
	if err != nil {
		t.Fatalf("OpenWithPassword: %v", err)
	}
	defer func() { _ = ins.Close("broken") }()
	if info.AuthenticatedAs != roleUser {
		t.Errorf("AuthenticatedAs = %q, want %q", info.AuthenticatedAs, roleUser)
	}
	if n := parseFileReadAlls.Load() - readAlls; n != 1 {
		t.Errorf("readAll calls = %d, want 1", n)
	}
	checkDecrypted(t, ins, "broken", info)
}

// pubSecPDF is a PDF 1.7 file whose /Encrypt dictionary names the public-key
// security handler, which pdfcpu does not support.
func pubSecPDF() []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
		"<< /Filter /Adobe.PubSec /SubFilter /adbe.pkcs7.s5 /V 4 /R 4 /Length 128 >>",
	}
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R /Encrypt 4 0 R /ID [<0123456789ABCDEF0123456789ABCDEF> <0123456789ABCDEF0123456789ABCDEF>] >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	return b.Bytes()
}

func TestPasswordOpen_SentinelsAreDistinct(t *testing.T) {
	if ErrEncryptedPDF.Error() != "encrypted PDF: password required" {
		t.Errorf("ErrEncryptedPDF text = %q", ErrEncryptedPDF.Error())
	}
	if ErrWrongPassword.Error() != "encrypted PDF: wrong password" {
		t.Errorf("ErrWrongPassword text = %q", ErrWrongPassword.Error())
	}
	if ErrUnsupportedEncryption.Error() != "encrypted PDF: unsupported security handler" {
		t.Errorf("ErrUnsupportedEncryption text = %q", ErrUnsupportedEncryption.Error())
	}
	all := map[string]error{
		"ErrEncryptedPDF":          ErrEncryptedPDF,
		"ErrWrongPassword":         ErrWrongPassword,
		"ErrUnsupportedEncryption": ErrUnsupportedEncryption,
		"ErrMalformedPDF":          ErrMalformedPDF,
		"ErrUnsupportedPDF":        ErrUnsupportedPDF,
	}
	for an, a := range all {
		for bn, b := range all {
			if an != bn && errors.Is(a, b) {
				t.Errorf("errors.Is(%s, %s) = true, want the sentinels distinct", an, bn)
			}
		}
	}
}

func TestPasswordOpen_UnsupportedSecurityHandler(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pubsec.pdf")
	if err := os.WriteFile(path, pubSecPDF(), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, in := range []pwInput{inputNone, inputUser, inputExplicitEmpty} {
		t.Run(in.label, func(t *testing.T) {
			ins := NewInspector()
			_, err := openWith(ins, "pubsec", path, in)
			if !errors.Is(err, ErrUnsupportedEncryption) {
				t.Fatalf("error = %v, want ErrUnsupportedEncryption", err)
			}
			for _, other := range []error{ErrMalformedPDF, ErrEncryptedPDF, ErrWrongPassword} {
				if errors.Is(err, other) {
					t.Errorf("error %v also matches %v", err, other)
				}
			}
			if !strings.Contains(err.Error(), "Adobe.PubSec") {
				t.Errorf("error = %q, want pdfcpu's reason naming the Adobe.PubSec filter", err.Error())
			}
			if in.value != "" && strings.Contains(err.Error(), in.value) {
				t.Errorf("error text %q carries the supplied password", err.Error())
			}
		})
	}
}

func TestPasswordOpen_MalformedStaysMalformed(t *testing.T) {
	path := filepath.Join(testdataDir(t), "malformed.pdf")
	for _, in := range []pwInput{inputNone, inputUser} {
		t.Run(in.label, func(t *testing.T) {
			_, err := openWith(NewInspector(), "bad", path, in)
			if !errors.Is(err, ErrMalformedPDF) {
				t.Fatalf("error = %v, want ErrMalformedPDF", err)
			}
			for _, other := range []error{ErrEncryptedPDF, ErrWrongPassword, ErrUnsupportedEncryption} {
				if errors.Is(err, other) {
					t.Errorf("error %v also matches %v", err, other)
				}
			}
		})
	}
}

func TestPasswordOpen_PdfcpuCheckParsesWithTheStoredCredentials(t *testing.T) {
	ins := NewInspector()
	const tab = "check"
	info, err := ins.OpenWithPassword(tab, encryptionFixture(t, "aes-256-r6-user-owner.pdf"), "userpw")
	if err != nil {
		t.Fatalf("OpenWithPassword: %v", err)
	}
	defer func() { _ = ins.Close(tab) }()
	if info.AuthenticatedAs != roleUser {
		t.Fatalf("AuthenticatedAs = %q, want %q", info.AuthenticatedAs, roleUser)
	}
	attempts, parses := pdfReadAttempts.Load(), pdfcpuCheckParses.Load()
	res, err := ins.Validate(tab, ProfilePdfcpu)
	if err != nil {
		t.Fatalf("Validate pdfcpu: %v", err)
	}
	if n := pdfcpuCheckParses.Load() - parses; n != 1 {
		t.Errorf("pdfcpu check parses = %d, want 1", n)
	}
	if n := pdfReadAttempts.Load() - attempts; n != 1 {
		t.Errorf("pdfcpu reads during the check = %d, want 1 (the stored credentials, no trial)", n)
	}
	if res.Summary.Info != 0 {
		t.Errorf("check degraded on a password-opened file: %+v", res.Problems)
	}
	assertBothRulesEvaluated(t, res)
}

func TestPasswordOpen_SASLprepMapsZeroWidthSpaceToNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "saslprep.pdf")
	conf := pdfcpu_model.NewAESConfiguration("abpass", "ownerpw", 256)
	if err := pdfcpu_api.EncryptFile(context.Background(), filepath.Join(testdataDir(t), "minimal.pdf"), path, conf); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	ins := NewInspector()
	info, err := ins.OpenWithPassword("sasl", path, "a\u200bbpass")
	if err != nil {
		t.Fatalf("user password with U+200B did not open a file encrypted with %q: %v (pdfcpu's SASLprep must map U+200B, zero width space, to nothing)", "abpass", err)
	}
	defer func() { _ = ins.Close("sasl") }()
	if info.AuthenticatedAs != roleUser {
		t.Errorf("AuthenticatedAs = %q, want %q", info.AuthenticatedAs, roleUser)
	}
}

// rc4File encrypts content-stream.pdf with RC4-128 (R4), whose passwords
// pdfcpu hashes as the bytes given, into a temporary file.
func rc4File(t *testing.T, userPW, ownerPW string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rc4.pdf")
	conf := pdfcpu_model.NewRC4Configuration(userPW, ownerPW, 128)
	if err := pdfcpu_api.EncryptFile(context.Background(), filepath.Join(testdataDir(t), "content-stream.pdf"), path, conf); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	return path
}

// An R2-R4 user password that is the single byte 0xFF does not match the
// owner attempts' placeholder user password, so the file still needs its
// password and opens as user with it.
func TestPasswordOpen_UserPasswordByteFFIsNotTheOwnerPlaceholder(t *testing.T) {
	path := rc4File(t, "\xff", "ownerpw")
	ins := NewInspector()
	if _, err := ins.Open("ff-none", path); !errors.Is(err, ErrEncryptedPDF) {
		t.Fatalf("Open with no password: err = %v, want ErrEncryptedPDF", err)
	}
	for _, pw := range []string{"\xff", "\u00ff"} {
		info, err := ins.OpenWithPassword("ff", path, pw)
		if err != nil {
			t.Fatalf("OpenWithPassword(%q): %v", pw, err)
		}
		if info.AuthenticatedAs != roleUser {
			t.Errorf("OpenWithPassword(%q): AuthenticatedAs = %q, want %q", pw, info.AuthenticatedAs, roleUser)
		}
		checkDecrypted(t, ins, "ff", info)
		_ = ins.Close("ff")
	}
}

// A non-ASCII password typed as UTF-8 opens an R2-R4 file whose password was
// written in Latin-1, with the role of the entry it matches.
func TestPasswordOpen_NonASCIIPasswordMatchesLatin1OnRC4(t *testing.T) {
	for _, tc := range []struct {
		name, userPW, ownerPW, typed, role string
	}{
		{"user", "caf\xe9", "ownerpw", "caf\u00e9", roleUser},
		{"owner", "userpw", "pr\xfcf", "pr\u00fcf", roleOwner},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := rc4File(t, tc.userPW, tc.ownerPW)
			ins := NewInspector()
			info, err := ins.OpenWithPassword("latin1", path, tc.typed)
			if err != nil {
				t.Fatalf("OpenWithPassword(%q): %v", tc.typed, err)
			}
			defer func() { _ = ins.Close("latin1") }()
			if info.AuthenticatedAs != tc.role {
				t.Errorf("AuthenticatedAs = %q, want %q", info.AuthenticatedAs, tc.role)
			}
			checkDecrypted(t, ins, "latin1", info)
			checkPasswordCleared(t, ins, "latin1")
		})
	}
}

// A non-ASCII UTF-8 password still opens an AES-256 file, which hashes it as
// UTF-8, and a wrong non-ASCII password is still a wrong password.
func TestPasswordOpen_NonASCIIPasswordOnAES256(t *testing.T) {
	path := filepath.Join(t.TempDir(), "aes.pdf")
	conf := pdfcpu_model.NewAESConfiguration("caf\u00e9", "ownerpw", 256)
	if err := pdfcpu_api.EncryptFile(context.Background(), filepath.Join(testdataDir(t), "content-stream.pdf"), path, conf); err != nil {
		t.Fatalf("encrypt: %v", err)
	}
	ins := NewInspector()
	info, err := ins.OpenWithPassword("utf8", path, "caf\u00e9")
	if err != nil {
		t.Fatalf("OpenWithPassword: %v", err)
	}
	defer func() { _ = ins.Close("utf8") }()
	if info.AuthenticatedAs != roleUser {
		t.Errorf("AuthenticatedAs = %q, want %q", info.AuthenticatedAs, roleUser)
	}
	if _, err := ins.OpenWithPassword("utf8-wrong", path, "caf\u00e8"); !errors.Is(err, ErrWrongPassword) {
		t.Errorf("wrong non-ASCII password: err = %v, want ErrWrongPassword", err)
	}
}

func TestLatin1Password(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"", "", false},
		{"ascii", "", false},
		{"caf\u00e9", "caf\xe9", true},
		{"\u00ff", "\xff", true},
		{"\u00a0x", "", false},
		{"\u0080", "", false},
		{"\u65e5\u672c", "", false},
		{"caf\xe9", "", false},
	} {
		got, ok := latin1Password(tc.in)
		if got != tc.want || ok != tc.ok {
			t.Errorf("latin1Password(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}

// writeWithShortUE copies the R6 user-owner fixture with its /UE string one
// byte short (the last hex pair blanked, so no offset moves) and returns the
// copy's path.
func writeWithShortUE(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(encryptionFixture(t, "aes-256-r6-user-owner.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	start := bytes.Index(data, []byte("/UE <"))
	if start < 0 {
		t.Fatal("fixture has no /UE hex string")
	}
	end := bytes.IndexByte(data[start:], '>')
	if end < 0 {
		t.Fatal("unterminated /UE hex string")
	}
	end += start
	data[end-1], data[end-2] = ' ', ' '
	p := filepath.Join(t.TempDir(), "short-ue.pdf")
	if err := os.WriteFile(p, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// An /UE of the wrong length is malformed, with or without the right
// password, never a password problem.
func TestPasswordOpen_BrokenEncryptionDictionaryIsMalformed(t *testing.T) {
	path := writeWithShortUE(t)
	for _, in := range []pwInput{inputNone, inputUser} {
		t.Run(in.label, func(t *testing.T) {
			_, err := openWith(NewInspector(), "short-ue", path, in)
			if !errors.Is(err, ErrMalformedPDF) {
				t.Fatalf("error = %v, want ErrMalformedPDF", err)
			}
			for _, other := range []error{ErrEncryptedPDF, ErrWrongPassword} {
				if errors.Is(err, other) {
					t.Errorf("error %v also matches %v", err, other)
				}
			}
		})
	}
}

// A password SASLprep rejects (a control character) is a wrong password on
// AES-256, not a malformed file.
func TestPasswordOpen_PasswordSASLprepRejectsIsWrong(t *testing.T) {
	for _, name := range []string{"aes-256-r5-user-owner.pdf", "aes-256-r6-user-owner.pdf"} {
		t.Run(name, func(t *testing.T) {
			_, err := NewInspector().OpenWithPassword("prep", encryptionFixture(t, name), "bad\u0007pw")
			if !errors.Is(err, ErrWrongPassword) {
				t.Fatalf("error = %v, want ErrWrongPassword", err)
			}
		})
	}
}

// Only a wrong password and a SASLprep refusal count as a mismatch; any other
// failure pdfcpu wraps in its password validation is a damaged file. The
// messages are the ones pdfcpu v0.16.4 and xdg-go/stringprep produce.
func TestIsPasswordMismatch(t *testing.T) {
	cases := []struct {
		err  error
		want bool
	}{
		{pdfcpu.ErrWrongPassword, true},
		{fmt.Errorf("validate user password: %w", errors.New("pdfcpu: SASLprep: invalid UTF-8")), true},
		{fmt.Errorf("validate owner password: %w", errors.New("prohibited character (rune: '\\u0007')")), true},
		{fmt.Errorf("validate user password: %w", errors.New("UE: invalid length")), false},
		{fmt.Errorf("validate owner password: %w", errors.New("crypto/rc4: invalid key size 0")), false},
		{errors.New("xref: corrupt"), false},
	}
	for _, c := range cases {
		if got := isPasswordMismatch(c.err); got != c.want {
			t.Errorf("isPasswordMismatch(%q) = %v, want %v", c.err, got, c.want)
		}
	}
}
