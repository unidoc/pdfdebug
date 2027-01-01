package pdfcore

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	pdfcpu_render "github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// openNamesFixture opens testdata/pdf-names/invalid-utf8-names.pdf in a new
// tab and returns the inspector and tab ID.
func openNamesFixture(t *testing.T) (*Inspector, string) {
	t.Helper()
	ins := NewInspector()
	const tab = "names"
	if _, err := ins.Open(tab, filepath.Join(testdataDir(t), "pdf-names", "invalid-utf8-names.pdf")); err != nil {
		t.Fatalf("open pdf-names/invalid-utf8-names.pdf: %v", err)
	}
	t.Cleanup(func() { _ = ins.Close(tab) })
	return ins, tab
}

// childByRawKey returns the child whose RawKey is rawKey, or fails.
func childByRawKey(t *testing.T, nodes []*TreeNode, rawKey string) *TreeNode {
	t.Helper()
	for _, n := range nodes {
		if n.RawKey == rawKey {
			return n
		}
	}
	keys := make([]string, len(nodes))
	for i, n := range nodes {
		keys[i] = n.RawKey
	}
	t.Fatalf("no child with rawKey %q among %q", rawKey, keys)
	return nil
}

// jsonRoundTrip returns s after encoding/json marshals and unmarshals it, as
// a node ID does on its way to the frontend and back.
func jsonRoundTrip(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var out string
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// scalarDisplay opens id with GetObjectDetail and returns its scalar display.
func scalarDisplay(t *testing.T, ins *Inspector, tab, id string) string {
	t.Helper()
	d, err := ins.GetObjectDetail(tab, id)
	if err != nil {
		t.Fatalf("GetObjectDetail(%q): %v", id, err)
	}
	if d.ScalarValue == nil {
		t.Fatalf("GetObjectDetail(%q) has no scalar value: %+v", id, d)
	}
	return d.ScalarValue.Display
}

func TestScalarRaw_NameRendering(t *testing.T) {
	cases := []struct {
		in   pdfcpu_types.Object
		want string
	}{
		{pdfcpu_types.Name("Val\xff"), "/Val#ff"},
		{pdfcpu_types.Name("A#c2"), "/A#23c2"},
		{pdfcpu_types.Name("Caf\xc3\xa9"), "/Caf\xc3\xa9"},
		{pdfcpu_types.Name("Na#me x"), "/Na#me x"},
		{pdfcpu_types.Name("Foo#Bar"), "/Foo#23Bar"},
		{pdfcpu_types.StringLiteral("\xff"), "28FF29"},
		{pdfcpu_types.HexLiteral("\xff"), "3CFF3E"},
	}
	for _, c := range cases {
		if got := scalarRaw(c.in); got != c.want {
			t.Errorf("scalarRaw(%#v) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNameEscaping_TreeIDsAndRawKeys(t *testing.T) {
	ins, tab := openNamesFixture(t)
	root, err := ins.GetChildren(tab, "root")
	if err != nil {
		t.Fatalf("GetChildren(root): %v", err)
	}
	key := childByRawKey(t, root, "/Key#c2")
	if key.ID != "dict:root:Key#c2" || key.Label != "Key#c2" || key.Value != "/Val#ff" {
		t.Errorf("/Key#c2 node = id %q label %q value %q, want dict:root:Key#c2, Key#c2, /Val#ff", key.ID, key.Label, key.Value)
	}
	k := childByRawKey(t, root, "/K#28#23#20#2f#c3#a9#ff~")
	if k.ID != "dict:root:K#28#23#20#2f#c3#a9#ff~" {
		t.Errorf("canonical-form key id = %q", k.ID)
	}
	for _, raw := range []string{"/Caf\xc3\xa9", "/Hash", "/Dups"} {
		n := childByRawKey(t, root, raw)
		if want := "dict:root:" + raw[1:]; n.ID != want {
			t.Errorf("valid key %q id = %q, want %q", raw, n.ID, want)
		}
	}
	if v := childByRawKey(t, root, "/Caf\xc3\xa9").Value; v != "/Na#me x" {
		t.Errorf("/Caf\\xc3\\xa9 value = %q, want /Na#me x", v)
	}
}

func TestNameEscaping_EscapedIDsResolve(t *testing.T) {
	ins, tab := openNamesFixture(t)
	if got := scalarDisplay(t, ins, tab, jsonRoundTrip(t, "dict:root:Key#c2")); got != "/Val#ff" {
		t.Errorf("dict:root:Key#c2 display = %q, want /Val#ff", got)
	}
	if got := scalarDisplay(t, ins, tab, "dict:root:K#28#23#20#2f#c3#a9#ff~"); got != "1" {
		t.Errorf("canonical-form key display = %q, want 1", got)
	}
	if got := scalarDisplay(t, ins, tab, "dict:root:Caf\xc3\xa9"); got != "/Na#me x" {
		t.Errorf("valid key display = %q, want /Na#me x", got)
	}
}

func TestNameEscaping_DupKeysGetTheirOwnIDs(t *testing.T) {
	ins, tab := openNamesFixture(t)
	kids, err := ins.GetChildren(tab, "dict:root:Dups")
	if err != nil {
		t.Fatalf("GetChildren(dict:root:Dups): %v", err)
	}
	want := map[string]string{"dict:dict:root:Dups:Dup#c2": "1", "dict:dict:root:Dups:Dup#c3": "2"}
	if len(kids) != 2 || kids[0].ID == kids[1].ID {
		t.Fatalf("Dups children = %d with ids %v, want two distinct ids", len(kids), nodeIDs(kids))
	}
	for _, n := range kids {
		v, ok := want[n.ID]
		if !ok {
			t.Errorf("unexpected Dups child id %q (rawKey %q)", n.ID, n.RawKey)
			continue
		}
		if got := scalarDisplay(t, ins, tab, jsonRoundTrip(t, n.ID)); got != v {
			t.Errorf("%q display = %q, want %q", n.ID, got, v)
		}
	}
}

func TestNameEscaping_HashKeysGetDistinctIDs(t *testing.T) {
	ins, tab := openNamesFixture(t)
	kids, err := ins.GetChildren(tab, "dict:root:Hash")
	if err != nil {
		t.Fatalf("GetChildren(dict:root:Hash): %v", err)
	}
	want := map[string]string{"A#23c2": "1", "A#c2": "2", "Foo#23Bar": "3", "Color #2312": "4"}
	got := map[string]string{}
	for _, n := range kids {
		seg := strings.TrimPrefix(n.ID, "dict:dict:root:Hash:")
		if "/"+seg != n.RawKey {
			t.Errorf("child id %q and rawKey %q disagree", n.ID, n.RawKey)
		}
		got[seg] = scalarDisplay(t, ins, tab, jsonRoundTrip(t, n.ID))
	}
	if len(got) != len(want) {
		t.Fatalf("Hash children segments = %v, want %v", got, want)
	}
	for seg, v := range want {
		if got[seg] != v {
			t.Errorf("segment %q value = %q, want %q (all: %v)", seg, got[seg], v, got)
		}
	}
}

func nodeIDs(nodes []*TreeNode) []string {
	out := make([]string, len(nodes))
	for i, n := range nodes {
		out[i] = n.ID
	}
	return out
}

func TestNameEscaping_EveryTreeIDResolvesAfterJSON(t *testing.T) {
	ins, tab := openNamesFixture(t)
	type item struct {
		id    string
		depth int
	}
	queue := []item{{"root", 0}}
	seen := map[string]bool{}
	for len(queue) > 0 {
		it := queue[0]
		queue = queue[1:]
		kids, err := ins.GetChildren(tab, it.id)
		if err != nil {
			t.Errorf("GetChildren(%q): %v", it.id, err)
			continue
		}
		for _, n := range kids {
			id := jsonRoundTrip(t, n.ID)
			if seen[id] {
				continue
			}
			seen[id] = true
			if _, err := ins.GetObjectDetail(tab, id); err != nil {
				t.Errorf("GetObjectDetail(%q) after a JSON round trip: %v", id, err)
				continue
			}
			if n.HasChildren && it.depth < 8 {
				queue = append(queue, item{id, it.depth + 1})
			}
		}
	}
}

func TestNameEscaping_ObjectDetailKeys(t *testing.T) {
	ins, tab := openNamesFixture(t)
	d, err := ins.GetObjectDetail(tab, "obj:0:1")
	if err != nil {
		t.Fatalf("GetObjectDetail(obj:0:1): %v", err)
	}
	props := map[string]ValueEntry{}
	for _, p := range d.Properties {
		props[p.Key] = p.Value
	}
	if v, ok := props["/Key#c2"]; !ok || v.Display != "/Val#ff" || v.Raw != "/Val#ff" {
		t.Errorf("/Key#c2 = %+v (present %v), want display and raw /Val#ff", v, ok)
	}
	if _, ok := props["/K#28#23#20#2f#c3#a9#ff~"]; !ok {
		t.Errorf("no /K#28#23#20#2f#c3#a9#ff~ property among %v", propKeys(props))
	}
	if v := props["/Caf\xc3\xa9"]; v.Display != "/Na#me x" || v.Raw != "/Na#me x" {
		t.Errorf("/Caf\\xc3\\xa9 = %+v, want /Na#me x", v)
	}
	if v := props["/Foo#23Bar"]; v.Display != "/Foo#23Bar" {
		t.Errorf("/Foo#23Bar = %+v, want /Foo#23Bar", v)
	}

	d, err = ins.GetObjectDetail(tab, "obj:0:10")
	if err != nil {
		t.Fatalf("GetObjectDetail(obj:0:10): %v", err)
	}
	props = map[string]ValueEntry{}
	for _, p := range d.Properties {
		props[p.Key] = p.Value
	}
	for key, want := range map[string]string{"/Type": "/Odd#c2", "/Subtype": "/Sub#ff", "/Coll": "/A#23c2"} {
		if props[key].Display != want {
			t.Errorf("%s display = %q, want %q", key, props[key].Display, want)
		}
	}
	if _, ok := props["/K#c2"]; !ok {
		t.Errorf("no /K#c2 property among %v", propKeys(props))
	}
}

func propKeys(m map[string]ValueEntry) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestNameEscaping_Structure(t *testing.T) {
	ins, tab := openNamesFixture(t)
	r, err := ins.GetStructure(tab)
	if err != nil {
		t.Fatalf("GetStructure: %v", err)
	}
	if len(r.RoleMap) != 1 || r.RoleMap[0].From != "Rectangle#c2" || r.RoleMap[0].To != "Figure" {
		t.Errorf("RoleMap = %+v, want Rectangle#c2 -> Figure", r.RoleMap)
	}
	if len(r.Elements) != 1 || r.Elements[0].Element == nil {
		t.Fatalf("Elements = %+v, want one element", r.Elements)
	}
	if e := r.Elements[0].Element; e.S != "Rectangle#c2" || e.MappedS != "Figure" {
		t.Errorf("element s %q mappedS %q, want Rectangle#c2 and Figure", e.S, e.MappedS)
	}
	if len(r.Pages) != 1 || len(r.Pages[0].ParentTree) != 1 || len(r.Pages[0].Alignment) != 1 {
		t.Fatalf("page 1 ParentTree/Alignment shape unexpected: %+v", r.Pages)
	}
	if s := r.Pages[0].ParentTree[0].S; s != "Rectangle#c2" {
		t.Errorf("parentTree s = %q, want Rectangle#c2", s)
	}
	if s := r.Pages[0].Alignment[0].ParentTreeS; s != "Rectangle#c2" {
		t.Errorf("alignment parentTreeS = %q, want Rectangle#c2", s)
	}
}

func TestNameEscaping_FontNames(t *testing.T) {
	ins, tab := openNamesFixture(t)
	f, err := ins.GetFontDetail(tab, "obj:0:7")
	if err != nil {
		t.Fatalf("GetFontDetail(obj:0:7): %v", err)
	}
	if f.BaseFont != "/Helv#c2tica" || f.EncodingName != "/Win#c2Ansi" {
		t.Errorf("baseFont %q encodingName %q, want /Helv#c2tica and /Win#c2Ansi", f.BaseFont, f.EncodingName)
	}
	f, err = ins.GetFontDetail(tab, "obj:0:9")
	if err != nil {
		t.Fatalf("GetFontDetail(obj:0:9): %v", err)
	}
	if len(f.Differences) != 1 || strings.TrimPrefix(f.Differences[0].GlyphName, "/") != "a#c2" {
		t.Errorf("differences = %+v, want one glyph a#c2", f.Differences)
	}
}

// handDict returns a document whose catalog holds /Hand with the valid key
// A#c2, a valid key whose bytes are A#23c2, and the invalid key A\xc2.
func handDict(t *testing.T) (*DocumentState, pdfcpu_types.Dict) {
	t.Helper()
	ctx, err := pdfcpu_render.CreateContextWithXRefTable(nil, pdfcpu_types.PaperSize["A4"])
	if err != nil {
		t.Fatalf("CreateContextWithXRefTable: %v", err)
	}
	doc := &DocumentState{PDFContext: ctx}
	cat, err := ctx.Catalog()
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	hand := pdfcpu_types.Dict{
		"A#c2":   pdfcpu_types.Integer(1),
		"A#23c2": pdfcpu_types.Integer(2),
		"A\xc2":  pdfcpu_types.Integer(3),
	}
	cat["Hand"] = hand
	return doc, hand
}

func TestNameEscaping_HandBuiltHashDictIDs(t *testing.T) {
	doc, hand := handDict(t)
	kids := buildDictChildren(doc, "dict:root:Hand", hand)
	want := map[string]int{"A#23c2": 1, "A#2323c2": 2, "A#c2": 3}
	got := map[string]bool{}
	for _, n := range kids {
		seg := strings.TrimPrefix(n.ID, "dict:dict:root:Hand:")
		got[seg] = true
		v, ok := want[seg]
		if !ok {
			t.Errorf("unexpected segment %q (rawKey %q)", seg, n.RawKey)
			continue
		}
		if n.RawKey != "/"+seg {
			t.Errorf("rawKey %q, want /%s", n.RawKey, seg)
		}
		obj, err := resolveNodeObject(doc, jsonRoundTrip(t, n.ID))
		if err != nil {
			t.Errorf("resolve %q: %v", n.ID, err)
			continue
		}
		if obj != pdfcpu_types.Integer(v) {
			t.Errorf("%q resolves to %v, want %d", n.ID, obj, v)
		}
	}
	if len(got) != 3 {
		t.Errorf("segments = %v, want three distinct", got)
	}
}

func TestNameEscaping_RawByteSegmentStillResolves(t *testing.T) {
	doc, _ := handDict(t)
	obj, err := resolveNodeObject(doc, "dict:dict:root:Hand:A\xc2")
	if err != nil {
		t.Fatalf("resolve raw-byte segment: %v", err)
	}
	if obj != pdfcpu_types.Integer(3) {
		t.Errorf("raw-byte segment resolves to %v, want 3", obj)
	}
}

func TestNameEscaping_DiffComparesRawAndDisplaysEscaped(t *testing.T) {
	valid, invalid := pdfcpu_types.Name("A#c2"), pdfcpu_types.Name("A\xc2")
	if diffCompare(valid) == diffCompare(invalid) {
		t.Errorf("diffCompare(A#c2) == diffCompare(A\\xc2) == %q", diffCompare(valid))
	}
	if diffCompare(pdfcpu_types.Name("Sub\xff")) == diffCompare(pdfcpu_types.Name("Sub\xfe")) {
		t.Error("diffCompare does not tell Sub\\xff from Sub\\xfe")
	}
	if got := diffSummarize(valid, false); got != "/A#23c2" {
		t.Errorf("diffSummarize(A#c2) = %q, want /A#23c2", got)
	}
	if got := diffSummarize(invalid, false); got != "/A#c2" {
		t.Errorf("diffSummarize(A\\xc2) = %q, want /A#c2", got)
	}
	if got := diffSummarize(pdfcpu_types.Dict{"In\xff": pdfcpu_types.Integer(1)}, false); got != "<< /In#ff 1 >>" {
		t.Errorf("diffSummarize(<< /In\\xff 1 >>) = %q, want << /In#ff 1 >>", got)
	}
	a := pdfcpu_types.Dict{"K\xc2": pdfcpu_types.Integer(1)}
	b := pdfcpu_types.Dict{"K\xc3": pdfcpu_types.Integer(1)}
	if diffCompare(a) == diffCompare(b) {
		t.Error("diffCompare does not tell dict key K\\xc2 from K\\xc3")
	}
	c := pdfcpu_types.Dict{"A#c2": pdfcpu_types.Integer(1)}
	d := pdfcpu_types.Dict{"A\xc2": pdfcpu_types.Integer(1)}
	if diffCompare(c) == diffCompare(d) {
		t.Error("diffCompare does not tell dict key A#c2 from A\\xc2")
	}
}

func TestNameEscaping_DiffCompareKeepsNameTokenBoundaries(t *testing.T) {
	oneKey := pdfcpu_types.Dict{"a 1 /b": pdfcpu_types.Integer(2)}
	twoKeys := pdfcpu_types.Dict{"a": pdfcpu_types.Integer(1), "b": pdfcpu_types.Integer(2)}
	if diffCompare(oneKey) == diffCompare(twoKeys) {
		t.Errorf("diffCompare(<< /a#201#20#2fb 2 >>) == diffCompare(<< /a 1 /b 2 >>) == %q", diffCompare(oneKey))
	}
	oneName := pdfcpu_types.Array{pdfcpu_types.Name("a /b")}
	twoNames := pdfcpu_types.Array{pdfcpu_types.Name("a"), pdfcpu_types.Name("b")}
	if diffCompare(oneName) == diffCompare(twoNames) {
		t.Errorf("diffCompare([/a#20#2fb]) == diffCompare([/a /b]) == %q", diffCompare(oneName))
	}
	if got := diffSummarize(oneKey, false); got != "<< /a 1 /b 2 >>" {
		t.Errorf("diffSummarize(<< /a#201#20#2fb 2 >>) = %q, want the displayed form unchanged", got)
	}
}

func TestNameEscaping_EncryptionCryptFilterReadThroughRawName(t *testing.T) {
	enc := pdfcpu_types.Dict{
		"Filter": pdfcpu_types.Name("Standard"), "V": pdfcpu_types.Integer(4), "R": pdfcpu_types.Integer(4),
		"P": pdfcpu_types.Integer(-4),
		"CF": pdfcpu_types.Dict{
			"Std\xc2CF": pdfcpu_types.Dict{"CFM": pdfcpu_types.Name("AESV2"), "Length": pdfcpu_types.Integer(16)},
		},
		"StmF": pdfcpu_types.Name("Std\xc2CF"),
		"StrF": pdfcpu_types.Name("Std\xc2CF"),
	}
	var s EncryptionSummary
	fillEncryptionSummary(&s, enc, nil)
	if s.StmF != "Std#c2CF" || s.StrF != "Std#c2CF" {
		t.Errorf("stmF %q strF %q, want Std#c2CF", s.StmF, s.StrF)
	}
	if len(s.CryptFilters) != 1 || s.CryptFilters[0].Name != "Std#c2CF" || s.CryptFilters[0].CFM != "AESV2" {
		t.Errorf("cryptFilters = %+v, want one Std#c2CF entry with cfm AESV2", s.CryptFilters)
	}
	if s.StreamMethod != "AESV2" || s.StringMethod != "AESV2" {
		t.Errorf("stream method %q string method %q, want AESV2 read from the /CF entry", s.StreamMethod, s.StringMethod)
	}
	if s.Warning != "" {
		t.Errorf("warning = %q, want none", s.Warning)
	}
}

func TestNameEscaping_SignatureSubFilter(t *testing.T) {
	doc, _ := handDict(t)
	field := pdfcpu_types.Dict{
		"FT": pdfcpu_types.Name("Sig"),
		"V":  pdfcpu_types.Dict{"Type": pdfcpu_types.Name("Sig"), "SubFilter": pdfcpu_types.Name("adbe\xc2x")},
	}
	f := buildSignatureField(doc, &sigWalk{}, field, "Sig1", "", nil)
	if f.SubFilter != "adbe#c2x" {
		t.Errorf("subFilter = %q, want adbe#c2x", f.SubFilter)
	}
}

func TestNameEscaping_PageResourceNamesOutsideTheFixture(t *testing.T) {
	doc, _ := handDict(t)
	if got := classifySMask(doc, pdfcpu_types.Name("No\xc2ne")); got != "No#c2ne" {
		t.Errorf("classifySMask(name) = %v, want No#c2ne", got)
	}
	sm, ok := classifySMask(doc, pdfcpu_types.Dict{"S": pdfcpu_types.Name("Lum\xc2")}).(*SMaskDescriptor)
	if !ok || sm.S != "Lum#c2" {
		t.Errorf("classifySMask(dict) = %+v, want S Lum#c2", sm)
	}
	g := classifyGroup(doc, pdfcpu_types.Dict{"S": pdfcpu_types.Name("Trans\xc2"), "CS": pdfcpu_types.Name("Dev\xc2")})
	if g == nil || g.S != "Trans#c2" || g.CS != "Dev#c2" {
		t.Errorf("classifyGroup = %+v, want S Trans#c2 and CS Dev#c2", g)
	}
	if bm := blendModeName(pdfcpu_types.Array{pdfcpu_types.Name("M\xff")}); bm != "M#ff" {
		t.Errorf("blendModeName(array) = %q, want M#ff", bm)
	}
	if p := classifyPattern(doc, "P\xc2", nil); p.Name != "P#c2" {
		t.Errorf("pattern name = %q, want P#c2", p.Name)
	}
	if s := classifyShading(doc, "Sh\xc2", nil); s.Name != "Sh#c2" {
		t.Errorf("shading name = %q, want Sh#c2", s.Name)
	}
	if l := typeValueLabel(pdfcpu_types.Name("Pa\xc2ge")); l != "/Pa#c2ge" {
		t.Errorf("typeValueLabel = %q, want /Pa#c2ge", l)
	}
	if e := encodingSummaryForDict(doc, pdfcpu_types.Dict{"Encoding": pdfcpu_types.Name("Win\xc2")}); e != "/Win#c2" {
		t.Errorf("roster encoding = %q, want /Win#c2", e)
	}
	if m := resolveCIDToGIDMap(doc, pdfcpu_types.Dict{"CIDToGIDMap": pdfcpu_types.Name("Id\xc2")}); m != "Id#c2" {
		t.Errorf("CIDToGIDMap = %q, want Id#c2", m)
	}
	roster := buildFontRoster(doc, "", pdfcpu_types.Dict{"F\xff1": pdfcpu_types.Dict{"Type": pdfcpu_types.Name("Font")}})
	if len(roster.Entries) != 1 || roster.Entries[0].Name != "F#ff1" {
		t.Errorf("font roster entries = %+v, want one named F#ff1", roster.Entries)
	}
}

func TestNameEscaping_RoleMapMessages(t *testing.T) {
	w := newStructureWalker(nil)
	w.roleMap = map[string]string{"A\xc2": "B\xc2", "B\xc2": "A\xc2", "E\xff": ""}
	if msg := w.roleWalkOf("A\xc2").msg; msg != "/RoleMap cycle: A#c2 -> B#c2 -> A#c2" {
		t.Errorf("cycle message = %q", msg)
	}
	if msg := w.roleWalkOf("E\xff").msg; msg != "/RoleMap maps /E#ff to an empty name" {
		t.Errorf("empty-name message = %q", msg)
	}
}

func TestNameEscaping_NonImageSubtypeContainerPrintsNamesEscaped(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"},
		rawObj{3, "<< /Length 3 /Subtype [/Im#c2 /A#23c2] >>\nstream\nABC\nendstream"},
		rawObj{4, "<< /Length 3 /Subtype 5 >>\nstream\nABC\nendstream"},
	))
	cases := map[string]string{
		"obj:0:3": "not an image XObject (Subtype: [ /Im#c2 /A#23c2 ])",
		"obj:0:4": "not an image XObject (Subtype: 5)",
	}
	for id, want := range cases {
		r, err := ins.GetImageData(context.Background(), "raw", id)
		if err != nil {
			t.Fatalf("GetImageData(%s): %v", id, err)
		}
		if r.Error != want {
			t.Errorf("GetImageData(%s).Error = %q, want %q", id, r.Error, want)
		}
	}
}

func TestNameEscaping_StreamFilterNameInDetailAndDecodeError(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"},
		rawObj{3, "<< /Length 3 /Filter /Fl#c2ate >>\nstream\nABC\nendstream"},
	))
	r, err := ins.GetContentStream("raw", "obj:0:3")
	if err != nil {
		t.Fatalf("GetContentStream: %v", err)
	}
	if !utf8.ValidString(r.Error) || !strings.Contains(r.Error, "<Fl#c2ate>") {
		t.Errorf("decode error = %q, want valid UTF-8 naming the filter <Fl#c2ate>", r.Error)
	}
	d, err := ins.GetObjectDetail("raw", "obj:0:3")
	if err != nil {
		t.Fatalf("GetObjectDetail: %v", err)
	}
	if d.StreamInfo == nil || len(d.StreamInfo.Filters) != 1 || d.StreamInfo.Filters[0] != "Fl#c2ate" {
		t.Errorf("streamInfo = %+v, want filters [Fl#c2ate]", d.StreamInfo)
	}
}

