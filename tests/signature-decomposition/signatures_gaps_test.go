package signature_decomposition_test

// Field refs and repeated refs, /Contents and declared CMS lengths, the
// rsa_sha1 /Cert chain and PKCS#1 DigestInfo digest algorithm, and the
// TSTInfo facts of a document timestamp, through `dump signatures`.

import (
	"crypto"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// --- /Cert chain of adbe.x509.rsa_sha1 ---------------------------------------

func TestSignatures_RSASHA1CertArrayFixture(t *testing.T) {
	path := committedFixture(t, "signed-rsa-sha1-cert-array.pdf")
	e := oneEntry(t, dumpJSON(t, path))
	subs := certSubjects(e)
	if len(subs) != 2 {
		t.Fatalf("certificates = %v, want the leaf and the CA from the /Cert array", subs)
	}
	if de := getStr(e, "decomposeError"); de != "" {
		t.Errorf("decomposeError = %q, want none", de)
	}
	signer := getMap(e, "signer")
	if signer == nil || getStr(signer, "subject") != subs[0] {
		t.Errorf("signer = %v, want /Cert[0] (%q)", signer, subs[0])
	}
	if !getBool(e, "signerIdentified") {
		t.Errorf("signerIdentified = false, want true")
	}
	if got := getStr(e, "digestAlgorithm"); got != "SHA-256" {
		t.Errorf("digestAlgorithm = %q, want SHA-256 from the PKCS#1 DigestInfo", got)
	}
	want := len(firstContents(t, path))
	if n, ok := getNum(e, "contentsLength"); !ok || n != want {
		t.Errorf("contentsLength = %v, want %d", e["contentsLength"], want)
	}
	if _, ok := e["cmsDeclaredLength"]; ok {
		t.Errorf("cmsDeclaredLength = %v, want it absent on a non-CMS SubFilter", e["cmsDeclaredLength"])
	}
}

func TestSignatures_RSASHA1CertArrayShapes(t *testing.T) {
	p := gapFixturePKI(t)
	sign := pkcs1OctetString(t, p.leafKey, crypto.SHA256)
	cases := map[string]string{
		"literal strings escaped as UniPDF writes them": "[" + pdfLiteral(p.leafDER) + " " + pdfLiteral(p.caDER) + "]",
		"hex strings":      "[" + pdfHex(p.leafDER) + " " + pdfHex(p.caDER) + "]",
		"literal then hex": "[" + pdfLiteral(p.leafDER) + " " + pdfHex(p.caDER) + "]",
		"hex then literal": "[" + pdfHex(p.leafDER) + " " + pdfLiteral(p.caDER) + "]",
	}
	for name, cert := range cases {
		t.Run(name, func(t *testing.T) {
			e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "rsa-sha1.pdf", rsaSHA1PDF(t, cert, sign))))
			subs := certSubjects(e)
			if len(subs) != 2 || !strings.Contains(subs[0], gapSignerCN) || !strings.Contains(subs[1], gapCACN) {
				t.Errorf("certificates = %v, want the leaf then the CA", subs)
			}
			if signer := getMap(e, "signer"); signer == nil || !strings.Contains(getStr(signer, "subject"), gapSignerCN) {
				t.Errorf("signer = %v, want /Cert[0]", signer)
			}
			if got := getStr(e, "digestAlgorithm"); got != "SHA-256" {
				t.Errorf("digestAlgorithm = %q, want SHA-256", got)
			}
			if de := getStr(e, "decomposeError"); de != "" {
				t.Errorf("decomposeError = %q, want none", de)
			}
			if n := notesWithPrefix(e, "digest algorithm not read: "); len(n) > 0 {
				t.Errorf("unexpected notes %v", n)
			}
		})
	}
}

func TestSignatures_RSASHA1SecondCertUnreadable(t *testing.T) {
	p := gapFixturePKI(t)
	cert := "[" + pdfLiteral(p.leafDER) + " <300302010A>]"
	e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "rsa-sha1.pdf", rsaSHA1PDF(t, cert, pkcs1OctetString(t, p.leafKey, crypto.SHA256)))))
	if subs := certSubjects(e); len(subs) != 1 || !strings.Contains(subs[0], gapSignerCN) {
		t.Errorf("certificates = %v, want the leaf only", subs)
	}
	if signer := getMap(e, "signer"); signer == nil || !strings.Contains(getStr(signer, "subject"), gapSignerCN) {
		t.Errorf("signer = %v, want /Cert[0] kept", signer)
	}
	if !getBool(e, "signerIdentified") {
		t.Errorf("signerIdentified = false, want true")
	}
	if n := notesWithPrefix(e, "/Cert[1] not read: "); len(n) != 1 {
		t.Errorf("notes = %q, want one /Cert[1] not read: note", notes(e))
	}
	if got := getStr(e, "digestAlgorithm"); got != "SHA-256" {
		t.Errorf("digestAlgorithm = %q, want SHA-256", got)
	}
}

