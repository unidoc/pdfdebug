package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// Decoded text strings and DNs with non-ASCII characters stay ASCII on the
// plain surface, and a single trailing byte reads "1 byte".
func TestPrintSignaturesPlain_NonASCIITextIsEscaped(t *testing.T) {
	cert := pdfcore.CertInfo{Subject: "CN=J\u00e9r\u00f4me,O=Ex", Issuer: "CN=Caf\u00e9 CA", Serial: "7"}
	sig := pdfcore.SignatureField{
		FieldName:        "Signature \u00e9",
		Signed:           true,
		SubFilter:        "adbe.pkcs7.detached",
		Type:             "signature",
		SigningTimeRaw:   "D:20260101120000Z",
		Name:             "J\u00e9r\u00f4me",
		Reason:           "R\u00e9vision",
		Location:         "Z\u00fcrich",
		ContactInfo:      "\u00e9@example.com",
		Signer:           &cert,
		Certificates:     []pdfcore.CertInfo{cert},
		CMSEncoding:      "DER",
		CMSTrailingBytes: &pdfcore.CMSTrailingBytes{Offset: 10, Count: 1},
		Notes:            []string{},
	}

	var buf bytes.Buffer
	if err := printSignaturesPlain(&buf, []pdfcore.SignatureField{sig}); err != nil {
		t.Fatalf("printSignaturesPlain: %v", err)
	}
	out := buf.String()
	for i := 0; i < len(out); i++ {
		if out[i] > 0x7e {
			t.Fatalf("non-ASCII byte 0x%02x at %d in:\n%s", out[i], i, out)
		}
	}
	for _, want := range []string{`"J\u00e9r\u00f4me"`, `"R\u00e9vision"`, `"Z\u00fcrich"`, `"Signature \u00e9"`, "1 byte after the CMS at offset 10 contains non-zero data"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// fixturePlain prints the plain signature listing of a testdata/ fixture.
func fixturePlain(t *testing.T, name string) string {
	t.Helper()
	ins := pdfcore.NewInspector()
	if _, err := ins.Open("t", testdataPath(t, name)); err != nil {
		t.Fatalf("open %s: %v", name, err)
	}
	defer func() { _ = ins.Close("t") }()
	list, err := ins.GetSignatures("t")
	if err != nil {
		t.Fatalf("GetSignatures %s: %v", name, err)
	}
	var buf bytes.Buffer
	if err := printSignaturesPlain(&buf, list.Signatures); err != nil {
		t.Fatalf("printSignaturesPlain: %v", err)
	}
	return buf.String()
}

// sigRows returns the trimmed values of every "label:" row.
func sigRows(out, label string) []string {
	var vals []string
	for _, line := range strings.Split(out, "\n") {
		if s := strings.TrimSpace(line); strings.HasPrefix(s, label+":") {
			vals = append(vals, strings.TrimSpace(s[len(label)+1:]))
		}
	}
	return vals
}

// sigRefLengthTimestampLabels are the rows for field refs, lengths and timestamp facts.
var sigRefLengthTimestampLabels = []string{"Field ref", "Repeated ref", "SignerInfo digest", "Imprint algorithm",
	"Timestamp time", "TSA", "/Contents length", "CMS declared length"}

// Each fixture prints the field ref, length and timestamp rows that apply to it
// and none that do not, in ASCII, with no trust wording in those rows.
func TestPrintSignaturesPlain_RefLengthAndTimestampRows(t *testing.T) {
	cases := []struct {
		fixture string
		want    map[string][]string
		absent  []string
	}{
		{"signed-rsa-sha1-cert-array.pdf", map[string][]string{
			"Field ref": {"4 0 R"}, "Digest algorithm": {"SHA-256"}, "/Contents length": {"512 bytes"},
		}, []string{"SignerInfo digest", "CMS declared length", "Imprint algorithm", "Repeated ref"}},
		{"signed-doc-timestamp.pdf", map[string][]string{
			"Field ref":         {"4 0 R"},
			"SignerInfo digest": {"SHA-512"},
			"Imprint algorithm": {"SHA-256"},
			"Timestamp time":    {"2026-10-26T08:15:30.5Z (raw 20261026081530.5Z)"},
			"TSA":               {"CN=pdfdebug Test TSA,O=UniDoc Test"},
			"/Contents length":  {"6144 bytes"},
			// The committed token's outer SEQUENCE header declares 2321 bytes.
			"CMS declared length": {"2321 bytes"},
		}, []string{"Digest algorithm", "Repeated ref"}},
		{"signed-doc-timestamp-truncated.pdf", map[string][]string{
			"Field ref": {"4 0 R"}, "/Contents length": {"1024 bytes"},
		}, []string{"Imprint algorithm", "Repeated ref"}},
		{"signed-repeated-refs.pdf", map[string][]string{
			"Field ref":        {"4 0 R"},
			"Repeated ref":     {"4 0 R appears 2 times in /AcroForm /Fields", "4 0 R appears 2 times in /Annots of page 1"},
			"Digest algorithm": {"SHA-256"},
		}, []string{"SignerInfo digest", "Imprint algorithm"}},
	}
	for _, tc := range cases {
		t.Run(tc.fixture, func(t *testing.T) {
			out := fixturePlain(t, tc.fixture)
			for label, want := range tc.want {
				if got := sigRows(out, label); strings.Join(got, "|") != strings.Join(want, "|") {
					t.Errorf("%s rows = %q, want %q", label, got, want)
				}
			}
			for _, label := range tc.absent {
				if got := sigRows(out, label); len(got) != 0 {
					t.Errorf("%s rows = %q, want none", label, got)
				}
			}
			for i := 0; i < len(out); i++ {
				if out[i] > 0x7e {
					t.Fatalf("non-ASCII byte 0x%02x at %d", out[i], i)
				}
			}
			for _, label := range sigRefLengthTimestampLabels {
				for _, v := range sigRows(out, label) {
					row := strings.ToLower(label + ": " + v)
					for _, w := range []string{"valid", "verified", "trusted"} {
						if strings.Contains(row, w) {
							t.Errorf("row %q contains %q", row, w)
						}
					}
				}
			}
		})
	}
}

// The truncated timestamp prints the declared length and the cut-short note.
func TestPrintSignaturesPlain_TruncatedTimestampNote(t *testing.T) {
	out := fixturePlain(t, "signed-doc-timestamp-truncated.pdf")
	declared := sigRows(out, "CMS declared length")
	if len(declared) != 1 {
		t.Fatalf("CMS declared length rows = %q, want one", declared)
	}
	n := strings.TrimSuffix(declared[0], " bytes")
	want := "CMS declares " + n + " bytes but /Contents holds 1024; the CMS is cut short"
	found := false
	for _, v := range sigRows(out, "Note") {
		found = found || v == want
	}
	if !found {
		t.Errorf("no Note %q in:\n%s", want, out)
	}
}

// A direct field prints "(direct)", and the ref rows of an unsigned field
// come before its Status row.
func TestPrintSignaturesPlain_FieldRefRowsOnDirectAndUnsignedFields(t *testing.T) {
	sigs := []pdfcore.SignatureField{
		{FieldName: "Direct", Notes: []string{}},
		{FieldName: "Empty", FieldRef: "4 0 R", Notes: []string{},
			RepeatedRefs: []pdfcore.RepeatedRef{{Ref: "4 0 R", In: "/AcroForm /Fields", Count: 2}}},
	}
	var buf bytes.Buffer
	if err := printSignaturesPlain(&buf, sigs); err != nil {
		t.Fatalf("printSignaturesPlain: %v", err)
	}
	out := buf.String()
	if got := sigRows(out, "Field ref"); strings.Join(got, "|") != "(direct)|4 0 R" {
		t.Errorf("Field ref rows = %q", got)
	}
	at := strings.Index(out, "Signature field 2 of 2")
	if at < 0 {
		t.Fatalf("no second field heading:\n%s", out)
	}
	second := out[at:]
	rr, st := strings.Index(second, "Repeated ref:"), strings.Index(second, "Status:")
	if rr < 0 || st < 0 || rr > st {
		t.Errorf("Repeated ref must print before Status:\n%s", second)
	}
	if !strings.Contains(second, "4 0 R appears 2 times in /AcroForm /Fields") {
		t.Errorf("repeated ref row missing:\n%s", second)
	}
}

// Repeats past the per-field cap print as one count row, on unsigned fields too.
func TestPrintSignaturesPlain_RepeatedRefsOmittedRow(t *testing.T) {
	var buf bytes.Buffer
	sigs := []pdfcore.SignatureField{{
		FieldName:           "s",
		FieldRef:            "3 0 R",
		RepeatedRefs:        []pdfcore.RepeatedRef{{Ref: "10 0 R", In: "/Annots of page 1 (shared by 500 pages)", Count: 2}},
		RepeatedRefsOmitted: 8,
	}}
	if err := printSignaturesPlain(&buf, sigs); err != nil {
		t.Fatalf("printSignaturesPlain: %v", err)
	}
	want := []string{"10 0 R appears 2 times in /Annots of page 1 (shared by 500 pages)", "8 more not listed"}
	if got := sigRows(buf.String(), "Repeated ref"); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("Repeated ref rows = %q, want %q", got, want)
	}
}

// --json unmarshals into []pdfcore.SignatureField with the field ref, repeated
// refs, lengths and timestamp filled.
func TestDumpSignaturesJSON_UnmarshalsRefLengthAndTimestampFields(t *testing.T) {
	decode := func(name string) pdfcore.SignatureField {
		t.Helper()
		stdout, stderr, code := runDispatch(t, "dump", "signatures", "--json", testdataPath(t, name))
		if code != 0 {
			t.Fatalf("%s: exit %d, stderr %s", name, code, stderr)
		}
		var sigs []pdfcore.SignatureField
		if err := json.Unmarshal([]byte(stdout), &sigs); err != nil || len(sigs) != 1 {
			t.Fatalf("%s: unmarshal: %v, %d entries", name, err, len(sigs))
		}
		return sigs[0]
	}
	ts := decode("signed-doc-timestamp.pdf")
	if ts.FieldRef != "4 0 R" || ts.ContentsLength == nil || ts.CMSDeclaredLength == nil || ts.Timestamp == nil ||
		ts.Timestamp.MessageImprintAlgorithm != "SHA-256" {
		t.Errorf("doc timestamp = %+v", ts)
	}
	rr := decode("signed-repeated-refs.pdf")
	if len(rr.RepeatedRefs) != 2 || rr.RepeatedRefs[0].In != "/AcroForm /Fields" || rr.RepeatedRefs[1].Count != 2 {
		t.Errorf("repeatedRefs = %+v", rr.RepeatedRefs)
	}
}
