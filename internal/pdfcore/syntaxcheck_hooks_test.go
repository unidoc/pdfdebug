package pdfcore

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// The syntax check's test hooks: syntaxCheckParses counts the parses the
// check starts, syntaxCheckParseHook is called right before the parse,
// syntaxCheckObjectHook (nil outside tests) is called with each
// in-use object number before that object is read, inside the safeCall that
// wraps the object's pdfcpu calls, and doc.syntaxCheck caches the result.

// swapSyntaxObjectHook sets the per-object hook for the length of the test.
func swapSyntaxObjectHook(t *testing.T, fn func(objNr int)) {
	t.Helper()
	prev := syntaxCheckObjectHook
	syntaxCheckObjectHook = fn
	t.Cleanup(func() { syntaxCheckObjectHook = prev })
}

func syntaxDocOf(t *testing.T, ins *Inspector, tabID string) *DocumentState {
	t.Helper()
	doc, err := ins.GetDocument(tabID)
	if err != nil {
		t.Fatal(err)
	}
	return doc
}

func TestSyntaxProfile_ConstantIsSyntax(t *testing.T) {
	if ProfileSyntax != "syntax" {
		t.Errorf("ProfileSyntax = %q, want syntax", ProfileSyntax)
	}
}

func TestSyntaxCheck_SecondCallReturnsTheCachedResult(t *testing.T) {
	ins := NewInspector()
	openFixtureTab(t, ins, "syntax-cached", filepath.Join("object-syntax", "missing-dict-value.pdf"))
	before := syntaxCheckParses.Load()
	first, err := ins.Validate("syntax-cached", ProfileSyntax)
	if err != nil {
		t.Fatal(err)
	}
	second, err := ins.Validate("syntax-cached", ProfileSyntax)
	if err != nil {
		t.Fatal(err)
	}
	if got := syntaxCheckParses.Load() - before; got != 1 {
		t.Errorf("two syntax runs on one document parsed %d times, want 1", got)
	}
	if len(first.Problems) != 3 || len(second.Problems) != 3 {
		t.Errorf("cached result differs: first %+v, second %+v", first.Problems, second.Problems)
	}
	if !syntaxDocOf(t, ins, "syntax-cached").syntaxCheck.isBuilt() {
		t.Error("the result is not cached on the document")
	}
}

func TestSyntaxCheck_ChangedFileCachesNothing(t *testing.T) {
	ins, path := openTempCopy(t, "minimal.pdf", "syntax-changed-cache")
	overwriteWithFixture(t, path, "multipage.pdf")
	before := syntaxCheckParses.Load()
	if _, err := ins.Validate("syntax-changed-cache", ProfileSyntax); !errors.Is(err, ErrFileChanged) {
		t.Fatalf("Validate(syntax) after overwrite: err = %v, want ErrFileChanged", err)
	}
	if syntaxDocOf(t, ins, "syntax-changed-cache").syntaxCheck.isBuilt() {
		t.Error("a refused run cached a result")
	}
	if got := syntaxCheckParses.Load() - before; got != 0 {
		t.Errorf("parses = %d, want 0 (openVerified refuses the changed file before the parse)", got)
	}
}

func TestSyntaxCheck_CloseDuringSemaphoreWaitCachesNothing(t *testing.T) {
	ins := NewInspector()
	if _, err := ins.Open("syntax-queued-cache", filepath.Join(testdataDir(t), "minimal.pdf")); err != nil {
		t.Fatal(err)
	}
	doc := syntaxDocOf(t, ins, "syntax-queued-cache")
	pdfcpuCheckSem <- struct{}{}
	before := syntaxCheckParses.Load()
	done := make(chan error, 1)
	go func() {
		_, err := ins.Validate("syntax-queued-cache", ProfileSyntax)
		done <- err
	}()
	time.Sleep(200 * time.Millisecond)
	_ = ins.Close("syntax-queued-cache")
	var err error
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
	}
	<-pdfcpuCheckSem
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Validate(syntax) after Close: err = %v, want context.Canceled", err)
	}
	if got := syntaxCheckParses.Load() - before; got != 0 {
		t.Errorf("parses = %d, want 0 (a run queued for a closed document must not parse)", got)
	}
	if doc.syntaxCheck.isBuilt() {
		t.Error("a cancelled run cached a result")
	}
}