func TestSignatures_RSASHA1FirstCertUnreadable(t *testing.T) {
	p := gapFixturePKI(t)
	cert := "[<300302010A> " + pdfLiteral(p.caDER) + "]"
	e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "rsa-sha1.pdf", rsaSHA1PDF(t, cert, pkcs1OctetString(t, p.leafKey, crypto.SHA256)))))
	if subs := certSubjects(e); len(subs) != 1 || !strings.Contains(subs[0], gapCACN) {
		t.Errorf("certificates = %v, want the readable CA listed", subs)
	}
	if v, ok := e["signer"]; !ok || v != nil {
		t.Errorf("signer = %v, want null when /Cert[0] did not read", v)
	}
	if getBool(e, "signerIdentified") {
		t.Errorf("signerIdentified = true, want false")
	}
	if n := notesWithPrefix(e, "/Cert[0] not read: "); len(n) != 1 {
		t.Errorf("notes = %q, want one /Cert[0] not read: note", notes(e))
	}
	for _, want := range []string{"signer certificate /Cert[0] not read", "digest algorithm not read: /Cert[0] not read"} {
		if !hasNote(e, want) {
			t.Errorf("notes = %q, want %q", notes(e), want)
		}
	}
	if got := getStr(e, "digestAlgorithm"); got != "" {
		t.Errorf("digestAlgorithm = %q, want empty: the CA key must not decode /Contents", got)
	}
	if de := getStr(e, "decomposeError"); de != "" {
		t.Errorf("decomposeError = %q, want none (a certificate was read)", de)
	}
	plain := dumpPlain(t, writeTempPDF(t, "rsa-sha1.pdf", rsaSHA1PDF(t, cert, pkcs1OctetString(t, p.leafKey, crypto.SHA256))))
	if rows := plainRows(plain, "Signer"); len(rows) != 1 || rows[0] != "(not identified)" {
		t.Errorf("Signer rows = %q, want (not identified)", rows)
	}
}

func TestSignatures_RSASHA1UnreadableCertNotesCapped(t *testing.T) {
	p := gapFixturePKI(t)
	cert := "[" + pdfLiteral(p.leafDER) + strings.Repeat(" <300302010A>", 20) + "]"
	e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "rsa-sha1.pdf", rsaSHA1PDF(t, cert, pkcs1OctetString(t, p.leafKey, crypto.SHA256)))))
	var elem int
	for _, n := range notes(e) {
		if strings.HasPrefix(n, "/Cert[") && strings.Contains(n, "] not read: ") {
			elem++
		}
	}
	if elem != 16 {
		t.Errorf("%d per-element notes, want 16:\n%q", elem, notes(e))
	}
	if !hasNote(e, "4 more /Cert elements not read") {
		t.Errorf("notes = %q, want \"4 more /Cert elements not read\"", notes(e))
	}
	if signer := getMap(e, "signer"); signer == nil {
		t.Errorf("signer = nil, want /Cert[0]")
	}
}

func TestSignatures_RSASHA1NothingReadable(t *testing.T) {
	p := gapFixturePKI(t)
	e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "rsa-sha1.pdf",
		rsaSHA1PDF(t, "[<300302010A> <00>]", pkcs1OctetString(t, p.leafKey, crypto.SHA256)))))
	if got := getStr(e, "decomposeError"); got != "no certificate readable from the /Cert entry" {
		t.Errorf("decomposeError = %q, want the unchanged no-certificate text", got)
	}
	if _, ok := getNum(e, "contentsLength"); !ok {
		t.Errorf("contentsLength missing, want the /Contents size even when no certificate reads")
	}
}

// --- PKCS#1 DigestInfo of adbe.x509.rsa_sha1 ---------------------------------

func TestSignatures_RSASHA1DigestAlgorithms(t *testing.T) {
	p := gapFixturePKI(t)
	cert := "[" + pdfLiteral(p.leafDER) + " " + pdfLiteral(p.caDER) + "]"
	cases := []struct {
		name string
		hash crypto.Hash
		want string
	}{
		{"SHA-1", crypto.SHA1, "SHA-1"},
		{"SHA-256", crypto.SHA256, "SHA-256"},
		{"SHA-512", crypto.SHA512, "SHA-512"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "rsa-sha1.pdf", rsaSHA1PDF(t, cert, pkcs1OctetString(t, p.leafKey, tc.hash)))))
			if got := getStr(e, "digestAlgorithm"); got != tc.want {
				t.Errorf("digestAlgorithm = %q, want %q", got, tc.want)
			}
			if got := getStr(e, "signatureAlgorithm"); got != "" {
				t.Errorf("signatureAlgorithm = %q, want empty for rsa_sha1", got)
			}
		})
	}

	t.Run("unlisted OID shows as dotted", func(t *testing.T) {
		di := tlv(0x30, algIDDER(t, oidRIPEMD160), tlv(0x04, make([]byte, 20)))
		contents := func([]byte) []byte {
			return mustDER(t, rawRSASign(p.leafKey, pkcs1Block(t, p.leafKey.Size(), 0x01, di)))
		}
		e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "rsa-sha1.pdf", rsaSHA1PDF(t, cert, contents))))
		if got := getStr(e, "digestAlgorithm"); got != "1.3.36.3.2.1" {
			t.Errorf("digestAlgorithm = %q, want the dotted OID 1.3.36.3.2.1", got)
		}
	})

	t.Run("NULL-less AlgorithmIdentifier", func(t *testing.T) {
		d := sha256.Sum256([]byte("x"))
		di := tlv(0x30, tlv(0x30, mustDER(t, oidSHA256)), tlv(0x04, d[:]))
		contents := func([]byte) []byte {
			return mustDER(t, rawRSASign(p.leafKey, pkcs1Block(t, p.leafKey.Size(), 0x01, di)))
		}
		e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "rsa-sha1.pdf", rsaSHA1PDF(t, cert, contents))))
		if got := getStr(e, "digestAlgorithm"); got != "SHA-256" {
			t.Errorf("digestAlgorithm = %q, want SHA-256", got)
		}
	})
}

