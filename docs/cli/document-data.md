# Document data commands

The commands for what a document carries besides its pages: attachments,
metadata, encryption and signatures.

Back to the [CLI usage guide](../cli-usage.md).

### `dump embedded`

`pdfdebug dump embedded [--json] [--ref "N G R" | --name NAME] [--password[=VALUE]] <file>`

Lists attachments and associated files with their name, relationship, MIME
type, size and references. `--ref` or `--name` writes one file's raw bytes to
stdout instead; `--name` fails when no file, or more than one, has that name,
or the one that does has no `/EmbeddedFile` stream.

### `dump metadata`

`pdfdebug dump metadata [--json] [--pretty] [--password[=VALUE]] <file>`

Prints the `/Info` dictionary fields and the XMP packet.

### `dump encryption`

`pdfdebug dump encryption [--json] [--pretty] [--password[=VALUE]] <file>`

Prints the `/Encrypt` dictionary as written, the `/P` permissions decoded and
how the file was opened, so a file written with UniPDF can be checked without
`qpdf --show-encryption`. An unencrypted file prints `not encrypted`, or
`{"encrypted":false}` with `--json`, and exits 0.

The file is opened as on every other command. When it needs a password and
none opens it, the command exits 2 with the usual error object
(`password required`, `wrong password`, or `unsupported security handler`
with `detail`) and prints nothing about the dictionary. A trailer whose
`/Encrypt` is a direct dictionary instead of a reference also exits 2 with
`unsupported security handler`: pdfcpu opens such a file without decrypting
it, so its strings and streams are still encrypted.

For `--password=userpw` on an AES-256 R6 file:

```
Encrypted:                            yes
Object:                               5 0 R
Filter:                               Standard
V:                                    5
R:                                    6
Length:                               256
Crypt filters:
  StdCF:                              CFM AESV3, AuthEvent DocOpen, Length 32
StmF:                                 StdCF
StrF:                                 StdCF
Stream method:                        AESV3
String method:                        AESV3
File method:                          AESV3
EncryptMetadata:                      true
P:                                    -4 (0xFFFFFFFC)
Permissions:
  print (bit 3):                      allowed
  modify (bit 4):                     allowed
  copy (bit 5):                       allowed
  annotate (bit 6):                   allowed
  fill forms (bit 9):                 allowed
  extract for accessibility (bit 10): allowed
  assemble (bit 11):                  allowed
  high-quality print (bits 3, 12):    allowed
Authenticated as:                     user password
```

Rows for entries the dictionary does not have (SubFilter, Length, crypt
filters, StmF, StrF, EFF) are left out. `--json` fields:

- `encrypted`; then, on an encrypted file only, `object` (the `N G R` of
  `/Encrypt`), `filter`, `subFilter`, `v`, `r`, `length` (bits, absent when the
  dictionary has none), `cryptFilters` (one `{name, cfm, authEvent, length}`
  per `/CF` entry, sorted by name), `stmF`, `strF`, `eff`.
- `streamMethod`, `stringMethod`, `fileMethod`: `RC4` for V 1-3. From V4 on,
  the `/CFM` of the crypt filter `/StmF`, `/StrF` and `/EFF` name, with `V2`
  shown as `RC4`, an absent `/CFM` as `None` and an absent or `Identity` name
  as `Identity`; an absent `/EFF` uses `/StmF`. A name with no `/CF` entry
  shows as `unknown filter <name>`, and a `/StmF`, `/StrF`, `/EFF` or `/CFM`
  that is not a name, or whose reference points at no object, as `unknown`.
- `encryptMetadata`: `/EncryptMetadata`, `true` when absent.
- `p`: `/P` as a signed 32-bit integer (a value written unsigned is folded),
  and `permissions`: `print`, `modify`, `copy`, `annotate`, `fillForms`,
  `extractForAccessibility`, `assemble`, `printHighQuality`, decoded with
  the rules below. Bits are numbered from 1, as in ISO 32000-1 Table 22.
