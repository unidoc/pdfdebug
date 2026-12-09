package pdfcore

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"fmt"
	"math/big"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGetSignatures_RSASHA1CertArrayFixture(t *testing.T) {
	f := openSigFixture(t, "signed-rsa-sha1-cert-array.pdf")
	if f.DecomposeError != "" || len(f.Certificates) != 2 {
		t.Fatalf("DecomposeError = %q, %d certificates; want none and 2", f.DecomposeError, len(f.Certificates))
	}
	if f.Signer == nil || f.Signer.Subject != f.Certificates[0].Subject || !f.SignerIdentified {
		t.Errorf("Signer = %+v, want /Cert[0] %q", f.Signer, f.Certificates[0].Subject)
	}
	if f.DigestAlgorithm != "SHA-256" || f.SignatureAlgorithm != "" {
		t.Errorf("DigestAlgorithm, SignatureAlgorithm = %q, %q; want SHA-256 and empty", f.DigestAlgorithm, f.SignatureAlgorithm)
	}
	if want := len(fixtureCMSPayload(t, "signed-rsa-sha1-cert-array.pdf")); f.ContentsLength == nil || *f.ContentsLength != want {
		t.Errorf("ContentsLength = %v, want %d", f.ContentsLength, want)
	}
	if f.CMSDeclaredLength != nil {
		t.Errorf("CMSDeclaredLength = %d, want nil for rsa_sha1", *f.CMSDeclaredLength)
	}
	for _, n := range f.Notes {
		if strings.HasPrefix(n, digestNotRead) || strings.HasPrefix(n, "/Cert[") {
			t.Errorf("unexpected note %q", n)
		}
	}
}

func TestGetSignatures_DocTimestampFixture(t *testing.T) {
	f := openSigFixture(t, "signed-doc-timestamp.pdf")
	if f.Type != "document-timestamp" || f.DigestAlgorithm != "SHA-512" {
		t.Errorf("Type, DigestAlgorithm = %q, %q; want document-timestamp, SHA-512", f.Type, f.DigestAlgorithm)
	}
	want := &TimestampInfo{
		MessageImprintAlgorithm: "SHA-256",
		GenTimeRaw:              "20261026081530.5Z",
		GenTime:                 "2026-10-26T08:15:30.5Z",
		TSA:                     "CN=pdfdebug Test TSA,O=UniDoc Test",
	}
	if !reflect.DeepEqual(f.Timestamp, want) {
		t.Errorf("Timestamp = %+v, want %+v", f.Timestamp, want)
	}
	if f.ContentsLength == nil || f.CMSDeclaredLength == nil || *f.CMSDeclaredLength > *f.ContentsLength {
		t.Errorf("ContentsLength, CMSDeclaredLength = %v, %v; want both set, declared not larger", f.ContentsLength, f.CMSDeclaredLength)
	}
}

func TestGetSignatures_TruncatedTimestampFixture(t *testing.T) {
	b := fixtureCMSPayload(t, "signed-doc-timestamp-truncated.pdf")
	if len(b) != 1024 || b[0] != 0x30 || b[1] != 0x82 {
		t.Fatalf("fixture /Contents is %d bytes starting % X, want 1024 bytes starting 30 82", len(b), b[:2])
	}
	declared := 4 + (int(b[2])<<8 | int(b[3]))
	f := openSigFixture(t, "signed-doc-timestamp-truncated.pdf")
	if f.ContentsLength == nil || *f.ContentsLength != 1024 {
		t.Errorf("ContentsLength = %v, want 1024", f.ContentsLength)
	}
	if f.CMSDeclaredLength == nil || *f.CMSDeclaredLength != declared {
		t.Errorf("CMSDeclaredLength = %v, want %d", f.CMSDeclaredLength, declared)
	}
	note := "CMS declares " + strconv.Itoa(declared) + " bytes but /Contents holds 1024; the CMS is cut short"
	if !containsString(f.Notes, note) {
		t.Errorf("Notes = %q, want %q", f.Notes, note)
	}
	if f.DecomposeError == "" || f.Timestamp != nil {
		t.Errorf("DecomposeError = %q, Timestamp = %+v; want the parse failure and no timestamp", f.DecomposeError, f.Timestamp)
	}
}

func TestGetSignatures_LengthsOnBERAndCorruptFixtures(t *testing.T) {
	for _, name := range []string{"signed-ber.pdf", "signed-badcontents.pdf"} {
		t.Run(name, func(t *testing.T) {
			f := openSigFixture(t, name)
			if want := len(fixtureCMSPayload(t, name)); f.ContentsLength == nil || *f.ContentsLength != want {
				t.Errorf("ContentsLength = %v, want %d", f.ContentsLength, want)
			}
			if f.CMSDeclaredLength != nil {
				t.Errorf("CMSDeclaredLength = %d, want nil", *f.CMSDeclaredLength)
			}
			if f.Timestamp != nil {
				t.Errorf("Timestamp = %+v on a CMS signature", f.Timestamp)
			}
		})
	}
}

func TestGetSignatures_AllZeroContentsHasNoDeclaredLength(t *testing.T) {
	// A CMS /Contents of only zero padding has a length but no declared CMS
	// length.
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /T (a) /FT /Sig /V 9 0 R >>"},
		rawObj{9, "<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /Contents <" + strings.Repeat("00", 64) + "> >>"},
	))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != 1 {
		t.Fatalf("listed %d fields, want 1", len(list.Signatures))
	}
	f := list.Signatures[0]
	if f.ContentsLength == nil || *f.ContentsLength != 64 {
		t.Errorf("ContentsLength = %v, want 64", f.ContentsLength)
	}
	if f.CMSDeclaredLength != nil {
		t.Errorf("CMSDeclaredLength = %d, want nil", *f.CMSDeclaredLength)
	}
}

