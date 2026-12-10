package json_name_escaping_test

import (
	"bufio"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStructureNamesEscaped(t *testing.T) {
	requireFixtures(t)
	r := obj(t, runJSON(t, 0, "dump", "structure", "--json", namesPDF), "structure")
	rm := arr(t, r["roleMap"], "roleMap")
	if len(rm) != 1 {
		t.Fatalf("roleMap = %v, want one entry", rm)
	}
	if e := obj(t, rm[0], "roleMap[0]"); str(e, "from") != "Rectangle#c2" || str(e, "to") != "Figure" {
		t.Errorf("roleMap[0] = %v, want Rectangle#c2 -> Figure", e)
	}
	els := arr(t, r["elements"], "elements")
	if len(els) != 1 {
		t.Fatalf("elements = %v, want one", els)
	}
	el := obj(t, obj(t, els[0], "elements[0]")["element"], "elements[0].element")
	if str(el, "s") != "Rectangle#c2" || str(el, "mappedS") != "Figure" {
		t.Errorf("element s %q mappedS %q, want Rectangle#c2 and Figure", str(el, "s"), str(el, "mappedS"))
	}
	page := obj(t, arr(t, r["pages"], "pages")[0], "pages[0]")
	if s := str(obj(t, arr(t, page["parentTree"], "parentTree")[0], "parentTree[0]"), "s"); s != "Rectangle#c2" {
		t.Errorf("pages[0].parentTree[0].s = %q, want Rectangle#c2", s)
	}
	if s := str(obj(t, arr(t, page["alignment"], "alignment")[0], "alignment[0]"), "parentTreeS"); s != "Rectangle#c2" {
		t.Errorf("pages[0].alignment[0].parentTreeS = %q, want Rectangle#c2", s)
	}
}

func TestObjectIndexTypeNameEscaped(t *testing.T) {
	requireFixtures(t)
	for _, e := range arr(t, runJSON(t, 0, "dump", "objects", "--json", namesPDF), "objects") {
		o := obj(t, e, "object")
		if o["objNum"] == float64(10) {
			if got := str(o, "typeName"); got != "Odd#c2" {
				t.Errorf("object 10 typeName = %q, want Odd#c2", got)
			}
			return
		}
	}
	t.Error("dump objects lists no object 10")
}

// treeNodes returns every node of a `dump tree --json` document.
func treeNodes(v any) []map[string]any {
	var out []map[string]any
	walkObjects(v, func(m map[string]any) {
		if _, ok := m["nodeType"]; ok {
			out = append(out, m)
		}
	})
	return out
}

// childOf returns the child of node whose rawKey is rawKey, or nil.
func childOf(node map[string]any, rawKey string) map[string]any {
	kids, _ := node["children"].([]any)
	for _, k := range kids {
		if m, ok := k.(map[string]any); ok && str(m, "rawKey") == rawKey {
			return m
		}
	}
	return nil
}

func TestTreeNamesEscaped(t *testing.T) {
	requireFixtures(t)
	root := obj(t, runJSON(t, 0, "dump", "tree", "--json", namesPDF), "tree")
	key := childOf(root, "/Key#c2")
	if key == nil {
		t.Fatalf("catalog has no child with rawKey /Key#c2")
	}
	if str(key, "id") != "dict:root:Key#c2" || str(key, "label") != "Key#c2" || str(key, "value") != "/Val#ff" {
		t.Errorf("/Key#c2 node id %q label %q value %q, want dict:root:Key#c2, Key#c2, /Val#ff", str(key, "id"), str(key, "label"), str(key, "value"))
	}
	if childOf(root, "/K#28#23#20#2f#c3#a9#ff~") == nil {
		t.Error("catalog has no child with rawKey /K#28#23#20#2f#c3#a9#ff~")
	}

	dups := childOf(root, "/Dups")
	if dups == nil {
		t.Fatal("catalog has no /Dups child")
	}
	a, b := childOf(dups, "/Dup#c2"), childOf(dups, "/Dup#c3")
	if a == nil || b == nil {
		t.Fatalf("/Dups children are not /Dup#c2 and /Dup#c3: %v", dups["children"])
	}
	if str(a, "id") != "dict:dict:root:Dups:Dup#c2" || str(b, "id") != "dict:dict:root:Dups:Dup#c3" {
		t.Errorf("/Dups ids %q and %q", str(a, "id"), str(b, "id"))
	}

	hash := childOf(root, "/Hash")
	if hash == nil {
		t.Fatal("catalog has no /Hash child")
	}
	ids := map[string]bool{}
	for raw, value := range map[string]string{"/A#23c2": "1", "/A#c2": "2", "/Foo#23Bar": "3", "/Color #2312": "4"} {
		c := childOf(hash, raw)
		if c == nil {
			t.Errorf("/Hash has no child with rawKey %q", raw)
			continue
		}
		if want := "dict:dict:root:Hash:" + raw[1:]; str(c, "id") != want {
			t.Errorf("/Hash %s id = %q, want %q", raw, str(c, "id"), want)
		}
		if str(c, "value") != value {
			t.Errorf("/Hash %s value = %q, want %q", raw, str(c, "value"), value)
		}
		ids[str(c, "id")] = true
	}
	if len(ids) != 4 {
		t.Errorf("/Hash children have %d distinct ids, want 4", len(ids))
	}

	var odd, props bool
	for _, n := range treeNodes(root) {
		if str(n, "typeName") == "Odd#c2" {
			odd = true
		}
		if str(n, "rawKey") == "/P#c2" {
			props = true
		}
	}
	if !odd {
		t.Error("no tree node has typeName Odd#c2")
	}
	if !props {
		t.Error("no tree node has rawKey /P#c2")
	}
}

func TestTreeValidNamesUnchanged(t *testing.T) {
	requireFixtures(t)
	stdout, stderr, code := runCLI(t, "dump", "tree", "--json", namesPDF)
	if code != 0 {
		t.Fatalf("dump tree --json exit %d\nstderr: %s", code, stderr)
	}
	for _, want := range []string{
		`{"id":"dict:root:Caf` + "\xc3\xa9" + `","label":"Caf` + "\xc3\xa9" + `","rawKey":"/Caf` + "\xc3\xa9" + `","nodeType":"scalar","valueType":"name","hasChildren":false,"childCount":0,"iconHint":"default","value":"/Na#me x"}`,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("dump tree --json does not hold %s", want)
		}
	}
}

