package pdfcore

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Severity classifies a Problem. It is a fixed property declared per rule in
// the registry (never computed per run). An "error" rule gates the CLI exit
// code, both through its findings and when it could not be evaluated; a
// "warning" rule never gates. Every PDF/A-1b rule is "error"; PDF/UA-1 and
// PDF/UA-2 rules are "error" or "warning" per rule. "info" is reserved for the
// degraded-rule signal.
type Severity = string

// Profile names the bounded, versioned rule subset selected for a run. Exactly
// one profile runs per Validate call.
const (
	// ProfilePDFA1B is the default profile: the PDF/A-1b structural rule set
	// (all error severity).
	ProfilePDFA1B = "pdfa-1b"
	// ProfilePDFUA1Structural is the PDF/UA-1 structural subset: catalog,
	// balance, uniqueness and nesting rules (warning), ParentTree reachability,
	// /S, role mapping and OBJR /StructParent link rules (error).
	ProfilePDFUA1Structural = "pdfua-1-structural"
	// ProfilePDFUA2Structural is the PDF/UA-2 structural subset: the rules of
	// ProfilePDFUA1Structural with structure types judged by namespace, and a
	// rule on the namespaces elements name (warning).
	ProfilePDFUA2Structural = "pdfua-2-structural"
	// ProfilePdfcpu runs pdfcpu's own relaxed validator on a separate parse of
	// the file: pdfcpu-validator (error) holds its fatal problem and
	// pdfcpu-notices (warning) the notices from its validation report.
	ProfilePdfcpu = "pdfcpu"
	// ProfileSyntax re-reads every in-use object with pdfcpu's strict parser
	// on a separate parse of the file: object-unreadable, object-syntax and
	// object-header (error), object-null and xref-entry (warning).
	ProfileSyntax = "syntax"
)

// ValidProfiles lists every accepted --profile value, in display order. Used by
// the CLI to report an unknown profile and by callers to enumerate choices.
var ValidProfiles = []string{ProfilePDFA1B, ProfilePDFUA1Structural, ProfilePDFUA2Structural, ProfilePdfcpu, ProfileSyntax}

// DisclaimerText is the always-visible honesty guardrail. It states
// plainly that the checks are structural only and defers authoritative
// conformance to veraPDF. It is carried on every ValidationResult so JSON
// consumers never have to infer it.
const DisclaimerText = "structural checks only - not full conformance; use veraPDF for authoritative PDF/A / PDF/UA validation"

// ErrUnknownProfile signals an unrecognized --profile value. The CLI maps it to
// the operational-error exit code (2) with the valid profiles listed to stderr.
var ErrUnknownProfile = errors.New("unknown validation profile")

// Problem is one structural conformance finding. Severity/RuleID/Profile/SpecRef
// come from the rule registry (the single source of truth); Message/ObjRef/
// ObjNodeID are computed by the rule's check. ObjNodeID is the obj:{gen}:{num}
// tree-node id (gen-then-num) the GUI selection wiring consumes; it is present
// whenever ObjRef is. Document-level problems (e.g. missing /Lang) carry empty
// ObjRef/ObjNodeID.
type Problem struct {
	// RuleID is the stable rule identifier (e.g. "font-embedding").
	RuleID string `json:"ruleId"`
	// Profile is the profile that emitted this problem (self-describing for
	// JSON consumers and future multi-profile runs).
	Profile string `json:"profile"`
	// Severity is the registry-declared severity ("error" | "warning" | "info").
	Severity Severity `json:"severity"`
	// Message is the human-readable defect description.
	Message string `json:"message"`
	// ObjRef is the "N G R" reference of the offending object; empty for
	// document-level problems.
	ObjRef string `json:"objRef"`
	// ObjNodeID is the obj:{gen}:{num} tree-node id; present whenever ObjRef is.
	ObjNodeID string `json:"objNodeId"`
	// SpecRef is the ISO 32000 / PDF/A / PDF/UA clause reference (never empty).
	SpecRef string `json:"specRef"`
}

// ValidationSummary is the error/warning/info tally over all problems.
type ValidationSummary struct {
	// Errors is the count of error-severity problems (the CI gate signal).
	Errors int `json:"errors"`
	// Warnings is the count of warning-severity problems.
	Warnings int `json:"warnings"`
	// Info is the count of info-severity problems (degraded rules that could
	// not be evaluated). Surfaced so a "0 errors, 0 warnings" summary never
	// silently hides a rule that failed to run.
	Info int `json:"info"`
}

// RuleInfo describes one registry rule and, on a result, its outcome in that run.
type RuleInfo struct {
	// RuleID is the stable rule identifier.
	RuleID string `json:"ruleId"`
	// SpecRef is the clause reference.
	SpecRef string `json:"specRef"`
	// Severity is the registry-declared severity.
	Severity Severity `json:"severity"`
	// Checks says what the check tests, including its coverage bound.
	Checks string `json:"checks"`
	// Evaluated is false when the rule degraded to an info problem.
	Evaluated bool `json:"evaluated"`
	// Findings is the number of problems the rule emitted in this run (0 when
	// not evaluated).
	Findings int `json:"findings"`
}

// ValidationResult is the document-level outcome of one Validate run: the
// selected profile, the tally, every problem, the always-present honesty
// disclaimer, the profile's scope sentence and the rules that ran with their
// outcomes. It is the shape the CLI marshals and the GUI binding returns.
type ValidationResult struct {
	// Profile is the profile that ran.
	Profile string `json:"profile"`
	// Summary is the error/warning tally.
	Summary ValidationSummary `json:"summary"`
	// Problems is every finding, rule order. Non-nil (empty on a clean run).
	Problems []Problem `json:"problems"`
	// Disclaimer is the not-authoritative note, always populated.
	Disclaimer string `json:"disclaimer"`
	// Scope says which subset of the standard the profile covers and what it
	// does not examine.
	Scope string `json:"scope"`
	// Rules lists the rules that ran, registry order, with their outcomes.
	// Non-nil.
	Rules []RuleInfo `json:"rules"`
}

// ruleHit is a rule's raw finding before the engine stamps the registry-owned
// RuleID/Profile/Severity/SpecRef onto it.
type ruleHit struct {
	message   string
	objRef    string
	objNodeID string
}

// rule is one entry in the bounded, documented rule registry. Adding a rule is
// a code change, not a config change. Severity is a fixed property of the rule
// here, not computed per run. checks is a short plain-ASCII phrase saying what
// the check tests, including its coverage bound. Exactly one of check and
// checkStructure is set. check reads the document; checkStructure reads the
// run's structure report, after the engine has read the catalog. Either
// returns an error when it could not read what it needs to decide; the rule
// is then reported as not evaluated. The pdfcpu and syntax profiles' rules
// set neither: one run decides all of a profile's rules (see validatePdfcpu
// and validateSyntax).
type rule struct {
	id       string
	profile  string
	severity Severity
	specRef  string
	checks   string
	check    func(doc *DocumentState) ([]ruleHit, error)
	// checkStructure, when set instead of check, reads the run's structure
	// report.
	checkStructure func(doc *DocumentState, rep *StructureReport) ([]ruleHit, error)
}