func TestGetSignatures_NonSequenceContentsHasNoDeclaredLength(t *testing.T) {
	// A CMS /Contents whose first element is not a SEQUENCE declares no CMS
	// length and gets no cut-short note, however large its header says it is.
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /T (a) /FT /Sig /V 9 0 R >>"},
		rawObj{9, "<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.pkcs7.detached /Contents <047fffffff" + strings.Repeat("00", 59) + "> >>"},
	))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != 1 {
		t.Fatalf("listed %d fields, want 1", len(list.Signatures))
	}
	f := list.Signatures[0]
	if f.ContentsLength == nil || *f.ContentsLength != 64 {
		t.Errorf("ContentsLength = %v, want 64", f.ContentsLength)
	}
	if f.CMSDeclaredLength != nil {
		t.Errorf("CMSDeclaredLength = %d, want nil", *f.CMSDeclaredLength)
	}
	for _, n := range f.Notes {
		if strings.Contains(n, "cut short") {
			t.Errorf("unexpected note %q", n)
		}
	}
}

func TestGetSignatures_RepeatedRefsFixture(t *testing.T) {
	f := openSigFixture(t, "signed-repeated-refs.pdf")
	if f.FieldRef != "4 0 R" {
		t.Errorf("FieldRef = %q, want 4 0 R", f.FieldRef)
	}
	want := []RepeatedRef{{"4 0 R", "/AcroForm /Fields", 2}, {"4 0 R", "/Annots of page 1", 2}}
	if !reflect.DeepEqual(f.RepeatedRefs, want) {
		t.Errorf("RepeatedRefs = %+v, want %+v", f.RepeatedRefs, want)
	}
}

func TestGetSignatures_IncrementalLTVFieldRefs(t *testing.T) {
	ins := NewInspector()
	if _, err := ins.Open("ltv", filepath.Join(testdataDir(t), "signed-incremental-ltv.pdf")); err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { _ = ins.Close("ltv") })
	list, err := ins.GetSignatures("ltv")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	var refs []string
	for _, f := range list.Signatures {
		refs = append(refs, f.FieldRef)
		if f.RepeatedRefs != nil {
			t.Errorf("%s: RepeatedRefs = %+v, want nil", f.FieldName, f.RepeatedRefs)
		}
	}
	if want := []string{"7 0 R", "15 0 R", "22 0 R", "29 0 R", "36 0 R"}; !reflect.DeepEqual(refs, want) {
		t.Errorf("FieldRef values = %q, want %q", refs, want)
	}
}

func containsString(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// digestTestCert issues a certificate for pub, self-signed by a throwaway CA
// key.
func digestTestCert(t *testing.T, ca *rsa.PrivateKey, pub any) *x509.Certificate {
	t.Helper()
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "digest test"},
		NotBefore: time.Unix(0, 0), NotAfter: time.Unix(1<<31, 0)}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, ca)
	if err != nil {
		t.Fatalf("CreateCertificate: %v", err)
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("ParseCertificate: %v", err)
	}
	return c
}

func TestPKCS1DigestAlgorithm(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cert := digestTestCert(t, key, &key.PublicKey)
	d := sha256.Sum256([]byte("signed range"))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, d[:])
	if err != nil {
		t.Fatal(err)
	}
	octets := mustMarshal(t, sig)

	t.Run("OCTET STRING with zero padding", func(t *testing.T) {
		oid, notes, err := pkcs1DigestAlgorithm(cert, append(append([]byte{}, octets...), make([]byte, 64)...), nil)
		if err != nil || algorithmName(oid) != "SHA-256" || len(notes) != 0 {
			t.Errorf("= %v, %q, %v; want SHA-256, no notes, no error", oid, notes, err)
		}
	})
	t.Run("one non-zero byte after the signature", func(t *testing.T) {
		in := append(append([]byte{}, octets...), 5, 0, 0)
		_, notes, err := pkcs1DigestAlgorithm(cert, in, nil)
		want := "1 byte after the PKCS#1 signature at /Contents offset " + strconv.Itoa(len(octets)) + " contains non-zero data"
		if err != nil || len(notes) != 1 || notes[0] != want {
			t.Errorf("notes = %q, err = %v; want [%q]", notes, err, want)
		}
	})
	t.Run("non-zero bytes after the signature", func(t *testing.T) {
		in := append(append([]byte{}, octets...), 0, 7, 0, 9, 0)
		_, notes, err := pkcs1DigestAlgorithm(cert, in, nil)
		want := "4 bytes after the PKCS#1 signature at /Contents offset " + strconv.Itoa(len(octets)) + " contain non-zero data"
		if err != nil || len(notes) != 1 || notes[0] != want {
			t.Errorf("notes = %q, err = %v; want [%q]", notes, err, want)
		}
	})

	ecKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	huge := make([]byte, 2050)
	huge[0], huge[len(huge)-1] = 0x80, 1
	ff := make([]byte, len(sig))
	for i := range ff {
		ff[i] = 0xFF
	}
	bad := []struct {
		name     string
		cert     *x509.Certificate
		contents []byte
		want     string
	}{
		{"empty", cert, nil, "/Contents is not a DER OCTET STRING"},
		{"not an OCTET STRING", cert, []byte{0x30, 0x03, 0x02, 0x01, 0x00}, "/Contents is not a DER OCTET STRING"},
		{"OCTET STRING cut short", cert, octets[:len(octets)-1], "/Contents is not a DER OCTET STRING"},
		{"ECDSA key", digestTestCert(t, key, &ecKey.PublicKey), octets, "/Cert[0] key is not RSA"},
		{"modulus over the limit", digestTestCert(t, key, &rsa.PublicKey{N: new(big.Int).SetBytes(huge), E: 65537}),
			mustMarshal(t, make([]byte, 2050)), "/Cert[0] RSA modulus is 16400 bits, over the 16384-bit limit"},
		{"exponent over the limit", digestTestCert(t, key, &rsa.PublicKey{N: key.N, E: 1 << 31}),
			octets, "/Cert[0] RSA exponent is 2147483648, over the 2^31-1 limit"},
		{"signature one byte short", cert, mustMarshal(t, sig[1:]), "signature is 255 bytes, the modulus is 256"},
		{"value not below the modulus", cert, mustMarshal(t, ff), "signature value is not below the modulus"},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			oid, _, err := pkcs1DigestAlgorithm(tc.cert, tc.contents, nil)
			if err == nil || err.Error() != tc.want {
				t.Errorf("= %v, %v; want error %q", oid, err, tc.want)
			}
		})
	}
}

