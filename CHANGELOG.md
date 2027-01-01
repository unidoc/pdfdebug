# Changelog

All notable changes to UniDoc PDF Debugger are recorded here. Format follows Keep a Changelog with an added Refactored section; versions use semantic versioning.

## [Unreleased]

### Added

- Encrypted PDFs open with the empty password when it is the owner or the user password, as for a file with only an owner password or with an empty owner password, in the app and the CLI. RC4 40- and 128-bit, AES-128 and AES-256 (R5 and R6) are supported
- Every CLI command takes `--password[=VALUE]` for an encrypted file. `--password=VALUE` passes the password inline and prints a warning to stderr that other users can see it; a bare `--password` writes `Enter PDF password: ` to the terminal and reads the password there with echo off, never from stdin, so redirected output and stderr and piped input keep working. Without a terminal the bare form is a usage error that names `--password=VALUE`. `diff` takes one password for both files. The password never appears in any output
- The app asks for the password in a password dialog when a file needs one, on every open: the Open button, File > Open, drag and drop, Open Recent, a file association, Reload from Disk, and Pick file and Compare in the Diff tab. A wrong password keeps the dialog open with "Wrong password" under the field; Cancel leaves everything as it was. The password is never saved; it stays in memory only while the document is open, and Reload and Compare ask again
- `pdfdebug dump encryption` prints the `/Encrypt` dictionary of a file (filter, V, R, key length, crypt filters and the stream, string and file methods), the `/P` permissions decoded with the R2 and R3+ bit rules qpdf uses, and which password opened the file: user or owner, and whether it was the empty password. No password is printed. The Metadata tab in the app has an Encryption section with the same rows
- `dump signatures` prints each field's object ref (`Field ref: 7 0 R`) and a `Repeated ref` line when the field's ref, or one of its widgets' refs, is listed more than once in `/AcroForm /Fields`, a `/Kids` array or a page's `/Annots`, as after signing an existing empty field left `/Fields [7 0 R 7 0 R]`. A `/Annots` array shared by several pages, or an indirect `/Kids` array shared by several parent fields, is reported once, and a field lists at most 32 repeats. `--json` adds `fieldRef`, `repeatedRefs` and `repeatedRefsOmitted`; the Signatures panel shows the rows and marks the tab
- `dump signatures` prints `/Contents length` for CMS and rsa_sha1 signatures and `CMS declared length` for CMS ones, read before the CMS is parsed, with a note when the CMS declares more bytes than `/Contents` holds, so a token cut short by a too-small reservation shows both numbers. `--json` adds `contentsLength` and `cmsDeclaredLength`
- `dump images` and the Images navigator list the images drawn by annotation appearances, such as the image in a UniPDF signature widget, with the annotation that draws each one. The walk reads each page's `/Annots` and the `/N`, `/R` and `/D` appearances of each annotation, every state included. Plain text has a new ANNOTS column (`1: 7 0 R Widget Signature1 /N p1`), `--json` adds `annotationCount` and `annotations` to each entry, and in the app a row expands to its annotations, which select the annotation dictionary, while the By page view prefixes such uses with the annotation (`Annot 7 0 R /N > ImageSignature`). An image used on a page and in an appearance is one row, and its page count covers both
- An `adbe.x509.rsa_sha1` signature now shows its digest algorithm, read from the PKCS#1 DigestInfo in `/Contents` with the `/Cert[0]` public key (moduli over 16384 bits and exponents over 2^31-1 are refused, and at most 256 signatures per document are run through the RSA exponentiation; ones refused before it do not count). An unreadable `/Cert` array element gets a `/Cert[i] not read` note, and only the first 32 elements of a `/Cert` array are read, with a note giving the array's length
- `validate --profile pdfua-1-structural` has two new error rules. `struct-type-standard` follows each structure element's `/S` through `/RoleMap` and reports an element that reaches none of the standard structure types of ISO 32000-1 14.8.4, a `/RoleMap` cycle or mapping to an empty name, and a standard type that `/RoleMap` maps further. `objr-struct-parent` reports an OBJR whose object has no `/StructParent`, or one that is not a ParentTree key whose value is the element holding the OBJR, and an OBJR with no usable `/Obj`
- `validate --profile pdfua-2-structural`, also in the Validate tab as "PDF/UA-2 (structural subset)", checks a PDF 2.0 file tagged for PDF/UA-2. It runs the `pdfua-1-structural` rules with the same severities, but `struct-type-standard` judges each `/S` in the namespace its element's `/NS` names, following `/RoleMapNS`, and `/RoleMap` for PDF 1.7 types. `Title`, `Aside`, `H7` or a custom type mapped to a PDF 2.0 type is therefore accepted, while a type that reaches no standard type, a standard type mapped to one that is not, a circular mapping, a `/RoleMapNS` mapping to another type of a namespace already passed and a mapping of more than 1000 steps are errors. A new warning rule, `struct-namespace`, reports elements without `/NS` whose type PDF 2.0 has too, such as `P` (one finding per file, with the count per type), an `/NS` that is not a reference to a namespace dictionary, a namespace dictionary with no `/NS` string or missing from the structure tree root's `/Namespaces`, and a `/RoleMapNS` entry in use whose target namespace is not a reference to a dictionary. This is a structural subset, not a PDF/UA-2 conformance check
- `validate --profile syntax` lists the objects pdfcpu cannot read as written, with object number and offset, as `qpdf --check` does. It parses the file again and reads every in-use object, those in object streams included, with pdfcpu's strict parser. `object-unreadable` (error) is an object pdfcpu cannot parse and shows as null, `object-syntax` (error) one it reads only by skipping or replacing part of it, such as a key that is not a name or a duplicate key, `object-header` (error) an entry whose offset points at another object's header, `object-null` (warning) an object that reads as null, and `xref-entry` (warning) an in-use entry with offset 0 or a `startxref` that lands before the `xref` keyword. Offsets are where each object starts, not the bad token. Faults pdfcpu repairs without an error, such as a key followed by a line break and no value or an unknown token used as a value, are not reported. The Validate tab offers it as "Object syntax (pdfcpu parser)"
- An `ETSI.RFC3161` document timestamp shows the TSTInfo facts: `Imprint algorithm` (the messageImprint hash), `Timestamp time` (genTime) and `TSA`. `--json` adds a `timestamp` object with `messageImprintAlgorithm`, `genTimeRaw`, `genTime` and `tsa`. A genTime fraction longer than 9 digits is cut to nanoseconds with a note
- Detail tabs and left-rail destinations that hit a problem loading or reading their part of the document show a dot on their label (red for a failed load, amber for partly read content such as an embedded file that could not be read completely, a damaged Info dictionary, Validate rules that could not be evaluated or images with warnings), and the tab shows the message in a box at the top of its content. Problems that affect the whole document, a root `/Count` that disagrees with the page leaves, page-tree entries that are not pages and the structural-errors warning, show in a banner above the document tabs that names the file, follows the active tab and can be dismissed per tab

### Changed

