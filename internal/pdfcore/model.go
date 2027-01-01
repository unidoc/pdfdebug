package pdfcore

import pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"

// TreeNode represents a single node in the PDF object tree shown in the UI.
type TreeNode struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	RawKey      string `json:"rawKey"`
	NodeType    string `json:"nodeType"`
	ValueType   string `json:"valueType"`
	HasChildren bool   `json:"hasChildren"`
	ChildCount  int    `json:"childCount"`
	IconHint    string `json:"iconHint"`
	Error       string `json:"error"`
	// ObjectRef is "<num> <gen> R" when the node corresponds to an indirect
	// object, "" otherwise. Powers the inline [N G R] suffix on tree rows.
	ObjectRef string `json:"objectRef"`
	// TypeName is the literal /Type value of the resolved dict (e.g. "Pages",
	// "Page", "Font"), "" when the dict has no /Type entry or the node is not
	// a dict. The frontend dedups this against the semantic label.
	TypeName string `json:"typeName"`
	// Value is what a scalar leaf says, decoded: a text string per ISO 32000-1
	// 7.9.2.2, a binary-carrying string as a "<binary, N bytes>" summary, every
	// other scalar in its stored form. Empty for dicts, arrays, streams, refs
	// and error nodes. Uncapped and unescaped; the plain-text presenters clamp
	// it. An array element carries it too, even though its Label already
	// presents the same value clamped and escaped - Label is a row, Value is
	// the whole value.
	Value string `json:"value"`
	// ValueRaw is Value's byte-exact stored form, written whenever it says
	// something Value does not: every hex literal, and every literal carrying a
	// PDF escape. It stays empty where the stored form is Value itself or Value
	// wrapped in literal-string delimiters, so a non-empty ValueRaw means the
	// display form is not the form on disk. The field has no omitempty because
	// the generated binding types it as required; the CLI's own output struct
	// carries the omitempty that drops the key from --json.
	ValueRaw string `json:"valueRaw"`
}

// ObjectIndexEntry is one row in the per-document object index produced by
// Inspector.GetObjectIndex. It backs the Cmd+K command palette.
type ObjectIndexEntry struct {
	ObjNum    int    `json:"objNum"`
	Gen       int    `json:"gen"`
	TypeName  string `json:"typeName"`  // "" if no /Type key
	Free      bool   `json:"free"`      // true if xref entry marked free
	Reachable bool   `json:"reachable"` // true if reachable from catalog root
	NodeID    string `json:"nodeId"`    // "obj:<gen>:<num>" for reachable; "" for free/orphan
}

// PageIndexEntry is one row in the per-document page index produced by
// Inspector.GetPageIndex: a page leaf of the page tree in document order, or an
// unnumbered row for a page-tree entry that is not a page. It carries object
// references and dictionary-level scalars only, never stream bytes.
type PageIndexEntry struct {
	PageNum       int        `json:"pageNum"`       // 1-based; 0 on a row that is not a page
	ObjNum        int        `json:"objNum"`        // 0 when the row has no object reference
	Gen           int        `json:"gen"`           // generation of ObjNum
	NodeID        string     `json:"nodeId"`        // the /Page dict node, "obj:<gen>:<num>"; "" without a reference
	ContentNodeID string     `json:"contentNodeId"` // first /Contents stream node; "" when there is none
	MediaBox      [4]float64 `json:"mediaBox"`      // own or inherited; zero when missing or malformed
	Rotate        int        `json:"rotate"`        // own or inherited /Rotate, as stored
	Inherited     uint8      `json:"inherited"`     // Inherited* bits for attributes taken from an ancestor
	AnnotCount    int        `json:"annotCount"`    // length of /Annots; 0 when absent
	ContentLen    int64      `json:"contentLen"`    // sum of /Length over /Contents; -1 when unreadable
	Err           string     `json:"error"`         // "" when the row resolved cleanly
}

// Bits of PageIndexEntry.Inherited, one per inheritable page attribute
// (ISO 32000-1 7.7.3.4). A set bit means the page declares no value of its
// own and the value came from a /Pages ancestor.
const (
	// InheritedResources marks a /Resources taken from an ancestor.
	InheritedResources uint8 = 1 << iota
	// InheritedMediaBox marks a /MediaBox taken from an ancestor.
	InheritedMediaBox
	// InheritedCropBox marks a /CropBox taken from an ancestor.
	InheritedCropBox
	// InheritedRotate marks a /Rotate taken from an ancestor.
	InheritedRotate
)

// ImageIndexEntry is one row in the per-document image index produced by
// Inspector.GetImageIndex: an image XObject referenced from page resources
// (directly, inherited, or through nested Form XObjects) or from an appearance
// stream of an annotation in a page's /Annots, deduplicated by object
// reference, or an error row (NodeID "") naming where the walk stopped.
// It carries object references and dictionary-level facts only, never bytes.
type ImageIndexEntry struct {
	// ObjNum is the image's object number; 0 on an error row.
	ObjNum int `json:"objNum"`
	// Gen is the generation of ObjNum.
	Gen int `json:"gen"`
	// NodeID is the image's tree node id, "obj:<gen>:<num>"; "" on an error row.
	NodeID string `json:"nodeId"`
	// Width is the /Width entry; 0 when absent or unreadable.
	Width int `json:"width"`
	// Height is the /Height entry; 0 when absent or unreadable.
	Height int `json:"height"`
	// BitsPerComponent is the /BitsPerComponent entry, 8 when absent.
	BitsPerComponent int `json:"bitsPerComponent"`
	// ColorSpace is the /ColorSpace name, or an array colour space's family
	// name; "" when absent (a stencil mask) or unreadable.
	ColorSpace string `json:"colorSpace"`
	// Filters lists the /Filter pipeline in order; empty, never null.
	Filters []string `json:"filters"`
	// ImageMask is the /ImageMask flag.
	ImageMask bool `json:"imageMask"`
	// SMask is nil when /SMask is absent, a pointer to "" when present with no
	// reference to report, and a pointer to "N G R" otherwise.
	SMask *string `json:"smask"`
	// Decode is the /Decode array as written; nil when absent or rejected.
	Decode []float64 `json:"decode"`
	// DecodeNonDefault is true when /Decode is present and is not the colour
	// space's default: rejected, of the wrong arity for a resolved component
	// count, inverting or partial. The default is [0 1] per component, [0
	// 2^BitsPerComponent-1] on an Indexed image, and [0 100 amin amax bmin
	// bmax] from the colour space's /Range on a Lab image; an Indexed or Lab
	// array whose default cannot be worked out counts as non-default. With an
	// unresolved count, an array whose every pair is [0 1] is the identity.
	DecodeNonDefault bool `json:"decodeNonDefault"`
	// SampleInterpretation is the verdict joining /Decode and the Adobe APP14
	// marker, as ImageData reports it.
	SampleInterpretation string `json:"sampleInterpretation"`
	// AdobeMarker is one of the AdobeMarker* discriminators.
	AdobeMarker string `json:"adobeMarker"`
	// AdobeTransform is the Adobe APP14 transform byte, non-nil only when
	// AdobeMarker is AdobeMarkerPresent.
	AdobeTransform *int `json:"adobeTransform"`
	// EstimatedBytes is the decoded size the declared geometry implies; 0 when
	// unknown.
	EstimatedBytes int64 `json:"estimatedBytes"`
	// FirstPage is the lowest page number referencing the image, from the
	// page's resources or from an appearance of an annotation on the page; 0
	// on an error row.
	FirstPage int `json:"firstPage"`
	// PageCount is the number of distinct pages referencing the image, each
	// counted once however many routes reach the image on it.
	PageCount int `json:"pageCount"`
	// FirstPages lists the referencing pages ascending, at most
	// maxImageFirstPages of them; GetImagePages returns the full list. Empty,
	// never null.
	FirstPages []int `json:"firstPages"`
	// FirstPageNodeIDs holds the /Page node id of each FirstPages entry, ""
	// for a page that is a direct dictionary. Empty, never null.
	FirstPageNodeIDs []string `json:"firstPageNodeIds"`
	// Warning names dictionary reads that failed and a rejected /Decode. It
	// never makes the entry an error row.
	Warning string `json:"warning"`
	// Err is the error-row message, or the failure of an image's facts read.
	Err string `json:"error"`
	// AnnotationCount is the number of annotation uses of the image: one per
	// distinct annotation, page, appearance and state that reaches it.
	AnnotationCount int `json:"annotationCount"`
	// Annotations lists the first maxImageFirstPages annotation uses in walk
	// order (page, /Annots order, /N /R /D, state); GetImagePageGroups lists
	// every one. Empty, never null.
	Annotations []ImageAnnotationRef `json:"annotations"`
}