// properties returns the key -> value object map of a `dump object --json`.
func properties(t *testing.T, v any) map[string]map[string]any {
	t.Helper()
	out := map[string]map[string]any{}
	for _, p := range arr(t, obj(t, v, "object")["properties"], "properties") {
		m := obj(t, p, "property")
		out[str(m, "key")] = obj(t, m["value"], "property value")
	}
	return out
}

func TestObjectNamesEscaped(t *testing.T) {
	requireFixtures(t)
	props := properties(t, runJSON(t, 0, "dump", "object", "--json", "--ref", "1 0 R", namesPDF))
	v, ok := props["/Key#c2"]
	if !ok {
		t.Fatalf("no /Key#c2 property")
	}
	if str(v, "display") != "/Val#ff" || str(v, "raw") != "/Val#ff" {
		t.Errorf("/Key#c2 display %q raw %q, want /Val#ff", str(v, "display"), str(v, "raw"))
	}
	if _, ok := props["/K#28#23#20#2f#c3#a9#ff~"]; !ok {
		t.Error("no /K#28#23#20#2f#c3#a9#ff~ property")
	}
	if v := props["/Foo#23Bar"]; str(v, "display") != "/Foo#23Bar" || str(v, "raw") != "/Foo#23Bar" {
		t.Errorf("/Foo#23Bar = %v, want display and raw /Foo#23Bar", v)
	}

	res := obj(t, runJSON(t, 0, "dump", "object", "--json", "--resolve", "--ref", "10 0 R", namesPDF), "object")
	props = properties(t, res)
	for key, want := range map[string]string{"/Type": "/Odd#c2", "/Subtype": "/Sub#ff", "/Coll": "/A#23c2"} {
		if got := str(props[key], "display"); got != want {
			t.Errorf("object 10 %s display = %q, want %q", key, got, want)
		}
	}
	if _, ok := props["/K#c2"]; !ok {
		t.Error("object 10 has no /K#c2 property")
	}
	var keys []string
	for _, c := range arr(t, obj(t, res["resolved"], "resolved")["children"], "resolved.children") {
		keys = append(keys, str(obj(t, c, "resolved child"), "key"))
	}
	if !slices.Contains(keys, "K#c2") {
		t.Errorf("resolved children keys = %q, want K#c2 among them", keys)
	}
}

