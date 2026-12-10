package pdfcore

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/image/draw"
	pdfcpu_render "github.com/pdfcpu/pdfcpu/pkg/pdfcpu"
	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// Image limits (maxImageBytes, maxImageDecodeBytes, maxThumbnailEdge,
// jpegThumbnailQuality, ...) and the imageKind* discriminators are defined in
// imagelimits.go.

// GetImageData extracts an image from the given XObject Image node and returns
// its metadata plus a base64-encoded DOWNSAMPLED preview. The full-resolution
// bytes never cross the IPC boundary: the pixels in Base64 are bounded by
// maxThumbnailEdge while every metadata field keeps reporting the real image.
// Kind discriminates the outcome for the frontend. ctx cancels the decode when
// the caller navigates away or the document closes (coarse: checked at
// checkpoints, since pdfcpu's decode is not itself interruptible).
func (ins *Inspector) GetImageData(ctx context.Context, tabID, nodeID string) (*ImageData, error) {
	result, fullBytes, format, err := ins.renderImage(ctx, tabID, nodeID)
	if err != nil {
		return nil, err
	}
	if result.Error != "" || fullBytes == nil {
		return result, nil
	}
	b64, mime, tw, th, terr := makeThumbnail(fullBytes, format)
	if terr != nil {
		result.Error = fmt.Sprintf("failed to build image preview: %v", terr)
		return result, nil
	}
	result.Base64 = b64
	result.MimeType = mime
	result.ThumbWidth = tw
	result.ThumbHeight = th
	result.Kind = imageKindOK
	return result, nil
}

// GetImageBytes renders the FULL-resolution image for the given node and returns
// the encoded bytes plus a file extension. The backend-direct save path uses it
// so the full-resolution bytes never round-trip through the frontend. The
// geometry decode ceiling governs the render exactly as it does for the preview.
func (ins *Inspector) GetImageBytes(tabID, nodeID string) ([]byte, string, error) {
	// The save path is a deliberate user action and is not cancelled mid-render.
	result, fullBytes, format, err := ins.renderImage(context.Background(), tabID, nodeID)
	if err != nil {
		return nil, "", err
	}
	if result.Error != "" {
		return nil, "", errors.New(result.Error)
	}
	if len(fullBytes) == 0 {
		return nil, "", errors.New("no image data")
	}
	return fullBytes, imageExtForFormat(format), nil
}