// ImagePageGroup lists the image uses on one numbered page, in walk order.
type ImagePageGroup struct {
	// PageNum is the 1-based page number.
	PageNum int `json:"pageNum"`
	// NodeID is the /Page node id; "" when the page is a direct dictionary.
	NodeID string `json:"nodeId"`
	// Images holds the page's image uses; empty, never null, for a page with
	// no images.
	Images []ImagePageUse `json:"images"`
	// Incomplete is true when the walk did not finish this page's resources or
	// the appearances of its annotations: the walk stopped on this page, a Form
	// XObject on it was nested past the cap, or an entry, an annotation value
	// or the page itself could not be read. Images then holds only what was
	// reached, and an error row naming the page says why.
	Incomplete bool `json:"incomplete"`
}

// ImagePageRef is one page that uses an image.
type ImagePageRef struct {
	// PageNum is the 1-based page number.
	PageNum int `json:"pageNum"`
	// NodeID is the /Page node id; "" when the page is a direct dictionary.
	NodeID string `json:"nodeId"`
}

// ImagePageUse is one image reached from a page's resources or from an
// appearance stream of an annotation in the page's /Annots.
type ImagePageUse struct {
	// ObjNum is the image's object number.
	ObjNum int `json:"objNum"`
	// Gen is the generation of ObjNum.
	Gen int `json:"gen"`
	// Path holds the resource names down to the image, e.g. ["Fm1", "Im0"]:
	// from the page's /XObject, or from the appearance stream's /XObject when
	// Annotation is set.
	Path []string `json:"path"`
	// Annotation is the annotation appearance the use is reached from; nil for
	// a use reached from the page's resources.
	Annotation *ImageAnnotationRef `json:"annotation"`
}

// ImageAnnotationRef is one annotation appearance that reaches an image: the
// annotation, which of its appearances and states, and the page whose /Annots
// lists it.
type ImageAnnotationRef struct {
	// ObjNum is the annotation's object number; 0 for a direct dictionary in
	// /Annots.
	ObjNum int `json:"objNum"`
	// Gen is the generation of ObjNum.
	Gen int `json:"gen"`
	// NodeID is the annotation's tree node id; "" for a direct dictionary.
	NodeID string `json:"nodeId"`
	// Subtype is the annotation's /Subtype name (Widget, Stamp, ...), cut to
	// 1024 bytes and ending in "..." when longer; "" when absent or not a name.
	Subtype string `json:"subtype"`
	// FieldName is the fully qualified field name of a widget, the /T of the
	// widget and of each /Parent joined with ".", cut to 1024 bytes and ending
	// in "..." when longer; "" for a widget with no /T up the chain and for
	// every other subtype.
	FieldName string `json:"fieldName"`
	// Appearance is the /AP entry the image is reached from: N, R or D.
	Appearance string `json:"appearance"`
	// State is the appearance-state key when the entry is a state dictionary,
	// cut to 1024 bytes and ending in "..." when longer; "" when the entry is
	// the appearance stream itself.
	State string `json:"state"`
	// PageNum is the 1-based number of the page whose /Annots lists the
	// annotation.
	PageNum int `json:"pageNum"`
	// PageNodeID is that page's /Page node id; "" for a direct page dictionary.
	PageNodeID string `json:"pageNodeId"`
}

// ObjectDetail holds the full inspection data for a single PDF object.
type ObjectDetail struct {
	NodeID      string          `json:"nodeId"`
	ObjectRef   string          `json:"objectRef"`
	Type        string          `json:"type"`
	Properties  []PropertyEntry `json:"properties"`
	Elements    []ValueEntry    `json:"elements"`
	ScalarValue *ValueEntry     `json:"scalarValue"`
	StreamInfo  *StreamInfo     `json:"streamInfo"`
}

// PropertyEntry is a key-value pair from a PDF dictionary.
type PropertyEntry struct {
	Key   string     `json:"key"`
	Value ValueEntry `json:"value"`
}

// ValueEntry describes a single PDF value with its type and display form.
type ValueEntry struct {
	Type      string `json:"type"`
	Display   string `json:"display"`
	Raw       string `json:"raw"`
	RefTarget string `json:"refTarget"`
}

// ContentStreamData holds raw and tokenized content stream data for a page. For
// a multi-stream page (/Contents is an array) Inspector.GetPageContentStream
// concatenates every stream before tokenizing, so Raw / Tokenized / Formatted
// already cover the whole page content for every caller, not just the CLI.
type ContentStreamData struct {
	NodeID    string          `json:"nodeId"`
	Raw       string          `json:"raw"`
	Tokenized []Token         `json:"tokenized"`
	Formatted []FormattedLine `json:"formatted"`
	Error     string          `json:"error"`
}