func TestObjectValidNamesUnchanged(t *testing.T) {
	requireFixtures(t)
	stdout, stderr, code := runCLI(t, "dump", "object", "--json", "--ref", "1 0 R", namesPDF)
	if code != 0 {
		t.Fatalf("dump object --json exit %d\nstderr: %s", code, stderr)
	}
	for _, want := range []string{
		`{"key":"/Caf` + "\xc3\xa9" + `","value":{"type":"name","display":"/Na#me x","raw":"/Na#me x","refTarget":""}}`,
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("dump object --json does not hold %s", want)
		}
	}
}

func TestPageInfoNamesEscaped(t *testing.T) {
	requireFixtures(t)
	p := obj(t, runJSON(t, 0, "dump", "page", "--info", "1", "--json", namesPDF), "page info")
	names := map[string]map[string]any{}
	for _, x := range arr(t, p["xobjects"], "xobjects") {
		m := obj(t, x, "xobject")
		names[str(m, "name")] = m
	}
	if _, ok := names["Fm#c2"]; !ok {
		t.Errorf("xobjects have no Fm#c2: %v", names)
	}
	im, ok := names["Im#c2"]
	if !ok {
		t.Fatalf("xobjects have no Im#c2: %v", names)
	}
	if cs, _ := im["colorSpace"].(map[string]any); str(cs, "family") != "Device#c2RGB" {
		t.Errorf("Im#c2 colorSpace = %v, want family Device#c2RGB", im["colorSpace"])
	}
	gs := arr(t, p["extGStates"], "extGStates")
	if len(gs) != 1 {
		t.Fatalf("extGStates = %v, want one", gs)
	}
	if g := obj(t, gs[0], "extGStates[0]"); str(g, "name") != "G#c2" || str(g, "BM") != "Mul#c2tiply" {
		t.Errorf("extGStates[0] name %q BM %q, want G#c2 and Mul#c2tiply", str(g, "name"), str(g, "BM"))
	}
}

func TestFontNamesEscaped(t *testing.T) {
	requireFixtures(t)
	d := obj(t, obj(t, runJSON(t, 0, "dump", "font", "--json", "--ref", "7 0 R", namesPDF), "font")["detail"], "detail")
	if str(d, "baseFont") != "/Helv#c2tica" || str(d, "encodingName") != "/Win#c2Ansi" {
		t.Errorf("font 7 baseFont %q encodingName %q, want /Helv#c2tica and /Win#c2Ansi", str(d, "baseFont"), str(d, "encodingName"))
	}
	d = obj(t, obj(t, runJSON(t, 0, "dump", "font", "--json", "--ref", "9 0 R", namesPDF), "font")["detail"], "detail")
	diffs := arr(t, d["differences"], "differences")
	if len(diffs) != 1 || strings.TrimPrefix(str(obj(t, diffs[0], "differences[0]"), "glyphName"), "/") != "a#c2" {
		t.Errorf("font 9 differences = %v, want one glyph a#c2", diffs)
	}
	rows := arr(t, d["mappingRows"], "mappingRows")
	if len(rows) != 1 || strings.TrimPrefix(str(obj(t, rows[0], "mappingRows[0]"), "glyphName"), "/") != "a#c2" {
		t.Errorf("font 9 mappingRows = %v, want one glyph a#c2", rows)
	}
}