// ruleRegistry is the single source of truth for the bounded structural rule
// set. PDF/A-1b rules are all "error" (they gate the CLI exit code). PDF/UA-1
// and PDF/UA-2 mcid-in-parent-tree, struct-elem-type, struct-type-standard and
// objr-struct-parent are "error" and gate; the catalog rules, the balance,
// uniqueness and nesting rules and PDF/UA-2 struct-namespace are "warning"
// (they do not gate). The syntax profile's object-unreadable,
// object-syntax and object-header rules are "error"; object-null and
// xref-entry are "warning".
//
// RULE DELTA (veraPDF checks we deliberately do NOT implement - the structural
// firewall, cross-referenced from tests/compliance-validation/
// oracle_verapdf_test.go): transparency / blend-mode rules (PDF/A-1 6.2.4,
// 6.4), annotation-flag rules (6.5.3), action restrictions beyond JavaScript /
// Launch (6.6.1), the full XMP-property schema (6.7.x beyond packet presence +
// /Info consistency), interactive-form / NeedAppearances (6.9), and ICC-profile
// internal correctness (only /OutputIntent PRESENCE is ours, not profile
// validity). Those are veraPDF's job; this tool never claims authoritative
// conformance. See DisclaimerText and profileInfos, whose scope sentences name
// these gaps on every result.
var ruleRegistry = []rule{
	// --- PDF/A-1b structural rules (all error, gating) -----------------------
	{
		id: "font-embedding", profile: ProfilePDFA1B, severity: "error",
		specRef: "ISO 19005-1:2005, 6.3.4",
		checks:  "each non-Type3 font stored as an indirect object has /FontFile, /FontFile2 or /FontFile3 (Type3 exempt; inline font dicts not read)",
		check:   checkFontEmbedding,
	},
	{
		id: "no-encryption", profile: ProfilePDFA1B, severity: "error",
		specRef: "ISO 19005-1:2005, 6.1.3",
		checks:  "trailer has no /Encrypt entry",
		check:   checkNoEncryption,
	},
	{
		id: "output-intent", profile: ProfilePDFA1B, severity: "error",
		specRef: "ISO 19005-1:2005, 6.2.2",
		checks:  "catalog /OutputIntents non-empty, required only when a page content stream or any form XObject in a page's /Resources (used or not) sets a device colour (rg RG k K g G or a /DeviceRGB, /DeviceCMYK or /DeviceGray name; a page or stream that cannot be read leaves the rule not evaluated); annotation appearances, patterns, shadings, images, Type3 glyphs and /ColorSpace resources not read",
		check:   checkOutputIntent,
	},
	{
		id: "no-js-launch", profile: ProfilePDFA1B, severity: "error",
		specRef: "ISO 19005-1:2005, 6.6.1",
		checks:  "no JavaScript or Launch action stored as an indirect object or as a direct catalog /OpenAction (inline actions elsewhere, such as an annotation /A, and /Names and /AA not walked)",
		check:   checkNoJSLaunch,
	},
	{
		id: "xmp-metadata", profile: ProfilePDFA1B, severity: "error",
		specRef: "ISO 19005-1:2005, 6.7.2/6.7.3",
		checks:  "XMP packet present; /Info and XMP agree on Title, Author, Subject, Keywords, Creator and Producer where both have them (dates not compared; multi-value XMP entries skipped)",
		check:   checkXMPMetadata,
	},
	{
		id: "document-id", profile: ProfilePDFA1B, severity: "error",
		specRef: "ISO 19005-1:2005, 6.1.3",
		checks:  "trailer has an /ID entry",
		check:   checkDocumentID,
	},
	// --- PDF/UA-1 structural subset (ParentTree, /S, RoleMap, OBJR error, rest warning)
	{
		id: "marked", profile: ProfilePDFUA1Structural, severity: "warning",
		specRef: "ISO 14289-1:2014, 7.1",
		checks:  "catalog /MarkInfo /Marked is true",
		check:   whenReadable(checkMarked, "MarkInfo", "Marked"),
	},
	{
		id: "struct-tree-root", profile: ProfilePDFUA1Structural, severity: "warning",
		specRef: "ISO 14289-1:2014, 7.1",
		checks:  "catalog has a /StructTreeRoot that is not null or a reference to a missing object (presence only, contents not read)",
		check:   whenReadable(checkStructTreeRoot, "StructTreeRoot"),
	},
	{
		id: "lang", profile: ProfilePDFUA1Structural, severity: "warning",
		specRef: "ISO 14289-1:2014, 7.2",
		checks:  "catalog /Lang is a non-empty string",
		check:   whenReadable(checkLang, "Lang"),
	},
	{
		id: "marked-content-balance", profile: ProfilePDFUA1Structural, severity: "warning",
		specRef:        "ISO 14289-1:2014, 7.1; ISO 32000-1:2008, 14.6.1",
		checks:         "every page's content stream (its /Contents, an array read as one stream) closes every BMC/BDC it opens and has no EMC without an open sequence; a content stream that cannot be decoded or a page whose /Contents cannot be read is reported here; form XObjects, annotation appearances and Type3 glyphs not scanned",
		checkStructure: checkMarkedContentBalance,
	},
	{
		id: "mcid-unique", profile: ProfilePDFUA1Structural, severity: "warning",
		specRef:        "ISO 14289-1:2014, 7.1; ISO 32000-1:2008, 14.7.4.2",
		checks:         "no MCID marks more than one BDC in a page's content stream (its /Contents read as one stream); unreadable content is reported under marked-content-balance; form XObjects not scanned",
		checkStructure: checkMCIDUnique,
	},
	{
		id: "mcid-in-parent-tree", profile: ProfilePDFUA1Structural, severity: "error",
		specRef:        "ISO 14289-1:2014, 7.1; ISO 32000-1:2008, 14.7.4.4",
		checks:         "every MCID in a page's content stream reaches a structure element through the page's /StructParents and its ParentTree array; a BDC whose MCID cannot be read, and page content or a content stream that cannot be decoded, is reported here as not checked; whether that element's /K claims the MCID is not checked; form XObjects not scanned",
		checkStructure: checkMCIDInParentTree,
	},
	{
		id: "mcid-not-nested", profile: ProfilePDFUA1Structural, severity: "warning",
		specRef:        "ISO 14289-1:2014, 7.1; ISO 32000-1:2008, 14.7.4.1",
		checks:         "no BDC carrying an MCID opens inside another open sequence that carries an MCID in a page's content stream (BMC and MCID-less BDC may wrap one); unreadable content is reported under marked-content-balance; form XObjects not scanned",
		checkStructure: checkMCIDNotNested,
	},
	{
		id: "struct-elem-type", profile: ProfilePDFUA1Structural, severity: "error",
		specRef:        "ISO 14289-1:2014, 7.1; ISO 32000-1:2008, 14.7.2",
		checks:         "every structure element reached from /StructTreeRoot /K has a non-empty /S name (absent, empty or not a name is reported, and an element or other /K entry that cannot be read is reported as not checked, with everything below it); role mapping is checked by struct-type-standard",
		checkStructure: checkStructElemType,
	},
	{
		id: "struct-type-standard", profile: ProfilePDFUA1Structural, severity: "error",
		specRef:        "ISO 14289-1:2014, 7.1; ISO 32000-1:2008, 14.7.3, 14.8.4",
		checks:         "every structure element's /S, followed through /RoleMap to the first standard structure type of ISO 32000-1 14.8.4, reaches one; a /RoleMap cycle or a mapping to an empty name is reported, and so is an element whose walk reaches a standard type that /RoleMap maps further; /RoleMap entries no element reaches are not checked; an element whose role mapping cannot be read is reported as not checked; an element without a usable /S is left to struct-elem-type",
		checkStructure: checkStructTypeStandard,
	},
	{
		id: "objr-struct-parent", profile: ProfilePDFUA1Structural, severity: "error",
		specRef:        "ISO 14289-1:2014, 7.18.1, 7.18.5; ISO 32000-1:2008, 14.7.4.3, 14.7.4.4",
		checks:         "every OBJR in the structure tree names an object whose /StructParent is a ParentTree key whose value is the element holding the OBJR; an OBJR with no usable /Obj is reported; annotations and XObjects that no OBJR names are not checked",
		checkStructure: checkOBJRStructParent,
	},
	// --- PDF/UA-2 structural subset (same severities as PDF/UA-1, struct-namespace warning)
	{
		id: "marked", profile: ProfilePDFUA2Structural, severity: "warning",
		specRef: "ISO 14289-2:2024, 6.2; ISO 32000-2:2020, 14.8.1",
		checks:  "catalog /MarkInfo /Marked is true",
		check:   whenReadable(checkMarked, "MarkInfo", "Marked"),
	},
	{
		id: "struct-tree-root", profile: ProfilePDFUA2Structural, severity: "warning",
		specRef: "ISO 14289-2:2024, 8.2.1; ISO 32000-2:2020, 14.7.2",
		checks:  "catalog has a /StructTreeRoot that is not null or a reference to a missing object (presence only, contents not read)",
		check:   whenReadable(checkStructTreeRoot, "StructTreeRoot"),
	},
	{
		id: "lang", profile: ProfilePDFUA2Structural, severity: "warning",
		specRef: "ISO 14289-2:2024, 8.4.4",
		checks:  "catalog /Lang is a non-empty string",
		check:   whenReadable(checkLang, "Lang"),
	},
	{
		id: "marked-content-balance", profile: ProfilePDFUA2Structural, severity: "warning",
		specRef:        "ISO 14289-2:2024, 6.2; ISO 32000-2:2020, 14.6.1",
		checks:         "every page's content stream (its /Contents, an array read as one stream) closes every BMC/BDC it opens and has no EMC without an open sequence; a content stream that cannot be decoded or a page whose /Contents cannot be read is reported here; form XObjects, annotation appearances and Type3 glyphs not scanned",
		checkStructure: checkMarkedContentBalance,
	},
	{
		id: "mcid-unique", profile: ProfilePDFUA2Structural, severity: "warning",
		specRef:        "ISO 14289-2:2024, 6.2; ISO 32000-2:2020, 14.7.5.2",
		checks:         "no MCID marks more than one BDC in a page's content stream (its /Contents read as one stream); unreadable content is reported under marked-content-balance; form XObjects not scanned",
		checkStructure: checkMCIDUnique,
	},
	{
		id: "mcid-in-parent-tree", profile: ProfilePDFUA2Structural, severity: "error",
		specRef:        "ISO 14289-2:2024, 8.2.2; ISO 32000-2:2020, 14.7.5.4",
		checks:         "every MCID in a page's content stream reaches a structure element through the page's /StructParents and its ParentTree array; a BDC whose MCID cannot be read, and page content or a content stream that cannot be decoded, is reported here as not checked; whether that element's /K claims the MCID is not checked; form XObjects not scanned",
		checkStructure: checkMCIDInParentTree,
	},
	{
		id: "mcid-not-nested", profile: ProfilePDFUA2Structural, severity: "warning",
		specRef:        "ISO 14289-2:2024, 6.2; ISO 32000-2:2020, 14.7.5.1.1",
		checks:         "no BDC carrying an MCID opens inside another open sequence that carries an MCID in a page's content stream (BMC and MCID-less BDC may wrap one); unreadable content is reported under marked-content-balance; form XObjects not scanned",
		checkStructure: checkMCIDNotNested,
	},
	{
		id: "struct-elem-type", profile: ProfilePDFUA2Structural, severity: "error",
		specRef:        "ISO 14289-2:2024, 8.2.4; ISO 32000-2:2020, 14.7.2",
		checks:         "every structure element reached from /StructTreeRoot /K has a non-empty /S name (absent, empty or not a name is reported, and an element or other /K entry that cannot be read is reported as not checked, with everything below it); role mapping is checked by struct-type-standard",
		checkStructure: checkStructElemType,
	},
	{
		id: "struct-type-standard", profile: ProfilePDFUA2Structural, severity: "error",
		specRef:        "ISO 14289-2:2024, 8.2.4; ISO 32000-2:2020, 14.7.3, 14.7.4.2, 14.8.4, 14.8.6",
		checks:         "every structure element the walk reaches has an /S that is a standard structure type of its namespace (PDF 1.7, PDF 2.0 or MathML; PDF 1.7 when /NS is absent or does not lead to a dictionary) or that /RoleMapNS, and /RoleMap for a PDF 1.7 type, take to one; a mapping that returns to a type already met, a /RoleMapNS mapping to another type of a namespace already met and a mapping of more than 1000 steps are reported; /RoleMap may map one PDF 1.7 type to another; an element whose namespace or role mapping cannot be read is reported as not checked; a type without /NS that PDF 2.0 has too is left to struct-namespace; mappings no element reaches are not checked; an element without a usable /S is left to struct-elem-type",
		checkStructure: checkNamespacedStructType,
	},
	{
		id: "struct-namespace", profile: ProfilePDFUA2Structural, severity: "warning",
		specRef:        "ISO 14289-2:2024, 6.2, 8.2.4; ISO 32000-2:2020, 14.7.2, 14.7.4.2, 14.8.6.2",
		checks:         "every structure element's /NS, when present, is a reference to a namespace dictionary that has an /NS string and is listed in the structure tree root's /Namespaces (by object or by the same URI), and every /RoleMapNS array an element's role mapping reaches names its target namespace by a reference to a dictionary (in a direct namespace dictionary only the first such fault is reported, on the element); an element without /NS has a type that is, or maps to, one unique to PDF 1.7 (one finding for the whole document, on the first element that does not); an element whose namespaces cannot be read is reported as not checked; namespaces no element names are not checked",
		checkStructure: checkStructNamespace,
	},
	{
		id: "objr-struct-parent", profile: ProfilePDFUA2Structural, severity: "error",
		specRef:        "ISO 14289-2:2024, 6.2, 8.9.2.1; ISO 32000-2:2020, 14.7.5.3, 14.7.5.4",
		checks:         "every OBJR in the structure tree names an object whose /StructParent is a ParentTree key whose value is the element holding the OBJR; an OBJR with no usable /Obj is reported; annotations and XObjects that no OBJR names are not checked",
		checkStructure: checkOBJRStructParent,
	},
	// --- pdfcpu's own validator on a separate parse (validator error, notices warning)
	{
		id: "pdfcpu-validator", profile: ProfilePdfcpu, severity: "error",
		specRef: "pdfcpu",
		checks:  "pdfcpu's relaxed validator accepts the document; it stops at the first problem",
	},
	{
		id: "pdfcpu-notices", profile: ProfilePdfcpu, severity: "warning",
		specRef: "pdfcpu",
		checks:  "repairs, digested violations and skipped objects pdfcpu records in its validation report",
	},
	// --- pdfcpu's strict object parser on a separate parse (unreadable, syntax, header error; null, xref warning)
	{
		id: "object-unreadable", profile: ProfileSyntax, severity: "error",
		specRef: "ISO 32000-1:2008, 7.3, 7.3.10",
		checks:  "every in-use object, in an object stream or not, that pdfcpu cannot parse, an object holding only a comment included; pdfcpu skips it and pdfdebug shows it as null",
	},
	{
		id: "object-syntax", profile: ProfileSyntax, severity: "error",
		specRef: "ISO 32000-1:2008, 7.3.7",
		checks:  "every in-use object, in an object stream or not, that pdfcpu's relaxed parser reads only by skipping or replacing part of it: a dictionary key that is not a name, a duplicate key, or anything else pdfcpu's strict parser rejects; what pdfdebug shows differs from what was written. Faults pdfcpu repairs without an error even in strict mode are not detected: a key followed by a line break and no value, and unknown tokens such as foo or <zz> used as values",
	},
	{
		id: "object-header", profile: ProfileSyntax, severity: "error",
		specRef: "ISO 32000-1:2008, 7.3.10, 7.5.4",
		checks:  "the object header at each in-use entry's offset names that entry's object number and generation (objects in object streams have no header and are not checked)",
	},
	{
		id: "object-null", profile: ProfileSyntax, severity: "warning",
		specRef: "ISO 32000-1:2008, 7.3.9, 7.3.10",
		checks:  "in-use objects that read as null with no parse error: the body is empty or white space, written as null, or holds tokens pdfcpu reads as null; pdfcpu gives no reason",
	},
	{
		id: "xref-entry", profile: ProfileSyntax, severity: "warning",
		specRef: "ISO 32000-1:2008, 7.5.4",
		checks:  "cross-reference data pdfcpu reads around: an in-use entry with offset 0, which it skips or reads as null, and a startxref offset that lands before the xref keyword, after which it reads each object that does not parse at its table offset a fixed number of bytes further on; a table pdfcpu rebuilds by scanning the file is not detected",
	},
}