- On a document timestamp, `dump signatures` and the Signatures panel label the CMS digest `SignerInfo digest` instead of `Digest algorithm`, since it is the TSA's SignerInfo digest and not the timestamped hash. `digestAlgorithm` in `--json` is unchanged
- The signer of an `adbe.x509.rsa_sha1` signature is `/Cert[0]` only. When `/Cert[0]` does not read, the signer is reported as not identified instead of naming the next certificate in the array, which is normally the CA
- A wrong password and an unsupported security handler are now their own errors, `{"error":"encrypted PDF: wrong password"}` and `{"error":"encrypted PDF: unsupported security handler","detail":"..."}` (exit 2), next to `{"error":"encrypted PDF: password required"}`, which is unchanged. `diff` names the failing file in `"file"` for both. An unsupported security handler, such as the public-key handler, used to be reported as a malformed PDF, and a malformed file whose parser message mentions a password is no longer reported as encrypted
- `validate --profile pdfua-1-structural` now exits 1 on a structure type that is not standard after `/RoleMap` (or a `/RoleMap` cycle, or a remapped standard type) and on an OBJR whose object does not link back to its element through `/StructParent` and the ParentTree. Either rule not evaluated also exits 1
- `validate` under `pdfa-1b` reports a file with an unsupported security handler as encrypted, one `no-encryption` error with exit 1, instead of exit 2. A wrong password exits 2 under every profile

- A name value that is not valid UTF-8 shows as `/Val#ff` in `dump object`, `dump tree` and `diff` summaries instead of uppercase hex (`2F56616CFF`). Plain text shows such names in the same `#xx` form instead of a quoted `\x` escape or the raw byte. A valid name holding `#` followed by two hex digits now prints that `#` as `#23` everywhere (the name written `/A#23c2` prints as `A#23c2`), so every `#xx` in the output stands for one byte
- When the CLI cannot parse a file, its JSON error keeps `"error":"malformed PDF: file is corrupt or invalid"` and adds the parser's reason in `"detail"`, so a refused file can be diagnosed without another tool. `diff` also names the file that failed in `"file"`
- Wails v3.0.0 -> v3.2.0, for the Go module, the `wails3` CLI and `@wailsio/runtime`. On macOS, a window left on a second display with a higher scale than the main one should reopen there; it could open in the default position before. On Linux, Cut, Copy, Paste, Delete and Select All in the Edit menu run WebKit's own editing commands instead of page scripts, which Wails says cannot paste. On Windows, closing the window right after opening a file should keep that file in Open Recent, and the row context menus open with their corner at the pointer
- Building from source needs Go 1.27.5 or later, for security fixes in `net/http` and `encoding/json` that the update check reaches. All Go modules move to their latest releases, `golang.org/x/crypto` v0.62.0 and `golang.org/x/image` v0.49.0 among them
- The Diff header names the file picked as the right side (`Right: other.pdf`), with its full path in the tooltip. A long name is cut with an ellipsis

### Fixed

- `validate --profile pdfua-1-structural` and `dump structure` no longer take an object that cannot be parsed for a missing one. An unreadable `/RoleMap` made every custom type an error, and an unreadable structure element or structure tree root was skipped with exit 0. Such an element or `/K` entry is now a `struct-elem-type` error, a type whose `/RoleMap` entry cannot be read is reported as not checked, and a structure tree root, `/MarkInfo` or `/Lang` that cannot be read leaves its rules not evaluated. The siblings of a damaged `/K` entry are still checked. A page or page-tree node that cannot be parsed is a `mcid-in-parent-tree` error and a `marked-content-balance` warning, the readable pages are still checked, and `dump pages` says it could not be read instead of calling it a dangling reference. An object that is not a PDF object at all, such as `foo bar`, counts as damaged too. `dump images` names a page `/Resources` that cannot be parsed. A reference to an object that is missing, empty or written as null is still treated as null
- `validate --profile pdfua-1-structural` and `dump structure` follow each `/RoleMap` entry once. A file with 20000 types in one mapping chain took over 20 seconds, and one with 20000 types in a cycle printed gigabytes of messages; both now take about a second. A cycle of more than 100 names is printed with the middle ones left out
- PDF names that are not valid UTF-8 no longer lose their bytes to U+FFFD in `--json` and in the app. They print in PDF `#xx` form, as qpdf writes them (`/S /Rectangle#c2` is `"s":"Rectangle#c2"`, not `"Rectangle\ufffd"`), in keys, values, node ids, paths and messages, and in the marked-content tag of `dump structure`, which is now read as a name (`/A#41 BDC` has tag `AA`). `dump stream --xobject` takes that form (`--xobject 'Im#c2'`) as well as the raw name or the name as written in the content stream (`--xobject 'Im#41'` for `/ImA`), `dump stream --ops` classifies a `Do` whose operand is written with `#xx` escapes (`/Im#c2 Do`, `/Im#41 Do`), and the app can open a node under such a key
- A dictionary key holding `:` gets a node id the app and `dump tree` ids can open: the `:` is written `#3a` in the id (`dict:root:a#3ab` for `/a:b`). The id used to be split at that `:`, so the node failed to open or opened the entry of another key
- `diff` no longer reports two objects as unchanged at a cut or depth-capped reference when a key or name holding a space or `/` makes their one-level summaries read alike (`<< /a#201#20#2fb 2 >>` and `<< /a 1 /b 2 >>`). The changed row prints such keys and names in `#xx` form on both sides, so the two summaries differ
- A file the CLI is not allowed to read is reported with the system's error, such as `{"error":"open <path>: permission denied"}`, instead of as a malformed PDF, and the app no longer calls such a file damaged or corrupt
- The Close button on the "Could not start" splash quits the app at once on macOS and Linux. It did nothing there, and the app quit only after 60 seconds
- Listing images no longer decodes a form field name again for every widget that shares it by reference, so a crafted PDF cannot use up memory that way, and closing a document stops the listing in the middle of a page
- Problems that were silent now show: a failed load of an object's references (the Referenced by section used to disappear), a tree or page row that could not be expanded, an object index that could not be built for the command palette (it showed no matches), and embedded-file warnings for entries whose file stream did not resolve. The structural-errors warning no longer stays on screen after switching to another document, shows after a cold start and for every file of a batch, and a file opened from the system whose root objects cannot be listed now fails to open with the error instead of opening with an empty tree. The notice about unsupported files in a multi-file open now also shows when the last PDF of that open fails to open. Error messages in the Object Source panel and the tree navigation note no longer show the raw JSON envelope
- A name written with raw high bytes in a content stream keeps them in `dump stream` (`--json` `tokenized` and `formatted`, `--ops`, plain text), in the app's Formatted view and in `dump structure` and `validate` messages: each byte that is not valid UTF-8 prints as `#xx` (`/G#c2`, not `/G\ufffd`). The rest of the name stays as written, so `/Im#41` is still `/Im#41`. `raw` in `--json` still shows U+FFFD for such a byte
- The rule list under "Rules checked" in the Validate tab keeps its description column readable for the PDF/UA profiles. Their long spec references took the whole width at the default window size and left the descriptions one character per line or cut off; the references now wrap

## [0.6.0] - 2026-11-27

Reload from disk and change detection for open files, a structure tree command lined up with page content, PDF/UA checks on marked content, certificate details and CMS export for signatures, and pdfcpu's verdict on demand. Linux moves to GTK4 with .deb and .rpm packages, and the app runtime to Wails v3.0.0.

### Added