// renderImage resolves an image XObject, applies the geometry decode ceiling,
// and renders it to full-resolution encoded bytes. On any per-image problem it
// returns a *ImageData carrying Error and Kind (and nil bytes); on success it
// returns the metadata result together with the full-resolution bytes and the
// pdfcpu format string ("jpg"/"png"). Callers turn those bytes into either a
// preview (GetImageData) or a saved file (GetImageBytes).
func (ins *Inspector) renderImage(ctx context.Context, tabID, nodeID string) (*ImageData, []byte, string, error) {
	if nodeID == "" {
		return nil, nil, "", fmt.Errorf("%w: empty node ID", ErrDocumentNotFound)
	}

	if strings.HasPrefix(nodeID, "error:") {
		return &ImageData{
			NodeID: nodeID,
			Kind:   imageKindError,
			Error:  "cannot extract image for error node",
		}, nil, "", nil
	}

	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, nil, "", err
	}

	// Cancel when the caller navigates away (ctx) or the document closes
	// (doc.closeCtx), whichever fires first. pdfcpu's decode is synchronous and
	// not context-aware, so ctx is checked only at the coarse checkpoints below:
	// a decode already inside RenderImage runs to that call's completion.
	renderCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(doc.closeCtx, cancel)
	defer stop()
	if err := renderCtx.Err(); err != nil {
		return nil, nil, "", err
	}

	// Serialize pdfcpu access. Image extraction dereferences indirect refs
	// (Subtype, Filter, ColorSpace) and reads pdfcpu's XRefTable.
	doc.pdfMu.Lock()
	defer doc.pdfMu.Unlock()

	if err := renderCtx.Err(); err != nil {
		return nil, nil, "", err
	}

	var obj pdfcpu_types.Object
	err = safeCall(func() error {
		var e error
		obj, e = resolveNodeObject(doc, nodeID)
		return e
	})
	if err != nil {
		return nil, nil, "", wrapPDFError(err)
	}

	// Must be a StreamDict (not ObjectStreamDict, XRefStreamDict, Dict, etc.)
	sd, ok := obj.(pdfcpu_types.StreamDict)
	if !ok {
		return &ImageData{
			NodeID: nodeID,
			Kind:   imageKindError,
			Error:  "not an image XObject",
		}, nil, "", nil
	}

	// Verify Subtype == Image
	subtypeObj, found := sd.Find("Subtype")
	if !found {
		return &ImageData{
			NodeID: nodeID,
			Kind:   imageKindError,
			Error:  "not an image XObject",
		}, nil, "", nil
	}
	subtypeName, ok := subtypeObj.(pdfcpu_types.Name)
	if !ok || string(subtypeName) != "Image" {
		actual := subtypeText(subtypeObj)
		if ok {
			actual = nameText(string(subtypeName))
		}
		return &ImageData{
			NodeID: nodeID,
			Kind:   imageKindError,
			Error:  fmt.Sprintf("not an image XObject (Subtype: %s)", actual),
		}, nil, "", nil
	}

	result := &ImageData{
		NodeID:    nodeID,
		ObjectRef: objectRefFromNodeID(nodeID),
		Kind:      imageKindError,
	}

	xrt := doc.PDFContext.XRefTable
	// Determine last filter for CSComponents setup. The DCT lookup runs before
	// the shared metadata read so that read reuses sd.CSComponents instead of
	// resolving the colour space a second time.
	lastFilter := ""
	if len(sd.FilterPipeline) > 0 {
		lastFilter = sd.FilterPipeline[len(sd.FilterPipeline)-1].Name
	}

	// Set CSComponents before Decode for DCT streams. The lookup answers a
	// colour space it cannot read, such as a /DeviceN whose colorant array is a
	// dangling reference, with an error; the recover guards against a shape that
	// still faults it, since safeCall re-panics a runtime error by design.
	// Either way one unreadable image stays a per-image error instead of ending
	// the request. The message is HELD rather than returned here, so the
	// sample-interpretation block below still runs for an image whose
	// dictionary was read.
	csFailure := ""
	if lastFilter == "DCTDecode" {
		err = func() (err error) {
			defer func() {
				if r := recover(); r != nil {
					err = fmt.Errorf("color space could not be resolved: %v", r)
				}
			}()
			return safeCall(func() error {
				comp, e := pdfcpu_render.ColorSpaceComponents(xrt, &sd)
				if e != nil {
					return e
				}
				sd.CSComponents = comp
				return nil
			})
		}()
		if err != nil {
			csFailure = fmt.Sprintf("failed to determine color space components: %v", err)
		}
	}

	// The dictionary reads shared with DescribeImage and the image index, each
	// under its own safeCall, so the warnings carry one wording.
	meta := readImageDictMetadata(xrt, &sd)
	result.Width = meta.width
	result.Height = meta.height
	result.BitsPerComponent = meta.bitsPerComponent
	result.ColorSpace = meta.colorSpace
	result.Warning = meta.warning
	// A stencil mask carries no /ColorSpace and one 1-bit sample per pixel; the
	// ceiling and the size estimate below size it that way.
	imageMask := meta.imageMask

	// Filter
	if sd.FilterPipeline != nil {
		names := make([]string, len(sd.FilterPipeline))
		for i, f := range sd.FilterPipeline {
			names[i] = nameText(f.Name)
		}
		result.Filter = strings.Join(names, ",")
	}

	// CMYK warning
	if result.ColorSpace == "DeviceCMYK" || strings.Contains(result.ColorSpace, "CMYK") {
		result.Warning = appendWarning(result.Warning, "Image uses CMYK color space (colors may be inaccurate)")
	}

	// The colour-component count the metadata read resolved (a negative
	// sentinel means it could not be): the size estimate and the decode
	// ceiling both need it but pick different fallbacks. A DCT lookup that
	// faulted above keeps the sentinel.
	resolvedComponents := meta.components
	if csFailure != "" {
		resolvedComponents = -1
	}

	// Sample interpretation: whether the samples are read inverted, and the two
	// switches that decide it. All of it is computed HERE, above both returns
	// below it: the colour-space failure and the decode branch. A 4-component DCT
	// stream with no Adobe APP14 is refused outright by Go's JPEG decoder, so
	// renderImage returns with result.Error set on exactly the shape this
	// reporting exists for; computed below the decode, every field would be null
	// on the one file that most needs them.
	result.ImageMask = imageMask
	result.SMask = readSMaskRef(&sd)

	// A stencil mask is one component whatever else the dictionary says.
	decodeComponents := resolvedComponents
	if imageMask {
		decodeComponents = 1
	}
	decodeArr, decodeErr := readImageDecode(xrt, &sd, decodeComponents)
	if decodeErr != nil {
		result.Warning = appendWarning(result.Warning, fmt.Sprintf("decode array metadata: %v", decodeErr))
	}
	result.Decode = decodeArr

	result.AdobeMarker, result.AdobeTransform = adobeMarkerFromStream(&sd)
	result.SampleInterpretation = sampleInterpretationVerdict(
		result.ColorSpace, imageMask, resolvedComponents, result.Decode, decodeErr != nil, result.AdobeMarker)

	// Size metadata for the frontend: the stored (encoded /Length) size and the
	// honest decoded size the declared geometry implies (0 when unknown, one
	// sample per pixel for masks and Indexed images). Computed above the
	// colour-space-failure return like the sample-interpretation block: the
	// stored length is the length of bytes already in hand and needs no component
	// count, and the decoded estimate answers 0 rather than a guess when the
	// count is the sentinel.
	result.StoredBytes = int64(len(sd.Raw))
	sizeBits := result.BitsPerComponent
	if imageMask {
		sizeBits = 1
	}
	result.DecodedBytes = estimatedDecodedBytes(result.Width, result.Height, sizeBits,
		sizeEstimateComponents(result.ColorSpace, imageMask, resolvedComponents))

	// The colour-space lookup faulted: report it now that the reads above have
	// run. The component count stayed at the sentinel, so the /Decode bound
	// widened to maxComponents and the verdict classified on /Decode alone.
	if csFailure != "" {
		result.Error = csFailure
		return result, nil, "", nil
	}

	// Decode under a ceiling derived from the geometry the dictionary declares,
	// so a compressed bitmap cannot inflate far past the size it claims before
	// it is rejected. A large image that is honest about its dimensions still
	// decodes; only a stream inflating well beyond its own declaration stops.
	if sd.FilterPipeline != nil {
		// A stencil mask is one 1-bit sample per pixel whatever the dictionary's
		// other entries say. An unresolved colour space widens to maxComponents so
		// the ceiling keeps headroom rather than pinning a large image to the floor.
		bitsPerComponent, components := result.BitsPerComponent, resolvedComponents
		if imageMask {
			bitsPerComponent, components = 1, 1
		} else if components < 0 {
			components = maxComponents
		}
		ceiling := imageDecodeCeiling(result.Width, result.Height, bitsPerComponent, components)
		if _, err := decodeBounded(&sd, ceiling, false); err != nil {
			if errors.Is(err, ErrUnsupportedPDF) {
				result.Kind = imageKindCeilingRefusal
				if est := estimatedDecodedBytes(result.Width, result.Height, bitsPerComponent, components); est > 0 && est >= ceiling {
					// Declared large and actually large: an honest image over the
					// decode limit, not a lying stream. Report the size plainly.
					result.Error = fmt.Sprintf("image too large to render: a %dx%d image decodes to about %d MB, over the %d MB limit",
						result.Width, result.Height, est/(1024*1024), ceiling/(1024*1024))
				} else {
					// Declared small, actual enormous: the stream inflates past
					// what it declares. A finding, not offered for consent.
					result.Error = fmt.Sprintf("image data too large: the stream inflates past what it declares (exceeds the %d byte ceiling for a %dx%d image)",
						ceiling, result.Width, result.Height)
				}
			} else {
				result.Error = fmt.Sprintf("failed to decode image stream: %v", err)
			}
			return result, nil, "", nil
		}
	} else {
		// No filters -- raw content is the image data.
		if sd.Content == nil {
			if sd.Raw == nil {
				result.Error = "empty image stream"
				return result, nil, "", nil
			}
			sd.Content = sd.Raw
		}
	}

	// Extract object number from nodeID for RenderImage.
	// For non-obj nodes lastPart may not be numeric; fall back to 0.
	_, _, lastPart := parseNodeID(nodeID)
	objNr, parseErr := strconv.Atoi(lastPart)
	if parseErr != nil {
		objNr = 0
	}

	// Cancellation checkpoint before the expensive render/decode.
	if err := renderCtx.Err(); err != nil {
		return nil, nil, "", err
	}

	// RenderImage
	var reader io.Reader
	var format string
	err = safeCall(func() error {
		dropNullSMask(xrt, &sd)
		var e error
		reader, format, e = pdfcpu_render.RenderImage(xrt, &sd, false, "", objNr)
		return e
	})
	if err != nil {
		// pdfcpu's render errors can print the stream dict with raw name bytes.
		result.Error = invalidBytesText(fmt.Sprintf("failed to render image: %v", err))
		return result, nil, "", nil
	}
	if reader == nil {
		result.Error = fmt.Sprintf("unsupported image format: %s", result.Filter)
		return result, nil, "", nil
	}

	// Handle format
	switch format {
	case "jpg":
		result.MimeType = "image/jpeg"
	case "png":
		result.MimeType = "image/png"
	case "jpx":
		result.Error = "unsupported image format: JPEG 2000 (JPX)"
		return result, nil, "", nil
	case "tif":
		// Guard against huge images that would OOM during decode+re-encode.
		if result.Width > 0 && result.Height > 0 &&
			int64(result.Width)*int64(result.Height) > maxImagePixels {
			result.Error = fmt.Sprintf("image too large for re-encoding (%dx%d pixels)", result.Width, result.Height)
			return result, nil, "", nil
		}
		// Re-encode TIFF to PNG for browser display
		var img image.Image
		err = safeCall(func() error {
			var e error
			img, _, e = image.Decode(reader)
			return e
		})
		if err != nil {
			result.Error = fmt.Sprintf("failed to decode TIFF for re-encoding: %v", err)
			return result, nil, "", nil
		}
		var buf bytes.Buffer
		if err := png.Encode(&buf, img); err != nil {
			result.Error = fmt.Sprintf("failed to re-encode TIFF as PNG: %v", err)
			return result, nil, "", nil
		}
		if buf.Len() > maxImageDecodeBytes {
			result.Error = fmt.Sprintf("image data too large (>%d MB)", maxImageDecodeBytes/(1024*1024))
			return result, nil, "", nil
		}
		result.MimeType = "image/png"
		return result, buf.Bytes(), "png", nil
	default:
		result.Error = fmt.Sprintf("unsupported image format: %s", format)
		return result, nil, "", nil
	}

	// Cancellation checkpoint before draining the render into memory.
	if err := renderCtx.Err(); err != nil {
		return nil, nil, "", err
	}

	// Read the full-resolution render, capped at the decode ceiling to avoid OOM.
	// Only a downsampled thumbnail crosses the IPC, so the bound is
	// maxImageDecodeBytes (the ceiling the geometry guard already sanctions),
	// not the smaller maxImageBytes.
	imgBytes, err := io.ReadAll(io.LimitReader(reader, maxImageDecodeBytes+1))
	if err != nil {
		result.Error = fmt.Sprintf("failed to read image data: %v", err)
		return result, nil, "", nil
	}
	if len(imgBytes) > maxImageDecodeBytes {
		result.Error = fmt.Sprintf("image data too large (>%d MB)", maxImageDecodeBytes/(1024*1024))
		return result, nil, "", nil
	}

	return result, imgBytes, format, nil
}