func TestNameEscaping_EmbeddedUnmeasuredFilterNameEscaped(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"},
		rawObj{3, "<< /Type /EmbeddedFile /Length 3 /Filter /Fl#c2ate >>\nstream\nABC\nendstream"},
	))
	_, err := ins.GetEmbeddedFileBytes("raw", "obj:0:3")
	if err == nil {
		t.Fatal("GetEmbeddedFileBytes: want an error for an unknown filter")
	}
	if msg := err.Error(); !utf8.ValidString(msg) || !strings.Contains(msg, "Fl#c2ate") {
		t.Errorf("error = %q, want valid UTF-8 naming the filter Fl#c2ate", msg)
	}
}

func TestNameEscaping_StructureFaultMessages(t *testing.T) {
	r := rawStructure(t, structTreePDF("<< /Type /StructTreeRoot /RoleMap << /K#c2 7 >> /K [10 0 R 11 0 R] >>",
		rawObj{10, "<< /Type /Fo#c2 /S /P >>"},
		rawObj{11, "<< /Type /StructElem /S /Link /Pg 3 0 R /K << /Type /OBJR /Obj 12 0 R >> >>"},
		rawObj{12, "<< /Type /An#c2not /Subtype /Li#ffnk >>"},
	))
	if !problemsContain(r, "StructTreeRoot 5 0 R", "/RoleMap /K#c2 maps to an integer, not a name") {
		t.Errorf("problems = %+v, want the /RoleMap entry named K#c2", r.Problems)
	}
	if len(r.RoleMap) != 1 || r.RoleMap[0].From != "K#c2" {
		t.Errorf("roleMap = %+v, want one entry from K#c2", r.RoleMap)
	}
	if len(r.Elements) != 2 || r.Elements[0].Element == nil || r.Elements[1].Element == nil {
		t.Fatalf("root kids = %v, want two elements", kindsOf(r.Elements))
	}
	if e := r.Elements[0].Element; !strings.Contains(e.Err, "/Type /Fo#c2 is not StructElem") {
		t.Errorf("element Err = %q, want the /Type named Fo#c2", e.Err)
	}
	link := r.Elements[1].Element
	if len(link.Kids) != 1 || link.Kids[0].ObjType != "An#c2not/Li#ffnk" {
		t.Errorf("Link kids = %v, want one OBJR with objType An#c2not/Li#ffnk", kindsOf(link.Kids))
	}
}