- File > Open Recent lists the last 10 files opened as a tab, newest first, with "Clear Menu" at the bottom. Files opened from the Open dialog, the empty-state Open button, drag and drop, a file association, a second launch or the menu itself are recorded; Reload from Disk and Compare with File on Disk are not. Two files with the same name show their parent folder, and the full path is in the item's tooltip where the platform has one. A file that no longer exists shows the usual open error and drops out of the list. On macOS and Windows one file opened under paths that differ only in letter case is listed once; two files that really differ only in case, on a case-sensitive volume, keep an entry each, and so do paths of files that no longer exist. The list is saved and the menu rebuilt half a second after the last open once no other file is still opening, so a batch, or files opened in quick succession, saves once however long each file takes to open, up to 10 seconds; a file still opening after that stops holding the save. Each file is recorded as soon as it opens, so quitting partway through a batch keeps the ones already open; quitting also finishes a save in progress, including Clear Menu's. The list lives in `pdfdebug/recent.json` under the user config directory; a missing or damaged file starts an empty list
- The structure tree has a context menu on right-click, Shift+F10 or the ContextMenu key: "Copy object reference" copies `12 0 R` for an indirect object, and "Copy path" copies the node's path from the root as node ids (`root > obj:0:2 > obj:0:4`), in the format of the Cmd/Ctrl+K palette's location line, which ends at the node's parent. Row menus in the structure tree, Pages and Images are now the native OS menu instead of one drawn in the page. On Windows a menu opened from the keyboard appears at the mouse pointer. One key press opens one menu, even where the WebView also sends its own context-menu event for the key, and a later right-click, touch long-press or pen press still opens one
- On macOS 14 and later the File menu and the app menu use section headers to group their items
- Linux releases add a `.deb` for Ubuntu 24.04+, Debian 13 and Ubuntu-based systems, and an `.rpm` for Fedora, next to the tarball. Both install the app and `pdfdebug` to `/usr/bin` with a desktop entry and pull in GTK4 and WebKitGTK 6.0. They require glibc 2.39 and GTK 4.14 or later, so apt and dnf refuse them on Debian 12 and Ubuntu 22.04 instead of installing an app that cannot run there. The `.deb` also installs an AppArmor profile, `/etc/apparmor.d/unidoc-pdf-debugger`: Ubuntu 23.10 and later block the user namespaces WebKit's sandbox needs, and without the profile the app exits on start with `bwrap: setting up uid map: Permission denied`. The profile allows user namespaces for the app and confines nothing else. The README shows how to write the same profile for the tarball
- `dump signatures` lists, under each certificate of a signature's chain, its key usage, extended key usage, CRL distribution points, OCSP URLs and CA Issuers URLs. A row reads `absent` when the certificate has no such extension and `present, no URI` (`present, no bits set` for key usage) when the extension is there but empty. `--json` gains `keyUsage`, `extKeyUsage` (`oid`, `name`), `crlDistributionPoints`, `ocspServers` and `caIssuers` on each certificate and on `signer`, `null` when absent and `[]` when empty. The Signatures panel shows the same rows in the expanded certificate chain. The URLs are shown, never fetched
- `dump signatures --export-cms FILE` writes a signature's CMS as found in `/Contents` (BER stays BER; the zero padding and any trailing bytes after the CMS element are not written), ready for `openssl cms` or `openssl asn1parse`. `--export-certs DIR` writes each chain certificate as `sig<N>-cert<M>.der`. `--field NAME` picks the signature field when there is more than one. stdout is unchanged by these flags; a selection or write error exits 2
- `dump structure [--json] <file>` prints a tagged PDF's structure tree and lines it up with the page content. Each element shows its `/S` (and the role it maps to), reference, page, `/T`, `/Lang`, `/Alt`, `/ActualText` and `/E`, with its MCID, MCR and OBJR kids underneath. Each page gets a table, one row per MCID, with how often the content marks it, the element in the page's ParentTree slot and the elements whose `/K` claims it; rows where those do not agree on one element are marked `*`. Cycles, a tree deeper than 256 levels, a `/Pg` that is not a page, an EMC with nothing open, a missing property list, a `/StructParents` key the ParentTree lacks and malformed ParentTree nodes are reported where they occur, and the command still exits 0. `--json` carries the full report. MCIDs inside Form XObjects are not aligned
- `validate --profile pdfua-1-structural` checks the marked content of every page's `/Contents` (an array is read as one stream, as ISO 32000-1 14.6.1 says) and the structure elements, with five new rules. `marked-content-balance` reports an EMC with nothing open and sequences still open at the end of the page, and also a page content stream that cannot be decoded or a `/Contents` that cannot be read, so unreadable content is a finding rather than a silent pass. `mcid-unique` reports an MCID that marks more than one BDC on a page, listing every occurrence. `mcid-in-parent-tree` reports an MCID that does not reach a structure element through the page's `/StructParents` and ParentTree array, a BDC whose MCID cannot be read, and page content or a content stream it could not check because it cannot be read or decoded. `mcid-not-nested` reports an MCID sequence opened inside another MCID sequence (a BMC or an MCID-less BDC around one is fine). `struct-elem-type` reports a structure element whose `/S` is absent, empty or not a name, or that cannot be read. Content-rule findings name the page, plus the content stream where one is involved, and a finding about one MCID gives the line and column of its BDC; `struct-elem-type` findings name the structure element. Form XObject, annotation appearance and Type3 glyph content is not scanned
- File > "Reload from Disk" (Cmd+R on macOS, Ctrl+R on Windows and Linux, and F5 everywhere) opens the active tab's file again in place. The tab keeps its position and its left-rail view; the tree, selection, detail panel, history and recent jumps reset as for a fresh open. A short "reloaded - view reset" note appears at the top of the window. A reload that finishes after you switched to another tab replaces that tab without taking focus. If the file is gone or no longer parses, the old tab stays as it was and the error banner says why; on Windows a file another app has locked shows "in use by another app - try again" instead
- Open files are watched for changes on disk, background tabs included. When a file is rewritten, replaced or deleted, its tab gets a small amber dot (2 to 4 seconds after the write while the window has focus, 10 to 20 seconds otherwise, also for a file a generator keeps rewriting) and a tooltip with the time it changed. The detail panel shows "Document updated" with Reload and Compare buttons, or "File not found". Nothing reloads by itself, and the marker never moves focus or shifts the layout. Detection compares size, modification time and file identity, so an in-place rewrite that keeps all three is not seen
- File > "Compare with File on Disk" diffs the open version against the file as it is now on disk, in the Diff panel, labelled "On disk (14:05)". Files over 500 MB ask first. Reload in the Diff header then makes the compared copy the tab's document without parsing it again
- Plain Text and the CLI's `dump bytes` (raw and `--json`) refuse to read a file that changed since it was parsed ("file changed on disk") instead of mixing the old structure with the new bytes. Signatures and `dump signatures` keep every signature's details and show the /Contents hole check as "not checked" for such a file; they used to report a hole mismatch. On Windows a file another app has locked shows "File is in use by another app" in Plain Text and in the hole check instead
- `task build:mcp` (or `wails3 task build:mcp`) builds `bin/pdfdebug-mcp`, a development build with Wails' MCP server compiled in, on macOS and Linux. It runs as a separate instance titled `UniDoc PDF Debugger [agent]` with its own single-instance id. `go run ./tools/guictl` starts it, opens files, queues paths for the next file dialog, calls MCP tools and stops it, with its config, cache and data under `.guictl/` so the owner's Open Recent and update cache stay untouched. A production build with the `mcp` tag fails to compile, and the release workflow fails on any shipped binary built with it
- After a file opens, the desktop app runs pdfcpu's validator on a separate parse in the background and shows a banner over the bottom-right corner when pdfcpu rejects the file or recorded repairs and accepted violations; Details opens the Validate tab on the new `pdfcpu` profile, where each finding jumps to its object. The CLI runs the same check with `validate --profile pdfcpu`: `pdfcpu-validator` (error, exit 1) holds the problem pdfcpu stops at, `pdfcpu-notices` (warning) the notices from its validation report. The notice list is partial: pdfcpu writes some repairs, such as the `/Subtype /Form` it infers for an XObject, only to its log. The displayed document is not changed
- `tests/gui-mcp` drives `bin/pdfdebug-mcp` through the MCP server: second-launch open, tree expand, the Signatures certificate chain, detail and document tabs, and Compare through a queued file dialog. It runs in `scripts/test-all.sh` (skip with `--no-gui`) and on the Linux CI leg under Xvfb.