func TestImageColorSpaceEscaped(t *testing.T) {
	requireFixtures(t)
	m := obj(t, runJSON(t, 0, "dump", "image", "--json", "--metadata", "--ref", "8 0 R", namesPDF), "image")
	if got := str(m, "colorSpace"); got != "Device#c2RGB" {
		t.Errorf("dump image colorSpace = %q, want Device#c2RGB", got)
	}
	imgs := arr(t, runJSON(t, 0, "dump", "images", "--json", namesPDF), "images")
	if len(imgs) != 1 || str(obj(t, imgs[0], "images[0]"), "colorSpace") != "Device#c2RGB" {
		t.Errorf("dump images = %v, want one image with colorSpace Device#c2RGB", imgs)
	}
}

func TestEmbeddedAFRelationshipEscaped(t *testing.T) {
	requireFixtures(t)
	files := arr(t, runJSON(t, 0, "dump", "embedded", "--json", namesPDF), "embedded")
	if len(files) != 1 || str(obj(t, files[0], "embedded[0]"), "afRelationship") != "Data#c2" {
		t.Errorf("dump embedded = %v, want one file with afRelationship Data#c2", files)
	}
}

func TestReverseRefPathEscaped(t *testing.T) {
	requireFixtures(t)
	refs := arr(t, runJSON(t, 0, "dump", "reverserefs", "--json", "--ref", "10 0 R", namesPDF), "reverserefs")
	if len(refs) != 1 || str(obj(t, refs[0], "reverserefs[0]"), "path") != "/Resources /Properties /P#c2" {
		t.Errorf("dump reverserefs = %v, want one ref with path /Resources /Properties /P#c2", refs)
	}
}

func TestSourceNamesEscaped(t *testing.T) {
	requireFixtures(t)
	src := str(obj(t, runJSON(t, 0, "dump", "source", "--json", "--ref", "10 0 R", namesPDF), "source"), "source")
	for _, want := range []string{"/Type /Odd#c2", "/Subtype /Sub#ff", "/K#c2 [ /A#ff 1 ]", "/Coll /A#23c2"} {
		if !strings.Contains(src, want) {
			t.Errorf("dump source does not hold %q:\n%s", want, src)
		}
	}
}

// problemMessages returns the problems[].message of a validate JSON report.
func problemMessages(t *testing.T, v any) []string {
	t.Helper()
	var out []string
	for _, p := range arr(t, obj(t, v, "report")["problems"], "problems") {
		out = append(out, str(obj(t, p, "problem"), "message"))
	}
	return out
}

func TestValidateMessagesEscaped(t *testing.T) {
	requireFixtures(t)
	msgs := problemMessages(t, runJSON(t, 1, "validate", "--json", namesPDF))
	if !slices.Contains(msgs, "font /Helv#c2tica is not embedded") {
		t.Errorf("pdfa-1b messages = %q, want `font /Helv#c2tica is not embedded`", msgs)
	}
	msgs = problemMessages(t, runJSON(t, 1, "validate", "--json", "--profile", "pdfcpu", namesPDF))
	var hit bool
	for _, m := range msgs {
		if strings.Contains(m, "G#c2") && strings.Contains(m, "Mul#c2tiply") {
			hit = true
		}
	}
	if !hit {
		t.Errorf("pdfcpu messages = %q, want one naming G#c2 and Mul#c2tiply", msgs)
	}
}