// FormattedLine is one logical PDF operation in a content stream: zero or more
// operand tokens followed by their operator, plus the indent depth and the
// source-byte-line range the operation came from. This
// shape so the frontend can render formatted view as a flat row sequence
// without re-deriving operator boundaries or indent client-side.
type FormattedLine struct {
	Tokens       []Token `json:"tokens"`
	Indent       int     `json:"indent"`
	Operator     string  `json:"operator"`
	SrcLineStart int     `json:"srcLineStart"`
	SrcLineEnd   int     `json:"srcLineEnd"`
}

// ResolveOpts configures Inspector.ResolveRef. MaxDepth is the number of
// indirect-reference levels to follow inline below the addressed object:
//   - 0 resolves the addressed object only; indirect refs found inside it stay
//     as unfollowed child markers (Truncated=true, not recursed into).
//   - N follows up to N levels of indirect refs.
//
// A negative MaxDepth is clamped to 0 (resolve the addressed object only). A
// separate internal ceiling (maxResolveDepth) caps the effective depth so a
// caller passing a huge N cannot exhaust the stack.
type ResolveOpts struct {
	MaxDepth int
}

// ResolvedNode is the dedicated result tree of Inspector.ResolveRef. It is a
// deliberate alternative to TreeNode/ObjectDetail (which are display-oriented:
// string Display fields, IObject placeholders) because consumers like
// Inspector.PageRenderInfo need to read the raw pdfcpu value to classify
// /Subtype, read /MediaBox arrays, and walk /Resources sub-dicts. Value carries
// that raw object for Go callers; it is excluded from JSON (the GUI/CLI read
// the typed fields).
//
// The JSON shape (objectRef, cyclic, truncated, children, ...) is a stable
// contract for PageRenderInfo and the GUI, pinned by a test.
type ResolvedNode struct {
	// Value is the raw resolved pdfcpu object (a Dict, StreamDict, Array, scalar,
	// or - for an unfollowed ref marker - the IndirectRef itself). Excluded from
	// JSON; Go callers read it to classify type and named entries.
	Value pdfcpu_types.Object `json:"-"`
	// Key is the dict key ("Subtype") or array index ("[0]") this node occupies
	// in its parent; "" for the root.
	Key string `json:"key,omitempty"`
	// ObjectRef is "<num> <gen> R" when this node came from (or marks) an
	// indirect object, "" for a direct value.
	ObjectRef string `json:"objectRef"`
	// NodeType classifies Value: "dict" | "stream" | "array" | "ref" (unfollowed
	// marker) | "scalar".
	NodeType string `json:"nodeType"`
	// Children are the resolved entries of a dict, stream-dict, or array, in
	// deterministic (sorted-key / array-index) order. Nil for scalars and for
	// unfollowed ref markers.
	Children []*ResolvedNode `json:"children,omitempty"`
	// Truncated is true when this node is an indirect ref left UNFOLLOWED because
	// the MaxDepth/internal ceiling was hit (the depth-cap marker).
	Truncated bool `json:"truncated"`
	// Cyclic is true when this node is an indirect ref that re-enters an object
	// already on the current resolution path (the cycle back-edge marker).
	Cyclic bool `json:"cyclic"`
}

// XObjectInfo describes one entry in a /Resources/XObject sub-dictionary: the
// resource name (e.g. "Fm0"), the resolved indirect-object reference, the node
// ID of the resolved XObject stream, and its /Subtype ("Image", "Form", or the
// raw value when neither). Backs the --ops Do classification and the
// --xobject NAME stream resolution.
type XObjectInfo struct {
	Name      string `json:"name"`
	ObjectRef string `json:"objectRef"` // "<num> <gen> R"
	NodeID    string `json:"nodeId"`    // "obj:<gen>:<num>"
	Subtype   string `json:"subtype"`   // "Image" | "Form" | other /Subtype through nameText | ""
}

// PageRenderOpts configures Inspector.PageRenderInfo. It controls the optional
// recursive Form-XObject walk (off by default - a complex catalog page can have
// deep form nesting, so recursion is opt-in and depth-bounded).
//
// FormsRecursive enables the walk; FormsDepth caps how many form-nesting LEVELS
// are followed. FormsDepth is a THIRD recursion axis, distinct from the
// keystone's internal ref-ceiling (maxResolveDepth): a form tree deeper than the
// ref-ceiling still truncates per-ref via ResolveRef.
type PageRenderOpts struct {
	FormsRecursive bool
	FormsDepth     int
}

// PageRenderInfo is the assembled per-page rendering picture: page
// geometry (resolved incl. /Pages inheritance), every ExtGState's
// blend/alpha/SMask, every XObject classified (Form vs Image with colorspace
// family), and - when requested - each Form XObject walked recursively against
// ITS OWN /Resources. The recursive walk enumerates the Form XObjects declared
// in each form's /Resources/XObject (a superset of the forms its content
// actually Does); it does not parse the content stream.
//
// EXPERIMENTAL CONTRACT (caution 1): the field set is derived from a single
// transcript. It is NOT a frozen contract. The low-level flags
// (dump stream --xobject/--ref/--ops, dump tree/dump object --resolve) remain
// the escape hatch for anything this omits. STRUCTURAL ONLY (caution 2): every
// field is file-resident structure (names, refs, function types, profile
// sizes); NO rendering computation (color conversion, tint-transform
// evaluation, SMask compositing) is performed - that is the renderer's job.
//
// Lives in pdfcore so the GUI can later render the same struct as a panel.
type PageRenderInfo struct {
	Page       int                 `json:"page"`
	PageRef    string              `json:"pageRef"`         // "<num> <gen> R"
	MediaBox   []float64           `json:"mediaBox"`        // [llx lly urx ury], inherited from /Pages when absent on the page
	CropBox    []float64           `json:"cropBox"`         // [llx lly urx ury], inherited; nil when absent
	Rotate     int                 `json:"rotate"`          // inherited; 0 when absent
	ExtGStates []ExtGStateInfo     `json:"extGStates"`      // sorted by Name
	XObjects   []XObjectRenderInfo `json:"xobjects"`        // sorted by Name
	Patterns   []PatternInfo       `json:"patterns"`        // structural only: name+ref+patternType
	Shadings   []ShadingInfo       `json:"shadings"`        // structural only: name+ref+shadingType
	Forms      []FormRenderInfo    `json:"forms,omitempty"` // populated only with FormsRecursive
}

