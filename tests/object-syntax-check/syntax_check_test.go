package object_syntax_check_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const disclaimer = "structural checks only - not full conformance; use veraPDF for authoritative PDF/A / PDF/UA validation"

func ruleIDs(rules []ruleInfo) []string {
	ids := make([]string, 0, len(rules))
	for _, r := range rules {
		ids = append(ids, r.RuleID)
	}
	return ids
}

func TestSyntaxProfile_JSONListsTheFiveRulesInOrder(t *testing.T) {
	res := runSyntaxJSON(t, fixture(t, "minimal.pdf"), 0)
	want := []struct{ id, severity, specRef string }{
		{"object-unreadable", "error", "ISO 32000-1:2008, 7.3, 7.3.10"},
		{"object-syntax", "error", "ISO 32000-1:2008, 7.3.7"},
		{"object-header", "error", "ISO 32000-1:2008, 7.3.10, 7.5.4"},
		{"object-null", "warning", "ISO 32000-1:2008, 7.3.9, 7.3.10"},
		{"xref-entry", "warning", "ISO 32000-1:2008, 7.5.4"},
	}
	if res.Profile != profileSyntax {
		t.Errorf("profile = %q, want syntax", res.Profile)
	}
	if len(res.Rules) != len(want) {
		t.Fatalf("rules = %v, want %v", ruleIDs(res.Rules), syntaxRuleIDs)
	}
	for i, w := range want {
		r := res.Rules[i]
		if r.RuleID != w.id || r.Severity != w.severity || r.SpecRef != w.specRef || !r.Evaluated || r.Findings != 0 {
			t.Errorf("rule %d = %+v, want %s / %s / %q, evaluated with 0 findings", i, r, w.id, w.severity, w.specRef)
		}
		assertNoVerdict(t, "checks of "+r.RuleID, r.Checks)
	}
	if res.Disclaimer != disclaimer {
		t.Errorf("disclaimer = %q, want the shared disclaimer", res.Disclaimer)
	}
	if !strings.Contains(res.Scope, "subset") || !strings.Contains(res.Scope, "not a conformance check") {
		t.Errorf("scope = %q, want a subset sentence that says it is not a conformance check", res.Scope)
	}
	if res.Problems == nil || len(res.Problems) != 0 {
		t.Errorf("problems = %+v, want an empty list", res.Problems)
	}
}

// fault is one finding a fixture must give: its rule and object (0 for a
// document-level finding), and for an object in an object stream the
// location text that replaces the offset.
type fault struct {
	rule   string
	objNr  int
	stream string
}

func TestSyntaxProfile_FaultFixturesTripTheirRule(t *testing.T) {
	cases := []struct {
		file   string
		exit   int
		faults []fault
	}{
		{"missing-dict-value.pdf", 1, []fault{{"object-unreadable", 7, ""}, {"object-syntax", 5, ""}, {"object-syntax", 6, ""}}},
		{"duplicate-key.pdf", 1, []fault{{"object-syntax", 5, ""}}},
		{"unterminated.pdf", 1, []fault{{"object-unreadable", 5, ""}, {"object-unreadable", 6, ""}}},
		{"null-objects.pdf", 0, []fault{{"object-null", 5, ""}, {"object-null", 6, ""}, {"object-null", 7, ""}}},
		{"header-mismatch.pdf", 1, []fault{{"object-header", 5, ""}}},
		{"shifted-offsets.pdf", 0, []fault{{"xref-entry", 0, ""}}},
		{"offset-zero-entry.pdf", 0, []fault{{"xref-entry", 0, ""}}},
		{"objstm-broken-object.pdf", 1, []fault{{"object-unreadable", 6, "in object stream 4 at index 1"}}},
		{"objstm-non-name-key.pdf", 1, []fault{{"object-syntax", 6, "in object stream 4 at index 1"}}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			path := fixture(t, "object-syntax/"+c.file)
			res := runSyntaxJSON(t, path, c.exit)
			offsets := xrefOffsets(t, path)
			if !slices.Equal(ruleIDs(res.Rules), syntaxRuleIDs) {
				t.Errorf("rules = %v, want %v", ruleIDs(res.Rules), syntaxRuleIDs)
			}
			perRule := map[string]int{}
			for _, f := range c.faults {
				perRule[f.rule]++
			}
			for _, r := range res.Rules {
				if !r.Evaluated || r.Findings != perRule[r.RuleID] {
					t.Errorf("rule %s: evaluated %v, findings %d; want evaluated with %d", r.RuleID, r.Evaluated, r.Findings, perRule[r.RuleID])
				}
			}
			if len(res.Problems) != len(c.faults) {
				t.Fatalf("problems = %+v, want %d", res.Problems, len(c.faults))
			}
			for i, f := range c.faults {
				p := res.Problems[i]
				wantRef, wantNode := "", ""
				if f.objNr > 0 {
					wantRef, wantNode = fmt.Sprintf("%d 0 R", f.objNr), fmt.Sprintf("obj:0:%d", f.objNr)
				}
				if p.RuleID != f.rule || p.ObjRef != wantRef || p.ObjNodeID != wantNode || p.Profile != profileSyntax {
					t.Errorf("problem %d = %+v, want %s on %q / %q", i, p, f.rule, wantRef, wantNode)
					continue
				}
				switch {
				case f.stream != "":
					if want := fmt.Sprintf("object %d 0 %s: ", f.objNr, f.stream); !strings.HasPrefix(p.Message, want) {
						t.Errorf("message = %q, want it to start with %q", p.Message, want)
					}
				case f.objNr > 0:
					// The offset ends at ":" or, for object-null, at " reads as null".
					want := fmt.Sprintf("object %d 0 at offset %d", f.objNr, offsets[f.objNr])
					if !strings.HasPrefix(p.Message, want+":") && !strings.HasPrefix(p.Message, want+" ") {
						t.Errorf("message = %q, want it to start with %q followed by \":\" or a space (the dump xref --json offset)", p.Message, want)
					}
				}
				assertASCII(t, "message", p.Message)
			}
		})
	}
}