// dropNullSMask points sd at a copy of its dictionary without /SMask when the
// /SMask reference resolves to the null object (a missing, free or null
// entry), which ISO 32000-1 7.3.10 treats as no soft mask. pdfcpu's renderer
// dereferences such a reference to a nil stream and faults on it. The
// document's own dictionary is left unchanged.
func dropNullSMask(xrt *pdfcpu_model.XRefTable, sd *pdfcpu_types.StreamDict) {
	obj, found := sd.Find("SMask")
	if !found {
		return
	}
	if _, isRef := obj.(pdfcpu_types.IndirectRef); !isRef {
		return
	}
	if resolved, err := xrt.Dereference(obj); err != nil || resolved != nil {
		return
	}
	d := maps.Clone(sd.Dict)
	delete(d, "SMask")
	sd.Dict = d
}

// readSMaskRef reports the image /SMask as presence plus its object reference,
// without dereferencing the mask image. nil means the key is absent; a pointer
// to "" means present with no reference to report, which covers a direct stream
// and the /None name writers borrow from the ExtGState soft-mask entry. Neither
// is interpreted further: an image /SMask is a different entry from the
// ExtGState one and is not classified like it.
func readSMaskRef(sd *pdfcpu_types.StreamDict) *string {
	obj, found := sd.Find("SMask")
	if !found {
		return nil
	}
	if ref, ok := obj.(pdfcpu_types.IndirectRef); ok {
		s := refString(ref)
		return &s
	}
	present := ""
	return &present
}

