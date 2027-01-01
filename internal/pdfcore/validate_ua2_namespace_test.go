package pdfcore

import (
	"strings"
	"testing"
)

// struct-namespace: the /NS of each element is a reference to a namespace
// dictionary that has an /NS string and is listed in the root's /Namespaces.

// ua2NamespaceFindings validates tree and returns the struct-namespace
// findings, checking that they number len(refs), are warnings, and point at
// refs in order ("" for a document-level finding).
func ua2NamespaceFindings(t *testing.T, tree ua2Tree, refs ...string) []Problem {
	t.Helper()
	res := ua2Run(t, tree.pdf())
	r := uaRuleOf(t, res, "struct-namespace")
	ps := uaFindings(res, "struct-namespace")
	if !r.Evaluated || r.Findings != len(refs) || len(ps) != len(refs) {
		t.Fatalf("struct-namespace = %+v with %+v, want evaluated with findings on %q", r, ps, refs)
	}
	for i, p := range ps {
		id := ""
		if refs[i] != "" {
			id = uaNodeID(t, refs[i])
		}
		if p.Severity != "warning" || p.ObjRef != refs[i] || p.ObjNodeID != id {
			t.Errorf("finding %+v, want a warning on %q", p, refs[i])
		}
		assertHonestText(t, "message", p.Message)
	}
	return ps
}

func TestValidateUA2_UnusableNSOnAnElementIsOneFinding(t *testing.T) {
	stream := rawObj{30, "<< /NS (http://iso.org/pdf2/ssn) /Length 1 >>\nstream\nx\nendstream"}
	cases := []struct {
		name, ns, message string
		// typeFindings is how many struct-type-standard findings /S /Title gets.
		typeFindings int
	}{
		{"name", "/X", "a name", 1},
		{"stream", "30 0 R", "stream", 1},
		{"dangling reference", "99 0 R", "99 0 R", 1},
		{"direct dictionary", "<< /NS (http://iso.org/pdf2/ssn) >>", "direct", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tree := ua2Tree{elems: []string{"/S /Title /NS " + tc.ns, "/S /P /NS 20 0 R"}, extra: []rawObj{stream}}
			p := ua2NamespaceFindings(t, tree, "11 0 R")[0]
			for _, m := range []string{"structure element 11 0 R", "/NS", tc.message} {
				if !strings.Contains(p.Message, m) {
					t.Errorf("message %q does not contain %q", p.Message, m)
				}
			}
			if ps := ua2TypeFindings(t, tree); len(ps) != tc.typeFindings {
				t.Errorf("struct-type-standard findings = %+v, want %d", ps, tc.typeFindings)
			}
		})
	}
}

// Without /NS an element's type has to be, or map to, one that only PDF 1.7
// has. The elements that do not are one finding on the first of them.
func TestValidateUA2_MissingNSIsOneFindingForTheTypesPDF2HasToo(t *testing.T) {
	t.Run("common types", func(t *testing.T) {
		p := ua2NamespaceFindings(t, ua2Tree{
			roleMap: "/Custom /P /Div /Sect /Foo /Quote",
			elems: []string{"/S /Quote", "/S /P", "/S /H1 /NS null", "/S /Custom", "/S /Div", "/S /Foo",
				"/S /P /NS 20 0 R", "/S /P /NS 21 0 R"},
		}, "12 0 R")[0]
		for _, m := range []string{"structure element 12 0 R has no /NS", "maps to /P,", "(all such elements, by type: /H1: 1, /P: 2, /Sect: 1)"} {
			if !strings.Contains(p.Message, m) {
				t.Errorf("message %q does not contain %q", p.Message, m)
			}
		}
	})
	t.Run("types unique to PDF 1.7", func(t *testing.T) {
		ua2NamespaceFindings(t, ua2Tree{roleMap: "/Custom /Note /P /Quote", elems: []string{"/S /BlockQuote", "/S /Custom", "/S /P"}})
	})
	t.Run("type with its own finding", func(t *testing.T) {
		tree := ua2Tree{roleMap: "/P /Foo", elems: []string{"/S /P", "/S /Title"}}
		ua2NamespaceFindings(t, tree)
		if ps := ua2TypeFindings(t, tree); len(ps) != 2 {
			t.Errorf("struct-type-standard findings = %+v, want 2", ps)
		}
	})
}