// ExtGStateInfo summarizes one /Resources/ExtGState entry: its resource name,
// resolved ref, and the structural transparency parameters BM (blend-mode
// name), ca (non-stroking alpha), CA (stroking alpha), and SMask. No blend MATH
// is performed - values are read verbatim from the file.
type ExtGStateInfo struct {
	Name string `json:"name"`
	Ref  string `json:"ref"` // "<num> <gen> R", "" for a direct (inline) ExtGState
	// BM is the blend-mode name ("Normal", "Multiply", ...). A /BM array (the
	// rarely-used multi-mode form) renders as its first name.
	BM string `json:"BM,omitempty"`
	// CA is the non-stroking alpha (/ca); Ca is the stroking alpha (/CA). Pointers
	// so an absent entry is distinguishable from an explicit 0.0 (fully
	// transparent) - load-bearing for a transparency investigation.
	CA *float64 `json:"ca,omitempty"`
	Ca *float64 `json:"CA,omitempty"`
	// SMask is the resolved soft-mask: the literal string "None" (the /None value),
	// nil (no /SMask key), or a *SMaskDescriptor object (the resolved soft-mask
	// dict, exposing /S, /G, etc.) when a soft-mask dict is present. Typed as any
	// so the resolved descriptor serializes inline as the SMask value, rather than
	// a placeholder string with the descriptor on a side field.
	SMask any `json:"SMask,omitempty"`
}

// SMaskDescriptor is the resolved soft-mask dict of an ExtGState /SMask: the
// masking subtype /S (Alpha or Luminosity), the masked group /G ref, and the
// backdrop /BC array length. STRUCTURAL ONLY: the mask is NOT composited.
type SMaskDescriptor struct {
	S      string `json:"S,omitempty"`      // "Alpha" | "Luminosity"
	GRef   string `json:"gRef,omitempty"`   // ref to the transparency group XObject /G
	HasTR  bool   `json:"hasTR,omitempty"`  // a /TR transfer function is present (not evaluated)
	BCSize int    `json:"bcSize,omitempty"` // /BC backdrop color component count
}

// XObjectRenderInfo classifies one /Resources/XObject entry. Form
// XObjects carry BBox/Matrix/Group; Image XObjects carry Width/Height/
// ColorSpace. Colorspace is CLASSIFIED, not evaluated.
type XObjectRenderInfo struct {
	Name    string `json:"name"`
	Ref     string `json:"ref"`     // "<num> <gen> R"
	Subtype string `json:"subtype"` // "Form" | "Image" | raw /Subtype
	// Form fields.
	BBox   []float64  `json:"bbox,omitempty"`
	Matrix []float64  `json:"matrix,omitempty"`
	Group  *GroupInfo `json:"group,omitempty"`
	// Image fields.
	Width      int             `json:"width,omitempty"`
	Height     int             `json:"height,omitempty"`
	ColorSpace *ColorSpaceInfo `json:"colorSpace,omitempty"`
}

// GroupInfo is a Form XObject's /Group (transparency group) attributes: /S
// (group subtype, "Transparency"), /CS (group colorspace family), /I
// (isolated), /K (knockout). STRUCTURAL ONLY.
type GroupInfo struct {
	S  string `json:"S,omitempty"`
	CS string `json:"CS,omitempty"` // group colorspace family (classified)
	// I (isolated) and K (knockout) default to false when /I or /K is absent (PDF
	// spec). They are NOT omitempty: a resolved group must report both flags so a
	// consumer can distinguish "knockout false" from "field missing".
	I bool `json:"I"`
	K bool `json:"K"`
}

// ColorSpaceInfo is the classified (NOT evaluated) colorspace of an Image
// XObject or a /Group /CS. Family is the colorspace family name (DeviceRGB,
// ICCBased, Separation, ...). For ICCBased: N (component count) and
// ICCProfileSize (the profile stream's byte length) are surfaced so the user
// runs any color math themselves. For Separation/DeviceN: TintTransformType is
// the tint-transform FUNCTION TYPE (structure, not evaluation) and AltFamily is
// the alternate colorspace family. For Indexed: HiVal is the palette's hival.
type ColorSpaceInfo struct {
	Family            string `json:"family"`
	N                 int    `json:"n,omitempty"`                 // ICCBased component count
	ICCProfileSize    int    `json:"iccProfileSize,omitempty"`    // ICCBased profile stream byte length
	AltFamily         string `json:"altFamily,omitempty"`         // Separation/DeviceN/ICCBased alternate family
	TintTransformType int    `json:"tintTransformType,omitempty"` // Separation/DeviceN tint-transform /FunctionType
	HiVal             int    `json:"hiVal,omitempty"`             // Indexed palette hival
}

// PatternInfo is a STRUCTURAL-ONLY /Resources/Pattern entry: resource name,
// resolved ref, and the /PatternType integer (1 = tiling, 2 = shading). No
// tiling-content walk, no shading-function evaluation. Appears only in the full
// object - there is no --section patterns.
type PatternInfo struct {
	Name        string `json:"name"`
	Ref         string `json:"ref"`
	PatternType int    `json:"patternType,omitempty"`
}

// ShadingInfo is a STRUCTURAL-ONLY /Resources/Shading entry: resource name,
// resolved ref, and the /ShadingType integer. No shading-function evaluation.
// Appears only in the full object - there is no --section shadings.
type ShadingInfo struct {
	Name        string `json:"name"`
	Ref         string `json:"ref"`
	ShadingType int    `json:"shadingType,omitempty"`
}

// FormRenderInfo is one node in the recursive Form-XObject walk: the resource
// name + ref the form was reached through, the form's OWN classified
// /Resources (the "does the inner Fm0 live in the page's or the outer form's
// resources" gotcha - it lives in the form's own resources), and the Form
// XObjects declared in that /Resources/XObject (recursing). The walk reads the
// resource dict, not the content stream.
//
// Truncated marks a form left UNWALKED because FormsDepth was reached. Cyclic
// marks a form that re-enters a form already on the current walk path (the
// self-referential-form guard) - the walk terminates rather than looping.
type FormRenderInfo struct {
	Name       string              `json:"name"`
	Ref        string              `json:"ref"`
	ExtGStates []ExtGStateInfo     `json:"extGStates"`
	XObjects   []XObjectRenderInfo `json:"xobjects"`
	Patterns   []PatternInfo       `json:"patterns"`
	Shadings   []ShadingInfo       `json:"shadings"`
	Forms      []FormRenderInfo    `json:"forms,omitempty"`
	Truncated  bool                `json:"truncated,omitempty"`
	Cyclic     bool                `json:"cyclic,omitempty"`
}

