package pdfcore

import (
	"fmt"

	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// fieldParent is a walked field that has child fields, with its /Kids.
type fieldParent struct {
	ref  string // "N G R"; empty when the parent is a direct object
	kids pdfcpu_types.Array
}

// fieldPlace records the refs of one listed signature field and the arrays
// they are counted in.
type fieldPlace struct {
	ref     *pdfcpu_types.IndirectRef // nil for a direct field
	kids    pdfcpu_types.Array        // the field's own /Kids
	widgets []pdfcpu_types.IndirectRef
}

// objGenKey identifies an indirect object by number and generation.
type objGenKey struct{ num, gen int }

func objGenOf(r pdfcpu_types.IndirectRef) objGenKey {
	return objGenKey{r.ObjectNumber.Value(), r.GenerationNumber.Value()}
}

// maxRepeatedRefs caps RepeatedRefs per field; the rest are counted in
// RepeatedRefsOmitted.
const maxRepeatedRefs = 32

// countRepeatedRefs sets RepeatedRefs on each entry of sigs, index-aligned
// with places. Counted arrays, in output order: the top-level /AcroForm
// /Fields (the field's ref), the parent's /Kids (the field's ref), the field's
// own /Kids (its widget refs) and each page's /Annots in page order (the
// field's ref and its widget refs). Direct array elements are not counted.
// A field repeated in the /Kids of any walked parent is reported, whichever
// path the walk first reached it by. /Fields, each parent's /Kids and each
// distinct /Annots array are scanned once, and a /Annots array shared by several pages (one indirect array, or
// one page object listed more than once) is reported once, at its first page.
// Each field keeps at most maxRepeatedRefs entries. Caller MUST hold
// doc.pdfMu and run inside safeCall.
func countRepeatedRefs(doc *DocumentState, fields pdfcpu_types.Array, parents []fieldParent, sigs []SignatureField, places []fieldPlace) {
	add := func(i int, r RepeatedRef) {
		if len(sigs[i].RepeatedRefs) < maxRepeatedRefs {
			sigs[i].RepeatedRefs = append(sigs[i].RepeatedRefs, r)
		} else {
			sigs[i].RepeatedRefsOmitted++
		}
	}
	// owners maps each counted ref to the listed fields it belongs to (its
	// own ref, or one of its widgets). A field is listed once per ref even
	// when its /Kids repeats a widget or lists the field itself.
	owners := map[objGenKey][]int{}
	addOwner := func(k objGenKey, i int) {
		if o := owners[k]; len(o) > 0 && o[len(o)-1] == i {
			return
		}
		owners[k] = append(owners[k], i)
	}
	for i, p := range places {
		if p.ref != nil {
			addOwner(objGenOf(*p.ref), i)
		}
		for _, w := range p.widgets {
			addOwner(objGenOf(w), i)
		}
	}

	fieldRepeats := byKey(repeatsIn(fields, "/AcroForm /Fields"))
	byRef := map[objGenKey][]int{}
	for i, p := range places {
		if p.ref != nil {
			k := objGenOf(*p.ref)
			byRef[k] = append(byRef[k], i)
			if r, ok := fieldRepeats[k]; ok {
				add(i, r)
			}
		}
	}
	for _, par := range parents {
		for _, r := range repeatsIn(par.kids, kidsLabel(par.ref)) {
			for _, i := range byRef[r.key] {
				add(i, r.RepeatedRef)
			}
		}
	}
	for i, p := range places {
		if len(p.widgets) > 0 {
			selfRef := ""
			if p.ref != nil {
				selfRef = refString(*p.ref)
			}
			widgets := map[objGenKey]bool{}
			for _, w := range p.widgets {
				widgets[objGenOf(w)] = true
			}
			for _, r := range repeatsIn(p.kids, kidsLabel(selfRef)) {
				if widgets[r.key] {
					add(i, r.RepeatedRef)
				}
			}
		}
	}

	var leaves []*pageLeaf
	// A tree that failed part way still lists the pages it reached.
	if t, _ := doc.pageTree(); t != nil {
		leaves = t.leaves
	}
	// annots is one /Annots array, keyed by its own ref when indirect, else
	// by the ref of the page holding it; a direct page with a direct array
	// has no key and is never shared.
	type annotsKey struct {
		page bool
		ref  objGenKey
	}
	type annots struct {
		first, pages int
		arr          pdfcpu_types.Object
	}
	var arrays []*annots
	byArray := map[annotsKey]*annots{}
	for n, leaf := range leaves {
		if leaf == nil || leaf.err != nil || leaf.dict == nil {
			continue
		}
		obj, ok := leaf.dict["Annots"]
		if !ok || obj == nil {
			continue
		}
		var key *annotsKey
		if ref, ok := obj.(pdfcpu_types.IndirectRef); ok {
			key = &annotsKey{ref: objGenOf(ref)}
		} else if leaf.ref != nil {
			key = &annotsKey{page: true, ref: objGenOf(*leaf.ref)}
		}
		if key != nil {
			if a := byArray[*key]; a != nil {
				a.pages++
				continue
			}
		}
		a := &annots{first: n + 1, pages: 1, arr: obj}
		arrays = append(arrays, a)
		if key != nil {
			byArray[*key] = a
		}
	}
	for _, a := range arrays {
		label := fmt.Sprintf("/Annots of page %d", a.first)
		if a.pages > 1 {
			label += fmt.Sprintf(" (shared by %d pages)", a.pages)
		}
		for _, r := range repeatsIn(dereferenceArray(doc, a.arr), label) {
			for _, i := range owners[r.key] {
				add(i, r.RepeatedRef)
			}
		}
	}
}

// kidsLabel names the /Kids array of the field with ref parentRef.
func kidsLabel(parentRef string) string {
	if parentRef == "" {
		return "/Kids of a direct field"
	}
	return "/Kids of " + parentRef
}

// keyedRepeat is a RepeatedRef with the key of its ref.
type keyedRepeat struct {
	RepeatedRef
	key objGenKey
}

// repeatsIn returns one entry per indirect ref that appears more than once
// among the elements of arr, in order of first appearance, labelled in.
func repeatsIn(arr pdfcpu_types.Array, in string) []keyedRepeat {
	counts := map[objGenKey]int{}
	var order []pdfcpu_types.IndirectRef
	for _, e := range arr {
		r, ok := e.(pdfcpu_types.IndirectRef)
		if !ok {
			continue
		}
		k := objGenOf(r)
		if counts[k] == 0 {
			order = append(order, r)
		}
		counts[k]++
	}
	var out []keyedRepeat
	for _, r := range order {
		if c := counts[objGenOf(r)]; c > 1 {
			out = append(out, keyedRepeat{RepeatedRef{Ref: refString(r), In: in, Count: c}, objGenOf(r)})
		}
	}
	return out
}

// byKey indexes reps by ref.
func byKey(reps []keyedRepeat) map[objGenKey]RepeatedRef {
	m := make(map[objGenKey]RepeatedRef, len(reps))
	for _, r := range reps {
		m[r.key] = r.RepeatedRef
	}
	return m
}
