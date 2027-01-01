package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"unidoc-pdf-debugger/internal/pdfcore"
)

// validateUsage is the one-line usage string for the validate command.
var validateUsage = usageLine("validate")

// runValidate handles the top-level `validate` command: run the named subset
// of structural checks for a profile and report problems. It uses a
// three-way exit contract distinct from the `dump` commands:
//
//	0  ran successfully, ZERO error-severity problems (warnings/info allowed)
//	1  ran successfully AND found >=1 error-severity problem (the CI gate), or
//	   an error-severity rule could not be evaluated
//	2  operational or usage error (missing/unreadable file, unknown profile, bad
//	   args, view failure)
//
// Exit 0 means "no structural errors found," NOT "compliant/valid".
func runValidate(args []string) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	addPasswordFlag(fs, args)
	profileFlag := fs.String("profile", pdfcore.ProfilePDFA1B, "Rule profile: pdfa-1b (default), pdfua-1-structural, pdfua-2-structural, pdfcpu or syntax")
	jsonFlag := fs.Bool("json", false, "Output structured JSON (default is human-readable plain text)")
	prettyFlag := fs.Bool("pretty", false, "Indent JSON output (no effect on plain text)")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, validateUsage)
		if errors.Is(err, flag.ErrHelp) {
			for _, line := range profileRuleLines() {
				fmt.Fprintln(os.Stderr, line)
			}
		}
		return 2
	}

	// The argument SHAPE is checked before any flag VALUE, so a flag written
	// after the file (which Go's flag package delivers as a spare positional)
	// draws the usage line rather than a complaint about a flag the caller
	// never passed.
	if !requirePositionals(fs, 1, validateUsage) {
		return 2
	}

	profile := *profileFlag
	// An unknown profile is a usage error - list the valid profiles to
	// stderr, no partial run, operational exit (2).
	if !slices.Contains(pdfcore.ValidProfiles, profile) {
		fmt.Fprintf(os.Stderr, "unknown profile %q; valid profiles: %s\n", profile, strings.Join(pdfcore.ValidProfiles, ", "))
		return 2
	}

	return execValidate(fs.Arg(0), profile, *jsonFlag, *prettyFlag)
}

// execValidate opens the PDF, runs the profile's rule set, and renders the
// result. Under pdfa-1b the ErrEncryptedPDF and ErrUnsupportedEncryption open
// failures are reconciled into a single error-severity encryption problem
// (exit 1), not a bare operational error. Other open failures and view
// failures are operational (exit 2).
func execValidate(filePath, profile string, jsonOut, pretty bool) (exitCode int) {
	defer func() {
		if r := recover(); r != nil {
			writeJSONError(os.Stderr, fmt.Sprintf("internal error: %v", r))
			exitCode = 2
		}
	}()

	ins := pdfcore.NewInspector()
	_, code, err := openWithRunPassword(ins, "cli", filePath, false)
	if code != 0 {
		return code
	}
	if err != nil {
		if (errors.Is(err, pdfcore.ErrEncryptedPDF) || errors.Is(err, pdfcore.ErrUnsupportedEncryption)) && profile == pdfcore.ProfilePDFA1B {
			// Reconciliation: no-encryption is a PDF/A-1b rule, and an encrypted
			// file that cannot be opened never reaches Validate as an open tab,
			// so surface encryption as an error problem here (exit 1). Only
			// under the PDF/A profile - a PDF/UA-structural run has no
			// encryption rule and must never gate on one, so an unopenable
			// encrypted file there is operational (exit 2). A wrong password is
			// operational under every profile: the run did not happen.
			return renderValidate(pdfcore.EncryptedResult(), jsonOut, pretty)
		}
		return handleOpenError(err, "") // operational: exit 2
	}
	defer func() { _ = ins.Close("cli") }()

	res, err := ins.Validate("cli", profile)
	if err != nil {
		writeJSONError(os.Stderr, err.Error())
		return 2
	}
	return renderValidate(res, jsonOut, pretty)
}

// renderValidate writes the result (plain text default, --json opts in) and
// returns the compliance-gate exit code: 1 when any error-severity problem was
// found, else 0. It ALSO returns 1 (fail closed) when a rule whose registry
// severity is error could not be evaluated (degraded to an info problem) -
// reporting exit 0 "no structural errors" for a file whose required rule never
// actually ran would silently pass a CI gate on an unverified document. A
// warning-severity rule that could not be evaluated does not gate.
func renderValidate(res *pdfcore.ValidationResult, jsonOut, pretty bool) int {
	if jsonOut {
		if err := emit(os.Stdout, res, pretty); err != nil {
			writeJSONError(os.Stderr, fmt.Sprintf("failed to write output: %v", err))
			return 2
		}
	} else if err := printValidatePlain(os.Stdout, res); err != nil {
		writeJSONError(os.Stderr, fmt.Sprintf("failed to write output: %v", err))
		return 2
	}
	if res.Summary.Errors > 0 || errorRuleNotEvaluated(res) {
		return 1
	}
	return 0
}

// errorRuleNotEvaluated reports whether a rule whose registry severity is
// error could not be evaluated in res.
func errorRuleNotEvaluated(res *pdfcore.ValidationResult) bool {
	for _, r := range res.Rules {
		if !r.Evaluated && r.Severity == "error" {
			return true
		}
	}
	return false
}