func TestValidateUA2_NamespaceWithoutAnNSStringIsOneFindingOnTheDictionary(t *testing.T) {
	for name, body := range map[string]string{
		"absent":       "<< /Type /Namespace >>",
		"not a string": "<< /Type /Namespace /NS /http >>",
		"not UTF-8":    `<< /Type /Namespace /NS (\357\273\277http://example.com/\377) >>`,
	} {
		t.Run(name, func(t *testing.T) {
			p := ua2NamespaceFindings(t, ua2Tree{
				elems:  []string{"/S /P /NS 22 0 R", "/S /P /NS 22 0 R", "/S /Sect /NS 22 0 R"},
				bodies: map[int]string{22: body},
			}, "22 0 R")[0]
			if !strings.Contains(p.Message, "/NS") {
				t.Errorf("message %q does not name /NS", p.Message)
			}
		})
	}
}

func TestValidateUA2_NamespaceNotListedIsOneFindingPerDictionary(t *testing.T) {
	elems := []string{"/S /Foo /NS 22 0 R", "/S /Foo /NS 22 0 R", "/S /Foo /NS 23 0 R", "/S /Quote"}
	maps := map[int]string{22: "/Foo [/P 20 0 R]", 23: "/Foo [/P 25 0 R]", 25: "/P [/P 20 0 R]"}
	cases := []struct {
		name, namespaces string
		refs             []string
	}{
		{"one listed", "/Namespaces [20 0 R 22 0 R] ", []string{"23 0 R"}},
		{"none of the custom ones listed", "/Namespaces [20 0 R] ", []string{"22 0 R", "23 0 R"}},
		{"empty array", "/Namespaces [] ", []string{"20 0 R", "22 0 R", "23 0 R"}},
		{"absent", " ", []string{"20 0 R", "22 0 R", "23 0 R"}},
		{"not an array", "/Namespaces 20 0 R ", []string{"20 0 R", "22 0 R", "23 0 R"}},
		{"indirect array", "/Namespaces 30 0 R ", nil},
		{"direct dictionaries with the same URIs", "/Namespaces [20 0 R << /NS (http://example.com/a) >> << /NS (http://example.com/b) >>] ", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ps := ua2NamespaceFindings(t, ua2Tree{
				elems: elems, roleMapNS: maps, namespaces: tc.namespaces,
				extra: []rawObj{{30, "[20 0 R 22 0 R 23 0 R]"}},
			}, tc.refs...)
			for i, p := range ps {
				uri := ua2Namespaces[map[string]int{"20 0 R": 20, "22 0 R": 22, "23 0 R": 23}[tc.refs[i]]]
				if !strings.Contains(p.Message, uri) || !strings.Contains(p.Message, "/Namespaces") {
					t.Errorf("message %q does not name %s and /Namespaces", p.Message, uri)
				}
			}
		})
	}
}

func TestValidateUA2_NamespaceListedThroughAnotherDictionaryWithTheSameURI(t *testing.T) {
	ua2NamespaceFindings(t, ua2Tree{
		namespaces: "/Namespaces [20 0 R 30 0 R] ",
		elems:      []string{"/S /P /NS 22 0 R"},
		extra:      []rawObj{{30, "<< /Type /Namespace /NS <FEFF0068007400740070003A002F002F006500780061006D0070006C0065002E0063006F006D002F0061> >>"}},
	})
}

// Without a URI only the same object counts as listed, and the two faults of
// one dictionary are two findings.
func TestValidateUA2_NamespaceWithoutURIIsListedByObjectOnly(t *testing.T) {
	ps := ua2NamespaceFindings(t, ua2Tree{
		namespaces: "/Namespaces [20 0 R 23 0 R] ",
		elems:      []string{"/S /P /NS 22 0 R", "/S /P /NS 22 0 R"},
		bodies:     map[int]string{22: "<< /Type /Namespace >>", 23: "<< /Type /Namespace >>"},
	}, "22 0 R", "22 0 R")
	if ps[0].Message == ps[1].Message {
		t.Errorf("both findings read %q, want the missing string and the missing listing", ps[0].Message)
	}
}