// ImageData holds extracted image data and metadata for frontend display.
//
// Base64 carries a downsampled PREVIEW, not the full-resolution render: the
// pixels are bounded by maxThumbnailEdge while Width/Height and the other
// metadata fields keep reporting the REAL image. ThumbWidth/ThumbHeight are the
// preview's own pixel dimensions so the frontend can label it as reduced. Kind
// is the outcome discriminator ("ok", "ceiling-refusal", "error") so the
// frontend branches the three cases without parsing Error. StoredBytes is the
// encoded stream length (the compressed size in the PDF); DecodedBytes is the
// raw size the declared geometry implies once decoded (0 when unknown).
//
// The sample-interpretation fields (Decode through SampleInterpretation) report
// whether the samples are read inverted, and they carry no omitempty: JSON is a
// contract, so an absent /Decode emits "decode": null rather than vanishing.
type ImageData struct {
	NodeID           string `json:"nodeId"`
	ObjectRef        string `json:"objectRef"`
	MimeType         string `json:"mimeType"`
	Base64           string `json:"base64"`
	Width            int    `json:"width"`
	Height           int    `json:"height"`
	ColorSpace       string `json:"colorSpace"`
	BitsPerComponent int    `json:"bitsPerComponent"`
	Filter           string `json:"filter"`
	Kind             string `json:"kind"`
	ThumbWidth       int    `json:"thumbWidth"`
	ThumbHeight      int    `json:"thumbHeight"`
	StoredBytes      int64  `json:"storedBytes"`
	DecodedBytes     int64  `json:"decodedBytes"`

	// Decode is the /Decode array as written, nil when the key is absent or the
	// array was rejected as malformed (a rejection also appends to Warning).
	Decode []float64 `json:"decode"`
	// ImageMask is the /ImageMask flag: a stencil mask carries no /ColorSpace and
	// one 1-bit sample per pixel.
	ImageMask bool `json:"imageMask"`
	// SMask reports the image /SMask as presence plus its object reference; the
	// mask image itself is never dereferenced. The pointer carries three states
	// a plain string would collapse into two: nil for an absent key, a pointer to
	// "" for a key present with no reference to report (a direct stream, or the
	// /None name writers borrow from the ExtGState soft-mask entry), and a
	// pointer to "N G R" otherwise.
	SMask *string `json:"smask"`
	// AdobeMarker is one of the AdobeMarker* discriminators for the Adobe APP14
	// outcome. It is empty when the walk was never reached, which means the image
	// dictionary itself was never read: the node is not an image XObject.
	AdobeMarker string `json:"adobeMarker"`
	// AdobeTransform is the Adobe APP14 transform byte (0 none, 1 YCbCr,
	// 2 YCCK), non-nil only when AdobeMarker is AdobeMarkerPresent. It is
	// evidence shown beside the verdict and never an input to it.
	AdobeTransform *int `json:"adobeTransform"`
	// SampleInterpretation is the verdict joining Decode and AdobeMarker into one
	// answer. Empty on the same reads that leave AdobeMarker empty.
	SampleInterpretation string `json:"sampleInterpretation"`

	Warning string `json:"warning"`
	Error   string `json:"error"`
}

// ImageDescription is the decode-free pre-decode estimate for an image XObject:
// the geometry read from the dictionary and the decoded size that geometry
// implies. It lets the frontend warn before an expensive decode without a byte
// being inflated. EstimatedBytes is the honest decoded size the declared
// geometry implies, not the ceiling.
type ImageDescription struct {
	NodeID         string `json:"nodeId"`
	ObjectRef      string `json:"objectRef"`
	Width          int    `json:"width"`
	Height         int    `json:"height"`
	ColorSpace     string `json:"colorSpace"`
	EstimatedBytes int64  `json:"estimatedBytes"`
	Warning        string `json:"warning"`
	Error          string `json:"error"`
}

// StreamInfo describes the length and filter pipeline of a PDF stream.
type StreamInfo struct {
	Length  int64    `json:"length"`
	Filters []string `json:"filters"`
}

// Token is a single lexical token from a content stream. Value is the source
// text; in a name, each byte that is not valid UTF-8 is written "#xx".
type Token struct {
	Type  string `json:"type"`
	Value string `json:"value"`
	Line  int    `json:"line"`
	Col   int    `json:"col"`
}

// ReverseRef describes one inbound dict-graph edge pointing at an object:
// which indirect object contains the reference, where inside it the reference
// lives (dict-key/array-index path), and the parent's /Type if present.
// Used to power the right-panel "Referenced by" section.
//
// The ParentType *string pointer (NOT string) is load-bearing: nil means
// "key absent" so the frontend can omit the column, while a non-nil pointer
// to "" means "key present with empty value" -- a distinction a non-pointer
// type would erase.
type ReverseRef struct {
	ParentNodeID string  `json:"parentNodeId"`         // obj:<gen>:<num> for NAVIGATE_TO_REF
	ParentRef    string  `json:"parentRef"`            // "<num> <gen> R"
	ParentType   *string `json:"parentType,omitempty"` // /Type value when present; nil when key absent
	Path         string  `json:"path"`                 // e.g. "/Kids[3]" or "/Resources /Font /F1"
	ParentPath   string  `json:"parentPath"`           // root-relative path to ParentRef (BFS discovery), "" for the catalog
}

// FontDetail is the consolidated font inspection payload returned by
// Inspector.GetFontDetail. Mirrors the metadata + encoding + ToUnicode +
// FontDescriptor structure that PDF debuggers (iText RUPS, PDFBox) surface
// for /Type /Font dicts.
//
// Descendant is non-nil only for composite (/Subtype /Type0) fonts and
// recursively carries the same shape for the descendant CIDFont. ToUnicodeError
// is the partial-success signal: when the CMap stream exists but the bfchar /
// bfrange scanner returns an error, ToUnicodeMappings is empty and the field
// holds the parse error so the frontend can show a warning instead of blanking
// the panel.
type FontDetail struct {
	NodeID            string               `json:"nodeId"`
	ObjectRef         string               `json:"objectRef"`
	Subtype           string               `json:"subtype"`
	BaseFont          string               `json:"baseFont"`
	FirstChar         int                  `json:"firstChar"`
	LastChar          int                  `json:"lastChar"`
	EncodingName      string               `json:"encodingName"`
	BaseEncoding      string               `json:"baseEncoding"`
	Differences       []EncodingDifference `json:"differences"`
	ToUnicodeMappings []ToUnicodeMapping   `json:"toUnicodeMappings"`
	ToUnicodeError    string               `json:"toUnicodeError"`
	Embedded          bool                 `json:"embedded"`
	FontDescriptor    *FontDescriptorInfo  `json:"fontDescriptor"`
	Descendant        *FontDetail          `json:"descendant"`
	// CIDSystemInfo / CIDToGIDMap / DefaultWidth populate only for CIDFont
	// descendants (Subtype CIDFontType0 or CIDFontType2). Zero values on
	// non-CID fonts are inert; the frontend renders rows conditionally.
	CIDSystemInfo *CIDSystemInfo `json:"cidSystemInfo"`
	CIDToGIDMap   string         `json:"cidToGIDMap"`
	DefaultWidth  int            `json:"defaultWidth"`
	// MappingRows is the assembled per-code mapping table: the
	// JOIN of Differences (glyph name) and ToUnicodeMappings (unicode + literal
	// text) over the union of declared codes. Assembled, never re-parsed.
	MappingRows []FontMappingRow `json:"mappingRows"`
	// Health carries the coverage/health diagnostic signals.
	// Always populated, even on a malformed ToUnicode (the signals reflect
	// whatever parsed).
	Health *FontHealth `json:"health"`
}