func TestReadTimestamp_EncapsulatedContentNotes(t *testing.T) {
	oidData := asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 7, 1}
	tst := gapTSTInfo(t, gapTST{})
	cases := []struct {
		name  string
		encap []byte
		note  string
	}{
		{"not TSTInfo", gapTLV(0x30, mustMarshal(t, oidData), gapTLV(0xA0, gapTLV(0x04, tst))),
			"encapsulated content is 1.2.840.113549.1.7.1, not TSTInfo"},
		{"detached", gapTLV(0x30, mustMarshal(t, oidTSTInfo)), "TSTInfo not present (detached content)"},
		{"bytes after the eContent OCTET STRING", gapTLV(0x30, mustMarshal(t, oidTSTInfo), gapTLV(0xA0, gapTLV(0x04, tst), []byte{0x05, 0x00})),
			"TSTInfo not read: eContent: 2 bytes after the OCTET STRING"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := SignatureField{}
			readTimestamp(asn1.RawValue{FullBytes: tc.encap}, &f)
			if f.Timestamp != nil || len(f.Notes) != 1 || f.Notes[0] != tc.note {
				t.Errorf("Timestamp = %+v, Notes = %q; want nil and [%q]", f.Timestamp, f.Notes, tc.note)
			}
		})
	}
	prefixed := []struct {
		name   string
		encap  []byte
		prefix string
	}{
		{"EncapsulatedContentInfo without an OID", gapTLV(0x30, gapTLV(0x02, []byte{1})),
			"TSTInfo not read: EncapsulatedContentInfo: "},
		{"eContent not an OCTET STRING", gapTLV(0x30, mustMarshal(t, oidTSTInfo), gapTLV(0xA0, gapTLV(0x02, []byte{1}))),
			"TSTInfo not read: eContent: "},
		{"TSTInfo that does not parse", gapTLV(0x30, mustMarshal(t, oidTSTInfo), gapTLV(0xA0, gapTLV(0x04, gapTLV(0x04, tst)))),
			"TSTInfo not read: TSTInfo is not a SEQUENCE"},
	}
	for _, tc := range prefixed {
		t.Run(tc.name, func(t *testing.T) {
			f := SignatureField{}
			readTimestamp(asn1.RawValue{FullBytes: tc.encap}, &f)
			if f.Timestamp != nil || len(f.Notes) != 1 || !strings.HasPrefix(f.Notes[0], tc.prefix) {
				t.Errorf("Timestamp = %+v, Notes = %q; want nil and one note starting %q", f.Timestamp, f.Notes, tc.prefix)
			}
		})
	}

	f := SignatureField{}
	readTimestamp(asn1.RawValue{FullBytes: gapTLV(0x30, mustMarshal(t, oidTSTInfo), gapTLV(0xA0, gapTLV(0x04, tst)))}, &f)
	if f.Timestamp == nil || f.Timestamp.MessageImprintAlgorithm != "SHA-256" || len(f.Notes) != 0 {
		t.Errorf("Timestamp = %+v, Notes = %q; want a SHA-256 imprint and no notes", f.Timestamp, f.Notes)
	}
}

func TestReadTimestamp_GenTimeDERForm(t *testing.T) {
	const note = "genTime is not in DER form (YYYYMMDDHHMMSS, an optional '.' fraction without trailing zeros, then Z)"
	cases := []struct {
		raw, genTime, note string
	}{
		{"20240102150405Z", "2024-01-02T15:04:05Z", ""},
		{"20240102150405.125Z", "2024-01-02T15:04:05.125Z", ""},
		{"20240102150405,5Z", "2024-01-02T15:04:05.5Z", note},
		{"20240102150405.120Z", "2024-01-02T15:04:05.12Z", note},
		{"2024XX02150405Z", "", ""},
		{"20240101120000.1234567891Z", "2024-01-01T12:00:00.123456789Z", "genTime fraction has 10 digits; genTime is cut to nanoseconds (9 digits)"},
	}
	for _, tc := range cases {
		t.Run(tc.raw, func(t *testing.T) {
			tst := gapTSTInfo(t, gapTST{genTime: tc.raw})
			f := SignatureField{}
			readTimestamp(asn1.RawValue{FullBytes: gapTLV(0x30, mustMarshal(t, oidTSTInfo), gapTLV(0xA0, gapTLV(0x04, tst)))}, &f)
			if f.Timestamp == nil {
				t.Fatalf("Timestamp nil, Notes = %q", f.Notes)
			}
			if f.Timestamp.GenTimeRaw != tc.raw || f.Timestamp.GenTime != tc.genTime {
				t.Errorf("genTimeRaw, genTime = %q, %q; want %q, %q", f.Timestamp.GenTimeRaw, f.Timestamp.GenTime, tc.raw, tc.genTime)
			}
			var want []string
			if tc.note != "" {
				want = []string{tc.note}
			}
			if !reflect.DeepEqual(f.Notes, want) {
				t.Errorf("Notes = %q, want %q", f.Notes, want)
			}
		})
	}
}

