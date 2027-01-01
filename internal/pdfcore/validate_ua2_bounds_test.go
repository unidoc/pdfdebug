package pdfcore

import (
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// Hostile role mappings under pdfua-2-structural: long chains, cycles that
// have no namespace URI to compare, and oversized names.

// ua2MaxSteps is how many role mappings one element's walk follows.
const ua2MaxSteps = 1000

// ua2Chain returns a /RoleMapNS or /RoleMap body mapping /C0 to /C1 and so on
// for n mappings, the last one to last. item renders a target name.
func ua2Chain(n int, last string, item func(name string) string) string {
	var b strings.Builder
	for i := 0; i < n-1; i++ {
		fmt.Fprintf(&b, "/C%d %s ", i, item(fmt.Sprintf("/C%d", i+1)))
	}
	fmt.Fprintf(&b, "/C%d %s", n-1, last)
	return b.String()
}

// ua2ChainTrees returns the same n-step chain to /P through the /RoleMapNS of
// a namespace dictionary with no /NS string, whose types may map to each
// other, and through /RoleMap.
func ua2ChainTrees(n int, elem func(ns string) []string) map[string]ua2Tree {
	inNS := func(name string) string { return "[" + name + " 22 0 R]" }
	return map[string]ua2Tree{
		"RoleMapNS": {
			elems:  elem(" /NS 22 0 R"),
			bodies: map[int]string{22: "<< /Type /Namespace /RoleMapNS << " + ua2Chain(n, "[/P 20 0 R]", inNS) + " >> >>"},
		},
		"RoleMap": {elems: elem(""), roleMap: ua2Chain(n, "/P", func(name string) string { return name })},
	}
}

func TestValidateUA2_RoleMappingStepLimit(t *testing.T) {
	first := func(ns string) []string { return []string{"/S /C0" + ns} }
	for name, tree := range ua2ChainTrees(ua2MaxSteps, first) {
		t.Run(name+" at the limit", func(t *testing.T) {
			if ps := ua2TypeFindings(t, tree); len(ps) != 0 {
				t.Errorf("findings = %+v, want none for %d steps", ps, ua2MaxSteps)
			}
		})
	}
	// A /RoleMap entry past the standard type a /RoleMapNS chain ends at is not
	// a step.
	t.Run("RoleMapNS at the limit, RoleMap goes on", func(t *testing.T) {
		inNS := func(name string) string { return "[" + name + " 22 0 R]" }
		if ps := ua2TypeFindings(t, ua2Tree{elems: first(" /NS 22 0 R"), roleMap: "/P /Span",
			bodies: map[int]string{22: "<< /RoleMapNS << " + ua2Chain(ua2MaxSteps, "/P", inNS) + " >> >>"}}); len(ps) != 0 {
			t.Errorf("findings = %+v, want none", ps)
		}
	})
	for name, tree := range ua2ChainTrees(ua2MaxSteps+1, first) {
		t.Run(name+" one step more", func(t *testing.T) {
			ps := ua2TypeFindings(t, tree)
			if len(ps) != 1 {
				t.Fatalf("findings = %+v, want one for %d steps", ps, ua2MaxSteps+1)
			}
			ua2RequireOutcome(t, ps[0], "limit")
		})
	}
}

// A mapping inside one namespace is reported whether or not the chain is
// longer than the walk follows; a cycle past the limit is not looked for.
func TestValidateUA2_SameNamespaceMappingWinsOverTheStepLimit(t *testing.T) {
	inNS := func(name string) string { return "[" + name + " 22 0 R]" }
	for _, n := range []int{ua2MaxSteps, ua2MaxSteps + 1, 2 * ua2MaxSteps} {
		for _, last := range []string{"[/P 20 0 R]", "[/C0 22 0 R]"} {
			want := "same"
			if n == ua2MaxSteps && last == "[/C0 22 0 R]" {
				want = "cycle"
			}
			ps := ua2TypeFindings(t, ua2Tree{elems: []string{"/S /C0 /NS 22 0 R"}, roleMapNS: map[int]string{22: ua2Chain(n, last, inNS)}})
			if len(ps) != 1 {
				t.Fatalf("%d steps to %s: findings = %+v, want exactly one", n, last, ps)
			}
			ua2RequireOutcome(t, ps[0], want)
		}
	}
}

// keepReport returns a walker factory that stores its walker's report in rep.
func keepReport(rep **StructureReport) func(*pdfcpu_model.Context) *structureWalker {
	return func(ctx *pdfcpu_model.Context) *structureWalker {
		w := newStructureWalker(ctx)
		*rep = w.report
		return w
	}
}

// ua2ValidateKeepingReport validates pdf and also returns the structure report
// the rules read.
func ua2ValidateKeepingReport(t *testing.T, pdf []byte) (*ValidationResult, *StructureReport) {
	t.Helper()
	ins, _ := openUnvalidated(t, pdf)
	var rep *StructureReport
	res, err := ins.validate("raw", ua2Profile, keepReport(&rep))
	if err != nil {
		t.Fatalf("validate: %v", err)
	}
	return res, rep
}

func TestValidateUA2_LongChainWithOneElementPerTypeStaysLinear(t *testing.T) {
	const chain = 3000
	perType := func(ns string) []string {
		elems := make([]string, chain)
		for i := range elems {
			elems[i] = fmt.Sprintf("/S /C%d%s", i, ns)
		}
		return elems
	}
	for name, tree := range ua2ChainTrees(chain, perType) {
		t.Run(name, func(t *testing.T) {
			pdf := tree.pdf()
			var before, after runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&before)
			res, rep := ua2ValidateKeepingReport(t, pdf)
			runtime.GC()
			runtime.ReadMemStats(&after)

			ps := uaFindings(res, "struct-type-standard")
			if len(ps) != chain-ua2MaxSteps {
				t.Fatalf("%d struct-type-standard findings, want %d, one per element over the limit", len(ps), chain-ua2MaxSteps)
			}
			for i, p := range ps {
				if want := fmt.Sprintf("%d 0 R", ua2ElemNum(i)); p.ObjRef != want || !strings.Contains(p.Message, ua2Clause["limit"]) {
					t.Fatalf("finding %d = %+v, want the step limit on %s", i, p, want)
				}
			}
			if grew := int64(after.HeapAlloc) - int64(before.HeapAlloc); grew > 40<<20 {
				t.Errorf("result and structure report retain %d MB, want under 40 MB", grew>>20)
			}
			runtime.KeepAlive(rep)
			runtime.KeepAlive(res)
		})
	}
}

