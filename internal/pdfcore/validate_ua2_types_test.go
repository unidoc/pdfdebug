package pdfcore

import (
	"fmt"
	"sort"
	"strings"
	"testing"
)

// struct-type-standard under pdfua-2-structural: which types are standard in
// which namespace, and how /RoleMapNS and /RoleMap take a type to one.

// ua2Namespaces holds the URI of each namespace dictionary in a ua2Tree, by
// object number.
var ua2Namespaces = map[int]string{
	20: "http://iso.org/pdf2/ssn",
	21: "http://iso.org/pdf/ssn",
	22: "http://example.com/a",
	23: "http://example.com/b",
	24: "http://www.w3.org/1998/Math/MathML",
	25: "http://example.com/c",
}

// ua2Tree describes a tagged document: a Document element 10 in the PDF 2.0
// namespace holding the elements 11, 12, ... .
type ua2Tree struct {
	// elems are the elements' /S and /NS entries.
	elems []string
	// roleMap is the body of the root's /RoleMap; "" for none.
	roleMap string
	// roleMapNS is the body of /RoleMapNS per namespace object.
	roleMapNS map[int]string
	// bodies replaces whole objects.
	bodies map[int]string
	// namespaces replaces the root's /Namespaces entry, which otherwise lists
	// objects 20 to 25.
	namespaces string
	extra      []rawObj
}

func (d ua2Tree) pdf() []byte {
	root := "<< /Type /StructTreeRoot /K [10 0 R] "
	if d.namespaces != "" {
		root += d.namespaces
	} else {
		root += "/Namespaces [20 0 R 21 0 R 22 0 R 23 0 R 24 0 R 25 0 R] "
	}
	if d.roleMap != "" {
		root += "/RoleMap << " + d.roleMap + " >> "
	}
	objs := append([]rawObj{}, d.extra...)
	for n, uri := range ua2Namespaces {
		body := "<< /Type /Namespace /NS (" + uri + ") "
		if m, ok := d.roleMapNS[n]; ok {
			body += "/RoleMapNS << " + m + " >> "
		}
		body += ">>"
		if b, ok := d.bodies[n]; ok {
			body = b
		}
		objs = append(objs, rawObj{n, body})
	}
	// Element numbers skip the namespace and extra objects at 20 to 99.
	kids := make([]string, len(d.elems))
	for i, e := range d.elems {
		n := ua2ElemNum(i)
		kids[i] = fmt.Sprintf("%d 0 R", n)
		objs = append(objs, rawObj{n, "<< /Type /StructElem " + e + " /P 10 0 R >>"})
	}
	objs = append(objs, rawObj{10, "<< /Type /StructElem /S /Document /NS 20 0 R /P 5 0 R /K [" + strings.Join(kids, " ") + "] >>"})
	return uaTreePDF(root+">>", objs...)
}

// ua2ElemNum is the object number of a ua2Tree's element i.
func ua2ElemNum(i int) int {
	if i < 9 {
		return 11 + i
	}
	return 100 + i - 9
}

// ua2Clause maps an outcome of the type check to the clause its message has.
var ua2Clause = map[string]string{
	"cycle":    "role mapping returns to ",
	"same":     "in the same namespace",
	"remapped": "is a standard structure type that role mapping takes to ",
	"unmapped": "is not a standard structure type and is not role mapped",
	"mapped":   ", which is not a standard structure type",
	"limit":    "role mapping has more than 1000 steps; not followed further",
	"badvalue": "/RoleMapNS maps /",
}

// ua2RequireOutcome checks that p is an error whose message has the clause of
// outcome and, except for a bad mapping value, of no other one.
func ua2RequireOutcome(t *testing.T, p Problem, outcome string) {
	t.Helper()
	if p.Severity != "error" {
		t.Errorf("finding %q severity %q, want error", p.Message, p.Severity)
	}
	if outcome == "any" {
		return
	}
	if clause := ua2Clause[outcome]; !strings.Contains(p.Message, clause) {
		t.Errorf("message %q does not contain %q", p.Message, clause)
	}
	for name, clause := range ua2Clause {
		if name != outcome && outcome != "badvalue" && strings.Contains(p.Message, clause) {
			t.Errorf("message %q contains %q, want outcome %s alone", p.Message, clause, outcome)
		}
	}
}

