// Unit tests and fuzz targets for the signature byte readers:
// declaredElementLength (header + declared length of the first BER/DER
// element), parsePKCS1DigestInfo (PKCS#1 v1.5 type-1 block and
// DigestInfo) and parseTSTInfo (RFC 3161 TSTInfo). Every reader takes
// untrusted bytes and must return an error, never panic or read past its
// input.
package pdfcore

import (
	"bytes"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/json"
	"math"
	"math/big"
	"path/filepath"
	"testing"
)

// --- DER helpers -------------------------------------------------------------

func gapLen(n int) []byte {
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

func gapTLV(tag byte, parts ...[]byte) []byte {
	c := bytes.Join(parts, nil)
	return append(append([]byte{tag}, gapLen(len(c))...), c...)
}

var (
	gapOIDSHA1   = asn1.ObjectIdentifier{1, 3, 14, 3, 2, 26}
	gapOIDSHA256 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 1}
	gapOIDSHA512 = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 2, 3}
	gapOIDPolicy = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 99999, 1}
)

func gapAlgID(t testing.TB, oid asn1.ObjectIdentifier, withNull bool) []byte {
	if withNull {
		return gapTLV(0x30, mustMarshal(t, oid), []byte{0x05, 0x00})
	}
	return gapTLV(0x30, mustMarshal(t, oid))
}

// --- declaredElementLength ---------------------------------------------------

func TestDeclaredElementLength(t *testing.T) {
	cases := []struct {
		name   string
		in     []byte
		want   int
		wantOK bool
	}{
		{"short form, content present", []byte{0x30, 0x03, 0x01, 0x02, 0x03}, 5, true},
		{"short form, content missing", []byte{0x30, 0x05, 0x01}, 7, true},
		{"zero length", []byte{0x05, 0x00}, 2, true},
		{"long form 1 octet", []byte{0x30, 0x81, 0x80}, 3 + 0x80, true},
		{"long form 2 octets, header only", []byte{0x30, 0x82, 0x11, 0xCE}, 4 + 0x11CE, true},
		{"long form 3 octets", []byte{0x30, 0x83, 0x01, 0x00, 0x00}, 5 + 0x10000, true},
		{"long form 4 octets", []byte{0x30, 0x84, 0x00, 0x01, 0x00, 0x00}, 6 + 0x10000, true},
		{"high tag number", []byte{0x9F, 0x22, 0x03, 0x01, 0x02, 0x03}, 6, true},
		{"high tag number, two octets", []byte{0xBF, 0x81, 0x00, 0x01, 0x00}, 5, true},
		{"5 length octets", []byte{0x30, 0x85, 0x00, 0x00, 0x00, 0x01, 0x00}, 0, false},
		{"0xFF length octet", []byte{0x30, 0xFF}, 0, false},
		{"indefinite length", []byte{0x30, 0x80, 0x05, 0x00, 0x00, 0x00}, 0, false},
		{"empty", nil, 0, false},
		{"zero padding only", []byte{0x00, 0x00, 0x00, 0x00}, 0, false},
		{"tag only", []byte{0x30}, 0, false},
		{"length octets missing", []byte{0x30, 0x82, 0x01}, 0, false},
		{"high tag number cut off", []byte{0x9F, 0x81}, 0, false},
		{"high tag number with a leading 0x80 octet", []byte{0x9F, 0x80, 0x22, 0x00}, 0, false},
		{"high tag form for a tag below 31", []byte{0x9F, 0x1E, 0x00}, 0, false},
		{"high tag number over 5 octets that wraps to 31", []byte{0x9F, 0x81, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x1F, 0x00}, 0, false},
		{"high tag number above int32", []byte{0x9F, 0x88, 0x80, 0x80, 0x80, 0x00, 0x00}, 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			orig := bytes.Clone(tc.in)
			n, ok := declaredElementLength(tc.in)
			if ok != tc.wantOK || (ok && n != tc.want) {
				t.Errorf("declaredElementLength(% X) = %d, %v; want %d, %v", tc.in, n, ok, tc.want, tc.wantOK)
			}
			if !bytes.Equal(tc.in, orig) {
				t.Errorf("input was modified")
			}
		})
	}
}