- `authenticatedAs`: `user` or `owner`, the password that opened the file.
- `emptyPassword`: `true` when that password was the empty one, for example
  a file whose owner password is empty opened with no `--password`.
- `warning`: present only when an entry could not be read: it has the wrong
  type, or its reference points at no object.

No password is ever printed, and neither are `/O`, `/U`, `/OE`, `/UE`, `/Perms`
or the `/ID`; `dump object --ref` on the `/Encrypt` object shows those.

| Permission | R2 | R3 and later |
| --- | --- | --- |
| `print` | bit 3 | bit 3 |
| `modify` | bit 4 | bit 4 |
| `copy` | bit 5 | bit 5 |
| `annotate` | bit 6 | bit 6 |
| `fillForms` | bit 6 | bit 9 |
| `extractForAccessibility` | bit 5 | bit 10 |
| `assemble` | bit 4 | bit 11 |
| `printHighQuality` | bit 3 | bits 3 and 12 |

These are qpdf's rules, and the plain-text labels name the bits for the
file's revision. Bit 10 is reported as written, although PDF 2.0 tells readers
to ignore it. Permissions are reported, never enforced.

The app shows the same rows in an Encryption section at the top of the
Metadata tab.

### `dump signatures`

`pdfdebug dump signatures [--json] [--pretty] [--export-cms FILE] [--export-certs DIR] [--field NAME] [--password[=VALUE]] <file>`