func TestSignatures_RSASHA1DigestNotRead(t *testing.T) {
	p := gapFixturePKI(t)
	k := p.leafKey.Size()
	d := sha256.Sum256([]byte("x"))
	di := tlv(0x30, algIDDER(t, oidSHA256), tlv(0x04, d[:]))
	chain := func(leaf []byte) string { return "[" + pdfLiteral(leaf) + " " + pdfLiteral(p.caDER) + "]" }
	ff := make([]byte, k)
	for i := range ff {
		ff[i] = 0xFF
	}
	cases := []struct {
		name     string
		cert     string
		contents func([]byte) []byte
		contains string
	}{
		{"key is not RSA", chain(p.ecDER), func([]byte) []byte { return mustDER(t, make([]byte, 256)) },
			"digest algorithm not read: /Cert[0] key is not RSA"},
		{"/Contents is not an OCTET STRING", chain(p.leafDER), func([]byte) []byte { return []byte{0x30, 0x03, 0x02, 0x01, 0x00} },
			"digest algorithm not read: /Contents is not a DER OCTET STRING"},
		{"block type 2", chain(p.leafDER), func([]byte) []byte { return mustDER(t, rawRSASign(p.leafKey, pkcs1Block(t, k, 0x02, di))) },
			"digest algorithm not read: "},
		{"signature one byte short", chain(p.leafDER), func([]byte) []byte {
			full := rawRSASign(p.leafKey, pkcs1Block(t, k, 0x01, di))
			return mustDER(t, full[1:])
		}, "digest algorithm not read: "},
		{"signature value not below the modulus", chain(p.leafDER), func([]byte) []byte { return mustDER(t, ff) },
			"digest algorithm not read: "},
		{"modulus over 16384 bits", chain(p.bigDER), func([]byte) []byte { return mustDER(t, make([]byte, 2050)) },
			"digest algorithm not read: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "rsa-sha1.pdf", rsaSHA1PDF(t, tc.cert, tc.contents))))
			if got := getStr(e, "digestAlgorithm"); got != "" {
				t.Errorf("digestAlgorithm = %q, want empty", got)
			}
			if de := getStr(e, "decomposeError"); de != "" {
				t.Errorf("decomposeError = %q, want none (the chain was read)", de)
			}
			found := notesWithPrefix(e, "digest algorithm not read: ")
			if len(found) != 1 || !strings.HasPrefix(found[0], tc.contains) {
				t.Errorf("notes = %q, want one note starting %q", notes(e), tc.contains)
			}
			if tc.name == "modulus over 16384 bits" && len(found) == 1 && !strings.Contains(found[0], "modulus") {
				t.Errorf("note %q does not name the modulus", found[0])
			}
		})
	}
}

func TestSignatures_RSASHA1NonZeroBytesAfterSignature(t *testing.T) {
	p := gapFixturePKI(t)
	sign := pkcs1OctetString(t, p.leafKey, crypto.SHA256)
	var sigLen int
	contents := func(signed []byte) []byte {
		b := sign(signed)
		sigLen = len(b)
		return append(b, 0x01, 0x02)
	}
	cert := "[" + pdfLiteral(p.leafDER) + " " + pdfLiteral(p.caDER) + "]"
	e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "rsa-sha1.pdf", rsaSHA1PDF(t, cert, contents))))
	want := fmt.Sprintf("2 bytes after the PKCS#1 signature at /Contents offset %d contain non-zero data", sigLen)
	if !hasNote(e, want) {
		t.Errorf("notes = %q, want %q", notes(e), want)
	}
	if got := getStr(e, "digestAlgorithm"); got != "SHA-256" {
		t.Errorf("digestAlgorithm = %q, want SHA-256", got)
	}
	if _, ok := e["cmsTrailingBytes"]; ok && e["cmsTrailingBytes"] != nil {
		t.Errorf("cmsTrailingBytes = %v, want it unset for a non-CMS SubFilter", e["cmsTrailingBytes"])
	}
}

// --- /Contents length and declared CMS length --------------------------------

func TestSignatures_ContentsAndDeclaredLengthInTest(t *testing.T) {
	p := fixturePKI(t)
	var tokenLen int
	objs := oneFieldObjs(gapSigDict("Sig", "adbe.pkcs7.detached", 8192, "/M (D:20260101120000+00'00')"))
	pdf := gapPDF(t, objs, func(signed []byte) []byte {
		d := sha256.Sum256(signed)
		b := p.cmsDER(t, d[:])
		tokenLen = len(b)
		return b
	}, false)
	e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "signed.pdf", pdf)))
	if n, ok := getNum(e, "contentsLength"); !ok || n != 4096 {
		t.Errorf("contentsLength = %v, want 4096", e["contentsLength"])
	}
	if n, ok := getNum(e, "cmsDeclaredLength"); !ok || n != tokenLen {
		t.Errorf("cmsDeclaredLength = %v, want %d", e["cmsDeclaredLength"], tokenLen)
	}
	if n := notesWithPrefix(e, "CMS declares "); len(n) > 0 {
		t.Errorf("unexpected cut-short note %q", n)
	}
}

func TestSignatures_TruncatedCMSInTest(t *testing.T) {
	p := fixturePKI(t)
	var tokenLen int
	objs := oneFieldObjs(gapSigDict("Sig", "adbe.pkcs7.detached", 1024, "/M (D:20260101120000+00'00')"))
	pdf := gapPDF(t, objs, func(signed []byte) []byte {
		d := sha256.Sum256(signed)
		b := p.cmsDER(t, d[:])
		tokenLen = len(b)
		return b
	}, true)
	if tokenLen <= 512 {
		t.Fatalf("token of %d bytes is not longer than the 512-byte hole", tokenLen)
	}
	e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "truncated.pdf", pdf)))
	if n, ok := getNum(e, "contentsLength"); !ok || n != 512 {
		t.Errorf("contentsLength = %v, want 512", e["contentsLength"])
	}
	if n, ok := getNum(e, "cmsDeclaredLength"); !ok || n != tokenLen {
		t.Errorf("cmsDeclaredLength = %v, want %d", e["cmsDeclaredLength"], tokenLen)
	}
	want := fmt.Sprintf("CMS declares %d bytes but /Contents holds 512; the CMS is cut short", tokenLen)
	if !hasNote(e, want) {
		t.Errorf("notes = %q, want %q", notes(e), want)
	}
	if getStr(e, "decomposeError") == "" {
		t.Errorf("decomposeError empty, want the CMS parse failure kept")
	}
}

