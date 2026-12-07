package pdfcore

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	pdfcpu_render "github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// The encryption summary API these tests drive: normalizeP(int64) (int32,
// bool), decodePermissions(int32, int) Permissions, effectiveMethods(dict, v)
// (stream, string, file), the EncryptionSummary, Permissions and CryptFilter
// types and Inspector.GetEncryptionSummary(tabID).

// allPerms returns a Permissions with every field set to v.
func allPerms(v bool) Permissions {
	return Permissions{
		Print: v, Modify: v, Copy: v, Annotate: v,
		FillForms: v, ExtractForAccessibility: v, Assemble: v, PrintHighQuality: v,
	}
}

func TestNormalizeP(t *testing.T) {
	cases := []struct {
		in   int64
		want int32
		ok   bool
	}{
		{-4, -4, true},
		{-3904, -3904, true},
		{-1, -1, true},
		{0, 0, true},
		{-3901, -3901, true},
		{2147483647, 2147483647, true},
		{-2147483648, -2147483648, true},
		{4294963392, -3904, true},
		{4294967292, -4, true},
		{4294967295, -1, true},
		{2147483648, -2147483648, true},
		{-2147483649, 0, false},
		{4294967296, 0, false},
		{1 << 40, 0, false},
		{-(1 << 40), 0, false},
	}
	for _, c := range cases {
		got, ok := normalizeP(c.in)
		if ok != c.ok || (ok && got != c.want) {
			t.Errorf("normalizeP(%d) = %d, %v; want %d, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

func TestDecodePermissions(t *testing.T) {
	none, all := allPerms(false), allPerms(true)
	cases := []struct {
		p    int32
		r    int
		want Permissions
	}{
		{-4, 2, all},
		{-4, 3, all},
		{-4, 6, all},
		{-1, 2, all},
		{-1, 4, all},
		{0, 2, none},
		{0, 6, none},
		{-3904, 2, none},
		{-3904, 4, none},
		{-3901, 2, none},
		{-3901, 5, none},
		// 0xFFFFFFD4: bits 4 and 6 clear.
		{-44, 2, Permissions{Print: true, Modify: false, Copy: true, Annotate: false, FillForms: false, ExtractForAccessibility: true, Assemble: false, PrintHighQuality: true}},
		{-44, 3, Permissions{Print: true, Modify: false, Copy: true, Annotate: false, FillForms: true, ExtractForAccessibility: true, Assemble: true, PrintHighQuality: true}},
		// 0xFFFFF7C4: bits 4-6 and 12 clear.
		{-2108, 2, Permissions{Print: true, PrintHighQuality: true}},
		{-2108, 6, Permissions{Print: true, FillForms: true, ExtractForAccessibility: true, Assemble: true}},
		// 0xFFFFF5E4: bits 4, 5, 10 and 12 clear.
		{-2588, 2, Permissions{Print: true, Annotate: true, FillForms: true, PrintHighQuality: true}},
		{-2588, 3, Permissions{Print: true, Annotate: true, FillForms: true, Assemble: true}},
		// 0xFFFFFFC3: bits 3-6 clear, 9-12 set.
		{-61, 2, none},
		{-61, 4, Permissions{FillForms: true, ExtractForAccessibility: true, Assemble: true}},
		// Only bits 3 and 12.
		{0x804, 2, Permissions{Print: true, PrintHighQuality: true}},
		{0x804, 3, Permissions{Print: true, PrintHighQuality: true}},
		// Only bit 3: high-quality print needs bit 12 from R3 on.
		{0x4, 2, Permissions{Print: true, PrintHighQuality: true}},
		{0x4, 3, Permissions{Print: true}},
		// Only bit 12 (bit numbering starts at 1).
		{0x800, 3, none},
		// A missing /R (0) decodes with the R3+ rules.
		{-44, 0, Permissions{Print: true, Copy: true, FillForms: true, ExtractForAccessibility: true, Assemble: true, PrintHighQuality: true}},
		{0x4, 0, Permissions{Print: true}},
	}
	for _, c := range cases {
		if got := decodePermissions(c.p, c.r); got != c.want {
			t.Errorf("decodePermissions(%d, R%d) = %+v, want %+v", c.p, c.r, got, c.want)
		}
	}
	// An unsigned /P normalizes first and decodes like its signed form.
	p, ok := normalizeP(4294963392)
	if !ok {
		t.Fatal("normalizeP(4294963392) not ok")
	}
	for _, r := range []int{2, 3} {
		if got := decodePermissions(p, r); got != none {
			t.Errorf("decodePermissions(normalizeP(4294963392), R%d) = %+v, want every permission denied", r, got)
		}
	}
}

// cfDict builds a /CF entry; an empty cfm leaves /CFM out.
func cfDict(cfm string) pdfcpu_types.Dict {
	d := pdfcpu_types.Dict{"AuthEvent": pdfcpu_types.Name("DocOpen"), "Length": pdfcpu_types.Integer(16)}
	if cfm != "" {
		d["CFM"] = pdfcpu_types.Name(cfm)
	}
	return d
}

func TestEffectiveMethods(t *testing.T) {
	stdAES := pdfcpu_types.Dict{"StdCF": cfDict("AESV2")}
	cases := []struct {
		label            string
		v                int
		dict             pdfcpu_types.Dict
		stream, str, eff string
	}{
		{"V1 is RC4", 1, pdfcpu_types.Dict{"V": pdfcpu_types.Integer(1)}, "RC4", "RC4", "RC4"},
		{"V2 is RC4", 2, pdfcpu_types.Dict{"V": pdfcpu_types.Integer(2), "Length": pdfcpu_types.Integer(128)}, "RC4", "RC4", "RC4"},
		{"V3 is RC4 whatever /CF names", 3, pdfcpu_types.Dict{"CF": stdAES, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF")}, "RC4", "RC4", "RC4"},
		{"named filters", 4, pdfcpu_types.Dict{"CF": stdAES, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF")}, "AESV2", "AESV2", "AESV2"},
		{"Identity by name", 4, pdfcpu_types.Dict{"CF": stdAES, "StmF": pdfcpu_types.Name("Identity"), "StrF": pdfcpu_types.Name("Identity")}, "Identity", "Identity", "Identity"},
		{"StmF absent", 4, pdfcpu_types.Dict{"CF": stdAES, "StrF": pdfcpu_types.Name("StdCF")}, "Identity", "AESV2", "Identity"},
		{"StmF and StrF absent", 4, pdfcpu_types.Dict{"CF": stdAES}, "Identity", "Identity", "Identity"},
		{"EFF absent falls back to StmF", 4, pdfcpu_types.Dict{"CF": stdAES, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("Identity")}, "AESV2", "Identity", "AESV2"},
		{"EFF names another filter", 4, pdfcpu_types.Dict{
			"CF":   pdfcpu_types.Dict{"StdCF": cfDict("AESV2"), "EmbCF": cfDict("V2")},
			"StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF"), "EFF": pdfcpu_types.Name("EmbCF"),
		}, "AESV2", "AESV2", "RC4"},
		{"V2 CFM is RC4", 4, pdfcpu_types.Dict{"CF": pdfcpu_types.Dict{"StdCF": cfDict("V2")}, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF")}, "RC4", "RC4", "RC4"},
		{"AESV3", 5, pdfcpu_types.Dict{"CF": pdfcpu_types.Dict{"StdCF": cfDict("AESV3")}, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF")}, "AESV3", "AESV3", "AESV3"},
		{"CFM None", 4, pdfcpu_types.Dict{"CF": pdfcpu_types.Dict{"StdCF": cfDict("None")}, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF")}, "None", "None", "None"},
		{"CFM absent", 4, pdfcpu_types.Dict{"CF": pdfcpu_types.Dict{"StdCF": cfDict("")}, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF")}, "None", "None", "None"},
		{"unlisted CFM passes through", 4, pdfcpu_types.Dict{"CF": pdfcpu_types.Dict{"StdCF": cfDict("FancyCrypt")}, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF")}, "FancyCrypt", "FancyCrypt", "FancyCrypt"},
		{"StmF not a name is unknown", 4, pdfcpu_types.Dict{"CF": stdAES, "StmF": pdfcpu_types.StringLiteral("StdCF"), "StrF": pdfcpu_types.Name("StdCF")}, "unknown", "AESV2", "unknown"},
		{"EFF not a name is unknown", 4, pdfcpu_types.Dict{"CF": stdAES, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF"), "EFF": pdfcpu_types.Integer(1)}, "AESV2", "AESV2", "unknown"},
		{"CFM not a name is unknown", 4, pdfcpu_types.Dict{"CF": pdfcpu_types.Dict{"StdCF": pdfcpu_types.Dict{"CFM": *pdfcpu_types.NewIndirectRef(99, 0)}}, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF")}, "unknown", "unknown", "unknown"},
		{"name with no /CF entry", 4, pdfcpu_types.Dict{"CF": stdAES, "StmF": pdfcpu_types.Name("Missing"), "StrF": pdfcpu_types.Name("StdCF")}, "unknown filter Missing", "AESV2", "unknown filter Missing"},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			stream, str, eff := effectiveMethods(c.dict, c.v)
			if stream != c.stream || str != c.str || eff != c.eff {
				t.Errorf("methods = %q, %q, %q; want %q, %q, %q", stream, str, eff, c.stream, c.str, c.eff)
			}
		})
	}
}

// encryptionSummaryFixture returns a file in testdata/encryption-summary,
// failing when it is missing.
func encryptionSummaryFixture(t *testing.T, name string) string {
	t.Helper()
	p := filepath.Join(testdataDir(t), "encryption-summary", name)
	if _, err := os.Stat(p); err != nil {
		t.Fatalf("fixture testdata/encryption-summary/%s is required: %v", name, err)
	}
	return p
}

// wantSummary is the expected dictionary part of a fixture's summary.
type wantSummary struct {
	object      string
	v, r        int
	length      int // 0: /Length absent
	cfm         string
	cfLength    int // with cfm: the StdCF entry's /Length
	method      string
	p           int32
	emd         bool
	permissions Permissions
}

// fixtureSummaries maps each fixture path (relative to testdata) to its
// expected summary.
func fixtureSummaries() map[string]wantSummary {
	none, all := allPerms(false), allPerms(true)
	families := map[string]wantSummary{
		"rc4-40":     {object: "6 0 R", v: 1, r: 2, method: "RC4", p: -3901, emd: true, permissions: none},
		"rc4-128":    {object: "6 0 R", v: 4, r: 4, length: 128, cfm: "V2", cfLength: 16, method: "RC4", p: -3901, emd: true, permissions: none},
		"aes-128":    {object: "6 0 R", v: 4, r: 4, length: 128, cfm: "AESV2", cfLength: 16, method: "AESV2", p: -3901, emd: true, permissions: none},
		"aes-256-r5": {object: "6 0 R", v: 5, r: 5, length: 256, cfm: "AESV3", cfLength: 32, method: "AESV3", p: -3901, emd: true, permissions: none},
		"aes-256-r6": {object: "5 0 R", v: 5, r: 6, length: 256, cfm: "AESV3", cfLength: 32, method: "AESV3", p: -4, emd: true, permissions: all},
	}
	out := map[string]wantSummary{}
	for alg, w := range families {
		for _, variant := range []string{"user-owner", "owner-only", "empty-owner"} {
			out[filepath.Join("encryption", alg+"-"+variant+".pdf")] = w
		}
	}
	out[filepath.Join("encryption", "rc4-128-r3-user-owner.pdf")] = wantSummary{object: "5 0 R", v: 2, r: 3, length: 128, method: "RC4", p: -4, emd: true, permissions: all}
	out[filepath.Join("encryption-summary", "aes-256-r6-restricted.pdf")] = wantSummary{
		object: "5 0 R", v: 5, r: 6, length: 256, cfm: "AESV3", cfLength: 32, method: "AESV3", p: -2108, emd: false,
		permissions: Permissions{Print: true, FillForms: true, ExtractForAccessibility: true, Assemble: true},
	}
	out[filepath.Join("encryption-summary", "rc4-128-r3-restricted.pdf")] = wantSummary{
		object: "5 0 R", v: 2, r: 3, length: 128, method: "RC4", p: -2588, emd: true,
		permissions: Permissions{Print: true, Annotate: true, FillForms: true, Assemble: true},
	}
	return out
}

// openingPassword is the password that opens a fixture, "" for no password.
func openingPassword(rel string) string {
	switch {
	case strings.HasSuffix(rel, "-owner-only.pdf"), strings.HasSuffix(rel, "-empty-owner.pdf"):
		return ""
	}
	return "userpw"
}

// fixtureFile returns the absolute path of a fixture given relative to testdata.
func fixtureFile(t *testing.T, rel string) string {
	t.Helper()
	dir, name := filepath.Split(rel)
	if filepath.Clean(dir) == "encryption-summary" {
		return encryptionSummaryFixture(t, name)
	}
	return encryptionFixture(t, name)
}

// summaryFor opens path with in under a fresh tab and returns its summary.
func summaryFor(t *testing.T, path string, in pwInput) (*Inspector, string, *EncryptionSummary) {
	t.Helper()
	ins := NewInspector()
	const tab = "enc"
	if _, err := openWith(ins, tab, path, in); err != nil {
		t.Fatalf("open %s with %s: %v", filepath.Base(path), in.label, err)
	}
	t.Cleanup(func() { _ = ins.Close(tab) })
	s, err := ins.GetEncryptionSummary(tab)
	if err != nil {
		t.Fatalf("GetEncryptionSummary: %v", err)
	}
	if s == nil {
		t.Fatal("GetEncryptionSummary returned nil")
	}
	return ins, tab, s
}

func inputFor(pw string) pwInput {
	if pw == "" {
		return inputNone
	}
	return pwInput{pw, true, pw}
}

func TestEncryptionSummary_Fixtures(t *testing.T) {
	for rel, w := range fixtureSummaries() {
		t.Run(rel, func(t *testing.T) {
			_, _, s := summaryFor(t, fixtureFile(t, rel), inputFor(openingPassword(rel)))
			if !s.Encrypted {
				t.Error("Encrypted = false")
			}
			if s.Object != w.object {
				t.Errorf("Object = %q, want %q", s.Object, w.object)
			}
			if s.Filter != "Standard" || s.SubFilter != "" {
				t.Errorf("Filter, SubFilter = %q, %q; want Standard and none", s.Filter, s.SubFilter)
			}
			if s.V != w.v || s.R != w.r {
				t.Errorf("V, R = %d, %d; want %d, %d", s.V, s.R, w.v, w.r)
			}
			switch {
			case w.length == 0 && s.Length != nil:
				t.Errorf("Length = %d, want absent", *s.Length)
			case w.length != 0 && (s.Length == nil || *s.Length != w.length):
				t.Errorf("Length = %v, want %d", s.Length, w.length)
			}
			if w.cfm == "" {
				if len(s.CryptFilters) != 0 || s.StmF != "" || s.StrF != "" {
					t.Errorf("CryptFilters %+v StmF %q StrF %q, want none", s.CryptFilters, s.StmF, s.StrF)
				}
			} else {
				if len(s.CryptFilters) != 1 {
					t.Fatalf("CryptFilters = %+v, want one StdCF entry", s.CryptFilters)
				}
				cf := s.CryptFilters[0]
				if cf.Name != "StdCF" || cf.CFM != w.cfm || cf.AuthEvent != "DocOpen" || cf.Length == nil || *cf.Length != w.cfLength {
					t.Errorf("crypt filter = %+v (length %v), want StdCF CFM %s AuthEvent DocOpen Length %d", cf, cf.Length, w.cfm, w.cfLength)
				}
				if s.StmF != "StdCF" || s.StrF != "StdCF" {
					t.Errorf("StmF, StrF = %q, %q; want StdCF", s.StmF, s.StrF)
				}
			}
			if s.EFF != "" {
				t.Errorf("EFF = %q, want absent", s.EFF)
			}
			if s.StreamMethod != w.method || s.StringMethod != w.method || s.FileMethod != w.method {
				t.Errorf("methods = %q, %q, %q; want %s for all three", s.StreamMethod, s.StringMethod, s.FileMethod, w.method)
			}
			if s.EncryptMetadata == nil || *s.EncryptMetadata != w.emd {
				t.Errorf("EncryptMetadata = %v, want %v", s.EncryptMetadata, w.emd)
			}
			if s.P == nil || *s.P != w.p {
				t.Errorf("P = %v, want %d", s.P, w.p)
			}
			if s.Permissions == nil || *s.Permissions != w.permissions {
				t.Errorf("Permissions = %+v, want %+v", s.Permissions, w.permissions)
			}
			if s.Warning != "" {
				t.Errorf("Warning = %q, want none", s.Warning)
			}
		})
	}
}

// The summary agrees with pdfcpu's own reading of the dictionary.
func TestEncryptionSummary_MatchesPdfcpuEnc(t *testing.T) {
	for rel := range fixtureSummaries() {
		t.Run(rel, func(t *testing.T) {
			ins, tab, s := summaryFor(t, fixtureFile(t, rel), inputFor(openingPassword(rel)))
			doc, err := ins.GetDocument(tab)
			if err != nil {
				t.Fatal(err)
			}
			e := doc.PDFContext.XRefTable.E
			if e == nil {
				t.Fatal("XRefTable.E is nil on an encrypted file")
			}
			if s.V != e.V || s.R != e.R {
				t.Errorf("V, R = %d, %d; pdfcpu read %d, %d", s.V, s.R, e.V, e.R)
			}
			if s.P == nil || int(*s.P) != e.P {
				t.Errorf("P = %v; pdfcpu read %d", s.P, e.P)
			}
			if s.EncryptMetadata == nil || *s.EncryptMetadata != e.Emd {
				t.Errorf("EncryptMetadata = %v; pdfcpu read %v", s.EncryptMetadata, e.Emd)
			}
		})
	}
}

type roleFixture struct {
	rel      string
	outcomes map[pwInput]outcome
}

// roleFixtures pairs every fixture with its outcome table from the password
// open tests.
func roleFixtures() []roleFixture {
	var out []roleFixture
	for _, f := range encryptionMatrix() {
		out = append(out, roleFixture{filepath.Join("encryption", f.name), f.outcomes})
	}
	for _, name := range []string{"aes-256-r6-restricted.pdf", "rc4-128-r3-restricted.pdf"} {
		out = append(out, roleFixture{filepath.Join("encryption-summary", name), userOwnerOutcomes})
	}
	return out
}

// The role is the one the open reported, emptyPassword is true exactly for
// the empty-password opens, and the JSON carries no password and none of the
// key-derived strings.
func TestEncryptionSummary_RoleAndEmptyPassword(t *testing.T) {
	for _, f := range roleFixtures() {
		for _, in := range []pwInput{inputNone, inputUser, inputOwner, inputExplicitEmpty} {
			want := f.outcomes[in]
			if want.err != nil {
				continue
			}
			t.Run(f.rel+"/"+in.label, func(t *testing.T) {
				ins := NewInspector()
				info, err := openWith(ins, "r", fixtureFile(t, f.rel), in)
				if err != nil {
					t.Fatalf("open: %v", err)
				}
				defer func() { _ = ins.Close("r") }()
				s, err := ins.GetEncryptionSummary("r")
				if err != nil {
					t.Fatalf("GetEncryptionSummary: %v", err)
				}
				if s.AuthenticatedAs != want.role || s.AuthenticatedAs != info.AuthenticatedAs {
					t.Errorf("AuthenticatedAs = %q, want %q (the open reported %q)", s.AuthenticatedAs, want.role, info.AuthenticatedAs)
				}
				wantEmpty := !in.supplied || in.value == ""
				if s.EmptyPassword == nil || *s.EmptyPassword != wantEmpty {
					t.Errorf("EmptyPassword = %v, want %v", s.EmptyPassword, wantEmpty)
				}

				b, err := json.Marshal(s)
				if err != nil {
					t.Fatal(err)
				}
				var keys map[string]json.RawMessage
				if err := json.Unmarshal(b, &keys); err != nil {
					t.Fatal(err)
				}
				for _, k := range []string{"encryptMetadata", "emptyPassword", "p", "permissions"} {
					if _, ok := keys[k]; !ok {
						t.Errorf("JSON has no %q key: %s", k, b)
					}
				}
				for _, pw := range []string{"userpw", "ownerpw"} {
					if strings.Contains(string(b), pw) {
						t.Errorf("JSON carries the password %q: %s", pw, b)
					}
				}
				doc, err := ins.GetDocument("r")
				if err != nil {
					t.Fatal(err)
				}
				e := doc.PDFContext.XRefTable.E
				for label, raw := range map[string][]byte{"O": e.O, "U": e.U, "OE": e.OE, "UE": e.UE, "Perms": e.Perms} {
					if len(raw) == 0 {
						continue
					}
					for _, form := range []string{string(raw), hex.EncodeToString(raw), strings.ToUpper(hex.EncodeToString(raw)), base64.StdEncoding.EncodeToString(raw)} {
						if strings.Contains(string(b), form) {
							t.Errorf("JSON carries the /%s string", label)
						}
					}
				}
			})
		}
	}
}

func TestEncryptionSummary_FalseValuesStayInTheJSON(t *testing.T) {
	_, _, s := summaryFor(t, encryptionSummaryFixture(t, "aes-256-r6-restricted.pdf"), inputUser)
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"encryptMetadata":false`, `"emptyPassword":false`, `"printHighQuality":false`, `"authenticatedAs":"user"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("JSON lacks %s: %s", want, b)
		}
	}
}

// A /P of 0 still prints p and every permission.
func TestEncryptionSummary_ZeroPStaysInTheJSON(t *testing.T) {
	var p int32
	perms := decodePermissions(p, 4)
	emd, empty := true, false
	b, err := json.Marshal(EncryptionSummary{Encrypted: true, P: &p, Permissions: &perms, EncryptMetadata: &emd, EmptyPassword: &empty})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"p":0`, `"print":false`, `"modify":false`, `"copy":false`, `"annotate":false`, `"fillForms":false`, `"extractForAccessibility":false`, `"assemble":false`, `"printHighQuality":false`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("JSON lacks %s: %s", want, b)
		}
	}
}

func TestEncryptionSummary_JSONKeys(t *testing.T) {
	_, _, s := summaryFor(t, encryptionFixture(t, "aes-256-r6-user-owner.pdf"), inputUser)
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(b, &top); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"encrypted", "object", "filter", "v", "r", "length", "cryptFilters", "stmF", "strF",
		"streamMethod", "stringMethod", "fileMethod", "encryptMetadata", "p", "permissions",
		"authenticatedAs", "emptyPassword",
	}
	got := slices.Sorted(func(yield func(string) bool) {
		for k := range top {
			if !yield(k) {
				return
			}
		}
	})
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("JSON keys = %v, want %v\n%s", got, want, b)
	}
	var perms map[string]bool
	if err := json.Unmarshal(top["permissions"], &perms); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"print", "modify", "copy", "annotate", "fillForms", "extractForAccessibility", "assemble", "printHighQuality"} {
		if v, ok := perms[k]; !ok || !v {
			t.Errorf("permissions[%q] = %v, %v; want true", k, v, ok)
		}
	}
	if len(perms) != 8 {
		t.Errorf("permissions has %d keys, want 8: %s", len(perms), top["permissions"])
	}
	var cfs []map[string]any
	if err := json.Unmarshal(top["cryptFilters"], &cfs); err != nil {
		t.Fatal(err)
	}
	wantCF := map[string]any{"name": "StdCF", "cfm": "AESV3", "authEvent": "DocOpen", "length": float64(32)}
	if len(cfs) != 1 || !reflect.DeepEqual(cfs[0], wantCF) {
		t.Errorf("cryptFilters = %v, want [%v]", cfs, wantCF)
	}
	if string(top["object"]) != `"5 0 R"` || string(top["authenticatedAs"]) != `"user"` {
		t.Errorf("object %s authenticatedAs %s, want \"5 0 R\" and \"user\"", top["object"], top["authenticatedAs"])
	}
}

func TestEncryptionSummary_Unencrypted(t *testing.T) {
	ins := NewInspector()
	if _, err := ins.Open("plain", filepath.Join(testdataDir(t), "minimal.pdf")); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ins.Close("plain") }()
	s, err := ins.GetEncryptionSummary("plain")
	if err != nil {
		t.Fatalf("GetEncryptionSummary: %v", err)
	}
	if s == nil {
		t.Fatal("GetEncryptionSummary returned nil")
	}
	if !reflect.DeepEqual(*s, EncryptionSummary{}) {
		t.Errorf("summary = %+v, want every field zero", *s)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != `{"encrypted":false}` {
		t.Errorf("JSON = %s, want {\"encrypted\":false}", b)
	}
}

func TestEncryptionSummary_UnknownTab(t *testing.T) {
	ins := NewInspector()
	if _, err := ins.GetEncryptionSummary("missing"); err == nil {
		t.Error("GetEncryptionSummary on an unknown tab returned no error")
	}
}

// The role and credentials are read under concurrent calls without a race
// (run with -race).
func TestEncryptionSummary_ConcurrentCalls(t *testing.T) {
	ins := NewInspector()
	if _, err := ins.Open("c", encryptionFixture(t, "aes-256-r6-empty-owner.pdf")); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ins.Close("c") }()
	errs := make(chan error, 8)
	for range 8 {
		go func() {
			s, err := ins.GetEncryptionSummary("c")
			if err == nil && (s.AuthenticatedAs != roleOwner || s.EmptyPassword == nil || !*s.EmptyPassword) {
				err = fmt.Errorf("summary role %q emptyPassword %v, want owner and true", s.AuthenticatedAs, s.EmptyPassword)
			}
			errs <- err
		}()
	}
	for range 8 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

// Unreadable entries are reported in Warning and the rest of the summary is
// still filled.
func TestFillEncryptionSummary_Warnings(t *testing.T) {
	cases := []struct {
		label string
		dict  pdfcpu_types.Dict
		want  string
	}{
		{"P missing", pdfcpu_types.Dict{"V": pdfcpu_types.Integer(2), "R": pdfcpu_types.Integer(3)}, "/P is missing or not an integer"},
		{"P out of range", pdfcpu_types.Dict{"R": pdfcpu_types.Integer(3), "P": pdfcpu_types.Integer(1 << 40)}, "/P 1099511627776 is outside the 32-bit range"},
		{"EncryptMetadata not a boolean", pdfcpu_types.Dict{"R": pdfcpu_types.Integer(3), "P": pdfcpu_types.Integer(-4), "EncryptMetadata": pdfcpu_types.Name("false")}, "/EncryptMetadata is not a boolean"},
		{"CF entry not a dictionary", pdfcpu_types.Dict{
			"V": pdfcpu_types.Integer(4), "R": pdfcpu_types.Integer(4), "P": pdfcpu_types.Integer(-4),
			"CF": pdfcpu_types.Dict{"StdCF": cfDict("AESV2"), "Bad": pdfcpu_types.Integer(1)}, "StmF": pdfcpu_types.Name("StdCF"),
		}, "/CF entry Bad is not a dictionary"},
		{"CF not a dictionary", pdfcpu_types.Dict{
			"V": pdfcpu_types.Integer(4), "R": pdfcpu_types.Integer(4), "P": pdfcpu_types.Integer(-4),
			"CF": pdfcpu_types.Integer(1), "StmF": pdfcpu_types.Name("StdCF"),
		}, "/CF is not a dictionary"},
		{"Length not an integer", pdfcpu_types.Dict{
			"V": pdfcpu_types.Integer(1), "R": pdfcpu_types.Integer(2), "P": pdfcpu_types.Integer(-4), "Length": pdfcpu_types.Float(40),
		}, "/Length is not an integer"},
		{"unreferenced CF entry with wrong-type values", pdfcpu_types.Dict{
			"V": pdfcpu_types.Integer(4), "R": pdfcpu_types.Integer(4), "P": pdfcpu_types.Integer(-4),
			"CF": pdfcpu_types.Dict{
				"StdCF":  cfDict("AESV2"),
				"Unused": pdfcpu_types.Dict{"CFM": pdfcpu_types.Integer(2), "AuthEvent": pdfcpu_types.StringLiteral("DocOpen"), "Length": pdfcpu_types.Name("16")},
			},
			"StmF": pdfcpu_types.Name("StdCF"),
		}, "/CF entry Unused /CFM is not a name; /CF entry Unused /AuthEvent is not a name; /CF entry Unused /Length is not an integer"},
		{"StmF not a name below V4", pdfcpu_types.Dict{
			"V": pdfcpu_types.Integer(2), "R": pdfcpu_types.Integer(3), "P": pdfcpu_types.Integer(-4), "StmF": pdfcpu_types.Integer(1),
		}, "/StmF is not a name"},
		{"EncryptMetadata null is absent", pdfcpu_types.Dict{
			"V": pdfcpu_types.Integer(2), "R": pdfcpu_types.Integer(3), "P": pdfcpu_types.Integer(-4), "EncryptMetadata": nil,
		}, ""},
		{"empty name is a name", pdfcpu_types.Dict{
			"V": pdfcpu_types.Integer(2), "R": pdfcpu_types.Integer(3), "P": pdfcpu_types.Integer(-4), "SubFilter": pdfcpu_types.Name(""),
		}, ""},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			var s EncryptionSummary
			fillEncryptionSummary(&s, c.dict, nil)
			if s.Warning != c.want {
				t.Errorf("Warning = %q, want %q", s.Warning, c.want)
			}
			if s.EncryptMetadata == nil || !*s.EncryptMetadata {
				t.Errorf("EncryptMetadata = %v, want the default true", s.EncryptMetadata)
			}
		})
	}
}

// /CF, its entries and their /CFM reached through indirect references are
// dereferenced before the crypt filters and the effective methods are read.
func TestFillEncryptionSummary_IndirectCryptFilters(t *testing.T) {
	ctx, err := pdfcpu_render.CreateContextWithXRefTable(nil, pdfcpu_types.PaperSize["A4"])
	if err != nil {
		t.Fatalf("CreateContextWithXRefTable: %v", err)
	}
	cfm, err := ctx.IndRefForNewObject(pdfcpu_types.Name("AESV2"))
	if err != nil {
		t.Fatal(err)
	}
	entry := cfDict("")
	entry["CFM"] = *cfm
	stdCF, err := ctx.IndRefForNewObject(entry)
	if err != nil {
		t.Fatal(err)
	}
	cf, err := ctx.IndRefForNewObject(pdfcpu_types.Dict{"StdCF": *stdCF})
	if err != nil {
		t.Fatal(err)
	}
	doc := &DocumentState{PDFContext: ctx}
	enc := directDict(doc, pdfcpu_types.Dict{
		"Filter": pdfcpu_types.Name("Standard"), "V": pdfcpu_types.Integer(4), "R": pdfcpu_types.Integer(4),
		"P": pdfcpu_types.Integer(-4), "CF": *cf, "StmF": pdfcpu_types.Name("StdCF"), "StrF": pdfcpu_types.Name("StdCF"),
	})
	var s EncryptionSummary
	fillEncryptionSummary(&s, enc, doc)
	if s.Warning != "" {
		t.Errorf("Warning = %q, want none", s.Warning)
	}
	if len(s.CryptFilters) != 1 || s.CryptFilters[0].Name != "StdCF" || s.CryptFilters[0].CFM != "AESV2" {
		t.Errorf("CryptFilters = %+v, want one StdCF entry with CFM AESV2", s.CryptFilters)
	}
	if s.StreamMethod != "AESV2" || s.StringMethod != "AESV2" || s.FileMethod != "AESV2" {
		t.Errorf("methods = %q, %q, %q; want AESV2 for all three", s.StreamMethod, s.StringMethod, s.FileMethod)
	}
}

// Entries whose indirect reference resolves to nothing are named in the
// warning instead of reading as absent.
func TestFillEncryptionSummary_DanglingReferences(t *testing.T) {
	ctx, err := pdfcpu_render.CreateContextWithXRefTable(nil, pdfcpu_types.PaperSize["A4"])
	if err != nil {
		t.Fatalf("CreateContextWithXRefTable: %v", err)
	}
	doc := &DocumentState{PDFContext: ctx}
	missing := *pdfcpu_types.NewIndirectRef(99, 0)
	enc := directDict(doc, pdfcpu_types.Dict{
		"Filter": pdfcpu_types.Name("Standard"), "V": pdfcpu_types.Integer(2), "R": pdfcpu_types.Integer(3),
		"Length": missing, "P": missing,
	})
	var s EncryptionSummary
	fillEncryptionSummary(&s, enc, doc)
	want := "/Length 99 0 R does not resolve; /P 99 0 R does not resolve"
	if s.Warning != want {
		t.Errorf("Warning = %q, want %q", s.Warning, want)
	}
	if s.Length != nil || s.P != nil || s.Permissions != nil {
		t.Errorf("Length = %v, P = %v, Permissions = %v; want all nil", s.Length, s.P, s.Permissions)
	}
}

// encryptTrailerPDF returns a one-page PDF with a classic cross-reference
// table. content, when not empty, is the page's uncompressed content stream,
// and trailerExtra is appended inside the trailer dictionary.
func encryptTrailerPDF(content, trailerExtra string) []byte {
	page := "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", page}
	if content != "" {
		objs[2] = "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Contents 4 0 R >>"
		objs = append(objs, fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(content), content))
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := writeObjects(&b, objs)
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R %s /ID [<01> <01>] >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, trailerExtra, xref)
	return b.Bytes()
}

// writeObjects writes objs as objects 1..n and returns their offsets.
func writeObjects(b *bytes.Buffer, objs []string) []int {
	offsets := make([]int, len(objs))
	for i, o := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	return offsets
}

// xrefStreamPDF returns a one-page PDF whose only cross-reference section is
// an uncompressed cross-reference stream with dictExtra in its dictionary.
func xrefStreamPDF(dictExtra string) []byte {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"}
	var b bytes.Buffer
	b.WriteString("%PDF-1.5\n")
	offsets := writeObjects(&b, objs)
	xref := b.Len()
	row := func(typ byte, off int, gen uint16) []byte {
		return []byte{typ, byte(off >> 24), byte(off >> 16), byte(off >> 8), byte(off), byte(gen >> 8), byte(gen)}
	}
	var rows []byte
	rows = append(rows, row(0, 0, 0xFFFF)...)
	for _, off := range append(offsets, xref) {
		rows = append(rows, row(1, off, 0)...)
	}
	fmt.Fprintf(&b, "4 0 obj\n<< /Type /XRef /Size 5 /W [1 4 2] /Root 1 0 R %s /ID [<01> <01>] /Length %d >>\nstream\n", dictExtra, len(rows))
	b.Write(rows)
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xref)
	return b.Bytes()
}

// openBytes writes data to a temp file and opens it in ins as tabID.
func openBytes(t *testing.T, ins *Inspector, tabID string, data []byte) {
	t.Helper()
	path := filepath.Join(t.TempDir(), tabID+".pdf")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ins.Open(tabID, path); err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = ins.Close(tabID) })
}

const directEncryptDict = "<< /Filter /Standard /V 2 /R 3 /Length 128 /P -4 /O <00> /U <00> >>"

// A /Encrypt written as a direct dictionary, which pdfcpu opens without
// decrypting, is an unsupported-encryption error, not "not encrypted". It is
// found in a trailer, in a trailer reached through /Prev, under a #-escaped
// key and in a cross-reference stream dictionary.
func TestEncryptionSummary_DirectEncryptDictionary(t *testing.T) {
	base := encryptTrailerPDF("", "/Encrypt "+directEncryptDict)
	baseXref := bytes.Index(base, []byte("\nxref\n")) + 1
	catalog := "1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n"
	update := catalog + fmt.Sprintf("xref\n0 2\n0000000000 65535 f \n%010d 00000 n \ntrailer\n<< /Size 4 /Root 1 0 R /Prev %d /ID [<01> <01>] >>\nstartxref\n%d\n%%%%EOF\n", len(base), baseXref, len(base)+len(catalog))
	cases := map[string][]byte{
		"trailer":                            base,
		"older trailer":                      append(append([]byte{}, base...), update...),
		"escaped key":                        encryptTrailerPDF("", "/Encryp#74 "+directEncryptDict),
		"cross-ref stream":                   xrefStreamPDF("/Encrypt " + directEncryptDict),
		"bytes before header":                append(bytes.Repeat([]byte("x"), 200), base...),
		"padding after EOF":                  append(append([]byte{}, base...), bytes.Repeat([]byte(" "), 2048)...),
		"oldest of many incremental updates": manyUpdatesPDF(encryptTrailerPDF("", "/Encrypt "+directEncryptDict), 120),
		"older cross-ref stream, bytes before header": append(bytes.Repeat([]byte("x"), 200), xrefStreamUpdatePDF("/Encrypt "+directEncryptDict)...),
	}
	for label, data := range cases {
		t.Run(label, func(t *testing.T) {
			ins := NewInspector()
			openBytes(t, ins, "direct", data)
			s, err := ins.GetEncryptionSummary("direct")
			if !errors.Is(err, ErrUnsupportedEncryption) {
				t.Fatalf("GetEncryptionSummary = %+v, %v; want ErrUnsupportedEncryption", s, err)
			}
			if !strings.Contains(err.Error(), "direct dictionary") {
				t.Errorf("error %q does not say the /Encrypt is a direct dictionary", err)
			}
		})
	}
}

// /Encrypt bytes outside the cross-reference sections, here in a page's
// uncompressed content stream, leave an unencrypted file "not encrypted".
func TestEncryptionSummary_EncryptBytesOutsideTrailers(t *testing.T) {
	content := "BT (trailer << /Encrypt << /Filter /Standard >> >> startxref 0) Tj ET"
	for label, data := range map[string][]byte{
		"classic table":                   encryptTrailerPDF(content, ""),
		"cross-ref stream":                xrefStreamPDF(""),
		"older trailer with no startxref": olderTrailerWithoutStartxrefPDF("BT (/Encrypt << /Filter /Standard >>) Tj ET"),
		"nested /Encrypt in the trailer":  encryptTrailerPDF("", "/AppData << /Encrypt << /Note (x) >> >>"),
	} {
		t.Run(label, func(t *testing.T) {
			ins := NewInspector()
			openBytes(t, ins, "plain", data)
			s, err := ins.GetEncryptionSummary("plain")
			if err != nil {
				t.Fatalf("GetEncryptionSummary: %v", err)
			}
			if s.Encrypted {
				t.Errorf("Encrypted = true, want false")
			}
		})
	}
}

// countingZeros is an endless file of zero bytes that counts what is read.
type countingZeros struct{ read int64 }

func (c *countingZeros) ReadAt(p []byte, _ int64) (int, error) {
	clear(p)
	c.read += int64(len(p))
	return len(p), nil
}

// A cross-reference table with no trailer keyword in a huge file stops the
// search when the read budget is used up, and every later read returns
// nothing.
func TestXrefWalk_BudgetBoundsReads(t *testing.T) {
	f := &countingZeros{}
	w := &xrefWalk{f: f, size: 1 << 40, budget: xrefWalkBudget}
	if got := w.indexFrom(0, []byte("trailer")); got != -1 {
		t.Errorf("indexFrom = %d, want -1", got)
	}
	if f.read > xrefWalkBudget {
		t.Errorf("read %d bytes, want at most %d", f.read, xrefWalkBudget)
	}
	if b := w.sectionDict(0); b != nil {
		t.Errorf("sectionDict after the budget = %q, want nil", b)
	}
	if f.read > xrefWalkBudget {
		t.Errorf("read %d bytes after the budget ran out, want at most %d", f.read, xrefWalkBudget)
	}
}

// olderTrailerWithoutStartxrefPDF returns an unencrypted PDF whose first
// section's trailer has no startxref after it, followed by an incremental
// update that adds an uncompressed stream holding content.
func olderTrailerWithoutStartxrefPDF(content string) []byte {
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := writeObjects(&b, objs)
	baseXref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	b.WriteString("trailer\n<< /Size 4 /Root 1 0 R /ID [<01> <01>] >>\n")
	obj4 := b.Len()
	fmt.Fprintf(&b, "4 0 obj\n<< /Length %d >>\nstream\n%s\nendstream\nendobj\n", len(content), content)
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 1\n0000000000 65535 f \n4 1\n%010d 00000 n \n", obj4)
	fmt.Fprintf(&b, "trailer\n<< /Size 5 /Root 1 0 R /Prev %d /ID [<01> <01>] >>\nstartxref\n%d\n%%%%EOF\n", baseXref, xref)
	return b.Bytes()
}

func TestClosedDict(t *testing.T) {
	cases := []struct {
		label, in, want string
	}{
		{"nested dictionary contents blanked", "x << /A << /B 1 >> /C 2 >> rest", "<< /A <<      >> /C 2 >>"},
		{"deeper nesting blanked", "<< /A << /Encrypt << /N 1 >> >> /P -4 >>", "<< /A <<                     >> /P -4 >>"},
		{"literal string with >> and a key", "<< /A (>> /Encrypt <<) /B 1 >> rest", "<< /A                  /B 1 >>"},
		{"escaped parenthesis", `<< /A (a\) >>) /B 1 >> rest`, "<< /A          /B 1 >>"},
		{"nested parentheses", "<< /A (a (b) >>) /B 1 >> rest", "<< /A            /B 1 >>"},
		{"hex string", "<< /ID [<0a3e> <01>] >> rest", "<< /ID [           ] >>"},
		{"comment", "<< /A 1 % >> /Encrypt <<\n/B 2 >> rest", "<< /A 1                 \n/B 2 >>"},
		{"unclosed", "<< /A << /B 1 >>", ""},
		{"no dictionary", "/A 1", ""},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			if got := string(closedDict([]byte(c.in))); got != c.want {
				t.Errorf("closedDict(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

// xrefStreamUpdatePDF returns xrefStreamPDF(baseExtra) followed by an
// incremental update whose cross-reference stream reaches the first one
// through /Prev.
func xrefStreamUpdatePDF(baseExtra string) []byte {
	base := xrefStreamPDF(baseExtra)
	baseXref := bytes.Index(base, []byte("\n4 0 obj")) + 1
	var b bytes.Buffer
	b.Write(base)
	xref := b.Len()
	row := []byte{1, byte(xref >> 24), byte(xref >> 16), byte(xref >> 8), byte(xref), 0, 0}
	fmt.Fprintf(&b, "5 0 obj\n<< /Type /XRef /Size 6 /Index [5 1] /W [1 4 2] /Root 1 0 R /Prev %d /ID [<01> <01>] /Length %d >>\nstream\n", baseXref, len(row))
	b.Write(row)
	fmt.Fprintf(&b, "\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", xref)
	return b.Bytes()
}

// shiftStartxref returns data with the last startxref offset increased by d.
func shiftStartxref(data []byte, d int) []byte {
	i := bytes.LastIndex(data, []byte("startxref\n")) + len("startxref\n")
	j := i + bytes.IndexByte(data[i:], '\n')
	var off int
	_, _ = fmt.Sscanf(string(data[i:j]), "%d", &off)
	out := append([]byte{}, data[:i]...)
	out = fmt.Appendf(out, "%d", off+d)
	return append(out, data[j:]...)
}

// A file whose cross-reference chain is broken (startxref a few bytes off)
// reports "not encrypted": trailers are found only through the chain, so
// /Encrypt bytes in a stream are never taken for a trailer, and a direct
// /Encrypt in such a file goes unreported.
func TestEncryptionSummary_BrokenChainReportsNotEncrypted(t *testing.T) {
	content := "BT (trailer << /Encrypt << /Filter /Standard >> >> startxref 0) Tj ET"
	files := map[string][]byte{
		"encrypt bytes in a stream": encryptTrailerPDF(content, ""),
		"direct encrypt":            encryptTrailerPDF("", "/Encrypt "+directEncryptDict),
	}
	for label, data := range files {
		for _, d := range []int{3, -3} {
			t.Run(fmt.Sprintf("%s, startxref %+d", label, d), func(t *testing.T) {
				ins := NewInspector()
				openBytes(t, ins, "plain", shiftStartxref(data, d))
				s, err := ins.GetEncryptionSummary("plain")
				if err != nil || s.Encrypted {
					t.Errorf("summary %+v, err %v; want not encrypted", s, err)
				}
			})
		}
	}
}

// manyUpdatesPDF appends n incremental updates to base, each rewriting the
// catalog and chained to the previous section through /Prev.
func manyUpdatesPDF(base []byte, n int) []byte {
	var b bytes.Buffer
	b.Write(base)
	prev := bytes.Index(base, []byte("\nxref\n")) + 1
	for range n {
		obj := b.Len()
		b.WriteString("1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n")
		xref := b.Len()
		fmt.Fprintf(&b, "xref\n0 2\n0000000000 65535 f \n%010d 00000 n \ntrailer\n<< /Size 4 /Root 1 0 R /Prev %d /ID [<01> <01>] >>\nstartxref\n%d\n%%%%EOF\n", obj, prev, xref)
		prev = xref
	}
	return b.Bytes()
}

// A file saved over since the open returns ErrFileChanged instead of
// reporting "not encrypted".
func TestEncryptionSummary_FileChangedSinceOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "changed.pdf")
	data := encryptTrailerPDF("", "")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	ins := NewInspector()
	if _, err := ins.Open("changed", path); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer func() { _ = ins.Close("changed") }()
	if err := os.WriteFile(path, append(data, "% appended\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err := ins.GetEncryptionSummary("changed"); !errors.Is(err, ErrFileChanged) {
		t.Errorf("GetEncryptionSummary = %+v, %v; want ErrFileChanged", s, err)
	}
}

// A /CF, or a /CF entry, whose reference points at no object is named as not
// resolving, like every other entry.
func TestFillEncryptionSummary_DanglingCryptFilters(t *testing.T) {
	ctx, err := pdfcpu_render.CreateContextWithXRefTable(nil, pdfcpu_types.PaperSize["A4"])
	if err != nil {
		t.Fatalf("CreateContextWithXRefTable: %v", err)
	}
	doc := &DocumentState{PDFContext: ctx}
	cases := []struct {
		label string
		cf    pdfcpu_types.Object
		want  string
	}{
		{"CF", *pdfcpu_types.NewIndirectRef(99, 0), "/CF 99 0 R does not resolve"},
		{"CF entry", pdfcpu_types.Dict{"StdCF": *pdfcpu_types.NewIndirectRef(98, 0)}, "/CF entry StdCF 98 0 R does not resolve"},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			enc := directDict(doc, pdfcpu_types.Dict{
				"Filter": pdfcpu_types.Name("Standard"), "V": pdfcpu_types.Integer(4), "R": pdfcpu_types.Integer(4),
				"P": pdfcpu_types.Integer(-4), "CF": c.cf, "StmF": pdfcpu_types.Name("StdCF"),
			})
			var s EncryptionSummary
			fillEncryptionSummary(&s, enc, doc)
			if s.Warning != c.want {
				t.Errorf("Warning = %q, want %q", s.Warning, c.want)
			}
		})
	}
}

// Reading the trailer of a classic section whose trailer keyword is in the
// first window costs that window and the dictionary window, not a
// megabyte-sized search, so long update chains fit in the budget.
func TestXrefWalk_SectionDictReadsLittle(t *testing.T) {
	section := "xref\n0 1\n0000000000 65535 f \ntrailer\n<< /Size 1 /Prev 0 >>\nstartxref\n0\n%%EOF\n"
	data := append([]byte(section), bytes.Repeat([]byte("% padding\n"), 300_000)...)
	w := &xrefWalk{f: bytes.NewReader(data), size: int64(len(data)), budget: xrefWalkBudget}
	if dict := w.sectionDict(0); !bytes.Contains(dict, []byte("/Prev 0")) {
		t.Fatalf("sectionDict = %q, want the trailer dictionary", dict)
	}
	if used := xrefWalkBudget - w.budget; used > 2*sectionDictWindow {
		t.Errorf("read %d bytes, want at most %d", used, 2*sectionDictWindow)
	}
}
