package pdfcore

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
)

// --- PDF/UA structure report rule checks -------------------------------------

// buildValidateStructure builds the structure report for a validate run. Any
// panic in the walk, a runtime.Error included, becomes the returned error, so
// the structure rules degrade instead of the run failing. buildStructure
// releases pdfMu through defer, so the lock is free after a recovered panic.
func buildValidateStructure(doc *DocumentState, newWalker func(*pdfcpu_model.Context) *structureWalker) (rep *StructureReport, err error) {
	defer func() {
		if rec := recover(); rec != nil {
			rep = nil
			err = fmt.Errorf("%v", rec)
		}
	}()
	return doc.buildStructure(newWalker(doc.PDFContext))
}

// profileReadsStructure reports whether any rule of profile reads the
// structure report.
func profileReadsStructure(profile string) bool {
	for _, r := range ruleRegistry {
		if r.profile == profile && r.checkStructure != nil {
			return true
		}
	}
	return false
}

// asciiText returns s unchanged when it is printable ASCII, else quoted with
// strconv.QuoteToASCII, so text taken from the file keeps messages ASCII.
func asciiText(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return strconv.QuoteToASCII(s)
		}
	}
	return s
}

// objHit is a finding on the object with reference ref ("N G R") and tree
// node nodeID, or a document-level finding when nodeID is empty.
func objHit(ref, nodeID, msg string) ruleHit {
	if nodeID == "" {
		return ruleHit{message: msg}
	}
	return ruleHit{message: msg, objRef: ref, objNodeID: nodeID}
}

// pagesComplete returns an error when the page-tree walk did not list every
// page, so a content rule is not evaluated instead of passing on the pages it
// saw.
func pagesComplete(rep *StructureReport) error {
	if rep.pagesIncomplete != "" {
		return fmt.Errorf("could not read every page: %s", asciiText(rep.pagesIncomplete))
	}
	return nil
}

// unreadPageHits returns one finding per page-tree node that exists but cannot
// be read, saying that what of its pages was not checked.
func unreadPageHits(rep *StructureReport, what string) []ruleHit {
	var hits []ruleHit
	for _, row := range rep.unreadPages {
		hits = append(hits, objHit(fmt.Sprintf("%d %d R", row.ObjNum, row.Gen), row.NodeID, fmt.Sprintf("page tree: %s; %s", asciiText(row.Err), what)))
	}
	return hits
}

// firstUndecodedStream returns the index of the page's first content stream
// that failed to decode, or len(sp.Streams) when every stream decoded. The
// scan stack is unknown from that stream on.
func firstUndecodedStream(sp *StructPage) int {
	for i, ms := range sp.Streams {
		if ms.Err != "" {
			return i
		}
	}
	return len(sp.Streams)
}

// mcidLoc renders the location of a content row as "stream R line L col C".
func mcidLoc(sp *StructPage, c ContentMCID) string {
	ref := "?"
	if c.Stream >= 0 && c.Stream < len(sp.Streams) {
		ref = sp.Streams[c.Stream].Ref
	}
	return fmt.Sprintf("stream %s line %d col %d", ref, c.Line, c.Col)
}

// mcidOccurrences groups a page's content rows with a readable MCID by MCID
// and returns the MCIDs in order of first occurrence with their locations in
// content order.
func mcidOccurrences(sp *StructPage) ([]int, map[int][]string) {
	locs := map[int][]string{}
	var mcids []int
	for _, c := range sp.ContentMCIDs {
		if c.MCID < 0 {
			continue
		}
		if _, seen := locs[c.MCID]; !seen {
			mcids = append(mcids, c.MCID)
		}
		locs[c.MCID] = append(locs[c.MCID], mcidLoc(sp, c))
	}
	return mcids, locs
}