func TestSignatures_TruncatedTimestampFixture(t *testing.T) {
	path := committedFixture(t, "signed-doc-timestamp-truncated.pdf")
	b := firstContents(t, path)
	if len(b) < 4 || b[0] != 0x30 || b[1] != 0x82 {
		t.Fatalf("fixture /Contents starts % X, want a 30 82 long-form header", b[:min(4, len(b))])
	}
	declared := 4 + (int(b[2])<<8 | int(b[3]))
	if declared <= 1024 {
		t.Fatalf("fixture declares %d bytes, want more than the 1024-byte /Contents", declared)
	}
	e := oneEntry(t, dumpJSON(t, path))
	if n, ok := getNum(e, "contentsLength"); !ok || n != 1024 {
		t.Errorf("contentsLength = %v, want 1024", e["contentsLength"])
	}
	if n, ok := getNum(e, "cmsDeclaredLength"); !ok || n != declared {
		t.Errorf("cmsDeclaredLength = %v, want %d", e["cmsDeclaredLength"], declared)
	}
	want := fmt.Sprintf("CMS declares %d bytes but /Contents holds 1024; the CMS is cut short", declared)
	if !hasNote(e, want) {
		t.Errorf("notes = %q, want %q", notes(e), want)
	}

	plain := dumpPlain(t, path)
	if rows := plainRows(plain, "/Contents length"); len(rows) != 1 || rows[0] != "1024 bytes" {
		t.Errorf("/Contents length rows = %q, want [1024 bytes]", rows)
	}
	if rows := plainRows(plain, "CMS declared length"); len(rows) != 1 || rows[0] != fmt.Sprintf("%d bytes", declared) {
		t.Errorf("CMS declared length rows = %q, want [%d bytes]", rows, declared)
	}
	found := false
	for _, n := range plainRows(plain, "Note") {
		if n == want {
			found = true
		}
	}
	if !found {
		t.Errorf("plain output has no Note row %q:\n%s", want, plain)
	}
}

func TestSignatures_LengthsOnCommittedFixtures(t *testing.T) {
	cases := []struct {
		name         string
		wantDeclared bool
	}{
		{"signed.pdf", true},
		{"signed-doc-timestamp.pdf", true},
		{"signed-ber.pdf", false},
		{"signed-badcontents.pdf", false},
		{"signed-rsa-sha1-cert-array.pdf", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := committedFixture(t, tc.name)
			e := oneEntry(t, dumpJSON(t, path))
			contents := len(firstContents(t, path))
			n, ok := getNum(e, "contentsLength")
			if !ok || n != contents {
				t.Errorf("contentsLength = %v, want %d", e["contentsLength"], contents)
			}
			d, has := getNum(e, "cmsDeclaredLength")
			if has != tc.wantDeclared {
				t.Fatalf("cmsDeclaredLength present = %v (%v), want %v", has, e["cmsDeclaredLength"], tc.wantDeclared)
			}
			if has && d > contents {
				t.Errorf("cmsDeclaredLength %d > contentsLength %d on an intact signature", d, contents)
			}
			if n := notesWithPrefix(e, "CMS declares "); len(n) > 0 {
				t.Errorf("unexpected cut-short note %q", n)
			}
		})
	}
}

// --- field refs and repeated refs --------------------------------------------

func TestSignatures_RepeatedRefsFixture(t *testing.T) {
	path := committedFixture(t, "signed-repeated-refs.pdf")
	e := oneEntry(t, dumpJSON(t, path))
	ref := getStr(e, "fieldRef")
	if !strings.HasSuffix(ref, " 0 R") {
		t.Fatalf("fieldRef = %q, want an \"N 0 R\" ref", ref)
	}
	want := []repeatedRef{{ref, "/AcroForm /Fields", 2}, {ref, "/Annots of page 1", 2}}
	if got := repeatedRefs(e); !reflect.DeepEqual(got, want) {
		t.Errorf("repeatedRefs = %+v, want %+v", got, want)
	}

	plain := dumpPlain(t, path)
	wantRows := []string{ref + " appears 2 times in /AcroForm /Fields", ref + " appears 2 times in /Annots of page 1"}
	if rows := plainRows(plain, "Repeated ref"); !reflect.DeepEqual(rows, wantRows) {
		t.Errorf("Repeated ref rows = %q, want %q", rows, wantRows)
	}
	if rows := plainRows(plain, "Field ref"); len(rows) != 1 || rows[0] != ref {
		t.Errorf("Field ref rows = %q, want [%s]", rows, ref)
	}
}

