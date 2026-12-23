package pdfcore

import (
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// DocumentProblems summarises the document-wide problems of an open tab: the
// open's structural warning, a root /Count that disagrees with the page
// leaves, and page-tree entries that are not pages.

const structuralWarning = "This PDF has structural errors. Some objects may display incorrectly."

func TestDocumentProblems(t *testing.T) {
	cases := []struct {
		name string
		objs []rawObj
		want []DocumentProblem
	}{
		{
			name: "missing root /Count is a structural problem and no count mismatch",
			objs: []rawObj{
				{1, rawCatalog},
				{2, "<< /Type /Pages /Kids [3 0 R] >>"},
				{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
			},
			want: []DocumentProblem{{Code: "parse-structural", Severity: "warning", Message: structuralWarning}},
		},
		{
			name: "negative root /Count is a structural problem and no count mismatch",
			objs: []rawObj{
				{1, rawCatalog},
				{2, "<< /Type /Pages /Kids [3 0 R] /Count -2 >>"},
				{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
			},
			want: []DocumentProblem{{Code: "parse-structural", Severity: "warning", Message: structuralWarning}},
		},
		{
			name: "root /Count higher than the page leaves",
			objs: []rawObj{
				{1, rawCatalog},
				{2, "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 3 >>"},
				{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
				{4, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
			},
			want: []DocumentProblem{{Code: "page-count-mismatch", Severity: "warning", Message: "Page tree has 2 page leaves but /Count says 3"}},
		},
		{
			name: "root /Count 0 over one page leaf reads as zero or unreadable",
			objs: []rawObj{
				{1, rawCatalog},
				{2, "<< /Type /Pages /Kids [3 0 R] /Count 0 >>"},
				{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
			},
			want: []DocumentProblem{{Code: "page-count-mismatch", Severity: "warning", Message: "Page tree has 1 page leaves but /Count is 0 or unreadable"}},
		},
		{
			name: "a page tree kid that is not a page",
			objs: []rawObj{
				{1, rawCatalog},
				{2, "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 1 >>"},
				{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
				{4, "42"},
			},
			want: []DocumentProblem{{Code: "page-tree-errors", Severity: "warning", Message: "1 entry in the page tree is not a page"}},
		},
		{
			name: "two page tree kids that are not pages",
			objs: []rawObj{
				{1, rawCatalog},
				{2, "<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 1 >>"},
				{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
				{4, "42"},
				{5, "(not a page)"},
			},
			want: []DocumentProblem{{Code: "page-tree-errors", Severity: "warning", Message: "2 entries in the page tree are not pages"}},
		},
		{
			name: "count mismatch comes before non-page entries",
			objs: []rawObj{
				{1, rawCatalog},
				{2, "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>"},
				{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
				{4, "42"},
			},
			want: []DocumentProblem{
				{Code: "page-count-mismatch", Severity: "warning", Message: "Page tree has 1 page leaves but /Count says 2"},
				{Code: "page-tree-errors", Severity: "warning", Message: "1 entry in the page tree is not a page"},
			},
		},
		{
			name: "a clean page tree has no problems",
			objs: []rawObj{
				{1, rawCatalog},
				{2, "<< /Type /Pages /Kids [3 0 R] /Count 1 >>"},
				{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
			},
			want: []DocumentProblem{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ins, _ := openParsedFile(t, "problems", rawPDF(tc.objs...))
			got, err := ins.DocumentProblems("problems")
			if err != nil {
				t.Fatalf("DocumentProblems: %v", err)
			}
			if got == nil {
				t.Fatal("DocumentProblems returned a nil slice, want a non-nil one")
			}
			if len(got) != len(tc.want) {
				t.Fatalf("problems = %+v, want %+v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("problem %d = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestDocumentProblemsMinimalFixtureIsEmptyAndNotNil(t *testing.T) {
	ins := NewInspector()
	if _, err := ins.Open("minimal", filepath.Join(testdataDir(t), "minimal.pdf")); err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = ins.Close("minimal") })
	got, err := ins.DocumentProblems("minimal")
	if err != nil {
		t.Fatalf("DocumentProblems: %v", err)
	}
	if got == nil || len(got) != 0 {
		t.Errorf("problems = %#v, want an empty non-nil slice", got)
	}
}

func TestDocumentProblemsUnknownTabIsDocumentNotFound(t *testing.T) {
	ins := NewInspector()
	if _, err := ins.DocumentProblems("no-such-tab"); !errors.Is(err, ErrDocumentNotFound) {
		t.Errorf("error = %v, want ErrDocumentNotFound", err)
	}
}

// Run with -race: concurrent summaries and page-index reads on one tab must
// neither deadlock nor race.
func TestDocumentProblemsConcurrentWithGetPageIndex(t *testing.T) {
	ins, _ := openParsedFile(t, "concurrent", rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{5, "42"},
	))
	within(t, 5*time.Second, "concurrent DocumentProblems and GetPageIndex", func() {
		var wg sync.WaitGroup
		errs := make(chan error, 16)
		for i := 0; i < 8; i++ {
			wg.Add(2)
			go func() {
				defer wg.Done()
				if _, err := ins.DocumentProblems("concurrent"); err != nil {
					errs <- err
				}
			}()
			go func() {
				defer wg.Done()
				if _, err := ins.GetPageIndex("concurrent"); err != nil {
					errs <- err
				}
			}()
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			t.Errorf("concurrent call failed: %v", err)
		}
	})
}

func TestPageCountDisagreement(t *testing.T) {
	index := []*PageIndexEntry{
		{PageNum: 1, ObjNum: 3},
		{PageNum: 2, ObjNum: 4},
		{Err: "/Kids entry 2 (5 0 R) is not a dictionary: integer", ObjNum: 5},
	}
	cases := []struct {
		name      string
		pageCount int
		want      string
	}{
		{"count lower than the leaves", 1, "page tree has 2 page leaves but /Count says 1"},
		{"count higher than the leaves", 5, "page tree has 2 page leaves but /Count says 5"},
		{"count zero or unreadable", 0, "page tree has 2 page leaves but /Count is 0 or unreadable"},
		{"count agrees", 2, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := PageCountDisagreement(index, tc.pageCount); got != tc.want {
				t.Errorf("PageCountDisagreement(index, %d) = %q, want %q", tc.pageCount, got, tc.want)
			}
		})
	}
}

func TestDocumentProblemsSkippedSubtreeIsAnIncompleteRead(t *testing.T) {
	// Root (obj 2) lists page 3 and a /Pages chain deeper than the cap, so the
	// walk cuts the chain and its page is never counted.
	last := 3 + maxPageTreeDepth + 5
	objs := []rawObj{
		{1, rawCatalog},
		{2, "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>"},
		{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
	}
	for n := 4; n < last; n++ {
		objs = append(objs, rawObj{n, fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", n+1)})
	}
	objs = append(objs, rawObj{last, "<< /Type /Page /MediaBox [0 0 200 200] >>"})
	ins, _ := openParsedFile(t, "deep", rawPDF(objs...))

	got, err := ins.DocumentProblems("deep")
	if err != nil {
		t.Fatalf("DocumentProblems: %v", err)
	}
	want := []DocumentProblem{{Code: "page-tree-errors", Severity: "warning", Message: fmt.Sprintf("The page tree could not be read completely: page tree deeper than %d levels; subtree not walked", maxPageTreeDepth)}}
	if len(got) != len(want) || got[0] != want[0] {
		t.Errorf("problems = %+v, want only the incomplete read %+v and no count comparison", got, want)
	}
}

func TestDocumentProblemsSkippedSubtreeAndNonPageAreReportedApart(t *testing.T) {
	// Root (obj 2) lists page 3, a kid that is not a page (obj 4) and a
	// /Pages chain deeper than the cap (from obj 5), which the walk cuts.
	last := 5 + maxPageTreeDepth + 5
	objs := []rawObj{
		{1, rawCatalog},
		{2, "<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>"},
		{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		{4, "42"},
	}
	for n := 5; n < last; n++ {
		objs = append(objs, rawObj{n, fmt.Sprintf("<< /Type /Pages /Kids [%d 0 R] /Count 1 >>", n+1)})
	}
	objs = append(objs, rawObj{last, "<< /Type /Page /MediaBox [0 0 200 200] >>"})
	ins, _ := openParsedFile(t, "apart", rawPDF(objs...))

	got, err := ins.DocumentProblems("apart")
	if err != nil {
		t.Fatalf("DocumentProblems: %v", err)
	}
	want := []DocumentProblem{
		{Code: "page-tree-errors", Severity: "warning", Message: "1 entry in the page tree is not a page"},
		{Code: "page-tree-errors", Severity: "warning", Message: fmt.Sprintf("The page tree could not be read completely: page tree deeper than %d levels; subtree not walked", maxPageTreeDepth)},
	}
	if len(got) != len(want) {
		t.Fatalf("problems = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("problem %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestDocumentProblemsFailedWalkIsAProblemNotAnError(t *testing.T) {
	ins, _ := openParsedFile(t, "failed", rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
	))
	doc, err := ins.GetDocument("failed")
	if err != nil {
		t.Fatal(err)
	}
	w := newPageWalker(doc.PDFContext)
	w.walk()
	if _, err := doc.pageIndex.get(func() (*pageTree, error) {
		return &pageTree{entries: w.entries[:1], leaves: w.leaves[:1], err: errors.New("pdf parsing panic: boom")}, nil
	}); err != nil {
		t.Fatal(err)
	}

	got, err := ins.DocumentProblems("failed")
	if err != nil {
		t.Fatalf("DocumentProblems returned an error for a failed walk: %v", err)
	}
	want := []DocumentProblem{{Code: "page-tree-errors", Severity: "warning", Message: "The page tree could not be read completely: pdf parsing panic: boom"}}
	if len(got) != len(want) || got[0] != want[0] {
		t.Errorf("problems = %+v, want %+v (no count comparison on a partial walk)", got, want)
	}
}

func TestDocumentProblemsFailedWalkComesAfterNonPageEntries(t *testing.T) {
	ins, _ := openParsedFile(t, "order", rawPDF(
		rawObj{1, rawCatalog},
		rawObj{2, "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 1 >>"},
		rawObj{3, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] >>"},
		rawObj{4, "42"},
	))
	doc, err := ins.GetDocument("order")
	if err != nil {
		t.Fatal(err)
	}
	w := newPageWalker(doc.PDFContext)
	w.walk()
	if _, err := doc.pageIndex.get(func() (*pageTree, error) {
		return &pageTree{entries: w.entries, leaves: w.leaves, err: errors.New("walk failed")}, nil
	}); err != nil {
		t.Fatal(err)
	}

	got, err := ins.DocumentProblems("order")
	if err != nil {
		t.Fatalf("DocumentProblems: %v", err)
	}
	want := []DocumentProblem{
		{Code: "page-tree-errors", Severity: "warning", Message: "1 entry in the page tree is not a page"},
		{Code: "page-tree-errors", Severity: "warning", Message: "The page tree could not be read completely: walk failed"},
	}
	if len(got) != len(want) {
		t.Fatalf("problems = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("problem %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