// requireEnds fails when fn is still running after a minute, so a walk that
// never ends fails its test instead of the whole package.
func requireEnds(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	select {
	case <-done:
	case <-time.After(time.Minute):
		t.Fatal("the run does not end")
	}
}

func TestValidateUA2_CyclesEnd(t *testing.T) {
	direct := func(inner string) string { return "/S /Foo /NS << /RoleMapNS << /Foo [/Bar " + inner + "] >> >>" }
	cases := []struct {
		name string
		tree ua2Tree
	}{
		{"across namespaces", ua2Tree{elems: []string{"/S /Foo /NS 22 0 R"},
			roleMapNS: map[int]string{22: "/Foo [/Bar 23 0 R]", 23: "/Bar [/Baz 25 0 R]", 25: "/Baz [/Foo 22 0 R]"}}},
		{"through dictionaries without an NS string", ua2Tree{elems: []string{"/S /Foo /NS 22 0 R"}, bodies: map[int]string{
			22: "<< /RoleMapNS << /Foo [/Bar 23 0 R] >> >>", 23: "<< /RoleMapNS << /Bar [/Foo 22 0 R] >> >>"}}},
		{"through a direct dictionary", ua2Tree{elems: []string{direct("22 0 R")},
			bodies: map[int]string{22: "<< /RoleMapNS << /Bar [/Baz 23 0 R] >> >>", 23: "<< /RoleMapNS << /Baz [/Bar 22 0 R] >> >>"}}},
		{"through a direct dictionary read again from a shared RoleMapNS", ua2Tree{elems: []string{"/S /Foo /NS << /RoleMapNS 30 0 R >>"},
			extra: []rawObj{{30, "<< /Foo [/Foo << /RoleMapNS 30 0 R >>] >>"}}}},
		{"through a direct dictionary in an array", ua2Tree{elems: []string{"/S /Foo /NS 22 0 R"},
			bodies: map[int]string{22: "<< /RoleMapNS << /Foo [/Bar << /RoleMapNS << /Bar [/Foo 22 0 R] >> >>] >> >>"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ins, _ := openUnvalidated(t, tc.tree.pdf())
			requireEnds(t, func() {
				res, err := ins.Validate("raw", ua2Profile)
				if err != nil {
					t.Errorf("Validate: %v", err)
					return
				}
				ps := uaFindings(res, "struct-type-standard")
				if len(ps) != 1 {
					t.Errorf("findings = %+v, want exactly one", ps)
					return
				}
				ua2RequireOutcome(t, ps[0], "cycle")
			})
		})
	}
}

// ua2AllocatedMB validates the document in ins and returns the result and how
// many MB the run allocated.
func ua2AllocatedMB(t *testing.T, ins *Inspector) (*ValidationResult, uint64) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	res := ua2Validate(t, ins, "raw")
	runtime.ReadMemStats(&after)
	return res, (after.TotalAlloc - before.TotalAlloc) >> 20
}

// Every step of the chain targets its own direct dictionary, all naming one
// 1 MB /NS string.
func TestValidateUA2_LargeSharedNSStringIsNotDecodedPerStep(t *testing.T) {
	const elements = 60
	var m strings.Builder
	elems := make([]string, elements)
	for i := range ua2MaxSteps {
		fmt.Fprintf(&m, "/C%d [/C%d << /NS 30 0 R /RoleMapNS 31 0 R >>] ", i, i+1)
	}
	for i := range elems {
		elems[i] = fmt.Sprintf("/S /C%d /NS << /RoleMapNS 31 0 R >>", i)
	}
	tree := ua2Tree{elems: elems, extra: []rawObj{{30, "(http://example.com/" + strings.Repeat("n", 1<<20) + ")"}, {31, "<< " + m.String() + ">>"}}}
	ins, _ := openUnvalidated(t, tree.pdf())
	res, mb := ua2AllocatedMB(t, ins)
	if ps := uaFindings(res, "struct-type-standard"); len(ps) != elements {
		t.Errorf("%d findings, want %d", len(ps), elements)
	}
	if mb > 200 {
		t.Errorf("the run allocated %d MB, want under 200 MB", mb)
	}
}