// readDecodeArray reads the image dictionary's /Decode array, bounded to bound
// entries. An absent key, and a key whose value reads as the null object, both
// yield a nil array and no error. An array longer than
// the bound, of odd or zero length, or carrying an element that is not a number
// is malformed: it yields a nil array and an error, and nothing is stored in
// part. An indirect array, and an indirect element inside it, both resolve.
func readDecodeArray(xrt *pdfcpu_model.XRefTable, sd *pdfcpu_types.StreamDict, bound int) ([]float64, error) {
	var values []float64
	var malformed error
	err := safeCall(func() error {
		obj, found := sd.Find("Decode")
		if !found {
			return nil
		}
		deref, e := xrt.Dereference(obj)
		if e != nil {
			return e
		}
		if deref == nil {
			// The null object, which a reference to a free or undefined object
			// also reads as, is equivalent to omitting the key (ISO 32000-1
			// 7.3.9, 7.3.10). Calling it malformed would report a non-default
			// array on a file that sets none.
			return nil
		}
		arr, ok := deref.(pdfcpu_types.Array)
		if !ok {
			malformed = fmt.Errorf("/Decode is not an array")
			return nil
		}
		if len(arr) == 0 || len(arr)%2 != 0 {
			malformed = fmt.Errorf("/Decode has %d entries; it must be a non-empty pair per component", len(arr))
			return nil
		}
		if len(arr) > bound {
			malformed = fmt.Errorf("/Decode has %d entries, over the %d this color space allows", len(arr), bound)
			return nil
		}
		out := make([]float64, len(arr))
		for i, el := range arr {
			elem, e := xrt.Dereference(el)
			if e != nil {
				return e
			}
			f, ok := numericValue(elem)
			if !ok {
				malformed = fmt.Errorf("/Decode entry %d is not a number", i)
				return nil
			}
			out[i] = f
		}
		values = out
		return nil
	})
	if err != nil {
		return nil, err
	}
	return values, malformed
}

// numericValue returns a PDF number's value, reporting false for any other
// object type.
func numericValue(o pdfcpu_types.Object) (float64, bool) {
	switch v := o.(type) {
	case pdfcpu_types.Integer:
		return float64(v.Value()), true
	case pdfcpu_types.Float:
		return v.Value(), true
	}
	return 0, false
}

// adobeMarkerFromStream reports the Adobe APP14 outcome for an image stream,
// with the transform byte when a record was found.
//
// The walk runs on sd.Raw, the stream as stored, and only when DCTDecode is the
// SOLE filter. With anything in front of it - /Filter [/ASCII85Decode
// /DCTDecode] is legal - the stored bytes are the outer encoding rather than the
// JPEG, so the outcome is not-examined: walking them anyway would report a
// confident "no marker" on exactly the kind of file that gets inspected.
// sd.Content is never the right input either: pdfcpu decodes a 4-component DCT
// stream to a gob-framed image, and passes a 3-component one through unchanged.
func adobeMarkerFromStream(sd *pdfcpu_types.StreamDict) (string, *int) {
	isDCT := false
	for _, f := range sd.FilterPipeline {
		if f.Name == "DCTDecode" {
			isDCT = true
			break
		}
	}
	if !isDCT {
		return AdobeMarkerNotApplicable, nil
	}
	if len(sd.FilterPipeline) != 1 {
		return AdobeMarkerNotExamined, nil
	}
	outcome, transform := scanAdobeMarker(sd.Raw)
	if outcome != AdobeMarkerPresent {
		return outcome, nil
	}
	return outcome, &transform
}

