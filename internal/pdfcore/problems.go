package pdfcore

import (
	"fmt"
	"strings"
)

// DocumentProblem is one document-wide problem of an open document.
type DocumentProblem struct {
	// Code identifies the kind of problem: parse-structural,
	// page-count-mismatch or page-tree-errors.
	Code string `json:"code"`
	// Severity is "warning" or "error".
	Severity string `json:"severity"`
	// Message is the human-readable description.
	Message string `json:"message"`
}

// DocumentProblems returns the document-wide problems of the document in
// tabID, in order: the open's structural warning, a root /Count that
// disagrees with the page leaves (only when there is no structural warning
// and the walk reached every subtree),
// page-tree entries that are not pages, and a walk that skipped a subtree or
// failed, each reported as a problem, not as an error. A clean document gives
// an empty non-nil slice.
func (ins *Inspector) DocumentProblems(tabID string) ([]DocumentProblem, error) {
	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	doc.pdfMu.Lock()
	defer doc.pdfMu.Unlock()

	problems := []DocumentProblem{}
	if doc.openWarning != "" {
		problems = append(problems, DocumentProblem{Code: "parse-structural", Severity: "warning", Message: doc.openWarning})
	}
	t, walkErr := doc.pageTree()
	// The leaf count is compared only after a complete walk: a walk that
	// stopped or skipped a subtree undercounts the pages.
	if doc.openWarning == "" && walkErr == nil && t.skipped == "" && len(t.unread) == 0 {
		if msg := PageCountDisagreement(t.entries, doc.PageCount); msg != "" {
			problems = append(problems, DocumentProblem{Code: "page-count-mismatch", Severity: "warning", Message: strings.ToUpper(msg[:1]) + msg[1:]})
		}
	}
	// Error rows of subtrees the walk did not enter are reported below as an
	// incomplete read, not as entries that are not pages.
	nonPages := -t.skippedRows
	for _, e := range t.entries {
		if e.PageNum == 0 && e.Err != "" {
			nonPages++
		}
	}
	if nonPages == 1 {
		problems = append(problems, DocumentProblem{Code: "page-tree-errors", Severity: "warning", Message: "1 entry in the page tree is not a page"})
	} else if nonPages > 1 {
		problems = append(problems, DocumentProblem{Code: "page-tree-errors", Severity: "warning", Message: fmt.Sprintf("%d entries in the page tree are not pages", nonPages)})
	}
	unread := t.skipped
	if unread == "" && len(t.unread) > 0 {
		unread = t.unread[0].Err
	}
	if unread != "" {
		problems = append(problems, DocumentProblem{Code: "page-tree-errors", Severity: "warning", Message: "The page tree could not be read completely: " + unread})
	}
	if walkErr != nil {
		problems = append(problems, DocumentProblem{Code: "page-tree-errors", Severity: "warning", Message: "The page tree could not be read completely: " + walkErr.Error()})
	}
	return problems, nil
}

// PageCountDisagreement returns a warning when the number of page leaves in
// index differs from pageCount (the root /Count), or "" when they agree. A
// pageCount of 0 means /Count was 0 or could not be read.
func PageCountDisagreement(index []*PageIndexEntry, pageCount int) string {
	leaves := 0
	for _, e := range index {
		if e.PageNum > 0 {
			leaves++
		}
	}
	if leaves == pageCount {
		return ""
	}
	if pageCount == 0 {
		return fmt.Sprintf("page tree has %d page leaves but /Count is 0 or unreadable", leaves)
	}
	return fmt.Sprintf("page tree has %d page leaves but /Count says %d", leaves, pageCount)
}