### Changed

- Linux: the app now needs GTK4 and WebKitGTK 6.0, so it no longer starts on Ubuntu 22.04, Debian 12, Fedora 39 and older, or RHEL 9.x. Install `libgtk-4-1 libwebkitgtk-6.0-4` (Fedora `gtk4 webkitgtk6.0`, Arch `gtk4 webkitgtk-6.0`), plus `xdg-desktop-portal` with a backend (`-gtk`, `-gnome` or `-kde`) for the Open and Save dialogs. The portal file dialog, file drop, menu bar, Open Recent and the tree context menu have not been exercised on a GTK4 desktop yet, only the CI start-up check
- The desktop app runs on Wails v3.0.0, the first stable v3 release, and Go 1.27.3 carries the `crypto/x509` fix in GO-2026-6809, which matters because signed PDFs put untrusted certificates through `crypto/x509`. Linux single instance now claims its D-Bus name under the app's own id, so a build from before this change and one after it do not see each other while both are running
- Navigate > Next Tab and Previous Tab are now Next Document and Previous Document, and are enabled only while two or more documents are open. With no document open, Go to Page, Find Object, Close Document, Reload from Disk and Compare with File on Disk are disabled
- `validate --profile pdfua-1-structural` now exits 1 when it finds an MCID that does not reach the ParentTree or cannot be read, page content whose MCIDs could not be checked because it cannot be read or decoded, or a structure element without a usable `/S`, or when `mcid-in-parent-tree` or `struct-elem-type` could not be evaluated (for example when the page tree or the structure tree root could not be read). It used to exit 0 whatever it found. These are the two faults veraPDF fails a file on (ua1 clauses 7.1-3 and 7.1-5). `marked-content-balance`, `mcid-unique` and `mcid-not-nested` report warnings, as veraPDF does, so a marked-content imbalance, a duplicate MCID or a nested MCID exits 0; the catalog rules (`marked`, `struct-tree-root`, `lang`) stay warnings. A warning rule that could not be evaluated still exits 0. `pdfa-1b` exit codes are unchanged. The profile's scope sentence now names the content rules and what it does not examine
- The Validate tab keeps each open document's profile, result and rules section when you switch to another document and back, so the checks no longer have to be run again. A run still in progress when you switch away finishes for its own document. A document starts on PDF/A-1b until its profile is changed, and a document reloaded from disk starts with no result. Switching documents used to clear the result
- The Validate tab shows the findings first. The profile's scope sentence and the list of rules checked moved below them into a "Rules checked (N)" section that starts collapsed and stays open once expanded for that document; its label also counts rules that could not be evaluated, as in "Rules checked (8, 1 not evaluated)"
- Non-zero bytes after the CMS in a signature's /Contents, or after the SignedData inside the ContentInfo's `[0]` wrapper, are now reported, and the signature still decomposes in full. Bytes after the CMS show once, as `Trailing bytes: 4 bytes after the CMS at offset 2028 contain non-zero data` in plain text, as `cmsTrailingBytes` (`offset`, `count`) in `--json`, and as a "Trailing bytes" row in the Signatures panel. Bytes after the SignedData get a note with the byte count. Such bytes used to be ignored without a word. Zero padding is not reported
- A CMS nested more than 64 levels deep is now a decompose error for DER signatures too. DER signatures used to decompose with no nesting limit
- About opens as a dialog over the main window instead of in a separate window, so it no longer shows up as a second window in the taskbar, dock or window switcher, and on Linux it no longer carries a copy of the menu bar. Choosing About brings a minimised or covered main window to the front first. About chosen while the app is still starting opens once the main window has loaded
- `wails3 task build` and `build:mcp` skip `npm install` when `frontend/package.json` and `package-lock.json` have not changed
- Building from source needs Go 1.27.4 or later (`go.mod` now says so) for the `net/http` fix in GO-2026-6859, which the update check and the error wrapping both reach. golang.org/x/crypto moves to v0.59.0, clearing GO-2026-5932, and the other Go and frontend dependencies move to their current releases, which clears every open `npm audit` finding
- pdfcpu is updated from 0.12.1 to 0.16.4, and the size check on LZWDecode streams uses a copy of that release's LZW decoder (`internal/lzwdecode`), so the check and the decode agree once the code table is full
- Files are opened with pdfcpu's parser only, without its validator. Files the validator rejects now open and show what they contain (a cyclic structure tree, a `/Kids` cycle, a root `/Pages` with no `/Count`, an image with a malformed `/Decode`, a `/Metadata` stream that cannot be decoded), and objects the validator used to repair as it read them, such as an XObject with no `/Subtype`, are shown as the file writes them. Encrypted and unparseable files are refused as before
- Text strings (Info entries, embedded file names and descriptions, signature Name, Reason, Location and ContactInfo, structure `/Alt`, `/ActualText` and `/Lang`, string values in the tree and the diff) are decoded as PDFDocEncoding, so bytes 0x80-0xFF show the characters the PDF specification gives them (0x80 is a bullet, 0x92 a trade mark sign) and a code PDFDocEncoding leaves undefined shows as U+FFFD. A UTF-16 string with an odd byte count shows its bytes as hex, and a 0x5C byte in a hex string is kept
- Decoded content streams, XMP packets, ToUnicode CMaps, font programs and the streams `validate` reads are capped at 512 MiB, pdfcpu's default decode limit
- A FlateDecode stream whose Adler-32 checksum is wrong still decodes, as before, and so do the objects of an object stream with such a checksum. A file whose cross-reference stream has such a checksum still opens, with the objects it indexes, and now also when that stream uses a PNG predictor, which failed before. An image whose own data has a broken checksum renders, but an image whose `/SMask` has one shows a decode error instead of a preview

### Fixed

