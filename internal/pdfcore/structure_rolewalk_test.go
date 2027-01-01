package pdfcore

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"
)

// plainRoleWalk follows s through m one mapping at a time and returns every
// printed name of the walk and why it stopped.
func plainRoleWalk(m map[string]string, s string) (path []string, msg string) {
	seen := map[string]bool{}
	for cur := s; ; {
		path = append(path, nameText(cur))
		if seen[cur] {
			return path, "/RoleMap cycle: " + strings.Join(path, " -> ")
		}
		seen[cur] = true
		to, ok := m[cur]
		if !ok {
			return path, ""
		}
		if to == "" {
			return path, "/RoleMap maps /" + nameText(cur) + " to an empty name"
		}
		cur = to
	}
}

// The recorded walks agree with following every name from its start, in
// whatever order the names are asked for.
func TestRoleWalkOf_AgreesWithAPlainWalk(t *testing.T) {
	names := []string{"P", "H1", "Span", "A", "B", "C", "D", "E", "F\xc2"}
	rng := rand.New(rand.NewSource(1))
	for range 3000 {
		w := newStructureWalker(nil)
		for _, n := range names {
			switch v := rng.Intn(12); {
			case v < 8:
				w.roleMap[n] = names[rng.Intn(len(names))]
			case v == 8:
				w.roleMap[n] = ""
			}
		}
		for _, i := range rng.Perm(len(names)) {
			s := names[i]
			path, msg := plainRoleWalk(w.roleMap, s)
			r := w.roleWalkOf(s)
			if r.msg != msg || r.n != len(path) || r.last != path[len(path)-1] {
				t.Fatalf("%q from %q: got %+v, want %q with %q", w.roleMap, s, r, path, msg)
			}
			if msg != "" {
				continue
			}
			want := path[:1:1]
			at := 0
			keep := func(i int) {
				if i > at && i < len(path) {
					want, at = append(want, path[i]), i
				}
			}
			if std := slices.IndexFunc(path, func(n string) bool { return standardStructTypes[n] }); std >= 0 {
				keep(std)
				keep(std + 1)
			}
			keep(len(path) - 1)
			if !slices.Equal(r.names, want) || nameText(r.end) != path[len(path)-1] {
				t.Fatalf("%q from %q: names %q end %q, want %q", w.roleMap, s, r.names, r.end, want)
			}
		}
	}
}

// A long cycle with an element per name has short messages.
func TestRoleWalkOf_LongCycleMessageIsCut(t *testing.T) {
	const n = 20000
	w := newStructureWalker(nil)
	for i := range n {
		w.roleMap[fmt.Sprintf("C%d", i)] = fmt.Sprintf("C%d", (i+1)%n)
	}
	total := 0
	for i := range n {
		total += len(w.roleWalkOf(fmt.Sprintf("C%d", i)).msg)
	}
	if total > n*600 {
		t.Errorf("messages hold %d bytes, want at most %d", total, n*600)
	}
	m := w.roleWalkOf("C5").msg
	if !strings.HasPrefix(m, "/RoleMap cycle: C5 -> C6 -> ") || !strings.HasSuffix(m, " -> C54 -> ... (19950 more) -> C5") {
		t.Errorf("message %q, want the start, the number of names left out and the name it returns to", m)
	}
}
