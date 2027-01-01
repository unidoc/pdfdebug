package testdata_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pdfcpu_api "github.com/pdfcpu/pdfcpu/pkg/api"
	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// minimalPDFContent returns a valid single-page PDF as raw bytes.
func minimalPDFContent() []byte {
	pdf := "%PDF-1.4\n"

	obj1 := "1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n\n"
	obj2 := "2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n\n"
	obj3 := "3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\n\n"

	body := pdf + obj1 + obj2 + obj3

	o1 := len(pdf)
	o2 := o1 + len(obj1)
	o3 := o2 + len(obj2)
	xrefOffset := len(body)

	xref := fmt.Sprintf("xref\n0 4\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n",
		o1, o2, o3)
	trailer := fmt.Sprintf("trailer\n<< /Size 4 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)

	return []byte(body + xref + trailer)
}

// multipagePDFContent returns a valid 3-page PDF as raw bytes.
func multipagePDFContent() []byte {
	pdf := "%PDF-1.4\n"

	obj1 := "1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n\n"
	obj2 := "2 0 obj\n<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>\nendobj\n\n"
	obj3 := "3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\n\n"
	obj4 := "4 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\n\n"
	obj5 := "5 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\n\n"

	body := pdf + obj1 + obj2 + obj3 + obj4 + obj5

	o1 := len(pdf)
	o2 := o1 + len(obj1)
	o3 := o2 + len(obj2)
	o4 := o3 + len(obj3)
	o5 := o4 + len(obj4)
	xrefOffset := len(body)

	xref := fmt.Sprintf("xref\n0 6\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n",
		o1, o2, o3, o4, o5)
	trailer := fmt.Sprintf("trailer\n<< /Size 6 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)

	return []byte(body + xref + trailer)
}

// pageCountMismatchPDFContent returns a PDF whose root /Count says 3 over two
// page leaves.
func pageCountMismatchPDFContent() []byte {
	pdf := "%PDF-1.4\n"

	obj1 := "1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n\n"
	obj2 := "2 0 obj\n<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 3 >>\nendobj\n\n"
	obj3 := "3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\n\n"
	obj4 := "4 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\n\n"

	body := pdf + obj1 + obj2 + obj3 + obj4

	o1 := len(pdf)
	o2 := o1 + len(obj1)
	o3 := o2 + len(obj2)
	o4 := o3 + len(obj3)
	xrefOffset := len(body)

	xref := fmt.Sprintf("xref\n0 5\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n",
		o1, o2, o3, o4)
	trailer := fmt.Sprintf("trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)

	return []byte(body + xref + trailer)
}

// contentStreamPDFContent returns a valid single-page PDF with a content stream.
func contentStreamPDFContent() []byte {
	pdf := "%PDF-1.4\n"

	stream := "BT /F1 12 Tf 100 700 Td (Hello World) Tj ET"
	streamLen := len(stream)

	obj1 := "1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n\n"
	obj2 := "2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n\n"
	obj3 := fmt.Sprintf("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>\nendobj\n\n")
	obj4 := fmt.Sprintf("4 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n\n", streamLen, stream)

	body := pdf + obj1 + obj2 + obj3 + obj4

	o1 := len(pdf)
	o2 := o1 + len(obj1)
	o3 := o2 + len(obj2)
	o4 := o3 + len(obj3)
	xrefOffset := len(body)

	xref := fmt.Sprintf("xref\n0 5\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n",
		o1, o2, o3, o4)
	trailer := fmt.Sprintf("trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)

	return []byte(body + xref + trailer)
}

// emptyStreamPDFContent returns a valid single-page PDF with a zero-length content stream.
func emptyStreamPDFContent() []byte {
	pdf := "%PDF-1.4\n"

	stream := ""
	streamLen := len(stream)

	obj1 := "1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n\n"
	obj2 := "2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n\n"
	obj3 := fmt.Sprintf("3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>\nendobj\n\n")
	obj4 := fmt.Sprintf("4 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n\n", streamLen, stream)

	body := pdf + obj1 + obj2 + obj3 + obj4

	o1 := len(pdf)
	o2 := o1 + len(obj1)
	o3 := o2 + len(obj2)
	o4 := o3 + len(obj3)
	xrefOffset := len(body)

	xref := fmt.Sprintf("xref\n0 5\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n",
		o1, o2, o3, o4)
	trailer := fmt.Sprintf("trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)

	return []byte(body + xref + trailer)
}

// imageXObjectPDFContent returns a valid single-page PDF with an embedded
// DCTDecode (JPEG) XObject image. The image is 4x4 pixels, DeviceRGB, 8bpc.
func imageXObjectPDFContent() []byte {
	// Create a 4x4 JPEG image
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.Set(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	var jpegBuf bytes.Buffer
	_ = jpeg.Encode(&jpegBuf, img, &jpeg.Options{Quality: 90})
	jpegBytes := jpegBuf.Bytes()

	pdf := "%PDF-1.4\n"

	obj1 := "1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n\n"
	obj2 := "2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n\n"
	obj3 := "3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /XObject << /Im0 4 0 R >> >> >>\nendobj\n\n"
	obj4 := fmt.Sprintf("4 0 obj\n<< /Type /XObject /Subtype /Image /Width 4 /Height 4 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Filter /DCTDecode /Length %d >>\nstream\n", len(jpegBytes))
	obj4end := "\nendstream\nendobj\n\n"

	body := pdf + obj1 + obj2 + obj3 + obj4
	bodyBytes := []byte(body)
	bodyBytes = append(bodyBytes, jpegBytes...)
	bodyBytes = append(bodyBytes, []byte(obj4end)...)

	o1 := len(pdf)
	o2 := o1 + len(obj1)
	o3 := o2 + len(obj2)
	o4 := o3 + len(obj3)
	xrefOffset := len(bodyBytes)

	xref := fmt.Sprintf("xref\n0 5\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n",
		o1, o2, o3, o4)
	trailer := fmt.Sprintf("trailer\n<< /Size 5 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)

	bodyBytes = append(bodyBytes, []byte(xref+trailer)...)
	return bodyBytes
}

// fontsMixedPDFContent returns a multi-font PDF used by the font-inspection tests.
// Covers: simple Type1 with named encoding, TrueType with /Differences, Type0
// composite with Identity-H + CIDFontType2 descendant + a bfchar ToUnicode
// CMap, and an unembedded reference font. The PDF references font streams in
// a structurally valid form; pdfcpu accepts the xref table without rendering
// the page content (the test suite only consults dict structure).
func fontsMixedPDFContent() []byte {
	pdf := "%PDF-1.7\n"

	// Object 1 -- catalog. Page tree only carries one minimal page; the
	// font dicts referenced from the page's /Resources drive the tests.
	obj1 := "1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n\n"
	// Pages -- references one page that lists every font in /Resources.
	obj2 := "2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n\n"
	obj3 := "3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] " +
		"/Resources << /Font << /F1 4 0 R /F2 5 0 R /F3 6 0 R /F4 7 0 R >> >> >>\nendobj\n\n"

	// Object 4 -- unembedded Type1 Helvetica (no FontDescriptor at all).
	obj4 := "4 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>\nendobj\n\n"

	// Object 5 -- Type1 with /Differences encoding, FontDescriptor without
	// any FontFile (unembedded but has descriptor).
	obj5 := "5 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /CustomFont " +
		"/FirstChar 32 /LastChar 34 " +
		"/Encoding << /Type /Encoding /BaseEncoding /WinAnsiEncoding " +
		"/Differences [32 /space /exclam /quotedbl] >> " +
		"/FontDescriptor 8 0 R >>\nendobj\n\n"

	// Object 6 -- Type0 composite with descendant CIDFontType2.
	obj6 := "6 0 obj\n<< /Type /Font /Subtype /Type0 /BaseFont /NotoSansCJK-Regular " +
		"/Encoding /Identity-H /DescendantFonts [9 0 R] /ToUnicode 10 0 R >>\nendobj\n\n"

	// Object 7 -- TrueType with FontDescriptor that has a FontFile2 stream.
	obj7 := "7 0 obj\n<< /Type /Font /Subtype /TrueType /BaseFont /MyTTFont " +
		"/FirstChar 32 /LastChar 126 /FontDescriptor 11 0 R >>\nendobj\n\n"

	// Object 8 -- FontDescriptor without FontFile (unembedded).
	obj8 := "8 0 obj\n<< /Type /FontDescriptor /FontName /CustomFont /Flags 32 " +
		"/ItalicAngle 0 /Ascent 718 /Descent -207 /CapHeight 718 /StemV 140 " +
		"/FontBBox [-170 -228 1003 962] >>\nendobj\n\n"

	// Object 9 -- CIDFontType2 descendant. References FontDescriptor 12.
	obj9 := "9 0 obj\n<< /Type /Font /Subtype /CIDFontType2 /BaseFont /NotoSansCJK-Regular " +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> " +
		"/CIDToGIDMap /Identity /DW 1000 /FontDescriptor 12 0 R >>\nendobj\n\n"

	// Object 10 -- ToUnicode CMap stream. Minimal bfchar mapping 0x0041 -> "A".
	cmap := "/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
		"1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n" +
		"2 beginbfchar\n<0041> <0041>\n<0042> <0042>\nendbfchar\n" +
		"endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n"
	obj10 := fmt.Sprintf("10 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n\n", len(cmap), cmap)

	// Object 11 -- FontDescriptor with FontFile2 (TrueType embedded).
	obj11 := "11 0 obj\n<< /Type /FontDescriptor /FontName /MyTTFont /Flags 32 " +
		"/ItalicAngle 0 /Ascent 750 /Descent -250 /CapHeight 700 /StemV 80 " +
		"/FontBBox [-100 -200 1000 900] /FontFile2 13 0 R >>\nendobj\n\n"

	// Object 12 -- Descendant CIDFontType2's FontDescriptor (TrueType embedded).
	obj12 := "12 0 obj\n<< /Type /FontDescriptor /FontName /NotoSansCJK-Regular /Flags 4 " +
		"/ItalicAngle 0 /Ascent 880 /Descent -120 /CapHeight 880 /StemV 80 " +
		"/FontBBox [-200 -300 1100 1000] /FontFile2 14 0 R >>\nendobj\n\n"

	// Object 13 -- TrueType FontFile2 stream (minimal placeholder bytes).
	ttBytes := "TRUETYPE FONT PROGRAM PLACEHOLDER BYTES FOR TESTING"
	obj13 := fmt.Sprintf("13 0 obj\n<< /Length %d /Length1 %d >>\nstream\n%s\nendstream\nendobj\n\n", len(ttBytes), len(ttBytes), ttBytes)

	// Object 14 -- Descendant TrueType FontFile2 stream.
	ttBytes2 := "DESCENDANT TRUETYPE FONT PROGRAM PLACEHOLDER"
	obj14 := fmt.Sprintf("14 0 obj\n<< /Length %d /Length1 %d >>\nstream\n%s\nendstream\nendobj\n\n", len(ttBytes2), len(ttBytes2), ttBytes2)

	body := pdf + obj1 + obj2 + obj3 + obj4 + obj5 + obj6 + obj7 + obj8 + obj9 + obj10 + obj11 + obj12 + obj13 + obj14

	o1 := len(pdf)
	o2 := o1 + len(obj1)
	o3 := o2 + len(obj2)
	o4 := o3 + len(obj3)
	o5 := o4 + len(obj4)
	o6 := o5 + len(obj5)
	o7 := o6 + len(obj6)
	o8 := o7 + len(obj7)
	o9 := o8 + len(obj8)
	o10 := o9 + len(obj9)
	o11 := o10 + len(obj10)
	o12 := o11 + len(obj11)
	o13 := o12 + len(obj12)
	o14 := o13 + len(obj13)
	xrefOffset := len(body)

	xref := fmt.Sprintf(
		"xref\n0 15\n0000000000 65535 f \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n%010d 00000 n \n",
		o1, o2, o3, o4, o5, o6, o7, o8, o9, o10, o11, o12, o13, o14)
	trailer := fmt.Sprintf("trailer\n<< /Size 15 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", xrefOffset)

	return []byte(body + xref + trailer)
}

// --- digital-signature fixtures ------------------------------------------
//
// A REAL adbe.pkcs7.detached signature built programmatically: self-signed CA
// + leaf signer cert via crypto/x509.CreateCertificate, a CMS SignedData
// assembled over the actual ByteRange digest with encoding/asn1, RSA-signed
// for real. The CA cert is FIRST in the certificate set so signer
// identification cannot be positional. The malformed-Contents and not-covers
// variants derive from the same builder by byte surgery.

// sigFixtureContentsHexCap is the reserved /Contents hex capacity; the CMS
// payloads are ~2-2.5 KB and the remainder of the hole stays zero-padded,
// which the decomposer accepts after the ContentInfo.
const sigFixtureContentsHexCap = 6144

type sigFixtureAlgID struct {
	Algorithm  asn1.ObjectIdentifier
	Parameters asn1.RawValue `asn1:"optional"`
}

type sigFixtureIssuerAndSerial struct {
	Issuer asn1.RawValue
	Serial *big.Int
}

type sigFixtureSignerInfo struct {
	Version         int
	IAS             sigFixtureIssuerAndSerial
	DigestAlg       sigFixtureAlgID
	SigAlg          sigFixtureAlgID
	EncryptedDigest []byte
}

type sigFixtureEncapContent struct {
	ContentType asn1.ObjectIdentifier
}

type sigFixtureSignedData struct {
	Version          int
	DigestAlgorithms []sigFixtureAlgID `asn1:"set"`
	ContentInfo      sigFixtureEncapContent
	Certificates     asn1.RawValue
	SignerInfos      []sigFixtureSignerInfo `asn1:"set"`
}

type sigFixtureContentInfo struct {
	ContentType asn1.ObjectIdentifier
	// Content carries the [0] EXPLICIT wrapper pre-built as a RawValue:
	// encoding/asn1 does not apply explicit-tag options to RawValue fields.
	Content asn1.RawValue
}

var (
	sigFixtureOIDSignedData = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 2}
	sigFixtureOIDData       = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	sigFixtureOIDSHA256     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	sigFixtureOIDRSA        = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 1}
)

// sigFixturePKI generates a self-signed CA and a leaf signer cert with a fixed
// validity window (2025-01-01 .. 2027-01-01 UTC).
func sigFixturePKI(t *testing.T) (caDER, leafDER []byte, leafCert *x509.Certificate, leafKey *rsa.PrivateKey) {
	t.Helper()
	return sigFixturePKIWith(t, nil)
}

// sigFixturePKIWith is sigFixturePKI with editLeaf, when non-nil, applied to
// the leaf template before the leaf is signed.
func sigFixturePKIWith(t *testing.T, editLeaf func(leaf *x509.Certificate)) (caDER, leafDER []byte, leafCert *x509.Certificate, leafKey *rsa.PrivateKey) {
	t.Helper()
	caKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("fixture CA key: %v", err)
	}
	leafKey, err = rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("fixture leaf key: %v", err)
	}
	nb := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	na := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	caTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(77001),
		Subject:               pkix.Name{CommonName: "Fixture Root CA", Organization: []string{"UniDoc Fixtures"}},
		NotBefore:             nb,
		NotAfter:              na,
		IsCA:                  true,
		KeyUsage:              x509.KeyUsageCertSign,
		BasicConstraintsValid: true,
	}
	caDER, err = x509.CreateCertificate(rand.Reader, caTmpl, caTmpl, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("fixture CA cert: %v", err)
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatalf("fixture CA parse: %v", err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber: big.NewInt(2026),
		Subject:      pkix.Name{CommonName: "Fixture Signer", Organization: []string{"UniDoc Fixtures"}},
		NotBefore:    nb,
		NotAfter:     na,
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}
	if editLeaf != nil {
		editLeaf(leafTmpl)
	}
	leafDER, err = x509.CreateCertificate(rand.Reader, leafTmpl, caCert, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatalf("fixture leaf cert: %v", err)
	}
	leafCert, err = x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatalf("fixture leaf parse: %v", err)
	}
	return caDER, leafDER, leafCert, leafKey
}

// sigFixtureCMS assembles a DER ContentInfo(SignedData) over digest,
// RSA-signed for real, CA cert first in the certificate set.
func sigFixtureCMS(t *testing.T, caDER, leafDER []byte, leafCert *x509.Certificate, leafKey *rsa.PrivateKey, digest []byte) []byte {
	t.Helper()
	sig, err := rsa.SignPKCS1v15(rand.Reader, leafKey, crypto.SHA256, digest)
	if err != nil {
		t.Fatalf("fixture RSA sign: %v", err)
	}
	certsRaw := asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true,
		Bytes: append(append([]byte{}, caDER...), leafDER...)}
	sd := sigFixtureSignedData{
		Version:          1,
		DigestAlgorithms: []sigFixtureAlgID{{Algorithm: sigFixtureOIDSHA256, Parameters: asn1.NullRawValue}},
		ContentInfo:      sigFixtureEncapContent{ContentType: sigFixtureOIDData},
		Certificates:     certsRaw,
		SignerInfos: []sigFixtureSignerInfo{{
			Version: 1,
			IAS: sigFixtureIssuerAndSerial{
				Issuer: asn1.RawValue{FullBytes: leafCert.RawIssuer},
				Serial: leafCert.SerialNumber,
			},
			DigestAlg:       sigFixtureAlgID{Algorithm: sigFixtureOIDSHA256, Parameters: asn1.NullRawValue},
			SigAlg:          sigFixtureAlgID{Algorithm: sigFixtureOIDRSA, Parameters: asn1.NullRawValue},
			EncryptedDigest: sig,
		}},
	}
	sdDER, err := asn1.Marshal(sd)
	if err != nil {
		t.Fatalf("fixture SignedData marshal: %v", err)
	}
	ci := sigFixtureContentInfo{ContentType: sigFixtureOIDSignedData,
		Content: asn1.RawValue{Class: asn1.ClassContextSpecific, Tag: 0, IsCompound: true, Bytes: sdDER}}
	ciDER, err := asn1.Marshal(ci)
	if err != nil {
		t.Fatalf("fixture ContentInfo marshal: %v", err)
	}
	return ciDER
}

// sigFixtureAssemblePDF stitches a header, object bodies (object i+1), an
// xref table, and a trailer with /Root 1 0 R.
func sigFixtureAssemblePDF(objs []string) []byte {
	body := "%PDF-1.7\n"
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = len(body)
		body += o
	}
	xrefOff := len(body)
	size := len(objs) + 1
	xref := fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", size)
	for _, off := range offsets {
		xref += fmt.Sprintf("%010d 00000 n \n", off)
	}
	trailer := fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", size, xrefOff)
	return []byte(body + xref + trailer)
}