// FontMappingRow is one assembled row in the per-code font mapping table. It is
// the JOIN of an /Encoding /Differences entry (GlyphName) and a /ToUnicode CMap
// entry (Unicode, UnicodeText) keyed by character code. Either side may be empty
// when a code is declared in only one of the two sources. There is no single
// existing type spanning these fields, so this row type is defined explicitly.
type FontMappingRow struct {
	Code        int    `json:"code"`        // character code
	CodeHex     string `json:"codeHex"`     // "0x41" form
	GlyphName   string `json:"glyphName"`   // from /Differences, "" if none
	Unicode     string `json:"unicode"`     // "U+XXXX" from ToUnicode, "" if none
	UnicodeText string `json:"unicodeText"` // literal glyph string, "" if none
}

// FontHealth carries the coverage/health diagnostic signals for a font.
// These surface the classic text-extraction failure modes
// explicitly rather than leaving the user to infer them.
type FontHealth struct {
	// DeclaredCodeCount is the count of distinct declared codes (the union of
	// Differences and ToUnicode codes) -- the "complete" denominator.
	DeclaredCodeCount int `json:"declaredCodeCount"`
	// ToUnicodeMissing is true when the font has no usable /ToUnicode CMap:
	// absent entirely, or present but unparseable (ToUnicodeError set). In both
	// cases extraction has no code-to-Unicode coverage.
	ToUnicodeMissing bool `json:"toUnicodeMissing"`
	// IdentityWithoutToUnicode flags an Identity (Identity-H/V) encoding with no
	// usable ToUnicode -- the classic "copy yields gibberish" case.
	IdentityWithoutToUnicode bool `json:"identityWithoutToUnicode"`
	// EncodingWithoutToUnicodeCodes lists codes present in /Differences but
	// absent from /ToUnicode -- extraction will fail for each.
	EncodingWithoutToUnicodeCodes []int `json:"encodingWithoutToUnicodeCodes"`
}

// CIDSystemInfo carries the /Registry /Ordering /Supplement triplet from a
// CIDFont's /CIDSystemInfo dict. These are surfaced in the "Descendant
// Font" section so users can identify the character collection.
type CIDSystemInfo struct {
	Registry   string `json:"registry"`
	Ordering   string `json:"ordering"`
	Supplement int    `json:"supplement"`
}

// EncodingDifference is one entry in an /Encoding /Differences table: a
// character code mapped to a glyph name (e.g. 32 -> "/space").
type EncodingDifference struct {
	Code      int    `json:"code"`
	GlyphName string `json:"glyphName"`
}

// ToUnicodeMapping is one row in a font's /ToUnicode CMap: character code
// mapped to its Unicode form (U+XXXX, possibly multi-codepoint for ligatures)
// plus the literal glyph string suitable for display. Glyph is blanked for
// codepoints in C0/C1 control, surrogate, or PUA ranges.
type ToUnicodeMapping struct {
	Code    int    `json:"code"`
	Unicode string `json:"unicode"`
	Glyph   string `json:"glyph"`
}

// FontDescriptorInfo summarizes a /FontDescriptor dict: name, decoded /Flags
// bits, the standard metric fields, and which of /FontFile, /FontFile2, or
// /FontFile3 carries the embedded font program (with a Subtype-derived
// FontFileFormat string for /FontFile3 dispatch).
type FontDescriptorInfo struct {
	NodeID         string    `json:"nodeId"`
	ObjectRef      string    `json:"objectRef"`
	FontName       string    `json:"fontName"`
	Flags          int       `json:"flags"`
	FlagNames      []string  `json:"flagNames"`
	ItalicAngle    float64   `json:"italicAngle"`
	Ascent         float64   `json:"ascent"`
	Descent        float64   `json:"descent"`
	CapHeight      float64   `json:"capHeight"`
	StemV          float64   `json:"stemV"`
	FontBBox       []float64 `json:"fontBBox"`
	FontFileFormat string    `json:"fontFileFormat"`
	FontFileSize   int       `json:"fontFileSize"`
}

// FontResourceMap is the payload returned by Inspector.GetFontResourceMap
// when the iconHint='font' heuristic resolves to a /Resources /Font dict
// rather than a /Type /Font dict. Each entry summarizes one font referenced
// by the resource map; entries are sorted alphabetically by Name so the
// frontend table renders in stable order.
type FontResourceMap struct {
	NodeID  string            `json:"nodeId"`
	Entries []FontRosterEntry `json:"entries"`
}

// FontView is the unified payload returned by Inspector.GetFontView. It
// disambiguates server-side whether a node resolves to a /Type /Font dict
// (Kind=="detail"), a /Resources /Font roster (Kind=="roster"), or neither
// (Kind=="neither"), so the frontend issues exactly one call per click and
// "this isn't a font" never produces an error log on the Wails binding layer.
type FontView struct {
	Kind   string           `json:"kind"`
	Detail *FontDetail      `json:"detail"`
	Roster *FontResourceMap `json:"roster"`
}

// FontRosterEntry is one row in a /Resources /Font roster: the resource-map
// key (e.g. "F1"), the resolved /Type /Font dict's node ID, and a thin
// summary suitable for the FontRosterPreview table. Unresolved is set when
// the resolved value is not a Font dict; the entry still renders (Name +
// red pill) so users can see the resource-map shape, but it isn't clickable.
type FontRosterEntry struct {
	Name            string `json:"name"`
	NodeID          string `json:"nodeId"`
	ObjectRef       string `json:"objectRef"`
	BaseFont        string `json:"baseFont"`
	Subtype         string `json:"subtype"`
	EncodingSummary string `json:"encodingSummary"`
	Embedded        bool   `json:"embedded"`
	Unresolved      bool   `json:"unresolved"`
}

// XRefTable is the document-level cross-reference table payload returned by
// Inspector.GetXRefTable.
type XRefTable struct {
	TabID   string      `json:"tabId"`
	Entries []XRefEntry `json:"entries"` // sorted by ObjNum asc, then Gen asc
}