// profileInfo is the per-profile display data: the standard the profile is a
// subset of and the scope sentence printed with every result.
type profileInfo struct {
	standard string
	scope    string
}

// profileInfos holds the standard name and scope sentence per profile. A scope
// sentence names only what the listed rules cover and what is not examined.
var profileInfos = map[string]profileInfo{
	ProfilePDFA1B: {
		standard: "PDF/A-1b",
		scope: "A structural subset of PDF/A-1b limited to the rules listed. Transparency, annotations, " +
			"actions other than JavaScript and Launch, the full XMP schema, interactive forms and ICC profile " +
			"contents are not checked. This is not a PDF/A-1b conformance check.",
	},
	ProfilePDFUA1Structural: {
		standard: "PDF/UA-1",
		scope: "A structural subset of PDF/UA-1 limited to the rules listed: catalog entries, the /S of each " +
			"structure element and its role mapping to a standard type, the /StructParent link of each object an " +
			"OBJR names, and marked-content balance, MCID uniqueness, MCID nesting and ParentTree reachability in " +
			"page content. Content outside marked content, form XObject and annotation content, annotations no " +
			"OBJR names, alternate text, fonts and the rest of the structure tree are not examined. This is not " +
			"a PDF/UA-1 conformance check.",
	},
	ProfilePDFUA2Structural: {
		standard: "PDF/UA-2",
		scope: "A structural subset of PDF/UA-2 limited to the rules listed: catalog entries, the /S of each " +
			"structure element and its role mapping to a standard type in the PDF 1.7, PDF 2.0 or MathML " +
			"namespace, the namespaces elements name, the /StructParent link of each object an OBJR names, and " +
			"marked-content balance, MCID uniqueness, MCID nesting and ParentTree reachability in page content. " +
			"The PDF 2.0 Document element required as the root's only child, which types may contain which, the " +
			"types PDF/UA-2 restricts (H, Note), content outside marked content, form XObject and annotation " +
			"content, annotations no OBJR names, alternate text, fonts, metadata and the rest of the structure " +
			"tree are not examined. This is not a PDF/UA-2 conformance check.",
	},
	ProfilePdfcpu: {
		standard: "pdfcpu validator (relaxed mode)",
		scope: "pdfcpu's own validator in relaxed mode, run on a separate parse of the file; the displayed " +
			"document is not changed. Validation stops at the first fatal problem. pdfcpu records only a subset " +
			"of its repairs in its validation report and writes the rest to its log, so the notice list is " +
			"partial. This is not a conformance check.",
	},
	ProfileSyntax: {
		standard: "pdfcpu object parser (strict mode)",
		scope: "A subset of syntax checks: every in-use object, including those in object streams, is read again " +
			"with pdfcpu's strict parser on a separate parse of the file, and the object header at each entry's " +
			"offset is compared with the entry. Stream data and lengths, content streams, what objects mean and a " +
			"cross-reference table pdfcpu rebuilt by scanning the file are not examined, and offsets are those of " +
			"whole objects. This is not a conformance check.",
	},
}