// A close once the file is open and its parse is starting returns the cancel
// instead of a degraded result, and nothing is cached.
func TestSyntaxCheck_CloseDuringTheParseReturnsCanceledAndCachesNothing(t *testing.T) {
	ins := NewInspector()
	if _, err := ins.Open("syntax-parse-close", filepath.Join(testdataDir(t), "minimal.pdf")); err != nil {
		t.Fatal(err)
	}
	doc := syntaxDocOf(t, ins, "syntax-parse-close")
	prev := syntaxCheckParseHook
	syntaxCheckParseHook = func() { _ = ins.Close("syntax-parse-close") }
	t.Cleanup(func() { syntaxCheckParseHook = prev })
	before := syntaxCheckParses.Load()
	res, err := ins.Validate("syntax-parse-close", ProfileSyntax)
	if !errors.Is(err, context.Canceled) || res != nil {
		t.Errorf("Validate after Close during the parse = %+v, %v; want no result and context.Canceled", res, err)
	}
	if got := syntaxCheckParses.Load() - before; got != 1 {
		t.Errorf("parses = %d, want 1 (the close came after the parse started)", got)
	}
	if doc.syntaxCheck.isBuilt() {
		t.Error("a cancelled parse cached a result")
	}
}

// A close while the walk is on an object stops the walk at the next object
// and returns the cancel; nothing is cached.
func TestSyntaxCheck_CloseDuringWalkReturnsCanceledAndCachesNothing(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	swapSyntaxObjectHook(t, func(int) {
		once.Do(func() {
			close(entered)
			<-release
		})
	})
	ins := NewInspector()
	if _, err := ins.Open("syntax-walk-close", filepath.Join(testdataDir(t), "object-syntax", "missing-dict-value.pdf")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ins.Close("syntax-walk-close") })
	doc := syntaxDocOf(t, ins, "syntax-walk-close")
	type outcome struct {
		res *ValidationResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := ins.Validate("syntax-walk-close", ProfileSyntax)
		done <- outcome{res, err}
	}()
	select {
	case <-entered:
	case o := <-done:
		t.Fatalf("Validate returned before the walk: %+v, %v", o.res, o.err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the walk")
	}
	if err := ins.Close("syntax-walk-close"); err != nil {
		t.Fatalf("Close: %v", err)
	}
	close(release)
	var o outcome
	select {
	case o = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Validate did not return after Close")
	}
	if !errors.Is(o.err, context.Canceled) || o.res != nil {
		t.Errorf("Validate after Close mid-walk = %+v, %v; want no result and context.Canceled", o.res, o.err)
	}
	if doc.syntaxCheck.isBuilt() {
		t.Error("a cancelled walk cached a result")
	}
}

// GetObjectIndex needs pdfMu; it completes while the walk is blocked, so the
// walk does not hold it.
func TestSyntaxCheck_ObjectIndexCompletesWhileTheWalkIsBlocked(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	swapSyntaxObjectHook(t, func(int) {
		once.Do(func() {
			close(entered)
			<-release
		})
	})
	ins := NewInspector()
	openFixtureTab(t, ins, "syntax-walk-index", filepath.Join("object-syntax", "missing-dict-value.pdf"))
	done := make(chan error, 1)
	go func() {
		_, err := ins.Validate("syntax-walk-index", ProfileSyntax)
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("Validate returned before the walk: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the walk")
	}
	indexed := make(chan struct{})
	go func() {
		defer close(indexed)
		if _, err := ins.GetObjectIndex("syntax-walk-index"); err != nil {
			t.Errorf("GetObjectIndex: %v", err)
		}
	}()
	select {
	case <-indexed:
	case <-time.After(10 * time.Second):
		close(release)
		t.Fatal("GetObjectIndex did not complete while the syntax walk was blocked")
	}
	close(release)
	if err := <-done; err != nil {
		t.Errorf("Validate(syntax): %v", err)
	}
}