// checkMarkedContentBalance flags, per page, unreadable page content, content
// streams that fail to decode, EMC operators with no open sequence and
// sequences still open at the end of the page's /Contents, which is read as
// one stream (ISO 32000-1 and 32000-2 14.6.1). From a stream that failed to
// decode on, the scan stack is unknown, so later streams of that page are not
// judged for balance and no open-at-end finding is made for it. Page-tree nodes
// that cannot be read come first.
func checkMarkedContentBalance(_ *DocumentState, rep *StructureReport) ([]ruleHit, error) {
	if err := pagesComplete(rep); err != nil {
		return nil, err
	}
	hits := unreadPageHits(rep, "marked content below it not checked")
	for _, sp := range rep.Pages {
		if sp.Err != "" {
			hits = append(hits, objHit(sp.Ref, sp.nodeID, fmt.Sprintf("page %d content could not be read (%s); marked content not checked", sp.PageNum, asciiText(sp.Err))))
		}
		bad := firstUndecodedStream(sp)
		for i, ms := range sp.Streams {
			switch {
			case ms.Err != "":
				hits = append(hits, objHit(ms.Ref, ms.nodeID, fmt.Sprintf("content stream %s of page %d could not be decoded (%s); its marked content was not checked", ms.Ref, sp.PageNum, asciiText(ms.Err))))
			case i < bad && ms.MinDepth < 0:
				hits = append(hits, objHit(sp.Ref, sp.nodeID, fmt.Sprintf("page %d: EMC with no open marked-content sequence (in content stream %s)", sp.PageNum, ms.Ref)))
			}
		}
		if sp.Err == "" && bad == len(sp.Streams) && len(sp.Streams) > 0 {
			if open := sp.Streams[len(sp.Streams)-1].DepthAtEnd; open > 0 {
				hits = append(hits, objHit(sp.Ref, sp.nodeID, fmt.Sprintf("page %d: %d marked-content sequence(s) still open at the end of the page's content", sp.PageNum, open)))
			}
		}
	}
	return hits, nil
}

// checkMCIDUnique flags, per page, every MCID that marks more than one BDC in
// the page's content, listing every occurrence (ISO 32000-1 14.7.4.2;
// ISO 32000-2 14.7.5.2).
func checkMCIDUnique(_ *DocumentState, rep *StructureReport) ([]ruleHit, error) {
	if err := pagesComplete(rep); err != nil {
		return nil, err
	}
	var hits []ruleHit
	for _, sp := range rep.Pages {
		mcids, locs := mcidOccurrences(sp)
		for _, m := range mcids {
			if l := locs[m]; len(l) > 1 {
				hits = append(hits, objHit(sp.Ref, sp.nodeID, fmt.Sprintf("page %d: MCID %d marks %d BDC sequences: %s", sp.PageNum, m, len(l), strings.Join(l, ", "))))
			}
		}
	}
	return hits, nil
}