// declaredComponents returns the colour-component count pdfcpu derives from the
// image's /ColorSpace. A DCT stream already had it resolved for the decode, so
// that value is reused. When the colour space cannot be resolved it returns
// unknownFallback, so the caller picks the safe direction for its purpose:
//   - the decode ceiling passes maxComponents to WIDEN (an unresolved space must
//     not pin a large image to the smallest ceiling and refuse an extraction
//     that works today);
//   - the pre-decode estimate passes 0 to SUPPRESS (an honest size cannot be
//     computed, so no consent prompt is forced on an image we cannot size).
func declaredComponents(xrt *pdfcpu_model.XRefTable, sd *pdfcpu_types.StreamDict, unknownFallback int) (components int) {
	if sd.CSComponents > 0 {
		return sd.CSComponents
	}
	components = unknownFallback
	// Absorb panics as well as errors, via the named return so a recovered panic
	// yields the fallback rather than a zero. pdfcpu's lookup answers the
	// malformed and unresolvable colour spaces known to have faulted it with an
	// error, which takes the fallback below; the recover guards against a shape
	// that still faults it, since the input is untrusted and safeCall re-panics a
	// runtime error by design. Absorbing is safe HERE and nowhere else in this
	// file: the result is only a size hint, every failure answers with the
	// fallback, and no byte returned to the caller depends on it.
	defer func() {
		if recover() != nil {
			components = unknownFallback
		}
	}()
	if err := safeCall(func() error {
		c, e := pdfcpu_render.ColorSpaceComponents(xrt, sd)
		if e == nil && c > 0 {
			components = c
		}
		return e
	}); err != nil {
		return unknownFallback
	}
	return components
}

// imageDecodeCeiling returns the byte ceiling for decoding an image stream. The
// dictionary's geometry states how big the samples should be, so that size plus
// headroom bounds an honest image while stopping a stream that inflates well
// past what it declares.
//
// Geometry that is missing, non-positive, implausible or wide enough to wrap the
// arithmetic falls back to maxImageBytes. Being merely large does not: a 108
// megapixel scan is a real document and gets room for its samples. The result is
// floored at maxImageBytes so a small picture is never held to a tighter bound
// than the extraction path already allowed, and never exceeds
// maxImageDecodeBytes.
//
// The residual this leaves: a stream that OVERSTATES its dimensions raises its
// own ceiling, up to maxImageDecodeBytes. That is a looser bound than an
// honestly declared image gets, and no pre-decode signal separates a generous
// declaration from a false one.
func imageDecodeCeiling(width, height, bitsPerComponent, components int) int64 {
	if width <= 0 || height <= 0 ||
		bitsPerComponent <= 0 || bitsPerComponent > maxBitsPerComponent ||
		components <= 0 || components > maxComponents {
		return maxImageBytes
	}
	// A side longer than this is not a picture, and a dimension that cannot be
	// trusted must not buy more room to inflate than an honest one gets, so it
	// falls back to maxImageBytes. Being merely LARGE is not grounds for this:
	// a 108 megapixel scan is a real document, and maxImageDecodeBytes bounds
	// the big cases. The bound also keeps every product below from overflowing.
	const maxImageDimension = 1 << 20
	if width > maxImageDimension || height > maxImageDimension {
		return maxImageBytes
	}
	// PDF pads every ROW to a byte boundary, so the samples occupy
	// ceil(width*bitsPerPixel/8) per row rather than a fraction of a byte.
	// width*height*bitsPerPixel/8 understates a narrow sub-byte image.
	bitsPerPixel := int64(bitsPerComponent) * int64(components)
	rowBytes := (int64(width)*bitsPerPixel + 7) / 8
	declared := rowBytes * int64(height)
	// Double it so packing and framing slack cannot reject an honest image,
	// floor at maxImageBytes so a small picture is never held to a tighter
	// ceiling than the extraction path already allowed, and cap the result.
	ceiling := declared*2 + imageDecodeHeadroom
	if ceiling < maxImageBytes {
		return maxImageBytes
	}
	if ceiling > maxImageDecodeBytes {
		return maxImageDecodeBytes
	}
	return ceiling
}

// appendWarning joins warnings with "; " so multiple non-fatal issues are visible.
// Used for image-metadata warnings by renderImage, readImageDictMetadata and
// setImageFacts.
func appendWarning(existing, addition string) string {
	if existing == "" {
		return addition
	}
	return existing + "; " + addition
}

// subtypeText renders a /Subtype value for the "not an image XObject"
// message: names through nameText, references as "N G R", arrays and dicts
// one level deep, and any other value with bytes that are not valid UTF-8
// written as #xx.
func subtypeText(obj pdfcpu_types.Object) string {
	switch v := obj.(type) {
	case pdfcpu_types.Name:
		return "/" + nameText(string(v))
	case pdfcpu_types.IndirectRef:
		return v.PDFString()
	case pdfcpu_types.Array:
		var b strings.Builder
		b.WriteString("[")
		for _, e := range v {
			b.WriteString(" ")
			b.WriteString(subtypeElemText(e))
		}
		b.WriteString(" ]")
		return b.String()
	case pdfcpu_types.Dict:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		var b strings.Builder
		b.WriteString("<<")
		for _, k := range keys {
			b.WriteString(" /" + nameText(k) + " ")
			b.WriteString(subtypeElemText(v[k]))
		}
		b.WriteString(" >>")
		return b.String()
	default:
		return invalidBytesText(fmt.Sprintf("%v", obj))
	}
}