func TestOpsClassifiesEscapedDo(t *testing.T) {
	requireFixtures(t)
	stdout, stderr, code := runCLI(t, "dump", "stream", "--ops", "--page", "1", namesPDF)
	if code != 0 {
		t.Fatalf("--ops exit %d\nstderr: %s", code, stderr)
	}
	want := map[string][2]string{"/Im#c2": {"Image", "8 0 R"}, "/Fm#c2": {"Form", "11 0 R"}}
	seen := 0
	sc := bufio.NewScanner(strings.NewReader(stdout))
	for sc.Scan() {
		var l struct {
			Op           string   `json:"op"`
			Params       []string `json:"params"`
			ResourceType string   `json:"resourceType"`
			ObjectRef    string   `json:"objectRef"`
		}
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("ops line does not decode: %v\n%s", err, sc.Text())
		}
		if l.Op != "Do" || len(l.Params) == 0 {
			continue
		}
		if w, ok := want[l.Params[0]]; ok {
			seen++
			if l.ResourceType != w[0] || l.ObjectRef != w[1] {
				t.Errorf("%s Do: resourceType %q objectRef %q, want %q and %q", l.Params[0], l.ResourceType, l.ObjectRef, w[0], w[1])
			}
		}
	}
	if seen != 2 {
		t.Errorf("found %d of the two Do ops", seen)
	}
}

func TestXObjectFlagTakesPrintedAndRawForm(t *testing.T) {
	requireFixtures(t)
	for _, arg := range []string{"Im#c2", "Im\xc2"} {
		m := obj(t, runJSON(t, 0, "dump", "stream", "--json", "--xobject", arg, "--page", "1", namesPDF), "stream")
		if str(m, "nodeId") != "obj:0:8" || str(m, "raw") != "ABC" {
			t.Errorf("--xobject %q gave nodeId %q raw %q, want obj:0:8 and ABC", arg, str(m, "nodeId"), str(m, "raw"))
		}
	}
}

func TestPlainTextNamesEscaped(t *testing.T) {
	requireFixtures(t)
	plain := func(args ...string) string {
		t.Helper()
		stdout, stderr, code := runCLI(t, args...)
		if code != 0 {
			t.Fatalf("pdfdebug %s exit %d\nstderr: %s", strings.Join(args, " "), code, stderr)
		}
		if !utf8.ValidString(stdout) {
			t.Errorf("plain pdfdebug %s is not valid UTF-8:\n%q", strings.Join(args, " "), stdout)
		}
		return stdout
	}

	s := plain("dump", "structure", namesPDF)
	if !strings.Contains(s, "RoleMap: Rectangle#c2 -> Figure\n") || strings.Contains(s, `\x`) {
		t.Errorf("plain dump structure does not print Rectangle#c2 unquoted:\n%s", s)
	}

	tree := plain("dump", "tree", namesPDF)
	for _, want := range []string{
		"\n  Key#c2 name = /Val#ff\n",
		"\n  K#28#23#20#2f#c3#a9#ff~ number = 1\n",
		"\n    A#23c2 number = 1\n",
		"\n    A#c2 number = 2\n",
		"\n    Foo#23Bar number = 3\n",
		"\n    Color #2312 number = 4\n",
		"\n  Caf\xc3\xa9 name = /Na#me x\n",
		"\n  Foo#23Bar name = /Foo#23Bar\n",
	} {
		if !strings.Contains(tree, want) {
			t.Errorf("plain dump tree has no line %q", strings.Trim(want, "\n"))
		}
	}

	o := plain("dump", "object", "--ref", "1 0 R", namesPDF)
	rows := map[string]string{}
	for line := range strings.SplitSeq(o, "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), ": "); ok && strings.HasPrefix(k, "/") {
			rows[k] = strings.TrimSpace(v)
		}
	}
	for key, want := range map[string]string{
		"/Key#c2":                  "/Val#ff",
		"/K#28#23#20#2f#c3#a9#ff~": "1",
		"/Caf\xc3\xa9":             "/Na#me x",
		"/Foo#23Bar":               "/Foo#23Bar",
	} {
		if got, ok := rows[key]; !ok || got != want {
			t.Errorf("plain dump object row %q = %q (present %v), want %q", key, got, ok, want)
		}
	}
}