// checkMCIDInParentTree flags, per page, content MCIDs that do not reach a
// structure element through the page's /StructParents and its ParentTree
// array (ISO 32000-1 14.7.4.4; ISO 32000-2 14.7.5.4), and content whose MCIDs
// could not be checked: a page-tree node or page content that could not be read, a content stream
// that failed to decode, and every BDC whose MCID could not be read. Per page,
// the content that could not be read comes first, then the MCIDs in content
// order, each at its first occurrence. A page-wide cause (no /StructParents, a ParentTree
// entry that is missing or unreadable) is one finding naming every MCID of the
// page in ascending order. A structure tree root whose read failed part way,
// or ParentTree entries that were not read, leave the rule not evaluated.
func checkMCIDInParentTree(_ *DocumentState, rep *StructureReport) ([]ruleHit, error) {
	if err := pagesComplete(rep); err != nil {
		return nil, err
	}
	if rep.rootReadFailed != "" {
		return nil, fmt.Errorf("structure tree root could not be read, so the ParentTree is unknown: %s", asciiText(rep.rootReadFailed))
	}
	if rep.parentTreeIncomplete != "" {
		return nil, fmt.Errorf("the ParentTree could not be read in full, so its entries are unknown: %s", asciiText(rep.parentTreeIncomplete))
	}
	hits := unreadPageHits(rep, "MCIDs below it not checked against the ParentTree")
	for _, sp := range rep.Pages {
		if sp.Err != "" {
			hits = append(hits, objHit(sp.Ref, sp.nodeID, fmt.Sprintf("page %d content could not be read (%s); its MCIDs were not checked against the ParentTree", sp.PageNum, asciiText(sp.Err))))
		}
		for _, ms := range sp.Streams {
			if ms.Err != "" {
				hits = append(hits, objHit(ms.Ref, ms.nodeID, fmt.Sprintf("content stream %s of page %d could not be decoded (%s); its MCIDs were not checked against the ParentTree", ms.Ref, sp.PageNum, asciiText(ms.Err))))
			}
		}
		mcids, locs := mcidOccurrences(sp)
		cause := ""
		switch {
		case sp.ParentTreeErr != "":
			cause = asciiText(sp.ParentTreeErr)
		case sp.StructParents == nil:
			cause = "page has no /StructParents"
		}
		if len(mcids) > 0 && cause != "" {
			sorted := slices.Sorted(slices.Values(mcids))
			list := make([]string, len(sorted))
			for i, m := range sorted {
				list[i] = strconv.Itoa(m)
			}
			hits = append(hits, objHit(sp.Ref, sp.nodeID, fmt.Sprintf("page %d: MCIDs %s not reachable: %s", sp.PageNum, strings.Join(list, ", "), cause)))
		}
		reported := map[int]bool{}
		for _, c := range sp.ContentMCIDs {
			if c.MCID < 0 {
				hits = append(hits, objHit(sp.Ref, sp.nodeID, fmt.Sprintf("page %d: BDC at %s has no readable MCID (%s); not checked against the ParentTree", sp.PageNum, mcidLoc(sp, c), asciiText(c.Err))))
				continue
			}
			m := c.MCID
			if cause != "" || reported[m] {
				continue
			}
			reported[m] = true
			var slot ParentTreeSlot
			if m < len(sp.ParentTree) {
				slot = sp.ParentTree[m]
			}
			if slot.ElementRef != "" && slot.Err == "" {
				continue
			}
			msg := fmt.Sprintf("page %d: MCID %d (%s) has no structure element in ParentTree key %d", sp.PageNum, m, strings.Join(locs[m], ", "), *sp.StructParents)
			if slot.Err != "" {
				msg += ": " + asciiText(slot.Err)
			}
			hits = append(hits, objHit(sp.Ref, sp.nodeID, msg))
		}
	}
	return hits, nil
}

// checkMCIDNotNested flags every BDC carrying an MCID that opens inside
// another open sequence carrying an MCID (ISO 32000-1 14.7.4.1; ISO 32000-2
// 14.7.5.1.1). BMC and MCID-less BDC sequences may wrap one. Rows in or after
// a page's first content stream that failed to decode are not judged, since
// their enclosing sequences are unknown.
func checkMCIDNotNested(_ *DocumentState, rep *StructureReport) ([]ruleHit, error) {
	if err := pagesComplete(rep); err != nil {
		return nil, err
	}
	var hits []ruleHit
	for _, sp := range rep.Pages {
		bad := firstUndecodedStream(sp)
		for _, c := range sp.ContentMCIDs {
			if c.MCID < 0 || c.ParentMCID == nil || c.Stream >= bad {
				continue
			}
			hits = append(hits, objHit(sp.Ref, sp.nodeID, fmt.Sprintf("page %d: MCID %d (%s) is nested inside MCID %d", sp.PageNum, c.MCID, mcidLoc(sp, c), *c.ParentMCID)))
		}
	}
	return hits, nil
}

// standardStructTypes is the set of standard structure types of ISO 32000-1
// 14.8.4 (Tables 333-340), the set PDF/UA-1 role mapping must reach.
var standardStructTypes = map[string]bool{
	"Document": true, "Part": true, "Art": true, "Sect": true, "Div": true, "BlockQuote": true,
	"Caption": true, "TOC": true, "TOCI": true, "Index": true, "NonStruct": true, "Private": true,
	"P": true, "H": true, "H1": true, "H2": true, "H3": true, "H4": true, "H5": true, "H6": true,
	"L": true, "LI": true, "Lbl": true, "LBody": true,
	"Table": true, "TR": true, "TH": true, "TD": true, "THead": true, "TBody": true, "TFoot": true,
	"Span": true, "Quote": true, "Note": true, "Reference": true, "BibEntry": true, "Code": true,
	"Link": true, "Annot": true, "Ruby": true, "RB": true, "RT": true, "RP": true,
	"Warichu": true, "WT": true, "WP": true,
	"Figure": true, "Formula": true, "Form": true,
}