// ProfileRules returns the registry rules of profile in registry order, with
// Evaluated and Findings zero. An unknown profile returns an empty non-nil
// slice.
func ProfileRules(profile string) []RuleInfo {
	out := []RuleInfo{}
	for _, r := range ruleRegistry {
		if r.profile == profile {
			out = append(out, ruleInfoOf(r))
		}
	}
	return out
}

// ProfileScope returns the scope sentence of profile, or "" for an unknown
// profile.
func ProfileScope(profile string) string {
	return profileInfos[profile].scope
}

// ProfileStandard returns the display name of the standard profile is a subset
// of (e.g. "PDF/UA-1"), or of the pdfcpu validator or parser it runs for the
// pdfcpu and syntax profiles, or "" for an unknown profile.
func ProfileStandard(profile string) string {
	return profileInfos[profile].standard
}

// ruleInfoOf converts a registry rule to its RuleInfo with no outcome set.
func ruleInfoOf(r rule) RuleInfo {
	return RuleInfo{RuleID: r.id, SpecRef: r.specRef, Severity: r.severity, Checks: r.checks}
}

// Validate runs the bounded rule set for the selected profile against the
// document in tabID and returns the problem list, tally, disclaimer, scope
// sentence and the per-rule outcomes (Rules, registry order; a degraded rule
// has Evaluated false and Findings 0). An
// empty profile defaults to pdfa-1b; an unrecognized profile returns
// ErrUnknownProfile (the CLI maps it to the operational exit). When the
// profile has structure rules, the structure report is built once before
// doc.pdfMu is taken: a close during that walk returns an error satisfying
// errors.Is(err, context.Canceled), and any other walk failure leaves each
// structure rule not evaluated. The rules then run under doc.pdfMu; a rule
// that panics or errors degrades to one info-severity problem rather than
// failing the whole run. The pdfcpu and syntax profiles run validatePdfcpu
// and validateSyntax instead, without holding doc.pdfMu for the run.
func (ins *Inspector) Validate(tabID, profile string) (*ValidationResult, error) {
	return ins.validate(tabID, profile, newStructureWalker)
}

// validate is Validate with the structure walker factory as a parameter.
func (ins *Inspector) validate(tabID, profile string, newWalker func(*pdfcpu_model.Context) *structureWalker) (*ValidationResult, error) {
	if profile == "" {
		profile = ProfilePDFA1B
	}
	if !slices.Contains(ValidProfiles, profile) {
		return nil, fmt.Errorf("%w: %s", ErrUnknownProfile, profile)
	}

	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	switch profile {
	case ProfilePdfcpu:
		return validatePdfcpu(doc)
	case ProfileSyntax:
		return validateSyntax(doc)
	}
	// The walk takes pdfMu itself, so it runs before the run's hold.
	var rep *StructureReport
	var repErr error
	if profileReadsStructure(profile) {
		rep, repErr = buildValidateStructure(doc, func(ctx *pdfcpu_model.Context) *structureWalker {
			w := newWalker(ctx)
			if profile == ProfilePDFUA2Structural {
				w.ns = newNamespaceWalk()
			}
			return w
		})
		if errors.Is(repErr, context.Canceled) {
			return nil, repErr
		}
	}
	// Serialize pdfcpu access: every rule dereferences catalog/trailer/object
	// entries that touch pdfcpu's XRefTable.
	doc.pdfMu.Lock()
	defer doc.pdfMu.Unlock()

	res := newValidationResult(profile)
	for _, r := range ruleRegistry {
		if r.profile != profile {
			continue
		}
		// A rule that errors internally degrades to a single info problem,
		// never a whole-run failure. runRule catches ANY panic, including a
		// runtime.Error (nil deref, bad type assertion) that safeCall
		// deliberately re-panics -- a bug in one rule must not abort the
		// bounded run.
		hits, ruleErr := runRule(doc, r, rep, repErr)
		addRuleOutcome(res, r, hits, ruleErr)
	}
	res.Summary = summarize(res.Problems)
	return res, nil
}

