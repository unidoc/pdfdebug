package pdfcore

import (
	"fmt"

	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// fieldParent is a walked field that has child fields, with its /Kids.
type fieldParent struct {
	ref  string // "N G R"; empty when the parent is a direct object
	kids pdfcpu_types.Array
	// shared is the indirect /Kids array when it holds a child field; its
	// parents count the fields sharing it.
	shared *kidArray
}

// fieldPlace records the refs of one listed signature field and the arrays
// they are counted in.
type fieldPlace struct {
	ref     *pdfcpu_types.IndirectRef // nil for a direct field
	kids    pdfcpu_types.Array        // the field's own /Kids
	widgets []pdfcpu_types.IndirectRef
	// shared is the indirect widget-only /Kids array the field's widgets come
	// from; fields with the same shared array have their repeats counted once.
	shared *kidArray
}

// objGenKey identifies an indirect object by number and generation.
type objGenKey struct{ num, gen int }

func objGenOf(r pdfcpu_types.IndirectRef) objGenKey {
	return objGenKey{r.ObjectNumber.Value(), r.GenerationNumber.Value()}
}

// maxRepeatedRefs caps RepeatedRefs per field; the rest are counted in
// RepeatedRefsOmitted.
const maxRepeatedRefs = 32

// annotsRepeat is a repeat found in one /Annots array, ordered by the array's
// index among the scanned arrays and its position in that array's repeats.
type annotsRepeat struct {
	arr, pos int
	RepeatedRef
}

// widgetGroup is one set of widgets: those of a shared /Kids array, or those
// of one field's own /Kids. Its repeats are found once and given to each of
// its fields.
type widgetGroup struct {
	kids    pdfcpu_types.Array
	widgets []pdfcpu_types.IndirectRef
	fields  []int
	kidsRep []RepeatedRef  // repeated widgets in kids, In left empty
	annots  []annotsRepeat // repeated widgets in /Annots arrays
}

// countRepeatedRefs sets RepeatedRefs on each entry of sigs, index-aligned
// with places. Counted arrays, in output order: the top-level /AcroForm
// /Fields (the field's ref), the parent's /Kids (the field's ref), the field's
// own /Kids (its widget refs) and each page's /Annots in page order (the
// field's ref and its widget refs). Direct array elements are not counted.
// A field repeated in the /Kids of any walked parent is reported, whichever
// path the walk first reached it by; an indirect /Kids array shared by several
// parents is reported once, at its first parent. /Fields, each parent /Kids,
// each widget /Kids and each distinct /Annots array are scanned once, and a
// /Annots array shared by several pages (one indirect array, or one page
// object listed more than once) is reported once, at its first page. Fields
// sharing one widget-only /Kids array share its repeats, so the work does not
// grow with fields times widgets. Each field keeps at most maxRepeatedRefs
// entries. Caller MUST hold doc.pdfMu and run inside safeCall.
func countRepeatedRefs(doc *DocumentState, fields pdfcpu_types.Array, parents []fieldParent, sigs []SignatureField, places []fieldPlace) {
	add := func(i int, r RepeatedRef) {
		if len(sigs[i].RepeatedRefs) < maxRepeatedRefs {
			sigs[i].RepeatedRefs = append(sigs[i].RepeatedRefs, r)
		} else {
			sigs[i].RepeatedRefsOmitted++
		}
	}

	// groupOf maps each field to its widget group, -1 when it has no widgets.
	var groups []*widgetGroup
	byShared := map[*kidArray]int{}
	groupOf := make([]int, len(places))
	for i, p := range places {
		groupOf[i] = -1
		if len(p.widgets) == 0 {
			continue
		}
		g, ok := byShared[p.shared]
		if !ok || p.shared == nil {
			g = len(groups)
			groups = append(groups, &widgetGroup{kids: p.kids, widgets: p.widgets})
			if p.shared != nil {
				byShared[p.shared] = g
			}
		}
		groupOf[i] = g
		groups[g].fields = append(groups[g].fields, i)
	}
	// widgetOwners maps each widget ref to the groups holding it, once per
	// group even when its /Kids repeats the widget.
	widgetOwners := map[objGenKey][]int{}
	for g, wg := range groups {
		for _, w := range wg.widgets {
			k := objGenOf(w)
			if o := widgetOwners[k]; len(o) > 0 && o[len(o)-1] == g {
				continue
			}
			widgetOwners[k] = append(widgetOwners[k], g)
		}
	}
	// fieldOwner maps each field ref to its field; the walk lists a ref once.
	// A field whose ref is also one of its own widgets is left out: its
	// group already reports that ref.
	fieldOwner := map[objGenKey]int{}
	for i, p := range places {
		if p.ref == nil {
			continue
		}
		k := objGenOf(*p.ref)
		own := false
		for _, g := range widgetOwners[k] {
			if g == groupOf[i] {
				own = true
				break
			}
		}
		if !own {
			fieldOwner[k] = i
		}
	}

	fieldRepeats := byKey(repeatsIn(fields, "/AcroForm /Fields"))
	byRef := map[objGenKey]int{}
	for i, p := range places {
		if p.ref != nil {
			k := objGenOf(*p.ref)
			byRef[k] = i
			if r, ok := fieldRepeats[k]; ok {
				add(i, r)
			}
		}
	}
	for _, par := range parents {
		label := kidsLabel(par.ref)
		if par.shared != nil && len(par.shared.parents) > 1 {
			label += fmt.Sprintf(" (shared by %d fields)", len(par.shared.parents))
		}
		for _, r := range repeatsIn(par.kids, label) {
			if i, ok := byRef[r.key]; ok {
				add(i, r.RepeatedRef)
			}
		}
	}
	// /Kids repeats are labelled per field, with the field's own ref.
	for _, wg := range groups {
		widgets := map[objGenKey]bool{}
		for _, w := range wg.widgets {
			widgets[objGenOf(w)] = true
		}
		for _, r := range repeatsIn(wg.kids, "") {
			if widgets[r.key] {
				wg.kidsRep = append(wg.kidsRep, r.RepeatedRef)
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
	fieldAnnots := make([][]annotsRepeat, len(places))
	for n, a := range arrays {
		label := fmt.Sprintf("/Annots of page %d", a.first)
		if a.pages > 1 {
			label += fmt.Sprintf(" (shared by %d pages)", a.pages)
		}
		for pos, r := range repeatsIn(dereferenceArray(doc, a.arr), label) {
			ar := annotsRepeat{n, pos, r.RepeatedRef}
			if i, ok := fieldOwner[r.key]; ok {
				fieldAnnots[i] = append(fieldAnnots[i], ar)
			}
			for _, g := range widgetOwners[r.key] {
				groups[g].annots = append(groups[g].annots, ar)
			}
		}
	}

	// Each field takes its group's /Kids repeats, then its own and its
	// group's /Annots repeats merged in array order. Once a field is full the
	// rest are counted without being walked.
	for i := range places {
		var kidsRep []RepeatedRef
		var ga []annotsRepeat
		if g := groupOf[i]; g >= 0 {
			kidsRep, ga = groups[g].kidsRep, groups[g].annots
		}
		fa := fieldAnnots[i]
		selfRef := ""
		if places[i].ref != nil {
			selfRef = refString(*places[i].ref)
		}
		for len(kidsRep)+len(fa)+len(ga) > 0 {
			if len(sigs[i].RepeatedRefs) >= maxRepeatedRefs {
				sigs[i].RepeatedRefsOmitted += len(kidsRep) + len(fa) + len(ga)
				break
			}
			switch {
			case len(kidsRep) > 0:
				r := kidsRep[0]
				r.In = kidsLabel(selfRef)
				add(i, r)
				kidsRep = kidsRep[1:]
			case len(ga) == 0 || len(fa) > 0 && (fa[0].arr < ga[0].arr || fa[0].arr == ga[0].arr && fa[0].pos < ga[0].pos):
				add(i, fa[0].RepeatedRef)
				fa = fa[1:]
			default:
				add(i, ga[0].RepeatedRef)
				ga = ga[1:]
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
