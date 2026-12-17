# Image and font commands

The commands for image XObjects and fonts: the image index, one image's data
and sample interpretation, and a font's encoding and glyph mapping.

Back to the [CLI usage guide](../cli-usage.md).

### `dump images`

`pdfdebug dump images [--json] [--pretty] [--password[=VALUE]] <file>`

Prints one row per image XObject object, however many pages use it: its
reference, `WxH`, BitsPerComponent, colour space, filters, a FLAGS column
(`mask`, `SMask`, `Decode` for a `/Decode` that is not the colour space's
default, `APP14 t=N`; the default is `[0 1]` per component, `[0 2^bpc-1]` for
Indexed, and `[0 100]` plus the `/Range` for Lab), the decoded size the
dictionary implies, PAGES as `<count>: <pages>`, the page list capped with
`, ...`, and ANNOTS, the annotations that draw the image. Rows come in
first-use page order, then by object number.

An image counts as used on a page when it is referenced from the page's
resources, inherited ones and nested Form XObjects included, or from an
appearance stream of an annotation in the page's own `/Annots`: the `/N`, `/R`
and `/D` entries of its `/AP`, and every state when an entry is a dictionary
of appearance states. A page counts once however many routes reach the image
on it. Content streams are not read, so an image is not checked against `Do`
operators. Inline images (`BI`/`ID`/`EI`) are not listed. No image is decoded.

ANNOTS is `-` for an image no annotation draws, and otherwise
`<count>: <owner>, <owner>`, capped at 16 owners with `, ...`. One owner is one
annotation, appearance and state on one page, printed as
`<ref> <Subtype> [<field name>] /<appearance>[/<state>] p<page>`, for example
`7 0 R Widget Signature1 /N p1` or `12 0 R Widget Group.Check /N/Off p2`. The
field name is the widget's fully qualified name, its `/T` and each `/Parent`'s
joined with `.`, cut to 1,024 bytes and ending in `...` when longer; other
subtypes have none. The subtype and the state are cut the same way. A direct annotation dictionary
prints `direct` for the reference. The plain cell is cut at 120 bytes: owners
that do not fit become `, ...`, and a first owner longer than that is cut and
ends in `...`; `--json` keeps every listed owner whole. `--json` adds `annotationCount` and
`annotations` to each entry, with `objNum`, `gen`, `nodeId`, `subtype`,
`fieldName`, `appearance`, `state`, `pageNum` and `pageNodeId` per owner.

An appearance stream is walked as a Form XObject: its `/Subtype` is not
checked, and it counts as one form level for the nesting cap below. The walk
does not read `/AS` (the current state), the `/F` hidden and no-view flags,
`/MK` icons, or annotations that no page's `/Annots` lists.

A row with `-` for the reference reports each problem in ERROR, and the command
still exits 0. An unreadable resources dictionary, `/XObject` entry or form gets
one row naming every page it affected, and so does an unreadable `/Annots`,
annotation, `/AP` value or appearance stream. A form reached both as an
`/XObject` entry and as an appearance stream gets one row for each route, each
naming the pages that route affected. A Form XObject nested deeper than 32 is
skipped along with the forms below it, with one row naming that form and its
pages, and the walk carries on. Only the walk's budgets stop it: past 1,000,000
resource entries (each `/Annots` element, each appearance stream visit, each
entry of a state dictionary and each `/Parent` field read for a widget's name
count as one) or 4,000,000 image uses the walk ends, and that row names the
pages left unwalked. An unreadable page tree also gets a row, naming the last
page reached. A warning on a readable image, such as a rejected `/Decode`,
shows in ERROR as `warning: ...`, after the image's error when it has one.

### `dump image`

`pdfdebug dump image [--json] [--pretty] [--metadata] --ref "N G R" [--password[=VALUE]] <file>`

Prints an image XObject's dictionary fields, its stored and decoded sizes, and
how its samples are interpreted. `--json` includes the full-resolution image
as base64; `--metadata` leaves it out.

`Interpretation` is one verdict on whether the samples are read inverted. It
joins two switches that live in different layers: the `/Decode` array in the
PDF and the Adobe APP14 transform inside a JPEG. An Adobe CMYK JPEG stores its
channels inverted, so on a four-component stream a present marker with no
`/Decode` reads as inverted and `/Decode [1 0 1 0 1 0 1 0]` compensates. Below
four components the verdict comes from `/Decode` alone.

The other rows print only when they apply. `Decode` shows the array when the
dictionary sets one. `AdobeMarker` prints for every JPEG and reads `present`,
`absent`, `unparseable` or `not-examined` (DCTDecode behind another filter);
it is left out for other filters. `AdobeTransform` follows a present marker,
`SMask` names the soft-mask reference, `ImageMask` appears for a stencil mask,
and `Warning` carries a dictionary problem. Finding the marker reads no pixel:
the walk hops from segment to segment and stops at the Adobe record or at SOS.
In `--json` the same fields are `sampleInterpretation`, `decode`,
`adobeMarker`, `adobeTransform`, `smask` and `imageMask`.

When the stream fails to decode, the error row comes first and the dictionary
fields still follow it.

### `dump font`

`pdfdebug dump font [--json] [--pretty] [--glyphs] --ref "N G R" [--password[=VALUE]] <file>`

Shows a font's encoding, CMap and glyph mapping with health signals for missing
or broken mappings. `--glyphs` prints the full per-code mapping table.