func TestNameEscaping_PropertyListMessages(t *testing.T) {
	cases := []struct {
		name, resources, err string
	}{
		{"name not in /Properties", "", "property list /P#c2 not found in /Resources /Properties"},
		{"entry not a dictionary", "/Resources << /Properties << /P#c2 5 >> >>", "property list /P#c2 is an integer, not a dictionary"},
		{"/MCID not an integer", "/Resources << /Properties << /P#c2 << /MCID 1.5 >> >> >>", "/MCID in property list /P#c2 is a real, not an integer"},
		{"/MCID dangling", "/Resources << /Properties << /P#c2 << /MCID 99 0 R >> >> >>", "/MCID in property list /P#c2 does not resolve to an object"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := rawStructure(t, rawPDF(
				rawObj{1, rawCatalog},
				rawObj{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
				rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 20 0 R " + tc.resources + " >>"},
				rawObj{20, rawStream("/Span /P#c2 BDC EMC")},
			))
			p := mustPage(t, r, 1)
			if len(p.ContentMCIDs) != 1 || p.ContentMCIDs[0].Err != tc.err {
				t.Errorf("ContentMCIDs = %+v, want one row with error %q", p.ContentMCIDs, tc.err)
			}
		})
	}
}

// A message that quotes a name token shows a byte that is not valid UTF-8 as
// #xx.
func TestNameEscaping_NameTokenInMessages(t *testing.T) {
	cases := []struct {
		name, content, errPrefix string
	}{
		{"/MCID is a name", "/Span <</MCID /\xe9x>> BDC EMC", "/MCID /#e9x is not an integer"},
		{"property list name does not decode", "/Span /P#\xc2 BDC EMC", "property list name /P##c2 does not decode: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rows, _ := scanTokens(noProps(t), tc.content)
			if len(rows) != 1 || rows[0].MCID != -1 {
				t.Fatalf("rows = %+v, want one with MCID -1", rows)
			}
			if !strings.HasPrefix(rows[0].Err, tc.errPrefix) {
				t.Errorf("error = %q, want it to start %q", rows[0].Err, tc.errPrefix)
			}
		})
	}
}

