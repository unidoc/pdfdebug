package signature_decomposition_test

// Builders for the field-ref, repeated-ref, /Contents length, rsa_sha1
// DigestInfo and document-timestamp cases: in-test PDFs with real RSA
// signatures and real RFC 3161 tokens, plus readers for the committed
// fixtures in testdata/.

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"math/big"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	gapSignerCN = "Gap Test Signer"
	gapCACN     = "Gap Test Root CA"
	gapOrg      = "UniDoc Gap Tests"
	tsaCN       = "pdfdebug Test TSA"
	tsaOrg      = "UniDoc Test"
	tsaDN       = "CN=pdfdebug Test TSA,O=UniDoc Test"
	tsGenTime   = "20261026081530.5Z"
	tsGenTimeJS = "2026-10-26T08:15:30.5Z"
)

var (
	oidSHA1      = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
	oidSHA512    = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}
	oidRIPEMD160 = asn1.ObjectIdentifier{1, 3, 36, 3, 2, 1}
	oidTSTInfo   = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 4}
	oidCtAttr    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 3}
	oidMdAttr    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}
	oidTSPolicy  = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 99999, 1}
)

// --- DER helpers -------------------------------------------------------------

func derLen(n int) []byte {
	switch {
	case n < 0x80:
		return []byte{byte(n)}
	case n < 0x100:
		return []byte{0x81, byte(n)}
	case n < 0x10000:
		return []byte{0x82, byte(n >> 8), byte(n)}
	default:
		return []byte{0x83, byte(n >> 16), byte(n >> 8), byte(n)}
	}
}

// tlv encodes one definite-length element with a single-byte tag.
func tlv(tag byte, parts ...[]byte) []byte {
	content := bytes.Join(parts, nil)
	out := append([]byte{tag}, derLen(len(content))...)
	return append(out, content...)
}

func mustDER(t *testing.T, v any) []byte {
	t.Helper()
	b, err := asn1.Marshal(v)
	if err != nil {
		t.Fatalf("asn1.Marshal: %v", err)
	}
	return b
}

func algIDDER(t *testing.T, oid asn1.ObjectIdentifier) []byte {
	return tlv(0x30, mustDER(t, oid), []byte{0x05, 0x00})
}

// --- PKI ---------------------------------------------------------------------

type gapPKI struct {
	caKey    *rsa.PrivateKey
	caCert   *x509.Certificate
	caDER    []byte
	leafKey  *rsa.PrivateKey
	leafCert *x509.Certificate
	leafDER  []byte
	ecDER    []byte // leaf with an ECDSA P-256 key, issued by the CA
	bigDER   []byte // leaf with a 16400-bit RSA modulus, issued by the CA
	tsaKey   *rsa.PrivateKey
	tsaCert  *x509.Certificate
	tsaDER   []byte
}

var (
	gapPKIOnce sync.Once
	gapPKIVal  *gapPKI
	gapPKIErr  error
)

func gapFixturePKI(t *testing.T) *gapPKI {
	t.Helper()
	gapPKIOnce.Do(func() { gapPKIVal, gapPKIErr = newGapPKI() })
	if gapPKIErr != nil {
		t.Fatalf("gap PKI generation failed: %v", gapPKIErr)
	}
	return gapPKIVal
}