func TestDeclaredElementLength_FourOctetMaxDoesNotOverflow(t *testing.T) {
	n, ok := declaredElementLength([]byte{0x30, 0x84, 0xFF, 0xFF, 0xFF, 0xFF})
	if !ok {
		// Only a 32-bit int cannot hold the total.
		if math.MaxInt > math.MaxUint32 {
			t.Fatalf("declaredElementLength not ok, want %d", int64(6)+0xFFFFFFFF)
		}
		return
	}
	if want := int64(6) + 0xFFFFFFFF; int64(n) != want {
		t.Errorf("declaredElementLength = %d, want %d or not ok", n, want)
	}
}

func TestDeclaredElementLength_MatchesDERFixtures(t *testing.T) {
	for _, name := range []string{"signed.pdf", "signed-doc-timestamp.pdf"} {
		t.Run(name, func(t *testing.T) {
			raw := fixtureCMSPayload(t, name)
			var rv asn1.RawValue
			if _, err := asn1.Unmarshal(raw, &rv); err != nil {
				t.Fatalf("fixture CMS does not parse: %v", err)
			}
			n, ok := declaredElementLength(raw)
			if !ok || n != len(rv.FullBytes) {
				t.Errorf("declaredElementLength = %d, %v; want %d, true", n, ok, len(rv.FullBytes))
			}
		})
	}
	if _, ok := declaredElementLength(fixtureCMSPayload(t, "signed-ber.pdf")); ok {
		t.Errorf("signed-ber.pdf has an indefinite top-level length; want not ok")
	}
}

// --- parsePKCS1DigestInfo ----------------------------------------------------

// gapEM builds 00 bt FF*ps 00 digestInfo.
func gapEM(bt byte, ps int, digestInfo []byte) []byte {
	em := []byte{0x00, bt}
	em = append(em, bytes.Repeat([]byte{0xFF}, ps)...)
	em = append(em, 0x00)
	return append(em, digestInfo...)
}

func gapDigestInfo(t testing.TB, oid asn1.ObjectIdentifier, withNull bool, n int) []byte {
	return gapTLV(0x30, gapAlgID(t, oid, withNull), gapTLV(0x04, make([]byte, n)))
}

func TestParsePKCS1DigestInfo(t *testing.T) {
	sha256DI := gapDigestInfo(t, gapOIDSHA256, true, 32)
	ok := []struct {
		name string
		em   []byte
		want asn1.ObjectIdentifier
	}{
		{"SHA-256 with NULL parameters", gapEM(0x01, 256-3-len(sha256DI), sha256DI), gapOIDSHA256},
		{"SHA-256 without parameters", gapEM(0x01, 200, gapDigestInfo(t, gapOIDSHA256, false, 32)), gapOIDSHA256},
		{"SHA-1", gapEM(0x01, 200, gapDigestInfo(t, gapOIDSHA1, true, 20)), gapOIDSHA1},
		{"SHA-512", gapEM(0x01, 150, gapDigestInfo(t, gapOIDSHA512, true, 64)), gapOIDSHA512},
		{"exactly 8 padding bytes", gapEM(0x01, 8, sha256DI), gapOIDSHA256},
	}
	for _, tc := range ok {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parsePKCS1DigestInfo(tc.em)
			if err != nil {
				t.Fatalf("parsePKCS1DigestInfo: %v", err)
			}
			if !got.Equal(tc.want) {
				t.Errorf("OID = %v, want %v", got, tc.want)
			}
		})
	}

	withFE := gapEM(0x01, 100, sha256DI)
	withFE[50] = 0xFE
	noSep := append([]byte{0x00, 0x01}, bytes.Repeat([]byte{0xFF}, 100)...)
	noSep = append(noSep, sha256DI...)
	bad := []struct {
		name string
		em   []byte
	}{
		{"empty", nil},
		{"two bytes", []byte{0x00, 0x01}},
		{"first byte not zero", append([]byte{0x01}, gapEM(0x01, 100, sha256DI)[1:]...)},
		{"block type 2", gapEM(0x02, 100, sha256DI)},
		{"block type 0", gapEM(0x00, 100, sha256DI)},
		{"7 padding bytes", gapEM(0x01, 7, sha256DI)},
		{"non-FF padding byte", withFE},
		{"no zero separator", noSep},
		{"padding only", gapEM(0x01, 100, nil)},
		{"DigestInfo not a SEQUENCE", gapEM(0x01, 100, gapTLV(0x04, make([]byte, 32)))},
		{"DigestInfo cut short", gapEM(0x01, 100, sha256DI[:len(sha256DI)-5])},
		{"bytes after the DigestInfo", gapEM(0x01, 100, append(bytes.Clone(sha256DI), 0x00))},
		{"digest not an OCTET STRING", gapEM(0x01, 100, gapTLV(0x30, gapAlgID(t, gapOIDSHA256, true), gapTLV(0x02, []byte{1})))},
		{"AlgorithmIdentifier without OID", gapEM(0x01, 100, gapTLV(0x30, gapTLV(0x30), gapTLV(0x04, make([]byte, 32))))},
	}
	for _, tc := range bad {
		t.Run(tc.name, func(t *testing.T) {
			if oid, err := parsePKCS1DigestInfo(tc.em); err == nil {
				t.Errorf("parsePKCS1DigestInfo(% X) = %v, want an error", tc.em, oid)
			}
		})
	}

	notNull := []struct {
		name   string
		params []byte
	}{
		{"OCTET STRING parameters", gapTLV(0x04, []byte{1})},
		{"NULL with content", gapTLV(0x05, []byte{0})},
		{"empty SEQUENCE parameters", gapTLV(0x30)},
	}
	for _, tc := range notNull {
		t.Run(tc.name, func(t *testing.T) {
			di := gapTLV(0x30, gapTLV(0x30, mustMarshal(t, gapOIDSHA256), tc.params), gapTLV(0x04, make([]byte, 32)))
			oid, err := parsePKCS1DigestInfo(gapEM(0x01, 100, di))
			if want := "DigestInfo algorithm parameters are present and not NULL"; err == nil || err.Error() != want {
				t.Errorf("= %v, %v; want error %q", oid, err, want)
			}
		})
	}
}