- Windows and Linux: Help > About UniDoc PDF Debugger opens the About dialog, which until now could only be reached from the macOS app menu
- Linux: the startup splash shows its icon and version instead of blinking up as an empty window. It now appears once its page has loaded, and the main window waits for it, for 2 seconds at most and never past the splash's 30-second timeout
- Linux: the app shows its own name and icon in the dock and in notifications instead of a gear icon and `org.wails.unidoc_pdf_debugger`, because its application id (`com.unidoc.unidoc-pdf-debugger`) now matches the desktop entry
- Saving an embedded file close to the 50 MB extraction limit no longer fails with a transport error. The app reads, asks where to save and writes the file on the backend, so the bytes no longer travel to the window and back. The suggested file name is the embedded name's last path element, with each character Windows does not allow in a file name (`:` included) turned into `_`, Unicode direction controls such as the right-to-left override and the line and paragraph separators turned into `_` as well, and a leading `_` on a Windows device name such as `NUL.txt`, so a name such as `../../x.sh`, `C:x.bat` or `a.pdf:stream` cannot point the Save dialog outside the folder it shows
- Windows file properties show the version details: `info.json` now keys them under en-US (`0409`) instead of language neutral
- The detail panel keeps each document's tab. Switching to another document and back returns to the tab you left (XREF, Metadata, Signatures and so on) instead of Object. Diff is the exception: its comparison is not kept across a switch, so it comes back on Object. A newly opened or reloaded document still starts on Object
- Signatures whose CMS is BER-encoded with indefinite lengths, as DocuSign writes them, now decompose: signer, certificate chain and algorithms are listed instead of `CMS parse failed: asn1: syntax error: indefinite length found (not DER)`. `dump signatures` and the Signatures panel show the encoding as `CMS encoding: DER` or `BER (normalized to DER for parsing)`, and `--json` gains a `cmsEncoding` key (`DER`, `BER`, or empty when the payload did not decode). The normalized copy is used only for parsing; the /Contents bytes are left as they are in the file
- Signature field names, Name, Reason, Location, ContactInfo and signing time written as hex strings (`/T <454E56...>`) are decoded in `dump signatures` and the Signatures panel instead of shown as hex digits. UTF-16 hex strings decode too
- The Signatures panel no longer cuts a signer or issuer name at an escaped comma: `CN=DocuSign\, Inc.` shows as `DocuSign, Inc.`, not `DocuSign\`. The expanded certificate chain shows names without backslash escapes, separated by `, `, with a value that contains a comma in quotes (`O="Entrust, Inc."`)
- An image whose `/SMask` refers to a missing, free or `null` object renders without a soft mask instead of failing `dump image` and the image preview with `internal error: runtime error: invalid memory address or nil pointer dereference`. The image's `/SMask` entry is still shown as written
- A signature that cannot be decomposed, or whose ByteRange coverage cannot be checked, now shows a red notice at the top of its card (`Could not decompose this signature: ...`) instead of a gray row at the bottom, and the Signatures tab gets a red dot. Non-zero bytes after the CMS with no error give the tab an amber dot. When the signatures fail to load, the Signatures tab is shown with a red dot and the error instead of being hidden

### Removed

- `dump plaintext`, deprecated in 0.5.0, is gone; use `dump bytes`. The old spelling now fails as an unknown resource with exit 1
- The unused browser-driven E2E suite under `tests/e2e/`, its fixtures under `tests/support/` and its config; `tests/gui-mcp` covers the desktop flows it was meant for

## [0.5.0] - 2026-10-14

Left-rail navigators for structure, pages and images, an image preview, update notices in the app and the CLI, and a CLI that says what it checked and rejects invocations it would have misread. Moves the app runtime to Wails v3 beta.

### Added

- A Close diff button in the Diff panel, in the toolbar and while a diff is computing or has failed. It returns the panel to "Compare with another PDF..." and moves focus there, so a document can be compared against a different file without switching away first. Rows in the right-hand diff pane are now clickable: a click selects that path in both panes. Each diff pane is a single tab stop; Up/Down, Home and End move the selection, Enter or Space selects, and Right/Left expand and collapse a row in the left pane. Any change of selection, by click, key or Prev/Next change, scrolls both panes to the selected row
- A Pages navigator on a new left rail. The rail sits at the window's left edge with labelled Structure and Pages items (Cmd/Ctrl+1 and Cmd/Ctrl+2, arrow keys, Home/End); clicking the active item collapses the left panel and clicking it again brings it back at its stored width. Pages lists every page as `1: Page [3 0 R]`, in document order: a row is the `/Page` dictionary and expands to its entries, and selecting it drives the object source and detail panels exactly as a tree click does. Right-click offers "Show node in tree". A jump field at the top takes a page number, and the header says when the page tree's leaf count disagrees with the root `/Count`
- An Images navigator, the third item on the left rail (Cmd/Ctrl+3). It lists every image XObject referenced from page resources once per object, however many pages use it: reference, size, filters, colour space, how many pages use it, and text badges for `mask`, `SMask`, a non-default `Decode`, `APP14 t=N` and dictionary warnings. Rows expand to the pages that use the image, and "By page" switches to a per-page grouping that shows the resource path (`Fm1 > Im0`) for each use. Clicking a row opens the existing image preview; right-click offers "Show node in tree". The list is built from the dictionaries alone, so no image is decoded to show it. Inline images (`BI`/`ID`/`EI`) are not listed
- `dump images [--json] <file>` prints the same image index: one row per image object with its pages, flags and estimated decoded size. Each problem gets a row naming the pages it affected and the command still exits 0: an unreadable resources dictionary, entry or form, or a Form XObject nested deeper than 32, which is skipped while the walk carries on. Only the entry budget and the image-use limit stop the walk, and their row names the pages left unwalked
- `dump pages [--json] <file>` prints the page index the Pages navigator uses: page number, `/Page` reference, MediaBox, `/Rotate`, which of `/Resources`, `/MediaBox`, `/CropBox` and `/Rotate` were inherited, the `/Annots` count and the summed `/Length` of the content streams. A malformed page tree yields rows with an error rather than a failed command, and a leaf count that disagrees with `/Count` draws a JSON warning on stderr with exit 0
- The CLI now says when a newer release exists: a small ASCII box at the end of stderr on every interactive run while a newer release is known. It only appears when stdout and stderr are both terminals, and never under `CI`, `--json`, the other machine formats, or when `PDFDEBUG_NO_UPDATE_CHECK` or `NO_UPDATE_NOTIFIER` is set; it never changes an exit code. In a terminal `--version` checks live and says whether an update is available, the build is current, or the check failed; piped, redirected or under `CI` it prints only the version line and makes no request. The answer comes from a per-user cache directory (`pdfdebug/` under the platform cache directory) where the CLI and the desktop app each keep their own record, `updatecheck-cli.json` and `updatecheck-app.json`, so either works alone. The CLI also reads the app's record, so opening the app keeps the CLI current for 24 hours; the app's launch check skips the network only when its own check succeeded in the last 24 hours and found nothing newer, and "Check for Updates..." still goes live. An ordinary command only refreshes a stale cache in an interactive session, with one request bounded at 1.5 seconds
- Image sample interpretation: `dump image` and the GUI Image Metadata panel now report the `/Decode` array, `/ImageMask`, the image `/SMask` reference and the Adobe APP14 transform, plus one verdict joining the array and the marker into a single answer about whether the samples are read inverted. The two switches live in different layers - `/Decode` in the PDF, the Adobe record inside the JPEG - and the outcome depends on the combination, which is why there is one verdict rather than two rows. An Adobe APP14 CMYK JPEG stores its channels inverted and poppler and mupdf do not undo that in the codec, so on a four-component stream a present record with no `/Decode` reads as inverted and `/Decode [1 0 1 0 1 0 1 0]` is what compensates. The marker question is a four-component one, so below four components the verdict comes from `/Decode` alone. The marker outcome is reported either way - `absent`, `unparseable` and `not-examined` get a row of their own, not only `present` with its transform - and the marker walk reads no pixel: it hops segment to segment and stops at the Adobe record, or at SOS when there is none. `dump image` also prints the stored and decoded sizes it already knew and had been dropping
- The object tree now shows what a dictionary entry says, not just its type: `dump tree` rows read `RowSpan number = 2`, `--json` gains an additive `value` key on every scalar leaf, array elements included, and the GUI tree row renders the value between the label and the `/Key` suffix. A `valueRaw` key carries the byte-exact stored form whenever it says something `value` does not - every hex literal, and every literal carrying a PDF escape. It is omitted only where the stored form is `value` itself or `value` wrapped in `()`, so its absence means the display form is the form on disk, not that decoding was a no-op
- Image preview: a downsampled preview crosses to the GUI while the metadata still describes the full image. An image whose decode would be expensive says so and waits for consent instead of being refused, the full-resolution image can always be saved, and a large image loads without freezing the panel and can be cancelled. The metadata shows the stored and decoded sizes, so a large decode estimate next to a small saved file reads as the compressed-versus-decoded gap it is
- An in-app update notification: a quiet badge in the title bar when a newer GitHub release exists, a changelog dialog grouped by version, and a download of the right asset for the running platform, checked against the release's `SHA256SUMS.txt` before it is kept. Help > "Check for Updates..." checks on demand, and automatic checks can be turned off. The app never installs an update itself, and untagged development builds skip the check
- Cmd/Ctrl+F find in the Object and XREF tabs, scoped to the active tab, alongside the existing Plain Text find. Looking something up across the whole document stays in the Cmd/Ctrl+K palette

### Changed

- The macOS DMG mounts with the app's own volume icon and a drag-to-Applications layout
- About opens an in-app dialog with the full version string, prerelease suffix included, and a working unidoc.io link, instead of the native macOS panel. On a clean profile the main window now opens centred
- `dump stream --page N` on a page whose `/Contents` is an array decodes every stream in it, joined with newlines, as one program. It used to decode only the first and present that as the page's content
- Document metadata (`/Info` Title, Author, Subject, Keywords, Creator, Producer) and attachment names (`/UF`, `/F`) stored as UTF-16BE now read as text in the CLI and GUI instead of hex digits

- `validate` now says which rules ran. Every run prints the profile's scope sentence and a `Rules checked (N)` block with each rule's id, spec clause, outcome (`0 found`, `N found` or `not evaluated`) and what it checks, including how far the check reaches. A clean run used to print `no structural problems found`, which on `testdata/tagged.pdf` under `pdfua-1-structural` sat next to a veraPDF UA-1 FAIL; it now reads `none of the N rules checked found a problem`, N being the number of rules the profile ran, and the scope sentence says the profile is a structural subset of PDF/UA-1 limited to its catalog-level rules, and that marked content, the structure tree's contents, alternate text, fonts and the rest of the catalog are not examined. `--json` gains two keys after `disclaimer`: `scope` and `rules` (`ruleId`, `specRef`, `severity`, `checks`, `evaluated`, `findings`); the existing keys are unchanged. An encrypted file under `pdfa-1b` lists only `no-encryption`, since the other rules never ran. `pdfdebug --help` and `pdfdebug validate --help` list each profile's rules, and the Validate tab shows the same scope and rules list, with its profiles labelled "(structural subset)". A rule that cannot read the catalog or a stream it needs now reports `not evaluated` instead of passing. Under `pdfa-1b` a file whose page content stream or form XObject cannot be decoded therefore exits 1, with `output-intent` not evaluated, where it used to exit 0, and the plain-text output says why after the summary line; `pdfdebug --help` and the CLI guide now list this as a cause of exit 1. All other exit codes are unchanged
- The left rail now remembers its destination per document tab: picking Images on one tab leaves the other tabs on their own panel, and switching tabs brings back each tab's panel. New tabs start on Structure; collapsing the left panel still applies to all tabs
- Opening a file that is already open in a tab now reloads it into that tab instead of only switching to it. The tab keeps its place and its left-rail panel; the tree, selection, Back/Forward history and panel state reset to the file as it is on disk
- Image warnings use one wording everywhere, named after the PDF key: `Width metadata: ...`, `BitsPerComponent metadata: ...`, `ImageMask metadata: ...`, `ColorSpace metadata: ...`. The `warning` field of `dump image --json`, the Image Metadata panel, the Images rows and `dump images` all read the same, and the BitsPerComponent warning comes before the ImageMask one
- The selected row, the hovered row and the diff status colours are now clearly different. Every list uses one selected style - a light blue fill with a 2px blue bar on the left - in the Structure tree, Pages, Diff (both panes), Embedded Data and the command palette, and hovering a row is always grey, so a hovered row no longer looks selected in Diff and Embedded Data. Grey, value-type and error text inside a selected row is darkened to stay readable on the fill. Hovering a file tab now shows a visible fill with a darker label and keeps the divider between tabs. Diff text (added, removed, changed, unchanged, value summaries and the detail labels) uses its own colours, each at least 4.5:1 on every background it sits on; the app-wide success, error and warning colours are unchanged
- Cmd/Ctrl+G and Navigate > Go to Page now open the Pages navigator and focus its jump field instead of opening a modal; the Go to Page dialog is gone. The jump lands on the `/Page` object rather than its first content stream
- "Check for Updates..." no longer offers a release whose tag carries a prerelease suffix (such as `v1.3.0-rc.1`) when GitHub's prerelease flag was left unset; only stable releases count as updates, the same rule the update cache uses.
- `dump image` no longer stops at the error row. A stream that failed to decode still has a dictionary behind it, and the block now follows the error; a four-component JPEG with no Adobe APP14 is refused by the decoder outright, so that was the one shape whose fields were hidden behind the very error it produces. A node that is not an image XObject still prints its reference and the error alone
- `dump plaintext` is now `dump bytes`, which is what it has always emitted - the document's raw bytes, not the text on its pages; for page prose use `pdftotext`. The old spelling still works, writes a one-line deprecation notice to stderr so piped stdout stays clean, and is removed in 0.6.0
- Every command now rejects a positional argument it was not expecting, with the usage line and a usage exit, instead of dropping it. Go's flag package stops parsing at the first non-flag argument, so a flag written after the file arrives as a spare positional: `dump tree file.pdf --json` used to print the plain-text tree with exit 0 while the caller waited for JSON. Each `dump` subcommand takes exactly one file and exits 1; `validate` takes one and `diff` takes two, both exiting 2 to match their operational-error code. An operand that is present but empty, `dump tree ""`, names no file and draws the same usage error rather than a "file not found". On every command the shape check runs ahead of every flag-value check, so an invocation wrong in both ways is reported as the shape error: `dump page file.pdf --info 1` draws the usage line instead of complaining about a selector the parser never saw, and so does `dump tree --page 0 file.pdf --json`. Write flags before the file
- PDF text strings render decoded (ISO 32000-1 7.9.2.2) on every display surface - `dump tree`, `dump object`, `diff` and their GUI counterparts - so a UTF-16BE `/Alt` reads as text. `dump object` no longer prints string delimiters: `/Lang: (en-US)` becomes `/Lang: en-US`. Signature `/Contents` and `/Cert` and filespec `/Params /CheckSum` are carved out and summarized as `<binary, N bytes>`; their bytes stay available through `dump source` and the `raw` field of `dump object --json`. `dump source` output is unchanged
- Plain-text scalar values are capped at 80 runes with a `[truncated: N of M]` marker, and control characters are escaped so one node is always exactly one output line. `--json` carries the full, unescaped value
- Wails v3 alpha2.117 -> beta.18 and `@wailsio/runtime` alpha.79 -> beta.18, both pinned exact with no range specifier (library and runtime at the same patch). Moves onto the supported beta release channel; the `alpha2` line is no longer advertised in the Go module proxy. The bump itself leaves the bound API surface unchanged. The three per-release version-floor test suites are collapsed into one current-state contract at `tests/wails-version-contract/`
- The CLI guide (`docs/cli-usage.md`) is reorganized around what people come to it for. It opens with a contents list and four common tasks (why a PDF fails PDF/UA, comparing two versions of a file, pulling out one image or stream, using `validate` in CI), then a one-screen command table whose descriptions link to six topic pages under `docs/cli/` (structure, pages and content, images and fonts, document data, validate and diff, scripting). Every command has its own reference subsection on one of those pages, including the `dump image` sample-interpretation fields the guide had not covered. The scripting page holds the exit codes for `dump`, `validate` and `diff` with a CI script that fails on findings and on exit 2, a machine-output section that says what is JSON on stdout and stderr and what is not, and the update notice, which now opens with its opt-outs. The README's build prerequisites now match the Go 1.27 and Wails v3 beta.18 pins, its overview and GUI description match the current layout with the left rail, and CONTRIBUTING's toolchain table names the golangci-lint version CI installs

### Fixed

- Opening a large PDF no longer freezes the window. The XREF table was fetched and every row rendered on each open, even with another tab showing; it now loads when its tab is first shown and renders only the visible rows. The tree no longer rebuilds its node model on every render
- `diff` no longer reports two files as structurally identical when they differ below its 32-level depth limit. A node cut off at the limit is marked truncated, the summary counts those subtrees, and the GUI diff view says the comparison is incomplete instead of showing "identical"
- A small compressed stream can no longer inflate past the extraction ceiling in `dump embedded` and `dump image`: the stream is measured before anything is allocated. Filter pipelines that cannot be measured (JBIG2, four-component DCT) are refused for embedded files rather than decoded without a limit, and CCITTFax output is now measured. Three malformed shapes that used to crash or hang (a pipeline led by a filter pdfcpu stops at, predictor parameters giving a zero or absurd row width, and a RunLength run promising more bytes than remain) are refused, and one unreadable image colour space no longer ends the whole command
- `dump stream --json` and `--ops`: an operand with a leading `+` (`+5`, `+.5`) is a number rather than an operator, `--ops` no longer emits empty `{"op":""}` records for comment lines, and an inline image's data no longer keeps the `\r` from a CRLF before `EI`
- The content stream and object source views no longer hide their last characters under the macOS overlay scrollbar
- Closing the comparison document, or switching documents, while a structural diff is still computing now stops the diff. The walk held both documents' locks to the end, so the tree and detail panel of the open document stayed blocked until a large diff finished. Switching away from the Diff tab and back while a diff is computing no longer starts a second diff behind the first; the running one finishes and its result is shown
- `dump tree --page N`, `dump stream --page N` and `dump page --info N` now number pages the way `dump pages` and viewers do. A `/Type /Page` that also carries `/Kids` was unreachable (`page 1 not found`) or lost its number to its kid; it now resolves as the page. `validate` scans that page's content for device colour too. `dump tree --page` past the last page reports `page N not found` instead of `malformed PDF: pdfcpu: page not found`; `dump page --info` and `dump stream --page` keep their `page N out of range: document has M pages` check. `dump page --info` on a page whose `/MediaBox`, `/CropBox`, `/Rotate` or `/Resources` cannot be read names the attribute instead of calling the page not found, and a real-number `/Rotate` reads the same rounded value in `dump pages` as in `dump page`
- `pdfdebug --help` and each command's usage line now list the same flags, every flag the command accepts. Both now come from one synopsis per command. They were written separately and had drifted: most help lines left out `--pretty`, the `dump tree` help line had no `--page` and its usage line no `--resolve`, the `dump font` help line had no `--glyphs`, the `dump image`, `dump source`, `dump reverserefs` and `dump page` usage lines had no `--json`, and `dump object`, `dump stream` and `dump metadata` listed `--pretty` in neither place. The validate and diff exit-code headers now say `dump` exits 0, 1 or 2, with 1 for a usage error, and their exit 2 lines say usage errors exit 2 too, as they already did. No flag or exit code changed

### Refactored

- Plain-text load cancellation now rides the request context that Wails v3 injects into bound methods: the Cancel button aborts the in-flight call, cancelling the Go-side context. Removes the separate `CancelPlainText` binding and the per-load cancel machinery (bound surface 29 -> 28). No user-visible change to the Cancel behavior

## [0.4.0] - 2026-07-12

Epic 12 (desktop shell correctness) and Epic 13 (PDF structure inspection). Adds six dual-surface (CLI + GUI) inspection capabilities on a normalized CLI output contract. Bumps the Wails toolchain.

### Added

- Embedded data inspector: `dump embedded` lists attachments and associated files and extracts one file's bytes to stdout (`--ref`/`--name`); `dump metadata` reports the `/Info` dictionary and the XMP packet
- Font CMap and glyph-mapping inspection: `dump font --glyphs` prints the full per-code mapping table with health signals for missing or broken mappings
- Digital signature decomposition: `dump signatures` (CLI) and a GUI signatures view surface signer, certificate chain, and ByteRange coverage. Decompose-only: never claims a signature is trusted or valid
- Structural compliance validation: top-level `validate` command with `--profile pdfa-1b` (default) or `pdfua-1-structural`, a three-way exit status (0 clean / 1 errors found / 2 operational error), and jump-to-object in the GUI. Structural checks only, not full conformance; veraPDF remains the authoritative oracle
- Structural diff of two PDFs: top-level `diff` command (path-aligned, `--full` includes unchanged nodes) with a three-way exit status (0 identical / 1 differ / 2 error), plus a GUI side-by-side view. First two-document IPC method
- CLI usage guide at `docs/cli-usage.md`, linked from `README.md`

### Changed

- CLI output default is now human-readable plain text; `--json` opts into JSON and `--pretty` indents it. **Breaking for scripts** that relied on JSON-by-default (story 13-1)
- Wails v3 alpha.95 -> alpha2.103 (absorbs upstream fixes for a Linux WebKit idle freeze and macOS/Linux SIGSEGV on display change and assetserver shutdown)

### Fixed

- Cold-start file association: double-clicking a PDF while the app is still launching now opens it reliably instead of dropping the event (pull-model drain handshake)
- Signature `/Cert` and CMS parsing: certificates and CMS payloads whose DER encoding ends in a `0x00` byte are no longer dropped. The reader now slices to the exact ASN.1 length instead of trimming trailing zeros

## [0.3.1] - 2026-06-08

Patch on 0.3.0.

### Fixed

- macOS "Install pdfdebug Command in PATH" installs the CLI into `~/.local/bin` and adds a PATH helper, replacing the earlier non-standard install location

## [0.3.0] - 2026-06-08

Epic 10 (background plain-text load, in-view find, reliability hardening) and Epic 11 (bundled CLI, install-to-PATH, and a much wider CLI surface). Bumps the pdfcpu and Wails toolchains.

### Added

- Async Plain Text load: large documents load in the background and can be cancelled instantly
- Plain Text find bar: `Cmd/Ctrl+F` to find, `F3` to jump between matches, per-row match marks, a clear button, and a match-case toggle
- `pdfdebug` CLI bundled inside every desktop app archive (macOS, Windows, Linux)
- macOS `Install pdfdebug Command in PATH` menu item
- CLI `dump` subcommands exposing existing pdfcore views: `objects`, `source`, `reverserefs`, `xref`, `plaintext`, `font`, `image` (previously GUI-only)
- CLI `dump page --info` assembled per-page render view
- `ResolveRef` keystone with `--ops`, `--xobject`, `--ref`, and `--resolve` surfaced in the CLI
- CLI ergonomics: `pdfRef` on tree nodes, liberal `--ref` parsing, `--pretty`, and page-rooted `dump tree`

### Changed

- Spinner in the Plain Text loading card (dropped the elapsed counter)
- pdfcpu v0.12.0 -> v0.12.1
- Wails v3 alpha.85 -> alpha.95

### Fixed

- Inspector serialized per-document; runtime panics recovered at the Wails boundary; deterministic Close
- PDF parsing and data-correctness fixes
- Frontend hook and render-path correctness fixes
- UX behavior and shell wiring fixes
- Linux build passes `EXTRA_TAGS=gtk3` so generated bindings get the gtk3 tag

### Refactored

- Low-tier cleanup batch across the codebase

## [0.2.0] - 2026-05-22

54 commits since v0.1.0. Adds object navigation, font inspection, a pretty-printed content stream view, multi-PDF open/drag-drop, and a startup splash. Bumps the Go and pdfcpu toolchains.

### Added

- Find Object command palette (`Cmd+K`), `Navigate > Find Object` menu, Recent header, inline object-ref labels on tree
- Font Inspection View with font roster, embedded-font details, ToUnicode mapping, and absence explanations
- Object Source view and Referenced by section with parent labels and global paths
- XREF Table and Plain Text view tabs in DetailPanel; eager-fetch XREF metadata on document open so the `XREF (N)` label appears immediately
- Plain Text view up to 25 MiB (up from 5 MiB) with a "Load all" escape hatch banner
- Content stream `Format()` pretty-printer with structural indent rules for `BT/ET` and `BMC/BDC/EMC` blocks; Formatted/Raw toggle in the viewer
- CLI `dump stream --raw` flag emits verbatim decoded bytes (no JSON envelope)
- Go to Page command: `Navigate > Go to Page`, `Cmd/Ctrl+G` shortcut, dialog with input validation
- Startup splash window with 400ms min-display floor, 30s timeout fallback, and crossfade dismissal
- Multi-PDF drag-drop opens all dropped PDFs into tabs with progress dialog and unsupported-files warning
- Multi-PDF `Open...` dialog (parity with drag-drop) with a race-safe Cancel button
- Inline loading indicator on the empty state while a single PDF opens
- Lucide-react tree icons; `/Pages` distinguishes intermediate ("pages") and leaf ("page") nodes

### Changed

- Plain Text view: split layout, sticky gutter, content padding
- Stream view renders `FormattedLine[]` directly (drops client-side grouping and indent logic)
- Tokenizer treats `[`, `]`, `/`, `<<`, `>>` as operand delimiters, not row-flushing operators
- Tab close button uses pointer cursor and unnests via `Tabs.Trigger asChild`
- Brand wordmark switched to UniDoc blue (`#1a4fd6`) for light/dark theme readability
- Font endpoint unified; Wails error envelopes are parsed and surfaced as font roster errors
- Font preview: sticky table headers paint; ToUnicode table flexes to fill height; absence rows explain missing glyphs
- ErrorBanner drops `dark:` variants so toast contrast matches the light app shell
- Multi-file batch helper is shared between file-drop and menu `Open...`
- Source-grep guard flipped to strict mode after grandfathered tests were deleted
- Go 1.25 -> 1.26
- pdfcpu v0.11.1 -> v0.12.0
- Wails v3 alpha.74 -> alpha.85 (Go-side; npm runtime stays at alpha.79; alpha.86 was attempted but reverted due to an un-installable `go.mod` replace directive upstream)
- Vite dev server binds to IPv4 and pre-bundles lucide-react for the Wails dev WebView
- Windows `generate:syso` passes `ARCH` through (sync with Wails upstream)

