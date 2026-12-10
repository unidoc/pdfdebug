package pdfcore

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// GetTreeRoot returns the top-level catalog node for the document in tabID.
func (ins *Inspector) GetTreeRoot(tabID string) (*TreeNode, error) {
	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	// Serialize pdfcpu access (Catalog reads XRefTable state).
	doc.pdfMu.Lock()
	defer doc.pdfMu.Unlock()

	var rootDict pdfcpu_types.Dict
	err = safeCall(func() error {
		var e error
		rootDict, e = doc.PDFContext.Catalog()
		return e
	})
	if err != nil {
		return nil, wrapPDFError(err)
	}

	if rootDict == nil {
		return nil, wrapPDFError(fmt.Errorf("catalog dictionary is nil"))
	}

	// Surface the catalog's indirect-ref form when the trailer's /Root pointer
	// is available, so the tree root row carries [N G R] like every other
	// indirect object.
	objectRef := ""
	if rootRef, ok := catalogIndirectRef(doc); ok {
		objectRef = fmt.Sprintf("%d %d R", rootRef.ObjectNumber.Value(), rootRef.GenerationNumber.Value())
	}

	return &TreeNode{
		ID:          "root",
		Label:       "Catalog",
		RawKey:      "",
		NodeType:    "dict",
		ValueType:   "",
		HasChildren: len(rootDict) > 0,
		ChildCount:  len(rootDict),
		IconHint:    "catalog",
		ObjectRef:   objectRef,
		TypeName:    extractTypeName(rootDict),
	}, nil
}

// extractTypeName returns the literal /Type value of a dict (or wrapped
// stream-dict), "" when the key is absent. Strict: no inference from /Subtype
// or any other heuristic -- only the /Type name is reported, printed through
// nameText.
func extractTypeName(obj pdfcpu_types.Object) string {
	d := asDict(obj)
	if d == nil {
		return ""
	}
	v, ok := d["Type"]
	if !ok {
		return ""
	}
	name, ok := v.(pdfcpu_types.Name)
	if !ok {
		return ""
	}
	return nameText(string(name))
}

// GetChildren returns the immediate child tree nodes for a given node ID.
func (ins *Inspector) GetChildren(tabID string, nodeID string) ([]*TreeNode, error) {
	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	// Serialize pdfcpu access. resolveNodeObject + buildChildren both
	// dereference indirect refs through pdfcpu.
	doc.pdfMu.Lock()
	defer doc.pdfMu.Unlock()

	var obj pdfcpu_types.Object
	err = safeCall(func() error {
		var e error
		obj, e = resolveNodeObject(doc, nodeID)
		return e
	})
	if err != nil {
		return nil, wrapPDFError(fmt.Errorf("failed to resolve node %q: %w", nodeID, err))
	}

	return buildChildren(doc, nodeID, obj), nil
}

// maxRefDepth guards against circular IndirectRef chains in malformed PDFs.
// Retained for buildChildren / page-tree expansion (the depth-cap removals in
// buildReachableSet and findPathToObject do NOT change this
// caller: buildChildren has no visited-set and relies on the cap to break
// cycles at recursion time).
const maxRefDepth = 32

func buildChildren(doc *DocumentState, parentID string, obj pdfcpu_types.Object) []*TreeNode {
	return buildChildrenDepth(doc, parentID, obj, 0)
}

func buildChildrenDepth(doc *DocumentState, parentID string, obj pdfcpu_types.Object, depth int) []*TreeNode {
	switch v := obj.(type) {
	case pdfcpu_types.Dict:
		return buildDictChildren(doc, parentID, v)
	case pdfcpu_types.StreamDict:
		return buildDictChildren(doc, parentID, v.Dict)
	case pdfcpu_types.ObjectStreamDict:
		return buildDictChildren(doc, parentID, v.StreamDict.Dict)
	case pdfcpu_types.XRefStreamDict:
		return buildDictChildren(doc, parentID, v.StreamDict.Dict)
	case pdfcpu_types.Array:
		return buildArrayChildren(doc, parentID, v, inheritsBinaryCarveOut(doc, parentID))
	case pdfcpu_types.IndirectRef:
		if depth >= maxRefDepth {
			return []*TreeNode{makeErrorNode(fmt.Sprintf("error:%s:depth", parentID), "", fmt.Errorf("circular reference detected (depth %d)", depth))}
		}
		var resolved pdfcpu_types.Object
		err := safeCall(func() error {
			var e error
			resolved, e = doc.PDFContext.Dereference(v)
			return e
		})
		if err != nil {
			return []*TreeNode{makeErrorNode(fmt.Sprintf("error:%s:deref", parentID), "", err)}
		}
		if resolved == nil {
			return []*TreeNode{makeErrorNode(fmt.Sprintf("error:%s:null", parentID), "", fmt.Errorf("dangling indirect reference obj:%d:%d", v.ObjectNumber.Value(), v.GenerationNumber.Value()))}
		}
		return buildChildrenDepth(doc, parentID, resolved, depth+1)
	default:
		return []*TreeNode{}
	}
}