// sigFixtureOpt selects a signature-fixture variant.
type sigFixtureOpt struct {
	// subFilter is the /SubFilter name; empty means adbe.pkcs7.detached.
	subFilter string
	// shortfall subtracts from ByteRange[3] (the not-covers variant).
	shortfall int
	// corrupt breaks the leading payload bytes (the malformed-Contents
	// variant, still a valid PDF).
	corrupt bool
	// cms builds the /Contents payload over signed, the file bytes outside
	// the hole; nil means sigFixtureDetachedDER.
	cms func(t *testing.T, signed []byte) []byte
}

// signedPDFContent builds a one-signature PDF whose ByteRange is computed
// against the true /Contents hole and whose CMS payload is built over the
// bytes that ByteRange covers.
func signedPDFContent(t *testing.T, o sigFixtureOpt) []byte {
	t.Helper()
	sub := o.subFilter
	if sub == "" {
		sub = "adbe.pkcs7.detached"
	}
	build := o.cms
	if build == nil {
		build = sigFixtureDetachedDER
	}
	sig := "<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /" + sub +
		" /ByteRange [0000000000 0000000000 0000000000 0000000000]" +
		" /Contents <" + strings.Repeat("0", sigFixtureContentsHexCap) + ">" +
		" /M (D:20260101120000+00'00') /Name (Fixture Signer) /Reason (Fixture) /Location (Testville) >>"
	file := sigFixtureAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /SigFlags 3 >> >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R] >>\nendobj\n",
		"4 0 obj\n<< /Type /Annot /Subtype /Widget /FT /Sig /T (Sig1) /Rect [0 0 0 0] /P 3 0 R /F 132 /V 5 0 R >>\nendobj\n",
		"5 0 obj\n" + sig + "\nendobj\n",
	})

	ci := bytes.Index(file, []byte("/Contents <"))
	if ci < 0 {
		t.Fatal("signature fixture: no /Contents placeholder")
	}
	holeStart := ci + len("/Contents ")
	holeEnd := holeStart + 1 + sigFixtureContentsHexCap + 1 // '<' + hex + '>'

	br := fmt.Sprintf("[%010d %010d %010d %010d]", 0, holeStart, holeEnd, len(file)-holeEnd-o.shortfall)
	bi := bytes.Index(file, []byte("/ByteRange ["))
	if bi < 0 {
		t.Fatal("signature fixture: no /ByteRange placeholder")
	}
	copy(file[bi+len("/ByteRange "):], br)

	// The payload covers the two spans around the TRUE hole.
	signed := append(append([]byte{}, file[:holeStart]...), file[holeEnd:]...)
	hx := hex.EncodeToString(build(t, signed))
	if len(hx) > sigFixtureContentsHexCap {
		t.Fatalf("signature fixture: contents capacity exceeded: %d", len(hx))
	}
	if o.corrupt {
		// Break the leading DER tag/length; keep valid hex so the PDF parses.
		copy(file[holeStart+1:], "FFFFFFFFFFFFFFFF")
		copy(file[holeStart+1+16:], hx[16:])
	} else {
		copy(file[holeStart+1:], hx)
	}
	// The remainder of the hole stays "0"-filled = trailing zero padding.
	return file
}

// sigFixtureDetachedDER returns a DER detached ContentInfo(SignedData) over the
// SHA-256 digest of signed, RSA-signed for real.
func sigFixtureDetachedDER(t *testing.T, signed []byte) []byte {
	t.Helper()
	caDER, leafDER, leafCert, leafKey := sigFixturePKI(t)
	digest := sha256.Sum256(signed)
	return sigFixtureCMS(t, caDER, leafDER, leafCert, leafKey, digest[:])
}

// sigFixtureDetachedCertExtensions is sigFixtureDetachedDER with a leaf that
// carries key usage digitalSignature and nonRepudiation, an EKU list
// (emailProtection, the Adobe authentic documents OID, 1.2.3.4.5), a CRL
// distribution point, and AIA OCSP and CA Issuers URLs under the reserved
// .test TLD.
func sigFixtureDetachedCertExtensions(t *testing.T, signed []byte) []byte {
	t.Helper()
	caDER, leafDER, leafCert, leafKey := sigFixturePKIWith(t, func(leaf *x509.Certificate) {
		leaf.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageContentCommitment
		leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageEmailProtection}
		leaf.UnknownExtKeyUsage = []asn1.ObjectIdentifier{{1, 2, 840, 113583, 1, 1, 5}, {1, 2, 3, 4, 5}}
		leaf.CRLDistributionPoints = []string{"http://crl.example.test/fixture-ca.crl"}
		leaf.OCSPServer = []string{"http://ocsp.example.test"}
		leaf.IssuingCertificateURL = []string{"http://ca.example.test/fixture-ca.cer"}
	})
	digest := sha256.Sum256(signed)
	return sigFixtureCMS(t, caDER, leafDER, leafCert, leafKey, digest[:])
}

// sigFixtureDetachedBER returns the sigFixtureDetachedDER payload with the
// ContentInfo SEQUENCE, its [0] wrapper, the SignedData SEQUENCE and the
// EncapContentInfo SEQUENCE re-encoded with indefinite length; everything
// inside them stays definite DER. This is the shape DocuSign writes.
func sigFixtureDetachedBER(t *testing.T, signed []byte) []byte {
	t.Helper()
	ci := sigFixtureChildren(t, sigFixtureDetachedDER(t, signed)) // [ContentInfo]
	ciKids := sigFixtureChildren(t, ci[0].Bytes)                  // OID, [0]
	wrapKids := sigFixtureChildren(t, ciKids[1].Bytes)            // SignedData
	sdKids := sigFixtureChildren(t, wrapKids[0].Bytes)            // version, algs, encap, certs, signerInfos
	parts := make([][]byte, len(sdKids))
	for i, k := range sdKids {
		parts[i] = k.FullBytes
	}
	parts[2] = sigFixtureIndefinite(0x30, sigFixtureChildBytes(sigFixtureChildren(t, sdKids[2].Bytes))...)
	sd := sigFixtureIndefinite(0x30, parts...)
	wrap := sigFixtureIndefinite(0xA0, sd)
	return sigFixtureIndefinite(0x30, ciKids[0].FullBytes, wrap)
}

// sigFixtureDetachedBadEOC returns the sigFixtureDetachedBER payload with its
// final end-of-contents (the ContentInfo's) changed from 00 00 to 00 01.
func sigFixtureDetachedBadEOC(t *testing.T, signed []byte) []byte {
	t.Helper()
	p := sigFixtureDetachedBER(t, signed)
	p[len(p)-1] = 0x01
	return p
}

// sigFixtureDetachedBERTrailing returns the sigFixtureDetachedBER payload
// followed by DE AD BE EF, so non-zero bytes sit between the CMS and the zero
// padding.
func sigFixtureDetachedBERTrailing(t *testing.T, signed []byte) []byte {
	t.Helper()
	return append(sigFixtureDetachedBER(t, signed), 0xDE, 0xAD, 0xBE, 0xEF)
}

// sigFixtureChildren splits concatenated DER elements.
func sigFixtureChildren(t *testing.T, b []byte) []asn1.RawValue {
	t.Helper()
	var out []asn1.RawValue
	for len(b) > 0 {
		var rv asn1.RawValue
		rest, err := asn1.Unmarshal(b, &rv)
		if err != nil {
			t.Fatalf("signature fixture: re-encode parse: %v", err)
		}
		out = append(out, rv)
		b = rest
	}
	return out
}

func sigFixtureChildBytes(kids []asn1.RawValue) [][]byte {
	out := make([][]byte, len(kids))
	for i, k := range kids {
		out[i] = k.FullBytes
	}
	return out
}

// sigFixtureIndefinite encodes a one-byte constructed tag with the indefinite
// length form: tag, 0x80, the content, then the 00 00 end-of-contents.
func sigFixtureIndefinite(tag byte, content ...[]byte) []byte {
	out := []byte{tag, 0x80}
	for _, c := range content {
		out = append(out, c...)
	}
	return append(out, 0x00, 0x00)
}

// sigFixtureOpenSSLStreamed signs the SHA-1 digest of signed with
// "openssl cms -sign -stream", which writes BER: indefinite lengths on the
// outer containers and the digest embedded as a constructed OCTET STRING, plus
// openssl's default signed attributes. adbe.pkcs7.sha1 carries the SHA-1
// digest of the signed range as eContent, so the attached output is valid for
// that SubFilter. The committed signed-ber.pdf was generated with
// OpenSSL 3.6.4 (25 Aug 2026); LibreSSL builds may lack the cms command.
func sigFixtureOpenSSLStreamed(t *testing.T, signed []byte) []byte {
	t.Helper()
	bin, err := exec.LookPath("openssl")
	if err != nil {
		t.Fatalf("openssl not on PATH; needed to generate signed-ber.pdf")
	}
	caDER, leafDER, _, leafKey := sigFixturePKI(t)
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o600); err != nil {
			t.Fatalf("signature fixture: write %s: %v", name, err)
		}
		return p
	}
	digest := sha1.Sum(signed)
	in := write("digest.bin", digest[:])
	leaf := write("leaf.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER}))
	key := write("leafkey.pem", pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(leafKey)}))
	ca := write("ca.pem", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
	out := filepath.Join(dir, "cms.der")
	cmd := exec.Command(bin, "cms", "-sign", "-binary", "-stream", "-nodetach", "-outform", "DER",
		"-md", "sha1", "-in", in, "-signer", leaf, "-inkey", key, "-certfile", ca, "-out", out)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("openssl cms -sign failed: %v: %s", err, stderr.String())
	}
	der, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("signature fixture: read openssl output: %v", err)
	}
	return der
}