// subtypeElemText renders one element of a /Subtype array or dict, a nested
// container collapsed to "[...]" or "<<...>>".
func subtypeElemText(obj pdfcpu_types.Object) string {
	switch obj.(type) {
	case pdfcpu_types.Array:
		return "[...]"
	case pdfcpu_types.Dict:
		return "<<...>>"
	}
	return subtypeText(obj)
}

// makeThumbnail turns full-resolution encoded image bytes into a base64 preview
// bounded by maxThumbnailEdge, returning the preview's MIME type and pixel
// dimensions. A source within the bound on both sides ships unchanged (its
// original bytes and format). A larger one is decoded, scaled with
// draw.CatmullRom, and re-encoded: JPEG (jpegThumbnailQuality) when the scaled
// result is opaque, PNG otherwise so transparency survives. Sources whose
// decoded footprint exceeds maxImageDecodeBytes fall back to a save-only error
// rather than decode into memory.
func makeThumbnail(fullBytes []byte, format string) (b64, mime string, thumbW, thumbH int, err error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(fullBytes))
	if err != nil {
		return "", "", 0, 0, err
	}
	mime = "image/png"
	if format == "jpg" {
		mime = "image/jpeg"
	}
	if cfg.Width <= maxThumbnailEdge && cfg.Height <= maxThumbnailEdge {
		return base64.StdEncoding.EncodeToString(fullBytes), mime, cfg.Width, cfg.Height, nil
	}
	if int64(cfg.Width)*int64(cfg.Height)*int64(bytesPerPixel(cfg.ColorModel)) > maxImageDecodeBytes {
		return "", "", 0, 0, fmt.Errorf("image too large to preview inline (%dx%d); use Save image to write the full-resolution file", cfg.Width, cfg.Height)
	}
	src, _, err := image.Decode(bytes.NewReader(fullBytes))
	if err != nil {
		return "", "", 0, 0, err
	}
	thumbW, thumbH = thumbnailDims(cfg.Width, cfg.Height)
	dst := image.NewRGBA(image.Rect(0, 0, thumbW, thumbH))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var buf bytes.Buffer
	// JPEG for an opaque preview (smaller payload); PNG when the scaled result
	// carries transparency, which JPEG cannot represent.
	if dst.Opaque() {
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: jpegThumbnailQuality}); err != nil {
			return "", "", 0, 0, err
		}
		return base64.StdEncoding.EncodeToString(buf.Bytes()), "image/jpeg", thumbW, thumbH, nil
	}
	if err := png.Encode(&buf, dst); err != nil {
		return "", "", 0, 0, err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), "image/png", thumbW, thumbH, nil
}

// bytesPerPixel returns the in-memory byte width of one decoded pixel for an
// image color model, used to size the preview decode budget. Unknown models
// (including paletted) fall back to 4, the conservative upper bound.
func bytesPerPixel(m color.Model) int {
	switch m {
	case color.GrayModel, color.AlphaModel:
		return 1
	case color.Gray16Model, color.Alpha16Model:
		return 2
	case color.RGBA64Model, color.NRGBA64Model:
		return 8
	default:
		return 4
	}
}

// thumbnailDims scales w x h so the longer edge is maxThumbnailEdge, preserving
// aspect ratio, with each side floored at 1 pixel.
func thumbnailDims(w, h int) (int, int) {
	if w >= h {
		th := h * maxThumbnailEdge / w
		if th < 1 {
			th = 1
		}
		return maxThumbnailEdge, th
	}
	tw := w * maxThumbnailEdge / h
	if tw < 1 {
		tw = 1
	}
	return tw, maxThumbnailEdge
}

// imageExtForFormat maps a pdfcpu render format to a file extension for the save
// dialog. TIFF is re-encoded to PNG upstream, so only jpg and png reach here.
func imageExtForFormat(format string) string {
	if format == "jpg" {
		return ".jpg"
	}
	return ".png"
}

// sizeEstimateComponents returns the colour-component count for an HONEST
// decoded-size estimate (the user-facing "in memory" figure), given the count
// declaredComponents resolved (or a negative sentinel when it could not). A
// stencil mask and an /Indexed image both carry one sample per pixel: the mask
// is a 1-bit stencil, and an Indexed image stores palette indices, not the base
// space's components (declaredComponents reports the base count, which is right
// for the decode ceiling's headroom but over-reports the stored samples here).
// An unresolved colour space yields 0 so no estimate is shown, rather than the
// widened fallback the ceiling deliberately uses.
func sizeEstimateComponents(colorSpace string, imageMask bool, resolved int) int {
	switch {
	case imageMask, colorSpace == "Indexed":
		return 1
	case resolved <= 0:
		return 0
	default:
		return resolved
	}
}