func TestSyntaxProfile_DocumentLevelMessages(t *testing.T) {
	for file, want := range map[string]string{
		"shifted-offsets.pdf":   "startxref lands before the cross-reference section; pdfcpu read 3 objects 2 bytes past their table offsets",
		"offset-zero-entry.pdf": "object 5: in-use xref entry has offset 0; pdfcpu skips it",
	} {
		t.Run(file, func(t *testing.T) {
			res := runSyntaxJSON(t, fixture(t, "object-syntax/"+file), 0)
			if len(res.Problems) != 1 || res.Problems[0].Message != want {
				t.Errorf("problems = %+v, want one with %q", res.Problems, want)
			}
		})
	}
}

// The case that started this: a dictionary key with no value, so "[" lands in
// key position. The three objects listed are the three qpdf --check names.
func TestSyntaxProfile_MissingDictValueListsTheBrokenObjects(t *testing.T) {
	path := fixture(t, "object-syntax/missing-dict-value.pdf")
	offsets := xrefOffsets(t, path)
	stdout, stderr, ec := runCLI(t, "validate", "--profile", profileSyntax, path)
	if ec != 1 {
		t.Fatalf("exit %d, want 1\nstdout: %s\nstderr: %s", ec, stdout, stderr)
	}
	errIdx := strings.Index(stdout, "ERROR problems:")
	if errIdx < 0 {
		t.Fatalf("plain output has no ERROR group:\n%s", stdout)
	}
	errorsPart := stdout[errIdx:]
	for _, n := range []int{5, 6} {
		want := fmt.Sprintf("[object-syntax] object %d 0 at offset %d: pdfcpu's strict parser rejects it (", n, offsets[n])
		if !strings.Contains(errorsPart, want) {
			t.Errorf("ERROR group must list %q:\n%s", want, stdout)
		}
		if !strings.Contains(errorsPart, fmt.Sprintf("object: %d 0 R  (obj:0:%d)", n, n)) {
			t.Errorf("ERROR group must name object %d 0 R:\n%s", n, stdout)
		}
	}
	if strings.Count(errorsPart, "corrupt dictionary key") < 2 {
		t.Errorf("ERROR group must give pdfcpu's corrupt dictionary key reason for both objects:\n%s", stdout)
	}
	if want := fmt.Sprintf("[object-unreadable] object 7 0 at offset %d: pdfcpu cannot parse it (", offsets[7]); !strings.Contains(errorsPart, want) {
		t.Errorf("ERROR group must list %q:\n%s", want, stdout)
	}
	assertNoVerdict(t, "plain output", stdout)
	assertASCII(t, "plain output", stdout)

	res := runSyntaxJSON(t, path, 1)
	var objs []string
	for _, p := range res.Problems {
		objs = append(objs, p.RuleID+" "+p.ObjRef)
	}
	if want := []string{"object-unreadable 7 0 R", "object-syntax 5 0 R", "object-syntax 6 0 R"}; !slices.Equal(objs, want) {
		t.Errorf("JSON problems = %v, want %v (registry order, object order within a rule)", objs, want)
	}
}

func TestSyntaxProfile_PlainTextKeepsTheValidateLayout(t *testing.T) {
	stdout, stderr, ec := runCLI(t, "validate", "--profile", profileSyntax, fixture(t, "object-syntax/null-objects.pdf"))
	if ec != 0 {
		t.Fatalf("exit %d, want 0\nstdout: %s\nstderr: %s", ec, stdout, stderr)
	}
	for _, want := range []string{"Validation profile: syntax", disclaimer, "Rules checked (5):", "WARNING problems:", "[object-null]", "Summary: 0 errors, 3 warnings"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("plain output must contain %q:\n%s", want, stdout)
		}
	}
	for _, id := range syntaxRuleIDs {
		if !strings.Contains(stdout, "  "+id+" ") {
			t.Errorf("Rules checked must list %s:\n%s", id, stdout)
		}
	}
	assertNoVerdict(t, "plain output", stdout)
}