// ua2TypeFindings validates tree and returns the struct-type-standard
// findings, checking that struct-elem-type has none.
func ua2TypeFindings(t *testing.T, tree ua2Tree) []Problem {
	t.Helper()
	res := ua2Run(t, tree.pdf())
	if r := uaRuleOf(t, res, "struct-elem-type"); !r.Evaluated || r.Findings != 0 {
		t.Errorf("struct-elem-type = %+v, want evaluated with 0 findings", r)
	}
	r := uaRuleOf(t, res, "struct-type-standard")
	ps := uaFindings(res, "struct-type-standard")
	if !r.Evaluated || r.Findings != len(ps) {
		t.Fatalf("struct-type-standard = %+v with problems %+v, want evaluated", r, ps)
	}
	return ps
}

// ua2RequireTypes checks which of types, each on its own element with the
// given /NS entry, are findings.
func ua2RequireTypes(t *testing.T, tree ua2Tree, ns string, standard, nonStandard []string) {
	t.Helper()
	all := append(append([]string{}, standard...), nonStandard...)
	for _, s := range all {
		tree.elems = append(tree.elems, "/S /"+s+" "+ns)
	}
	got := map[string]Problem{}
	for _, p := range ua2TypeFindings(t, tree) {
		got[p.ObjRef] = p
	}
	for i, s := range all {
		p, found := got[fmt.Sprintf("%d 0 R", ua2ElemNum(i))]
		switch want := i >= len(standard); {
		case found && !want:
			t.Errorf("/%s with %q is a finding: %q", s, ns, p.Message)
		case !found && want:
			t.Errorf("/%s with %q is not a finding, want one", s, ns)
		case found:
			ua2RequireOutcome(t, p, "unmapped")
		}
	}
}

// ua2Types are the standard structure types of the PDF 2.0 namespace except
// Hn, from ISO 32000-2 Tables 364 to 375.
var ua2Types = strings.Fields(`Document DocumentFragment Part Sect Div Aside NonStruct
	P H Title FENote Sub Lbl Span Em Strong Link Annot Form Ruby RB RT RP Warichu WT WP
	L LI LBody Table TR TH TD THead TBody TFoot Caption Figure Formula Artifact`)

var (
	ua2OnlyIn17 = strings.Fields("Art BlockQuote TOC TOCI Index Private Quote Note Reference BibEntry Code")
	ua2OnlyIn20 = strings.Fields("DocumentFragment Aside Title FENote Sub Em Strong Artifact H7")
)

func TestValidateUA2_StandardTypesPerNamespace(t *testing.T) {
	if len(uaStandardStructTypes) != 49 || len(ua2Types) != 40 {
		t.Fatalf("type lists hold %d and %d names, want 49 and 40", len(uaStandardStructTypes), len(ua2Types))
	}
	headings := []string{"H1", "H2", "H6", "H7", "H10", "H12345678901234567890123"}
	notHeadings := []string{"H0", "H01", "H1x", "H+1", "h7", "p", "Custom"}
	t.Run("no NS", func(t *testing.T) {
		ua2RequireTypes(t, ua2Tree{}, "", uaStandardStructTypes, ua2OnlyIn20)
	})
	t.Run("PDF 1.7", func(t *testing.T) {
		ua2RequireTypes(t, ua2Tree{}, "/NS 21 0 R", uaStandardStructTypes, ua2OnlyIn20)
	})
	t.Run("PDF 2.0", func(t *testing.T) {
		ua2RequireTypes(t, ua2Tree{}, "/NS 20 0 R", append(headings, ua2Types...), append(notHeadings, ua2OnlyIn17...))
	})
	t.Run("MathML", func(t *testing.T) {
		ua2RequireTypes(t, ua2Tree{}, "/NS 24 0 R", []string{"math", "mrow", "bogus", "P"}, nil)
	})
	t.Run("unknown", func(t *testing.T) {
		ua2RequireTypes(t, ua2Tree{}, "/NS 22 0 R", nil, []string{"P", "Title", "math"})
	})
}