// estimatedDecodedBytes returns the decoded size the declared geometry implies,
// row-padded to a byte boundary exactly as imageDecodeCeiling sizes it. Zero for
// geometry that is missing, non-positive, or implausible enough to overflow the
// arithmetic.
func estimatedDecodedBytes(width, height, bitsPerComponent, components int) int64 {
	// Same plausibility bounds as imageDecodeCeiling: a dimension, depth or
	// component count past these makes the int64 products overflow, so an
	// implausible declaration yields 0 (unknown) rather than a wrapped estimate.
	const maxImageDimension = 1 << 20
	if width <= 0 || height <= 0 ||
		bitsPerComponent <= 0 || bitsPerComponent > maxBitsPerComponent ||
		components <= 0 || components > maxComponents ||
		width > maxImageDimension || height > maxImageDimension {
		return 0
	}
	bitsPerPixel := int64(bitsPerComponent) * int64(components)
	rowBytes := (int64(width)*bitsPerPixel + 7) / 8
	return rowBytes * int64(height)
}

// DescribeImage reads the geometry of an image XObject and the decoded size it
// implies WITHOUT inflating a byte, so the frontend can warn before an expensive
// decode. It is a decode-free companion to GetImageData: no stream is decoded,
// only the dictionary is read.
func (ins *Inspector) DescribeImage(tabID, nodeID string) (*ImageDescription, error) {
	if nodeID == "" {
		return nil, fmt.Errorf("%w: empty node ID", ErrDocumentNotFound)
	}
	if strings.HasPrefix(nodeID, "error:") {
		return &ImageDescription{NodeID: nodeID, Error: "cannot describe image for error node"}, nil
	}

	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	doc.pdfMu.Lock()
	defer doc.pdfMu.Unlock()

	var obj pdfcpu_types.Object
	err = safeCall(func() error {
		var e error
		obj, e = resolveNodeObject(doc, nodeID)
		return e
	})
	if err != nil {
		return nil, wrapPDFError(err)
	}
	sd, ok := obj.(pdfcpu_types.StreamDict)
	if !ok {
		return &ImageDescription{NodeID: nodeID, Error: "not an image XObject"}, nil
	}

	facts := readImageDictMetadata(doc.PDFContext.XRefTable, &sd)
	return &ImageDescription{
		NodeID:         nodeID,
		ObjectRef:      objectRefFromNodeID(nodeID),
		Width:          facts.width,
		Height:         facts.height,
		ColorSpace:     facts.colorSpace,
		EstimatedBytes: facts.estimatedBytes,
		Warning:        facts.warning,
	}, nil
}

// imageDictFacts is the decode-free reading of an image XObject dictionary
// shared by DescribeImage and the image index. warning holds the metadata
// reads that failed; a rejected /Decode is kept apart in decodeErr.
type imageDictFacts struct {
	width, height, bitsPerComponent int
	imageMask                       bool
	colorSpace                      string
	filters                         []string
	// components is the resolved colour-component count, -1 when unresolved.
	components           int
	smask                *string
	decode               []float64
	decodeErr            error
	decodeNonDefault     bool
	adobeMarker          string
	adobeTransform       *int
	sampleInterpretation string
	estimatedBytes       int64
	warning              string
}

// readImageDictMetadata reads an image dictionary's geometry, colour space,
// filters, resolved component count and size estimate without decoding a
// byte; the /SMask, /Decode, APP14 and verdict fields stay zero. Each pdfcpu
// read runs under its own safeCall, in the order Width, Height,
// BitsPerComponent, ImageMask, ColorSpace, so the warning text keeps that
// order. Callers hold pdfMu.
func readImageDictMetadata(xrt *pdfcpu_model.XRefTable, sd *pdfcpu_types.StreamDict) imageDictFacts {
	f := imageDictFacts{bitsPerComponent: 8, filters: []string{}}

	readInt := func(key string, dst *int) {
		if e := safeCall(func() error {
			o, found := sd.Find(key)
			if !found {
				return nil
			}
			i, e := xrt.DereferenceInteger(o)
			if e != nil {
				return e
			}
			if i != nil {
				*dst = int(*i)
			}
			return nil
		}); e != nil {
			f.warning = appendWarning(f.warning, fmt.Sprintf("%s metadata: %v", key, e))
		}
	}
	readInt("Width", &f.width)
	readInt("Height", &f.height)
	readInt("BitsPerComponent", &f.bitsPerComponent)

	if e := safeCall(func() error {
		maskObj, found := sd.Find("ImageMask")
		if !found {
			return nil
		}
		deref, e := xrt.Dereference(maskObj)
		if e != nil {
			return e
		}
		if b, ok := deref.(pdfcpu_types.Boolean); ok {
			f.imageMask = b.Value()
		}
		return nil
	}); e != nil {
		f.warning = appendWarning(f.warning, fmt.Sprintf("ImageMask metadata: %v", e))
	}

	if e := safeCall(func() error {
		csObj, found := sd.Find("ColorSpace")
		if !found {
			return nil
		}
		deref, e := xrt.Dereference(csObj)
		if e != nil {
			return e
		}
		switch cs := deref.(type) {
		case pdfcpu_types.Name:
			f.colorSpace = nameText(string(cs))
		case pdfcpu_types.Array:
			if len(cs) > 0 {
				if n, ok := cs[0].(pdfcpu_types.Name); ok {
					f.colorSpace = nameText(string(n))
				}
			}
		}
		return nil
	}); e != nil {
		f.warning = appendWarning(f.warning, fmt.Sprintf("ColorSpace metadata: %v", e))
	}

	for _, fl := range sd.FilterPipeline {
		f.filters = append(f.filters, nameText(fl.Name))
	}

	f.components = declaredComponents(xrt, sd, -1)

	sizeBits := f.bitsPerComponent
	if f.imageMask {
		sizeBits = 1
	}
	f.estimatedBytes = estimatedDecodedBytes(f.width, f.height, sizeBits,
		sizeEstimateComponents(f.colorSpace, f.imageMask, f.components))
	return f
}