// newValidationResult returns an empty result for profile with its disclaimer
// and scope set.
func newValidationResult(profile string) *ValidationResult {
	return &ValidationResult{
		Profile:    profile,
		Problems:   []Problem{},
		Disclaimer: DisclaimerText,
		Scope:      ProfileScope(profile),
		Rules:      []RuleInfo{},
	}
}

// addRuleOutcome appends rule r's RuleInfo and problems to res. A non-nil
// ruleErr marks the rule not evaluated with one info problem naming the error;
// otherwise each hit becomes a problem with the rule's registry severity.
func addRuleOutcome(res *ValidationResult, r rule, hits []ruleHit, ruleErr error) {
	info := ruleInfoOf(r)
	if ruleErr != nil {
		res.Rules = append(res.Rules, info)
		res.Problems = append(res.Problems, Problem{
			RuleID:   r.id,
			Profile:  r.profile,
			Severity: "info",
			Message:  fmt.Sprintf("rule %q could not be evaluated: %v", r.id, ruleErr),
			SpecRef:  r.specRef,
		})
		return
	}
	info.Evaluated = true
	info.Findings = len(hits)
	res.Rules = append(res.Rules, info)
	for _, h := range hits {
		res.Problems = append(res.Problems, Problem{
			RuleID:    r.id,
			Profile:   r.profile,
			Severity:  r.severity,
			Message:   h.message,
			ObjRef:    h.objRef,
			ObjNodeID: h.objNodeID,
			SpecRef:   r.specRef,
		})
	}
}

// summarize tallies problems by severity.
func summarize(problems []Problem) ValidationSummary {
	var s ValidationSummary
	for _, p := range problems {
		switch p.Severity {
		case "error":
			s.Errors++
		case "warning":
			s.Warnings++
		case "info":
			s.Info++
		}
	}
	return s
}

// runRule runs one rule's check and returns its hits, or the error the check
// returned when it could not read what it needs (no hits then). A structure
// rule reads the catalog first, so an unreadable catalog reads the same under
// every rule; then a failed structure walk (repErr) leaves it not evaluated;
// else its checkStructure reads rep. It also
// converts ANY panic (including a runtime.Error that safeCall re-panics) into
// an error so the caller can degrade the rule to an info problem rather than
// crashing the whole run. This is a deliberate exception to the project-wide
// "runtime.Error surfaces loudly" rule: a read-only inspector over arbitrary
// PDFs must keep evaluating the remaining rules when one rule trips on
// malformed input.
func runRule(doc *DocumentState, r rule, rep *StructureReport, repErr error) (hits []ruleHit, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			hits = nil
			err = fmt.Errorf("%v", rec)
		}
	}()
	if r.checkStructure != nil {
		if _, err := readCatalog(doc); err != nil {
			return nil, err
		}
		if repErr != nil {
			return nil, fmt.Errorf("structure walk failed: %w", repErr)
		}
		hits, err = r.checkStructure(doc, rep)
	} else {
		hits, err = r.check(doc)
	}
	if err != nil {
		return nil, err
	}
	return hits, nil
}

// EncryptedResult builds the pdfa-1b ValidationResult for a file the Inspector
// refused to open with ErrEncryptedPDF or ErrUnsupportedEncryption. The CLI calls it only under pdfa-1b,
// the one profile with a no-encryption rule, so the result always describes
// that profile. The single problem and the single Rules entry come from the
// pdfa-1b no-encryption registry rule, the one rule decided without opening the
// file, and Summary counts the problem by that rule's severity. Scope is the
// pdfa-1b scope followed by a clause saying the other rules did not run.
// Panics when the registry has no pdfa-1b no-encryption rule, which is a
// programming error in the static registry.
func EncryptedResult() *ValidationResult {
	var info RuleInfo
	for _, r := range ProfileRules(ProfilePDFA1B) {
		if r.RuleID == "no-encryption" {
			info = r
		}
	}
	if info.RuleID == "" {
		panic("rule registry has no pdfa-1b no-encryption rule")
	}
	p := Problem{
		RuleID:   info.RuleID,
		Profile:  ProfilePDFA1B,
		Severity: info.Severity,
		Message:  "document is encrypted (PDF/A forbids encryption)",
		SpecRef:  info.SpecRef,
	}
	info.Evaluated = true
	info.Findings = 1
	problems := []Problem{p}
	return &ValidationResult{
		Profile:    ProfilePDFA1B,
		Summary:    summarize(problems),
		Problems:   problems,
		Disclaimer: DisclaimerText,
		Scope:      ProfileScope(ProfilePDFA1B) + " The other rules did not run because the file could not be opened.",
		Rules:      []RuleInfo{info},
	}
}

// --- PDF/A-1b rule checks ----------------------------------------------------

// fontFileKeys are the FontDescriptor entries that carry an embedded font
// program (any one present means the font is embedded).
var fontFileKeys = []string{"FontFile", "FontFile2", "FontFile3"}

// checkFontEmbedding flags every /Type /Font whose font program is not embedded
// (PDF/A-1b 6.3.4 forbids non-embedded fonts). Type3 fonts define glyphs as
// content streams and carry no FontFile, so they are exempt. Type0 composite
// fonts are embedded via the descendant CIDFont's FontDescriptor. Only
// indirect objects are visited, so a font dict written inline in a /Resources
// /Font map is not read.
func checkFontEmbedding(doc *DocumentState) ([]ruleHit, error) {
	var hits []ruleHit
	forEachObject(doc, func(objNum, gen int, obj pdfcpu_types.Object) {
		d := asDict(obj)
		if d == nil || dictName(doc, d, "Type") != "Font" {
			return
		}
		subtype := dictName(doc, d, "Subtype")
		if subtype == "Type3" {
			return
		}
		// Descendant CIDFonts are /Type /Font too; they are evaluated via their
		// Type0 parent's DescendantFonts scan (fontIsEmbedded). Skip them here so
		// a non-embedded composite font is reported once (on the Type0), not
		// twice (Type0 + descendant).
		if subtype == "CIDFontType0" || subtype == "CIDFontType2" {
			return
		}
		if fontIsEmbedded(doc, d, subtype) {
			return
		}
		label := dictName(doc, d, "BaseFont")
		if label == "" {
			label = subtype
		}
		if label == "" {
			label = "(unnamed)"
		}
		hits = append(hits, ruleHit{
			message:   fmt.Sprintf("font /%s is not embedded", label),
			objRef:    fmt.Sprintf("%d %d R", objNum, gen),
			objNodeID: fmt.Sprintf("obj:%d:%d", gen, objNum),
		})
	})
	return hits, nil
}

// fontIsEmbedded reports whether the font dict carries an embedded font program.
// Composite (Type0) fonts embed via the descendant CIDFont's FontDescriptor.
func fontIsEmbedded(doc *DocumentState, d pdfcpu_types.Dict, subtype string) bool {
	if subtype == "Type0" {
		for _, desc := range dereferenceArray(doc, d["DescendantFonts"]) {
			dd := asDict(dereference(doc, desc))
			if dd == nil {
				continue
			}
			if fd := asDict(dereference(doc, dd["FontDescriptor"])); fd != nil && hasFontFile(fd) {
				return true
			}
		}
		return false
	}
	fd := asDict(dereference(doc, d["FontDescriptor"]))
	return fd != nil && hasFontFile(fd)
}