### Fixed

- `safeCall` re-panics runtime errors instead of laundering them as `ErrMalformedPDF`
- Open dialog unsupported-files warning attaches to the last `document:opened` payload (immune to event ordering)
- Tree prevents multi-word label wrap (e.g. `Font: <name>`)
- Referenced by rows show parent label and global path

### Refactored

- `slices.Sort` / `slices.SortFunc` adopted over `sort.Strings` / `sort.Slice`
- `errors.AsType` and `t.Context()` adopted (Go 1.24/1.26 modernization)
- `b.Loop` in tokenizer benchmark

## [0.1.0] - 2026-05-06

Initial public release. GUI and CLI PDF debugger for macOS arm64, Windows amd64, and Linux amd64.

### Added

**PDF inspection:**
- Open PDFs via file dialog or drag-and-drop
- Tree panel with lazy-loading object navigation
- Object info panel showing properties for the selected node
- Detail panel with context-sensitive views for dictionaries, arrays, scalars, and streams
- Clickable reference navigation across cross-references
- Navigation history with back/forward buttons, shortcuts, and menu entries
- Error handling with dismissible banners and graceful degradation on malformed PDFs

**Content streams:**
- Content stream decoding (FlateDecode and other standard filters)
- Tokenizer with syntax highlighting and tooltips for ~70 PDF operators
- Formatted/Raw view mode toggle

