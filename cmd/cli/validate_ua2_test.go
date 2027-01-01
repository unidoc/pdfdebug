package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	ua2Profile  = "pdfua-2-structural"
	ua2RuleList = "marked, struct-tree-root, lang, marked-content-balance, mcid-unique, mcid-in-parent-tree, mcid-not-nested, " +
		"struct-elem-type, struct-type-standard, struct-namespace, objr-struct-parent"
)

func TestProfileRuleLines_PDFUA2Line(t *testing.T) {
	want := "  " + ua2Profile + " checks 11 rules: " + ua2RuleList + " (a structural subset of PDF/UA-2, not a PDF/UA-2 conformance check"
	for _, line := range profileRuleLines() {
		if strings.HasPrefix(line, "  "+ua2Profile+" ") {
			if !strings.HasPrefix(line, want) {
				t.Errorf("help line = %q, want it to start with %q", line, want)
			}
			return
		}
	}
	t.Errorf("no help line for %s:\n%s", ua2Profile, strings.Join(profileRuleLines(), "\n"))
}

func TestHelpNamesThePDFUA2Profile(t *testing.T) {
	help := usageText(t)
	const synopsis = "[--profile pdfa-1b|pdfua-1-structural|pdfua-2-structural|pdfcpu|syntax]"
	if line := commandLine(t, help, "validate "); !strings.Contains(line, synopsis) {
		t.Errorf("validate line in --help = %q, want %q", line, synopsis)
	}
	if line := commandUsageLine(t, "validate"); !strings.Contains(line, synopsis) {
		t.Errorf("validate usage line = %q, want %q", line, synopsis)
	}
	if n := strings.Count(help, "pdfdebug validate --profile "+ua2Profile+" file.pdf"); n != 1 {
		t.Errorf("--help shows the %s example %d times, want once", ua2Profile, n)
	}
	if _, stderr, _ := runDispatch(t, "validate", "--help"); !strings.Contains(stderr, "  "+ua2Profile+" checks 11 rules: ") {
		t.Errorf("validate --help does not list the rules of %s:\n%s", ua2Profile, stderr)
	}
}

// Exit 1 on an error-rule finding, 0 with warnings only or none, 2 on a file
// that does not open.
func TestValidatePDFUA2_ExitCodes(t *testing.T) {
	for _, c := range []struct {
		file string
		exit int
	}{
		{"ua2-structural-clean.pdf", 0},
		{"ua2-structural-namespace-not-listed.pdf", 0},
		{"untagged.pdf", 0},
		{"ua2-structural-unmapped-type.pdf", 1},
		{"encrypted.pdf", 2},
	} {
		t.Run(c.file, func(t *testing.T) {
			stdout, stderr, code := runDispatch(t, "validate", "--profile", ua2Profile, "--json", testdataPath(t, c.file))
			if code != c.exit {
				t.Fatalf("exit = %d, want %d\nstderr: %s", code, c.exit, stderr)
			}
			if strings.Contains(stderr, "unknown profile") {
				t.Fatalf("stderr = %q, want the profile accepted", stderr)
			}
			if c.exit == 2 {
				return
			}
			var res struct {
				Profile string `json:"profile"`
			}
			if err := json.Unmarshal([]byte(stdout), &res); err != nil || res.Profile != ua2Profile {
				t.Errorf("result profile %q (%v), want %s", res.Profile, err, ua2Profile)
			}
		})
	}
}