// --- parseTSTInfo ------------------------------------------------------------

type gapTST struct {
	oid       asn1.ObjectIdentifier
	genTime   string
	tsa       []byte // GeneralName; nil with noTSA false = directoryName
	noTSA     bool
	bigSerial bool
	extras    bool // accuracy, ordering and extensions present
}

func gapTSADirName(t testing.TB) []byte {
	name := pkix.Name{CommonName: "pdfdebug Test TSA", Organization: []string{"UniDoc Test"}}
	return gapTLV(0xA4, mustMarshal(t, name.ToRDNSequence()))
}

func gapTSTParts(t testing.TB, o gapTST) [][]byte {
	oid := o.oid
	if oid == nil {
		oid = gapOIDSHA256
	}
	gt := o.genTime
	if gt == "" {
		gt = "20261026081530.5Z"
	}
	serial, nonce := big.NewInt(4242), big.NewInt(77)
	if o.bigSerial {
		serial = new(big.Int).SetBytes(bytes.Repeat([]byte{0x7A}, 20))
		nonce = new(big.Int).SetBytes(bytes.Repeat([]byte{0x5C}, 20))
	}
	parts := [][]byte{
		mustMarshal(t, 1),
		mustMarshal(t, gapOIDPolicy),
		gapTLV(0x30, gapAlgID(t, oid, true), gapTLV(0x04, make([]byte, 32))),
		mustMarshal(t, serial),
		gapTLV(0x18, []byte(gt)),
	}
	if o.extras {
		parts = append(parts, gapTLV(0x30, mustMarshal(t, 1), gapTLV(0x80, []byte{5})), []byte{0x01, 0x01, 0x00})
	}
	parts = append(parts, mustMarshal(t, nonce))
	if !o.noTSA {
		gn := o.tsa
		if gn == nil {
			gn = gapTSADirName(t)
		}
		parts = append(parts, gapTLV(0xA0, gn))
	}
	if o.extras {
		ext := gapTLV(0x30, mustMarshal(t, asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 99999, 2}), gapTLV(0x04, []byte{0x05, 0x00}))
		parts = append(parts, gapTLV(0xA1, ext))
	}
	return parts
}

func gapTSTInfo(t testing.TB, o gapTST) []byte { return gapTLV(0x30, gapTSTParts(t, o)...) }

