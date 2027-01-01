package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// damagedRootPDF writes a file whose structure tree root, object 5, sits in an
// object stream and does not parse.
func damagedRootPDF(t *testing.T) string {
	t.Helper()
	var b bytes.Buffer
	b.WriteString("%PDF-2.0\n")
	rows := make([][3]int, 8)
	add := func(n int, body string) {
		rows[n] = [3]int{1, b.Len(), 0}
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", n, body)
	}
	add(1, "<< /Type /Catalog /Pages 2 0 R /StructTreeRoot 5 0 R >>")
	add(2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>")
	add(3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 99 99] >>")
	obj := "5 0 << /Type /StructTreeRoot /ID (abc >>"
	add(6, fmt.Sprintf("<< /Type /ObjStm /N 1 /First 4 /Length %d >>\nstream\n%s\nendstream", len(obj), obj))
	rows[5] = [3]int{2, 6, 0}
	start := b.Len()
	rows[7] = [3]int{1, start, 0}
	var x bytes.Buffer
	for _, r := range rows {
		x.WriteByte(byte(r[0]))
		_ = binary.Write(&x, binary.BigEndian, uint16(r[1]))
		x.WriteByte(byte(r[2]))
	}
	fmt.Fprintf(&b, "7 0 obj\n<< /Type /XRef /Size 8 /W [1 2 1] /Root 1 0 R /Length %d >>\nstream\n%s\nendstream\nendobj\nstartxref\n%d\n%%%%EOF\n", x.Len(), x.String(), start)
	path := filepath.Join(t.TempDir(), "root.pdf")
	if err := os.WriteFile(path, b.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFormatStructure_UnreadableRoot(t *testing.T) {
	ins := pdfcore.NewInspector()
	if _, err := ins.Open("raw", damagedRootPDF(t)); err != nil {
		t.Fatal(err)
	}
	rep, err := ins.GetStructure("raw")
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := writeStructureDump(&out, &errOut, rep, docViewFlags{}); code != 0 {
		t.Fatalf("exit %d: %s", code, errOut.String())
	}
	for _, want := range []string{"Structure tree: 5 0 R\n", "ParentTree: not read\n", "StructTreeRoot 5 0 R: the structure tree root could not be read"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
}