func TestSignatures_RepeatedRefsInTest(t *testing.T) {
	sig := gapSigDict("Sig", "adbe.pkcs7.detached", 8192, "/M (D:20260101120000+00'00')")
	page := func(n, annots string) string {
		return n + " 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792]" + annots + " >>\nendobj\n"
	}
	cases := []struct {
		name     string
		objs     []string
		field    string
		fieldRef string
		want     []repeatedRef
	}{
		{
			name: "merged field in Fields and Annots",
			objs: []string{
				"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 4 0 R] /SigFlags 3 >> >>\nendobj\n",
				"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
				page("3", " /Annots [4 0 R 4 0 R]"),
				"4 0 obj\n<< /Type /Annot /Subtype /Widget /FT /Sig /T (Approval) /Rect [0 0 0 0] /P 3 0 R /F 132 /V 5 0 R >>\nendobj\n",
				"5 0 obj\n" + sig + "\nendobj\n",
			},
			field: "Approval", fieldRef: "4 0 R",
			want: []repeatedRef{{"4 0 R", "/AcroForm /Fields", 2}, {"4 0 R", "/Annots of page 1", 2}},
		},
		{
			name: "child field repeated in the parent's Kids",
			objs: []string{
				"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /SigFlags 3 >> >>\nendobj\n",
				"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
				page("3", " /Annots [6 0 R]"),
				"4 0 obj\n<< /FT /Sig /T (Parent) /Kids [6 0 R 6 0 R] >>\nendobj\n",
				"5 0 obj\n" + sig + "\nendobj\n",
				"6 0 obj\n<< /Type /Annot /Subtype /Widget /Parent 4 0 R /T (Child1) /Rect [0 0 0 0] /P 3 0 R /F 132 /V 5 0 R >>\nendobj\n",
			},
			field: "Parent.Child1", fieldRef: "6 0 R",
			want: []repeatedRef{{"6 0 R", "/Kids of 4 0 R", 2}},
		},
		{
			name: "widget repeated in the field's own Kids",
			objs: []string{
				"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /SigFlags 3 >> >>\nendobj\n",
				"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
				page("3", " /Annots [6 0 R]"),
				"4 0 obj\n<< /FT /Sig /T (Sig1) /V 5 0 R /Kids [6 0 R 6 0 R] >>\nendobj\n",
				"5 0 obj\n" + sig + "\nendobj\n",
				"6 0 obj\n<< /Type /Annot /Subtype /Widget /Parent 4 0 R /Rect [0 0 0 0] /P 3 0 R /F 132 >>\nendobj\n",
			},
			field: "Sig1", fieldRef: "4 0 R",
			want: []repeatedRef{{"6 0 R", "/Kids of 4 0 R", 2}},
		},
		{
			name: "widget repeated in page Annots",
			objs: []string{
				"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /SigFlags 3 >> >>\nendobj\n",
				"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
				page("3", " /Annots [6 0 R 6 0 R]"),
				"4 0 obj\n<< /FT /Sig /T (Sig1) /V 5 0 R /Kids [6 0 R] >>\nendobj\n",
				"5 0 obj\n" + sig + "\nendobj\n",
				"6 0 obj\n<< /Type /Annot /Subtype /Widget /Parent 4 0 R /Rect [0 0 0 0] /P 3 0 R /F 132 >>\nendobj\n",
			},
			field: "Sig1", fieldRef: "4 0 R",
			want: []repeatedRef{{"6 0 R", "/Annots of page 1", 2}},
		},
		{
			name: "repeat in the Annots of page 2",
			objs: []string{
				"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R] /SigFlags 3 >> >>\nendobj\n",
				"2 0 obj\n<< /Type /Pages /Kids [3 0 R 6 0 R] /Count 2 >>\nendobj\n",
				page("3", ""),
				"4 0 obj\n<< /Type /Annot /Subtype /Widget /FT /Sig /T (Sig1) /Rect [0 0 0 0] /P 6 0 R /F 132 /V 5 0 R >>\nendobj\n",
				"5 0 obj\n" + sig + "\nendobj\n",
				page("6", " /Annots [4 0 R 4 0 R 4 0 R]"),
			},
			field: "Sig1", fieldRef: "4 0 R",
			want: []repeatedRef{{"4 0 R", "/Annots of page 2", 3}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := writeTempPDF(t, "refs.pdf", cmsPDF(t, tc.objs, false))
			arr := dumpJSON(t, path)
			if len(arr) != 1 {
				t.Fatalf("%d entries, want the field listed once", len(arr))
			}
			e := entryByName(t, arr, tc.field)
			if got := getStr(e, "fieldRef"); got != tc.fieldRef {
				t.Errorf("fieldRef = %q, want %q", got, tc.fieldRef)
			}
			if got := repeatedRefs(e); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("repeatedRefs = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestSignatures_UnsignedFieldRefRowsBeforeStatus(t *testing.T) {
	pdf := assemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [4 0 R 4 0 R] /SigFlags 3 >> >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Annots [4 0 R] >>\nendobj\n",
		"4 0 obj\n<< /Type /Annot /Subtype /Widget /FT /Sig /T (EmptySig) /Rect [0 0 0 0] /P 3 0 R /F 132 >>\nendobj\n",
	})
	path := writeTempPDF(t, "unsigned.pdf", pdf)
	e := oneEntry(t, dumpJSON(t, path))
	if got := getStr(e, "fieldRef"); got != "4 0 R" {
		t.Errorf("fieldRef = %q, want 4 0 R on an unsigned field", got)
	}
	if got, want := repeatedRefs(e), []repeatedRef{{"4 0 R", "/AcroForm /Fields", 2}}; !reflect.DeepEqual(got, want) {
		t.Errorf("repeatedRefs = %+v, want %+v", got, want)
	}

	plain := dumpPlain(t, path)
	if rows := plainRows(plain, "Field ref"); len(rows) != 1 || rows[0] != "4 0 R" {
		t.Errorf("Field ref rows = %q, want [4 0 R]", rows)
	}
	if rows := plainRows(plain, "Repeated ref"); len(rows) != 1 || rows[0] != "4 0 R appears 2 times in /AcroForm /Fields" {
		t.Errorf("Repeated ref rows = %q", rows)
	}
	status := rowIndex(plain, "Status")
	if fr, rr := rowIndex(plain, "Field ref"), rowIndex(plain, "Repeated ref"); fr < 0 || rr < 0 || fr > status || rr > status {
		t.Errorf("Field ref (line %d) and Repeated ref (line %d) must come before Status (line %d):\n%s", fr, rr, status, plain)
	}
}

func TestSignatures_DirectFieldHasEmptyFieldRef(t *testing.T) {
	pdf := assemblePDF([]string{
		"1 0 obj\n<< /Type /Catalog /Pages 2 0 R /AcroForm << /Fields [<< /FT /Sig /T (DirectSig) >>] /SigFlags 3 >> >>\nendobj\n",
		"2 0 obj\n<< /Type /Pages /Kids [3 0 R] /Count 1 >>\nendobj\n",
		"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] >>\nendobj\n",
	})
	path := writeTempPDF(t, "direct.pdf", pdf)
	e := oneEntry(t, dumpJSON(t, path))
	v, ok := e["fieldRef"]
	if !ok {
		t.Fatalf("fieldRef key missing, want it present and empty on a direct field: %v", e)
	}
	if v != "" {
		t.Errorf("fieldRef = %v, want \"\"", v)
	}
	if rows := plainRows(dumpPlain(t, path), "Field ref"); len(rows) != 1 || rows[0] != "(direct)" {
		t.Errorf("Field ref rows = %q, want [(direct)]", rows)
	}
}

func TestSignatures_IncrementalLTVFieldRefs(t *testing.T) {
	path := committedFixture(t, "signed-incremental-ltv.pdf")
	arr := dumpJSON(t, path)
	var got []string
	for _, e := range arr {
		got = append(got, getStr(e, "fieldRef"))
		if _, ok := e["repeatedRefs"]; ok {
			t.Errorf("%s: repeatedRefs = %v, want the key absent", getStr(e, "fieldName"), e["repeatedRefs"])
		}
	}
	want := []string{"7 0 R", "15 0 R", "22 0 R", "29 0 R", "36 0 R"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("fieldRef values = %q, want %q", got, want)
	}
}

// --- TSTInfo of a document timestamp -----------------------------------------

func TestSignatures_DocTimestampFixture(t *testing.T) {
	path := committedFixture(t, "signed-doc-timestamp.pdf")
	e := oneEntry(t, dumpJSON(t, path))
	if got := getStr(e, "type"); got != "document-timestamp" {
		t.Errorf("type = %q, want document-timestamp", got)
	}
	if got := getStr(e, "digestAlgorithm"); got != "SHA-512" {
		t.Errorf("digestAlgorithm = %q, want the SignerInfo digest SHA-512", got)
	}
	want := map[string]any{
		"messageImprintAlgorithm": "SHA-256",
		"genTimeRaw":              tsGenTime,
		"genTime":                 tsGenTimeJS,
		"tsa":                     tsaDN,
	}
	if got := getMap(e, "timestamp"); !reflect.DeepEqual(got, want) {
		t.Errorf("timestamp = %v, want %v", got, want)
	}
}

func TestSignatures_DocTimestampInTest(t *testing.T) {
	e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "ts.pdf", docTimestampPDF(t, tstOpt{bigSerial: true}))))
	if got := getStr(e, "digestAlgorithm"); got != "SHA-512" {
		t.Errorf("digestAlgorithm = %q, want SHA-512", got)
	}
	want := map[string]any{
		"messageImprintAlgorithm": "SHA-256",
		"genTimeRaw":              tsGenTime,
		"genTime":                 tsGenTimeJS,
		"tsa":                     tsaDN,
	}
	if got := getMap(e, "timestamp"); !reflect.DeepEqual(got, want) {
		t.Errorf("timestamp = %v, want %v (20-byte serialNumber and nonce must not stop the parse)", got, want)
	}
}