// tstJSON marshals the parsed TimestampInfo to its JSON keys.
func tstJSON(t *testing.T, info TimestampInfo) map[string]any {
	t.Helper()
	b, err := json.Marshal(info)
	if err != nil {
		t.Fatalf("marshal TimestampInfo: %v", err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("unmarshal TimestampInfo: %v", err)
	}
	return m
}

func TestParseTSTInfo(t *testing.T) {
	const dn = "CN=pdfdebug Test TSA,O=UniDoc Test"
	cases := []struct {
		name string
		in   gapTST
		want map[string]any
	}{
		{"directoryName TSA with fractional genTime", gapTST{},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": dn}},
		{"20-byte serialNumber and nonce", gapTST{bigSerial: true},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": dn}},
		{"accuracy, ordering and extensions present", gapTST{extras: true},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": dn}},
		{"genTime without fraction", gapTST{genTime: "20261026081530Z"},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530Z", "genTime": "2026-10-26T08:15:30Z", "tsa": dn}},
		{"genTime with millis", gapTST{genTime: "20261026081530.125Z"},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.125Z", "genTime": "2026-10-26T08:15:30.125Z", "tsa": dn}},
		{"unparseable genTime", gapTST{genTime: "2026XX26081530Z"},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "2026XX26081530Z", "genTime": "", "tsa": dn}},
		{"SHA-512 imprint", gapTST{oid: gapOIDSHA512},
			map[string]any{"messageImprintAlgorithm": "SHA-512", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": dn}},
		{"unlisted imprint OID", gapTST{oid: asn1.ObjectIdentifier{1, 3, 36, 3, 2, 1}},
			map[string]any{"messageImprintAlgorithm": "1.3.36.3.2.1", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": dn}},
		{"no TSA", gapTST{noTSA: true},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z"}},
		{"TSA as URI", gapTST{tsa: gapTLV(0x86, []byte("https://tsa.example.test/"))},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": "uri:https://tsa.example.test/"}},
		{"TSA as rfc822Name", gapTST{tsa: gapTLV(0x81, []byte("tsa@example.test"))},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": "email:tsa@example.test"}},
		{"TSA as dNSName", gapTST{tsa: gapTLV(0x82, []byte("tsa.example.test"))},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": "dns:tsa.example.test"}},
		{"TSA as registeredID", gapTST{tsa: gapTLV(0x88, []byte{0x2A, 0x03})},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": "GeneralName [8] (not decoded)"}},
		{"directoryName that does not parse", gapTST{tsa: gapTLV(0xA4, []byte{0x30, 0x03, 0x02, 0x01, 0x00})},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": "GeneralName [4] (not decoded)"}},
		{"TSA GeneralName with a universal tag", gapTST{tsa: gapTLV(0x06, []byte{0x2A, 0x03})},
			map[string]any{"messageImprintAlgorithm": "SHA-256", "genTimeRaw": "20261026081530.5Z", "genTime": "2026-10-26T08:15:30.5Z", "tsa": "GeneralName [6] (not decoded)"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			info, err := parseTSTInfo(gapTSTInfo(t, tc.in))
			if err != nil {
				t.Fatalf("parseTSTInfo: %v", err)
			}
			got := tstJSON(t, info)
			if _, has := tc.want["tsa"]; !has {
				if v, ok := got["tsa"]; ok && v != "" {
					t.Errorf("tsa = %v, want absent", v)
				}
				delete(got, "tsa")
			}
			for k := range got {
				if _, ok := tc.want[k]; !ok {
					t.Errorf("unexpected key %s = %v", k, got[k])
				}
			}
			for k, v := range tc.want {
				if got[k] != v && (v != "" || got[k] != nil) {
					t.Errorf("%s = %v, want %v", k, got[k], v)
				}
			}
		})
	}
}

func TestParseTSTInfo_RejectsMalformed(t *testing.T) {
	good := gapTSTInfo(t, gapTST{})
	parts := gapTSTParts(t, gapTST{})
	ext := gapTSTParts(t, gapTST{extras: true})
	ber := append([]byte{0x30, 0x80}, bytes.Join(parts, nil)...)
	ber = append(ber, 0x00, 0x00)
	cases := []struct {
		name string
		in   []byte
	}{
		{"empty", nil},
		{"not a SEQUENCE", gapTLV(0x04, good)},
		{"cut short", good[:len(good)-7]},
		{"header only", good[:4]},
		{"BER indefinite length", ber},
		{"messageImprint missing", gapTLV(0x30, parts[0], parts[1], parts[3], parts[4])},
		{"genTime missing", gapTLV(0x30, parts[0], parts[1], parts[2], parts[3])},
		{"genTime as UTCTime", gapTLV(0x30, parts[0], parts[1], parts[2], parts[3], gapTLV(0x17, []byte("261026081530Z")))},
		{"messageImprint not a SEQUENCE", gapTLV(0x30, parts[0], parts[1], gapTLV(0x04, []byte{1}), parts[3], parts[4])},
		{"long-form length octets past the input", []byte{0x30, 0x84, 0x7F, 0xFF, 0xFF, 0xFF}},
		{"bytes after the TSTInfo", append(bytes.Clone(good), 0x05, 0x00)},
		{"version not an INTEGER", gapTLV(0x30, append([][]byte{gapTLV(0x04, []byte{1})}, parts[1:]...)...)},
		{"policy missing", gapTLV(0x30, parts[0])},
		{"policy not an OID", gapTLV(0x30, parts[0], gapTLV(0x04, []byte{1}), parts[2], parts[3], parts[4])},
		{"messageImprint without an AlgorithmIdentifier", gapTLV(0x30, parts[0], parts[1], gapTLV(0x30, gapTLV(0x04, []byte{1}), gapTLV(0x04, []byte{2})), parts[3], parts[4])},
		{"serialNumber missing", gapTLV(0x30, parts[0], parts[1], parts[2])},
		{"serialNumber not an INTEGER", gapTLV(0x30, parts[0], parts[1], parts[2], gapTLV(0x04, []byte{1}), parts[4])},
		{"empty genTime", gapTLV(0x30, parts[0], parts[1], parts[2], parts[3], gapTLV(0x18, nil))},
		{"unexpected element after genTime", gapTLV(0x30, append(parts[:5:5], gapTLV(0x04, []byte{1}))...)},
		{"element after genTime cut short", gapTLV(0x30, append(parts[:5:5], []byte{0x02, 0x05, 0x01})...)},
		{"nonce before accuracy", gapTLV(0x30, append(parts[:5:5], ext[7], ext[5])...)},
		{"nonce twice", gapTLV(0x30, append(parts[:6:6], parts[5])...)},
		{"tsa after extensions", gapTLV(0x30, append(parts[:5:5], ext[9], parts[6])...)},
		{"tsa GeneralName cut short", gapTLV(0x30, append(parts[:6:6], gapTLV(0xA0, []byte{0x86, 0x05, 'a'}))...)},
		{"tsa with two GeneralNames", gapTLV(0x30, append(parts[:6:6], gapTLV(0xA0, gapTLV(0x86, []byte("a")), gapTLV(0x86, []byte("b"))))...)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseTSTInfo(tc.in); err == nil {
				t.Errorf("parseTSTInfo(% X) succeeded, want an error", tc.in)
			}
		})
	}
}

// --- fuzz --------------------------------------------------------------------

// FuzzDeclaredElementLength holds, for every input: no panic, the input is
// unchanged, and an ok result is at least the 2-byte minimum header.
func FuzzDeclaredElementLength(f *testing.F) {
	for _, s := range [][]byte{
		{0x30, 0x03, 0x01, 0x02, 0x03}, {0x30, 0x82, 0x11, 0xCE}, {0x30, 0x84, 0xFF, 0xFF, 0xFF, 0xFF},
		{0x30, 0x85, 0, 0, 0, 1, 0}, {0x30, 0xFF}, {0x30, 0x80}, {0x9F, 0x22, 0x03}, {0x9F, 0x81}, {0x30}, {},
	} {
		f.Add(s)
	}
	for _, name := range []string{"signed.pdf", "signed-ber.pdf", "signed-badcontents.pdf", "signed-doc-timestamp.pdf", "signed-doc-timestamp-truncated.pdf"} {
		f.Add(fixtureCMSPayload(f, name))
	}
	f.Fuzz(func(t *testing.T, in []byte) {
		orig := bytes.Clone(in)
		n, ok := declaredElementLength(in)
		if !bytes.Equal(in, orig) {
			t.Fatalf("input was modified")
		}
		if ok && n < 2 {
			t.Fatalf("declaredElementLength = %d, ok; want at least 2", n)
		}
	})
}

// FuzzParsePKCS1DigestInfo holds, for every input: no panic, the input is
// unchanged, and a success returns a non-empty OID.
func FuzzParsePKCS1DigestInfo(f *testing.F) {
	sha256DI := gapDigestInfo(f, gapOIDSHA256, true, 32)
	for _, s := range [][]byte{
		gapEM(0x01, 256-3-len(sha256DI), sha256DI),
		gapEM(0x01, 200, gapDigestInfo(f, gapOIDSHA1, false, 20)),
		gapEM(0x02, 100, sha256DI),
		gapEM(0x01, 7, sha256DI),
		gapEM(0x01, 100, append(bytes.Clone(sha256DI), 0x00)),
		gapEM(0x01, 100, sha256DI[:10]),
		{0x00, 0x01}, {},
	} {
		f.Add(s)
	}
	f.Add(fixturePKCS1Block(f))
	f.Fuzz(func(t *testing.T, in []byte) {
		orig := bytes.Clone(in)
		oid, err := parsePKCS1DigestInfo(in)
		if !bytes.Equal(in, orig) {
			t.Fatalf("input was modified")
		}
		if err == nil && len(oid) == 0 {
			t.Fatalf("success with an empty OID")
		}
	})
}

// FuzzParseTSTInfo holds, for every input: no panic, the input is unchanged,
// and a success carries a message imprint algorithm and the raw genTime.
func FuzzParseTSTInfo(f *testing.F) {
	for _, o := range []gapTST{
		{}, {bigSerial: true}, {extras: true}, {noTSA: true}, {genTime: "2026XX26081530Z"},
		{tsa: gapTLV(0x86, []byte("https://tsa.example.test/"))},
		{tsa: gapTLV(0xA4, []byte{0x30, 0x03, 0x02, 0x01, 0x00})},
	} {
		tst := gapTSTInfo(f, o)
		f.Add(tst)
		f.Add(tst[:len(tst)/2])
	}
	f.Add([]byte{0x30, 0x80, 0x00, 0x00})
	f.Add([]byte{})
	f.Add(fixtureTSTInfo(f))
	f.Fuzz(func(t *testing.T, in []byte) {
		orig := bytes.Clone(in)
		info, err := parseTSTInfo(in)
		if !bytes.Equal(in, orig) {
			t.Fatalf("input was modified")
		}
		if err != nil {
			return
		}
		m := tstJSON(t, info)
		if s, _ := m["messageImprintAlgorithm"].(string); s == "" {
			t.Fatalf("success without a message imprint algorithm: %v", m)
		}
		if s, _ := m["genTimeRaw"].(string); s == "" {
			t.Fatalf("success without genTimeRaw: %v", m)
		}
	})
}

// fixtureTSTInfo returns the DER TSTInfo inside signed-doc-timestamp.pdf.
func fixtureTSTInfo(t testing.TB) []byte {
	t.Helper()
	res, err := parseCMSSignedData(fixtureCMSPayload(t, "signed-doc-timestamp.pdf"))
	if err != nil {
		t.Fatalf("parse CMS: %v", err)
	}
	var eci cmsEncapContentInfo
	if _, err := asn1.Unmarshal(res.sd.EncapContentInfo.FullBytes, &eci); err != nil {
		t.Fatalf("EncapsulatedContentInfo: %v", err)
	}
	var der []byte
	if _, err := asn1.Unmarshal(eci.EContent.Bytes, &der); err != nil {
		t.Fatalf("eContent: %v", err)
	}
	if _, err := parseTSTInfo(der); err != nil {
		t.Fatalf("fixture TSTInfo does not parse: %v", err)
	}
	return der
}

// fixturePKCS1Block returns the PKCS#1 v1.5 encoded message recovered from
// the /Contents of signed-rsa-sha1-cert-array.pdf with its /Cert[0] key.
func fixturePKCS1Block(t testing.TB) []byte {
	t.Helper()
	ins := NewInspector()
	if _, err := ins.Open("fx", filepath.Join("..", "..", "testdata", "signed-rsa-sha1-cert-array.pdf")); err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = ins.Close("fx") }()
	_, sbs, err := ins.GetSignatureBytes("fx")
	if err != nil || len(sbs) != 1 || len(sbs[0].Certificates) == 0 {
		t.Fatalf("GetSignatureBytes: %v, %d entries", err, len(sbs))
	}
	cert, err := x509.ParseCertificate(sbs[0].Certificates[0])
	if err != nil {
		t.Fatalf("parse /Cert[0]: %v", err)
	}
	pub := cert.PublicKey.(*rsa.PublicKey)
	var sig []byte
	if _, err := asn1.Unmarshal(fixtureCMSPayload(t, "signed-rsa-sha1-cert-array.pdf"), &sig); err != nil {
		t.Fatalf("/Contents: %v", err)
	}
	em := make([]byte, (pub.N.BitLen()+7)/8)
	new(big.Int).Exp(new(big.Int).SetBytes(sig), big.NewInt(int64(pub.E)), pub.N).FillBytes(em)
	if _, err := parsePKCS1DigestInfo(em); err != nil {
		t.Fatalf("fixture block does not parse: %v", err)
	}
	return em
}