// hasFontFile reports whether a FontDescriptor dict declares an embedded font
// program via any FontFile* entry.
func hasFontFile(fd pdfcpu_types.Dict) bool {
	for _, k := range fontFileKeys {
		if _, ok := fd[k]; ok {
			return true
		}
	}
	return false
}

// checkNoEncryption flags a document that carries an /Encrypt trailer entry
// (PDF/A-1b 6.1.3 forbids encryption). This covers openable-but-encrypted files
// (empty user password); a fully-unopenable ErrEncryptedPDF or
// ErrUnsupportedEncryption is reconciled by the caller via EncryptedResult.
func checkNoEncryption(doc *DocumentState) ([]ruleHit, error) {
	xrt := doc.PDFContext.XRefTable
	if xrt == nil || xrt.Encrypt == nil {
		return nil, nil
	}
	ref := *xrt.Encrypt
	return []ruleHit{{
		message:   "document is encrypted (/Encrypt present; PDF/A forbids encryption)",
		objRef:    refString(ref),
		objNodeID: nodeIDFromRef(ref),
	}}, nil
}

// checkOutputIntent flags a document that uses device-dependent color but
// declares no /OutputIntents (PDF/A-1b 6.2.2). The rule is gated on actual
// device-color usage detected in page content streams so it does not fire on a
// document that never sets a device color (matching veraPDF, which does not
// require an OutputIntent when no device color space is used). An unreadable
// catalog, or a page or stream that could not be read when no device color was
// found elsewhere, leaves the rule not evaluated.
func checkOutputIntent(doc *DocumentState) ([]ruleHit, error) {
	cat, err := readCatalog(doc)
	if err != nil {
		return nil, err
	}
	if len(dereferenceArray(doc, cat["OutputIntents"])) > 0 {
		return nil, nil
	}
	used, err := documentUsesDeviceColor(doc)
	if err != nil {
		return nil, err
	}
	if !used {
		return nil, nil
	}
	return []ruleHit{{
		message: "document uses device color but declares no /OutputIntent (device-independent color / OutputIntent required)",
	}}, nil
}

// deviceColorOps is the set of content-stream operators that set a
// device-dependent color (used by the OutputIntent device-color gate).
var deviceColorOps = map[string]bool{"rg": true, "RG": true, "k": true, "K": true, "g": true, "G": true}

// actionKind classifies a dict as a forbidden action, or "" if it is not one.
// An action is /S /JavaScript or /S /Launch; a dict carrying a /JS entry
// (JavaScript payload) is treated as JavaScript even when /S is absent.
func actionKind(doc *DocumentState, d pdfcpu_types.Dict) string {
	switch dictName(doc, d, "S") {
	case "JavaScript":
		return "JavaScript"
	case "Launch":
		return "Launch"
	}
	if _, ok := d["JS"]; ok {
		return "JavaScript"
	}
	return ""
}

// checkNoJSLaunch flags JavaScript actions and Launch actions in the object
// graph (PDF/A-1b 6.6.1 forbids both). An action dict is identified by
// /S /JavaScript, /S /Launch, or a /JS payload entry. Coverage is bounded to
// action dicts stored as indirect objects plus the catalog's direct
// /OpenAction; an action written inline in another dict (an annotation /A, an
// /AA entry) and the /Names /JavaScript name tree are not walked (structural
// firewall - a missed action under-reports, never falsely flags). An unreadable
// catalog leaves the rule not evaluated.
func checkNoJSLaunch(doc *DocumentState) ([]ruleHit, error) {
	var hits []ruleHit
	forEachObject(doc, func(objNum, gen int, obj pdfcpu_types.Object) {
		d := asDict(obj)
		if d == nil {
			return
		}
		if kind := actionKind(doc, d); kind != "" {
			hits = append(hits, ruleHit{
				message:   fmt.Sprintf("%s action present (forbidden in PDF/A)", kind),
				objRef:    fmt.Sprintf("%d %d R", objNum, gen),
				objNodeID: fmt.Sprintf("obj:%d:%d", gen, objNum),
			})
		}
	})
	// Catalog /OpenAction is frequently written as a direct (inline) action dict
	// that forEachObject (indirect objects only) never visits. Only handle the
	// DIRECT form here: an indirect /OpenAction points at an object forEachObject
	// already reported, so following it would double-count the same action.
	cat, err := readCatalog(doc)
	if err != nil {
		return nil, err
	}
	if oaRaw := cat["OpenAction"]; oaRaw != nil {
		if _, isRef := oaRaw.(pdfcpu_types.IndirectRef); !isRef {
			if oa := asDict(oaRaw); oa != nil {
				if kind := actionKind(doc, oa); kind != "" {
					hits = append(hits, ruleHit{
						message: fmt.Sprintf("%s action present in catalog /OpenAction (forbidden in PDF/A)", kind),
					})
				}
			}
		}
	}
	return hits, nil
}

// infoXMPMap pairs each /Info key with the XMP property whose value must match
// it when both are present (PDF/A-1 6.7.3). Date fields (CreationDate/ModDate)
// are deliberately EXCLUDED: /Info stores PDF date syntax ("D:20240101120000Z")
// while XMP stores ISO-8601 ("2024-01-01T12:00:00Z"), so a byte comparison is a
// guaranteed false mismatch. Authoritative date-consistency is veraPDF's job
// (structural firewall); we compare only free-text fields.
var infoXMPMap = []struct {
	infoKey  string
	xmpProps []string
}{
	{"Title", []string{"dc:title"}},
	{"Author", []string{"dc:creator"}},
	{"Subject", []string{"dc:description"}},
	{"Keywords", []string{"pdf:Keywords"}},
	{"Creator", []string{"xmp:CreatorTool"}},
	{"Producer", []string{"pdf:Producer"}},
}

// wsRun matches a run of whitespace, collapsed to a single space before an
// /Info<->XMP comparison so a pretty-printed multi-line XMP value is not a false
// mismatch against the single-line /Info value.
var wsRun = regexp.MustCompile(`\s+`)

// normalizeXMPText collapses internal whitespace runs and trims, so semantically
// equal values that differ only in XML pretty-print whitespace compare equal.
func normalizeXMPText(s string) string {
	return strings.TrimSpace(wsRun.ReplaceAllString(s, " "))
}

// checkXMPMetadata flags a missing XMP metadata packet and any /Info<->XMP
// value inconsistency (PDF/A-1 6.7.2 presence, 6.7.3 consistency). The
// consistency check compares only keys present in BOTH /Info and the XMP
// packet; when a value cannot be extracted from the XMP it is skipped (never a
// false mismatch). An unreadable catalog leaves the rule not evaluated.
func checkXMPMetadata(doc *DocumentState) ([]ruleHit, error) {
	cat, err := readCatalog(doc)
	if err != nil {
		return nil, err
	}
	xmp := catalogXMP(doc, cat)
	if strings.TrimSpace(xmp) == "" {
		return []ruleHit{{message: "XMP metadata packet is missing (/Metadata)"}}, nil
	}
	info := infoDict(doc)
	if info == nil {
		return nil, nil
	}
	var hits []ruleHit
	for _, m := range infoXMPMap {
		// Decode the /Info value as a PDF text string (UTF-16BE with BOM, UTF-8,
		// or pdfcpu's Latin-1 byte fallback -- see decodeTextString) so a
		// non-ASCII value is compared as text, not as raw bytes; otherwise every
		// UTF-16 /Info entry would be a false mismatch against the UTF-8 XMP
		// value. "" correctly means "skip" here, so the bare decoder is right at
		// this site and textStringOrRaw is not.
		infoVal := normalizeXMPText(decodeTextString(dereference(doc, info[m.infoKey])))
		if infoVal == "" {
			continue
		}
		xmpVal := ""
		for _, prop := range m.xmpProps {
			if v := extractXMPValue(xmp, prop); v != "" {
				xmpVal = normalizeXMPText(v)
				break
			}
		}
		if xmpVal == "" {
			continue // XMP counterpart absent/unextractable/ambiguous: not a mismatch
		}
		if infoVal != xmpVal {
			// QuoteToASCII keeps the message ASCII-only (plain-text
			// contract) even when the decoded values carry non-ASCII text.
			hits = append(hits, ruleHit{
				message: fmt.Sprintf("/Info /%s (%s) differs from XMP %s (%s)",
					m.infoKey, strconv.QuoteToASCII(infoVal), m.xmpProps[0], strconv.QuoteToASCII(xmpVal)),
			})
		}
	}
	return hits, nil
}