func TestSignatures_DocTimestampVariants(t *testing.T) {
	badName := tlv(0xA4, []byte{0x30, 0x03, 0x02, 0x01, 0x00})
	cases := []struct {
		name  string
		opt   tstOpt
		check func(t *testing.T, e map[string]any)
	}{
		{"SHA-512 imprint", tstOpt{imprintOID: oidSHA512}, func(t *testing.T, e map[string]any) {
			if got := getStr(getMap(e, "timestamp"), "messageImprintAlgorithm"); got != "SHA-512" {
				t.Errorf("messageImprintAlgorithm = %q, want SHA-512", got)
			}
		}},
		{"genTime without fraction", tstOpt{genTime: "20261026081530Z"}, func(t *testing.T, e map[string]any) {
			ts := getMap(e, "timestamp")
			if getStr(ts, "genTime") != "2026-10-26T08:15:30Z" || getStr(ts, "genTimeRaw") != "20261026081530Z" {
				t.Errorf("timestamp = %v, want genTime 2026-10-26T08:15:30Z", ts)
			}
		}},
		{"unparseable genTime", tstOpt{genTime: "2026XX26081530Z"}, func(t *testing.T, e map[string]any) {
			ts := getMap(e, "timestamp")
			if ts == nil || getStr(ts, "genTimeRaw") != "2026XX26081530Z" || getStr(ts, "genTime") != "" {
				t.Errorf("timestamp = %v, want genTimeRaw kept and genTime empty", ts)
			}
			if getStr(ts, "messageImprintAlgorithm") != "SHA-256" {
				t.Errorf("messageImprintAlgorithm = %q, want SHA-256", getStr(ts, "messageImprintAlgorithm"))
			}
		}},
		{"TSA as URI", tstOpt{tsa: tlv(0x86, []byte("https://tsa.example.test/"))}, func(t *testing.T, e map[string]any) {
			if got := getStr(getMap(e, "timestamp"), "tsa"); got != "uri:https://tsa.example.test/" {
				t.Errorf("tsa = %q, want uri:https://tsa.example.test/", got)
			}
		}},
		{"TSA as rfc822Name", tstOpt{tsa: tlv(0x81, []byte("tsa@example.test"))}, func(t *testing.T, e map[string]any) {
			if got := getStr(getMap(e, "timestamp"), "tsa"); got != "email:tsa@example.test" {
				t.Errorf("tsa = %q, want email:tsa@example.test", got)
			}
		}},
		{"TSA as dNSName", tstOpt{tsa: tlv(0x82, []byte("tsa.example.test"))}, func(t *testing.T, e map[string]any) {
			if got := getStr(getMap(e, "timestamp"), "tsa"); got != "dns:tsa.example.test" {
				t.Errorf("tsa = %q, want dns:tsa.example.test", got)
			}
		}},
		{"TSA as registeredID", tstOpt{tsa: tlv(0x88, []byte{0x2A, 0x03})}, func(t *testing.T, e map[string]any) {
			if got := getStr(getMap(e, "timestamp"), "tsa"); got != "GeneralName [8] (not decoded)" {
				t.Errorf("tsa = %q, want GeneralName [8] (not decoded)", got)
			}
		}},
		{"directoryName that does not parse", tstOpt{tsa: badName}, func(t *testing.T, e map[string]any) {
			if got := getStr(getMap(e, "timestamp"), "tsa"); got != "GeneralName [4] (not decoded)" {
				t.Errorf("tsa = %q, want GeneralName [4] (not decoded)", got)
			}
		}},
		{"no TSA", tstOpt{omitTSA: true}, func(t *testing.T, e map[string]any) {
			ts := getMap(e, "timestamp")
			if ts == nil {
				t.Fatalf("timestamp missing")
			}
			if v, ok := ts["tsa"]; ok && v != "" {
				t.Errorf("tsa = %v, want absent", v)
			}
		}},
		{"eContentType is not TSTInfo", tstOpt{eContentType: oidData}, func(t *testing.T, e map[string]any) {
			if _, ok := e["timestamp"]; ok && e["timestamp"] != nil {
				t.Errorf("timestamp = %v, want absent", e["timestamp"])
			}
			if !hasNote(e, "encapsulated content is 1.2.840.113549.1.7.1, not TSTInfo") {
				t.Errorf("notes = %q, want the not-TSTInfo note", notes(e))
			}
		}},
		{"detached eContent", tstOpt{detached: true}, func(t *testing.T, e map[string]any) {
			if _, ok := e["timestamp"]; ok && e["timestamp"] != nil {
				t.Errorf("timestamp = %v, want absent", e["timestamp"])
			}
			if !hasNote(e, "TSTInfo not present (detached content)") {
				t.Errorf("notes = %q, want the detached-content note", notes(e))
			}
		}},
		{"BER TSTInfo", tstOpt{tstInfoBER: true}, func(t *testing.T, e map[string]any) {
			if _, ok := e["timestamp"]; ok && e["timestamp"] != nil {
				t.Errorf("timestamp = %v, want absent for a BER TSTInfo", e["timestamp"])
			}
			if n := notesWithPrefix(e, "TSTInfo not read: "); len(n) != 1 {
				t.Errorf("notes = %q, want one TSTInfo not read: note", notes(e))
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := oneEntry(t, dumpJSON(t, writeTempPDF(t, "ts.pdf", docTimestampPDF(t, tc.opt))))
			if de := getStr(e, "decomposeError"); de != "" {
				t.Fatalf("decomposeError = %q, want the token to parse", de)
			}
			if got := getStr(e, "digestAlgorithm"); got != "SHA-512" {
				t.Errorf("digestAlgorithm = %q, want SHA-512", got)
			}
			tc.check(t, e)
		})
	}
}

func TestSignatures_NoTimestampOnCMSSignatures(t *testing.T) {
	for _, name := range []string{"signed.pdf", "signed-ber.pdf", "signed-cert-extensions.pdf"} {
		t.Run(name, func(t *testing.T) {
			for _, e := range dumpJSON(t, committedFixture(t, name)) {
				if _, ok := e["timestamp"]; ok {
					t.Errorf("%s: timestamp = %v, want the key absent", getStr(e, "fieldName"), e["timestamp"])
				}
			}
		})
	}
}

// --- plain text --------------------------------------------------------------

func TestSignatures_PlainRowsDocTimestamp(t *testing.T) {
	plain := dumpPlain(t, committedFixture(t, "signed-doc-timestamp.pdf"))
	want := map[string]string{
		"SignerInfo digest": "SHA-512",
		"Imprint algorithm": "SHA-256",
		"Timestamp time":    tsGenTimeJS + " (raw " + tsGenTime + ")",
		"TSA":               tsaDN,
	}
	for label, v := range want {
		if rows := plainRows(plain, label); len(rows) != 1 || rows[0] != v {
			t.Errorf("%s rows = %q, want [%s]", label, rows, v)
		}
	}
	if rows := plainRows(plain, "Digest algorithm"); len(rows) != 0 {
		t.Errorf("Digest algorithm rows = %q, want none on a document timestamp", rows)
	}
	for _, label := range []string{"Field ref", "/Contents length", "CMS declared length"} {
		if rows := plainRows(plain, label); len(rows) != 1 {
			t.Errorf("%s rows = %q, want one", label, rows)
		}
	}
	assertASCII(t, plain)
}

func TestSignatures_PlainTimestampTimeRawOnly(t *testing.T) {
	plain := dumpPlain(t, writeTempPDF(t, "ts.pdf", docTimestampPDF(t, tstOpt{genTime: "2026XX26081530Z"})))
	if rows := plainRows(plain, "Timestamp time"); len(rows) != 1 || rows[0] != "2026XX26081530Z" {
		t.Errorf("Timestamp time rows = %q, want the raw value alone", rows)
	}
}

func TestSignatures_PlainRowsRSASHA1Fixture(t *testing.T) {
	path := committedFixture(t, "signed-rsa-sha1-cert-array.pdf")
	plain := dumpPlain(t, path)
	if rows := plainRows(plain, "Digest algorithm"); len(rows) != 1 || rows[0] != "SHA-256" {
		t.Errorf("Digest algorithm rows = %q, want [SHA-256]", rows)
	}
	if rows := plainRows(plain, "/Contents length"); len(rows) != 1 || rows[0] != fmt.Sprintf("%d bytes", len(firstContents(t, path))) {
		t.Errorf("/Contents length rows = %q", rows)
	}
	for _, label := range []string{"SignerInfo digest", "CMS declared length", "Imprint algorithm"} {
		if rows := plainRows(plain, label); len(rows) != 0 {
			t.Errorf("%s rows = %q, want none on rsa_sha1", label, rows)
		}
	}
	if rows := plainRows(plain, "Field ref"); len(rows) != 1 {
		t.Errorf("Field ref rows = %q, want one", rows)
	}
}

func TestSignatures_PlainSignerInfoLabelOnlyOnTimestamps(t *testing.T) {
	for _, name := range []string{"signed.pdf", "signed-ber.pdf", "signed-incremental-ltv.pdf", "signed-cert-extensions.pdf"} {
		t.Run(name, func(t *testing.T) {
			plain := dumpPlain(t, committedFixture(t, name))
			if rows := plainRows(plain, "SignerInfo digest"); len(rows) != 0 {
				t.Errorf("SignerInfo digest rows = %q on a non-timestamp signature", rows)
			}
			if rows := plainRows(plain, "Field ref"); len(rows) == 0 {
				t.Errorf("no Field ref row:\n%s", plain)
			}
		})
	}
}

func TestSignatures_FieldRefRowOnRSASHA1TimestampAndRepeatedRefFixtures(t *testing.T) {
	for _, name := range []string{"signed-rsa-sha1-cert-array.pdf", "signed-doc-timestamp.pdf",
		"signed-doc-timestamp-truncated.pdf", "signed-repeated-refs.pdf"} {
		t.Run(name, func(t *testing.T) {
			path := committedFixture(t, name)
			plain := dumpPlain(t, path)
			arr := dumpJSON(t, path)
			if rows := plainRows(plain, "Field ref"); len(rows) != len(arr) {
				t.Errorf("%d Field ref rows for %d fields", len(rows), len(arr))
			}
			assertASCII(t, plain)
			assertNoTrustClaims(t, name+" plain", plain)
			stdout, _, _ := runCLI(t, buildCLI(t), "dump", "signatures", "--json", path)
			assertNoTrustClaims(t, name+" json", stdout)
		})
	}
}

// refLengthTimestampLabels are the plain-text rows for refs, lengths and timestamps.
var refLengthTimestampLabels = []string{"Field ref", "Repeated ref", "SignerInfo digest", "Imprint algorithm",
	"Timestamp time", "TSA", "/Contents length", "CMS declared length"}

func TestSignatures_RefLengthTimestampRowsCarryNoTrustWords(t *testing.T) {
	var outs []string
	for _, name := range []string{"signed-rsa-sha1-cert-array.pdf", "signed-doc-timestamp.pdf",
		"signed-doc-timestamp-truncated.pdf", "signed-repeated-refs.pdf"} {
		outs = append(outs, dumpPlain(t, committedFixture(t, name)))
	}
	outs = append(outs, dumpPlain(t, writeTempPDF(t, "ts.pdf", docTimestampPDF(t, tstOpt{}))))
	seen := 0
	for _, out := range outs {
		for _, label := range refLengthTimestampLabels {
			for _, v := range plainRows(out, label) {
				seen++
				row := strings.ToLower(label + ": " + v)
				for _, w := range []string{"valid", "verified", "trusted"} {
					if strings.Contains(row, w) {
						t.Errorf("row %q contains %q", row, w)
					}
				}
			}
		}
	}
	if seen == 0 {
		t.Errorf("none of the field ref, length or timestamp rows was printed")
	}
}

// --- docs and changelog ------------------------------------------------------

func TestSignatures_RefLengthTimestampFieldsDocumented(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join(projectRoot(t), "docs", "cli", "document-data.md"))
	if err != nil {
		t.Fatalf("read document-data.md: %v", err)
	}
	s := string(doc)
	i := strings.Index(s, "### `dump signatures`")
	if i < 0 {
		t.Fatalf("document-data.md has no dump signatures section")
	}
	sec := s[i:]
	if j := strings.Index(sec[1:], "\n### "); j >= 0 {
		sec = sec[:j+1]
	}
	for _, w := range []string{"fieldRef", "repeatedRefs", "contentsLength", "cmsDeclaredLength", "timestamp",
		"messageImprintAlgorithm", "genTime", "SignerInfo digest", "DigestInfo"} {
		if !strings.Contains(sec, w) {
			t.Errorf("dump signatures section does not mention %q", w)
		}
	}
}