// pdf2StructTypes is the set of standard structure types of the PDF 2.0
// namespace (ISO 32000-2 14.8.4, Tables 364-375) except the numbered headings,
// which isHeadingType matches.
var pdf2StructTypes = map[string]bool{
	"Document": true, "DocumentFragment": true,
	"Part": true, "Sect": true, "Div": true, "Aside": true, "NonStruct": true,
	"P": true, "H": true, "Title": true, "FENote": true, "Sub": true,
	"Lbl": true, "Span": true, "Em": true, "Strong": true, "Link": true, "Annot": true, "Form": true,
	"Ruby": true, "RB": true, "RT": true, "RP": true, "Warichu": true, "WT": true, "WP": true,
	"L": true, "LI": true, "LBody": true,
	"Table": true, "TR": true, "TH": true, "TD": true, "THead": true, "TBody": true, "TFoot": true,
	"Caption": true, "Figure": true, "Formula": true, "Artifact": true,
}

// isHeadingType reports whether name is a numbered heading of the PDF 2.0
// namespace: H and a decimal number of 1 or more with no leading zero.
func isHeadingType(name string) bool {
	digits, ok := strings.CutPrefix(name, "H")
	return ok && digits != "" && digits[0] != '0' && strings.Trim(digits, "0123456789") == ""
}

// eachStructKid calls fn on every kid reached from kids, depth first, with
// the element holding it (nil for the root's kids) and holder, the text that
// names that holder: "the structure tree root", the element's ref, or
// "/K index N of <holder>" for a direct element.
func eachStructKid(kids []*StructKid, parent *StructElem, holder string, fn func(k *StructKid, parent *StructElem, holder string)) {
	for _, k := range kids {
		fn(k, parent, holder)
		if k.Kind != "element" || k.Element == nil {
			continue
		}
		next := k.Element.Ref
		if next == "" {
			next = fmt.Sprintf("/K index %d of %s", k.index, holder)
		}
		eachStructKid(k.Element.Kids, k.Element, next, fn)
	}
}

// elementName names the element of kid k held by holder in a message.
func elementName(k *StructKid, holder string) string {
	if k.Element.Ref != "" {
		return "structure element " + k.Element.Ref
	}
	return fmt.Sprintf("direct structure element at /K index %d of %s", k.index, holder)
}

// rootUnreadable returns an error when the structure tree root is not a
// dictionary or its read failed, so a rule over the tree is not evaluated.
func rootUnreadable(rep *StructureReport) error {
	if msg := cmp.Or(rep.rootNotDict, rep.rootReadFailed); msg != "" {
		return fmt.Errorf("structure tree root could not be read: %s", asciiText(msg))
	}
	return nil
}