// readImageDictFacts is readImageDictMetadata plus the /SMask reference, the
// /Decode array and its rejection, the Adobe APP14 outcome and the
// sample-interpretation verdict. Callers hold pdfMu.
func readImageDictFacts(xrt *pdfcpu_model.XRefTable, sd *pdfcpu_types.StreamDict) imageDictFacts {
	f := readImageDictMetadata(xrt, sd)
	f.smask = readSMaskRef(sd)

	// A stencil mask is one component whatever else the dictionary says.
	decodeComponents := f.components
	if f.imageMask {
		decodeComponents = 1
	}
	f.decode, f.decodeErr = readImageDecode(xrt, sd, decodeComponents)
	if len(f.decode) > 0 {
		// Without a resolved count the arity cannot be checked, so every pair
		// being [0 1] is the identity.
		pairs := decodeComponents
		if pairs <= 0 {
			pairs = len(f.decode) / 2
		}
		if !f.imageMask && (f.colorSpace == "Indexed" || f.colorSpace == "Lab") {
			f.decodeNonDefault = !decodeIsColorSpaceDefault(xrt, sd, f.colorSpace, f.bitsPerComponent, f.decode)
		} else {
			identity, _ := decodePattern(f.decode, pairs)
			f.decodeNonDefault = !identity
		}
	}
	if f.decodeErr != nil {
		f.decodeNonDefault = true
	}

	f.adobeMarker, f.adobeTransform = adobeMarkerFromStream(sd)
	f.sampleInterpretation = sampleInterpretationVerdict(
		f.colorSpace, f.imageMask, f.components, f.decode, f.decodeErr != nil, f.adobeMarker)
	return f
}

// decodeIsColorSpaceDefault reports whether decode is the default /Decode of
// an Indexed or Lab image: [0 2^bpc-1] for Indexed, and [0 100 amin amax bmin
// bmax] for Lab with the a* and b* ranges from the colour space's /Range,
// [-100 100 -100 100] when it has none. It reports false when the default
// cannot be worked out.
func decodeIsColorSpaceDefault(xrt *pdfcpu_model.XRefTable, sd *pdfcpu_types.StreamDict, colorSpace string, bpc int, decode []float64) bool {
	switch colorSpace {
	case "Indexed":
		return bpc >= 1 && bpc <= 16 && len(decode) == 2 && decode[0] == 0 && decode[1] == float64(int(1)<<bpc-1)
	case "Lab":
		rng, ok := labRange(xrt, sd)
		return ok && len(decode) == 6 && decode[0] == 0 && decode[1] == 100 &&
			decode[2] == rng[0] && decode[3] == rng[1] && decode[4] == rng[2] && decode[5] == rng[3]
	}
	return false
}

// labRange reads the /Range of the image's [/Lab <<...>>] colour space,
// [-100 100 -100 100] when the dictionary has none. ok is false when the
// colour space is not such an array or /Range is not four numbers.
func labRange(xrt *pdfcpu_model.XRefTable, sd *pdfcpu_types.StreamDict) (rng [4]float64, ok bool) {
	err := safeCall(func() error {
		csObj, _ := sd.Find("ColorSpace")
		cs, e := xrt.Dereference(csObj)
		if e != nil {
			return e
		}
		arr, isArr := cs.(pdfcpu_types.Array)
		if !isArr || len(arr) < 2 {
			return nil
		}
		dObj, e := xrt.Dereference(arr[1])
		if e != nil {
			return e
		}
		d, isDict := dObj.(pdfcpu_types.Dict)
		if !isDict {
			return nil
		}
		rObj, e := xrt.Dereference(ownEntry(d, "Range"))
		if e != nil {
			return e
		}
		if rObj == nil {
			rng, ok = [4]float64{-100, 100, -100, 100}, true
			return nil
		}
		r, isArr := rObj.(pdfcpu_types.Array)
		if !isArr || len(r) != 4 {
			return nil
		}
		for i, el := range r {
			v, e := xrt.Dereference(el)
			if e != nil {
				return e
			}
			n, isNum := numericValue(v)
			if !isNum {
				return nil
			}
			rng[i] = n
		}
		ok = true
		return nil
	})
	return rng, ok && err == nil
}

// readImageDecode reads the image's /Decode array bounded to two entries per
// colour component (components <= 0, unresolved, widens the bound to
// maxComponents rather than rejecting the array). A non-finite entry rejects
// the array, since JSON cannot carry NaN or Inf.
func readImageDecode(xrt *pdfcpu_model.XRefTable, sd *pdfcpu_types.StreamDict, components int) ([]float64, error) {
	bound := 2 * maxComponents
	if components > 0 {
		bound = 2 * components
	}
	decode, err := readDecodeArray(xrt, sd, bound)
	for i, v := range decode {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("/Decode entry %d is not a finite number", i)
		}
	}
	return decode, err
}