func TestNameEscaping_PropertyListLookupTakesDecodedName(t *testing.T) {
	for content, key := range map[string]string{
		"/Span /P#23x BDC EMC": "P#x",
		"/Span /P\xc2 BDC EMC": "P\xc2",
		"/Span /P#c2 BDC EMC":  "P\xc2",
	} {
		props := func(name string) (pdfcpu_types.Object, error) {
			if name != key {
				t.Errorf("%q looks up property list %q, want %q", content, name, key)
			}
			return pdfcpu_types.Integer(4), nil
		}
		rows, _ := scanTokens(props, content)
		if len(rows) != 1 || rows[0].MCID != 4 || rows[0].Err != "" {
			t.Errorf("%q: rows = %+v, want one with MCID 4 and no error", content, rows)
		}
	}
}

// openNameTokensFixture opens testdata/pdf-names/raw-byte-name-tokens.pdf in a
// new tab and returns the inspector and tab ID.
func openNameTokensFixture(t *testing.T) (*Inspector, string) {
	t.Helper()
	ins := NewInspector()
	const tab = "tokens"
	if _, err := ins.Open(tab, filepath.Join(testdataDir(t), "pdf-names", "raw-byte-name-tokens.pdf")); err != nil {
		t.Fatalf("open pdf-names/raw-byte-name-tokens.pdf: %v", err)
	}
	t.Cleanup(func() { _ = ins.Close(tab) })
	return ins, tab
}