// unsignedSigFieldPDFContent builds a /FT /Sig placeholder field with NO /V.
func unsignedSigFieldPDFContent() []byte {
	return sigFixtureAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /SigFlags 3 >> >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R] >>\nendobj\n",
		"4 0 obj\n<< /Type /Annot /Subtype /Widget /FT /Sig /T (EmptySig) /Rect [0 0 0 0] /P 3 0 R /F 132 >>\nendobj\n",
	})
}

// sigFixtureLayoutPDF assembles objs, fills the /ByteRange placeholder around
// the single /Contents hole and writes payload(signed bytes) into the hole,
// whose unused digits stay "0" (zero padding). With cut, a payload longer than
// the hole is cut to the hole size; otherwise it fails the test.
func sigFixtureLayoutPDF(t *testing.T, objs []string, payload func(signed []byte) []byte, cut bool) []byte {
	t.Helper()
	file := sigFixtureAssemblePDF(objs)
	ci := bytes.Index(file, []byte("/Contents <"))
	if ci < 0 || bytes.Count(file, []byte("/Contents <")) != 1 {
		t.Fatal("signature fixture: want exactly one /Contents placeholder")
	}
	holeStart := ci + len("/Contents ")
	closeAt := bytes.IndexByte(file[holeStart:], '>')
	hexCap := closeAt - 1
	holeEnd := holeStart + closeAt + 1
	br := fmt.Sprintf("[%010d %010d %010d %010d]", 0, holeStart, holeEnd, len(file)-holeEnd)
	bi := bytes.Index(file, []byte("/ByteRange ["))
	if bi < 0 {
		t.Fatal("signature fixture: no /ByteRange placeholder")
	}
	copy(file[bi+len("/ByteRange "):], br)
	signed := append(append([]byte{}, file[:holeStart]...), file[holeEnd:]...)
	hx := hex.EncodeToString(payload(signed))
	if len(hx) > hexCap {
		if !cut {
			t.Fatalf("signature fixture: payload of %d hex digits exceeds the %d-digit hole", len(hx), hexCap)
		}
		hx = hx[:hexCap]
	}
	copy(file[holeStart+1:], hx)
	return file
}

// sigFixtureOneField is the one-field layout: 1 Catalog, 2 Pages, 3 Page, 4 a
// merged signature field/widget /T (title) with /V 5 0 R, 5 sigDict.
func sigFixtureOneField(title, sigDict string) []string {
	return []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /SigFlags 3 >> >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R] >>\nendobj\n",
		"4 0 obj\n<< /Type /Annot /Subtype /Widget /FT /Sig /T (" + title + ") /Rect [0 0 0 0] /P 3 0 R /F 132 /V 5 0 R >>\nendobj\n",
		"5 0 obj\n" + sigDict + "\nendobj\n",
	}
}

// sigFixtureSigDict renders a signature dictionary with a fixed-width
// /ByteRange placeholder, a zero-filled /Contents of hexCap hex digits and
// extra entries after it.
func sigFixtureSigDict(typ, subFilter string, hexCap int, extra string) string {
	return "<< /Type /" + typ + " /Filter /Adobe.PPKLite /SubFilter /" + subFilter +
		" /ByteRange [0000000000 0000000000 0000000000 0000000000]" +
		" /Contents <" + strings.Repeat("0", hexCap) + "> " + extra + " >>"
}

// sigFixtureLiteral writes b as a PDF literal string escaped the way UniPDF
// escapes (\n \r \t \b \f ( ) and backslash; other bytes raw) and fails the
// test when b needed no escape, so the fixture always exercises unescaping.
func sigFixtureLiteral(t *testing.T, b []byte) string {
	t.Helper()
	var sb strings.Builder
	escapes := 0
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
			continue
		}
		escapes++
	}
	sb.WriteByte(')')
	if escapes == 0 {
		t.Fatal("signature fixture: literal /Cert string has no escape; rerun the generator")
	}
	return sb.String()
}

// rsaSHA1CertArrayPDFContent builds an adbe.x509.rsa_sha1 signature whose
// /Cert is an array of two escaped literal strings (leaf, then CA) and whose
// /Contents is the zero-padded DER OCTET STRING of a PKCS#1 v1.5 signature
// with a SHA-256 DigestInfo over the ByteRange bytes.
func rsaSHA1CertArrayPDFContent(t *testing.T) []byte {
	t.Helper()
	caDER, leafDER, _, leafKey := sigFixturePKI(t)
	cert := "[" + sigFixtureLiteral(t, leafDER) + " " + sigFixtureLiteral(t, caDER) + "]"
	sig := sigFixtureSigDict("Sig", "adbe.x509.rsa_sha1", 1024, "/M (D:20261021120000+00'00') /Cert "+cert)
	return sigFixtureLayoutPDF(t, sigFixtureOneField("Sig1", sig), func(signed []byte) []byte {
		digest := sha256.Sum256(signed)
		s, err := rsa.SignPKCS1v15(rand.Reader, leafKey, crypto.SHA256, digest[:])
		if err != nil {
			t.Fatalf("signature fixture: PKCS#1 sign: %v", err)
		}
		der, err := asn1.Marshal(s)
		if err != nil {
			t.Fatalf("signature fixture: OCTET STRING marshal: %v", err)
		}
		return der
	}, false)
}

// Constants of the document-timestamp fixtures.
const (
	sigFixtureTSGenTime   = "20261026081530.5Z"
	sigFixtureTSTruncated = 1024 // /Contents bytes reserved in the truncated fixture
)

var (
	sigFixtureOIDSHA512     = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}
	sigFixtureOIDTSTInfo    = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 16, 1, 4}
	sigFixtureOIDTSPolicy   = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 99999, 1}
	sigFixtureOIDAttrCT     = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 3}
	sigFixtureOIDAttrDigest = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 4}
)

// sigFixtureTLV encodes one definite-length DER element with a one-byte tag.
func sigFixtureTLV(tag byte, parts ...[]byte) []byte {
	content := bytes.Join(parts, nil)
	n := len(content)
	out := []byte{tag}
	switch {
	case n < 0x80:
		out = append(out, byte(n))
	case n < 0x100:
		out = append(out, 0x81, byte(n))
	case n < 0x10000:
		out = append(out, 0x82, byte(n>>8), byte(n))
	default:
		out = append(out, 0x83, byte(n>>16), byte(n>>8), byte(n))
	}
	return append(out, content...)
}

// sigFixtureMarshal is asn1.Marshal that fails the test on error.
func sigFixtureMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := asn1.Marshal(v)
	if err != nil {
		t.Fatalf("signature fixture: asn1.Marshal: %v", err)
	}
	return b
}

// sigFixtureTimestampToken builds an RFC 3161 token over signed: a
// ContentInfo(SignedData) with eContentType id-ct-TSTInfo, a TSTInfo with a
// SHA-256 messageImprint, genTime sigFixtureTSGenTime and tsa directoryName
// "CN=pdfdebug Test TSA,O=UniDoc Test", and one SHA-512 SignerInfo with
// contentType and messageDigest signed attributes, RSA-signed by the TSA
// certificate.
func sigFixtureTimestampToken(t *testing.T, signed []byte) []byte {
	t.Helper()
	tsaName := pkix.Name{CommonName: "pdfdebug Test TSA", Organization: []string{"UniDoc Test"}}
	caDER, tsaDER, tsaCert, tsaKey := sigFixturePKIWith(t, func(leaf *x509.Certificate) {
		leaf.Subject = tsaName
		leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageTimeStamping}
	})
	algID := func(oid asn1.ObjectIdentifier) []byte {
		return sigFixtureTLV(0x30, sigFixtureMarshal(t, oid), []byte{0x05, 0x00})
	}
	imprint := sha256.Sum256(signed)
	tst := sigFixtureTLV(0x30,
		sigFixtureMarshal(t, 1),
		sigFixtureMarshal(t, sigFixtureOIDTSPolicy),
		sigFixtureTLV(0x30, algID(sigFixtureOIDSHA256), sigFixtureTLV(0x04, imprint[:])),
		sigFixtureMarshal(t, big.NewInt(4242)),
		sigFixtureTLV(0x18, []byte(sigFixtureTSGenTime)),
		sigFixtureTLV(0x30, sigFixtureMarshal(t, 1)), // accuracy { seconds 1 }
		sigFixtureMarshal(t, big.NewInt(77)),         // nonce
		sigFixtureTLV(0xA0, sigFixtureTLV(0xA4, sigFixtureMarshal(t, tsaName.ToRDNSequence()))),
	)
	md := sha512.Sum512(tst)
	attrs := bytes.Join([][]byte{
		sigFixtureTLV(0x30, sigFixtureMarshal(t, sigFixtureOIDAttrCT), sigFixtureTLV(0x31, sigFixtureMarshal(t, sigFixtureOIDTSTInfo))),
		sigFixtureTLV(0x30, sigFixtureMarshal(t, sigFixtureOIDAttrDigest), sigFixtureTLV(0x31, sigFixtureTLV(0x04, md[:]))),
	}, nil)
	// The signature covers the signed attributes re-tagged as a SET.
	attrDigest := sha512.Sum512(sigFixtureTLV(0x31, attrs))
	sigVal, err := rsa.SignPKCS1v15(rand.Reader, tsaKey, crypto.SHA512, attrDigest[:])
	if err != nil {
		t.Fatalf("signature fixture: token sign: %v", err)
	}
	signerInfo := sigFixtureTLV(0x30,
		sigFixtureMarshal(t, 1),
		sigFixtureTLV(0x30, tsaCert.RawIssuer, sigFixtureMarshal(t, tsaCert.SerialNumber)),
		algID(sigFixtureOIDSHA512),
		sigFixtureTLV(0xA0, attrs),
		algID(sigFixtureOIDRSA),
		sigFixtureTLV(0x04, sigVal),
	)
	sd := sigFixtureTLV(0x30,
		sigFixtureMarshal(t, 3),
		sigFixtureTLV(0x31, algID(sigFixtureOIDSHA512)),
		sigFixtureTLV(0x30, sigFixtureMarshal(t, sigFixtureOIDTSTInfo), sigFixtureTLV(0xA0, sigFixtureTLV(0x04, tst))),
		sigFixtureTLV(0xA0, tsaDER, caDER),
		sigFixtureTLV(0x31, signerInfo),
	)
	return sigFixtureTLV(0x30, sigFixtureMarshal(t, sigFixtureOIDSignedData), sigFixtureTLV(0xA0, sd))
}

// docTimestampPDFContent builds one ETSI.RFC3161 document timestamp. With
// truncated, /Contents is reserved at sigFixtureTSTruncated bytes and the
// token is cut to that size; the token must then be longer and start with a
// 30 82 long-form header, so a test reads the declared length from the file.
func docTimestampPDFContent(t *testing.T, truncated bool) []byte {
	t.Helper()
	hexCap := 12288
	if truncated {
		hexCap = 2 * sigFixtureTSTruncated
	}
	sig := sigFixtureSigDict("DocTimeStamp", "ETSI.RFC3161", hexCap, "")
	return sigFixtureLayoutPDF(t, sigFixtureOneField("Timestamp1", sig), func(signed []byte) []byte {
		tok := sigFixtureTimestampToken(t, signed)
		if truncated && (len(tok) <= sigFixtureTSTruncated || tok[0] != 0x30 || tok[1] != 0x82) {
			t.Fatalf("signature fixture: token of %d bytes starting % X is not a 30 82 element longer than %d bytes",
				len(tok), tok[:2], sigFixtureTSTruncated)
		}
		return tok
	}, truncated)
}

// repeatedRefsPDFContent builds a detached CMS signature on a merged
// field/widget whose ref is listed twice in /AcroForm /Fields and twice in the
// page /Annots.
func repeatedRefsPDFContent(t *testing.T) []byte {
	t.Helper()
	sig := sigFixtureSigDict("Sig", "adbe.pkcs7.detached", sigFixtureContentsHexCap, "/M (D:20261026120000+00'00')")
	return sigFixtureLayoutPDF(t, []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 4 0 R] /SigFlags 3 >> >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R 4 0 R] >>\nendobj\n",
		"4 0 obj\n<< /Type /Annot /Subtype /Widget /FT /Sig /T (Approval) /Rect [0 0 0 0] /P 3 0 R /F 132 /V 5 0 R >>\nendobj\n",
		"5 0 obj\n" + sig + "\nendobj\n",
	}, func(signed []byte) []byte { return sigFixtureDetachedDER(t, signed) }, false)
}

// --- structural-compliance fixtures --------------------------------------
//
// Programmatic negative fixtures (non-embedded font, device color without
// OutputIntent, tagged vs untagged) plus the veraPDF-passing clean PDF/A-1b
// positive fixture. The tests/compliance-validation acceptance suite carries
// its own self-contained copies of the negative builders; these are the
// testdata/ equivalents. The clean fixture is the one the veraPDF oracle
// clean-case cross-check reads.