func newGapPKI() (*gapPKI, error) {
	nb := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	na := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	caTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(88001), Subject: pkix.Name{CommonName: gapCACN, Organization: []string{gapOrg}},
		NotBefore: nb, NotAfter: na, IsCA: true, KeyUsage: x509.KeyUsageCertSign, BasicConstraintsValid: true,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		return nil, err
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return nil, err
	}
	issue := func(serial int64, name pkix.Name, pub any) ([]byte, error) {
		tmpl := &x509.Certificate{SerialNumber: big.NewInt(serial), Subject: name, NotBefore: nb, NotAfter: na,
			KeyUsage: x509.KeyUsageDigitalSignature}
		return x509.CreateCertificate(rand.Reader, tmpl, caCert, pub, caKey)
	}

	leafKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	leafDER, err := issue(88002, pkix.Name{CommonName: gapSignerCN, Organization: []string{gapOrg}}, &leafKey.PublicKey)
	if err != nil {
		return nil, err
	}
	leafCert, err := x509.ParseCertificate(leafDER)
	if err != nil {
		return nil, err
	}

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, err
	}
	ecDER, err := issue(88003, pkix.Name{CommonName: "Gap Test EC Signer", Organization: []string{gapOrg}}, &ecKey.PublicKey)
	if err != nil {
		return nil, err
	}

	// A 16400-bit odd modulus needs no private key: the CA signs the template.
	nb16400 := make([]byte, 2050)
	if _, err := rand.Read(nb16400); err != nil {
		return nil, err
	}
	nb16400[0] |= 0x80
	nb16400[len(nb16400)-1] |= 1
	bigPub := &rsa.PublicKey{N: new(big.Int).SetBytes(nb16400), E: 65537}
	bigDER, err := issue(88004, pkix.Name{CommonName: "Gap Test Huge Modulus", Organization: []string{gapOrg}}, bigPub)
	if err != nil {
		return nil, err
	}

	tsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	tsaDER, err := issue(88005, pkix.Name{CommonName: tsaCN, Organization: []string{tsaOrg}}, &tsaKey.PublicKey)
	if err != nil {
		return nil, err
	}
	tsaCert, err := x509.ParseCertificate(tsaDER)
	if err != nil {
		return nil, err
	}
	return &gapPKI{caKey: caKey, caCert: caCert, caDER: caDER, leafKey: leafKey, leafCert: leafCert, leafDER: leafDER,
		ecDER: ecDER, bigDER: bigDER, tsaKey: tsaKey, tsaCert: tsaCert, tsaDER: tsaDER}, nil
}

// --- PDF assembly ------------------------------------------------------------

// gapSigDict renders a signature dictionary with a fixed-width /ByteRange
// placeholder and a zero-filled /Contents of hexCap hex digits.
func gapSigDict(typ, subFilter string, hexCap int, extra string) string {
	return "<< /Type /" + typ + " /Filter /Adobe.PPKLite /SubFilter /" + subFilter +
		" /ByteRange [0000000000 0000000000 0000000000 0000000000]" +
		" /Contents <" + strings.Repeat("0", hexCap) + "> " + extra + " >>"
}

// oneFieldObjs is the default layout: 1 Catalog, 2 Pages, 3 Page, 4 merged
// field/widget /T (Sig1) with /V 5 0 R, 5 the signature dictionary.
func oneFieldObjs(sigDict string) []string {
	return []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /SigFlags 3 >> >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R] >>\nendobj\n",
		"4 0 obj\n<< /Type /Annot /Subtype /Widget /FT /Sig /T (Sig1) /Rect [0 0 0 0] /P 3 0 R /F 132 /V 5 0 R >>\nendobj\n",
		"5 0 obj\n" + sigDict + "\nendobj\n",
	}
}

// gapPDF assembles objs, fills /ByteRange around the single /Contents hole,
// and writes payload(signed bytes) into the hole. With cut, a payload longer
// than the hole is cut to the hole size; otherwise it fails the test.
func gapPDF(t *testing.T, objs []string, payload func(signed []byte) []byte, cut bool) []byte {
	t.Helper()
	file := assemblePDF(objs)
	ci := bytes.Index(file, []byte("/Contents <"))
	if ci < 0 {
		t.Fatal("gap fixture: no /Contents placeholder")
	}
	holeStart := ci + len("/Contents ")
	closeAt := bytes.IndexByte(file[holeStart:], '>')
	hexCap := closeAt - 1
	holeEnd := holeStart + closeAt + 1
	br := []byte("[" + pad10(0) + " " + pad10(holeStart) + " " + pad10(holeEnd) + " " + pad10(len(file)-holeEnd) + "]")
	bi := bytes.Index(file, []byte("/ByteRange ["))
	if bi < 0 {
		t.Fatal("gap fixture: no /ByteRange placeholder")
	}
	copy(file[bi+len("/ByteRange "):], br)
	signed := append(append([]byte{}, file[:holeStart]...), file[holeEnd:]...)
	hx := hex.EncodeToString(payload(signed))
	if len(hx) > hexCap {
		if !cut {
			t.Fatalf("gap fixture: payload of %d hex digits exceeds the %d-digit hole", len(hx), hexCap)
		}
		hx = hx[:hexCap]
	}
	copy(file[holeStart+1:], hx)
	return file
}

