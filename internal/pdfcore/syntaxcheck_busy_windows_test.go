//go:build windows

package pdfcore

import (
	"errors"
	"sync"
	"testing"
)

// A read refused by another process's lock during the walk returns
// ErrFileBusy uncached, not one object-unreadable finding per object.
func TestFileBusySyntaxCheckLockedDuringTheWalk(t *testing.T) {
	ins, path := openTempCopy(t, "minimal.pdf", "tab-busy-syntax")
	var once sync.Once
	swapSyntaxObjectHook(t, func(int) {
		once.Do(func() { lockWholeFile(t, path) })
	})
	res, err := ins.Validate("tab-busy-syntax", ProfileSyntax)
	if !errors.Is(err, ErrFileBusy) || res != nil {
		t.Fatalf("Validate(syntax) with the file locked mid-walk = %+v, %v; want no result and ErrFileBusy", res, err)
	}
	doc, err := ins.GetDocument("tab-busy-syntax")
	if err != nil {
		t.Fatal(err)
	}
	if doc.syntaxCheck.isBuilt() {
		t.Error("a busy run cached a result")
	}
}