// complAssemblePDF stitches a binary-marker header, object bodies, an xref
// table, and a trailer with /Root 1 0 R plus optional trailerExtra.
func complAssemblePDF(objs []string, trailerExtra string) []byte {
	body := "%PDF-1.4\n%\xe2\xe3\xcf\xd3\n"
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = len(body)
		body += o
	}
	xrefOff := len(body)
	size := len(objs) + 1
	xref := fmt.Sprintf("xref\n0 %d\n0000000000 65535 f \n", size)
	for _, off := range offsets {
		xref += fmt.Sprintf("%010d 00000 n \n", off)
	}
	trailer := fmt.Sprintf("trailer\n<< /Size %d /Root 1 0 R %s>>\nstartxref\n%d\n%%%%EOF\n", size, trailerExtra, xrefOff)
	return []byte(body + xref + trailer)
}

// complStreamObj renders object n as a stream object with a correct /Length.
func complStreamObj(n int, dictExtra, payload string) string {
	return fmt.Sprintf("%d 0 obj\n<< /Length %d %s>>\nstream\n%s\nendstream\nendobj\n", n, len(payload), dictExtra, payload)
}

// nonEmbeddedFontPDFContent references a Type1 font with no /FontDescriptor /
// FontFile* (PDF/A-1b 6.3.4 forbids non-embedded fonts). The font is object 4.
func nonEmbeddedFontPDFContent() []byte {
	return complAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>\nendobj\n",
		"4 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n",
		complStreamObj(5, "", "BT /F1 24 Tf 72 720 Td (Hi) Tj ET"),
	}, "")
}

// noOutputIntentPDFContent draws with a device RGB fill (rg operator) but
// declares no /OutputIntents (PDF/A-1b 6.2.2 requires an OutputIntent when
// device color is used).
func noOutputIntentPDFContent() []byte {
	return complAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R >>\nendobj\n",
		complStreamObj(4, "", "1 0 0 rg 10 10 100 100 re f"),
	}, "")
}

// untaggedPDFContent has no /MarkInfo, /StructTreeRoot, or /Lang (the PDF/UA-1
// structural warnings; missing /Lang is the canonical document-level problem).
func untaggedPDFContent() []byte {
	return complAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\n",
	}, "")
}

// taggedPDFContent satisfies the PDF/UA-1 structural subset: /MarkInfo /Marked
// true, a /StructTreeRoot, and a document /Lang.
func taggedPDFContent() []byte {
	return complAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /StructTreeRoot 4 0 R /Lang (en-US) >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\n",
		"4 0 obj\n<< /Type /StructTreeRoot >>\nendobj\n",
	}, "")
}

// structurePDFContent is a clean tagged two-page document for `dump
// structure`: a RoleMap, a two-level ParentTree, an inline and a named
// property list, an MCR kid and an OBJR kid for a Link annotation. Every
// ParentTree slot, content MCID and tree MCID line up.
func structurePDFContent() []byte {
	return complAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en-US) /StructTreeRoot 6 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 7 0 R /StructParents 0 /Resources << >> >>\nendobj\n",
		"4 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents [8 0 R 9 0 R] /StructParents 1 /Resources << /Properties << /MC0 << /MCID 1 >> >> >> /Annots [5 0 R] >>\nendobj\n",
		"5 0 obj\n<< /Type /Annot /Subtype /Link /Rect [72 600 200 620] /Border [0 0 0] /StructParent 2 >>\nendobj\n",
		"6 0 obj\n<< /Type /StructTreeRoot /K 13 0 R /ParentTree 10 0 R /ParentTreeNextKey 3 /RoleMap << /Heading1 /H1 >> >>\nendobj\n",
		complStreamObj(7, "", "/Heading1 <</MCID 0>> BDC 0 0 m EMC /P <</MCID 1>> BDC 0 0 m EMC"),
		complStreamObj(8, "", "/P <</MCID 0>> BDC 0 0 m EMC"),
		complStreamObj(9, "", "/Span /MC0 BDC 0 0 m EMC"),
		"10 0 obj\n<< /Kids [11 0 R 12 0 R] >>\nendobj\n",
		"11 0 obj\n<< /Limits [0 1] /Nums [0 [14 0 R 15 0 R] 1 [17 0 R 18 0 R]] >>\nendobj\n",
		"12 0 obj\n<< /Limits [2 2] /Nums [2 18 0 R] >>\nendobj\n",
		"13 0 obj\n<< /Type /StructElem /S /Document /P 6 0 R /K [14 0 R 15 0 R 16 0 R 18 0 R] >>\nendobj\n",
		"14 0 obj\n<< /Type /StructElem /S /Heading1 /P 13 0 R /Pg 3 0 R /Lang (en) /K 0 >>\nendobj\n",
		"15 0 obj\n<< /Type /StructElem /S /Figure /P 13 0 R /Pg 3 0 R /Alt (Company logo) /K 1 >>\nendobj\n",
		"16 0 obj\n<< /Type /StructElem /S /Sect /P 13 0 R /Pg 4 0 R /K [17 0 R] >>\nendobj\n",
		"17 0 obj\n<< /Type /StructElem /S /P /P 16 0 R /ActualText <FEFF00480065006C006C006F00200077006F0072006C0064> /K << /Type /MCR /MCID 0 /Pg 4 0 R >> >>\nendobj\n",
		"18 0 obj\n<< /Type /StructElem /S /Link /P 13 0 R /Pg 4 0 R /K [1 << /Type /OBJR /Obj 5 0 R >>] >>\nendobj\n",
	}, "")
}

// structureBrokenPDFContent plants one finding of each kind `dump structure`
// reports, all of them shapes pdfcpu's relaxed open accepts: a /K array
// naming its parent, a /Pg on a non-page, an element with no /S, MCID 0
// marked twice and MCID 2 with no ParentTree slot on page 1, a ParentTree
// slot 1 no element claims, an EMC with nothing open and a BDC never closed,
// a missing named property list, /StructParents naming a missing key, and a
// ParentTree key outside its leaf's /Limits.
func structureBrokenPDFContent() []byte {
	return complAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en-US) /StructTreeRoot 6 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents [7 0 R 8 0 R] /StructParents 0 /Resources << /Properties << /MC0 << /MCID 3 >> >> >> >>\nendobj\n",
		"4 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 9 0 R /StructParents 5 /Resources << >> >>\nendobj\n",
		"5 0 obj\n<< /Note (not a page) >>\nendobj\n",
		"6 0 obj\n<< /Type /StructTreeRoot /K 12 0 R /ParentTree 10 0 R /ParentTreeNextKey 2 >>\nendobj\n",
		complStreamObj(7, "", "EMC /P <</MCID 0>> BDC 0 0 m EMC /P <</MCID 0>> BDC 0 0 m EMC"),
		complStreamObj(8, "", "/P <</MCID 2>> BDC 0 0 m EMC /Span /MC9 BDC 0 0 m EMC /Artifact <</Type /Pagination>> BDC 0 0 m"),
		complStreamObj(9, "", "/P <</MCID 0>> BDC 0 0 m EMC"),
		"10 0 obj\n<< /Kids [11 0 R] >>\nendobj\n",
		"11 0 obj\n<< /Limits [0 0] /Nums [0 [13 0 R 15 0 R] 1 16 0 R] >>\nendobj\n",
		"12 0 obj\n<< /Type /StructElem /S /Document /P 6 0 R /K [13 0 R 14 0 R 15 0 R 16 0 R] >>\nendobj\n",
		"13 0 obj\n<< /Type /StructElem /S /P /P 12 0 R /Pg 3 0 R /K 0 >>\nendobj\n",
		"14 0 obj\n<< /Type /StructElem /S /Sect /P 12 0 R /Pg 3 0 R /K [12 0 R] >>\nendobj\n",
		"15 0 obj\n<< /Type /StructElem /S /Figure /P 12 0 R /Pg 5 0 R /Alt (Chart) >>\nendobj\n",
		"16 0 obj\n<< /Type /StructElem /P 12 0 R /Pg 4 0 R /K 0 >>\nendobj\n",
	}, "")
}

// uaStructuralXMP is the XMP packet of the ua-structural fixtures: dc:title
// matching /Info /Title and pdfuaid:part 1.
const uaStructuralXMP = `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:pdfuaid="http://www.aiim.org/pdfua/ns/id/">
   <dc:title><rdf:Alt><rdf:li xml:lang="x-default">UA structural fixture</rdf:li></rdf:Alt></dc:title>
   <pdfuaid:part>1</pdfuaid:part>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>`

// uaStructuralPDF is a one-page tagged document for the pdfua-1-structural
// content rules with at most one fault. The clean document has the catalog
// entries PDF/UA-1 asks for (/MarkInfo, /Lang, /StructTreeRoot,
// /ViewerPreferences /DisplayDocTitle, an XMP /Metadata with dc:title and
// pdfuaid:part, a matching /Info /Title), a page whose /Contents is the array
// [6 0 R 7 0 R] with MCID 0 in the first stream and MCID 1 in the second, and
// a Document element with two P children, each claiming one MCID through a
// ParentTree slot. fault is one of "", "unbalanced" (an EMC with nothing open
// at the start of the content), "duplicate-mcid" (the second stream marks
// MCID 0 again), "orphan-mcid" (the second stream also marks MCID 2, which has
// no ParentTree slot), "nested-mcid" (MCID 1 opens inside the open MCID 0
// sequence), "empty-s" (the second P has /S with the empty name),
// "unmapped-type" (the second element has /S /Custom and no /RoleMap),
// "rolemap-to-custom" (/Custom mapped to /Other), "rolemap-cycle" (/Custom ->
// /Other -> /Custom), "rolemap-chain" (/Custom -> /Other -> /P, no fault) and
// "standard-remapped" (/RoleMap maps /P to /Span). The "objr-*" variants add
// a Link annotation 13 0 R on the page and a Link element 14 0 R under
// Document whose OBJR names it, with ParentTree key 1 for the annotation's
// /StructParent: "objr-linked" (key 1 names 14 0 R, no fault),
// "objr-no-struct-parent" (the annotation has no /StructParent),
// "objr-missing-key" (/StructParent 7, which is not a ParentTree key) and
// "objr-wrong-element" (key 1 names the P element 11 0 R).
func uaStructuralPDF(fault string) []byte {
	first := "/P <</MCID 0>> BDC 0 0 m 100 100 l S EMC"
	second := "/P <</MCID 1>> BDC 0 100 m 100 0 l S EMC"
	secondS := "/P"
	roleMap := ""
	objr := strings.HasPrefix(fault, "objr-")
	structParent := "/StructParent 1 "
	slot := "14 0 R"
	switch fault {
	case "unbalanced":
		first = "EMC " + first
	case "duplicate-mcid":
		second = "/P <</MCID 0>> BDC 0 100 m 100 0 l S EMC"
	case "orphan-mcid":
		second += " /P <</MCID 2>> BDC 50 0 m 50 100 l S EMC"
	case "nested-mcid":
		first = "/P <</MCID 0>> BDC 0 0 m 100 100 l S /P <</MCID 1>> BDC 0 100 m 100 0 l S EMC EMC"
		second = "/Artifact BMC 0 50 m 100 50 l S EMC"
	case "empty-s":
		secondS = "/"
	case "unmapped-type":
		secondS = "/Custom"
	case "rolemap-to-custom":
		secondS = "/Custom"
		roleMap = "/RoleMap << /Custom /Other >> "
	case "rolemap-cycle":
		secondS = "/Custom"
		roleMap = "/RoleMap << /Custom /Other /Other /Custom >> "
	case "rolemap-chain":
		secondS = "/Custom"
		roleMap = "/RoleMap << /Custom /Other /Other /P >> "
	case "standard-remapped":
		roleMap = "/RoleMap << /P /Span >> "
	case "objr-no-struct-parent":
		structParent = ""
	case "objr-missing-key":
		structParent = "/StructParent 7 "
	case "objr-wrong-element":
		slot = "11 0 R"
	}
	pageExtra, nums, nextKey, docKids := "", "0 [11 0 R 12 0 R]", 1, "11 0 R 12 0 R"
	if objr {
		pageExtra = "/Annots [13 0 R] /Tabs /S "
		nums += " 1 " + slot
		nextKey = 2
		docKids += " 14 0 R"
	}
	objs := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en-US) /StructTreeRoot 5 0 R /ViewerPreferences << /DisplayDocTitle true >> /Metadata 4 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents [6 0 R 7 0 R] /StructParents 0 " + pageExtra + "/Resources << >> >>\nendobj\n",
		complStreamObj(4, "/Type /Metadata /Subtype /XML ", uaStructuralXMP),
		fmt.Sprintf("5 0 obj\n<< /Type /StructTreeRoot /K 10 0 R /ParentTree 8 0 R /ParentTreeNextKey %d %s>>\nendobj\n", nextKey, roleMap),
		complStreamObj(6, "", first),
		complStreamObj(7, "", second),
		"8 0 obj\n<< /Nums [" + nums + "] >>\nendobj\n",
		"9 0 obj\n<< /Title (UA structural fixture) >>\nendobj\n",
		"10 0 obj\n<< /Type /StructElem /S /Document /P 5 0 R /K [" + docKids + "] >>\nendobj\n",
		"11 0 obj\n<< /Type /StructElem /S /P /P 10 0 R /Pg 3 0 R /K 0 >>\nendobj\n",
		"12 0 obj\n<< /Type /StructElem /S " + secondS + " /P 10 0 R /Pg 3 0 R /K 1 >>\nendobj\n",
	}
	if objr {
		objs = append(objs,
			"13 0 obj\n<< /Type /Annot /Subtype /Link /Rect [100 600 300 620] /Border [0 0 0] /Contents (Example link) /A << /S /URI /URI (https://example.com/) >> "+structParent+"/P 3 0 R >>\nendobj\n",
			"14 0 obj\n<< /Type /StructElem /S /Link /P 10 0 R /Pg 3 0 R /Alt (Example link) /K << /Type /OBJR /Obj 13 0 R >> >>\nendobj\n",
		)
	}
	return complAssemblePDF(objs, "/Info 9 0 R ")
}