func TestValidateUA2_NamespaceURIIsComparedDecodedAndExactly(t *testing.T) {
	utf16 := "FEFF"
	for _, c := range "http://iso.org/pdf2/ssn" {
		utf16 += fmt.Sprintf("%04X", c)
	}
	cases := []struct {
		name, ns string
		standard bool
	}{
		{"UTF-16BE", "<" + utf16 + ">", true},
		{"UTF-8 with a BOM", `(\357\273\277http://iso.org/pdf2/ssn)`, true},
		{"indirect string", "30 0 R", true},
		{"trailing slash", "(http://iso.org/pdf2/ssn/)", false},
		{"other case", "(http://iso.org/PDF2/ssn)", false},
		{"empty", "()", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := ua2Tree{
				bodies: map[int]string{22: "<< /Type /Namespace /NS " + tc.ns + " >>"},
				extra:  []rawObj{{30, "(http://iso.org/pdf2/ssn)"}},
			}
			if tc.standard {
				ua2RequireTypes(t, tree, "/NS 22 0 R", []string{"P", "Title"}, []string{"Quote"})
			} else {
				ua2RequireTypes(t, tree, "/NS 22 0 R", nil, []string{"P", "Title", "Quote"})
			}
		})
	}
}

func TestValidateUA2_RoleMapping(t *testing.T) {
	const (
		foo  = "/S /Foo /NS 22 0 R"
		noNS = "/S /Custom"
	)
	noURI := map[int]string{22: "<< /Type /Namespace /RoleMapNS << /Foo [/Bar 22 0 R] /Bar [/P 20 0 R] >> >>"}
	// chain301 maps /N0 through a namespace per step to the PDF 2.0 /P.
	var chain301 []rawObj
	for i := range 301 {
		target := fmt.Sprintf("[/N%d %d 0 R]", i+1, 1001+i)
		if i == 300 {
			target = "[/P 20 0 R]"
		}
		chain301 = append(chain301, rawObj{1000 + i, fmt.Sprintf("<< /NS (http://example.com/n%d) /RoleMapNS << /N%d %s >> >>", i, i, target)})
	}
	cases := []struct {
		name string
		elem string
		tree ua2Tree
		want string // "" for no finding, else a key of ua2Clause or "any"
	}{
		// /RoleMap in the default namespace.
		{"default, mapped to a standard type", noNS, ua2Tree{roleMap: "/Custom /P"}, ""},
		{"default, chain to a standard type", noNS, ua2Tree{roleMap: "/Custom /Other /Other /P"}, ""},
		{"default, not mapped", noNS, ua2Tree{}, "unmapped"},
		{"default, a RoleMap target is a PDF 1.7 type", noNS, ua2Tree{roleMap: "/Custom /Title"}, "mapped"},
		{"default, standard mapped to standard", "/S /P", ua2Tree{roleMap: "/P /Span"}, ""},
		{"default, standard mapped to custom", "/S /P", ua2Tree{roleMap: "/P /Foo"}, "remapped"},
		{"default, standard mapped to an empty name", "/S /P", ua2Tree{roleMap: "/P /"}, "any"},
		{"default, first standard type counts before a custom one", noNS, ua2Tree{roleMap: "/Custom /Span /Span /Foo"}, ""},
		{"default, first standard type counts before an empty name", noNS, ua2Tree{roleMap: "/Custom /P /P /"}, ""},
		{"default, standard mapped to itself", "/S /P", ua2Tree{roleMap: "/P /P"}, "cycle"},
		{"default, cycle of standard types", "/S /P", ua2Tree{roleMap: "/P /Span /Span /P"}, "cycle"},
		{"default, cycle of custom types", noNS, ua2Tree{roleMap: "/Custom /Other /Other /Custom"}, "cycle"},
		{"default, cycle that does not include the start", noNS, ua2Tree{roleMap: "/Custom /B /B /C /C /B"}, "cycle"},
		{"default, cycle no element reaches", "/S /P", ua2Tree{roleMap: "/X /Y /Y /X"}, ""},

		// The PDF 1.7 namespace named explicitly.
		{"PDF 1.7 dictionary without RoleMapNS reads RoleMap", "/S /Custom /NS 21 0 R", ua2Tree{roleMap: "/Custom /P"}, ""},
		{"PDF 1.7 dictionary without RoleMapNS sees a RoleMap cycle", "/S /P /NS 21 0 R", ua2Tree{roleMap: "/P /Span /Span /P"}, "cycle"},
		{"PDF 1.7 dictionary with RoleMapNS does not read RoleMap", "/S /Custom /NS 21 0 R",
			ua2Tree{roleMap: "/Custom /P", roleMapNS: map[int]string{21: "/Else /P"}}, "unmapped"},
		{"PDF 1.7 dictionary with an empty RoleMapNS does not read RoleMap", "/S /Custom /NS 21 0 R",
			ua2Tree{roleMap: "/Custom /P", roleMapNS: map[int]string{21: ""}}, "unmapped"},
		{"PDF 1.7 dictionary with a RoleMapNS that is not a dictionary reads RoleMap", "/S /Custom /NS 21 0 R",
			ua2Tree{roleMap: "/Custom /P", bodies: map[int]string{21: "<< /NS (http://iso.org/pdf/ssn) /RoleMapNS (x) >>"}}, ""},
		{"a single name in the PDF 1.7 dictionary stays in that namespace", "/S /Custom /NS 21 0 R",
			ua2Tree{roleMapNS: map[int]string{21: "/Custom /P"}}, "same"},
		{"PDF 1.7 dictionary with a null RoleMapNS value does not read RoleMap", "/S /Custom /NS 21 0 R",
			ua2Tree{roleMap: "/Custom /P", roleMapNS: map[int]string{21: "/Custom null"}}, "unmapped"},
		{"PDF 1.7 dictionary with a dangling RoleMapNS value does not read RoleMap", "/S /Custom /NS 21 0 R",
			ua2Tree{roleMap: "/Custom /P", roleMapNS: map[int]string{21: "/Custom 99 0 R"}}, "unmapped"},

		// /RoleMapNS of a custom namespace.
		{"RoleMap is not read for a custom namespace", "/S /Custom /NS 22 0 R", ua2Tree{roleMap: "/Custom /P"}, "unmapped"},
		{"mapped to a PDF 2.0 type", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/P 20 0 R]"}}, ""},
		{"mapped to a type that is not PDF 2.0", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Quote 20 0 R]"}}, "mapped"},
		{"chain through a second namespace", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]", 23: "/Bar [/P 20 0 R]"}}, ""},
		{"chain that ends in a second namespace", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]"}}, "mapped"},
		{"same name in another namespace", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Foo 23 0 R]", 23: "/Foo [/P 20 0 R]"}}, ""},
		{"items past the second are ignored", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/P 20 0 R /Extra 23 0 R]"}}, ""},
		{"single name is a PDF 1.7 type", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo /P"}}, ""},
		{"single name that is only a PDF 2.0 type", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo /Title"}}, "mapped"},
		{"single name continues through RoleMap", foo, ua2Tree{roleMap: "/Custom /P", roleMapNS: map[int]string{22: "/Foo /Custom"}}, ""},
		{"RoleMap self-mapping past the first standard type", foo, ua2Tree{roleMap: "/P /P", roleMapNS: map[int]string{22: "/Foo /P"}}, ""},
		{"RoleMap cycle past the first standard type", foo, ua2Tree{roleMap: "/P /Span /Span /P", roleMapNS: map[int]string{22: "/Foo /P"}}, ""},
		{"RoleMap cycle with no standard type before it", foo,
			ua2Tree{roleMap: "/Custom /Other /Other /Custom", roleMapNS: map[int]string{22: "/Foo /Custom"}}, "cycle"},
		{"PDF 2.0 type mapped to a PDF 1.7 type", "/S /P /NS 20 0 R", ua2Tree{roleMapNS: map[int]string{20: "/P [/Quote 21 0 R]"}}, ""},
		{"PDF 2.0 P mapped to PDF 1.7 P", "/S /P /NS 20 0 R", ua2Tree{roleMapNS: map[int]string{20: "/P [/P 21 0 R]"}}, ""},
		{"PDF 2.0 type mapped to a custom type", "/S /P /NS 20 0 R", ua2Tree{roleMapNS: map[int]string{20: "/P [/Foo 22 0 R]"}}, "remapped"},
		{"MathML type mapped to a custom type", "/S /math /NS 24 0 R", ua2Tree{roleMapNS: map[int]string{24: "/math [/Foo 22 0 R]"}}, "remapped"},
		{"mapped to an empty name", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo /"}}, "any"},
		{"chain over 301 namespaces", "/S /N0 /NS 1000 0 R", ua2Tree{extra: chain301}, ""},

		// Cycles and mappings inside one namespace.
		{"cycle of two namespaces", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]", 23: "/Bar [/Foo 22 0 R]"}}, "cycle"},
		{"type mapped to itself", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Foo 22 0 R]"}}, "cycle"},
		{"cycle that does not include the start", foo,
			ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]", 23: "/Bar [/Baz 25 0 R]", 25: "/Baz [/Bar 23 0 R]"}}, "cycle"},
		{"cycle past a standard type is one finding", "/S /P /NS 20 0 R",
			ua2Tree{roleMapNS: map[int]string{20: "/P [/Foo 22 0 R]", 22: "/Foo [/P 20 0 R]"}}, "cycle"},
		{"another type of the same namespace", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 22 0 R] /Bar [/P 20 0 R]"}}, "same"},
		{"back to the first namespace through a second", foo,
			ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R] /Baz [/P 20 0 R]", 23: "/Bar [/Baz 22 0 R]"}}, "same"},
		{"two types of a namespace the walk passes through", foo,
			ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]", 23: "/Bar [/Baz 23 0 R] /Baz [/P 20 0 R]"}}, "same"},
		{"RoleMap returns to the standard type the walk started at", "/S /P /NS 21 0 R",
			ua2Tree{roleMap: "/Custom /P", roleMapNS: map[int]string{21: "/P [/Foo 22 0 R]", 22: "/Foo /Custom"}}, "same"},
		{"PDF 2.0 type mapped to a PDF 2.0 type", "/S /P /NS 20 0 R", ua2Tree{roleMapNS: map[int]string{20: "/P [/Span 20 0 R]"}}, "same"},
		{"MathML type mapped to a MathML type", "/S /math /NS 24 0 R", ua2Tree{roleMapNS: map[int]string{24: "/math [/mrow 24 0 R]"}}, "same"},
		{"two dictionaries with one URI are one namespace", foo, ua2Tree{
			bodies:    map[int]string{23: "<< /Type /Namespace /NS (http://example.com/a) /RoleMapNS << /Bar [/P 20 0 R] >> >>"},
			roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]"}}, "same"},
		{"same name in two dictionaries with one URI", foo, ua2Tree{
			bodies:    map[int]string{23: "<< /Type /Namespace /NS (http://example.com/a) /RoleMapNS << /Foo [/P 20 0 R] >> >>"},
			roleMapNS: map[int]string{22: "/Foo [/Foo 23 0 R]"}}, "cycle"},
		{"RoleMapNS cycle no element reaches", "/S /P /NS 20 0 R",
			ua2Tree{roleMapNS: map[int]string{22: "/X [/Y 23 0 R]", 23: "/Y [/X 22 0 R]"}}, ""},

		// RoleMap entries that do not apply to the element's namespace.
		{"RoleMap cycle on the name of a PDF 2.0 type", "/S /P /NS 20 0 R", ua2Tree{roleMap: "/P /Foo /Foo /P"}, ""},
		{"RoleMap self-mapping on the name of a PDF 2.0 type", "/S /P /NS 20 0 R", ua2Tree{roleMap: "/P /P"}, ""},
		{"RoleMap self-mapping on the name of a mapped custom type", foo,
			ua2Tree{roleMap: "/Foo /Foo", roleMapNS: map[int]string{22: "/Foo [/P 20 0 R]"}}, ""},

		// Namespace dictionaries without an /NS string.
		{"no URI, mapping inside the dictionary", foo, ua2Tree{bodies: noURI}, ""},
		{"no URI, a PDF 1.7 type", "/S /Quote /NS 22 0 R", ua2Tree{bodies: noURI}, ""},
		{"no URI, a PDF 2.0 type", "/S /Title /NS 22 0 R", ua2Tree{bodies: noURI}, "unmapped"},
		{"no URI, RoleMap is not read", "/S /Custom /NS 22 0 R", ua2Tree{roleMap: "/Custom /P", bodies: map[int]string{22: "<< /Type /Namespace >>"}}, "unmapped"},
		{"no URI, type mapped to itself", foo, ua2Tree{bodies: map[int]string{22: "<< /Type /Namespace /RoleMapNS << /Foo [/Foo 22 0 R] >> >>"}}, "cycle"},
		{"no URI, cycle through a second such dictionary", foo, ua2Tree{bodies: map[int]string{
			22: "<< /Type /Namespace /RoleMapNS << /Foo [/Bar 23 0 R] >> >>",
			23: "<< /Type /Namespace /NS /NotAString /RoleMapNS << /Bar [/Foo 22 0 R] >> >>"}}, "cycle"},
		{"no URI, standard type mapped to itself", "/S /P /NS 22 0 R",
			ua2Tree{bodies: map[int]string{22: "<< /Type /Namespace /RoleMapNS << /P [/P 22 0 R] >> >>"}}, "cycle"},
		{"no URI, cycle of standard types", "/S /P /NS 22 0 R",
			ua2Tree{bodies: map[int]string{22: "<< /Type /Namespace /RoleMapNS << /P [/Span 22 0 R] /Span [/P 22 0 R] >> >>"}}, "cycle"},
		{"no URI, same name in a second such dictionary", foo, ua2Tree{bodies: map[int]string{
			22: "<< /Type /Namespace /RoleMapNS << /Foo [/Foo 23 0 R] >> >>",
			23: "<< /Type /Namespace /RoleMapNS << /Foo [/P 20 0 R] >> >>"}}, ""},

		// /NS entries that lead to no dictionary use the default namespace.
		{"NS null", "/S /Custom /NS null", ua2Tree{roleMap: "/Custom /P"}, ""},
		{"NS dangling reads RoleMap", "/S /Custom /NS 99 0 R", ua2Tree{roleMap: "/Custom /P"}, ""},
		{"NS dangling, a PDF 2.0 type", "/S /Title /NS 99 0 R", ua2Tree{}, "unmapped"},
		{"NS a name", "/S /Quote /NS /X", ua2Tree{}, ""},
		{"NS an array", "/S /Quote /NS [20 0 R]", ua2Tree{}, ""},
		{"NS a stream", "/S /Title /NS 30 0 R", ua2Tree{extra: []rawObj{{30, "<< /NS (http://iso.org/pdf2/ssn) /Length 1 >>\nstream\nx\nendstream"}}}, "unmapped"},
		{"NS a direct dictionary is used", "/S /Title /NS << /NS (http://iso.org/pdf2/ssn) >>", ua2Tree{}, ""},
		{"NS a direct dictionary with a RoleMapNS", "/S /Foo /NS << /NS (http://example.com/d) /RoleMapNS << /Foo [/P 20 0 R] >> >>", ua2Tree{}, ""},

		// Malformed /RoleMapNS values.
		{"array whose second item is a name", foo, ua2Tree{roleMap: "/Custom /P", roleMapNS: map[int]string{22: "/Foo [/Custom /X]"}}, ""},
		{"array whose second item is null", foo, ua2Tree{roleMap: "/Custom /P", roleMapNS: map[int]string{22: "/Foo [/Custom null]"}}, ""},
		{"array whose second item dangles", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Quote 99 0 R]"}}, ""},
		{"array whose second item dangles, a PDF 2.0 type", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Title 99 0 R]"}}, "mapped"},
		{"array whose second item dangles, name continues through RoleMap", foo,
			ua2Tree{roleMap: "/Custom /P", roleMapNS: map[int]string{22: "/Foo [/Custom 99 0 R]"}}, ""},
		{"array whose second item is a direct dictionary", foo,
			ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Title << /NS (http://iso.org/pdf2/ssn) >>]"}}, ""},
		{"array whose first item is not a name", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [(P) 20 0 R]"}}, "badvalue"},
		{"array of one item", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/P]"}}, "badvalue"},
		{"string value", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo (P)"}}, "badvalue"},
		{"string value on a standard type is no mapping", "/S /P /NS 20 0 R", ua2Tree{roleMapNS: map[int]string{20: "/P (Foo)"}}, ""},
		{"array of one item on a standard type is no mapping", "/S /P /NS 20 0 R", ua2Tree{roleMapNS: map[int]string{20: "/P [/Foo]"}}, ""},
		{"string value further along", foo, ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]", 23: "/Bar (P)"}}, "badvalue"},
		{"RoleMapNS not a dictionary", foo, ua2Tree{bodies: map[int]string{22: "<< /NS (http://example.com/a) /RoleMapNS [/Foo /P] >>"}}, "unmapped"},
		{"RoleMapNS not a dictionary, standard type", "/S /P /NS 20 0 R",
			ua2Tree{bodies: map[int]string{20: "<< /NS (http://iso.org/pdf2/ssn) /RoleMapNS [/P /Foo] >>"}}, ""},

		// Indirect and escaped forms.
		{"indirect RoleMapNS, value, name", foo, ua2Tree{
			bodies: map[int]string{22: "<< /NS (http://example.com/a) /RoleMapNS 30 0 R >>"},
			extra:  []rawObj{{30, "<< /Foo 31 0 R >>"}, {31, "[32 0 R 20 0 R]"}, {32, "/P"}}}, ""},
		{"names written with hex escapes", "/S /F#6fo /NS 22 0 R", ua2Tree{roleMapNS: map[int]string{22: "/#46oo [/#50 20 0 R]"}}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.tree.elems = []string{tc.elem}
			ps := ua2TypeFindings(t, tc.tree)
			if tc.want == "" {
				if len(ps) != 0 {
					t.Errorf("findings = %+v, want none", ps)
				}
				return
			}
			if len(ps) != 1 {
				t.Fatalf("findings = %+v, want exactly one", ps)
			}
			if ps[0].ObjRef != "11 0 R" || ps[0].ObjNodeID != "obj:0:11" {
				t.Errorf("finding %+v, want it on 11 0 R", ps[0])
			}
			ua2RequireOutcome(t, ps[0], tc.want)
		})
	}
}

func TestValidateUA2_TypeMessagesNameTypeAndNamespace(t *testing.T) {
	const at = "structure element 11 0 R /S /Foo in namespace http://example.com/a"
	cases := []struct {
		name string
		elem string
		tree ua2Tree
		want []string
	}{
		{"mapped", "/S /Foo /NS 22 0 R", ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]"}},
			[]string{at, "is role mapped to /Bar in namespace http://example.com/b, which is not a standard structure type"}},
		{"cycle past the start", "/S /Foo /NS 22 0 R",
			ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]", 23: "/Bar [/Baz 25 0 R]", 25: "/Baz [/Bar 23 0 R]"}},
			[]string{at, "role mapping returns to /Bar in namespace http://example.com/b"}},
		{"same namespace", "/S /Foo /NS 22 0 R", ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 22 0 R]"}},
			[]string{at, "is role mapped to /Bar in the same namespace"}},
		{"same namespace past the start", "/S /Foo /NS 22 0 R",
			ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]", 23: "/Bar [/Baz 23 0 R]"}},
			[]string{at, "is role mapped to /Bar in namespace http://example.com/b and from there to /Baz in the same namespace"}},
		{"bad value past the start", "/S /Foo /NS 22 0 R",
			ua2Tree{roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]", 23: "/Bar [/P]"}},
			[]string{at, "is role mapped to /Bar in namespace http://example.com/b, which is not a standard structure type, and /RoleMapNS maps /Bar to an array"}},
		{"empty name", "/S /Foo /NS 22 0 R", ua2Tree{roleMapNS: map[int]string{22: "/Foo /"}},
			[]string{at, "is role mapped to an empty name in the default namespace, which is not a standard structure type"}},
		{"bad value", "/S /Foo /NS 22 0 R", ua2Tree{roleMapNS: map[int]string{22: "/Foo (P)"}},
			[]string{at, "/RoleMapNS maps /Foo to a string, not a name or an array of a name and a namespace"}},
		{"bad RoleMap value", "/S /Foo", ua2Tree{roleMap: "/Foo (P)"},
			[]string{"structure element 11 0 R /S /Foo in the default namespace", "/RoleMap maps /Foo to a string"}},
		{"bad RoleMap value of a name that is not UTF-8", "/S /Bad#ff", ua2Tree{roleMap: "/Bad#ff (P)"},
			[]string{"/RoleMap maps /Bad#ff to a string"}},
		{"empty NS string", "/S /Foo /NS 22 0 R", ua2Tree{bodies: map[int]string{22: "<< /NS () >>"}},
			[]string{"structure element 11 0 R /S /Foo in the namespace with an empty /NS string"}},
		{"remapped", "/S /P /NS 20 0 R", ua2Tree{roleMapNS: map[int]string{20: "/P [/Foo 22 0 R]"}},
			[]string{"structure element 11 0 R /S /P in namespace http://iso.org/pdf2/ssn",
				"is a standard structure type that role mapping takes to /Foo in namespace http://example.com/a, which is not one"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.tree.elems = []string{tc.elem}
			ps := ua2TypeFindings(t, tc.tree)
			if len(ps) != 1 {
				t.Fatalf("findings = %+v, want exactly one", ps)
			}
			for _, w := range tc.want {
				if !strings.Contains(ps[0].Message, w) {
					t.Errorf("message %q does not contain %q", ps[0].Message, w)
				}
			}
			assertHonestText(t, "message", ps[0].Message)
		})
	}
}

func TestValidateUA2_MessagesFromFileTextAreASCII(t *testing.T) {
	ps := ua2TypeFindings(t, ua2Tree{
		elems:  []string{"/S /Caf#c3#a9 /NS 22 0 R", "/S /Bad#ff /NS 22 0 R"},
		bodies: map[int]string{22: `<< /NS (\357\273\277http://example.com/caf\303\251\001) >>`},
	})
	if len(ps) != 2 {
		t.Fatalf("findings = %+v, want two", ps)
	}
	for _, p := range ps {
		assertHonestText(t, "message", p.Message)
		if strings.ContainsAny(p.Message, "\x01\n") {
			t.Errorf("message %q has a control character", p.Message)
		}
	}
}

func TestValidateUA2_ElementsUnderDirectAndNestedKids(t *testing.T) {
	ps := ua2TypeFindings(t, ua2Tree{
		elems: []string{"/S /P /NS 20 0 R /K [<< /S /Foo /NS 22 0 R >> [30 0 R]]"},
		extra: []rawObj{{30, "<< /Type /StructElem /S /Foo /NS 22 0 R /P 11 0 R >>"}},
	})
	if len(ps) != 1 {
		t.Fatalf("findings = %+v, want one for the direct element and none for the one in a nested array", ps)
	}
	if ps[0].ObjRef != "" || ps[0].ObjNodeID != "" || !strings.Contains(ps[0].Message, "direct structure element at /K index 0 of 11 0 R") {
		t.Errorf("finding %+v, want a document-level one naming the direct element's position", ps[0])
	}
	ua2RequireOutcome(t, ps[0], "unmapped")
}

func TestValidateUA2_OneFindingPerElementInTreeOrder(t *testing.T) {
	ps := ua2TypeFindings(t, ua2Tree{
		elems:     []string{"/S /Foo /NS 22 0 R", "/S /P /NS 20 0 R", "/S /Foo /NS 22 0 R", "/S /Foo /NS 23 0 R"},
		roleMapNS: map[int]string{23: "/Foo [/P 20 0 R]"},
	})
	var refs []string
	for _, p := range ps {
		refs = append(refs, p.ObjRef)
	}
	if !sort.StringsAreSorted(refs) || strings.Join(refs, ",") != "11 0 R,13 0 R" {
		t.Errorf("findings on %v, want 11 0 R and 13 0 R", refs)
	}
}