// checkStructElemType flags every structure element reached from
// /StructTreeRoot /K whose /S is absent, empty or not a name (ISO 32000-1
// and 32000-2 14.7.2), and, as not checked, every element whose read failed
// before its /S was read, every /K entry that could not be read and every
// element whose /K was not walked in full. A structure tree root that is not a
// dictionary or could not be read leaves the rule not evaluated; an absent
// root, a dangling reference included, is struct-tree-root's finding, not this
// rule's.
func checkStructElemType(_ *DocumentState, rep *StructureReport) ([]ruleHit, error) {
	if err := rootUnreadable(rep); err != nil {
		return nil, err
	}
	var hits []ruleHit
	eachStructKid(rep.Elements, nil, "the structure tree root", func(k *StructKid, _ *StructElem, holder string) {
		if k.readErr != "" {
			at := fmt.Sprintf("/K index %d of %s", k.index, holder)
			if k.readRef != "" {
				at = k.readRef + " at " + at
			}
			hits = append(hits, objHit(k.readRef, k.readNodeID, fmt.Sprintf("%s could not be read (%s); it and everything below it were not checked", at, asciiText(k.readErr))))
			return
		}
		if k.Kind != "element" || k.Element == nil {
			return
		}
		e := k.Element
		if e.kidsUnread && (e.sErr != "" || e.S != "") {
			hits = append(hits, objHit(e.Ref, e.NodeID, fmt.Sprintf("%s could not be read (%s); its /K was not checked in full", elementName(k, holder), asciiText(e.readErr))))
		}
		switch {
		case e.sErr != "":
			hits = append(hits, objHit(e.Ref, e.NodeID, fmt.Sprintf("%s has no usable /S (%s)", elementName(k, holder), asciiText(e.sErr))))
		case e.S == "" && e.readErr != "":
			hits = append(hits, objHit(e.Ref, e.NodeID, fmt.Sprintf("%s could not be read (%s); its /S was not checked", elementName(k, holder), asciiText(e.readErr))))
		}
	})
	return hits, nil
}

// checkStructTypeStandard flags every structure element whose /S, followed
// through /RoleMap, does not end at a standard structure type of ISO 32000-1
// 14.8.4, as ISO 14289-1 7.1 requires: a walk stopped by a /RoleMap cycle or a
// mapping to the empty name, a walk whose first standard type /RoleMap maps
// further, and a walk that reaches no standard type (naming a /RoleMap entry
// whose value is not a name when the walk ends there). At most one finding
// per element, in that order. An element whose read failed before its role walk,
// or whose walk needs a /RoleMap entry that could not be read, is reported as
// not checked. Elements without a usable /S are struct-elem-type's. A
// structure tree root that is not a dictionary or could not be read leaves
// the rule not evaluated.
func checkStructTypeStandard(_ *DocumentState, rep *StructureReport) ([]ruleHit, error) {
	if err := rootUnreadable(rep); err != nil {
		return nil, err
	}
	var hits []ruleHit
	eachStructKid(rep.Elements, nil, "the structure tree root", func(k *StructKid, _ *StructElem, holder string) {
		if k.Kind != "element" || k.Element == nil || k.Element.S == "" {
			return
		}
		e := k.Element
		if e.readErr != "" && len(e.roleNames) == 0 {
			hits = append(hits, objHit(e.Ref, e.NodeID, fmt.Sprintf("%s could not be read (%s); its role mapping was not checked", elementName(k, holder), asciiText(e.readErr))))
			return
		}
		if e.roleReadErr != "" {
			hits = append(hits, objHit(e.Ref, e.NodeID, fmt.Sprintf("%s: %s; its role mapping was not checked", elementName(k, holder), asciiText(e.roleReadErr))))
			return
		}
		path := e.roleNames
		if len(path) == 0 {
			path = []string{e.S}
		}
		at := fmt.Sprintf("%s /S /%s", elementName(k, holder), asciiText(e.S))
		std := slices.IndexFunc(path, func(n string) bool { return standardStructTypes[n] })
		var msg string
		switch {
		case e.roleErr != "":
			msg = fmt.Sprintf("%s: %s", at, asciiText(e.roleErr))
		case std >= 0 && std < len(path)-1:
			msg = fmt.Sprintf("%s reaches the standard structure type /%s, which /RoleMap remaps to /%s", at, path[std], asciiText(path[std+1]))
		case std >= 0:
			return
		case rep.roleMapNotName[path[len(path)-1]] != "":
			last := path[len(path)-1]
			msg = fmt.Sprintf("%s is not a standard structure type and /RoleMap maps /%s to %s, not a name", at, asciiText(last), rep.roleMapNotName[last])
		case e.MappedS == "":
			msg = at + " is not a standard structure type and /RoleMap does not map it"
		default:
			msg = fmt.Sprintf("%s maps to /%s, which is not a standard structure type", at, asciiText(e.MappedS))
		}
		hits = append(hits, objHit(e.Ref, e.NodeID, msg))
	})
	return hits, nil
}