// ua2StructuralPDF is uaStructuralPDF's one-page tagged document as PDF 2.0
// for the pdfua-2-structural rules, with at most one fault: a %PDF-2.0 header,
// a trailer /ID, an XMP packet with pdfuaid:part 2 and pdfuaid:rev 2024, and
// the PDF 2.0 namespace dictionary 13 0 R in /Namespaces and as the /NS of the
// Document element 10 and the P elements 11 and 12. Objects after 13 are the
// variant's own; every namespace a variant uses is in /Namespaces unless said
// otherwise. Without a fault: "", "pdf2-types" (Title, and H7 inside Aside),
// "default-namespace" (BlockQuote holding /Custom, both without /NS, /RoleMap
// maps /Custom to /P), "namespace-chain" (/Foo in namespace A to /Bar in
// namespace B to PDF 2.0 /P), "standard-remapped" (/Div without /NS, /RoleMap
// maps /Div to /Sect), "mathml" (Formula holding /math in the MathML
// namespace), "objr-linked" (a Link annotation linked back to its element).
// With a fault: "unmapped-type" (/Foo in A, which maps nothing),
// "type-of-other-namespace" (/Title without /NS), "namespace-cycle" (A /Foo to
// B /Bar to A /Foo), "same-namespace-mapping" (A /Foo to A /Bar to PDF 2.0
// /P), "standard-to-custom" (/P without /NS, /RoleMap maps /P to /Foo),
// "namespace-not-listed" (A /Foo to PDF 2.0 /P, A not in /Namespaces),
// "empty-s", "orphan-mcid" (MCID 2 has no ParentTree slot),
// "objr-no-struct-parent" (the annotation has no /StructParent) and
// "objr-wrong-element" (the annotation's ParentTree key names the P 11 0 R).
func ua2StructuralPDF(variant string) []byte {
	const pdf2NS = "/NS 13 0 R "
	second := "/P <</MCID 1>> BDC 0 100 m 100 0 l S EMC"
	typ11, typ12 := "/S /P "+pdf2NS, "/S /P "+pdf2NS
	parent12, kids12 := "10 0 R", "1"
	roleMap, pageExtra := "", ""
	nums, nextKey := "0 [11 0 R 12 0 R]", 1
	docKids, namespaces := "11 0 R 12 0 R", "13 0 R"
	var extra []string

	namespace := func(uri, roleMapNS string) string {
		if roleMapNS != "" {
			roleMapNS = " /RoleMapNS << " + roleMapNS + " >>"
		}
		return "<< /Type /Namespace /NS (" + uri + ")" + roleMapNS + " >>"
	}
	const uriA, uriB = "http://example.com/a", "http://example.com/b"
	// fooInA gives the second element /S /Foo in namespace A, object 14.
	fooInA := func(roleMapNS string) {
		typ12 = "/S /Foo /NS 14 0 R "
		namespaces += " 14 0 R"
		extra = append(extra, namespace(uriA, roleMapNS))
	}

	switch variant {
	case "pdf2-types":
		typ11 = "/S /Title " + pdf2NS
		typ12 = "/S /H7 " + pdf2NS
		docKids, parent12 = "11 0 R 14 0 R", "14 0 R"
		extra = append(extra, "<< /Type /StructElem /S /Aside "+pdf2NS+"/P 10 0 R /K [12 0 R] >>")
	case "default-namespace":
		typ12 = "/S /Custom "
		roleMap = "/RoleMap << /Custom /P >> "
		docKids, parent12 = "11 0 R 14 0 R", "14 0 R"
		extra = append(extra, "<< /Type /StructElem /S /BlockQuote /P 10 0 R /K [12 0 R] >>")
	case "namespace-chain":
		fooInA("/Foo [/Bar 15 0 R]")
		namespaces += " 15 0 R"
		extra = append(extra, namespace(uriB, "/Bar [/P 13 0 R]"))
	case "standard-remapped":
		roleMap = "/RoleMap << /Div /Sect >> "
		docKids, parent12 = "11 0 R 14 0 R", "14 0 R"
		extra = append(extra, "<< /Type /StructElem /S /Div /P 10 0 R /K [12 0 R] >>")
	case "mathml":
		typ12 = "/S /Formula /Alt (x) " + pdf2NS
		kids12 = "[1 14 0 R]"
		namespaces += " 15 0 R"
		extra = append(extra,
			"<< /Type /StructElem /S /math /NS 15 0 R /P 12 0 R >>",
			namespace("http://www.w3.org/1998/Math/MathML", ""))
	case "unmapped-type":
		fooInA("")
	case "type-of-other-namespace":
		typ12 = "/S /Title "
	case "namespace-cycle":
		fooInA("/Foo [/Bar 15 0 R]")
		namespaces += " 15 0 R"
		extra = append(extra, namespace(uriB, "/Bar [/Foo 14 0 R]"))
	case "same-namespace-mapping":
		fooInA("/Foo [/Bar 14 0 R] /Bar [/P 13 0 R]")
	case "standard-to-custom":
		typ12 = "/S /P "
		roleMap = "/RoleMap << /P /Foo >> "
	case "namespace-not-listed":
		fooInA("/Foo [/P 13 0 R]")
		namespaces = "13 0 R"
	case "empty-s":
		typ12 = "/S / " + pdf2NS
	case "orphan-mcid":
		second += " /P <</MCID 2>> BDC 50 0 m 50 100 l S EMC"
	case "objr-linked", "objr-no-struct-parent", "objr-wrong-element":
		structParent, slot := "/StructParent 1 ", "15 0 R"
		if variant == "objr-no-struct-parent" {
			structParent = ""
		}
		if variant == "objr-wrong-element" {
			slot = "11 0 R"
		}
		pageExtra = "/Annots [14 0 R] /Tabs /S "
		nums += " 1 " + slot
		nextKey = 2
		docKids += " 15 0 R"
		extra = append(extra,
			"<< /Type /Annot /Subtype /Link /Rect [100 600 300 620] /Border [0 0 0] /Contents (Example link) /A << /S /URI /URI (https://example.com/) >> "+structParent+"/P 3 0 R >>",
			"<< /Type /StructElem /S /Link "+pdf2NS+"/P 10 0 R /Pg 3 0 R /Alt (Example link) /K << /Type /OBJR /Obj 14 0 R >> >>")
	}

	xmp := strings.Replace(uaStructuralXMP, "<pdfuaid:part>1</pdfuaid:part>",
		"<pdfuaid:part>2</pdfuaid:part>\n   <pdfuaid:rev>2024</pdfuaid:rev>", 1)
	objs := []string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en-US) /StructTreeRoot 5 0 R /ViewerPreferences << /DisplayDocTitle true >> /Metadata 4 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents [6 0 R 7 0 R] /StructParents 0 " + pageExtra + "/Resources << >> >>\nendobj\n",
		complStreamObj(4, "/Type /Metadata /Subtype /XML ", xmp),
		fmt.Sprintf("5 0 obj\n<< /Type /StructTreeRoot /K 10 0 R /ParentTree 8 0 R /ParentTreeNextKey %d /Namespaces [%s] %s>>\nendobj\n", nextKey, namespaces, roleMap),
		complStreamObj(6, "", "/P <</MCID 0>> BDC 0 0 m 100 100 l S EMC"),
		complStreamObj(7, "", second),
		"8 0 obj\n<< /Nums [" + nums + "] >>\nendobj\n",
		"9 0 obj\n<< /Title (UA structural fixture) >>\nendobj\n",
		"10 0 obj\n<< /Type /StructElem /S /Document " + pdf2NS + "/P 5 0 R /K [" + docKids + "] >>\nendobj\n",
		"11 0 obj\n<< /Type /StructElem " + typ11 + "/P 10 0 R /Pg 3 0 R /K 0 >>\nendobj\n",
		"12 0 obj\n<< /Type /StructElem " + typ12 + "/P " + parent12 + " /Pg 3 0 R /K " + kids12 + " >>\nendobj\n",
		"13 0 obj\n" + namespace("http://iso.org/pdf2/ssn", "") + "\nendobj\n",
	}
	for i, body := range extra {
		objs = append(objs, fmt.Sprintf("%d 0 obj\n%s\nendobj\n", 14+i, body))
	}
	pdf := complAssemblePDF(objs, "/Info 9 0 R /ID [<0123456789ABCDEF0123456789ABCDEF> <0123456789ABCDEF0123456789ABCDEF>] ")
	return bytes.Replace(pdf, []byte("%PDF-1.4"), []byte("%PDF-2.0"), 1)
}

// pdfaCleanContent builds a minimal PDF/A-1b file that veraPDF --flavour 1b
// passes: a PDF/A-identification XMP packet (pdfaid part 1 / conformance B), a
// document /ID, no fonts, no device color, and a blank page. Provenance:
// hand-assembled and verified to pass veraPDF
// 1.30.x --flavour 1b with zero failed clauses (the clean-case oracle fixture;
// our rule set also flags zero errors on it).
func pdfaCleanContent() []byte {
	xmp := `<?xpacket begin="" id="W5M0MpCehiHzreSzNTczkc9d"?>
<x:xmpmeta xmlns:x="adobe:ns:meta/">
 <rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">
  <rdf:Description rdf:about="" xmlns:pdfaid="http://www.aiim.org/pdfa/ns/id/">
   <pdfaid:part>1</pdfaid:part>
   <pdfaid:conformance>B</pdfaid:conformance>
  </rdf:Description>
  <rdf:Description rdf:about="" xmlns:dc="http://purl.org/dc/elements/1.1/">
   <dc:format>application/pdf</dc:format>
  </rdf:Description>
 </rdf:RDF>
</x:xmpmeta>
<?xpacket end="w"?>`
	return complAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /Metadata 4 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> >>\nendobj\n",
		complStreamObj(4, "/Type /Metadata /Subtype /XML ", xmp),
	}, "/ID [<0123456789ABCDEF0123456789ABCDEF> <0123456789ABCDEF0123456789ABCDEF>] ")
}

// xrefStreamChecksumPDFContent keeps the catalog, page tree and page in a
// Flate object stream, indexed by a Flate cross-reference stream with no
// /DecodeParms whose Adler-32 trailer has its last byte flipped. The deflate
// data of both streams is intact.
func xrefStreamChecksumPDFContent() []byte {
	deflate := func(b []byte) []byte {
		var z bytes.Buffer
		zw := zlib.NewWriter(&z)
		_, _ = zw.Write(b)
		_ = zw.Close()
		return z.Bytes()
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>",
	}
	var head, body string
	for i, o := range objs {
		head += fmt.Sprintf("%d %d ", i+1, len(body))
		body += o + "\n"
	}
	objStm := deflate([]byte(head + body))

	out := []byte("%PDF-1.5\n%\xe2\xe3\xcf\xd3\n")
	objStmOff := len(out)
	out = fmt.Appendf(out, "4 0 obj\n<< /Type /ObjStm /N 3 /First %d /Filter /FlateDecode /Length %d >>\nstream\n", len(head), len(objStm))
	out = append(out, objStm...)
	out = append(out, "\nendstream\nendobj\n"...)
	xrefOff := len(out)

	// /W [1 2 1]: free head, three objects in object stream 4, then the two
	// top-level streams.
	rows := []byte{0, 0, 0, 255}
	for i := range objs {
		rows = append(rows, 2, 0, 4, byte(i))
	}
	rows = append(rows, 1, byte(objStmOff>>8), byte(objStmOff), 0)
	rows = append(rows, 1, byte(xrefOff>>8), byte(xrefOff), 0)
	xref := deflate(rows)
	xref[len(xref)-1] ^= 0xFF

	out = fmt.Appendf(out, "5 0 obj\n<< /Type /XRef /Size 6 /Root 1 0 R /W [1 2 1] /Filter /FlateDecode /Length %d >>\nstream\n", len(xref))
	out = append(out, xref...)
	out = append(out, "\nendstream\nendobj\n"...)
	return fmt.Appendf(out, "startxref\n%d\n%%%%EOF\n", xrefOff)
}

