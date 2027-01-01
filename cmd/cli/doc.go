// Package main provides the pdfdebug CLI binary for PDF inspection.
//
// The CLI consumes internal/pdfcore directly (zero Wails dependency) and
// exposes these dump subcommands: tree, object, stream, page, font, image,
// source, reverserefs, xref, objects, pages, structure, images, bytes, embedded,
// metadata, encryption (dump encryption: the /Encrypt dictionary, the decoded
// permissions and which password opened the file), and signatures, plus the top-level `validate` command (per profile,
// a named subset of structural PDF/A-1b, PDF/UA-1 or PDF/UA-2 checks, pdfcpu's own
// validator run on a separate parse of the file, or every object re-read with
// pdfcpu's strict parser on a separate parse).
//
// Output is human-readable PLAIN TEXT on stdout by default; pass --json to emit
// structured JSON instead. The plain-text form is for reading and is NOT a
// stable contract (it may change between releases) - parse the --json form.
// Two payload selectors stand outside the format rule: `dump stream --raw` /
// `--ops` and the raw `dump bytes` output are deliberate machine formats.
// `dump page --info --json` is EXPERIMENTAL and carries an in-band
// "_stability":"experimental" marker.
//
// Stderr, per exit path (dump subcommands):
//
//	0 - usually empty. A structurally damaged but parseable file draws a JSON
//	    warning object, and so does `dump pages` when the page tree's leaf
//	    count disagrees with the root /Count; a non-fatal degradation draws a plain-text line - a
//	    `warning:` for a failed --resolve in `dump tree` / `dump object` and
//	    for an unavailable Do classification in `dump stream --ops`, a bare
//	    "page has no content stream" note from `dump stream --ops`, and a JSON
//	    warning from `dump signatures --export-cms` when no complete CMS
//	    element could be read from /Contents and every decoded byte was written
//	1 - plain text when the argument SHAPE is wrong (unparseable flags, a
//	    missing --ref or <file>, an extra positional): the usage line, with the
//	    flag list below it in `dump font`. A rejected flag VALUE is JSON
//	    instead - a malformed --ref (object, font, image, source, reverserefs),
//	    an out-of-range --depth / --resolve-depth / --page / --info /
//	    --forms-depth or an unknown --section (tree, object, stream, page), and
//	    a mutually exclusive flag pair in `dump stream` and `dump source`. Two
//	    kinds of case cross that line. The --ref/--name pair of `dump embedded`
//	    is a rejected combination reported as plain text, an `error:` line
//	    above the usage line. An absent mode selector is a missing flag
//	    reported as JSON: no --info on `dump page`, no --page / --ref /
//	    --xobject on `dump stream`, no --page or --ref to own a
//	    `dump stream --xobject`, and no --export-cms or --export-certs for
//	    `dump signatures --field` to select for. An empty --export-cms or
//	    --export-certs path or --field name is a rejected value, also JSON.
//	    On every command the shape check runs ahead of every flag-value
//	    check, so an invocation wrong in both ways draws
//	    the usage line: `dump page file.pdf --info 1` leaves the selector
//	    behind the file, where the parser never sees it, and is reported as
//	    the shape error it is rather than as an absent --info, and
//	    `dump tree --page 0 file.pdf --json` draws the usage line rather than
//	    the out-of-range --page
//	2 - a single JSON object carrying an `error` key, except where a payload
//	    path reports its own failure as plain text: the write failures of the
//	    raw `dump bytes`, of `dump source` on both --raw and the plain-text
//	    default, and of `dump stream` on --raw and the no-content-stream note;
//	    `dump embedded --name` when the name matches no attachment, matches
//	    several, or matches one carrying no /EmbeddedFile stream; and the
//	    `dump signatures` export selection errors (no CMS signature, several
//	    without --field, an unknown, shared or unsigned --field, a non-CMS
//	    SubFilter, an unreadable /Contents, no certificates to export, an
//	    export path that is the input PDF, a CMS file that is also one of the
//	    certificate files), each an `error:` line. A failed export file
//	    write is a JSON error object
//
// A file that cannot be parsed, on any command, draws exit 2 and
// {"error":"malformed PDF: file is corrupt or invalid","detail":"<reason>"},
// where "detail" is the parser's reason. `diff` also adds "file", the path of
// the side that failed, as given. A missing file carries only "error".
//
// Every command takes --password for an encrypted file. --password=VALUE
// passes the password and --password= the empty one; both write one stderr
// warning before the open:
// {"warning":"a password on the command line can be seen by other users; use --password with no value to be prompted"}.
// A bare --password writes "Enter PDF password: " to the terminal (/dev/tty, or
// CONOUT$ on Windows) and reads the password from it (/dev/tty, or CONIN$)
// with echo off, never from stdin, so stderr carries only JSON lines; an
// empty line is the empty password. With no terminal, or when the prompt
// cannot be written, the bare form is a usage error, the command's usage exit
// code, naming the inline form: "--password needs a terminal to prompt; pass the password as
// --password=VALUE" above the usage line. EOF at the prompt exits 2 with
// {"error":"password prompt: no password read"} and an interrupt or SIGTERM with
// {"error":"password prompt: interrupted"}, after the terminal is restored.
// The password is never written to stdout or stderr. `diff` takes one
// password for both files and prompts once; a file it does not open is tried
// with the empty password before the wrong-password error. The encryption errors, exit 2 on
// every command:
//
//	{"error":"encrypted PDF: password required"} - no --password, and the
//	    empty password does not open the file; never carries "file"
//	{"error":"encrypted PDF: wrong password"} - the password given opens
//	    neither as owner nor as user; `diff` adds "file"
//	{"error":"encrypted PDF: unsupported security handler","detail":"<reason>"}
//	    - a security handler or method pdfcpu does not support, such as the
//	    public-key handler; `diff` adds "file"
//
// `validate --profile pdfa-1b` reports password required and an unsupported
// handler as the encryption verdict (exit 1); a wrong password exits 2.
//
// On any exit path, of any command, an interactive session may also end stderr
// with the update notice: a framed "Update available" box, or the same two
// lines unframed on a narrow terminal. It is never written under --json,
// --ops or --raw, a raw `dump bytes` or `dump embedded` extraction, when CI,
// PDFDEBUG_NO_UPDATE_CHECK or NO_UPDATE_NOTIFIER is set, or when stdout or
// stderr is not a terminal, and it never changes the exit code. `--version` /
// `-v` keeps stdout to the version line; in a terminal it also states the
// update-check outcome on stderr, and outside one (a pipe, a redirect or CI)
// it writes nothing else.
//
// Exit codes (dump subcommands):
//
//	0 - success
//	1 - usage error (bad flags, or a <file> operand that is not exactly the one
//	    non-empty path every dump subcommand takes - a missing file, an empty
//	    path such as `dump tree ""`, a second file, or a flag written after the
//	    file, which Go's flag package delivers as a positional rather than
//	    parsing it)
//	2 - runtime error (file not found, malformed PDF, decode failure, internal panic)
//
// The `validate` command uses a DIFFERENT three-way exit contract so CI can
// distinguish a non-compliant file from a broken tool (it must not overload the
// dump exit 2):
//
//	0 - ran successfully, no structural errors found (NOT a compliance/valid verdict)
//	1 - ran successfully AND found >=1 structural error, or a gating rule could
//	    not be evaluated (the compliance-gate signal)
//	2 - operational error (missing/unreadable file, a <file> operand other than
//	    one non-empty path, unknown profile, view failure). The shape check
//	    runs ahead of the profile check, as it does across the dump
//	    subcommands
package main
