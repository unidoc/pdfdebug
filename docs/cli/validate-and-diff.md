# Validate and diff

The two top-level commands besides `dump`: bounded structural checks against a
profile, and a structural diff of two PDFs.

Back to the [CLI usage guide](../cli-usage.md).

### `validate`

`pdfdebug validate [--profile pdfa-1b|pdfua-1-structural|pdfcpu|syntax] [--json] [--pretty] [--password[=VALUE]] <file>`

`validate` runs structural checks only, not full conformance; for an
authoritative verdict use veraPDF. Its structural profiles are `pdfa-1b`
(default) and `pdfua-1-structural`, and each is a named subset of its standard;
`pdfcpu` and `syntax`, described below, run pdfcpu's validator and pdfcpu's
strict object parser instead. Every run
prints the profile's scope sentence and a `Rules checked (N)` block listing
each rule's id, spec clause, outcome (`0 found`, `N found` or `not evaluated`)
and what it checks; `--json` carries the same as `scope` and `rules`. A clean
run says "none of the N rules checked found a problem". `pdfua-1-structural`
checks catalog entries, the `/S` of each structure element and its role
mapping to a standard structure type, the `/StructParent` link of each object
an OBJR names, and the marked content of each page's `/Contents`: BMC/BDC and
EMC balance, MCID uniqueness, MCID nesting and whether each MCID reaches a
structure element through the ParentTree. An MCID that does not reach the
ParentTree, a structure element without a usable `/S`, an `/S` that `/RoleMap`
does not take to a standard type (or a `/RoleMap` cycle, or a standard type
`/RoleMap` maps further), and an OBJR whose object does not point back to its
element through `/StructParent` and the ParentTree are errors and exit 1; the
other marked-content rules and the catalog rules are warnings. It does not
check that all real content is tagged or marked as an artifact, and it does
not read form XObject or annotation content, annotations no OBJR names,
alternate text, fonts or the rest of the structure tree, so it is not a
PDF/UA-1 conformance check. The rule list changes as rules are added;
`pdfdebug --help` lists the current rules of each profile, and the `rules`
array of `validate --json` names the rules a run checked. Exit codes are under
[Exit codes](scripting.md#exit-codes).

An encrypted file opens with the empty password when that works, or with
`--password` (see [Passwords](scripting.md#passwords)). Under `pdfa-1b` a file
that needs a password and gets none, or that uses an unsupported security
handler, is reported as the one `no-encryption` error and exits 1; an
unsupported security handler used to exit 2 as a malformed PDF. A file opened
with `--password` runs every `pdfa-1b` rule and fails `no-encryption` as well.
A wrong password exits 2 under every profile with
`{"error":"encrypted PDF: wrong password"}`, since the run did not happen.
Under `pdfua-1-structural`, `pdfcpu` and `syntax`, password required and
unsupported security handler exit 2 with their error objects.

`--profile pdfcpu` runs pdfcpu's own validator, in relaxed mode, on a
separate parse of the file: the same parse code the open uses, into its own
copy, so the displayed document is not changed by it. It has two rules. `pdfcpu-validator` is an
error: pdfcpu stops at the first problem that makes it reject the file, and
that problem is the one finding, with the object pdfcpu names (for example
`12 0 R` for a circular structure tree). `pdfcpu-notices` is a warning: each
repair, digested violation or skipped object pdfcpu records in its validation
report is one finding, written as `<disposition> during <phase>: <message>`
with ` (page N)` and ` (path P)` added when pdfcpu names them, for example `digested during validate: Type1 font CustomFont: missing required
entries Widths`. When pdfcpu can only read the file after pdfdebug corrects
broken Adler-32 checksums of object or cross-reference streams, as `Open`
does, that correction comes first as a `repaired during parse:` notice, naming
the object stream when there is one. The notice list is partial. pdfcpu records only some of its
repairs in that report and writes the rest to its log, which pdfdebug does not
read; one repair it does not report is the `/Subtype /Form` it infers for an
XObject that has a `/BBox` and no `/Subtype`. The profile exits 1 when pdfcpu
rejects the file, and also when pdfcpu panicked or its separate parse failed
after the open succeeded, which leaves both rules not evaluated with one info
problem each; it exits 0 with notices only. A file that does not open
(encrypted without the right `--password`, or unparseable) exits 2, as under
`pdfua-1-structural`, and so
does a file that changed on disk or was locked by another app between the
open and the check. The desktop app runs the same check in
the background after a file opens and shows a banner when pdfcpu rejected the
file or recorded notices; its Details button opens the Validate tab on this
profile.

`--profile syntax` lists the objects pdfcpu cannot read as written. Like
`pdfcpu`, it parses the file again into its own copy, then reads every in-use
object of that copy again with pdfcpu's strict parser, objects inside object
streams included, and compares the object header at each entry's offset with
the entry. It has five rules. `object-unreadable` (error) is an object pdfcpu
cannot parse at all, so pdfdebug shows it as null; a body holding only a
comment is one. `object-syntax` (error) is an object pdfcpu reads only by
skipping or replacing part of it, such as a key that is not a name (a missing
value, so the next `[` lands where a key should be) or a duplicate key; what
pdfdebug shows for it differs from what the file says. pdfcpu repairs some
faults without an error even in strict mode, and those are not reported: a key
followed by a line break and no value, a last key with no value, and unknown
tokens such as `foo` or `<zz>`. `qpdf --check` reports them. `object-header`
(error) is an entry whose offset points at another object's header. `object-null` (warning) is an object that
reads as null with no parse error: an empty body, `null`, or tokens pdfcpu
reads as null. `xref-entry` (warning) is cross-reference data pdfcpu reads
around: an in-use entry with offset 0, which it skips or reads as null, and a
`startxref` that lands before the `xref` keyword, after which pdfcpu reads
objects a fixed number of bytes past their table offsets. For example:

```
[object-syntax] object 5 0 at offset 296: pdfcpu's strict parser rejects it (parse: corrupt dictionary key: parse: corrupt name object); the relaxed reading pdfdebug shows skips or replaces part of it
```

The offset is where the object (`5 0 obj`) starts, as the cross-reference
table gives it; an object in an object stream is named by stream and index
instead (`object 6 0 in object stream 4 at index 1`). pdfcpu does not say
where inside the object the bad token is, so `qpdf --check`, which prints the
token's offset, gives a larger number for the same object. To get offsets as
numbers, join the findings' `objRef` with the `offset` of each entry in
`dump xref --json`. When the `xref-entry` finding says pdfcpu read objects
some bytes past their table offsets, a finding on such an object prints the
offset pdfcpu read it at, which is that many bytes past the one
`dump xref` shows. A cross-reference table pdfcpu rebuilt by scanning the file
(every offset wrong while `startxref` is right) is not reported, because
pdfcpu records nothing about it; the objects are then checked at the offsets
pdfcpu found. Stream data and `/Length`, content streams and what objects mean
are not checked. The profile exits 1 on an `object-unreadable`,
`object-syntax` or `object-header` finding, and when the check could not run
after the open (all five rules not evaluated); it exits 0 with warnings only.
A file that does not open, a file that changed on disk and a file locked by
another app exit 2, as under `pdfcpu`. In the app it is the Validate tab's
"Object syntax (pdfcpu parser)" profile, and runs only when you press Run
checks.

### `diff`

`pdfdebug diff [--json] [--pretty] [--full] [--password[=VALUE]] <left.pdf> <right.pdf>`

Compares the object models of two PDFs, not their bytes or pixels, aligned by
structural path rather than object number. One `--password` is tried on both
files, and a bare `--password` prompts once; a file that is not encrypted
ignores it, and a file the password does not open is tried with the empty
password. A side that neither opens is named in the error's
`"file"` for a wrong password or an unsupported security handler. Plain output opens with a summary
line and lists changed nodes; `--full` adds the unchanged ones. `--json` gives
the tree of nodes and the summary. It exits 1 when the files differ; see
[Exit codes](scripting.md#exit-codes).