func buildDictChildren(doc *DocumentState, parentID string, d pdfcpu_types.Dict) []*TreeNode {
	// Sort keys for deterministic child order across runs
	keys := make([]string, 0, len(d))
	for k := range d {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	nodes := make([]*TreeNode, 0, len(d))
	for _, bareKey := range keys {
		val := d[bareKey]
		var node *TreeNode
		err := safeCall(func() error {
			node = buildChildFromDictEntry(doc, parentID, bareKey, val, d)
			return nil
		})
		if err != nil {
			node = makeErrorNode(fmt.Sprintf("dict:%s:%s", parentID, nodeIDKey(bareKey)), "/"+nameText(bareKey), err)
		}
		nodes = append(nodes, node)
	}
	return nodes
}

func buildChildFromDictEntry(doc *DocumentState, parentID, bareKey string, val pdfcpu_types.Object, parent pdfcpu_types.Dict) *TreeNode {
	if ref, ok := val.(pdfcpu_types.IndirectRef); ok {
		id := fmt.Sprintf("obj:%d:%d", ref.GenerationNumber.Value(), ref.ObjectNumber.Value())
		resolved, label, nodeType, valueType, hasChildren, childCount := resolveRefInfo(doc, ref, bareKey)
		if label == "" {
			label = semanticLabel(bareKey, resolved)
		}
		return &TreeNode{
			ID:          id,
			Label:       label,
			RawKey:      "/" + nameText(bareKey),
			NodeType:    nodeType,
			ValueType:   valueType,
			HasChildren: hasChildren,
			ChildCount:  childCount,
			IconHint:    iconHint(bareKey, nodeType, resolved),
			ObjectRef:   fmt.Sprintf("%d %d R", ref.ObjectNumber.Value(), ref.GenerationNumber.Value()),
			TypeName:    extractTypeName(resolved),
		}
	}

	// The key segment of a dict: ID is the printed key with ':' as #3a;
	// resolveNodeObjectDepth maps it back to the raw key.
	id := fmt.Sprintf("dict:%s:%s", parentID, nodeIDKey(bareKey))
	node := buildTreeNode(id, "/"+nameText(bareKey), bareKey, val, binaryStringKey(parent, bareKey))
	// Inline dicts can still carry a /Type entry; surface it so dedup works for
	// non-indirect dicts too (e.g. /Resources dict inline with /Type).
	node.TypeName = extractTypeName(val)
	return node
}

// nodeIDKey returns the node-ID segment for the bare dict key bareKey: its
// printed form with each ':' written #3a, so parseNodeID's split at the last
// ':' never lands inside a key. nameText output holds no "#3a" of its own
// (a '#' before two hex digits is one byte, and ':' is never escaped), so
// nodeIDKeyText reverses it exactly.
func nodeIDKey(bareKey string) string {
	return strings.ReplaceAll(nameText(bareKey), ":", "#3a")
}

// nodeIDKeyText returns the printed key a node-ID segment from nodeIDKey
// stands for.
func nodeIDKeyText(seg string) string {
	return strings.ReplaceAll(seg, "#3a", ":")
}

func resolveRefInfo(doc *DocumentState, ref pdfcpu_types.IndirectRef, bareKey string) (pdfcpu_types.Object, string, string, string, bool, int) {
	var resolved pdfcpu_types.Object
	err := safeCall(func() error {
		var e error
		resolved, e = doc.PDFContext.Dereference(ref)
		return e
	})
	if err != nil {
		return nil, "", "ref", "reference", true, -1
	}
	if resolved == nil {
		return nil, "", "ref", "reference", true, -1
	}

	nodeType, valueType, hasChildren, childCount := classifyObject(resolved)
	label := semanticLabel(bareKey, resolved)
	return resolved, label, nodeType, valueType, hasChildren, childCount
}

func buildArrayChildren(doc *DocumentState, parentID string, arr pdfcpu_types.Array, binary bool) []*TreeNode {
	nodes := make([]*TreeNode, 0, len(arr))
	for i, elem := range arr {
		var node *TreeNode
		err := safeCall(func() error {
			if ref, ok := elem.(pdfcpu_types.IndirectRef); ok {
				id := fmt.Sprintf("obj:%d:%d", ref.GenerationNumber.Value(), ref.ObjectNumber.Value())
				resolved, label, nodeType, valueType, hasChildren, childCount := resolveRefInfo(doc, ref, "")
				if label == "" {
					label = fmt.Sprintf("[%d]", i)
				}
				node = &TreeNode{
					ID:          id,
					Label:       label,
					RawKey:      fmt.Sprintf("[%d]", i),
					NodeType:    nodeType,
					ValueType:   valueType,
					HasChildren: hasChildren,
					ChildCount:  childCount,
					IconHint:    iconHint("", nodeType, resolved),
					ObjectRef:   fmt.Sprintf("%d %d R", ref.ObjectNumber.Value(), ref.GenerationNumber.Value()),
					TypeName:    extractTypeName(resolved),
				}
			} else {
				id := fmt.Sprintf("arr:%s:%d", parentID, i)
				node = buildTreeNode(id, fmt.Sprintf("[%d]", i), "", elem, binary)
				node.TypeName = extractTypeName(elem)
			}
			return nil
		})
		if err != nil {
			node = makeErrorNode(fmt.Sprintf("arr:%s:%d", parentID, i), fmt.Sprintf("[%d]", i), err)
		}
		nodes = append(nodes, node)
	}
	return nodes
}

// buildTreeNode assembles one tree node. binary marks a carved-out
// binary-carrying string, whose bytes are summarized rather than decoded.
func buildTreeNode(id, rawKey, bareKey string, obj pdfcpu_types.Object, binary bool) *TreeNode {
	nodeType, valueType, hasChildren, childCount := classifyObject(obj)
	// An array element under a carved-out key (a signature /Cert array) reaches
	// the walker with no key of its own and carries its value in the label. It
	// is summarized instead of, not after, semanticLabel: decoding and escaping
	// a certificate chain only to discard the result is work proportional to
	// the blob.
	label := ""
	if binary && bareKey == "" && isStringObject(obj) {
		label = binaryStringSummary(obj)
	} else {
		label = semanticLabel(bareKey, obj)
	}
	if label == "" {
		label = rawKey
	}
	node := &TreeNode{
		ID:          id,
		Label:       label,
		RawKey:      rawKey,
		NodeType:    nodeType,
		ValueType:   valueType,
		HasChildren: hasChildren,
		ChildCount:  childCount,
		IconHint:    iconHint(bareKey, nodeType, obj),
	}
	// Every scalar leaf, array element included. An element's Label presents
	// the same value clamped and escaped to fit a row; Value is the whole of
	// it, so a machine reading --json has a way back to the full value.
	// Containers and refs have no scalar to show.
	if nodeType == "scalar" {
		node.Value, node.ValueRaw = scalarNodeValue(obj, binary)
	}
	return node
}

// scalarNodeValue renders a scalar leaf: the display value, and the byte-exact
// counterpart only where it says something the display value does not.
func scalarNodeValue(obj pdfcpu_types.Object, binary bool) (value, raw string) {
	if binary && isStringObject(obj) {
		return binaryStringSummary(obj), ""
	}
	value = scalarText(obj)
	if rawCounterpartNeeded(obj, value) {
		raw = scalarRaw(obj)
	}
	return value, raw
}

// inheritsBinaryCarveOut reports whether a node's own dictionary key carves its
// string content out of decoding, so array elements below it inherit it. A
// signature /Cert may hold an array of strings, and those elements reach the
// walker with no key of their own.
func inheritsBinaryCarveOut(doc *DocumentState, nodeID string) bool {
	kind, parentID, lastPart := parseNodeID(nodeID)
	// An array element answers whatever the array it sits in answers, so a
	// nested /Cert array and a /Cert element selected directly in the detail
	// view agree with the /Cert node itself. Each step strips a segment, so the
	// walk terminates.
	if kind == "arr" {
		return inheritsBinaryCarveOut(doc, parentID)
	}
	if kind != "dict" {
		return false
	}
	if lastPart == "CheckSum" {
		return true
	}
	if lastPart != "Contents" && lastPart != "Cert" {
		return false
	}
	var parent pdfcpu_types.Object
	err := safeCall(func() error {
		var e error
		parent, e = resolveNodeObject(doc, parentID)
		return e
	})
	if err != nil {
		return false
	}
	return isSignatureDict(asDict(parent))
}

func classifyObject(obj pdfcpu_types.Object) (nodeType, valueType string, hasChildren bool, childCount int) {
	switch v := obj.(type) {
	case pdfcpu_types.Dict:
		return "dict", "", true, len(v)
	case pdfcpu_types.StreamDict:
		return "stream", "", true, len(v.Dict)
	case pdfcpu_types.ObjectStreamDict:
		return "stream", "", true, len(v.StreamDict.Dict)
	case pdfcpu_types.XRefStreamDict:
		return "stream", "", true, len(v.StreamDict.Dict)
	case pdfcpu_types.Array:
		return "array", "", true, len(v)
	case pdfcpu_types.IndirectRef:
		return "ref", "reference", true, -1
	case pdfcpu_types.Name:
		return "scalar", "name", false, 0
	case pdfcpu_types.StringLiteral:
		return "scalar", "string", false, 0
	case pdfcpu_types.HexLiteral:
		return "scalar", "string", false, 0
	case pdfcpu_types.Integer:
		return "scalar", "number", false, 0
	case pdfcpu_types.Float:
		return "scalar", "number", false, 0
	case pdfcpu_types.Boolean:
		return "scalar", "boolean", false, 0
	case nil:
		return "scalar", "null", false, 0
	default:
		_ = v
		return "scalar", "", false, 0
	}
}

func semanticLabel(bareKey string, obj pdfcpu_types.Object) string {
	switch bareKey {
	case "Pages":
		return "Pages"
	case "Page":
		return "Page"
	case "Resources":
		return "Resources"
	case "Contents":
		return "Contents"
	case "MediaBox", "CropBox", "BleedBox", "TrimBox", "ArtBox":
		return bareKey
	case "Font":
		return fontLabel(obj)
	case "XObject":
		return "XObject"
	}

	// Check resolved dict for /Type
	if d := asDict(obj); d != nil {
		if typeVal, ok := d["Type"]; ok {
			if name, ok := typeVal.(pdfcpu_types.Name); ok {
				switch string(name) {
				case "Pages":
					return "Pages"
				case "Page":
					return "Page"
				case "Font":
					return fontLabel(obj)
				case "Catalog":
					return "Catalog"
				}
			}
		}
		if subtype, ok := d["Subtype"]; ok {
			if name, ok := subtype.(pdfcpu_types.Name); ok {
				switch string(name) {
				case "Image":
					return "Image"
				case "Form":
					return "Form XObject"
				}
			}
		}
	}

	if bareKey != "" {
		return nameText(bareKey)
	}
	// Only produce a display label for scalars. Container types (dict, array,
	// stream) return "" so buildTreeNode falls back to rawKey (e.g. "[0]").
	switch obj.(type) {
	case pdfcpu_types.Dict, pdfcpu_types.StreamDict,
		pdfcpu_types.ObjectStreamDict, pdfcpu_types.XRefStreamDict,
		pdfcpu_types.Array:
		return ""
	}
	return ClampDisplayValue(scalarText(obj), TreeValueCap)
}

func fontLabel(obj pdfcpu_types.Object) string {
	if d := asDict(obj); d != nil {
		if bf, ok := d["BaseFont"]; ok {
			if name, ok := bf.(pdfcpu_types.Name); ok {
				return "Font: " + nameText(string(name))
			}
		}
	}
	return "Font"
}

func iconHint(bareKey, nodeType string, obj pdfcpu_types.Object) string {
	switch bareKey {
	case "Pages":
		return "pages"
	case "Page":
		return "page"
	case "Font":
		return "font"
	case "Contents":
		return "stream"
	}

	if d := asDict(obj); d != nil {
		if typeVal, ok := d["Type"]; ok {
			if name, ok := typeVal.(pdfcpu_types.Name); ok {
				switch string(name) {
				case "Pages":
					return "pages"
				case "Page":
					return "page"
				case "Font":
					return "font"
				}
			}
		}
		if subtype, ok := d["Subtype"]; ok {
			if name, ok := subtype.(pdfcpu_types.Name); ok {
				if string(name) == "Image" {
					return "image"
				}
			}
		}
	}

	if nodeType == "stream" {
		return "stream"
	}

	return "default"
}

func asDict(obj pdfcpu_types.Object) pdfcpu_types.Dict {
	switch v := obj.(type) {
	case pdfcpu_types.Dict:
		return v
	case pdfcpu_types.StreamDict:
		return v.Dict
	case pdfcpu_types.ObjectStreamDict:
		return v.StreamDict.Dict
	case pdfcpu_types.XRefStreamDict:
		return v.StreamDict.Dict
	default:
		return nil
	}
}

func parseNodeID(nodeID string) (kind string, parentID string, lastPart string) {
	if nodeID == "root" {
		return "root", "", ""
	}

	idx := strings.Index(nodeID, ":")
	if idx < 0 {
		return nodeID, "", ""
	}
	kind = nodeID[:idx]
	rest := nodeID[idx+1:]

	switch kind {
	case "obj":
		// obj:{gen}:{num} - exactly 2 parts
		parts := strings.SplitN(rest, ":", 2)
		if len(parts) == 2 {
			return kind, parts[0], parts[1]
		}
		return kind, rest, ""
	case "dict", "arr":
		// last segment is the key/index, everything before is parentID
		lastColon := strings.LastIndex(rest, ":")
		if lastColon < 0 {
			return kind, "", rest
		}
		return kind, rest[:lastColon], rest[lastColon+1:]
	default:
		return kind, "", rest
	}
}

// maxNodeIDDepth guards against pathological node ID nesting.
const maxNodeIDDepth = 64

func resolveNodeObject(doc *DocumentState, nodeID string) (pdfcpu_types.Object, error) {
	return resolveNodeObjectDepth(doc, nodeID, 0)
}

func resolveNodeObjectDepth(doc *DocumentState, nodeID string, depth int) (pdfcpu_types.Object, error) {
	if depth > maxNodeIDDepth {
		return nil, fmt.Errorf("node ID nesting too deep (>%d) for %q", maxNodeIDDepth, nodeID)
	}

	kind, parentID, lastPart := parseNodeID(nodeID)

	switch kind {
	case "root":
		rootDict, err := doc.PDFContext.Catalog()
		if err != nil {
			return nil, fmt.Errorf("failed to get catalog: %w", err)
		}
		return rootDict, nil

	case "obj":
		gen, err := strconv.Atoi(parentID)
		if err != nil {
			return nil, fmt.Errorf("invalid gen number in node ID %q: %w", nodeID, err)
		}
		num, err := strconv.Atoi(lastPart)
		if err != nil {
			return nil, fmt.Errorf("invalid obj number in node ID %q: %w", nodeID, err)
		}
		ref := pdfcpu_types.IndirectRef{
			ObjectNumber:     pdfcpu_types.Integer(num),
			GenerationNumber: pdfcpu_types.Integer(gen),
		}
		resolved, err := doc.PDFContext.Dereference(ref)
		if err != nil {
			return nil, fmt.Errorf("failed to dereference obj %d gen %d: %w", num, gen, err)
		}
		return resolved, nil

	case "dict":
		parent, err := resolveNodeObjectDepth(doc, parentID, depth+1)
		if err != nil {
			return nil, err
		}
		d := asDict(parent)
		if d == nil {
			return nil, fmt.Errorf("parent %q is not a dict", parentID)
		}
		key, ok := LookupNameKey(d, nodeIDKeyText(lastPart))
		if !ok {
			return nil, fmt.Errorf("key %q not found in dict %q", lastPart, parentID)
		}
		val := d[key]
		// If the value is an IndirectRef, dereference it
		if ref, ok := val.(pdfcpu_types.IndirectRef); ok {
			resolved, err := doc.PDFContext.Dereference(ref)
			if err != nil {
				return nil, fmt.Errorf("failed to dereference dict entry %q: %w", lastPart, err)
			}
			return resolved, nil
		}
		return val, nil

	case "arr":
		parent, err := resolveNodeObjectDepth(doc, parentID, depth+1)
		if err != nil {
			return nil, err
		}
		arr, ok := parent.(pdfcpu_types.Array)
		if !ok {
			return nil, fmt.Errorf("parent %q is not an array", parentID)
		}
		idx, err := strconv.Atoi(lastPart)
		if err != nil {
			return nil, fmt.Errorf("invalid array index in node ID %q: %w", nodeID, err)
		}
		if idx < 0 || idx >= len(arr) {
			return nil, fmt.Errorf("array index %d out of range (len=%d)", idx, len(arr))
		}
		elem := arr[idx]
		if ref, ok := elem.(pdfcpu_types.IndirectRef); ok {
			resolved, err := doc.PDFContext.Dereference(ref)
			if err != nil {
				return nil, fmt.Errorf("failed to dereference array element %d: %w", idx, err)
			}
			return resolved, nil
		}
		return elem, nil

	default:
		return nil, fmt.Errorf("unknown node ID kind %q in %q", kind, nodeID)
	}
}

func makeErrorNode(id, rawKey string, err error) *TreeNode {
	return &TreeNode{
		ID:       id,
		Label:    "Error: " + err.Error(),
		RawKey:   rawKey,
		NodeType: "scalar",
		Error:    err.Error(),
		IconHint: "default",
	}
}