**Multi-document:**
- Tab bar for working with several PDFs at once
- Per-tab isolated state (tree expansion, selection, navigation history)
- OS file association so double-clicking a PDF opens it in the app
- Single-instance enforcement: subsequent launches forward files to the running instance
- Panel-size and window-geometry persistence across sessions

**Images:**
- Image extraction from XObject Image streams with CMYK and TIFF handling
- Image preview in the detail panel with metadata table and CMYK warning

**CLI:**
- `pdfdebug dump tree` with `--depth` flag for recursive tree output
- `pdfdebug dump object --ref "N G R"` to query a single object
- `pdfdebug dump stream --page N` to decode a page content stream

**Application shell:**
- Native menu bar (platform-aware shortcuts: Cmd on macOS, Ctrl on Windows/Linux)
- Empty state with drag-and-drop zone
- Design system: theme tokens, typography, color scales
- Dismissible error and warning banners
- Reduced-motion support

**Distribution:**
- GitHub Actions CI on a 3-platform matrix (macOS, Windows, Linux)
- Release pipeline producing 6 archives per release (3 GUI + 3 CLI)
- `LICENSE` (Apache 2.0) and `NOTICE` bundled in every archive on every platform
- `SHA256SUMS.txt` published alongside each release

[0.6.0]: https://github.com/unidoc/pdfdebug/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/unidoc/pdfdebug/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/unidoc/pdfdebug/compare/v0.3.1...v0.4.0
[0.3.1]: https://github.com/unidoc/pdfdebug/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/unidoc/pdfdebug/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/unidoc/pdfdebug/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/unidoc/pdfdebug/releases/tag/v0.1.0