// checkDocumentID flags a trailer with no /ID file identifier (PDF/A-1b
// requires a file identifier). Document-level (no object ref).
func checkDocumentID(doc *DocumentState) ([]ruleHit, error) {
	xrt := doc.PDFContext.XRefTable
	if xrt != nil && len(xrt.ID) > 0 {
		return nil, nil
	}
	return []ruleHit{{message: "document /ID is missing from the trailer"}}, nil
}

// --- PDF/UA structural rule checks -------------------------------------------

// checkMarked flags a document whose catalog lacks /MarkInfo << /Marked true >>
// (ISO 14289-1 7.1; ISO 32000-2 14.8.1). Document-level. An unreadable catalog
// leaves the rule not evaluated.
func checkMarked(doc *DocumentState) ([]ruleHit, error) {
	cat, err := readCatalog(doc)
	if err != nil {
		return nil, err
	}
	mi := asDict(dereference(doc, cat["MarkInfo"]))
	if mi != nil {
		if b, ok := dereference(doc, mi["Marked"]).(pdfcpu_types.Boolean); ok && b.Value() {
			return nil, nil
		}
	}
	return []ruleHit{{message: "document is not marked as tagged (/MarkInfo /Marked true absent)"}}, nil
}

// checkStructTreeRoot flags a document whose catalog lacks a /StructTreeRoot
// (ISO 14289-1 7.1; ISO 14289-2 8.2.1). A /StructTreeRoot that is null or a
// reference to a missing object is absent (ISO 32000-1 7.3.10).
// Document-level. An unreadable catalog leaves the rule not evaluated.
func checkStructTreeRoot(doc *DocumentState) ([]ruleHit, error) {
	cat, err := readCatalog(doc)
	if err != nil {
		return nil, err
	}
	if dereference(doc, cat["StructTreeRoot"]) != nil {
		return nil, nil
	}
	return []ruleHit{{message: "document has no structure tree root (/StructTreeRoot absent, null or a reference to a missing object)"}}, nil
}

// checkLang flags a document whose catalog lacks a natural-language /Lang entry
// (ISO 14289-1 7.2; ISO 14289-2 8.4.4). Document-level - the canonical
// "Document" group member. An unreadable catalog leaves the rule not evaluated.
func checkLang(doc *DocumentState) ([]ruleHit, error) {
	cat, err := readCatalog(doc)
	if err != nil {
		return nil, err
	}
	if v := stringValue(dereference(doc, cat["Lang"])); v != "" {
		return nil, nil
	}
	return []ruleHit{{message: "document /Lang is missing (no default natural language)"}}, nil
}

// whenReadable returns check, preceded by a read of the catalog entry at path:
// an entry that cannot be read leaves the rule not evaluated instead of being
// taken for an absent one.
func whenReadable(check func(*DocumentState) ([]ruleHit, error), path ...string) func(*DocumentState) ([]ruleHit, error) {
	return func(doc *DocumentState) ([]ruleHit, error) {
		d, err := readCatalog(doc)
		if err != nil {
			return nil, err
		}
		for i, key := range path {
			v, err := doc.resolve(d[key])
			if err != nil {
				return nil, fmt.Errorf("catalog /%s could not be read: %s", strings.Join(path[:i+1], " /"), asciiText(err.Error()))
			}
			d = asDict(v)
		}
		return check(doc)
	}
}

// --- shared helpers ----------------------------------------------------------

// forEachObject visits every non-free, non-head xref slot with its object
// number, generation, and resolved object. entry.Object is used when populated;
// otherwise the object is dereferenced.
func forEachObject(doc *DocumentState, fn func(objNum, gen int, obj pdfcpu_types.Object)) {
	xrt := doc.PDFContext.XRefTable
	if xrt == nil {
		return
	}
	nums := make([]int, 0, len(xrt.Table))
	for objNum := range xrt.Table {
		nums = append(nums, objNum)
	}
	slices.Sort(nums) // deterministic problem order
	for _, objNum := range nums {
		entry := xrt.Table[objNum]
		if entry == nil || entry.Free || objNum == 0 {
			continue
		}
		gen := 0
		if entry.Generation != nil {
			gen = *entry.Generation
		}
		obj := entry.Object
		if obj == nil {
			resolved, err := doc.PDFContext.Dereference(*pdfcpu_types.NewIndirectRef(objNum, gen))
			if err != nil {
				continue
			}
			obj = resolved
		}
		fn(objNum, gen, obj)
	}
}

// readCatalog returns the document catalog dict, or an error when it cannot be
// read. A rule returns that error, so a rule that reads the catalog is reported
// as not evaluated instead of treating a missing catalog as an empty one.
func readCatalog(doc *DocumentState) (pdfcpu_types.Dict, error) {
	cat, err := doc.PDFContext.Catalog()
	if err != nil {
		return nil, fmt.Errorf("catalog could not be read: %w", err)
	}
	if cat == nil {
		return nil, errors.New("catalog could not be read")
	}
	return cat, nil
}

// dictName returns the name value of d[key] (dereferenced), printed through
// nameText, or "".
func dictName(doc *DocumentState, d pdfcpu_types.Dict, key string) string {
	if n, ok := dereference(doc, d[key]).(pdfcpu_types.Name); ok {
		return nameText(n.Value())
	}
	return ""
}

// infoDict returns the trailer /Info dict, or nil.
func infoDict(doc *DocumentState) pdfcpu_types.Dict {
	xrt := doc.PDFContext.XRefTable
	if xrt == nil || xrt.Info == nil {
		return nil
	}
	return asDict(dereference(doc, *xrt.Info))
}

// catalogXMP returns the decoded /Metadata XMP packet of cat, or "".
func catalogXMP(doc *DocumentState, cat pdfcpu_types.Dict) string {
	sd, ok := dereference(doc, cat["Metadata"]).(pdfcpu_types.StreamDict)
	if !ok {
		return ""
	}
	xmp, _ := decodeXMPStream(sd)
	return xmp
}

// maxDeviceColorFormDepth caps the recursion into nested form XObjects while
// scanning for device color, so a self-referential /Resources chain cannot loop.
const maxDeviceColorFormDepth = 8