// pdfLiteral writes b as a PDF literal string escaped the way UniPDF escapes:
// \n \r \t \b \f ( ) and backslash; every other byte is written raw.
func pdfLiteral(b []byte) string {
	var sb strings.Builder
	sb.WriteByte('(')
	for _, c := range b {
		switch c {
		case '\n':
			sb.WriteString(`\n`)
		case '\r':
			sb.WriteString(`\r`)
		case '\t':
			sb.WriteString(`\t`)
		case '\b':
			sb.WriteString(`\b`)
		case '\f':
			sb.WriteString(`\f`)
		case '(', ')', '\\':
			sb.WriteByte('\\')
			sb.WriteByte(c)
		default:
			sb.WriteByte(c)
		}
	}
	sb.WriteByte(')')
	return sb.String()
}

func pdfHex(b []byte) string { return "<" + hex.EncodeToString(b) + ">" }

// --- adbe.x509.rsa_sha1 ------------------------------------------------------

// rsaSHA1PDF builds one adbe.x509.rsa_sha1 field with the given /Cert value
// and a /Contents produced by contents(signed bytes).
func rsaSHA1PDF(t *testing.T, cert string, contents func(signed []byte) []byte) []byte {
	t.Helper()
	sig := gapSigDict("Sig", "adbe.x509.rsa_sha1", 8192, "/M (D:20261021120000+00'00') /Cert "+cert)
	return gapPDF(t, oneFieldObjs(sig), contents, false)
}

// pkcs1OctetString signs the hash of signed with key (PKCS#1 v1.5) and wraps
// the signature in a DER OCTET STRING, as UniPDF writes /Contents.
func pkcs1OctetString(t *testing.T, key *rsa.PrivateKey, h crypto.Hash) func([]byte) []byte {
	return func(signed []byte) []byte {
		var digest []byte
		switch h {
		case crypto.SHA1:
			d := sha1.Sum(signed)
			digest = d[:]
		case crypto.SHA256:
			d := sha256.Sum256(signed)
			digest = d[:]
		case crypto.SHA512:
			d := sha512.Sum512(signed)
			digest = d[:]
		default:
			t.Fatalf("unsupported hash %v", h)
		}
		s, err := rsa.SignPKCS1v15(rand.Reader, key, h, digest)
		if err != nil {
			t.Fatalf("PKCS#1 sign: %v", err)
		}
		return mustDER(t, s)
	}
}

// pkcs1Block builds an encoded message 00 01 FF..FF 00 DigestInfo of k bytes.
func pkcs1Block(t *testing.T, k int, blockType byte, digestInfo []byte) []byte {
	t.Helper()
	ps := k - 3 - len(digestInfo)
	if ps < 8 {
		t.Fatalf("pkcs1Block: modulus too small for the DigestInfo")
	}
	em := []byte{0x00, blockType}
	em = append(em, bytes.Repeat([]byte{0xFF}, ps)...)
	em = append(em, 0x00)
	return append(em, digestInfo...)
}

// rawRSASign applies the private exponent to em directly (no padding added)
// and left-pads the result to the modulus size.
func rawRSASign(key *rsa.PrivateKey, em []byte) []byte {
	s := new(big.Int).Exp(new(big.Int).SetBytes(em), key.D, key.N)
	k := key.Size()
	out := make([]byte, k)
	s.FillBytes(out)
	return out
}

// --- RFC 3161 tokens ---------------------------------------------------------

// tstOpt shapes a TSTInfo and the token around it.
type tstOpt struct {
	imprintOID   asn1.ObjectIdentifier // default SHA-256
	genTime      string                // default tsGenTime
	tsa          []byte                // GeneralName element; nil = default directoryName, omitTSA drops it
	omitTSA      bool
	bigSerial    bool                  // 20-byte serialNumber and nonce
	eContentType asn1.ObjectIdentifier // default id-ct-TSTInfo
	detached     bool                  // no eContent
	tstInfoBER   bool                  // TSTInfo with an indefinite top-level length
}

func tsaDirName(t *testing.T) []byte {
	name := pkix.Name{CommonName: tsaCN, Organization: []string{tsaOrg}}
	return tlv(0xA4, mustDER(t, name.ToRDNSequence()))
}

