package pdfcore

import (
	"fmt"
	"strings"

	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// maxNumberTreeDepth caps how many nodes one descent path of a number tree may
// hold. A deeper node is reported and not walked.
const maxNumberTreeDepth = 64

// numberTreeWalker carries the state of one number-tree walk.
type numberTreeWalker struct {
	resolve  func(pdfcpu_types.Object) (pdfcpu_types.Object, error)
	where    string
	entries  map[int]pdfcpu_types.Object
	keyNode  map[int]string // key -> label of the node that first held it
	visited  map[int]bool   // object numbers of nodes already walked
	problems []StructureProblem
	// incomplete is the first problem after which some entries were not read.
	incomplete string
}

// walkNumberTree reads the number tree (ISO 32000-1 7.9.7) rooted at root and
// returns every key with its value as stored (possibly an indirect reference;
// callers dereference), every malformed node it met, and incomplete: the first
// problem that left entries unread, or "" when every entry was read. A malformed node is reported and the walk goes on: a node that is
// not a dictionary, has neither /Kids nor /Nums, an odd-length /Nums, a
// non-integer key, a bad /Limits or a key outside it, keys out of order
// within one leaf, a
// duplicate key (the first value is kept), a node reached twice, and a node
// deeper than maxNumberTreeDepth. where prefixes every problem location.
// resolve resolves an object, with an error when it cannot be read.
// Callers hold pdfMu.
func walkNumberTree(resolve func(pdfcpu_types.Object) (pdfcpu_types.Object, error), root pdfcpu_types.Object, where string) (entries map[int]pdfcpu_types.Object, problems []StructureProblem, incomplete string) {
	w := &numberTreeWalker{
		resolve: resolve,
		where:   where,
		entries: map[int]pdfcpu_types.Object{},
		keyNode: map[int]string{},
		visited: map[int]bool{},
	}
	w.visit(root, true, 1)
	return w.entries, w.problems, w.incomplete
}

// ntNodeLabel names a node for problem locations: its reference, or "(direct)".
func ntNodeLabel(o pdfcpu_types.Object) string {
	if ref, ok := o.(pdfcpu_types.IndirectRef); ok {
		return refString(ref)
	}
	return "(direct)"
}

// problem records msg against the node labelled label.
func (w *numberTreeWalker) problem(label, msg string) {
	w.problems = append(w.problems, StructureProblem{Where: w.where + ", node " + label, Message: msg})
}

// lost records msg like problem and marks the walk incomplete: entries under
// the node were not read.
func (w *numberTreeWalker) lost(label, msg string) {
	w.problem(label, msg)
	if w.incomplete == "" {
		w.incomplete = msg
	}
}

// deref resolves o, returning nil for an object that cannot be read.
func (w *numberTreeWalker) deref(o pdfcpu_types.Object) pdfcpu_types.Object {
	v, _ := w.resolve(o)
	return v
}

// notA says, as a clause that follows its name, why o is not want.
func (w *numberTreeWalker) notA(o pdfcpu_types.Object, want string) string {
	return notA(w.resolve, o, want)
}

// notA says, as a clause that follows its name, why o is not want: resolve
// cannot read it, or it is something else.
func notA(resolve func(pdfcpu_types.Object) (pdfcpu_types.Object, error), o pdfcpu_types.Object, want string) string {
	v, err := resolve(o)
	if err != nil {
		return "could not be read: " + err.Error()
	}
	return fmt.Sprintf("is %s, not %s", objKind(v), want)
}

// visit reads one node and its descendants.
func (w *numberTreeWalker) visit(node pdfcpu_types.Object, isRoot bool, depth int) {
	label := ntNodeLabel(node)
	if depth > maxNumberTreeDepth {
		w.lost(label, fmt.Sprintf("number tree deeper than %d levels; node not walked", maxNumberTreeDepth))
		return
	}
	if ref, ok := node.(pdfcpu_types.IndirectRef); ok {
		n := ref.ObjectNumber.Value()
		if w.visited[n] {
			w.problem(label, "node reached twice; not walked again")
			return
		}
		w.visited[n] = true
	}
	guard(func() { w.read(node, label, isRoot, depth) }, func(msg string) {
		w.lost(label, "node could not be read: "+msg)
	})
}

// read classifies one node and walks its /Kids or /Nums.
func (w *numberTreeWalker) read(node pdfcpu_types.Object, label string, isRoot bool, depth int) {
	obj, err := w.resolve(node)
	if err != nil {
		w.lost(label, "node could not be read: "+err.Error())
		return
	}
	if obj == nil {
		if _, ok := node.(pdfcpu_types.IndirectRef); ok {
			w.lost(label, "node does not resolve to an object")
		} else {
			w.problem(label, "node is null")
		}
		return
	}
	d, ok := obj.(pdfcpu_types.Dict)
	if !ok {
		w.lost(label, fmt.Sprintf("node is %s, not a dictionary", objKind(obj)))
		return
	}

	lo, hi, hasLimits := w.limits(d, label, isRoot)

	kidsObj, hasKids := d.Find("Kids")
	numsObj, hasNums := d.Find("Nums")
	if !hasKids && !hasNums {
		w.lost(label, "node has neither /Kids nor /Nums")
		return
	}
	if hasKids {
		kids, ok := w.deref(kidsObj).(pdfcpu_types.Array)
		if !ok {
			w.lost(label, "/Kids "+w.notA(kidsObj, "an array"))
		} else {
			for _, kid := range kids {
				w.visit(kid, false, depth+1)
			}
		}
	}
	if hasNums {
		nums, ok := w.deref(numsObj).(pdfcpu_types.Array)
		if !ok {
			w.lost(label, "/Nums "+w.notA(numsObj, "an array"))
			return
		}
		w.readNums(nums, label, lo, hi, hasLimits)
	}
}

// limits reads a node's /Limits. On a non-root node it must be two ascending
// integers; on the root it is ignored. ok is false when the node has no usable
// /Limits.
func (w *numberTreeWalker) limits(d pdfcpu_types.Dict, label string, isRoot bool) (lo, hi int, ok bool) {
	if isRoot {
		return 0, 0, false
	}
	obj, found := d.Find("Limits")
	if !found {
		w.problem(label, "non-root node has no /Limits")
		return 0, 0, false
	}
	arr, isArr := w.deref(obj).(pdfcpu_types.Array)
	if !isArr || len(arr) != 2 {
		w.problem(label, "/Limits is not an array of two integers")
		return 0, 0, false
	}
	a, aOK := w.deref(arr[0]).(pdfcpu_types.Integer)
	b, bOK := w.deref(arr[1]).(pdfcpu_types.Integer)
	if !aOK || !bOK {
		w.problem(label, "/Limits is not an array of two integers")
		return 0, 0, false
	}
	if a > b {
		w.problem(label, fmt.Sprintf("/Limits [%d %d] is not ascending", a, b))
		return 0, 0, false
	}
	return int(a), int(b), true
}

// readNums records the key/value pairs of one leaf.
func (w *numberTreeWalker) readNums(nums pdfcpu_types.Array, label string, lo, hi int, hasLimits bool) {
	if len(nums)%2 != 0 {
		w.lost(label, fmt.Sprintf("/Nums has odd length %d; the last entry has no value", len(nums)))
	}
	prev, havePrev := 0, false
	for i := 0; i+1 < len(nums); i += 2 {
		k, ok := w.deref(nums[i]).(pdfcpu_types.Integer)
		if !ok {
			w.lost(label, fmt.Sprintf("/Nums entry %d: key %s", i, w.notA(nums[i], "an integer")))
			continue
		}
		key := int(k)
		if hasLimits && (key < lo || key > hi) {
			w.problem(label, fmt.Sprintf("key %d outside /Limits [%d %d]", key, lo, hi))
		}
		// An equal key is reported once, as a duplicate below.
		if havePrev && key < prev {
			w.problem(label, fmt.Sprintf("key %d after key %d: keys not in ascending order", key, prev))
		}
		prev, havePrev = key, true
		if first, dup := w.keyNode[key]; dup {
			w.problem(label, fmt.Sprintf("key %d already in node %s; first value kept", key, first))
			continue
		}
		w.keyNode[key] = label
		w.entries[key] = nums[i+1]
	}
}

// objKind names the PDF type of o for messages, with an article.
func objKind(o pdfcpu_types.Object) string {
	l := typeLabel(o)
	switch {
	case o == nil:
		return l
	case strings.ContainsRune("aeiou", rune(l[0])):
		return "an " + l
	default:
		return "a " + l
	}
}