// documentUsesDeviceColor reports whether the document sets a device color
// (rg/RG/k/K/g/G operators or an explicit /DeviceRGB / /DeviceCMYK /
// /DeviceGray colorspace name) in any page content stream OR in any form
// XObject listed in a page's /Resources /XObject map, whether or not the page
// draws it (nested form resources recursed, depth-capped). Bounded scan:
// device color used only inside image-XObject colorspaces, annotation
// appearance streams, patterns, shadings, Type3 glyph procs, or a
// /Resources /ColorSpace entry selected by name is NOT detected - that
// under-reports, consistent with the structural firewall; veraPDF is the
// authoritative oracle. Device color found anywhere returns true. Otherwise,
// when the page tree, a page, or a content or form stream could not be read,
// it returns an error naming what could not be read, since the unread part
// may hold device color.
func documentUsesDeviceColor(doc *DocumentState) (bool, error) {
	var unread []string
	// Pages come from the page-index walk, so a /Type /Page carrying /Kids is
	// scanned as the page it is, with its inherited /Resources.
	// A walk that failed part way still lists the pages it reached.
	t, err := doc.pageTree()
	if err != nil {
		unread = append(unread, fmt.Sprintf("the page tree (%v)", err))
	}
	for i, page := range t.leaves {
		pageNum := i + 1
		if page.err != nil {
			unread = append(unread, fmt.Sprintf("page %d (%v)", pageNum, page.err))
			continue
		}
		for _, sd := range pageContentStreams(doc, page.dict) {
			used, err := streamUsesDeviceColor(sd)
			if used {
				return true, nil
			}
			if err != nil {
				unread = append(unread, fmt.Sprintf("a content stream of page %d", pageNum))
			}
		}
		if formsUseDeviceColor(doc, asDict(dereference(doc, page.attrs.resources)), 0, pageNum, &unread) {
			return true, nil
		}
	}
	if len(unread) == 0 {
		return false, nil
	}
	// Name the first few unread parts; a damaged file can have one per page.
	const maxNamed = 3
	named := strings.Join(unread[:min(len(unread), maxNamed)], ", ")
	if len(unread) > maxNamed {
		named += fmt.Sprintf(" and %d more", len(unread)-maxNamed)
	}
	return false, fmt.Errorf("no device colour found in what was read, but could not read %s", named)
}

// formsUseDeviceColor reports whether any form XObject in a /Resources /XObject
// map (recursed into nested form resources, depth-capped) sets a device color.
// A form stream that fails to decode is appended to unread, labelled with
// pageNum.
func formsUseDeviceColor(doc *DocumentState, resources pdfcpu_types.Dict, depth, pageNum int, unread *[]string) bool {
	if resources == nil || depth > maxDeviceColorFormDepth {
		return false
	}
	xobjs := asDict(dereference(doc, resources["XObject"]))
	if xobjs == nil {
		return false
	}
	for _, name := range slices.Sorted(maps.Keys(xobjs)) {
		sd, ok := dereference(doc, xobjs[name]).(pdfcpu_types.StreamDict)
		if !ok || dictName(doc, sd.Dict, "Subtype") != "Form" {
			continue
		}
		used, err := streamUsesDeviceColor(sd)
		if used {
			return true
		}
		if err != nil {
			*unread = append(*unread, fmt.Sprintf("form XObject /%s on page %d", nameText(name), pageNum))
		}
		if formsUseDeviceColor(doc, asDict(dereference(doc, sd.Dict["Resources"])), depth+1, pageNum, unread) {
			return true
		}
	}
	return false
}

// pageContentStreams resolves a page's /Contents (single ref or array of refs)
// to its StreamDicts.
func pageContentStreams(doc *DocumentState, page pdfcpu_types.Dict) []pdfcpu_types.StreamDict {
	var out []pdfcpu_types.StreamDict
	c := page["Contents"]
	if c == nil {
		return out
	}
	add := func(o pdfcpu_types.Object) {
		if sd, ok := dereference(doc, o).(pdfcpu_types.StreamDict); ok {
			out = append(out, sd)
		}
	}
	if arr := dereferenceArray(doc, c); arr != nil {
		for _, e := range arr {
			add(e)
		}
		return out
	}
	add(c)
	return out
}

// streamUsesDeviceColor tokenizes a decoded content stream and reports whether
// it sets a device color, or the decode error when the stream cannot be
// decoded.
func streamUsesDeviceColor(sd pdfcpu_types.StreamDict) (bool, error) {
	if e := safeCall(func() error { return decodeStream(&sd) }); e != nil {
		return false, e
	}
	for _, t := range tokenizeContentStream(string(sd.Content)) {
		switch t.Type {
		case "operator":
			if deviceColorOps[t.Value] {
				return true, nil
			}
		case "name":
			switch t.Value {
			case "/DeviceRGB", "/DeviceCMYK", "/DeviceGray":
				return true, nil
			}
		}
	}
	return false, nil
}

// xmpEntityReplacer unescapes the five predefined XML entities so an XMP value
// compares equal to the raw /Info bytes (e.g. XMP "AT&amp;T" -> "AT&T").
var xmpEntityReplacer = strings.NewReplacer(
	"&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&apos;", "'",
)

// numericEntityRE matches XML numeric character references (decimal &#233; or
// hex &#xE9;), which XML serializers routinely use for non-ASCII text.
var numericEntityRE = regexp.MustCompile(`&#(x[0-9A-Fa-f]+|[0-9]+);`)

// unescapeXMLEntities decodes numeric character references AND the five
// predefined XML entities so an XMP value compares equal to the decoded /Info
// text regardless of how the serializer escaped it (e.g. "Caf&#233;" -> "Café").
// Numeric refs are decoded first so a literal "&amp;#233;" is not mis-decoded.
func unescapeXMLEntities(s string) string {
	s = numericEntityRE.ReplaceAllStringFunc(s, func(m string) string {
		body := m[2 : len(m)-1] // strip leading "&#" and trailing ";"
		base, digits := 10, body
		if body[0] == 'x' || body[0] == 'X' {
			base, digits = 16, body[1:]
		}
		n, err := strconv.ParseInt(digits, base, 32)
		if err != nil || n < 0 || n > 0x10FFFF {
			return m // leave malformed/out-of-range refs untouched
		}
		return string(rune(n))
	})
	return xmpEntityReplacer.Replace(s)
}

// rdfLiRE matches an <rdf:li ...>value</rdf:li> element inside an XMP container.
var rdfLiRE = regexp.MustCompile(`<rdf:li[^>]*>([^<]*)</rdf:li>`)

// extractXMPValue pulls the single text value for an XMP property from a packet
// and unescapes XML entities. Handles the simple element form
// (<pdf:Producer>V</pdf:Producer>) and the rdf:Alt/rdf:Seq container form used
// by dc: properties. A container with MORE THAN ONE rdf:li (e.g. a multi-author
// dc:creator Seq) is ambiguous against a single /Info string, so it returns ""
// (skip) rather than risk a false mismatch. Best-effort: returns "" when the
// property is absent or its value cannot be unambiguously extracted.
func extractXMPValue(xmp, prop string) string {
	// Simple element form.
	if m := regexp.MustCompile(`<` + regexp.QuoteMeta(prop) + `[^>]*>([^<]*)</` + regexp.QuoteMeta(prop) + `>`).FindStringSubmatch(xmp); m != nil {
		if v := strings.TrimSpace(m[1]); v != "" {
			return unescapeXMLEntities(v)
		}
	}
	// Container form: <prop> ... <rdf:li ...>V</rdf:li> ... </prop>.
	block := regexp.MustCompile(`(?s)<` + regexp.QuoteMeta(prop) + `[^>]*>(.*?)</` + regexp.QuoteMeta(prop) + `>`).FindStringSubmatch(xmp)
	if block == nil {
		return ""
	}
	lis := rdfLiRE.FindAllStringSubmatch(block[1], -1)
	if len(lis) != 1 {
		// Zero (nothing extractable) or multiple (ambiguous multi-value): skip.
		return ""
	}
	return unescapeXMLEntities(strings.TrimSpace(lis[0][1]))
}
