package json_name_escaping_test

import (
	"slices"
	"testing"
)

// diffLeaves returns every node of a diff tree that differs and has no
// children, by path.
func diffLeaves(t *testing.T, node map[string]any, out map[string]map[string]any) {
	t.Helper()
	kids, _ := node["children"].([]any)
	if str(node, "status") != "unchanged" && len(kids) == 0 {
		out[str(node, "path")] = node
	}
	for _, k := range kids {
		diffLeaves(t, obj(t, k, "diff child"), out)
	}
}

// diffNode returns the node at path, or nil.
func diffNode(node map[string]any, path string) map[string]any {
	if str(node, "path") == path {
		return node
	}
	kids, _ := node["children"].([]any)
	for _, k := range kids {
		if m, ok := k.(map[string]any); ok {
			if hit := diffNode(m, path); hit != nil {
				return hit
			}
		}
	}
	return nil
}

func TestDiffComparesRawNamesAndPrintsThemEscaped(t *testing.T) {
	requireFixtures(t)
	d := obj(t, runJSON(t, 1, "diff", "--json", "--full", namesPDF, changedPDF), "diff")
	root := obj(t, d["root"], "root")

	const props = "/Root/Pages/Kids[0]/Resources/Properties/P#c2"
	want := map[string][3]string{
		props + "/Subtype":  {"changed", "/Sub#ff", "/Sub#fe"},
		props + "/Coll":     {"changed", "/A#23c2", "/A#c2"},
		props + "/Extra#c2": {"added", "", "<< /In#ff 1 >>"},
	}
	leaves := map[string]map[string]any{}
	diffLeaves(t, root, leaves)
	if len(leaves) != len(want) {
		paths := make([]string, 0, len(leaves))
		for p := range leaves {
			paths = append(paths, p)
		}
		t.Errorf("differing leaf paths = %q, want exactly %d", paths, len(want))
	}
	for path, w := range want {
		n, ok := leaves[path]
		if !ok {
			t.Errorf("no differing node at %s", path)
			continue
		}
		if str(n, "status") != w[0] || str(n, "rightSummary") != w[2] || (w[1] != "" && str(n, "leftSummary") != w[1]) {
			t.Errorf("%s = status %q left %q right %q, want %q %q %q", path, str(n, "status"), str(n, "leftSummary"), str(n, "rightSummary"), w[0], w[1], w[2])
		}
	}

	p := diffNode(root, props)
	if p == nil {
		t.Fatalf("no diff node at %s", props)
	}
	var keys []string
	for _, k := range arr(t, p["changedKeys"], "changedKeys") {
		keys = append(keys, k.(string))
	}
	slices.Sort(keys)
	if !slices.Equal(keys, []string{"Coll", "Extra#c2", "Subtype"}) {
		t.Errorf("%s changedKeys = %q, want Coll, Extra#c2, Subtype", props, keys)
	}

	for _, path := range []string{"/Root/Hash/A#23c2", "/Root/Hash/A#c2", "/Root/Dups/Dup#c2", "/Root/Dups/Dup#c3"} {
		if n := diffNode(root, path); n == nil || str(n, "status") != "unchanged" {
			t.Errorf("no unchanged diff node at %s", path)
		}
	}

	s := obj(t, d["summary"], "summary")
	if s["added"] != float64(1) || s["changed"] != float64(2) || s["removed"] != float64(0) {
		t.Errorf("summary = %v, want added 1, changed 2, removed 0", s)
	}
}