// A widget repeated in its field's /Kids, or a /T-less field listed in its
// own /Kids, is still reported once per repeating array.
func TestGetSignatures_RepeatedRefsDuplicateOwners(t *testing.T) {
	cases := []struct {
		name  string
		field string
		annot string
		want  []RepeatedRef
	}{
		{
			name:  "widget twice in /Kids",
			field: "<< /FT /Sig /T (s) /Kids [5 0 R 5 0 R] >>",
			annot: "[5 0 R 5 0 R]",
			want:  []RepeatedRef{{"5 0 R", "/Kids of 4 0 R", 2}, {"5 0 R", "/Annots of page 1", 2}},
		},
		{
			name:  "field in its own /Kids",
			field: "<< /FT /Sig /Type /Annot /Subtype /Widget /Kids [4 0 R] >>",
			annot: "[4 0 R 4 0 R]",
			want:  []RepeatedRef{{"4 0 R", "/Annots of page 1", 2}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ins, _ := openUnvalidated(t, rawPDF(
				rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>"},
				rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
				rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots " + tc.annot + " >>"},
				rawObj{4, tc.field},
				rawObj{5, "<< /Type /Annot /Subtype /Widget /Parent 4 0 R /Rect [0 0 0 0] >>"},
			))
			list, err := ins.GetSignatures("raw")
			if err != nil {
				t.Fatalf("GetSignatures: %v", err)
			}
			if len(list.Signatures) != 1 {
				t.Fatalf("%d signature fields, want 1", len(list.Signatures))
			}
			if got := list.Signatures[0].RepeatedRefs; !reflect.DeepEqual(got, tc.want) {
				t.Errorf("RepeatedRefs = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// One indirect /Annots array shared by many pages is reported once, at its
// first page, and a field lists at most maxRepeatedRefs repeats.
func TestGetSignatures_RepeatedRefsSharedAnnotsBounded(t *testing.T) {
	const pages, widgets = 500, 40
	const fieldNum, arrNum, firstWidget, firstPage = 3, 4, 10, 100
	var kids, annots []string
	objs := []rawObj{
		{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [3 0 R] >> >>"},
		{arrNum, ""},
	}
	for w := 0; w < widgets; w++ {
		ref := fmt.Sprintf("%d 0 R", firstWidget+w)
		kids = append(kids, ref)
		annots = append(annots, ref, ref)
		objs = append(objs, rawObj{firstWidget + w, "<< /Type /Annot /Subtype /Widget /Parent 3 0 R /Rect [0 0 0 0] >>"})
	}
	objs[1].body = "[" + strings.Join(annots, " ") + "]"
	objs = append(objs, rawObj{fieldNum, "<< /FT /Sig /T (s) /Kids [" + strings.Join(kids, " ") + "] >>"})
	var pageRefs []string
	for p := 0; p < pages; p++ {
		pageRefs = append(pageRefs, fmt.Sprintf("%d 0 R", firstPage+p))
		objs = append(objs, rawObj{firstPage + p, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots 4 0 R >>"})
	}
	objs = append(objs, rawObj{2, fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", strings.Join(pageRefs, " "), pages)})

	ins, _ := openUnvalidated(t, rawPDF(objs...))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != 1 {
		t.Fatalf("%d signature fields, want 1", len(list.Signatures))
	}
	f := list.Signatures[0]
	if len(f.RepeatedRefs) != maxRepeatedRefs || f.RepeatedRefsOmitted != widgets-maxRepeatedRefs {
		t.Fatalf("%d RepeatedRefs, %d omitted; want %d and %d", len(f.RepeatedRefs), f.RepeatedRefsOmitted, maxRepeatedRefs, widgets-maxRepeatedRefs)
	}
	for i, r := range f.RepeatedRefs {
		want := RepeatedRef{fmt.Sprintf("%d 0 R", firstWidget+i), "/Annots of page 1 (shared by 500 pages)", 2}
		if r != want {
			t.Errorf("RepeatedRefs[%d] = %+v, want %+v", i, r, want)
		}
	}
}

// A page object listed more than once in the page tree has its direct
// /Annots array reported once.
func TestGetSignatures_RepeatedRefsRepeatedPageObject(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R 3 0 R 3 0 R] /Count 3 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [4 0 R 4 0 R] >>"},
		rawObj{4, "<< /FT /Sig /T (s) /Type /Annot /Subtype /Widget /Rect [0 0 0 0] >>"},
	))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != 1 {
		t.Fatalf("%d signature fields, want 1", len(list.Signatures))
	}
	want := []RepeatedRef{{"4 0 R", "/Annots of page 1 (shared by 3 pages)", 2}}
	if got := list.Signatures[0].RepeatedRefs; !reflect.DeepEqual(got, want) || list.Signatures[0].RepeatedRefsOmitted != 0 {
		t.Errorf("RepeatedRefs = %+v, omitted %d; want %+v and 0", got, list.Signatures[0].RepeatedRefsOmitted, want)
	}
}

// A child field repeated in its parent's /Kids is reported whether the walk
// reaches it through the parent or first through /AcroForm /Fields.
func TestGetSignatures_RepeatedRefsKidsWalkOrder(t *testing.T) {
	for _, fields := range []string{"[4 0 R 6 0 R]", "[6 0 R 4 0 R]"} {
		t.Run(fields, func(t *testing.T) {
			ins, _ := openUnvalidated(t, rawPDF(
				rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields " + fields + " >> >>"},
				rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
				rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
				rawObj{4, "<< /T (p) /FT /Sig /Kids [6 0 R 6 0 R] >>"},
				rawObj{6, "<< /T (c) /FT /Sig /Parent 4 0 R /Type /Annot /Subtype /Widget /Rect [0 0 0 0] >>"},
			))
			list, err := ins.GetSignatures("raw")
			if err != nil {
				t.Fatalf("GetSignatures: %v", err)
			}
			if len(list.Signatures) != 1 {
				t.Fatalf("%d signature fields, want 1", len(list.Signatures))
			}
			want := []RepeatedRef{{"6 0 R", "/Kids of 4 0 R", 2}}
			if got := list.Signatures[0].RepeatedRefs; !reflect.DeepEqual(got, want) {
				t.Errorf("RepeatedRefs = %+v, want %+v", got, want)
			}
		})
	}
}

func TestGetSignatures_KidsRefToFieldDictKeepsThatField(t *testing.T) {
	// A parent whose /Kids is a ref to a field dict, not an array: the field
	// it points at is still listed when /Fields reaches it.
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [5 0 R 6 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{5, "<< /T (p) /Kids 6 0 R >>"},
		rawObj{6, "<< /T (sig) /FT /Sig >>"},
	))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	var names []string
	for _, f := range list.Signatures {
		names = append(names, f.FieldName)
	}
	if len(names) != 1 || names[0] != "sig" {
		t.Fatalf("listed fields = %q, want [sig]", names)
	}
}

func TestGetSignatures_SharedIndirectKidsOfDirectFieldsWalkedOnce(t *testing.T) {
	// Direct child fields whose /Kids point back at the indirect array that
	// holds them: each level would recurse into both children again.
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields 10 0 R >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{10, "[<< /T (a) /FT /Sig /Kids 10 0 R >> << /T (b) /FT /Sig /Kids 10 0 R >>]"},
	))
	type result struct {
		list *SignatureList
		err  error
	}
	done := make(chan result, 1)
	go func() {
		list, err := ins.GetSignatures("raw")
		done <- result{list, err}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("GetSignatures: %v", r.err)
		}
		// Both fields have child fields through the shared array, so neither
		// is a terminal signature field.
		if len(r.list.Signatures) != 0 {
			t.Errorf("listed %d fields, want 0", len(r.list.Signatures))
		}
	case <-time.After(10 * time.Second):
		t.Fatal("GetSignatures did not return within 10s on a shared indirect /Kids array")
	}
}

func TestGetSignatures_SharedKidsArrayParentsNotListed(t *testing.T) {
	// Two parents share one indirect /Kids array holding a child field: only
	// the child is a signature field.
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /T (a) /FT /Sig /Kids 20 0 R >>"},
		rawObj{5, "<< /T (b) /FT /Sig /Kids 20 0 R >>"},
		rawObj{6, "<< /T (c) >>"},
		rawObj{20, "[6 0 R]"},
	))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	var names []string
	for _, f := range list.Signatures {
		names = append(names, f.FieldName)
	}
	if len(names) != 1 || names[0] != "a.c" {
		t.Fatalf("listed fields = %q, want [a.c]", names)
	}
}

func TestGetSignatures_SharedWidgetKidsArrayRepeatsOnEachField(t *testing.T) {
	// Two fields share one indirect /Kids array holding only a widget: both
	// are listed and both own the widget repeated in the page /Annots.
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [6 0 R 6 0 R] >>"},
		rawObj{4, "<< /T (a) /FT /Sig /Kids 20 0 R >>"},
		rawObj{5, "<< /T (b) /FT /Sig /Kids 20 0 R >>"},
		rawObj{6, "<< /Type /Annot /Subtype /Widget /Rect [0 0 0 0] >>"},
		rawObj{20, "[6 0 R]"},
	))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != 2 {
		t.Fatalf("listed %d fields, want 2", len(list.Signatures))
	}
	want := []RepeatedRef{{"6 0 R", "/Annots of page 1", 2}}
	for _, f := range list.Signatures {
		if !reflect.DeepEqual(f.RepeatedRefs, want) {
			t.Errorf("%s: RepeatedRefs = %+v, want %+v", f.FieldName, f.RepeatedRefs, want)
		}
	}
}