// checkNamespacedStructType flags every structure element whose type, a name
// in the namespace its /NS names, is not standard there and does not reach a
// standard type through /RoleMapNS and /RoleMap (ISO 32000-2 14.7.3, 14.8.6),
// or whose mapping is circular, leads through /RoleMapNS to another type of a
// namespace already met or is longer than maxRoleSteps. /RoleMap may map one
// PDF 1.7 type to another. At most one finding per element. An element
// whose read failed before that was decided is reported as not checked.
// Elements without a usable /S are struct-elem-type's. A structure tree root
// that is not a dictionary or could not be read leaves the rule not evaluated.
func checkNamespacedStructType(_ *DocumentState, rep *StructureReport) ([]ruleHit, error) {
	if err := rootUnreadable(rep); err != nil {
		return nil, err
	}
	var hits []ruleHit
	eachStructKid(rep.Elements, nil, "the structure tree root", func(k *StructKid, _ *StructElem, holder string) {
		if k.Kind != "element" || k.Element == nil || k.Element.S == "" {
			return
		}
		e := k.Element
		switch {
		case e.nsReadErr != "":
			hits = append(hits, objHit(e.Ref, e.NodeID, fmt.Sprintf("%s: /NS or its role mapping could not be read (%s); its structure type was not checked", elementName(k, holder), asciiText(e.nsReadErr))))
		case !e.nsWalked:
			hits = append(hits, objHit(e.Ref, e.NodeID, fmt.Sprintf("%s could not be read (%s); its structure type was not checked", elementName(k, holder), asciiText(e.readErr))))
		case e.nsTypeErr != "":
			hits = append(hits, objHit(e.Ref, e.NodeID, elementName(k, holder)+" "+e.nsTypeErr))
		}
	})
	return hits, nil
}

// checkStructNamespace flags every structure element whose /NS is not a
// reference to a namespace dictionary, whose role mapping goes through a direct
// namespace dictionary with an unusable target namespace, or whose /NS or role
// mapping was not read in full, as not checked, then the namespace dictionaries
// that elements name and that have no /NS string or are not in the root's
// /Namespaces, and those with a /RoleMapNS entry an element reaches whose
// target namespace is not a reference to a dictionary (ISO 32000-2 14.7.2,
// 14.7.4.2, 14.8.6.2). Elements without /NS whose type is, or maps to, one that
// PDF 2.0 has too (ISO 14289-2 8.2.4) give one finding together, on the first of
// them. A structure tree root or /Namespaces that could not be
// read leaves the rule not evaluated.
func checkStructNamespace(_ *DocumentState, rep *StructureReport) ([]ruleHit, error) {
	if err := rootUnreadable(rep); err != nil {
		return nil, err
	}
	if rep.namespacesErr != "" {
		return nil, fmt.Errorf("the structure tree root's /Namespaces could not be read: %s", asciiText(rep.namespacesErr))
	}
	// Elements without the /NS they need: the first, and how many per type.
	var first *StructElem
	var firstName string
	needed := map[string]int{}
	var hits []ruleHit
	eachStructKid(rep.Elements, nil, "the structure tree root", func(k *StructKid, _ *StructElem, holder string) {
		if k.Kind != "element" || k.Element == nil {
			return
		}
		e := k.Element
		if e.nsNeeded != "" {
			if first == nil {
				first, firstName = e, elementName(k, holder)
			}
			needed[e.nsNeeded]++
		}
		if e.nsErr != "" {
			hits = append(hits, objHit(e.Ref, e.NodeID, elementName(k, holder)+": "+e.nsErr))
		}
		if e.nsTargetErr != "" {
			hits = append(hits, objHit(e.Ref, e.NodeID, elementName(k, holder)+": "+e.nsTargetErr))
		}
		switch {
		case e.nsReadErr != "":
			hits = append(hits, objHit(e.Ref, e.NodeID, fmt.Sprintf("%s: /NS or its role mapping could not be read (%s); the namespaces it names were not all checked", elementName(k, holder), asciiText(e.nsReadErr))))
		case !e.nsRead && e.readErr != "":
			hits = append(hits, objHit(e.Ref, e.NodeID, fmt.Sprintf("%s could not be read (%s); its /NS was not checked", elementName(k, holder), asciiText(e.readErr))))
		}
	})
	if first != nil {
		var types []string
		for _, t := range slices.Sorted(maps.Keys(needed)) {
			types = append(types, fmt.Sprintf("%s: %d", typeText(t), needed[t]))
		}
		hits = append(hits, objHit(first.Ref, first.NodeID, fmt.Sprintf("%s has no /NS, but its type is or maps to %s, which PDF 2.0 has too; without /NS only types unique to PDF 1.7 are allowed (all such elements, by type: %s)", firstName, typeText(first.nsNeeded), strings.Join(types, ", "))))
	}
	return append(hits, rep.nsProblems...), nil
}

