package pdfservice

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"unicode/utf8"
)

// wireString returns s after the trip a bound string takes to the frontend
// and back: marshalled and unmarshalled by encoding/json.
func wireString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var out string
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestNameIDs_SurviveTheJSONRoundTrip(t *testing.T) {
	svc := NewPDFService(nil)
	info, err := svc.OpenFile(filepath.Join(testdataDir(t), "pdf-names", "invalid-utf8-names.pdf"))
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	defer func() { _ = svc.CloseDocument(info.TabID) }()

	queue := []string{"root"}
	seen := map[string]bool{}
	byRawKey := map[string]string{}
	for depth := 0; len(queue) > 0 && depth < 4; depth++ {
		var next []string
		for _, parent := range queue {
			kids, err := svc.GetChildren(info.TabID, parent)
			if err != nil {
				t.Errorf("GetChildren(%q): %v", parent, err)
				continue
			}
			for _, n := range kids {
				if !utf8.ValidString(n.ID) {
					t.Errorf("node id %q is not valid UTF-8", n.ID)
				}
				id := wireString(t, n.ID)
				if seen[id] {
					continue
				}
				seen[id] = true
				if parent == "root" {
					byRawKey[n.RawKey] = id
				}
				if _, err := svc.GetObjectDetail(info.TabID, id); err != nil {
					t.Errorf("GetObjectDetail(%q) after a JSON round trip: %v", id, err)
					continue
				}
				if n.HasChildren {
					next = append(next, id)
				}
			}
		}
		queue = next
	}

	id, ok := byRawKey["/Key#c2"]
	if !ok {
		t.Fatalf("no catalog child with rawKey /Key#c2; catalog rawKeys: %v", byRawKey)
	}
	d, err := svc.GetObjectDetail(info.TabID, id)
	if err != nil {
		t.Fatalf("GetObjectDetail(%q): %v", id, err)
	}
	if d.ScalarValue == nil || d.ScalarValue.Display != "/Val#ff" {
		t.Errorf("%q scalar = %+v, want display /Val#ff", id, d.ScalarValue)
	}
}