// invalidUTF8NamesPDFContent builds a tagged one-page PDF whose names carry
// bytes that are not valid UTF-8 (written with #xx escapes) in catalog keys
// and values, page resource keys, font, image, Form XObject, ExtGState,
// structure, RoleMap, file-spec and content-stream names, next to valid
// names holding a space, non-ASCII text or a literal '#'. Every string and
// every stream payload is ASCII. variant "changed" swaps /Sub#ff for
// /Sub#fe and /Coll /A#23c2 for /Coll /A#c2 in object 10 and adds
// /Extra#c2 there, for diff.
func invalidUTF8NamesPDFContent(variant string) []byte {
	sub, coll, extra := "/Sub#ff", "/A#23c2", ""
	if variant == "changed" {
		sub, coll, extra = "/Sub#fe", "/A#c2", " /Extra#c2 << /In#ff 1 >>"
	}
	content := "/Rectangle#c2 <</MCID 0>> BDC\n" +
		"BT /F#ff1 12 Tf 72 720 Td (Hi) Tj ET\n" +
		"q /G#c2 gs 10 0 0 10 72 600 cm /Im#c2 Do Q\n" +
		"EMC\n" +
		"/Fm#c2 Do\n" +
		"BT /F2 12 Tf 72 700 Td (A) Tj ET"
	return complAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /MarkInfo << /Marked true >> /Lang (en-US) /StructTreeRoot 5 0 R" +
			" /Key#c2 /Val#ff /Caf#c3#a9 /Na#23me#20x /Foo#23Bar /Foo#23Bar" +
			" /Dups << /Dup#c2 1 /Dup#c3 2 >>" +
			" /Hash << /A#23c2 1 /A#c2 2 /Foo#23Bar 3 /Color#20#2312 4 >>" +
			" /K#28#23#20#2f#c3#a9#ff#7e 1" +
			" /Names << /EmbeddedFiles << /Names [(data.txt) 13 0 R] >> >> >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R /StructParents 0" +
			" /Resources << /Font << /F#ff1 7 0 R /F2 9 0 R >> /ExtGState << /G#c2 << /BM /Mul#c2tiply >> >>" +
			" /XObject << /Im#c2 8 0 R /Fm#c2 11 0 R >> /Properties << /P#c2 10 0 R >> >> >>\nendobj\n",
		complStreamObj(4, "", content),
		"5 0 obj\n<< /Type /StructTreeRoot /K 6 0 R /ParentTree 12 0 R /ParentTreeNextKey 1 /RoleMap << /Rectangle#c2 /Figure >> >>\nendobj\n",
		"6 0 obj\n<< /Type /StructElem /S /Rectangle#c2 /P 5 0 R /Pg 3 0 R /Alt (Box) /K 0 >>\nendobj\n",
		"7 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helv#c2tica /Encoding /Win#c2Ansi >>\nendobj\n",
		complStreamObj(8, "/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /Device#c2RGB /BitsPerComponent 8 ", "ABC"),
		"9 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding << /Type /Encoding /Differences [65 /a#c2] >> >>\nendobj\n",
		"10 0 obj\n<< /Type /Odd#c2 /Subtype " + sub + " /K#c2 [/A#ff 1] /Coll " + coll + extra + " >>\nendobj\n",
		complStreamObj(11, "/Type /XObject /Subtype /Form /BBox [0 0 10 10] ", ""),
		"12 0 obj\n<< /Nums [0 [6 0 R]] >>\nendobj\n",
		"13 0 obj\n<< /Type /Filespec /F (data.txt) /UF (data.txt) /EF << /F 14 0 R >> /AFRelationship /Data#c2 >>\nendobj\n",
		complStreamObj(14, "/Type /EmbeddedFile ", "hello"),
	}, "")
}

// rawByteNameTokensPDFContent builds a one-page PDF whose content stream holds
// name tokens with raw bytes that are not valid UTF-8: gs, Do, Tf, BDC and DP
// operands, an /MCID value and an inline image /CS. Every other token is
// ASCII. The resource keys are the same names written with #xx escapes. The
// page also draws one image through /Im#c2 and another through /Im#41 (key
// /ImA).
func rawByteNameTokensPDFContent() []byte {
	content := "/Rect\xc2 <</MCID 0 /Alt\xc2 /V\xff /Arr [/In\xfe (x)]>> BDC\n" +
		"q /G\xc2 gs 10 0 0 10 72 600 cm /Im\xc2 Do Q\n" +
		"q 10 0 0 10 92 600 cm /Im#c2 Do Q\n" +
		"q 10 0 0 10 112 600 cm /Im#41 Do Q\n" +
		"EMC\n" +
		"/Span /P\xc2 BDC\n" +
		"BT /F\xff1 12 Tf 72 720 Td (Hi) Tj ET\n" +
		"EMC\n" +
		"/Span <</MCID /\xe9x>> BDC EMC\n" +
		"/Point\xc2 <</K\xc2 /V\xff>> DP\n" +
		"q 10 0 0 10 132 600 cm BI /W 1 /H 1 /BPC 8 /CS /Dev\xc2 ID A EI Q"
	return complAssemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R" +
			" /Resources << /Font << /F#ff1 7 0 R >> /ExtGState << /G#c2 << /LW 1 >> >>" +
			" /XObject << /Im#c2 5 0 R /ImA 6 0 R >> /ColorSpace << /Dev#c2 /DeviceGray >>" +
			" /Properties << /P#c2 << /MCID 1 >> >> >> >>\nendobj\n",
		complStreamObj(4, "", content),
		complStreamObj(5, "/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 ", "A"),
		complStreamObj(6, "/Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 ", "B"),
		"7 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n",
	}, "")
}

// objectSyntaxClassicPDF builds a one-page file with a classic xref table:
// catalog 1, pages 2, page 3 whose /Annots lists every object from 5 up,
// empty content stream 4, then bodies as objects 5, 6, ... written between
// "N 0 obj\n" and "\nendobj\n" as given. xrefFault damages the
// cross-reference data: "header-mismatch" points entry 5 at object 4's
// header, "offset-zero" adds an in-use entry 5 with offset 0 and no object,
// "shifted" inserts "%x\n" after the header line without moving the table
// or startxref, so startxref lands 3 bytes short of the xref keyword.
func objectSyntaxClassicPDF(bodies []string, xrefFault string) []byte {
	var annots []string
	for i := range bodies {
		annots = append(annots, fmt.Sprintf("%d 0 R", 5+i))
	}
	if xrefFault == "offset-zero" {
		annots = nil
	}
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> /Contents 4 0 R /Annots [" + strings.Join(annots, " ") + "] >>",
		"<< /Length 0 >>\nstream\n\nendstream",
	}
	objs = append(objs, bodies...)

	const header = "%PDF-1.4\n"
	var b strings.Builder
	b.WriteString(header)
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	size := len(objs) + 1
	if xrefFault == "header-mismatch" {
		offsets[4] = offsets[3]
	}
	if xrefFault == "offset-zero" {
		offsets = append(offsets, 0)
		size++
	}
	xrefOff := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", size)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", size, xrefOff)
	out := b.String()
	if xrefFault == "shifted" {
		out = header + "%x\n" + out[len(header):]
	}
	return []byte(out)
}