func TestSyntaxProfile_ExitCodes(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.pdf")
	for _, c := range []struct {
		name string
		path func(t *testing.T) string
		exit int
	}{
		{"clean file", func(t *testing.T) string { return fixture(t, "minimal.pdf") }, 0},
		{"error finding", func(t *testing.T) string { return fixture(t, "object-syntax/duplicate-key.pdf") }, 1},
		{"warnings only", func(t *testing.T) string { return fixture(t, "object-syntax/offset-zero-entry.pdf") }, 0},
		{"missing file", func(*testing.T) string { return missing }, 2},
		{"unparseable file", func(t *testing.T) string { return fixture(t, "malformed.pdf") }, 2},
		{"encrypted without password", func(t *testing.T) string { return fixture(t, "encrypted.pdf") }, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, extra := range [][]string{nil, {"--json"}} {
				args := append(append([]string{"validate", "--profile", profileSyntax}, extra...), c.path(t))
				stdout, stderr, ec := runCLI(t, args...)
				if ec != c.exit {
					t.Errorf("%v: exit %d, want %d\nstdout: %s\nstderr: %s", extra, ec, c.exit, stdout, stderr)
				}
			}
		})
	}
}

// Every in-repo file outside testdata/object-syntax that opens, encrypted
// ones with their password, exits 0 with every rule evaluated and no finding.
func TestSyntaxProfile_CleanFilesHaveNoFinding(t *testing.T) {
	root := filepath.Join(projectRoot(t), "testdata")
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "object-syntax" {
			return filepath.SkipDir
		}
		if !d.IsDir() && strings.EqualFold(filepath.Ext(path), ".pdf") && d.Name() != "malformed.pdf" {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		rel, _ := filepath.Rel(root, path)
		t.Run(filepath.ToSlash(rel), func(t *testing.T) {
			var stdout, stderr string
			ec := -1
			for _, pw := range []string{"", "userpw", "testpass"} {
				args := []string{"validate", "--profile", profileSyntax, "--json"}
				if pw != "" {
					args = append(args, "--password="+pw)
				}
				stdout, stderr, ec = runCLI(t, append(args, path)...)
				if ec != 2 || !strings.Contains(stdout+stderr, "password") {
					break
				}
			}
			if ec != 0 {
				t.Fatalf("exit %d, want 0\nstdout: %s\nstderr: %s", ec, stdout, stderr)
			}
			if !strings.Contains(stdout, `"problems":[]`) || strings.Contains(stdout, `"evaluated":false`) {
				t.Errorf("want every rule evaluated and no problem:\n%s", stdout)
			}
		})
	}
}

func TestSyntaxProfile_HelpLine(t *testing.T) {
	want := "syntax checks 5 rules: " + strings.Join(syntaxRuleIDs, ", ")
	for _, args := range [][]string{{"--help"}, {"validate", "--help"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, stderr, _ := runCLI(t, args...)
			help := stdout + stderr
			line := ""
			for l := range strings.SplitSeq(help, "\n") {
				if strings.Contains(l, want) {
					line = l
					break
				}
			}
			if line == "" {
				t.Fatalf("help must list the syntax rules as %q:\n%s", want, help)
			}
			if strings.Contains(line, "structural subset of") {
				t.Errorf("syntax help line must not say structural subset: %q", line)
			}
			if !strings.Contains(line, "not a conformance check") {
				t.Errorf("syntax help line must say it is not a conformance check: %q", line)
			}
			assertNoVerdict(t, "help", help)
			assertASCII(t, "help", help)
		})
	}
}

func TestSyntaxProfile_UnknownProfileListsAllFive(t *testing.T) {
	_, stderr, ec := runCLI(t, "validate", "--profile", "bogus", fixture(t, "minimal.pdf"))
	if ec != 2 {
		t.Errorf("exit %d, want 2", ec)
	}
	if !strings.Contains(stderr, "valid profiles: pdfa-1b, pdfua-1-structural, pdfua-2-structural, pdfcpu, syntax") {
		t.Errorf("stderr must list the five valid profiles: %q", stderr)
	}
}

// The fixtures are written by testdata/generate_test.go and committed.
func TestSyntaxProfile_FixturesAreOnDisk(t *testing.T) {
	dir := filepath.Join(projectRoot(t), "testdata", "object-syntax")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	want := []string{
		"duplicate-key.pdf", "header-mismatch.pdf", "missing-dict-value.pdf", "null-objects.pdf",
		"objstm-broken-object.pdf", "objstm-non-name-key.pdf", "offset-zero-entry.pdf",
		"shifted-offsets.pdf", "unterminated.pdf",
	}
	if !slices.Equal(names, want) {
		t.Errorf("testdata/object-syntax holds %v, want %v", names, want)
	}
}