func sigFieldNames(t *testing.T, ins *Inspector) []string {
	t.Helper()
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	names := []string{}
	for _, f := range list.Signatures {
		names = append(names, f.FieldName)
	}
	return names
}

func TestGetSignatures_SharedKidsArrayWalkedAgainUnderSigParent(t *testing.T) {
	// The first parent has no /FT, so the direct child inherits none; the
	// second parent's /FT /Sig makes the same child a signature field.
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /T (a) /Kids 20 0 R >>"},
		rawObj{5, "<< /T (b) /FT /Sig /Kids 20 0 R >>"},
		rawObj{20, "[<< /T (s) >>]"},
	))
	if names := sigFieldNames(t, ins); !reflect.DeepEqual(names, []string{"b.s"}) {
		t.Errorf("listed fields = %q, want [b.s]", names)
	}
}

func TestGetSignatures_SharedKidsArrayListedUnderFirstSigParent(t *testing.T) {
	// Both parents give the direct child /FT /Sig: it is listed once, under
	// the first parent, and a later non-Sig parent adds nothing.
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R 6 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /T (a) /FT /Sig /Kids 20 0 R >>"},
		rawObj{5, "<< /T (b) /FT /Sig /Kids 20 0 R >>"},
		rawObj{6, "<< /T (c) /Kids 20 0 R >>"},
		rawObj{20, "[<< /T (s) >>]"},
	))
	if names := sigFieldNames(t, ins); !reflect.DeepEqual(names, []string{"a.s"}) {
		t.Errorf("listed fields = %q, want [a.s]", names)
	}
}