// XRefEntry is one row in the XRefTable view: object number, generation,
// status, and the on-disk byte offset (for in-use entries) or the host
// object stream number (for compressed entries). The frontend renders free
// entries as non-clickable. Status is the load-bearing IPC contract: "in-use"
// / "free" / "in-objstm" -- frontend pills key off these literals.
type XRefEntry struct {
	ObjNum     int    `json:"objNum"`
	Gen        int    `json:"gen"`
	Status     string `json:"status"`     // "in-use" | "free" | "in-objstm"
	Offset     int64  `json:"offset"`     // -1 when Status != "in-use" (caller renders "-")
	HostObjStm int    `json:"hostObjStm"` // host /ObjStm object number when Status == "in-objstm"; 0 otherwise (caller renders "-")
	NodeID     string `json:"nodeID"`     // "obj:<gen>:<num>" for in-use and in-objstm; "" for free
}

// PlainTextDocument is the document-level Latin-1-decoded bytes payload
// returned by Inspector.GetPlainText. Latin-1 is a deliberate choice over
// UTF-8 because UTF-8 decode would inject replacement characters for valid
// PDF byte sequences inside stream contents; Latin-1 is lossless byte-for-byte
// (every byte maps to a Unicode codepoint U+0000-U+00FF). There are no
// Truncated or CapBytes fields: the load is a single uncapped lazy read.
type PlainTextDocument struct {
	TabID      string `json:"tabId"`
	Content    string `json:"content"`    // Latin-1-decoded full-file bytes
	TotalBytes int64  `json:"totalBytes"` // file size on disk in bytes
}

// DocumentInfo summarizes an opened PDF document for the frontend.
type DocumentInfo struct {
	TabID     string `json:"tabId"`
	FileName  string `json:"fileName"`
	FilePath  string `json:"filePath"`
	PageCount int    `json:"pageCount"`
	FileSize  int64  `json:"fileSize"`
	Error     string `json:"error"`
	// AuthenticatedAs is how the open authenticated: AuthenticatedAsNone,
	// AuthenticatedAsUser or AuthenticatedAsOwner.
	AuthenticatedAs string `json:"authenticatedAs"`
}

// Values of DocumentInfo.AuthenticatedAs.
const (
	// AuthenticatedAsNone is an unencrypted file.
	AuthenticatedAsNone = "none"
	// AuthenticatedAsUser is an encrypted file opened with its user password.
	AuthenticatedAsUser = "user"
	// AuthenticatedAsOwner is an encrypted file opened with its owner password.
	AuthenticatedAsOwner = "owner"
)

// StructureReport is the tagged-structure dump returned by
// Inspector.GetStructure: the structure tree from /StructTreeRoot, and per
// numbered page the ParentTree array next to the MCIDs found in the page's
// content streams. Anything malformed is reported on the row it belongs to;
// Problems holds findings with no row of their own. Refs are "N G R" strings.
type StructureReport struct {
	HasStructTree     bool               `json:"hasStructTree"`
	RootRef           string             `json:"rootRef"`           // "" when direct or absent
	HasParentTree     bool               `json:"hasParentTree"`     // root /ParentTree present
	ParentTreeRef     string             `json:"parentTreeRef"`     // "" when direct or absent
	Marked            *bool              `json:"marked"`            // catalog /MarkInfo /Marked; nil when absent
	DocLang           string             `json:"docLang"`           // catalog /Lang, decoded
	ParentTreeNextKey *int               `json:"parentTreeNextKey"` // nil when absent
	RoleMap           []RoleMapEntry     `json:"roleMap"`           // in key order
	Elements          []*StructKid       `json:"elements"`          // the root's /K, in order
	Pages             []*StructPage      `json:"pages"`             // every numbered page
	OtherParentTree   []ParentTreeEntry  `json:"otherParentTree"`   // ParentTree keys no page's /StructParents names
	Problems          []StructureProblem `json:"problems"`          // findings with no row of their own
	Counts            StructureCounts    `json:"counts"`

	// Each holds the problem that left part of the document unread, or "".
	pagesIncomplete      string            // pages the page-tree walk did not list
	unreadPages          []*PageIndexEntry // page-tree nodes that exist but cannot be read
	rootNotDict          string            // /StructTreeRoot is not a dictionary
	rootReadFailed       string            // the root's read failed part way
	parentTreeIncomplete string            // ParentTree entries that were not read

	// roleMapNotName maps each printed /RoleMap key whose value is not a name
	// to that value's kind ("a string", "an integer", ...).
	roleMapNotName map[string]string

	// Set only when the walk reads namespaces.
	namespacesErr string    // the read of /Namespaces failed
	nsProblems    []ruleHit // findings on namespace dictionaries, in walk order
}

// RoleMapEntry is one /RoleMap mapping from a structure type to another.
type RoleMapEntry struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// StructKid is one /K entry. Kind is "element", "mcid", "mcr", "objr" or
// "error"; an error kid carries only Err.
type StructKid struct {
	Kind           string      `json:"kind"`
	Element        *StructElem `json:"element,omitempty"` // kind "element"
	MCID           *int        `json:"mcid,omitempty"`    // kinds "mcid", "mcr"
	Page           int         `json:"page"`              // effective page number; 0 when unknown
	PageInherited  bool        `json:"pageInherited"`     // page not from the kid's own /Pg
	StmRef         string      `json:"stmRef,omitempty"`  // kind "mcr" with /Stm
	ObjRef         string      `json:"objRef,omitempty"`  // kind "objr": /Obj
	ObjType        string      `json:"objType,omitempty"` // kind "objr": "Annot/Link", "XObject/Form", ...
	Err            string      `json:"error,omitempty"`
	index          int         // position in the /K array, counting null entries
	owner          string      // kind "objr": claiming element's ref; "" for the root, directElement for a direct element
	objErr         string      // kind "objr": why /Obj is unusable; "" when it names a dictionary or stream
	objNodeID      string      // kind "objr": tree node ID of /Obj; "" when /Obj is not a reference
	link           string      // kind "objr": why /Obj's /StructParent does not lead back to owner; "" when it does or objErr is set
	linkMissingKey bool        // kind "objr": /StructParent is not a key of the ParentTree as read

	// Set on the kind "error" of a /K entry that could not be read: why, and
	// the entry's reference and tree node ID ("" when it is direct).
	readErr, readRef, readNodeID string
}

