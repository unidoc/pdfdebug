package pdfservice

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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

// writeColonKeyPDF writes a PDF whose catalog has a key holding ':' (/a:b)
// next to /a, and returns its path.
func writeColonKeyPDF(t *testing.T) string {
	t.Helper()
	objs := []string{
		"<< /Type /Catalog /Pages 2 0 R /a << /b 9 >> /a:b << /c:d << /e 1 >> >> >>",
		"<< /Type /Pages /Kids [] /Count 0 >>",
	}
	var b strings.Builder
	b.WriteString("%PDF-1.7\n")
	offsets := make([]int, len(objs))
	for i, body := range objs {
		offsets[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, body)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, off := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", off)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, xref)
	path := filepath.Join(t.TempDir(), "colon-key.pdf")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestNameIDs_ColonKeyOpensAfterTheJSONRoundTrip(t *testing.T) {
	svc := NewPDFService(nil)
	info, err := svc.OpenFile(writeColonKeyPDF(t))
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	defer func() { _ = svc.CloseDocument(info.TabID) }()

	childID := func(parent, rawKey string) string {
		t.Helper()
		kids, err := svc.GetChildren(info.TabID, parent)
		if err != nil {
			t.Fatalf("GetChildren(%q): %v", parent, err)
		}
		for _, n := range kids {
			if n.RawKey == rawKey {
				return wireString(t, n.ID)
			}
		}
		t.Fatalf("no child of %q with rawKey %s", parent, rawKey)
		return ""
	}
	ab := childID("root", "/a:b")
	cd := childID(ab, "/c:d")
	e := childID(cd, "/e")
	d, err := svc.GetObjectDetail(info.TabID, e)
	if err != nil {
		t.Fatalf("GetObjectDetail(%q): %v", e, err)
	}
	if d.ScalarValue == nil || d.ScalarValue.Display != "1" {
		t.Errorf("%q scalar = %+v, want display 1", e, d.ScalarValue)
	}
}