// objectSyntaxObjStmPDF builds a one-page file indexed by an uncompressed
// cross-reference stream (object 7) whose uncompressed object stream 4 holds
// object 5 "<< /A 1 >>" at index 0 and object 6 member6 at index 1.
func objectSyntaxObjStmPDF(member6 string) []byte {
	members := []string{"<< /A 1 >>", member6}
	var head, body string
	for i, m := range members {
		head += fmt.Sprintf("%d %d ", 5+i, len(body))
		body += m + "\n"
	}
	off := map[int]int{}
	var b strings.Builder
	b.WriteString("%PDF-1.5\n")
	obj := func(n int, s string) {
		off[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, s)
	}
	obj(1, "<< /Type /Catalog /Pages 2 0 R >>")
	obj(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	obj(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << >> >>")
	obj(4, fmt.Sprintf("<< /Type /ObjStm /N %d /First %d /Length %d >>\nstream\n%s\nendstream", len(members), len(head), len(head+body), head+body))

	// /W [1 4 2]: type, offset or object stream number, generation or index.
	var rows []byte
	row := func(typ byte, f2 uint32, f3 uint16) {
		rows = append(rows, typ, byte(f2>>24), byte(f2>>16), byte(f2>>8), byte(f2), byte(f3>>8), byte(f3))
	}
	xrefOff := b.Len()
	row(0, 0, 65535)
	for n := 1; n <= 4; n++ {
		row(1, uint32(off[n]), 0)
	}
	row(2, 4, 0)
	row(2, 4, 1)
	row(1, uint32(xrefOff), 0)
	fmt.Fprintf(&b, "7 0 obj\n<< /Type /XRef /Size 8 /W [1 4 2] /Root 1 0 R /Length %d >>\nstream\n", len(rows))
	b.Write(rows)
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xrefOff)
	return []byte(b.String())
}

// annotationAppearanceAssemble lays out objs as a classic-xref PDF whose
// catalog is object 1; numbers absent from objs are free entries.
func annotationAppearanceAssemble(objs map[int]string) []byte {
	maxNum := 0
	for n := range objs {
		maxNum = max(maxNum, n)
	}
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	offsets := map[int]int{}
	for n := 1; n <= maxNum; n++ {
		body, ok := objs[n]
		if !ok {
			continue
		}
		offsets[n] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	xrefOff := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", maxNum+1)
	for n := 1; n <= maxNum; n++ {
		if off, ok := offsets[n]; ok {
			fmt.Fprintf(&b, "%010d 00000 n \n", off)
		} else {
			b.WriteString("0000000000 00000 f \n")
		}
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", maxNum+1, xrefOff)
	return []byte(b.String())
}

// annotationAppearanceStream renders a stream body with dict entries and a
// matching /Length.
func annotationAppearanceStream(dict, data string) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
}

// annotationAppearanceImage is an uncompressed 2x2 DeviceGray image.
func annotationAppearanceImage() string {
	return annotationAppearanceStream("/Type /XObject /Subtype /Image /Width 2 /Height 2 /ColorSpace /DeviceGray /BitsPerComponent 8", "\x00\x01\x01\x00")
}

// annotationAppearanceForm is a Form XObject whose /Resources /XObject holds
// xobjects; withSubtype false leaves out /Type and /Subtype, as some writers
// do on appearance streams.
func annotationAppearanceForm(xobjects string, withSubtype bool) string {
	dict := "/BBox [0 0 10 10] /Resources << /XObject << " + xobjects + " >> >>"
	if withSubtype {
		dict = "/Type /XObject /Subtype /Form " + dict
	}
	return annotationAppearanceStream(dict, "q Q")
}

// annotationAppearanceImagesPDF builds three pages whose images are reached
// from page resources and from annotation appearances. Images A to E are
// objects 10 to 14.
//
// Page 1 (3): image A in its /XObject; /Annots [30 0 R], a /Stamp whose
// /AP /N stream 31 names A (/ImA) and form 32 (/Fm), which names B (/ImB).
// Page 2 (4): /Annots [21 0 R], a checkbox widget kid with no /T under field
// 20 (/T (Group)), /AP << /N << /On 22 0 R /Off 23 0 R >> /D << /On 24 0 R >> >>;
// 22 (no /Subtype) and 24 name C, 23 names D.
// Page 3 (5): /Annots [30 0 R and a direct /FreeText dictionary whose /AP /N
// stream 36 names E].
func annotationAppearanceImagesPDF() []byte {
	box := "/MediaBox [0 0 612 792]"
	freeText := "<< /Type /Annot /Subtype /FreeText /Rect [0 0 10 10] /DA (/Helv 10 Tf) /AP << /N 36 0 R >> >>"
	return annotationAppearanceAssemble(map[int]string{
		1:  "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [20 0 R] >> >>",
		2:  "<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>",
		3:  "<< /Type /Page /Parent 2 0 R " + box + " /Resources << /XObject << /ImA 10 0 R >> >> /Annots [30 0 R] >>",
		4:  "<< /Type /Page /Parent 2 0 R " + box + " /Resources << >> /Annots [21 0 R] >>",
		5:  "<< /Type /Page /Parent 2 0 R " + box + " /Resources << >> /Annots [30 0 R " + freeText + "] >>",
		10: annotationAppearanceImage(),
		11: annotationAppearanceImage(),
		12: annotationAppearanceImage(),
		13: annotationAppearanceImage(),
		14: annotationAppearanceImage(),
		20: "<< /FT /Btn /T (Group) /Kids [21 0 R] >>",
		21: "<< /Type /Annot /Subtype /Widget /Parent 20 0 R /P 4 0 R /Rect [0 0 10 10] /AS /Off /AP << /N << /On 22 0 R /Off 23 0 R >> /D << /On 24 0 R >> >> >>",
		22: annotationAppearanceForm("/ImC 12 0 R", false),
		23: annotationAppearanceForm("/ImD 13 0 R", true),
		24: annotationAppearanceForm("/ImC 12 0 R", true),
		30: "<< /Type /Annot /Subtype /Stamp /Rect [0 0 10 10] /AP << /N 31 0 R >> >>",
		31: annotationAppearanceForm("/ImA 10 0 R /Fm 32 0 R", true),
		32: annotationAppearanceForm("/ImB 11 0 R", true),
		36: annotationAppearanceForm("/ImE 14 0 R", true),
	})
}

// annotationAppearanceBoundsPDF builds two pages that exercise the walk
// bounds under appearance streams. Images F, G1, H and G are objects 10 to 13.
//
// Page 1 (3): /Annots [20 0 R 21 0 R]. Stamp 20's /AP /N stream 22 names F
// and form 23, which names 22 back (a cycle). Stamp 21's /AP /N stream 30
// heads a chain of 32 nested forms, 31 to 62: form 31 names G1 and form 32,
// form 62 (the 32nd, past the nesting cap) names G.
// Page 2 (4): image H in its /XObject.
func annotationAppearanceBoundsPDF() []byte {
	box := "/MediaBox [0 0 612 792]"
	objs := map[int]string{
		1:  "<< /Type /Catalog /Pages 2 0 R >>",
		2:  "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		3:  "<< /Type /Page /Parent 2 0 R " + box + " /Resources << >> /Annots [20 0 R 21 0 R] >>",
		4:  "<< /Type /Page /Parent 2 0 R " + box + " /Resources << /XObject << /ImH 12 0 R >> >> >>",
		10: annotationAppearanceImage(),
		11: annotationAppearanceImage(),
		12: annotationAppearanceImage(),
		13: annotationAppearanceImage(),
		20: "<< /Type /Annot /Subtype /Stamp /Rect [0 0 10 10] /AP << /N 22 0 R >> >>",
		21: "<< /Type /Annot /Subtype /Stamp /Rect [0 0 10 10] /AP << /N 30 0 R >> >>",
		22: annotationAppearanceForm("/ImF 10 0 R /Fm 23 0 R", true),
		23: annotationAppearanceForm("/Back 22 0 R", true),
		30: annotationAppearanceForm("/Fm 31 0 R", true),
	}
	for k := 1; k <= 32; k++ {
		num := 30 + k
		switch k {
		case 1:
			objs[num] = annotationAppearanceForm(fmt.Sprintf("/ImG1 11 0 R /Fm %d 0 R", num+1), true)
		case 32:
			objs[num] = annotationAppearanceForm("/ImG 13 0 R", true)
		default:
			objs[num] = annotationAppearanceForm(fmt.Sprintf("/Fm %d 0 R", num+1), true)
		}
	}
	return annotationAppearanceAssemble(objs)
}

// TestGenerateFixtures creates test PDF files used by the test suite.
// Run with: go test -run TestGenerateFixtures -v ./testdata/
func TestGenerateFixtures(t *testing.T) {
	t.Run("minimal.pdf", func(t *testing.T) {
		if _, err := os.Stat("minimal.pdf"); err == nil {
			t.Skip("minimal.pdf already exists")
		}
		if err := os.WriteFile("minimal.pdf", minimalPDFContent(), 0644); err != nil {
			t.Fatalf("failed to create minimal.pdf: %v", err)
		}
		// Verify pdfcpu can read it
		ctx, err := pdfcpu_api.ReadContextFile(context.Background(), "minimal.pdf")
		if err != nil {
			os.Remove("minimal.pdf")
			t.Fatalf("minimal.pdf is not valid according to pdfcpu: %v", err)
		}
		t.Logf("minimal.pdf created: %d pages", ctx.PageCount)
	})

	t.Run("multipage.pdf", func(t *testing.T) {
		if _, err := os.Stat("multipage.pdf"); err == nil {
			t.Skip("multipage.pdf already exists")
		}
		if err := os.WriteFile("multipage.pdf", multipagePDFContent(), 0644); err != nil {
			t.Fatalf("failed to create multipage.pdf: %v", err)
		}
		ctx, err := pdfcpu_api.ReadContextFile(context.Background(), "multipage.pdf")
		if err != nil {
			os.Remove("multipage.pdf")
			t.Fatalf("multipage.pdf is not valid according to pdfcpu: %v", err)
		}
		t.Logf("multipage.pdf created: %d pages", ctx.PageCount)
	})

	t.Run("page-count-mismatch.pdf", func(t *testing.T) {
		if _, err := os.Stat("page-count-mismatch.pdf"); err == nil {
			t.Skip("page-count-mismatch.pdf already exists")
		}
		if err := os.WriteFile("page-count-mismatch.pdf", pageCountMismatchPDFContent(), 0644); err != nil {
			t.Fatalf("failed to create page-count-mismatch.pdf: %v", err)
		}
		if _, err := pdfcpu_api.ReadContextFile(context.Background(), "page-count-mismatch.pdf"); err != nil {
			os.Remove("page-count-mismatch.pdf")
			t.Fatalf("page-count-mismatch.pdf does not parse in pdfcpu: %v", err)
		}
		t.Log("page-count-mismatch.pdf created")
	})

	t.Run("content-stream.pdf", func(t *testing.T) {
		if _, err := os.Stat("content-stream.pdf"); err == nil {
			t.Skip("content-stream.pdf already exists")
		}
		if err := os.WriteFile("content-stream.pdf", contentStreamPDFContent(), 0644); err != nil {
			t.Fatalf("failed to create content-stream.pdf: %v", err)
		}
		ctx, err := pdfcpu_api.ReadContextFile(context.Background(), "content-stream.pdf")
		if err != nil {
			os.Remove("content-stream.pdf")
			t.Fatalf("content-stream.pdf is not valid according to pdfcpu: %v", err)
		}
		t.Logf("content-stream.pdf created: %d pages", ctx.PageCount)
	})

	t.Run("empty-stream.pdf", func(t *testing.T) {
		if _, err := os.Stat("empty-stream.pdf"); err == nil {
			t.Skip("empty-stream.pdf already exists")
		}
		if err := os.WriteFile("empty-stream.pdf", emptyStreamPDFContent(), 0644); err != nil {
			t.Fatalf("failed to create empty-stream.pdf: %v", err)
		}
		ctx, err := pdfcpu_api.ReadContextFile(context.Background(), "empty-stream.pdf")
		if err != nil {
			os.Remove("empty-stream.pdf")
			t.Fatalf("empty-stream.pdf is not valid according to pdfcpu: %v", err)
		}
		t.Logf("empty-stream.pdf created: %d pages", ctx.PageCount)
	})

	// pdfcpu refuses the broken cross-reference stream trailer, so the file
	// is not checked against it.
	t.Run("xref-stream-checksum.pdf", func(t *testing.T) {
		if _, err := os.Stat("xref-stream-checksum.pdf"); err == nil {
			t.Skip("xref-stream-checksum.pdf already exists")
		}
		if err := os.WriteFile("xref-stream-checksum.pdf", xrefStreamChecksumPDFContent(), 0644); err != nil {
			t.Fatalf("failed to create xref-stream-checksum.pdf: %v", err)
		}
	})

	t.Run("malformed.pdf", func(t *testing.T) {
		if _, err := os.Stat("malformed.pdf"); err == nil {
			t.Skip("malformed.pdf already exists")
		}
		data := []byte("%PDF-1.4\n%%EOF\ngarbage xref corrupted data truncated")
		if err := os.WriteFile("malformed.pdf", data, 0644); err != nil {
			t.Fatalf("failed to create malformed.pdf: %v", err)
		}
	})

	t.Run("encrypted.pdf", func(t *testing.T) {
		if _, err := os.Stat("encrypted.pdf"); err == nil {
			t.Skip("encrypted.pdf already exists")
		}
		// Ensure minimal.pdf exists first
		if _, err := os.Stat("minimal.pdf"); os.IsNotExist(err) {
			if err := os.WriteFile("minimal.pdf", minimalPDFContent(), 0644); err != nil {
				t.Fatalf("failed to create minimal.pdf for encryption: %v", err)
			}
		}
		conf := pdfcpu_model.NewAESConfiguration("testpass", "ownerpass", 256)
		if err := pdfcpu_api.EncryptFile(context.Background(), "minimal.pdf", "encrypted.pdf", conf); err != nil {
			t.Fatalf("failed to create encrypted.pdf: %v", err)
		}
	})

	// testdata/encryption holds content-stream.pdf encrypted with the user
	// password userpw and the owner password ownerpw in three variants per
	// algorithm: user-owner (both set), owner-only (empty user password) and
	// empty-owner (user password userpw, /O computed from the empty owner
	// password). pdfcpu refuses an empty owner password, so the empty-owner
	// files pass one that hashes as empty: the 32-byte password padding
	// string for R2-R4, and a soft hyphen, which SASLprep maps to nothing, for
	// R5. pdfcpu writes RC4-40 as R2, RC4-128 and AES-128 as R4, and AES-256
	// as R5 for this PDF 1.4 source.
	//
	// These four are built with qpdf, not regenerated here (qpdf 12.4.2,
	// source testdata/content-stream.pdf):
	//
	//	rc4-128-r3-user-owner.pdf: qpdf --allow-weak-crypto --encrypt --user-password=userpw --owner-password=ownerpw --bits=128 --use-aes=n -- content-stream.pdf rc4-128-r3-user-owner.pdf
	//	aes-256-r6-user-owner.pdf: qpdf --encrypt --user-password=userpw --owner-password=ownerpw --bits=256 -- content-stream.pdf aes-256-r6-user-owner.pdf
	//	aes-256-r6-owner-only.pdf: qpdf --encrypt --user-password= --owner-password=ownerpw --bits=256 -- content-stream.pdf aes-256-r6-owner-only.pdf
	//	aes-256-r6-empty-owner.pdf: qpdf --encrypt --user-password=userpw --owner-password= --bits=256 --allow-insecure -- content-stream.pdf aes-256-r6-empty-owner.pdf
	//
	// testdata/encryption-summary holds two files with selectively restricted
	// permissions, also built with qpdf, not regenerated here (qpdf 12.4.2, run
	// in testdata/ after mkdir -p encryption-summary):
	//
	//	aes-256-r6-restricted.pdf (P -2108, /EncryptMetadata false): qpdf --encrypt --user-password=userpw --owner-password=ownerpw --bits=256 --cleartext-metadata --print=low --modify=form --extract=n -- content-stream.pdf encryption-summary/aes-256-r6-restricted.pdf
	//	rc4-128-r3-restricted.pdf (P -2588): qpdf --allow-weak-crypto --encrypt --user-password=userpw --owner-password=ownerpw --bits=128 --use-aes=n --print=low --modify=annotate --extract=n --accessibility=n -- content-stream.pdf encryption-summary/rc4-128-r3-restricted.pdf
	//
	// testdata/encryption-xref-stream holds an AES-128 file indexed by a
	// cross-reference stream whose /ID strings pdfcpu never decrypts. pdfcpu
	// writes encrypted files with an xref table only, so it is built with
	// qpdf, not regenerated here (qpdf 12.4.3, run in testdata/ after mkdir -p
	// encryption-xref-stream):
	//
	//	aes-128-xref-stream.pdf: qpdf --encrypt --user-password= --owner-password=ownerpw --bits=128 --use-aes=y -- --object-streams=generate content-stream.pdf encryption-xref-stream/aes-128-xref-stream.pdf
	const passwordPad = "\x28\xbf\x4e\x5e\x4e\x75\x8a\x41\x64\x00\x4e\x56\xff\xfa\x01\x08" +
		"\x2e\x2e\x00\xb6\xd0\x68\x3e\x80\x2f\x0c\xa9\xfe\x64\x53\x69\x7a"
	encryptionFixtures := []struct {
		name            string
		aes             bool
		bits            int
		userPW, ownerPW string
		// openWith is the password that opens the file as role; "" opens it
		// with no password.
		openWith, role string
	}{
		{"rc4-40-user-owner.pdf", false, 40, "userpw", "ownerpw", "userpw", pdfcore.AuthenticatedAsUser},
		{"rc4-40-owner-only.pdf", false, 40, "", "ownerpw", "", pdfcore.AuthenticatedAsUser},
		{"rc4-40-empty-owner.pdf", false, 40, "userpw", passwordPad, "", pdfcore.AuthenticatedAsOwner},
		{"rc4-128-user-owner.pdf", false, 128, "userpw", "ownerpw", "userpw", pdfcore.AuthenticatedAsUser},
		{"rc4-128-owner-only.pdf", false, 128, "", "ownerpw", "", pdfcore.AuthenticatedAsUser},
		{"rc4-128-empty-owner.pdf", false, 128, "userpw", passwordPad, "", pdfcore.AuthenticatedAsOwner},
		{"aes-128-user-owner.pdf", true, 128, "userpw", "ownerpw", "userpw", pdfcore.AuthenticatedAsUser},
		{"aes-128-owner-only.pdf", true, 128, "", "ownerpw", "", pdfcore.AuthenticatedAsUser},
		{"aes-128-empty-owner.pdf", true, 128, "userpw", passwordPad, "", pdfcore.AuthenticatedAsOwner},
		{"aes-256-r5-user-owner.pdf", true, 256, "userpw", "ownerpw", "userpw", pdfcore.AuthenticatedAsUser},
		{"aes-256-r5-owner-only.pdf", true, 256, "", "ownerpw", "", pdfcore.AuthenticatedAsUser},
		{"aes-256-r5-empty-owner.pdf", true, 256, "userpw", "\u00ad", "", pdfcore.AuthenticatedAsOwner},
	}
	for _, fx := range encryptionFixtures {
		path := filepath.Join("encryption", fx.name)
		t.Run(path, func(t *testing.T) {
			if _, err := os.Stat(path); err == nil {
				t.Skip(path + " already exists")
			}
			if err := os.MkdirAll("encryption", 0755); err != nil {
				t.Fatal(err)
			}
			conf := pdfcpu_model.NewRC4Configuration(fx.userPW, fx.ownerPW, fx.bits)
			if fx.aes {
				conf = pdfcpu_model.NewAESConfiguration(fx.userPW, fx.ownerPW, fx.bits)
			}
			if err := pdfcpu_api.EncryptFile(context.Background(), "content-stream.pdf", path, conf); err != nil {
				t.Fatalf("failed to create %s: %v", path, err)
			}
			ins := pdfcore.NewInspector()
			var info *pdfcore.DocumentInfo
			var err error
			if fx.openWith == "" {
				info, err = ins.Open("gen", path)
			} else {
				info, err = ins.OpenWithPassword("gen", path, fx.openWith)
			}
			if err != nil || info.AuthenticatedAs != fx.role {
				os.Remove(path)
				t.Fatalf("%s does not open as %s: %v", path, fx.role, err)
			}
			_ = ins.Close("gen")
		})
	}

	t.Run("fonts-mixed.pdf", func(t *testing.T) {
		if _, err := os.Stat("fonts-mixed.pdf"); err == nil {
			t.Skip("fonts-mixed.pdf already exists")
		}
		if err := os.WriteFile("fonts-mixed.pdf", fontsMixedPDFContent(), 0644); err != nil {
			t.Fatalf("failed to create fonts-mixed.pdf: %v", err)
		}
		// Verify pdfcpu can read it.
		ctx, err := pdfcpu_api.ReadContextFile(context.Background(), "fonts-mixed.pdf")
		if err != nil {
			os.Remove("fonts-mixed.pdf")
			t.Fatalf("fonts-mixed.pdf is not valid according to pdfcpu: %v", err)
		}
		t.Logf("fonts-mixed.pdf created: %d pages", ctx.PageCount)
	})

	t.Run("image-xobject.pdf", func(t *testing.T) {
		if _, err := os.Stat("image-xobject.pdf"); err == nil {
			t.Skip("image-xobject.pdf already exists")
		}
		if err := os.WriteFile("image-xobject.pdf", imageXObjectPDFContent(), 0644); err != nil {
			t.Fatalf("failed to create image-xobject.pdf: %v", err)
		}
		ctx, err := pdfcpu_api.ReadContextFile(context.Background(), "image-xobject.pdf")
		if err != nil {
			os.Remove("image-xobject.pdf")
			t.Fatalf("image-xobject.pdf is not valid according to pdfcpu: %v", err)
		}
		t.Logf("image-xobject.pdf created: %d pages", ctx.PageCount)
	})

	// Signature fixtures: a real programmatically signed
	// adbe.pkcs7.detached PDF plus its byte-surgery variants, the unsigned
	// placeholder, and the BER variants (openssl streamed, the Go-built
	// indefinite-length detached shape, that shape with a malformed final
	// end-of-contents, and that shape with non-zero bytes after the CMS), and
	// a DER detached signature whose leaf carries key usage, EKU, CRL DP and
	// AIA extensions; an adbe.x509.rsa_sha1 signature with an escaped literal
	// /Cert array, a document timestamp and its truncated twin, and a CMS
	// signature whose field ref repeats in /Fields and /Annots.
	// Each must parse through pdfcpu's default validation, except a parseOnly
	// fixture, which pdfcpu's validator refuses on purpose (a duplicate form
	// field node) and which must parse without validation, as pdfdebug opens
	// files.
	sigFixtures := []struct {
		name      string
		content   func(t *testing.T) []byte
		parseOnly bool
	}{
		{"signed.pdf", func(t *testing.T) []byte { return signedPDFContent(t, sigFixtureOpt{}) }, false},
		{"signed-notcovers.pdf", func(t *testing.T) []byte { return signedPDFContent(t, sigFixtureOpt{shortfall: 100}) }, false},
		{"signed-badcontents.pdf", func(t *testing.T) []byte { return signedPDFContent(t, sigFixtureOpt{corrupt: true}) }, false},
		{"unsigned-sig-field.pdf", func(t *testing.T) []byte { return unsignedSigFieldPDFContent() }, false},
		{"signed-ber.pdf", func(t *testing.T) []byte {
			return signedPDFContent(t, sigFixtureOpt{subFilter: "adbe.pkcs7.sha1", cms: sigFixtureOpenSSLStreamed})
		}, false},
		{"signed-ber-detached.pdf", func(t *testing.T) []byte {
			return signedPDFContent(t, sigFixtureOpt{cms: sigFixtureDetachedBER})
		}, false},
		{"signed-ber-badeoc.pdf", func(t *testing.T) []byte {
			return signedPDFContent(t, sigFixtureOpt{cms: sigFixtureDetachedBadEOC})
		}, false},
		{"signed-ber-trailing.pdf", func(t *testing.T) []byte {
			return signedPDFContent(t, sigFixtureOpt{cms: sigFixtureDetachedBERTrailing})
		}, false},
		{"signed-cert-extensions.pdf", func(t *testing.T) []byte {
			return signedPDFContent(t, sigFixtureOpt{cms: sigFixtureDetachedCertExtensions})
		}, false},
		{"signed-rsa-sha1-cert-array.pdf", rsaSHA1CertArrayPDFContent, false},
		{"signed-doc-timestamp.pdf", func(t *testing.T) []byte { return docTimestampPDFContent(t, false) }, false},
		{"signed-doc-timestamp-truncated.pdf", func(t *testing.T) []byte { return docTimestampPDFContent(t, true) }, false},
		{"signed-repeated-refs.pdf", repeatedRefsPDFContent, true},
	}
	for _, fx := range sigFixtures {
		t.Run(fx.name, func(t *testing.T) {
			if _, err := os.Stat(fx.name); err == nil {
				t.Skip(fx.name + " already exists")
			}
			if err := os.WriteFile(fx.name, fx.content(t), 0644); err != nil {
				t.Fatalf("failed to create %s: %v", fx.name, err)
			}
			var ctx *pdfcpu_model.Context
			var err error
			if fx.parseOnly {
				var f *os.File
				if f, err = os.Open(fx.name); err == nil {
					ctx, err = pdfcpu_api.ReadContext(context.Background(), f, pdfcpu_model.NewStatelessConfiguration())
					f.Close()
				}
			} else {
				ctx, err = pdfcpu_api.ReadContextFile(context.Background(), fx.name)
			}
			if err != nil {
				os.Remove(fx.name)
				t.Fatalf("%s is not valid according to pdfcpu: %v", fx.name, err)
			}
			t.Logf("%s created: %d pages", fx.name, ctx.PageCount)
		})
	}

	// Structural-compliance fixtures. Each must parse through
	// pdfcpu's default validation; pdfa-1b-clean.pdf is the veraPDF oracle
	// clean-case fixture.
	complFixtures := []struct {
		name    string
		content func() []byte
	}{
		{"non-embedded-font.pdf", nonEmbeddedFontPDFContent},
		{"no-output-intent.pdf", noOutputIntentPDFContent},
		{"untagged.pdf", untaggedPDFContent},
		{"tagged.pdf", taggedPDFContent},
		{"pdfa-1b-clean.pdf", pdfaCleanContent},
		{"structure.pdf", structurePDFContent},
		{"structure-broken.pdf", structureBrokenPDFContent},
		{"ua-structural-clean.pdf", func() []byte { return uaStructuralPDF("") }},
		{"ua-structural-unbalanced.pdf", func() []byte { return uaStructuralPDF("unbalanced") }},
		{"ua-structural-duplicate-mcid.pdf", func() []byte { return uaStructuralPDF("duplicate-mcid") }},
		{"ua-structural-orphan-mcid.pdf", func() []byte { return uaStructuralPDF("orphan-mcid") }},
		{"ua-structural-nested-mcid.pdf", func() []byte { return uaStructuralPDF("nested-mcid") }},
		{"ua-structural-empty-s.pdf", func() []byte { return uaStructuralPDF("empty-s") }},
		{"ua-structural-objr-linked.pdf", func() []byte { return uaStructuralPDF("objr-linked") }},
		{"ua-structural-objr-no-struct-parent.pdf", func() []byte { return uaStructuralPDF("objr-no-struct-parent") }},
		{"ua-structural-objr-missing-key.pdf", func() []byte { return uaStructuralPDF("objr-missing-key") }},
		{"ua-structural-objr-wrong-element.pdf", func() []byte { return uaStructuralPDF("objr-wrong-element") }},
		{"ua-structural-unmapped-type.pdf", func() []byte { return uaStructuralPDF("unmapped-type") }},
		{"ua-structural-rolemap-to-custom.pdf", func() []byte { return uaStructuralPDF("rolemap-to-custom") }},
		{"ua-structural-rolemap-cycle.pdf", func() []byte { return uaStructuralPDF("rolemap-cycle") }},
		{"ua-structural-rolemap-chain.pdf", func() []byte { return uaStructuralPDF("rolemap-chain") }},
		{"ua-structural-standard-remapped.pdf", func() []byte { return uaStructuralPDF("standard-remapped") }},
		{"ua2-structural-clean.pdf", func() []byte { return ua2StructuralPDF("") }},
		{"ua2-structural-pdf2-types.pdf", func() []byte { return ua2StructuralPDF("pdf2-types") }},
		{"ua2-structural-default-namespace.pdf", func() []byte { return ua2StructuralPDF("default-namespace") }},
		{"ua2-structural-namespace-chain.pdf", func() []byte { return ua2StructuralPDF("namespace-chain") }},
		{"ua2-structural-standard-remapped.pdf", func() []byte { return ua2StructuralPDF("standard-remapped") }},
		{"ua2-structural-mathml.pdf", func() []byte { return ua2StructuralPDF("mathml") }},
		{"ua2-structural-objr-linked.pdf", func() []byte { return ua2StructuralPDF("objr-linked") }},
		{"ua2-structural-unmapped-type.pdf", func() []byte { return ua2StructuralPDF("unmapped-type") }},
		{"ua2-structural-type-of-other-namespace.pdf", func() []byte { return ua2StructuralPDF("type-of-other-namespace") }},
		{"ua2-structural-namespace-cycle.pdf", func() []byte { return ua2StructuralPDF("namespace-cycle") }},
		{"ua2-structural-same-namespace-mapping.pdf", func() []byte { return ua2StructuralPDF("same-namespace-mapping") }},
		{"ua2-structural-standard-to-custom.pdf", func() []byte { return ua2StructuralPDF("standard-to-custom") }},
		{"ua2-structural-namespace-not-listed.pdf", func() []byte { return ua2StructuralPDF("namespace-not-listed") }},
		{"ua2-structural-empty-s.pdf", func() []byte { return ua2StructuralPDF("empty-s") }},
		{"ua2-structural-orphan-mcid.pdf", func() []byte { return ua2StructuralPDF("orphan-mcid") }},
		{"ua2-structural-objr-no-struct-parent.pdf", func() []byte { return ua2StructuralPDF("objr-no-struct-parent") }},
		{"ua2-structural-objr-wrong-element.pdf", func() []byte { return ua2StructuralPDF("objr-wrong-element") }},
	}
	for _, fx := range complFixtures {
		t.Run(fx.name, func(t *testing.T) {
			if _, err := os.Stat(fx.name); err == nil {
				t.Skip(fx.name + " already exists")
			}
			if err := os.WriteFile(fx.name, fx.content(), 0644); err != nil {
				t.Fatalf("failed to create %s: %v", fx.name, err)
			}
			ctx, err := pdfcpu_api.ReadContextFile(context.Background(), fx.name)
			if err != nil {
				os.Remove(fx.name)
				t.Fatalf("%s is not valid according to pdfcpu: %v", fx.name, err)
			}
			t.Logf("%s created: %d pages", fx.name, ctx.PageCount)
		})
	}

	// Name fixtures in a subdirectory, so the top-level testdata glob does
	// not pick them up. pdfcpu's validator refuses names that are not valid
	// UTF-8 in typed positions (/BM, /ColorSpace), so they must parse
	// without validation, as pdfdebug opens files.
	nameFixtures := []struct {
		name    string
		content []byte
	}{
		{"pdf-names/invalid-utf8-names.pdf", invalidUTF8NamesPDFContent("")},
		{"pdf-names/invalid-utf8-names-changed.pdf", invalidUTF8NamesPDFContent("changed")},
		{"pdf-names/raw-byte-name-tokens.pdf", rawByteNameTokensPDFContent()},
	}
	for _, fx := range nameFixtures {
		t.Run(fx.name, func(t *testing.T) {
			if _, err := os.Stat(fx.name); err == nil {
				t.Skip(fx.name + " already exists")
			}
			if err := os.MkdirAll(filepath.Dir(fx.name), 0755); err != nil {
				t.Fatalf("mkdir %s: %v", filepath.Dir(fx.name), err)
			}
			if err := os.WriteFile(fx.name, fx.content, 0644); err != nil {
				t.Fatalf("failed to create %s: %v", fx.name, err)
			}
			f, err := os.Open(fx.name)
			if err != nil {
				t.Fatalf("open %s: %v", fx.name, err)
			}
			ctx, err := pdfcpu_api.ReadContext(context.Background(), f, pdfcpu_model.NewStatelessConfiguration())
			f.Close()
			if err != nil {
				os.Remove(fx.name)
				t.Fatalf("%s is not valid according to pdfcpu: %v", fx.name, err)
			}
			t.Logf("%s created: %d pages", fx.name, ctx.PageCount)
		})
	}

	// Object syntax and annotation appearance fixtures, in subdirectories so
	// the top-level testdata glob does not pick them up. Each object syntax
	// file holds objects pdfcpu reads only by skipping or replacing part of
	// them, or cross-reference data it reads around, so each must parse
	// without validation, as pdfdebug opens files.
	annot := "<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] >>"
	syntaxFixtures := []struct {
		name    string
		content []byte
	}{
		{"object-syntax/missing-dict-value.pdf", objectSyntaxClassicPDF([]string{
			"<< /Type /Annot /Subtype /Link /Rect /Border [0 0 0] >>",
			"<< /Type /Annot /Subtype /Link /Dest /Border [0 0 0] /Rect [0 0 10 10] >>",
			"<< /X 1 /Y >>",
		}, "")},
		{"object-syntax/duplicate-key.pdf", objectSyntaxClassicPDF([]string{
			"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10] /Rect [1 1 2 2] >>",
		}, "")},
		{"object-syntax/unterminated.pdf", objectSyntaxClassicPDF([]string{
			"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10]",
			"<< /Type /Annot /Subtype /Link /Rect [0 0 10 10 >>",
		}, "")},
		{"object-syntax/null-objects.pdf", objectSyntaxClassicPDF([]string{"  ", "null", "@@@ ))) garbage"}, "")},
		{"object-syntax/header-mismatch.pdf", objectSyntaxClassicPDF([]string{annot}, "header-mismatch")},
		{"object-syntax/shifted-offsets.pdf", objectSyntaxClassicPDF(nil, "shifted")},
		{"object-syntax/offset-zero-entry.pdf", objectSyntaxClassicPDF(nil, "offset-zero")},
		{"object-syntax/objstm-broken-object.pdf", objectSyntaxObjStmPDF("<< /A 1")},
		{"object-syntax/objstm-non-name-key.pdf", objectSyntaxObjStmPDF("<< /Rect /Border [0 0 0] >>")},
		{"annotation-appearances/appearance-images.pdf", annotationAppearanceImagesPDF()},
		{"annotation-appearances/appearance-bounds.pdf", annotationAppearanceBoundsPDF()},
	}
	for _, fx := range syntaxFixtures {
		t.Run(fx.name, func(t *testing.T) {
			if _, err := os.Stat(fx.name); err == nil {
				t.Skip(fx.name + " already exists")
			}
			if err := os.MkdirAll(filepath.Dir(fx.name), 0755); err != nil {
				t.Fatalf("mkdir %s: %v", filepath.Dir(fx.name), err)
			}
			if err := os.WriteFile(fx.name, fx.content, 0644); err != nil {
				t.Fatalf("failed to create %s: %v", fx.name, err)
			}
			f, err := os.Open(fx.name)
			if err != nil {
				t.Fatalf("open %s: %v", fx.name, err)
			}
			ctx, err := pdfcpu_api.ReadContext(context.Background(), f, pdfcpu_model.NewStatelessConfiguration())
			f.Close()
			if err != nil {
				os.Remove(fx.name)
				t.Fatalf("%s does not parse in pdfcpu: %v", fx.name, err)
			}
			t.Logf("%s created: %d pages", fx.name, ctx.PageCount)
		})
	}
}