// StructElem is one structure element. Text fields are decoded text strings;
// Alt, ActualText and E are nil when absent, so an empty value is visible.
type StructElem struct {
	Ref           string       `json:"ref"` // "" for a direct dictionary
	NodeID        string       `json:"nodeId"`
	S             string       `json:"s"`       // /S as written; "" when absent or not a name
	MappedS       string       `json:"mappedS"` // /S followed through /RoleMap; "" when not mapped
	PgRef         string       `json:"pgRef"`   // own /Pg ref; "" when absent
	Page          int          `json:"page"`    // own /Pg, else nearest ancestor's; 0 when none or not a page
	PageInherited bool         `json:"pageInherited"`
	Title         string       `json:"title,omitempty"` // /T
	Lang          string       `json:"lang,omitempty"`
	Alt           *string      `json:"alt,omitempty"`
	ActualText    *string      `json:"actualText,omitempty"`
	E             *string      `json:"e,omitempty"`
	Kids          []*StructKid `json:"kids"`
	Err           string       `json:"error,omitempty"`
	sErr          string       // why /S is unusable; "" when S is set or /S was not read
	readErr       string       // the guarded read of the element failed
	kidsUnread    bool         // the read failed before all of /K was walked
	roleReadErr   string       // why the /RoleMap entries the element's type needs could not be read; "" when the walk reads namespaces
	roleErr       string       // why the /RoleMap walk of /S stopped (cycle, empty name); "" otherwise
	roleNames     []string     // printed names of the /RoleMap walk that struct-type-standard reads (see roleWalk.keyNames); nil when S is ""

	// Set only when the walk reads namespaces.
	nsErr       string // why /NS is not a reference to a namespace dictionary; "" when it is, or is absent
	nsRead      bool   // /NS was read, or is absent
	nsReadErr   string // the guarded read of /NS or the type walk failed
	nsTargetErr string // the first unusable /RoleMapNS target namespace in a direct namespace dictionary; "" when there is none
	nsTypeErr   string // why the type is not standard in its namespace, as a clause after the element's name; "" when it is
	nsWalked    bool   // nsTypeErr was decided
	nsNeeded    string // without /NS, the PDF 2.0 type that /S is or maps to; "" when there is none or the type has a finding
}

// StructPage is one numbered page of a StructureReport: its ParentTree array
// (through /StructParents), its content streams' marked-content counts, every
// MCID marked in them, and the per-MCID alignment of those three sources.
type StructPage struct {
	PageNum       int              `json:"pageNum"`
	Ref           string           `json:"ref"`
	StructParents *int             `json:"structParents"`             // nil when absent
	ParentTree    []ParentTreeSlot `json:"parentTree"`                // the array at that key, index = MCID
	ParentTreeErr string           `json:"parentTreeError,omitempty"` // key missing, value not an array, ...
	Streams       []MarkedStream   `json:"streams"`                   // one per /Contents stream, in order
	ContentMCIDs  []ContentMCID    `json:"contentMcids"`              // every BDC carrying an MCID, in content order
	Alignment     []MCIDAlignment  `json:"alignment"`                 // ascending MCID
	Err           string           `json:"error,omitempty"`           // page unreadable, /Contents malformed
	nodeID        string           // "" for a direct page dictionary
}

// ParentTreeSlot is one entry of a page's ParentTree array: the element that
// owns the content item with that MCID. ElementRef is "" for a null slot.
type ParentTreeSlot struct {
	MCID       int    `json:"mcid"`
	ElementRef string `json:"elementRef"`
	S          string `json:"s"`
	Err        string `json:"error,omitempty"`
}

// MarkedStream is the marked-content balance of one content stream. Depth is
// the number of open marked-content sequences, carried from one stream of a
// page to the next, so only the page's last stream's DepthAtEnd shows a
// sequence left open.
type MarkedStream struct {
	Ref        string `json:"ref"`
	Opens      int    `json:"opens"`           // BMC + BDC
	Closes     int    `json:"closes"`          // EMC
	DepthAtEnd int    `json:"depthAtEnd"`      // depth after this stream
	MinDepth   int    `json:"minDepth"`        // lowest depth reached; negative when an EMC had nothing to close
	Err        string `json:"error,omitempty"` // decode failure: the stream is not scanned
	nodeID     string
}

// ContentMCID is one BDC in a page's content whose property list carries an
// /MCID, or whose operands or property list could not be read. MCID is -1
// when it could not be read; a row with MCID 0 or more counts in the
// alignment even when Err is set (an inline property list with no closing
// ">>"). Stream, Line and Col locate the BDC's tag operand, which may sit in
// an earlier stream than the operator.
type ContentMCID struct {
	MCID       int    `json:"mcid"`
	Tag        string `json:"tag"`    // the BDC tag name, e.g. "P"
	Stream     int    `json:"stream"` // index into StructPage.Streams
	Line       int    `json:"line"`
	Col        int    `json:"col"`
	Depth      int    `json:"depth"`           // marked-content depth of this BDC, 1 = outermost
	ParentMCID *int   `json:"parentMcid"`      // innermost enclosing open sequence with an MCID; nil when none
	Err        string `json:"error,omitempty"` // property-list name not found, /MCID not an integer, ...
}

// MCIDAlignment lines up one MCID of a page across the content streams, the
// page's ParentTree array and the structure tree. Consistent is true exactly
// when the content marks it once, the ParentTree slot names an element, and
// that element is the only tree element claiming it.
type MCIDAlignment struct {
	MCID              int      `json:"mcid"`
	ContentCount      int      `json:"contentCount"`
	ParentTreeElement string   `json:"parentTreeElement"` // "" for no slot, a null slot or a slot with an error
	ParentTreeS       string   `json:"parentTreeS"`
	TreeElements      []string `json:"treeElements"` // refs of elements whose /K names this MCID on this page; "(direct)" for a direct element
	Consistent        bool     `json:"consistent"`
}

// ParentTreeEntry is a ParentTree key that no page's /StructParents names,
// typically an annotation's or XObject's /StructParent. An array value is
// not read and carries Note instead of ElementRef: it may be a Form
// XObject's /StructParents entry.
type ParentTreeEntry struct {
	Key        int    `json:"key"`
	ElementRef string `json:"elementRef"`
	S          string `json:"s"`
	Note       string `json:"note,omitempty"`
	Err        string `json:"error,omitempty"`
}

// StructureProblem is a finding with no row of its own: Where names the
// object or number-tree node, Message what is wrong with it.
type StructureProblem struct {
	Where   string `json:"where"`
	Message string `json:"message"`
}

// StructureCounts totals the structure tree and the content MCIDs.
type StructureCounts struct {
	Elements     int `json:"elements"`
	MCIDKids     int `json:"mcidKids"`
	MCRKids      int `json:"mcrKids"`
	OBJRKids     int `json:"objrKids"`
	ErrorKids    int `json:"errorKids"`
	ContentMCIDs int `json:"contentMcids"`
}