// tstInfoDER builds the TSTInfo of RFC 3161 2.4.2 over imprint.
func tstInfoDER(t *testing.T, o tstOpt, imprint []byte) []byte {
	t.Helper()
	oid := o.imprintOID
	if oid == nil {
		oid = oidSHA256
	}
	gt := o.genTime
	if gt == "" {
		gt = tsGenTime
	}
	serial := big.NewInt(4242)
	nonce := big.NewInt(77)
	if o.bigSerial {
		serial = new(big.Int).SetBytes(bytes.Repeat([]byte{0x7A}, 20))
		nonce = new(big.Int).SetBytes(bytes.Repeat([]byte{0x5C}, 20))
	}
	parts := [][]byte{
		mustDER(t, 1),
		mustDER(t, oidTSPolicy),
		tlv(0x30, algIDDER(t, oid), tlv(0x04, imprint)),
		mustDER(t, serial),
		tlv(0x18, []byte(gt)),
		tlv(0x30, mustDER(t, 1)), // accuracy { seconds 1 }
		mustDER(t, nonce),
	}
	if !o.omitTSA {
		gn := o.tsa
		if gn == nil {
			gn = tsaDirName(t)
		}
		parts = append(parts, tlv(0xA0, gn))
	}
	if o.tstInfoBER {
		out := []byte{0x30, 0x80}
		out = append(out, bytes.Join(parts, nil)...)
		return append(out, 0x00, 0x00)
	}
	return tlv(0x30, parts...)
}

// timestampToken builds a ContentInfo(SignedData) RFC 3161 token: TSTInfo
// imprint over signed, SHA-512 SignerInfo with contentType and messageDigest
// signed attributes, RSA-signed by the TSA certificate.
func timestampToken(t *testing.T, p *gapPKI, o tstOpt, signed []byte) []byte {
	t.Helper()
	oid := o.imprintOID
	var imprint []byte
	switch {
	case oid == nil || oid.Equal(oidSHA256):
		d := sha256.Sum256(signed)
		imprint = d[:]
	case oid.Equal(oidSHA512):
		d := sha512.Sum512(signed)
		imprint = d[:]
	default:
		imprint = bytes.Repeat([]byte{0x11}, 20)
	}
	tst := tstInfoDER(t, o, imprint)
	ect := o.eContentType
	if ect == nil {
		ect = oidTSTInfo
	}
	encap := [][]byte{mustDER(t, ect)}
	if !o.detached {
		encap = append(encap, tlv(0xA0, tlv(0x04, tst)))
	}
	md := sha512.Sum512(tst)
	attrs := bytes.Join([][]byte{
		tlv(0x30, mustDER(t, oidCtAttr), tlv(0x31, mustDER(t, ect))),
		tlv(0x30, mustDER(t, oidMdAttr), tlv(0x31, tlv(0x04, md[:]))),
	}, nil)
	attrDigest := sha512.Sum512(tlv(0x31, attrs))
	sigVal, err := rsa.SignPKCS1v15(rand.Reader, p.tsaKey, crypto.SHA512, attrDigest[:])
	if err != nil {
		t.Fatalf("token sign: %v", err)
	}
	signerInfo := tlv(0x30,
		mustDER(t, 1),
		tlv(0x30, p.tsaCert.RawIssuer, mustDER(t, p.tsaCert.SerialNumber)),
		algIDDER(t, oidSHA512),
		tlv(0xA0, attrs),
		algIDDER(t, oidRSAEncryption),
		tlv(0x04, sigVal),
	)
	sd := tlv(0x30,
		mustDER(t, 3),
		tlv(0x31, algIDDER(t, oidSHA512)),
		tlv(0x30, encap...),
		tlv(0xA0, p.tsaDER, p.caDER),
		tlv(0x31, signerInfo),
	)
	return tlv(0x30, mustDER(t, oidSignedData), tlv(0xA0, sd))
}

// docTimestampPDF builds one ETSI.RFC3161 document timestamp field.
func docTimestampPDF(t *testing.T, o tstOpt) []byte {
	t.Helper()
	p := gapFixturePKI(t)
	sig := gapSigDict("DocTimeStamp", "ETSI.RFC3161", 12288, "")
	return gapPDF(t, oneFieldObjs(sig), func(signed []byte) []byte { return timestampToken(t, p, o, signed) }, false)
}

// cmsPDF builds a pkcs7.detached signature over objs, whose signature
// dictionary must come from gapSigDict.
func cmsPDF(t *testing.T, objs []string, cut bool) []byte {
	t.Helper()
	p := fixturePKI(t)
	return gapPDF(t, objs, func(signed []byte) []byte {
		d := sha256.Sum256(signed)
		return p.cmsDER(t, d[:])
	}, cut)
}

// --- committed fixtures ------------------------------------------------------