// nameTokensFixtureNames lists the name tokens of the fixture's content stream
// as they print, in order.
var nameTokensFixtureNames = []string{
	"/Rect#c2", "/MCID", "/Alt#c2", "/V#ff", "/Arr", "/In#fe",
	"/G#c2", "/Im#c2", "/Im#c2", "/Im#41",
	"/Span", "/P#c2", "/F#ff1",
	"/Span", "/MCID", "/#e9x",
	"/Point#c2", "/K#c2", "/V#ff",
	"/W", "/H", "/BPC", "/CS", "/Dev#c2",
}

func TestNameEscaping_ContentStreamNameTokens(t *testing.T) {
	ins, tab := openNameTokensFixture(t)
	cs, err := ins.GetContentStream(tab, "obj:0:4")
	if err != nil {
		t.Fatal(err)
	}
	if cs.Error != "" {
		t.Fatalf("Error = %q", cs.Error)
	}
	if got := nameValues(cs.Tokenized); !slices.Equal(got, nameTokensFixtureNames) {
		t.Errorf("Tokenized names = %q\nwant %q", got, nameTokensFixtureNames)
	}
	var formatted []Token
	for _, fl := range cs.Formatted {
		formatted = append(formatted, fl.Tokens...)
	}
	if got := nameValues(formatted); !slices.Equal(got, nameTokensFixtureNames) {
		t.Errorf("Formatted names = %q\nwant %q", got, nameTokensFixtureNames)
	}
}