// A panic in the walk, a runtime.Error inside an object's safeCall included,
// degrades all five rules to one info problem each, and that result is
// cached.
func TestSyntaxCheck_PanicInTheWalkDegradesAllFiveRules(t *testing.T) {
	cases := map[string]func(){
		"runtime error": func() {
			var s []int
			_ = s[len(s)]
		},
		"plain panic": func() { panic("walk blew up") },
	}
	for name, boom := range cases {
		t.Run(name, func(t *testing.T) {
			swapSyntaxObjectHook(t, func(int) { boom() })
			ins := NewInspector()
			openFixtureTab(t, ins, "syntax-panic", "minimal.pdf")
			var res *ValidationResult
			var err error
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("Validate let a walk panic escape: %v", r)
					}
				}()
				res, err = ins.Validate("syntax-panic", ProfileSyntax)
			}()
			if err != nil {
				t.Fatalf("Validate after a walk panic: err = %v, want a degraded result", err)
			}
			if len(res.Rules) != 5 {
				t.Fatalf("rules = %+v, want the five syntax rules", res.Rules)
			}
			for _, r := range res.Rules {
				if r.Evaluated {
					t.Errorf("rule %q reports evaluated after a panic", r.RuleID)
				}
			}
			if len(res.Problems) != 5 || res.Summary.Info != 5 || res.Summary.Errors != 0 || res.Summary.Warnings != 0 {
				t.Errorf("problems = %+v, summary %+v; want 5 info only", res.Problems, res.Summary)
			}
			before := syntaxCheckParses.Load()
			if _, err := ins.Validate("syntax-panic", ProfileSyntax); err != nil {
				t.Fatal(err)
			}
			if got := syntaxCheckParses.Load() - before; got != 0 {
				t.Errorf("a degraded run was not cached: %d more parses", got)
			}
		})
	}
}

// A file rewritten after the parse, while the walk reads its objects, fails
// the handle check after the walk: ErrFileChanged, and nothing cached.
func TestSyntaxCheck_FileChangedDuringTheWalkReturnsErrFileChangedAndCachesNothing(t *testing.T) {
	ins, path := openTempCopy(t, "minimal.pdf", "syntax-changed-walk")
	var once sync.Once
	swapSyntaxObjectHook(t, func(int) {
		once.Do(func() { overwriteWithFixture(t, path, "multipage.pdf") })
	})
	before := syntaxCheckParses.Load()
	if _, err := ins.Validate("syntax-changed-walk", ProfileSyntax); !errors.Is(err, ErrFileChanged) {
		t.Fatalf("Validate(syntax) with the file rewritten during the walk: err = %v, want ErrFileChanged", err)
	}
	if got := syntaxCheckParses.Load() - before; got != 1 {
		t.Errorf("parses = %d, want 1 (the file changed after the parse started)", got)
	}
	if syntaxDocOf(t, ins, "syntax-changed-walk").syntaxCheck.isBuilt() {
		t.Error("a run on a file that changed during the walk cached a result")
	}
}

// When the separate parse fails, here because the password that opened the
// document is not the one the check tries, all five rules degrade to one
// info problem each naming the parse failure, and that result is cached.
func TestSyntaxCheck_ParseFailureDegradesAllFiveRules(t *testing.T) {
	ins := NewInspector()
	path := filepath.Join(testdataDir(t), "encryption", "aes-256-r6-user-owner.pdf")
	if _, err := ins.OpenWithPassword("syntax-parse-fails", path, "userpw"); err != nil {
		t.Fatalf("open with the user password: %v", err)
	}
	t.Cleanup(func() { _ = ins.Close("syntax-parse-fails") })
	syntaxDocOf(t, ins, "syntax-parse-fails").credentials = credentials{}

	res, err := ins.Validate("syntax-parse-fails", ProfileSyntax)
	if err != nil {
		t.Fatalf("Validate(syntax) with a parse that fails: err = %v, want a degraded result", err)
	}
	if len(res.Rules) != 5 {
		t.Fatalf("rules = %+v, want the five syntax rules", res.Rules)
	}
	for _, r := range res.Rules {
		if r.Evaluated {
			t.Errorf("rule %q reports evaluated after the parse failed", r.RuleID)
		}
	}
	if len(res.Problems) != 5 || res.Summary.Info != 5 || res.Summary.Errors != 0 || res.Summary.Warnings != 0 {
		t.Fatalf("problems = %+v, summary %+v; want 5 info only", res.Problems, res.Summary)
	}
	for _, p := range res.Problems {
		if !strings.Contains(p.Message, "could not be evaluated: pdfcpu could not parse the file: ") {
			t.Errorf("%s message = %q, want it to name the parse failure", p.RuleID, p.Message)
		}
	}
	before := syntaxCheckParses.Load()
	if _, err := ins.Validate("syntax-parse-fails", ProfileSyntax); err != nil {
		t.Fatal(err)
	}
	if got := syntaxCheckParses.Load() - before; got != 0 {
		t.Errorf("a degraded run was not cached: %d more parses", got)
	}
}