// severityOrder is the display order for the grouped plain-text problem list.
var severityOrder = []string{"error", "warning", "info"}

// profileRuleLines returns one help line per profile naming the rules it
// checks and the standard it is a structural subset of, built from the
// registry. The pdfcpu and syntax profiles' lines say they run pdfcpu's
// validator or its strict parser instead.
func profileRuleLines() []string {
	lines := make([]string, 0, len(pdfcore.ValidProfiles))
	for _, profile := range pdfcore.ValidProfiles {
		rules := pdfcore.ProfileRules(profile)
		ids := make([]string, 0, len(rules))
		for _, r := range rules {
			ids = append(ids, r.RuleID)
		}
		what := fmt.Sprintf("a structural subset of %[1]s, not a %[1]s conformance check", pdfcore.ProfileStandard(profile))
		switch profile {
		case pdfcore.ProfilePdfcpu:
			what = "pdfcpu's own relaxed validator on a separate parse, not a conformance check"
		case pdfcore.ProfileSyntax:
			what = "every in-use object re-read with pdfcpu's strict parser on a separate parse, not a conformance check"
		}
		lines = append(lines, fmt.Sprintf("  %s checks %d %s: %s (%s)",
			profile, len(rules), plural(len(rules), "rule"), strings.Join(ids, ", "), what))
	}
	return lines
}

// ruleOutcome is the plain-text outcome column for one rule.
func ruleOutcome(r pdfcore.RuleInfo) string {
	if !r.Evaluated {
		return "not evaluated"
	}
	return fmt.Sprintf("%d found", r.Findings)
}

// writeRulesChecked renders the rules that ran as aligned columns: rule id,
// spec ref, outcome, and what the rule checks.
func writeRulesChecked(b *strings.Builder, rules []pdfcore.RuleInfo) {
	idW, specW, outW := 0, 0, 0
	for _, r := range rules {
		idW = max(idW, len(r.RuleID))
		specW = max(specW, len(r.SpecRef))
		outW = max(outW, len(ruleOutcome(r)))
	}
	fmt.Fprintf(b, "Rules checked (%d):\n", len(rules))
	for _, r := range rules {
		fmt.Fprintf(b, "  %-*s  %-*s  %-*s  %s\n", idW, r.RuleID, specW, r.SpecRef, outW, ruleOutcome(r), r.Checks)
	}
	b.WriteString("\n")
}

// printValidatePlain renders the scope sentence, the rules that ran with their
// outcomes, the grouped problem list and a summary count. NON-CONTRACTUAL; use
// --json to parse. It always carries the not-authoritative disclaimer and never
// states an authoritative conformance verdict.
func printValidatePlain(out io.Writer, res *pdfcore.ValidationResult) error {
	var b strings.Builder
	fmt.Fprintf(&b, "Validation profile: %s\n", res.Profile)
	fmt.Fprintf(&b, "%s\n", res.Disclaimer)
	fmt.Fprintf(&b, "%s\n\n", res.Scope)
	writeRulesChecked(&b, res.Rules)

	if len(res.Problems) == 0 {
		fmt.Fprintf(&b, "none of the %d %s checked found a problem\n\n", len(res.Rules), plural(len(res.Rules), "rule"))
	} else {
		for _, sev := range severityOrder {
			group := problemsBySeverity(res.Problems, sev)
			if len(group) == 0 {
				continue
			}
			fmt.Fprintf(&b, "%s problems:\n", strings.ToUpper(sev))
			for _, p := range group {
				fmt.Fprintf(&b, "  [%s] %s\n", p.RuleID, p.Message)
				if p.ObjRef != "" {
					fmt.Fprintf(&b, "      object: %s  (%s)\n", p.ObjRef, p.ObjNodeID)
				} else {
					b.WriteString("      object: (document-level)\n")
				}
				fmt.Fprintf(&b, "      spec: %s\n", p.SpecRef)
			}
			b.WriteString("\n")
		}
	}

	fmt.Fprintf(&b, "Summary: %d %s, %d %s",
		res.Summary.Errors, plural(res.Summary.Errors, "error"),
		res.Summary.Warnings, plural(res.Summary.Warnings, "warning"))
	// Surface degraded (info) rules so a "0 errors, 0 warnings" line never hides
	// a rule that could not be evaluated.
	if res.Summary.Info > 0 {
		fmt.Fprintf(&b, ", %d %s", res.Summary.Info, plural(res.Summary.Info, "info problem"))
	}
	b.WriteString("\n")
	// renderValidate exits 1 when an error-severity rule could not be
	// evaluated even with no errors; name that cause next to the summary.
	if res.Summary.Errors == 0 && errorRuleNotEvaluated(res) {
		b.WriteString("Exit status 1: a rule that gates the exit code could not be evaluated\n")
	}
	_, err := io.WriteString(out, b.String())
	return err
}

// problemsBySeverity filters problems to those matching sev.
func problemsBySeverity(ps []pdfcore.Problem, sev string) []pdfcore.Problem {
	out := make([]pdfcore.Problem, 0, len(ps))
	for _, p := range ps {
		if p.Severity == sev {
			out = append(out, p)
		}
	}
	return out
}

// plural returns word or its simple plural for n.
func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}