func TestValidateUA2_RoleMapNSTargetNamespaceUnusableIsOneFindingPerKey(t *testing.T) {
	for name, second := range map[string]string{
		"name": "/X", "null": "null", "dangling": "99 0 R", "direct dictionary": "<< /NS (http://iso.org/pdf2/ssn) >>",
	} {
		t.Run(name, func(t *testing.T) {
			p := ua2NamespaceFindings(t, ua2Tree{
				elems:     []string{"/S /Foo /NS 22 0 R", "/S /Foo /NS 22 0 R", "/S /P /NS 20 0 R"},
				roleMapNS: map[int]string{22: "/Foo [/P " + second + "] /Unused [/P " + second + "]"},
			}, "22 0 R")[0]
			for _, m := range []string{"/RoleMapNS", "/Foo"} {
				if !strings.Contains(p.Message, m) {
					t.Errorf("message %q does not contain %q", p.Message, m)
				}
			}
		})
	}
	t.Run("one key reached from two types", func(t *testing.T) {
		ua2NamespaceFindings(t, ua2Tree{
			elems:     []string{"/S /Foo /NS 22 0 R", "/S /Bar /NS 23 0 R"},
			roleMapNS: map[int]string{22: "/Foo [/P 99 0 R]", 23: "/Bar [/Foo 22 0 R]"},
		}, "22 0 R")
	})
	t.Run("two keys", func(t *testing.T) {
		ua2NamespaceFindings(t, ua2Tree{
			elems:     []string{"/S /Foo /NS 22 0 R", "/S /Bar /NS 22 0 R", "/S /Foo /NS 22 0 R"},
			roleMapNS: map[int]string{22: "/Foo [/P 99 0 R] /Bar [/P 99 0 R]"},
		}, "22 0 R", "22 0 R")
	})
}

// A direct dictionary is no object to report on, so the finding is on each
// element whose mapping goes through it, once per element.
func TestValidateUA2_UnusableTargetInADirectNamespaceIsReportedOnTheElement(t *testing.T) {
	const own = "/NS << /NS (http://example.com/d) /RoleMapNS << /Foo [/P 99 0 R] >> >>"
	for _, tc := range []struct {
		name string
		tree ua2Tree
		// refs are the objects of the findings, target the one that names the
		// unusable target.
		refs   []string
		target int
		names  []string
	}{
		{"element's own", ua2Tree{elems: []string{"/S /Foo " + own, "/S /P /NS 20 0 R"}}, []string{"11 0 R", "11 0 R"}, 1,
			[]string{"structure element 11 0 R", "/Foo in namespace http://example.com/d", "99 0 R"}},
		{"entry not in use", ua2Tree{elems: []string{"/S /P " + own}}, []string{"11 0 R"}, -1, nil},
		{"reached through an indirect one, shared by two elements", ua2Tree{elems: []string{"/S /Foo /NS 22 0 R", "/S /Foo /NS 22 0 R"},
			roleMapNS: map[int]string{22: "/Foo [/Bar << /NS (http://example.com/d) /RoleMapNS << /Bar [/P /X] >> >>]"}},
			[]string{"11 0 R", "12 0 R", "22 0 R"}, 1, []string{"structure element 12 0 R", "/Bar in namespace http://example.com/d", "a name"}},
		{"two on one mapping", ua2Tree{elems: []string{"/S /Foo /NS << /RoleMapNS << /Foo [/Bar << /RoleMapNS << /Bar [/P 99 0 R] >> >>] >> >>"}},
			[]string{"11 0 R", "11 0 R"}, 1, []string{"/Foo in a direct namespace dictionary", "a direct dictionary"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps := ua2NamespaceFindings(t, tc.tree, tc.refs...)
			for _, m := range tc.names {
				if !strings.Contains(ps[tc.target].Message, m) || !strings.Contains(ps[tc.target].Message, "/RoleMapNS") {
					t.Errorf("message %q does not name /RoleMapNS and %q", ps[tc.target].Message, m)
				}
			}
		})
	}
}

func TestValidateUA2_NoNamespacesInTheFileIsOneFinding(t *testing.T) {
	res := ua2Run(t, uaRoleMapPDF("/Custom /P", "P", "Custom"))
	ua2Expect(t, res, map[string]int{"struct-namespace": 1})
}