func TestGetSignatures_SharedKidsArrayCutByDepthWalkedAgainShallower(t *testing.T) {
	// A chain of maxNodeIDDepth+1 fields reaches the shared array first, so
	// its child sits past the depth limit; a top-level parent sharing the
	// array reaches the same child within the limit.
	const chain = maxNodeIDDepth + 1
	const base = 100
	objs := []rawObj{
		{1, fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [%d 0 R 5 0 R] >> >>", base)},
		{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		{5, "<< /T (p) /FT /Sig /Kids 20 0 R >>"},
		{20, "[<< /T (s) >>]"},
	}
	for i := 0; i < chain; i++ {
		kids := fmt.Sprintf("[%d 0 R]", base+i+1)
		if i == chain-1 {
			kids = "20 0 R"
		}
		objs = append(objs, rawObj{base + i, fmt.Sprintf("<< /T (c%d) /FT /Sig /Kids %s >>", i, kids)})
	}
	ins, _ := openUnvalidated(t, rawPDF(objs...))
	if names := sigFieldNames(t, ins); !reflect.DeepEqual(names, []string{"p.s"}) {
		t.Errorf("listed fields = %q, want [p.s]", names)
	}
}

// chainFields returns n indirect fields from base, each the only kid of the
// one before, the last with lastKids as /Kids. Field i sits at depth i when
// /AcroForm /Fields lists the first.
func chainFields(base, n int, lastKids string) []rawObj {
	var objs []rawObj
	for i := 0; i < n; i++ {
		kids := fmt.Sprintf("[%d 0 R]", base+i+1)
		if i == n-1 {
			kids = lastKids
		}
		objs = append(objs, rawObj{base + i, fmt.Sprintf("<< /T (c%d) /Kids %s >>", i, kids)})
	}
	return objs
}

func TestGetSignatures_FieldCutDeepWalkedAgainShallower(t *testing.T) {
	// A chain reaches field x at depth maxNodeIDDepth, so its child s is cut;
	// /Fields then reaches x at depth 0, where s is within the limit.
	const base = 100
	objs := []rawObj{
		{1, fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [%d 0 R 5 0 R] >> >>", base)},
		{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		{5, "<< /T (x) /Kids [6 0 R] >>"},
		{6, "<< /T (s) /FT /Sig >>"},
	}
	objs = append(objs, chainFields(base, maxNodeIDDepth, "[5 0 R]")...)
	ins, _ := openUnvalidated(t, rawPDF(objs...))
	if names := sigFieldNames(t, ins); !reflect.DeepEqual(names, []string{"x.s"}) {
		t.Errorf("listed fields = %q, want [x.s]", names)
	}
}

func TestGetSignatures_SharedKidsArraySkippingCutFieldStaysCut(t *testing.T) {
	// Field x is first walked at depth maxNodeIDDepth through c63, so its
	// child s is cut. Field q at depth maxNodeIDDepth-1 expands array 20,
	// which reaches x at the same depth and skips it. Parent p at depth 0
	// shares array 20, which must still be expanded for p to reach x at
	// depth 1 and list s.
	const base = 100
	const last = maxNodeIDDepth - 2
	objs := []rawObj{
		{1, fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [%d 0 R 7 0 R] >> >>", base)},
		{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		{4, "<< /T (c63) /Kids [5 0 R] >>"},
		{5, "<< /T (x) /Kids [6 0 R] >>"},
		{6, "<< /T (s) /FT /Sig >>"},
		{7, "<< /T (p) /Kids 20 0 R >>"},
		{8, "<< /T (q) /Kids 20 0 R >>"},
		{20, "[5 0 R]"},
	}
	objs = append(objs, chainFields(base, last+1, "[4 0 R 8 0 R]")...)
	ins, _ := openUnvalidated(t, rawPDF(objs...))
	if names := sigFieldNames(t, ins); !reflect.DeepEqual(names, []string{"p.x.s"}) {
		t.Errorf("listed fields = %q, want [p.x.s]", names)
	}
}

func TestGetSignatures_FieldWalkedAgainListsNoFieldTwice(t *testing.T) {
	// Field x is first reached at depth maxNodeIDDepth-2: its direct child d
	// and indirect child e are listed, y.z.s is cut. Reached again at depth
	// 0, x is walked again and lists only s.
	const base = 100
	const xDepth = maxNodeIDDepth - 2
	objs := []rawObj{
		{1, fmt.Sprintf("<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [%d 0 R 5 0 R] >> >>", base)},
		{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		{5, "<< /T (x) /Kids [<< /T (d) /FT /Sig >> 6 0 R 7 0 R] >>"},
		{6, "<< /T (e) /FT /Sig >>"},
		{7, "<< /T (y) /Kids [8 0 R] >>"},
		{8, "<< /T (z) /Kids [9 0 R] >>"},
		{9, "<< /T (s) /FT /Sig >>"},
	}
	objs = append(objs, chainFields(base, xDepth, "[5 0 R]")...)
	ins, _ := openUnvalidated(t, rawPDF(objs...))
	names := sigFieldNames(t, ins)
	var prefix strings.Builder
	for i := 0; i < xDepth; i++ {
		fmt.Fprintf(&prefix, "c%d.", i)
	}
	want := []string{prefix.String() + "x.d", prefix.String() + "x.e", "x.y.z.s"}
	if !reflect.DeepEqual(names, want) {
		t.Errorf("listed fields = %q, want %q", names, want)
	}
}

func TestGetSignatures_SharedKidsArrayRepeatsReportedOnce(t *testing.T) {
	// Array 10 holds child field 7 twice. Its repeat is reported once
	// whichever parents reach it and however often it is expanded.
	cases := []struct {
		name    string
		fields  string
		wantIn  string
		parents []rawObj
	}{
		{
			name:    "one parent",
			fields:  "[4 0 R]",
			wantIn:  "/Kids of 4 0 R",
			parents: []rawObj{{4, "<< /T (a) /Kids 10 0 R >>"}},
		},
		{
			name:   "three parents, one with /FT /Sig",
			fields: "[4 0 R 5 0 R 6 0 R]",
			wantIn: "/Kids of 4 0 R (shared by 3 fields)",
			parents: []rawObj{
				{4, "<< /T (a) /Kids 10 0 R >>"},
				{5, "<< /T (b) /FT /Sig /Kids 10 0 R >>"},
				{6, "<< /T (c) /Kids 10 0 R >>"},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			objs := []rawObj{
				{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields " + tc.fields + " >> >>"},
				{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
				{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
				{7, "<< /T (s) /FT /Sig >>"},
				{10, "[7 0 R 7 0 R]"},
			}
			ins, _ := openUnvalidated(t, rawPDF(append(objs, tc.parents...)...))
			list, err := ins.GetSignatures("raw")
			if err != nil {
				t.Fatalf("GetSignatures: %v", err)
			}
			if len(list.Signatures) != 1 {
				t.Fatalf("%d signature fields, want 1", len(list.Signatures))
			}
			want := []RepeatedRef{{"7 0 R", tc.wantIn, 2}}
			if got := list.Signatures[0].RepeatedRefs; !reflect.DeepEqual(got, want) {
				t.Errorf("RepeatedRefs = %+v, want %+v", got, want)
			}
		})
	}
}

func TestGetSignatures_DirectKidsOfReexpandedParentReportedOnce(t *testing.T) {
	// Direct parent d sits in array 10, expanded under a and again under the
	// /FT /Sig parent b; d's direct /Kids repeat field 7 once.
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /T (a) /Kids 10 0 R >>"},
		rawObj{5, "<< /T (b) /FT /Sig /Kids 10 0 R >>"},
		rawObj{7, "<< /T (s) /FT /Sig >>"},
		rawObj{10, "[<< /T (d) /Kids [7 0 R 7 0 R] >>]"},
	))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != 1 {
		t.Fatalf("%d signature fields, want 1", len(list.Signatures))
	}
	want := []RepeatedRef{{"7 0 R", "/Kids of a direct field", 2}}
	if got := list.Signatures[0].RepeatedRefs; !reflect.DeepEqual(got, want) {
		t.Errorf("RepeatedRefs = %+v, want %+v", got, want)
	}
}

func TestGetSignatures_ManyFieldsSharingLargeWidgetKidsArray(t *testing.T) {
	// 2000 fields share one /Kids array of 2000 widgets, each widget listed
	// twice in the page /Annots and the first also twice in the /Kids. Each
	// field gets its own-/Kids row labelled with its ref, then the /Annots
	// rows up to the cap, with the rest counted as omitted.
	const nFields, nWidgets = 2000, 2000
	const fieldBase, widgetBase = 10, 10 + nFields
	var fields, kids, annots strings.Builder
	objs := []rawObj{
		{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields 4 0 R >> >>"},
		{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
	}
	for i := 0; i < nFields; i++ {
		fmt.Fprintf(&fields, "%d 0 R ", fieldBase+i)
		objs = append(objs, rawObj{fieldBase + i, fmt.Sprintf("<< /T (f%d) /FT /Sig /Kids 5 0 R >>", i)})
	}
	fmt.Fprintf(&kids, "%d 0 R ", widgetBase)
	for i := 0; i < nWidgets; i++ {
		fmt.Fprintf(&kids, "%d 0 R ", widgetBase+i)
		fmt.Fprintf(&annots, "%d 0 R %d 0 R ", widgetBase+i, widgetBase+i)
		objs = append(objs, rawObj{widgetBase + i, "<< /Type /Annot /Subtype /Widget /Rect [0 0 0 0] >>"})
	}
	objs = append(objs,
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [" + annots.String() + "] >>"},
		rawObj{4, "[" + fields.String() + "]"},
		rawObj{5, "[" + kids.String() + "]"},
	)
	ins, _ := openUnvalidated(t, rawPDF(objs...))
	start := time.Now()
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("GetSignatures took %v", d)
	}
	if len(list.Signatures) != nFields {
		t.Fatalf("listed %d fields, want %d", len(list.Signatures), nFields)
	}
	first := fmt.Sprintf("%d 0 R", widgetBase)
	for i, f := range list.Signatures {
		if len(f.RepeatedRefs) != maxRepeatedRefs || f.RepeatedRefsOmitted != nWidgets+1-maxRepeatedRefs {
			t.Fatalf("%s: %d rows, %d omitted; want %d and %d", f.FieldName, len(f.RepeatedRefs), f.RepeatedRefsOmitted, maxRepeatedRefs, nWidgets+1-maxRepeatedRefs)
		}
		wantKids := RepeatedRef{first, fmt.Sprintf("/Kids of %d 0 R", fieldBase+i), 2}
		wantAnnots := RepeatedRef{first, "/Annots of page 1", 2}
		if f.RepeatedRefs[0] != wantKids || f.RepeatedRefs[1] != wantAnnots {
			t.Fatalf("%s: first rows %+v, want %+v then %+v", f.FieldName, f.RepeatedRefs[:2], wantKids, wantAnnots)
		}
	}
}

func TestGetSignatures_RSASHA1SharedSignatureDecodedForEachField(t *testing.T) {
	// Fields sharing one rsa_sha1 signature dict reuse one DigestInfo decode
	// and each carries the same digest algorithm and notes.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cert := digestTestCert(t, key, &key.PublicKey)
	d := sha256.Sum256([]byte("signed range"))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, d[:])
	if err != nil {
		t.Fatal(err)
	}
	contents := append(mustMarshal(t, sig), 0, 7)
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 5 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /T (a) /FT /Sig /V 9 0 R >>"},
		rawObj{5, "<< /T (b) /FT /Sig /V 9 0 R >>"},
		rawObj{9, fmt.Sprintf("<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.x509.rsa_sha1 /Cert <%X> /Contents <%X> >>", cert.Raw, contents)},
	))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != 2 {
		t.Fatalf("listed %d fields, want 2", len(list.Signatures))
	}
	want := "2 bytes after the PKCS#1 signature at /Contents offset " + strconv.Itoa(len(contents)-2) + " contain non-zero data"
	for _, f := range list.Signatures {
		if f.DigestAlgorithm != "SHA-256" || !containsString(f.Notes, want) {
			t.Errorf("%s: digestAlgorithm %q, notes %q; want SHA-256 and %q", f.FieldName, f.DigestAlgorithm, f.Notes, want)
		}
	}
}

func TestGetSignatures_RSASHA1DecodeLimitPerDocument(t *testing.T) {
	// maxRSADecodes fields with distinct /Contents are decoded; the next
	// distinct one gets the limit note, and a field sharing the first
	// signature dict still reuses its decode.
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	cert := digestTestCert(t, key, &key.PublicKey)
	const fieldBase, sigBase = 10, 10000
	n := maxRSADecodes + 1
	var fields strings.Builder
	objs := []rawObj{{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"}, {3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"}}
	for i := 0; i < n; i++ {
		d := sha256.Sum256([]byte(strconv.Itoa(i)))
		sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, d[:])
		if err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&fields, "%d 0 R ", fieldBase+i)
		objs = append(objs,
			rawObj{fieldBase + i, fmt.Sprintf("<< /T (f%d) /FT /Sig /V %d 0 R >>", i, sigBase+i)},
			rawObj{sigBase + i, fmt.Sprintf("<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.x509.rsa_sha1 /Cert <%X> /Contents <%X> >>", cert.Raw, mustMarshal(t, sig))})
	}
	fmt.Fprintf(&fields, "%d 0 R ", fieldBase+n)
	objs = append(objs,
		rawObj{fieldBase + n, fmt.Sprintf("<< /T (again) /FT /Sig /V %d 0 R >>", sigBase)},
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [" + fields.String() + "] >> >>"})
	ins, _ := openUnvalidated(t, rawPDF(objs...))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != n+1 {
		t.Fatalf("listed %d fields, want %d", len(list.Signatures), n+1)
	}
	limit := fmt.Sprintf("digest algorithm not read: the limit of %d rsa_sha1 decodes per document was reached", maxRSADecodes)
	for i, f := range list.Signatures {
		if i == n-1 {
			if f.DigestAlgorithm != "" || !containsString(f.Notes, limit) {
				t.Errorf("%s: digestAlgorithm %q, notes %q; want none and %q", f.FieldName, f.DigestAlgorithm, f.Notes, limit)
			}
			continue
		}
		if f.DigestAlgorithm != "SHA-256" || containsString(f.Notes, limit) {
			t.Errorf("%s: digestAlgorithm %q, notes %q; want SHA-256 and no limit note", f.FieldName, f.DigestAlgorithm, f.Notes)
		}
	}
}

func TestGetSignatures_RSASHA1DecodeLimitSkipsCheapFailures(t *testing.T) {
	// maxRSADecodes fields whose /Contents is not an OCTET STRING fail before
	// any exponentiation, so they do not use up the limit: a valid signature
	// after them still has its digest algorithm read.
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	cert := digestTestCert(t, key, &key.PublicKey)
	d := sha256.Sum256([]byte("signed range"))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, d[:])
	if err != nil {
		t.Fatal(err)
	}
	const fieldBase, sigBase = 10, 10000
	n := maxRSADecodes
	var fields strings.Builder
	objs := []rawObj{{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"}, {3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"}}
	for i := 0; i <= n; i++ {
		contents := mustMarshal(t, sig)
		if i < n {
			contents = []byte(fmt.Sprintf("\x30junk%d", i))
		}
		fmt.Fprintf(&fields, "%d 0 R ", fieldBase+i)
		objs = append(objs,
			rawObj{fieldBase + i, fmt.Sprintf("<< /T (f%d) /FT /Sig /V %d 0 R >>", i, sigBase+i)},
			rawObj{sigBase + i, fmt.Sprintf("<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.x509.rsa_sha1 /Cert <%X> /Contents <%X> >>", cert.Raw, contents)})
	}
	objs = append(objs, rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [" + fields.String() + "] >> >>"})
	ins, _ := openUnvalidated(t, rawPDF(objs...))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != n+1 {
		t.Fatalf("listed %d fields, want %d", len(list.Signatures), n+1)
	}
	notOctets := digestNotRead + "/Contents is not a DER OCTET STRING"
	for _, f := range list.Signatures[:n] {
		if !containsString(f.Notes, notOctets) {
			t.Fatalf("%s: notes %q, want %q", f.FieldName, f.Notes, notOctets)
		}
	}
	if f := list.Signatures[n]; f.DigestAlgorithm != "SHA-256" {
		t.Errorf("%s: digestAlgorithm %q, notes %q; want SHA-256", f.FieldName, f.DigestAlgorithm, f.Notes)
	}
}

func TestGetSignatures_RSASHA1CertArrayElementsCapped(t *testing.T) {
	// 1000 copies of one certificate: only the first maxCertElements are read
	// and listed, with one note counting the array; /Cert[0] is the signer.
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	cert := digestTestCert(t, key, &key.PublicKey)
	d := sha256.Sum256([]byte("signed range"))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, d[:])
	if err != nil {
		t.Fatal(err)
	}
	const total = 1000
	elem := fmt.Sprintf("<%X> ", cert.Raw)
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /T (s) /FT /Sig /V 5 0 R >>"},
		rawObj{5, fmt.Sprintf("<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.x509.rsa_sha1 /Cert [%s] /Contents <%X> >>", strings.Repeat(elem, total), mustMarshal(t, sig))},
	))
	list, sb, err := ins.GetSignatureBytes("raw")
	if err != nil {
		t.Fatalf("GetSignatureBytes: %v", err)
	}
	if len(list.Signatures) != 1 {
		t.Fatalf("listed %d fields, want 1", len(list.Signatures))
	}
	f := list.Signatures[0]
	if len(f.Certificates) != maxCertElements || len(sb[0].Certificates) != maxCertElements {
		t.Errorf("%d certificates, %d exported; want %d", len(f.Certificates), len(sb[0].Certificates), maxCertElements)
	}
	note := fmt.Sprintf("/Cert has %d elements; only the first %d were read", total, maxCertElements)
	if !containsString(f.Notes, note) {
		t.Errorf("notes %q, want %q", f.Notes, note)
	}
	if !f.SignerIdentified || f.DigestAlgorithm != "SHA-256" {
		t.Errorf("signerIdentified %v, digestAlgorithm %q; want true, SHA-256", f.SignerIdentified, f.DigestAlgorithm)
	}
}

// A child field repeated in the /Kids of a direct parent field is labelled
// as such; direct dicts in a page /Annots array are not counted.
func TestGetSignatures_RepeatedRefsDirectParentAndDirectAnnots(t *testing.T) {
	widget := "<< /Type /Annot /Subtype /Widget /Rect [0 0 0 0] >>"
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [<< /T (p) /FT /Sig /Kids [6 0 R 6 0 R] >>] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Annots [6 0 R " + widget + " " + widget + "] >>"},
		rawObj{6, "<< /T (c) /Type /Annot /Subtype /Widget /Rect [0 0 0 0] >>"},
	))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != 1 {
		t.Fatalf("%d signature fields, want 1", len(list.Signatures))
	}
	f := list.Signatures[0]
	if f.FieldName != "p.c" || f.FieldRef != "6 0 R" {
		t.Errorf("FieldName, FieldRef = %q, %q; want p.c, 6 0 R", f.FieldName, f.FieldRef)
	}
	want := []RepeatedRef{{"6 0 R", "/Kids of a direct field", 2}}
	if !reflect.DeepEqual(f.RepeatedRefs, want) {
		t.Errorf("RepeatedRefs = %+v, want %+v", f.RepeatedRefs, want)
	}
}