func TestSignatures_RefLengthTimestampInChangelog(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(projectRoot(t), "CHANGELOG.md"))
	if err != nil {
		t.Fatalf("read CHANGELOG.md: %v", err)
	}
	s := string(b)
	start := strings.Index(s, "## [Unreleased]")
	if start < 0 {
		t.Fatalf("CHANGELOG.md has no Unreleased section")
	}
	rel := s[start+len("## [Unreleased]"):]
	if end := strings.Index(rel, "\n## ["); end >= 0 {
		rel = rel[:end]
	}
	section := func(name string) string {
		i := strings.Index(rel, "### "+name)
		if i < 0 {
			return ""
		}
		sec := rel[i+len("### "+name):]
		if j := strings.Index(sec, "\n### "); j >= 0 {
			sec = sec[:j]
		}
		return sec
	}
	added, changed := section("Added"), strings.ToLower(section("Changed"))
	for _, w := range []string{"dump signatures", "repeated", "/Contents", "rsa_sha1", "TSTInfo"} {
		if !strings.Contains(added, w) {
			t.Errorf("Unreleased Added does not mention %q", w)
		}
	}
	for _, w := range []string{"signerinfo digest", "/cert[0]"} {
		if !strings.Contains(changed, w) {
			t.Errorf("Unreleased Changed does not mention %q", w)
		}
	}
}

// oneEntry asserts a single entry and returns it.
func oneEntry(t *testing.T, arr []map[string]any) map[string]any {
	t.Helper()
	if len(arr) != 1 {
		t.Fatalf("expected exactly 1 signature entry, got %d", len(arr))
	}
	return arr[0]
}