func TestNameEscaping_ContentStreamRawKeepsBytes(t *testing.T) {
	ins, tab := openNameTokensFixture(t)
	cs, err := ins.GetContentStream(tab, "obj:0:4")
	if err != nil {
		t.Fatal(err)
	}
	page, err := ins.GetPageContentStream(tab, 1)
	if err != nil {
		t.Fatal(err)
	}
	for what, raw := range map[string]string{"GetContentStream": cs.Raw, "GetPageContentStream": page.Raw} {
		for _, want := range []string{"/G\xc2 gs", "/F\xff1 12 Tf", "/Im#c2 Do"} {
			if !strings.Contains(raw, want) {
				t.Errorf("%s Raw does not hold %q", what, want)
			}
		}
	}
}

// The marked-content rows are the same whether the structure scan reads the
// tokens from the stream cache or tokenizes the stream itself.
func TestNameEscaping_StructureOfRawByteNameTokens(t *testing.T) {
	for _, cached := range []bool{false, true} {
		ins, tab := openNameTokensFixture(t)
		if cached {
			if _, err := ins.GetContentStream(tab, "obj:0:4"); err != nil {
				t.Fatal(err)
			}
		}
		rows := mustPage(t, getStructure(t, ins, tab), 1).ContentMCIDs
		want := []struct {
			tag  string
			mcid int
			err  string
		}{{"Rect#c2", 0, ""}, {"Span", 1, ""}, {"Span", -1, "/MCID /#e9x is not an integer"}}
		if len(rows) != len(want) {
			t.Fatalf("cached %v: rows = %+v, want %d", cached, rows, len(want))
		}
		for i, w := range want {
			if rows[i].Tag != w.tag || rows[i].MCID != w.mcid || rows[i].Err != w.err || rows[i].Depth != 1 {
				t.Errorf("cached %v: row %d = tag %q MCID %d error %q depth %d, want %q %d %q 1",
					cached, i, rows[i].Tag, rows[i].MCID, rows[i].Err, rows[i].Depth, w.tag, w.mcid, w.err)
			}
		}
	}
}