func TestGetSignatures_RSASHA1ContentsMissing(t *testing.T) {
	// The chain still reads; only the digest algorithm is missing, with a note.
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	cert := digestTestCert(t, key, &key.PublicKey)
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] >> >>"},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /T (a) /FT /Sig /V 9 0 R >>"},
		rawObj{9, fmt.Sprintf("<< /Type /Sig /Filter /Adobe.PPKLite /SubFilter /adbe.x509.rsa_sha1 /Cert <%X> >>", cert.Raw)},
	))
	list, err := ins.GetSignatures("raw")
	if err != nil {
		t.Fatalf("GetSignatures: %v", err)
	}
	if len(list.Signatures) != 1 {
		t.Fatalf("listed %d fields, want 1", len(list.Signatures))
	}
	f := list.Signatures[0]
	if f.DecomposeError != "" || len(f.Certificates) != 1 || f.Signer == nil || !f.SignerIdentified {
		t.Errorf("DecomposeError %q, %d certificates, signer %+v, identified %v; want no error, 1 certificate, signer identified",
			f.DecomposeError, len(f.Certificates), f.Signer, f.SignerIdentified)
	}
	if f.DigestAlgorithm != "" || f.ContentsLength != nil {
		t.Errorf("DigestAlgorithm %q, ContentsLength %v; want both empty", f.DigestAlgorithm, f.ContentsLength)
	}
	if want := digestNotRead + "/Contents unreadable: entry missing"; !containsString(f.Notes, want) {
		t.Errorf("Notes = %q, want %q", f.Notes, want)
	}
}