// Every element starts the same chain, whose last mapping cannot be read.
func TestValidateUA2_WalkEndingInAReadFailureIsSharedByElements(t *testing.T) {
	const elements = 3000
	for _, panics := range []bool{false, true} {
		t.Run(fmt.Sprintf("panics %v", panics), func(t *testing.T) {
			elems := make([]string, elements)
			for i := range elems {
				elems[i] = "/S /C0 /NS 22 0 R"
			}
			inNS := func(name string) string { return "[" + name + " 22 0 R]" }
			ins, doc := openUnvalidated(t, ua2Tree{elems: elems, extra: []rawObj{{30, "<< >>"}},
				bodies: map[int]string{22: "<< /RoleMapNS << " + ua2Chain(ua2MaxSteps-1, "30 0 R", inNS) + " >> >>"}}.pdf())
			damagedObject(t, doc, 30, errors.New("object stream damaged"), panics)
			res, mb := ua2AllocatedMB(t, ins)
			for _, id := range []string{"struct-type-standard", "struct-namespace"} {
				n := 0
				for _, p := range uaFindings(res, id) {
					if strings.Contains(p.Message, "object stream damaged") {
						n++
					}
				}
				if n != elements {
					t.Errorf("%s reports the read error on %d elements, want %d", id, n, elements)
				}
			}
			if mb > 50 {
				t.Errorf("the run allocated %d MB, want under 50 MB", mb)
			}
		})
	}
}

func TestValidateUA2_CycleMessageDoesNotGrowWithTheChain(t *testing.T) {
	const chain = 900
	inNS := func(name string) string { return "[" + name + " 22 0 R]" }
	ps := ua2TypeFindings(t, ua2Tree{elems: []string{"/S /C0 /NS 22 0 R"},
		bodies: map[int]string{22: "<< /RoleMapNS << " + ua2Chain(chain, "[/C500 22 0 R]", inNS) + " >> >>"}})
	if len(ps) != 1 {
		t.Fatalf("findings = %+v, want exactly one", ps)
	}
	ua2RequireOutcome(t, ps[0], "cycle")
	if !strings.Contains(ps[0].Message, "/C500") || len(ps[0].Message) > 500 {
		t.Errorf("message of %d bytes %q, want a short one naming /C500", len(ps[0].Message), ps[0].Message)
	}
}

func TestValidateUA2_LongNamesAndURIsAreCutInMessages(t *testing.T) {
	long := strings.Repeat("n", 5000)
	tree := ua2Tree{
		namespaces: "/Namespaces [20 0 R] ",
		elems:      []string{"/S 30 0 R /NS 22 0 R", "/S 30 0 R /NS 22 0 R"},
		bodies:     map[int]string{22: "<< /NS (http://example.com/" + long + ") >>"},
		extra:      []rawObj{{30, "/" + long}},
	}
	res := ua2Run(t, tree.pdf())
	for id, want := range map[string]int{"struct-type-standard": 2, "struct-namespace": 1} {
		ps := uaFindings(res, id)
		if len(ps) != want {
			t.Errorf("%s findings = %d, want %d", id, len(ps), want)
		}
		for _, p := range ps {
			if len(p.Message) > 1000 || !strings.Contains(p.Message, "...") {
				t.Errorf("%s message has %d bytes, want the long text cut with ...", id, len(p.Message))
			}
		}
	}
}

func TestShortText_DoesNotCutInsideACharacter(t *testing.T) {
	head := strings.Repeat("a", maxShownText-1)
	got := shortText(head+"\u00e9b", func(s string) string { return s })
	if want := head + "..."; got != want {
		t.Errorf("shortText = %q, want %q", got, want)
	}
}

// Every type maps to one large name that is not valid UTF-8, whose printed
// form is far slower to build than the name is to look up.
func TestValidateUA2_LargeTargetNameIsNotPrintedPerType(t *testing.T) {
	const types = 1000
	var m strings.Builder
	elems := make([]string, types)
	for i := range elems {
		fmt.Fprintf(&m, "/A%d 30 0 R ", i)
		elems[i] = fmt.Sprintf("/S /A%d /NS 22 0 R", i)
	}
	tree := ua2Tree{elems: elems, roleMapNS: map[int]string{22: m.String()}, extra: []rawObj{{30, "/" + strings.Repeat("\xff", 1<<20)}}}
	ins, _ := openUnvalidated(t, tree.pdf())
	res, mb := ua2AllocatedMB(t, ins)
	if ps := uaFindings(res, "struct-type-standard"); len(ps) != types {
		t.Errorf("%d findings, want %d", len(ps), types)
	}
	if mb > 200 {
		t.Errorf("the run allocated %d MB, want under 200 MB", mb)
	}
}