func TestNameEscaping_ImageIndexEntryWarnings(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, imgPages("", 3)},
		rawObj{3, imgPage("/Bad#c2 9 0 R /Fm#ff 7 0 R")},
		rawObj{7, imgStream("/Type /XObject /Subtype /Form /BBox [0 0 10 10] /Resources 8 0 R", "q Q")},
		rawObj{8, "<< >>"},
		rawObj{9, "<< >>"},
	))
	damagedObject(t, doc, 8, errors.New("object stream damaged"), false)
	damagedObject(t, doc, 9, errors.New("object stream damaged"), false)
	entries, err := ins.GetImageIndex("raw")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{
		"/XObject entry /Bad#c2 (9 0 R) on page 1 could not be read: object stream damaged":            false,
		"/XObject entry /Fm#ff (7 0 R) on page 1 could not be read: /Resources: object stream damaged": false,
	}
	for _, e := range entries {
		if _, ok := want[e.Err]; ok {
			want[e.Err] = true
		}
	}
	for msg, seen := range want {
		if !seen {
			t.Errorf("no row %q among %+v", msg, entries)
		}
	}
}

func TestNameEscaping_ReverseRefParentType(t *testing.T) {
	if got := dictTypeName(pdfcpu_types.Dict{"Type": pdfcpu_types.Name("Fo\xc2")}); got == nil || *got != "Fo#c2" {
		t.Errorf("dictTypeName = %v, want Fo#c2", got)
	}
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /Odd 5 0 R >>"},
		rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"},
		rawObj{5, "<< /Type /Fo#c2 /Ne#ffxt 6 0 R >>"},
		rawObj{6, "<< /X 1 >>"},
	))
	refs, err := ins.GetReverseRefs("raw", "obj:0:6")
	if err != nil {
		t.Fatalf("GetReverseRefs: %v", err)
	}
	if len(refs) != 1 || refs[0].ParentType == nil || *refs[0].ParentType != "Fo#c2" || refs[0].Path != "/Ne#ffxt" {
		t.Errorf("refs = %+v, want one from 5 0 R at /Ne#ffxt with parentType Fo#c2", refs)
	}
}

func TestNameEscaping_ValidateFormUnreadMessage(t *testing.T) {
	_, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"},
		rawObj{10, imgStream("/Type /XObject /Subtype /Form /BBox [0 0 1 1] /Filter /FlateDecode", "ABC")},
	))
	res := pdfcpu_types.Dict{"XObject": pdfcpu_types.Dict{"Fm\xc2": pdfcpu_types.IndirectRef{ObjectNumber: 10}}}
	var unread []string
	if formsUseDeviceColor(doc, res, 0, 1, &unread) {
		t.Fatal("formsUseDeviceColor = true for a form that does not decode")
	}
	if len(unread) != 1 || unread[0] != "form XObject /Fm#c2 on page 1" {
		t.Errorf("unread = %q, want [form XObject /Fm#c2 on page 1]", unread)
	}
}

func TestNameEscaping_ImageFilterAndRenderError(t *testing.T) {
	ins, doc := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"},
		rawObj{3, imgStream("/Type /XObject /Subtype /Image /Width 2 /Height 2 /ColorSpace /DeviceGray /BitsPerComponent 8 /Filter /Fl#c2ate", "ABC")},
		rawObj{4, imgStream("/Type /XObject /Subtype /Image /Width 4 /Height 4 /ColorSpace /DeviceGray /BitsPerComponent 8 /Ke#c2y /Va#ffl", "ABC")},
	))
	r, err := ins.GetImageData(context.Background(), "raw", "obj:0:3")
	if err != nil {
		t.Fatalf("GetImageData(obj:0:3): %v", err)
	}
	if r.Filter != "Fl#c2ate" {
		t.Errorf("filter = %q, want Fl#c2ate", r.Filter)
	}
	if !utf8.ValidString(r.Error) || !strings.Contains(r.Error, "Fl#c2ate") {
		t.Errorf("error = %q, want valid UTF-8 naming Fl#c2ate", r.Error)
	}
	sd := pdfcpu_types.StreamDict{Dict: pdfcpu_types.Dict{}, FilterPipeline: []pdfcpu_types.PDFFilter{{Name: "Fl\xc2ate"}, {Name: "DCTDecode"}}}
	if m := readImageDictMetadata(doc.PDFContext.XRefTable, &sd); len(m.filters) != 2 || m.filters[0] != "Fl#c2ate" || m.filters[1] != "DCTDecode" {
		t.Errorf("metadata filters = %q, want [Fl#c2ate DCTDecode]", m.filters)
	}
	r, err = ins.GetImageData(context.Background(), "raw", "obj:0:4")
	if err != nil {
		t.Fatalf("GetImageData(obj:0:4): %v", err)
	}
	if !strings.HasPrefix(r.Error, "failed to render image: ") || !utf8.ValidString(r.Error) || !strings.Contains(r.Error, "Va#ffl") {
		t.Errorf("error = %q, want a valid UTF-8 render failure naming Va#ffl", r.Error)
	}
}

func TestNameEscaping_DiffFallbackShowsKeyAndNameBoundaries(t *testing.T) {
	cases := []struct {
		kind              string
		left, right       pdfcpu_types.Object
		wantLeft, wantRgt string
	}{
		{
			"dict",
			pdfcpu_types.Dict{"a 1 /b": pdfcpu_types.Integer(2)},
			pdfcpu_types.Dict{"a": pdfcpu_types.Integer(1), "b": pdfcpu_types.Integer(2)},
			"<< /a#201#20#2fb 2 >>", "<< /a 1 /b 2 >>",
		},
		{
			"array",
			pdfcpu_types.Array{pdfcpu_types.Name("a /b")},
			pdfcpu_types.Array{pdfcpu_types.Name("a"), pdfcpu_types.Name("b")},
			"[ /a#20#2fb ]", "[ /a /b ]",
		},
	}
	for _, c := range cases {
		node := scalarLeaf("/Root/X", c.kind, c.left, c.right, false)
		if node.Status != "changed" {
			t.Errorf("%s: status %q, want changed", c.kind, node.Status)
		}
		if node.LeftSummary != c.wantLeft || node.RightSummary != c.wantRgt {
			t.Errorf("%s: summaries %q / %q, want %q / %q", c.kind, node.LeftSummary, node.RightSummary, c.wantLeft, c.wantRgt)
		}
	}
	plain := scalarLeaf("/Root/X", "dict",
		pdfcpu_types.Dict{"a b": pdfcpu_types.Integer(1)},
		pdfcpu_types.Dict{"a b": pdfcpu_types.Integer(2)}, false)
	if plain.LeftSummary != "<< /a b 1 >>" || plain.RightSummary != "<< /a b 2 >>" {
		t.Errorf("summaries that differ stay on nameText: got %q / %q", plain.LeftSummary, plain.RightSummary)
	}
}