// committedFixture returns the path of a testdata/ file, failing when the
// generator has not written it yet.
func committedFixture(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(testdataDir(t), name)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("fixture %s is missing: generate it with `go test -run TestGenerateFixtures` in testdata/ and commit it (%v)", name, err)
	}
	return path
}

// firstContents returns the decoded first /Contents hex string of a file.
func firstContents(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	start := bytes.Index(data, []byte("/Contents <"))
	if start < 0 {
		t.Fatalf("%s: no /Contents hex string", path)
	}
	start += len("/Contents <")
	end := bytes.IndexByte(data[start:], '>')
	if end < 0 {
		t.Fatalf("%s: unterminated /Contents hex string", path)
	}
	raw, err := hex.DecodeString(strings.Map(func(r rune) rune {
		if strings.ContainsRune(" \t\r\n", r) {
			return -1
		}
		return r
	}, string(data[start:start+end])))
	if err != nil {
		t.Fatalf("%s: /Contents is not hex: %v", path, err)
	}
	return raw
}

// --- output readers ----------------------------------------------------------

// dumpJSON runs `dump signatures --json` on path and returns the entries.
func dumpJSON(t *testing.T, path string) []map[string]any {
	t.Helper()
	stdout, stderr, ec := runCLI(t, buildCLI(t), "dump", "signatures", "--json", path)
	if ec != 0 {
		t.Fatalf("dump signatures --json %s: exit %d (stderr: %s)", filepath.Base(path), ec, stderr)
	}
	return sigArray(t, stdout)
}

// dumpPlain runs `dump signatures` on path and returns the plain text.
func dumpPlain(t *testing.T, path string) string {
	t.Helper()
	stdout, stderr, ec := runCLI(t, buildCLI(t), "dump", "signatures", path)
	if ec != 0 {
		t.Fatalf("dump signatures %s: exit %d (stderr: %s)", filepath.Base(path), ec, stderr)
	}
	return stdout
}

// plainRows returns the values of every "label:" row in plain output.
func plainRows(out, label string) []string {
	var vals []string
	for _, line := range strings.Split(out, "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, label+":") {
			vals = append(vals, strings.TrimSpace(s[len(label)+1:]))
		}
	}
	return vals
}

// rowIndex returns the line index of the first "label:" row, or -1.
func rowIndex(out, label string) int {
	for i, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), label+":") {
			return i
		}
	}
	return -1
}

// getNum returns m[key] as an int and whether it is a JSON number.
func getNum(m map[string]any, key string) (int, bool) {
	f, ok := m[key].(float64)
	return int(f), ok
}

// notes returns the entry's notes as strings.
func notes(e map[string]any) []string {
	var out []string
	arr, _ := e["notes"].([]any)
	for _, v := range arr {
		if s, ok := v.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// notesWithPrefix returns the notes that start with prefix.
func notesWithPrefix(e map[string]any, prefix string) []string {
	var out []string
	for _, n := range notes(e) {
		if strings.HasPrefix(n, prefix) {
			out = append(out, n)
		}
	}
	return out
}

// hasNote reports whether a note equals want.
func hasNote(e map[string]any, want string) bool {
	for _, n := range notes(e) {
		if n == want {
			return true
		}
	}
	return false
}

// repeatedRef is one decoded repeatedRefs element.
type repeatedRef struct {
	Ref   string
	In    string
	Count int
}

// repeatedRefs decodes e["repeatedRefs"]; nil when absent.
func repeatedRefs(e map[string]any) []repeatedRef {
	arr, _ := e["repeatedRefs"].([]any)
	var out []repeatedRef
	for _, v := range arr {
		m, _ := v.(map[string]any)
		n, _ := getNum(m, "count")
		out = append(out, repeatedRef{Ref: getStr(m, "ref"), In: getStr(m, "in"), Count: n})
	}
	return out
}

// certSubjects returns the subjects of e["certificates"] in order.
func certSubjects(e map[string]any) []string {
	arr, _ := e["certificates"].([]any)
	var out []string
	for _, v := range arr {
		m, _ := v.(map[string]any)
		out = append(out, getStr(m, "subject"))
	}
	return out
}

// entryByName returns the entry with fieldName name.
func entryByName(t *testing.T, arr []map[string]any, name string) map[string]any {
	t.Helper()
	for _, e := range arr {
		if getStr(e, "fieldName") == name {
			return e
		}
	}
	t.Fatalf("no entry named %q in %d entries", name, len(arr))
	return nil
}
