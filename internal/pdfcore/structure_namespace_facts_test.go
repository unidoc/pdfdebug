package pdfcore

import (
	"testing"
	"unsafe"
)

// Walker facts behind the namespaced type check: when they are filled, and
// that elements with one /S and one namespace share a walk.

// ua2FactElements returns every element of rep in tree order.
func ua2FactElements(rep *StructureReport) []*StructElem {
	var out []*StructElem
	eachKid(rep.Elements, func(k *StructKid) {
		if k.Element != nil {
			out = append(out, k.Element)
		}
	})
	return out
}

func TestStructureWalk_NamespaceFactsAreFilledOnlyForPDFUA2(t *testing.T) {
	pdf := ua2Tree{elems: []string{"/S /Foo /NS 22 0 R", "/S /P /NS /X"}}.pdf()

	_, rep := ua2ValidateKeepingReport(t, pdf)
	es := ua2FactElements(rep)
	if len(es) != 3 {
		t.Fatalf("report has %d elements, want 3", len(es))
	}
	if es[0].nsErr != "" || es[0].nsTypeErr != "" || es[1].nsTypeErr == "" || es[2].nsErr == "" || es[2].nsTypeErr != "" {
		t.Errorf("facts after a %s run: %+v %+v %+v", ua2Profile, *es[0], *es[1], *es[2])
	}
	for _, e := range es {
		if e.roleNames != nil {
			t.Errorf("%s walks the /RoleMap of %s by name alone: %q", ua2Profile, e.Ref, e.roleNames)
		}
	}

	ins, _ := openUnvalidated(t, pdf)
	var ua1 *StructureReport
	if _, err := ins.validate("raw", ProfilePDFUA1Structural, keepReport(&ua1)); err != nil {
		t.Fatalf("validate: %v", err)
	}
	for name, rep := range map[string]*StructureReport{"GetStructure": getStructure(t, ins, "raw"), "pdfua-1-structural": ua1} {
		for _, e := range ua2FactElements(rep) {
			if e.roleNames == nil {
				t.Errorf("%s does not walk the /RoleMap of %s", name, e.Ref)
			}
			if e.nsErr != "" || e.nsTypeErr != "" {
				t.Errorf("%s fills the namespace facts of %s: nsErr %q nsTypeErr %q", name, e.Ref, e.nsErr, e.nsTypeErr)
			}
		}
	}
}

func TestStructureWalk_ElementsWithOneTypeAndNamespaceShareOneWalk(t *testing.T) {
	const elements = 3000
	shared := func(ns string) []string {
		elems := make([]string, elements)
		for i := range elems {
			elems[i] = "/S /C0" + ns
		}
		return elems
	}
	for name, tree := range ua2ChainTrees(2*ua2MaxSteps, shared) {
		t.Run(name, func(t *testing.T) {
			_, rep := ua2ValidateKeepingReport(t, tree.pdf())
			results := map[*byte]int{}
			for _, e := range ua2FactElements(rep)[1:] {
				if e.nsTypeErr == "" {
					t.Fatalf("element %s has no type fault, want the step limit", e.Ref)
				}
				results[unsafe.StringData(e.nsTypeErr)]++
			}
			if len(results) != 1 {
				t.Errorf("%d elements hold %d separate walk results, want one shared", elements, len(results))
			}
		})
	}
}