func TestNameEscaping_NonImageSubtypeKeepsRefsAndEscapesStrings(t *testing.T) {
	ins, _ := openUnvalidated(t, rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"},
		rawObj{3, "<< /Length 3 /Subtype [5 0 R /Im#c2] >>\nstream\nABC\nendstream"},
		rawObj{4, "<< /Length 3 /Subtype << /K 5 0 R /N#c2 /V >> >>\nstream\nABC\nendstream"},
		rawObj{5, "<< /Length 3 /Subtype (Ab\xc2) >>\nstream\nABC\nendstream"},
	))
	cases := map[string]string{
		"obj:0:3": "not an image XObject (Subtype: [ 5 0 R /Im#c2 ])",
		"obj:0:4": "not an image XObject (Subtype: << /K 5 0 R /N#c2 /V >>)",
		"obj:0:5": "not an image XObject (Subtype: (Ab#c2))",
	}
	for id, want := range cases {
		r, err := ins.GetImageData(context.Background(), "raw", id)
		if err != nil {
			t.Fatalf("GetImageData(%s): %v", id, err)
		}
		if r.Error != want {
			t.Errorf("GetImageData(%s).Error = %q, want %q", id, r.Error, want)
		}
	}
}

func TestNameEscaping_MarkedContentTagDecoded(t *testing.T) {
	cases := []struct {
		content, tag string
	}{
		{"/Span\xc2 <</MCID 0>> BDC EMC", "Span#c2"},
		{"/A#41 <</MCID 0>> BDC EMC", "AA"},
		{"/A#2341 <</MCID 0>> BDC EMC", "A#2341"},
		{"/Sp#c2 <</MCID 0>> BDC EMC", "Sp#c2"},
		{"/P#zz <</MCID 0>> BDC EMC", "P#zz"},
		{"/A#41 BDC EMC", "AA"},
		{"/Half\xc3#a9 <</MCID 0>> BDC EMC", "Half\xc3\xa9"},
		{"/Mix\xc2\xc3\xa9 <</MCID 0>> BDC EMC", "Mix#c2#c3#a9"},
		{"/Bad#z\xc2 <</MCID 0>> BDC EMC", "Bad#z#c2"},
	}
	for _, c := range cases {
		rows, _ := scanTokens(noProps(t), c.content)
		if len(rows) != 1 {
			t.Errorf("%q: rows = %+v, want one", c.content, rows)
			continue
		}
		if rows[0].Tag != c.tag {
			t.Errorf("%q: tag %q, want %q", c.content, rows[0].Tag, c.tag)
		}
	}
}

// colonPDF has catalog keys holding ':' next to keys that share their
// prefix, so a node ID split at the wrong ':' opens the wrong entry.
func colonPDF() []byte {
	return rawPDF(
		rawObj{1, "<< /Type /Catalog /Pages 2 0 R /a << /b 9 >> /a:b << /c:d << /e 1 >> /x 2 >> /a#233ab 3 /k:#ff 4 >>"},
		rawObj{2, "<< /Type /Pages /Kids [] /Count 0 >>"},
	)
}

func TestNameEscaping_ColonKeyNodeIDsOpen(t *testing.T) {
	ins, _ := openUnvalidated(t, colonPDF())
	root, err := ins.GetChildren("raw", "root")
	if err != nil {
		t.Fatal(err)
	}
	ab := childByRawKey(t, root, "/a:b")
	if ab.ID != "dict:root:a#3ab" {
		t.Errorf("id of /a:b = %q, want dict:root:a#3ab", ab.ID)
	}
	kids, err := ins.GetChildren("raw", jsonRoundTrip(t, ab.ID))
	if err != nil {
		t.Fatalf("GetChildren(%q): %v", ab.ID, err)
	}
	if len(kids) != 2 {
		t.Fatalf("children of %q = %d, want 2", ab.ID, len(kids))
	}
	cd := childByRawKey(t, kids, "/c:d")
	if cd.ID != "dict:dict:root:a#3ab:c#3ad" {
		t.Errorf("id of /c:d = %q, want dict:dict:root:a#3ab:c#3ad", cd.ID)
	}
	nested, err := ins.GetChildren("raw", jsonRoundTrip(t, cd.ID))
	if err != nil {
		t.Fatalf("GetChildren(%q): %v", cd.ID, err)
	}
	e := childByRawKey(t, nested, "/e")
	if got := scalarDisplay(t, ins, "raw", jsonRoundTrip(t, e.ID)); got != "1" {
		t.Errorf("%q displays %q, want 1", e.ID, got)
	}
	x := childByRawKey(t, kids, "/x")
	if got := scalarDisplay(t, ins, "raw", jsonRoundTrip(t, x.ID)); got != "2" {
		t.Errorf("%q displays %q, want 2", x.ID, got)
	}
	for rawKey, want := range map[string]string{"/a#233ab": "3", "/k:#ff": "4"} {
		n := childByRawKey(t, root, rawKey)
		if got := scalarDisplay(t, ins, "raw", jsonRoundTrip(t, n.ID)); got != want {
			t.Errorf("%s (id %q) displays %q, want %s", rawKey, n.ID, got, want)
		}
	}
	path, err := ins.GetAncestorPath("raw", cd.ID)
	if err != nil {
		t.Fatalf("GetAncestorPath(%q): %v", cd.ID, err)
	}
	if want := []string{"root", ab.ID, cd.ID}; strings.Join(path, " > ") != strings.Join(want, " > ") {
		t.Errorf("ancestor path = %q, want %q", path, want)
	}
}