Decomposes each signature field: signer, certificate chain and ByteRange
coverage. It never says whether a signature is trusted or valid. BER-encoded
signatures (for example DocuSign's) are decoded too. Each CMS signature gets a
`CMS encoding: DER` or `CMS encoding: BER (normalized to DER for parsing)` line;
the line is absent for non-CMS SubFilters (`adbe.x509.rsa_sha1`) and when the
payload did not decode. `--json` carries this as `cmsEncoding` (`DER`, `BER`,
or empty).
Zero padding after the CMS in /Contents is expected and not mentioned.
Non-zero bytes after it get a `Trailing bytes:` line right after
`CMS encoding:`, for example
`Trailing bytes: 4 bytes after the CMS at offset 2028 contain non-zero data`;
`--json` carries them as `cmsTrailingBytes` (`offset`, `count`) and the
Signatures panel shows the same text in a "Trailing bytes" row. Bytes after
the SignedData inside the ContentInfo get a `Note:` line with the byte count.
Either way the signature still decomposes. A CMS nested more than 64 levels
deep is not decomposed.

Each certificate in the chain gets five rows under its `cert N:` line:
`Key usage` (RFC 5280 bit names such as `digitalSignature, nonRepudiation`),
`Ext key usage` (`emailProtection (1.3.6.1.5.5.7.3.4)`, or the bare OID when
it has no well-known name), `CRL DP`, `OCSP` and `CA Issuers`. A row reads
`absent` when the certificate has no such extension, and `present, no URI`
(or `present, no bits set` for key usage) when the extension is there but has
nothing to list, such as a CRL distribution point given only as a directory
name. In `--json` each certificate, and `signer`, carries `keyUsage`,
`extKeyUsage` (`[{"oid": ..., "name": ...}]`, `name` empty for an unknown OID),
`crlDistributionPoints`, `ocspServers` and `caIssuers`: `null` when the
extension is absent, `[]` when it is present and empty. The URLs are printed
as found; pdfdebug never fetches a CRL, an OCSP response or an issuer
certificate. Only URI names are listed, and in a CRL distribution point the
list stops at the first name that is not a URI. The Signatures panel shows the
same rows in the expanded certificate chain.

Every field, signed or not, starts with a `Field ref:` line giving the field
object's ref (`7 0 R`, or `(direct)` for a field written inline), and a
`Repeated ref:` line for each ref that is listed more than once in one array,
for example `Repeated ref: 7 0 R appears 2 times in /AcroForm /Fields`. The
arrays counted are the top-level `/AcroForm /Fields`, the parent field's
`/Kids`, the field's own `/Kids` (for its widgets) and each page's `/Annots`
(`/Annots of page 3`, numbered as `dump pages` numbers pages). A `/Annots`
array shared by several pages, either one indirect array or one page object
listed more than once in the page tree, is reported once at its first page as
`/Annots of page 3 (shared by 40 pages)`. In the same way an indirect `/Kids`
array shared by several parent fields is reported once, at its first parent,
as `/Kids of 5 0 R (shared by 3 fields)`. Only listed signature fields and
their widgets are counted, and only repeats inside one array: a field listed
twice is still one entry. A field lists at most 32 repeats; the rest are
counted in one `Repeated ref: 12 more not listed` line. In `--json` these are
`fieldRef` (always present, `""` for a direct field), `repeatedRefs`
(`[{"ref": "7 0 R", "in": "/AcroForm /Fields", "count": 2}]`, absent when
nothing repeats) and `repeatedRefsOmitted` (absent when nothing was left
out). The Signatures panel shows the same rows, the repeats in amber, and
marks the tab.

For CMS and `adbe.x509.rsa_sha1` signatures, `/Contents length:` is the
decoded `/Contents` size, padding included (`contentsLength` in `--json`). CMS
signatures also get `CMS declared length:`, the header plus the length the
first element declares (`cmsDeclaredLength`), read before the CMS is parsed,
so it is there when the parse fails. It is absent for a BER token with an
indefinite top-level length, for a header that does not read and for a
`/Contents` whose first element is not a SEQUENCE (`0x30`), such as one of
only padding. When the
declared length is larger than `/Contents`, a note says
`CMS declares 4562 bytes but /Contents holds 4096; the CMS is cut short`,
which is what a timestamp token truncated to its reserved space looks like.

For `adbe.x509.rsa_sha1`, `/Cert` may be one string or an array of strings.
`/Cert[0]` is the signer (ISO 32000-1 Table 252); when it does not read, the
signer is `(not identified)` with the note
`signer certificate /Cert[0] not read`, and the certificates that did read are
still listed. Each array element that does not read gets a
`/Cert[i] not read: <reason>` note (at most 16, then a count). Only the
first 32 array elements are read and listed; a longer array gets the note
`/Cert has N elements; only the first 32 were read`. The
`Digest algorithm:` of an rsa_sha1 signature comes from the PKCS#1 DigestInfo:
`/Contents` (a DER OCTET STRING, then zero padding) is decoded with the
`/Cert[0]` public key and the DigestInfo algorithm OID is shown, or the
dotted OID when it has no name. Only the algorithm is read; the recovered
digest is not shown or compared with anything. When it cannot be read, a note
starting `digest algorithm not read:` says why (the key is not RSA, the
modulus is over 16384 bits or the exponent over 2^31-1, the signature length
does not match the modulus, the padding is not a PKCS#1 v1.5 type 1 block, the
DigestInfo algorithm parameters are neither NULL nor absent, and so on). At
most 256 decodes per document run the RSA exponentiation; a decode refused
before it (a `/Contents` that is not an OCTET STRING, a key that is not RSA,
a length mismatch) does not count. Fields sharing a `/Cert[0]` and
`/Contents` pair reuse its result, and each field past the limit gets
`digest algorithm not read: the limit of 256 rsa_sha1 decodes per document was reached`. When
non-zero bytes follow the OCTET STRING, a note such as
`4 bytes after the PKCS#1 signature at /Contents offset 260 contain non-zero data`
gives the offset of the first byte after it and the count from there through
the last non-zero byte, the same rule as `Trailing bytes:` for CMS.

An `ETSI.RFC3161` document timestamp shows its CMS digest as
`SignerInfo digest:` instead of `Digest algorithm:`, because that is the
TSA's own SignerInfo digest and often differs from the hash that was
timestamped. The TSTInfo inside the token adds `Imprint algorithm:` (the
messageImprint hash), `Timestamp time:` (genTime, as RFC 3339 UTC with the
raw value after it, or the raw value alone when it does not parse) and `TSA:`
(the tsa name when the token has one: a DN, or `email:`, `dns:` or `uri:` plus
the value). In `--json`, `digestAlgorithm` keeps its meaning and `timestamp`
carries `messageImprintAlgorithm`, `genTimeRaw`, `genTime` and `tsa` (omitted
when absent). `genTimeRaw` is the GeneralizedTime as written. `genTime` is the
same instant in RFC 3339 UTC, with any fraction of a second written with `.`
and without trailing zeros, so for a DER genTime it has the raw digits
(`20261026081530.5Z` gives `2026-10-26T08:15:30.5Z`); it is `""` when the raw
value does not parse. A genTime that parses but is not in the DER form RFC 3161
requires (a `,` fraction, or trailing zeros as in `20240102150405.120Z`) keeps
`genTime` and gets the note
`genTime is not in DER form (YYYYMMDDHHMMSS, an optional '.' fraction without trailing zeros, then Z)`.
A fraction longer than 9 digits is cut to nanoseconds in `genTime`, with the
note `genTime fraction has 10 digits; genTime is cut to nanoseconds (9 digits)`.
An encapsulated content that is not TSTInfo, a detached TSTInfo
and a TSTInfo that does not parse as DER give a note instead.
`openssl ts -reply -token_in -in tok.der -token_out -text` on a token written
with `--export-cms tok.der` prints the same facts.

`--export-cms FILE` writes the signature's CMS to FILE: the decoded
`/Contents` bytes from the start through the end of the CMS element, in the
encoding found, so a BER signature stays BER. The zero padding after the
element is not written, and neither are non-zero trailing bytes (those are
reported as `Trailing bytes:`). When no complete element can be read from
`/Contents`, every decoded byte is written, padding included, and stderr gets
a JSON warning such as
`{"warning":"Sig1: CMS element could not be delimited (...); wrote all 3072 /Contents bytes including padding"}`;
the exit code is still 0. Read the file with
`openssl cms -cmsout -print -inform DER -in sig.p7s` or
`openssl asn1parse -inform DER -i -in sig.p7s`. A document with more than one
CMS signature needs `--field`. An `adbe.x509.rsa_sha1` signature has no CMS
to export.

`--export-certs DIR` writes every certificate of every signed field as DER, one
file each, named `sig<N>-cert<M>.der`: N is the field's position in the
listing (unsigned fields count) and M the certificate's position in its
`certificates` list. `openssl x509 -inform DER -in sig1-cert2.der -noout -text`
reads them. For a CMS signature the bytes are the certificate as parsed, which
is the embedded certificate except for one that was itself BER-encoded, which
is written in its DER form. An `adbe.x509.rsa_sha1` signature gives its
`/Cert` certificates. DIR is created when missing; files of the same name are
overwritten and other files are left alone.

`--field NAME` picks one signature field for either export by its fully
qualified name (`fieldName` in `--json`). An unknown name, a name shared by
several fields and an unsigned field are errors, and a field with an empty
name cannot be picked. `--field` without an export flag, or with an empty
name, is a usage error.

Both export flags can be given together, and FILE can sit inside DIR. Every
selection is checked before any file is written. Then DIR is created, and
every path is checked: an export that would overwrite the input PDF, or a
`--export-cms` FILE that is DIR itself or one of the `--export-certs` files,
is an error. A directory reached through a link counts as the
directory it points to, and when neither file exists yet, names in the same
directory that differ only in case count as the same file. Then the CMS is
written, then the certificates. stdout is exactly what the command prints
without the export flags. A selection or write failure exits 2 with nothing on stdout; files
already written by that run stay.
