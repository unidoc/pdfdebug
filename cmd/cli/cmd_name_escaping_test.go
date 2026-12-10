package main

import (
	"bufio"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// namesFixture is the path of the invalid-UTF-8 names fixture.
func namesFixture(t *testing.T) string {
	t.Helper()
	return testdataPath(t, filepath.Join("pdf-names", "invalid-utf8-names.pdf"))
}

func TestNameEscaping_XObjectFlagTakesPrintedForm(t *testing.T) {
	for _, arg := range []string{"Im#c2", "Im\xc2", "Im#C2"} {
		stdout, stderr, code := runDispatch(t, "dump", "stream", "--json", "--xobject", arg, "--page", "1", namesFixture(t))
		if code != 0 {
			t.Errorf("--xobject %q exit %d, want 0\nstderr: %s", arg, code, stderr)
			continue
		}
		var got struct {
			NodeID string `json:"nodeId"`
			Raw    string `json:"raw"`
		}
		if err := json.Unmarshal([]byte(stdout), &got); err != nil {
			t.Errorf("--xobject %q output does not decode: %v\n%s", arg, err, stdout)
			continue
		}
		if got.NodeID != "obj:0:8" || got.Raw != "ABC" {
			t.Errorf("--xobject %q gave nodeId %q raw %q, want obj:0:8 and ABC", arg, got.NodeID, got.Raw)
		}
	}
}

func TestNameEscaping_OpsClassifiesEscapedDo(t *testing.T) {
	stdout, stderr, code := runDispatch(t, "dump", "stream", "--ops", "--page", "1", namesFixture(t))
	if code != 0 {
		t.Fatalf("--ops exit %d\nstderr: %s", code, stderr)
	}
	want := map[string][2]string{"/Im#c2": {"Image", "8 0 R"}, "/Fm#c2": {"Form", "11 0 R"}}
	found := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(stdout))
	for sc.Scan() {
		var l opsLine
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			t.Fatalf("ops line does not decode: %v\n%s", err, sc.Text())
		}
		if l.Op != "Do" || len(l.Params) == 0 {
			continue
		}
		w, ok := want[l.Params[0]]
		if !ok {
			continue
		}
		found[l.Params[0]] = true
		if l.ResourceType != w[0] || l.ObjectRef != w[1] {
			t.Errorf("%s Do: resourceType %q objectRef %q, want %q and %q", l.Params[0], l.ResourceType, l.ObjectRef, w[0], w[1])
		}
	}
	if len(found) != 2 {
		t.Errorf("Do ops found for %v, want /Im#c2 and /Fm#c2", found)
	}
}

func TestNameEscaping_ClassifyDoDecodesOperand(t *testing.T) {
	resources := map[string]pdfcore.XObjectInfo{
		"Im\xc2": {Name: "Im\xc2", ObjectRef: "8 0 R", NodeID: "obj:0:8", Subtype: "Image"},
		"ImA":    {Name: "ImA", ObjectRef: "9 0 R", NodeID: "obj:0:9", Subtype: "Form"},
	}
	cases := []struct {
		operand, wantType, wantRef string
	}{
		{"/Im#c2", "Image", "8 0 R"},
		{"/Im#C2", "Image", "8 0 R"},
		{"/Im#41", "Form", "9 0 R"},
		{"/ImA", "Form", "9 0 R"},
		{"/Missing", "", ""},
	}
	for _, c := range cases {
		l := opsLine{Op: "Do", Params: []string{c.operand}}
		classifyDo(&l, resources)
		if l.ResourceType != c.wantType || l.ObjectRef != c.wantRef {
			t.Errorf("classifyDo(%s) = %q %q, want %q %q", c.operand, l.ResourceType, l.ObjectRef, c.wantType, c.wantRef)
		}
	}
}

// noRawC2AfterKey fails when out holds "Key" followed by the byte 0xC2, or
// any byte that is not part of valid UTF-8.
func noRawC2AfterKey(t *testing.T, what, out string) {
	t.Helper()
	if strings.Contains(out, "Key\xc2") {
		t.Errorf("%s writes the raw byte 0xC2 after Key", what)
	}
	if !utf8.ValidString(out) {
		t.Errorf("%s is not valid UTF-8:\n%q", what, out)
	}
}

func TestNameEscaping_PlainStructure(t *testing.T) {
	stdout, stderr, code := runDispatch(t, "dump", "structure", namesFixture(t))
	if code != 0 {
		t.Fatalf("dump structure exit %d\nstderr: %s", code, stderr)
	}
	if !strings.Contains(stdout, "RoleMap: Rectangle#c2 -> Figure\n") {
		t.Errorf("plain dump structure has no `RoleMap: Rectangle#c2 -> Figure` line:\n%s", stdout)
	}
	if !strings.Contains(stdout, "Rectangle#c2 (Figure) 6 0 R") {
		t.Errorf("plain dump structure does not print the element as Rectangle#c2 (Figure):\n%s", stdout)
	}
	if strings.Contains(stdout, `\x`) {
		t.Errorf("plain dump structure still quotes a name with a \\x escape:\n%s", stdout)
	}
}

func TestNameEscaping_PlainTree(t *testing.T) {
	stdout, stderr, code := runDispatch(t, "dump", "tree", namesFixture(t))
	if code != 0 {
		t.Fatalf("dump tree exit %d\nstderr: %s", code, stderr)
	}
	noRawC2AfterKey(t, "plain dump tree", stdout)
	for _, want := range []string{
		"\n  Key#c2 name = /Val#ff\n",
		"\n  K#28#23#20#2f#c3#a9#ff~ number = 1\n",
		"\n    A#23c2 number = 1\n",
		"\n    A#c2 number = 2\n",
		"\n    Foo#23Bar number = 3\n",
		"\n    Color #2312 number = 4\n",
		"\n    Dup#c2 number = 1\n",
		"\n    Dup#c3 number = 2\n",
		"\n  Caf\xc3\xa9 name = /Na#me x\n",
		"\n  Foo#23Bar name = /Foo#23Bar\n",
	} {
		if !strings.Contains(stdout, want) {
			t.Errorf("plain dump tree has no line %q", strings.Trim(want, "\n"))
		}
	}
}

func TestNameEscaping_PlainObject(t *testing.T) {
	stdout, stderr, code := runDispatch(t, "dump", "object", "--ref", "1 0 R", namesFixture(t))
	if code != 0 {
		t.Fatalf("dump object exit %d\nstderr: %s", code, stderr)
	}
	noRawC2AfterKey(t, "plain dump object", stdout)
	rows := map[string]string{}
	for line := range strings.SplitSeq(stdout, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ": ")
		if ok && strings.HasPrefix(k, "/") {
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
			t.Errorf("plain dump object row %q = %q (present %v), want %q\n%s", key, got, ok, want, stdout)
		}
	}
}
