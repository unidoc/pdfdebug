# Scripting pdfdebug

What a script or CI job needs: exit codes, a CI example, which output is a
stable machine format, passwords for encrypted files, and the update notice
with its opt-outs.

Back to the [CLI usage guide](../cli-usage.md).

## Exit codes

The three command families use different contracts.

`dump` commands:

- 0 - the command ran.
- 1 - usage error: wrong number of files, an unknown flag, a flag after the
  file, an unknown resource, `--help`, a flag value it rejects such as
  `--page 0`, `--depth x` or a malformed `--ref`, or flags that exclude each
  other such as `--raw --json` or `dump embedded --ref` with `--name`,
  `dump signatures --field` without `--export-cms` or `--export-certs`, or an
  empty `--export-cms` / `--export-certs` path or `--field` name.
- 2 - operational error: the file is missing or unreadable, the page or object
  asked for is not in it, `dump embedded --name` matches no attachment, more
  than one, or one with no `/EmbeddedFile` stream, or a `dump signatures`
  export has no signature to pick, more than one, a `--field` that matches no
  signed field, a `--export-cms` field whose SubFilter is not CMS or whose
  `/Contents` cannot be read, nothing to write, an export path that is the
  input PDF or that both exports would write, or a file it cannot write.

`validate`:

- 0 - it ran and found no errors. This is not a conformance verdict.
- 1 - it found at least one error, or a rule whose severity is error could
  not be evaluated. Every `pdfa-1b` rule is an error rule. Under
  `pdfua-1-structural` the error rules are `mcid-in-parent-tree` (an MCID
  that does not reach the ParentTree or cannot be read, or a page or page
  content that cannot be read or decoded, so its MCIDs were not checked),
  `struct-elem-type` (a structure element without a usable `/S`, or a `/K`
  entry that cannot be read),
  `struct-type-standard` (an `/S` that `/RoleMap` does not take to a standard
  structure type, a `/RoleMap` cycle, a remapped standard type, or a
  `/RoleMap` entry that cannot be read) and
  `objr-struct-parent` (an OBJR whose object does not point back to its
  element through `/StructParent` and the ParentTree). Under
  `pdfua-2-structural` they are the same four, with `struct-type-standard`
  judging `/S` in the namespace its element names: a type that reaches no
  standard type through `/RoleMapNS` or `/RoleMap`, a standard type mapped to
  one that is not, a circular mapping, a `/RoleMapNS` mapping to another type of
  a namespace already passed, or a mapping of more than 1000 steps. Under `pdfcpu` the error rule is `pdfcpu-validator` (pdfcpu rejects the file, or
  the check could not run);
  `pdfcpu-notices` reports warnings. Under `syntax` the error rules are
  `object-unreadable` (an object pdfcpu cannot parse), `object-syntax` (an
  object pdfcpu reads only by skipping or replacing part of it) and
  `object-header` (an entry whose offset points at another object's header),
  and one of them not evaluated also exits 1; `object-null` and `xref-entry`
  report warnings. Under `pdfa-1b` an encrypted file that
  does not open, because it needs a password or uses an unsupported security
  handler, is reported as one `no-encryption` error and also exits 1; a file
  opened with `--password` runs the profile and fails the same rule.
- 2 - operational or usage error: a missing file, an unknown profile, an
  unknown flag, the wrong number of files, a flag after the file, a wrong
  password under any profile, or an encrypted file that does not open under
  any profile but `pdfa-1b`, or, under `pdfcpu` or `syntax`, a file that changed on
  disk or was locked between the open and the check.

The other `pdfua-1-structural` rules report warnings, which exit 0: the
catalog rules (`marked`, `struct-tree-root`, `lang`) and the marked-content
rules `marked-content-balance` (which also reports a page content stream that
cannot be decoded), `mcid-unique` and `mcid-not-nested`. Under `pdfua-2-structural` the same rules
and `struct-namespace` report warnings. `struct-namespace` covers an `/NS` that
is not a reference to a namespace dictionary, elements without `/NS` whose type
PDF 2.0 has too, a namespace dictionary with no `/NS` string or not listed in
`/Namespaces`, a `/RoleMapNS` entry in use whose target namespace is not a
reference to a dictionary, and an element whose namespaces cannot be read. A
warning rule that could not be evaluated reports an info problem and also exits
0. A job that should fail on those has to read `summary.warnings` and
`summary.info` from `--json`.

`diff`:

- 0 - the two files are structurally identical.
- 1 - they differ.
- 2 - operational or usage error.

`pdfdebug` with no arguments or an unknown command prints the help and exits
1; `dump` with no resource prints its one-line usage and also exits 1; `dump`
with an unknown resource prints `Unknown resource: <name>` and the help, and
exits 1.
`pdfdebug --help` exits 0, but `--help` on a subcommand exits non-zero: 1 for
`dump`, 2 for `validate` and `diff`.

This script fails a CI step when `validate` cannot run, exits 1 on an error,
or reports anything else. It is plain `sh` and needs `jq`; it drops into any
CI system that runs shell steps.

```sh
rc=0
pdfdebug validate --json --profile pdfua-1-structural file.pdf > report.json || rc=$?
if [ "$rc" -ne 0 ]; then
  echo "pdfdebug validate exited $rc" >&2
  exit 1
fi
jq -e '.summary.errors == 0 and .summary.warnings == 0 and .summary.info == 0' report.json > /dev/null
```

Do not pipe `validate` straight into `jq`. Without `pipefail` the pipeline's
status is jq's, and a missing file leaves stdout empty: `jq` without `-e` exits
0 on empty input, so the job would pass, and `jq -e` fails it with exit 4 but
never says that `validate` could not run. To gate on `pdfa-1b` instead, drop
`--profile`; its errors exit 1 and the `rc` check alone fails the step.

## Machine output

Plain text is the default. It is meant for reading and may change between
releases. `--json` is the stable contract for scripts and agents, and
`--pretty` indents it (no effect on plain text).

Operational errors and warnings go to stderr as one JSON object per line,
`{"error":"file not found"}` or `{"warning":"..."}`, whether or not `--json`
is set, and so do usage errors about a flag's value, such as `--page 0` or
`--raw --json`. Not everything on stderr is JSON, though: an unknown flag, a
value that is not a number for a flag that takes one (`--depth x`), a wrong
number of files or a flag after the file prints the plain usage line, an
unknown `validate` profile is a plain sentence, `dump embedded` prints
`error: ...` when given both `--ref` and `--name` or when `--name` does not
pick out one attachment, `dump stream --ops` on a page with no content
stream prints `page has no content stream`, and the update notice is plain
text too. A script should branch on the exit code and treat stderr as text to
show, not to parse.

The open error is the exception: it is always one JSON object, safe to
parse. A file that cannot be parsed exits 2 on every command with
`{"error":"malformed PDF: file is corrupt or invalid","detail":"..."}`. The
`"error"` text stays fixed and can be matched; `"detail"` is the parser's
reason, text to show, and changes with the file and the pdfcpu version. `diff`
also adds `"file"`, the path of the side that failed, as you gave it. A
missing file carries `"error"` only.

An encrypted file that does not open exits 2 with one of three objects, whose
`"error"` texts are fixed:

- `{"error":"encrypted PDF: password required"}` - no `--password` was given
  and the empty password does not open the file. Never carries `"file"`.
- `{"error":"encrypted PDF: wrong password"}` - the password given is neither
  the owner nor the user password. `diff` adds `"file"`.
- `{"error":"encrypted PDF: unsupported security handler","detail":"..."}` -
  the file uses a security handler or encryption method pdfcpu does not
  support, such as the public-key handler; `"detail"` is pdfcpu's reason.
  `diff` adds `"file"`.

Three outputs are separate machine formats rather than JSON: `dump stream
--raw` (the decoded stream bytes), `dump stream --ops` (one JSON object per
operator, newline-delimited) and the raw output of `dump bytes`. `--raw --json`
and `--ops --json` are rejected with exit 1.

PDF names print as their decoded text when that text is valid UTF-8: the
name written `/PANTONE#20185#20C` prints as `PANTONE 185 C` and `/Na#23me` as
`Na#me`. The one exception is a `#` followed by two hex digits, which is
written `#23`, so the name written `/A#23c2` prints as `A#23c2`. A name that
is not valid UTF-8 is written whole in PDF `#xx` form, the canonical form qpdf
uses in `--json`
(lowercase hex, without qpdf's `n:` prefix): every byte outside 0x21-0x7E, `#`
and the delimiters `( ) < > [ ] { } / %` become `#xx`, so `/Rectangle#c2`
prints as `Rectangle#c2` and a space inside such a name as `#20`. To read a
name back, take each `#` followed by two hex digits as the one byte they name
and any other `#` as a literal `#`. This holds for `--json`, plain text and the
app alike, for dictionary keys and name values. A name value in
`dump object` or `dump tree` is `/Val#ff`. pdfcpu validator and parser
messages (`validate --profile pdfcpu` and `--profile syntax`) show a byte that is not valid UTF-8 as `#xx` and
leave the rest of the text as pdfcpu wrote it. In a node id (`dump tree
--json`), a `:` inside a key is also written `#3a`, so the catalog key `/a:b`
has the id `dict:root:a#3ab`. `dump stream --xobject` takes the name as
printed (`--xobject 'Im#c2'`), as written in the content stream
(`--xobject 'Im#41'` for `/ImA`) or as its raw bytes.

Name tokens of `dump stream` (`tokenized` and `formatted` in `--json`, `--ops`
`params` and plain text) keep the spelling of the content stream instead, with
only the bytes that are not valid UTF-8 written `#xx`: `/Im#41 Do` prints
`/Im#41`, and a name written with the raw byte 0xC2 after `/G` prints `/G#c2`.
To match a token with a name from another command, read both back as described
above. `raw` in `dump stream --json`, like the Raw view in the app, is the
stream as text and shows U+FFFD for a byte that is not valid UTF-8. `dump stream
--raw` writes the exact bytes.

`dump page --info` is EXPERIMENTAL. Its JSON field set may change, and the full
`--json` object carries `"_stability":"experimental"` to say so. It is
structural only; for anything it omits, use `dump stream` or `dump tree`/`dump
object --resolve`.

## Passwords

Every command opens an encrypted file with the empty password when that is
its owner or user password. Otherwise pass `--password`:

- `--password=VALUE` passes the password, and `--password=` passes the empty
  one, which then counts as a password given (a miss is a wrong password).
  Both print one warning to stderr before the open, since a password on the
  command line can be seen by other users:
  `{"warning":"a password on the command line can be seen by other users; use --password with no value to be prompted"}`.
- A bare `--password` writes `Enter PDF password: ` to the terminal and reads the
  password there with echo off (`/dev/tty`; on Windows the prompt goes to
  `CONOUT$` and the password is read from `CONIN$`), never
  from stdin, so `pdfdebug dump xref --json --password file.pdf > out.json
  2> err.json` works, stderr holds only JSON lines and piped stdin is left
  alone. An empty line is
  the empty password. Without a terminal, as in CI, the bare form is a usage
  error (exit 1 for `dump`, 2 for `validate` and `diff`) that names the inline
  form: `--password needs a terminal to prompt; pass the password as
  --password=VALUE`. EOF at the prompt exits 2 with
  `{"error":"password prompt: no password read"}`; Ctrl-C or SIGTERM restores the
  terminal and exits 2 with `{"error":"password prompt: interrupted"}`.

`--password` goes before the file like every flag; `dump xref file.pdf
--password` is a usage error and the file is never taken as the password.
`diff` takes one password, tries it on both files and prompts once; a file
that is not encrypted ignores it, and a file it does not open is tried with
the empty password before it is reported as a wrong password. The password is never written to stdout or
stderr, and `--json` output has the same shape with or without it.

## Update notice

The update notice goes to stderr only, and only when stdout and stderr are both
terminals, so piping or redirecting either turns it off. It is also off when
`CI` is set, under `--json`, `--ops` and `--raw`, for the raw bytes of
`dump bytes`, and when `dump embedded --ref` or `--name` writes an attachment
to stdout. `PDFDEBUG_NO_UPDATE_CHECK` or `NO_UPDATE_NOTIFIER` turns it off
entirely. Presence is what counts: `PDFDEBUG_NO_UPDATE_CHECK=0` and `CI=false`
still turn it off.

```
+-----------------------------------------------+
|  Update available: 0.4.0 -> 0.5.0             |
|  https://github.com/unidoc/pdfdebug/releases  |
+-----------------------------------------------+
```

Each interactive command ends with the box while the cached latest release is
newer than the running build, without the frame in a terminal narrower than the
box. It never goes to stdout or changes an exit code, and the desktop app's
"check automatically" preference does not affect the CLI. With no successful
CLI or app check in the last day, an interactive command fetches one page of
releases alongside its work and, once its output is done, waits at most 1.5
seconds from the start of the run; a failed fetch is silent and not retried for
a day.

In a terminal, `--version` always checks live, even with a fresh cache, and
prints the box before the version line or says on stderr that no newer release
exists or the check failed. It checks even when the cache directory cannot be
written, answers from the higher of the CLI and app records of the last day when
its own check fails, and skips the check, saying so on stderr, on development
builds and when an opt-out is set. Outside a terminal (a stream piped or
redirected, or `CI` set) it prints only the version line, with no request,
nothing on stderr and no cache write: `v=$(pdfdebug --version 2>&1)` captures
exactly `pdfdebug version X`.

The CLI keeps `updatecheck-cli.json` and the app `updatecheck-app.json` in one
cache directory, so neither needs or overwrites the other. Each keeps the last
attempt apart from the last success, so a failed attempt stops the CLI retrying
for a day without counting as an answer. The CLI also reads an app record whose
last success is under a day old, uses whichever names the newer release, and
skips its own fetch; it ignores an older one. The app reads only its own record,
since it checks up to five pages of releases to the CLI's one. The directory is
`~/Library/Caches/pdfdebug/` (macOS), `~/.cache/pdfdebug/` (Linux) or
`%LOCALAPPDATA%\cache\pdfdebug\` (Windows). An absolute `XDG_CACHE_HOME`
replaces the base directory on all three; a relative one is ignored. On macOS
one exported in a shell profile reaches the CLI but not an app launched from
Finder or the Dock, so the two then keep separate caches.