// checkOBJRStructParent flags every OBJR in the structure tree whose object
// does not link back to the element holding the OBJR: its /StructParent must
// be a ParentTree key whose value is that element (ISO 32000-1 14.7.4.3 and
// 14.7.4.4; ISO 32000-2 14.7.5.3 and 14.7.5.4). An OBJR with no
// usable /Obj, one held by the root and one held by a direct element are
// reported too. A finding is on the OBJR's object when
// /Obj names one, else on the holding element, or document-level when that
// element is direct or the root. A structure tree root that is not a
// dictionary or could not be read leaves the rule not evaluated. When the
// ParentTree was read only in part, an OBJR whose /StructParent is not a key
// of the tree as read is reported as not checked next to the other findings,
// and the rule is not evaluated when there are no other findings.
func checkOBJRStructParent(_ *DocumentState, rep *StructureReport) ([]ruleHit, error) {
	if err := rootUnreadable(rep); err != nil {
		return nil, err
	}
	type heldOBJR struct {
		k      *StructKid
		parent *StructElem
		holder string
	}
	var objrs []heldOBJR
	eachStructKid(rep.Elements, nil, "the structure tree root", func(k *StructKid, parent *StructElem, holder string) {
		if k.Kind == "objr" {
			objrs = append(objrs, heldOBJR{k, parent, holder})
		}
	})
	var hits, unchecked []ruleHit
	for _, o := range objrs {
		k := o.k
		at := fmt.Sprintf("/K index %d of %s", k.index, o.holder)
		switch {
		case k.objErr != "":
			msg := fmt.Sprintf("OBJR at %s has no usable /Obj (%s)", at, asciiText(k.objErr))
			if o.parent != nil && o.parent.Ref != "" {
				hits = append(hits, objHit(o.parent.Ref, o.parent.NodeID, msg))
			} else {
				hits = append(hits, objHit("", "", msg))
			}
		case k.owner == "":
			hits = append(hits, objHit(k.ObjRef, k.objNodeID, fmt.Sprintf("OBJR %s at %s is not held by a structure element", k.ObjRef, at)))
		case k.owner == directElement:
			hits = append(hits, objHit(k.ObjRef, k.objNodeID, fmt.Sprintf("OBJR %s at %s is held by a direct structure element, which no ParentTree entry can reference", k.ObjRef, at)))
		case k.linkMissingKey && rep.parentTreeIncomplete != "":
			unchecked = append(unchecked, objHit(k.ObjRef, k.objNodeID, fmt.Sprintf("OBJR %s at %s: its /StructParent link was not checked because the ParentTree could not be read in full (%s)", k.ObjRef, at, asciiText(rep.parentTreeIncomplete))))
		case k.link != "":
			typ := cmp.Or(k.ObjType, "object")
			hits = append(hits, objHit(k.ObjRef, k.objNodeID, fmt.Sprintf("%s %s, named by an OBJR of structure element %s, %s", asciiText(typ), k.ObjRef, k.owner, asciiText(k.link))))
		}
	}
	if len(unchecked) > 0 && len(hits) == 0 {
		return nil, fmt.Errorf("the ParentTree could not be read in full, so its entries are unknown: %s", asciiText(rep.parentTreeIncomplete))
	}
	return append(hits, unchecked...), nil
}
