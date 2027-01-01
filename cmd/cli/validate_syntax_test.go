package main

import (
	"encoding/json"
	"strings"
	"testing"
)

const syntaxRuleList = "object-unreadable, object-syntax, object-header, object-null, xref-entry"

// The syntax profile's help line names its five rules, says it re-reads
// objects with pdfcpu's strict parser on a separate parse, and does not call
// itself a structural subset of a standard.
func TestProfileRuleLines_SyntaxLine(t *testing.T) {
	lines := profileRuleLines()
	if len(lines) != 5 {
		t.Fatalf("profileRuleLines() = %d lines, want 5:\n%s", len(lines), strings.Join(lines, "\n"))
	}
	line := lines[4]
	if want := "  syntax checks 5 rules: " + syntaxRuleList + " ("; !strings.HasPrefix(line, want) {
		t.Errorf("syntax help line = %q, want it to start with %q", line, want)
	}
	for _, want := range []string{"strict parser", "separate parse", "not a conformance check"} {
		if !strings.Contains(line, want) {
			t.Errorf("syntax help line must say %q: %q", want, line)
		}
	}
	if strings.Contains(line, "structural subset of") {
		t.Errorf("syntax help line must not use the structural subset wording: %q", line)
	}
}

func TestValidateSynopsisNamesTheSyntaxProfile(t *testing.T) {
	help := usageText(t)
	if line := commandLine(t, help, "validate "); !strings.Contains(line, "syntax") {
		t.Errorf("validate line in --help must name the syntax profile: %q", line)
	}
	if line := commandUsageLine(t, "validate"); !strings.Contains(line, "syntax") {
		t.Errorf("validate usage line must name the syntax profile: %q", line)
	}
	if !strings.Contains(help, "valid profiles: pdfa-1b (default), pdfua-1-structural, pdfua-2-structural, pdfcpu, syntax") {
		t.Errorf("--help must list the five valid profiles:\n%s", help)
	}
}

func TestValidate_UnknownProfileListsTheFiveProfiles(t *testing.T) {
	_, stderr, code := runDispatch(t, "validate", "--profile", "bogus", testdataPath(t, "minimal.pdf"))
	if code != 2 {
		t.Errorf("exit = %d, want 2", code)
	}
	if !strings.Contains(stderr, "valid profiles: pdfa-1b, pdfua-1-structural, pdfua-2-structural, pdfcpu, syntax") {
		t.Errorf("stderr must list the five valid profiles: %q", stderr)
	}
}

// Exit 1 on an error-rule finding, 0 with warnings only or none, 2 on a file
// that does not open.
func TestValidateSyntax_ExitCodes(t *testing.T) {
	for _, c := range []struct {
		file string
		exit int
	}{
		{"minimal.pdf", 0},
		{"object-syntax/missing-dict-value.pdf", 1},
		{"object-syntax/header-mismatch.pdf", 1},
		{"object-syntax/null-objects.pdf", 0},
		{"object-syntax/offset-zero-entry.pdf", 0},
		{"malformed.pdf", 2},
		{"encrypted.pdf", 2},
	} {
		t.Run(c.file, func(t *testing.T) {
			stdout, stderr, code := runDispatch(t, "validate", "--profile", "syntax", "--json", testdataPath(t, c.file))
			if code != c.exit {
				t.Fatalf("exit = %d, want %d\nstdout: %s\nstderr: %s", code, c.exit, stdout, stderr)
			}
			if c.exit == 2 {
				return
			}
			var res struct {
				Profile string `json:"profile"`
				Rules   []struct {
					RuleID string `json:"ruleId"`
				} `json:"rules"`
			}
			if err := json.Unmarshal([]byte(stdout), &res); err != nil {
				t.Fatalf("decode JSON: %v\n%s", err, stdout)
			}
			var ids []string
			for _, r := range res.Rules {
				ids = append(ids, r.RuleID)
			}
			if res.Profile != "syntax" || strings.Join(ids, ", ") != syntaxRuleList {
				t.Errorf("profile %q, rules %v; want syntax and %s", res.Profile, ids, syntaxRuleList)
			}
		})
	}
}
