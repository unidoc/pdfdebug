package pdfcore

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	pdfcpu_model "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"
	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// maxImageFirstPages caps ImageIndexEntry.FirstPages, so an image used on
// every page of a long document does not carry every page number.
const maxImageFirstPages = 16

// maxImageWalkEntries bounds the /XObject entries one image walk examines
// across the whole document, so a crafted resource graph cannot make the walk
// quadratic or exponential.
const maxImageWalkEntries = 1_000_000

// maxImageWalkUses bounds the image uses one image walk retains across the
// whole document: those merged up from forms and those copied into page
// groups, memoised walks included. Shared forms nested under many wrappers
// stay cheap in entries but multiply uses, so entries alone do not bound them.
const maxImageWalkUses = 4_000_000

// maxFieldNameBytes caps ImageAnnotationRef.FieldName and each /T read for
// it; a longer name is cut at a UTF-8 boundary and ends in "...".
const maxFieldNameBytes = 1024

// errImageIndexCanceled is returned when the document is closed while its
// image walk is being built. It satisfies errors.Is(err, context.Canceled).
var errImageIndexCanceled = fmt.Errorf("image index build canceled: %w", context.Canceled)

// GetImageIndex returns the image index for the document in tabID: one entry
// per image XObject referenced from page resources (directly, through
// inherited /Resources, or through nested Form XObjects) or from the /N, /R
// and /D appearance streams, every state included, of the annotations in each
// page's own /Annots, deduplicated by object reference and ordered by
// first-use page then object number, followed
// by error rows (NodeID ""): one per failing object or form skipped at the
// nesting cap, naming the pages it affected, one where a budget stopped the
// walk, naming the pages left unwalked, and one per page-tree problem. "Used
// on" means declared in the page's resources or in an appearance of an
// annotation the page lists; content streams are not parsed, so inline images
// are not listed. An appearance stream is walked as a Form XObject: it counts
// as one form level for the nesting cap and shares the form memo. Built on first call from the cached page-tree
// walk, decode-free, and cached on the per-tab DocumentState; a re-Open under
// the same tabID replaces the DocumentState, and with it the cache. The build
// holds pdfMu one page at a time, so other calls on the document run between
// pages; once built, the index is read without pdfMu. A close during the build
// ends it with an error that satisfies errors.Is(err, context.Canceled). A
// document with no images returns a non-nil empty slice. The entries are
// copies, so a caller may change them without touching the cache.
func (ins *Inspector) GetImageIndex(tabID string) ([]*ImageIndexEntry, error) {
	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	t, err := doc.imageTree()
	if err != nil {
		return nil, err
	}
	out := make([]*ImageIndexEntry, len(t.entries))
	for i, e := range t.entries {
		out[i] = copyImageIndexEntry(e)
	}
	return out, nil
}

// GetImagePages returns every page, ascending, whose resources or annotation
// appearances reference the image with object number objNum, each with its
// /Page node id. It reads the
// cached image walk, so it is the full list ImageIndexEntry.FirstPages caps,
// and builds that walk as GetImageIndex does when nothing is cached yet. An
// object number the index does not list is an error naming it.
func (ins *Inspector) GetImagePages(tabID string, objNum int) ([]ImagePageRef, error) {
	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	t, err := doc.imageTree()
	if err != nil {
		return nil, err
	}
	pages, ok := t.pages[objNum]
	if !ok {
		return nil, fmt.Errorf("object %d is not an image in the image index", objNum)
	}
	out := make([]ImagePageRef, len(pages))
	for i, n := range pages {
		out[i] = ImagePageRef{PageNum: n, NodeID: t.pageNodeIDs[n-1]}
	}
	return out, nil
}

// GetImagePageGroups returns one group per numbered page that uses an image or
// that the walk did not finish, in document order, each listing the images
// reached from that page's resources in walk order with the resource-name path
// to each, then the images reached from the appearances of the page's
// annotations, each use naming its annotation. A page with no images that was
// walked to the end is left out, and so is every page after the one the walk
// stopped at. An image is listed once among the page-resource uses and once
// per annotation, appearance and state, under the first path found. Read from the
// cached image walk, built as GetImageIndex does when nothing is cached yet;
// the groups are copies.
func (ins *Inspector) GetImagePageGroups(tabID string) ([]ImagePageGroup, error) {
	doc, err := ins.GetDocument(tabID)
	if err != nil {
		return nil, err
	}
	t, err := doc.imageTree()
	if err != nil {
		return nil, err
	}
	out := make([]ImagePageGroup, len(t.groups))
	for i, g := range t.groups {
		out[i] = g
		out[i].Images = make([]ImagePageUse, len(g.Images))
		for j, u := range g.Images {
			out[i].Images[j] = ImagePageUse{ObjNum: u.ObjNum, Gen: u.Gen, Path: slices.Clone(u.Path)}
			if u.Annotation != nil {
				a := *u.Annotation
				out[i].Images[j].Annotation = &a
			}
		}
	}
	return out, nil
}

// copyImageIndexEntry returns a copy of e that shares no slice or pointer
// with it.
func copyImageIndexEntry(e *ImageIndexEntry) *ImageIndexEntry {
	c := *e
	c.Filters = slices.Clone(e.Filters)
	c.FirstPages = slices.Clone(e.FirstPages)
	c.FirstPageNodeIDs = slices.Clone(e.FirstPageNodeIDs)
	c.Decode = slices.Clone(e.Decode)
	c.Annotations = slices.Clone(e.Annotations)
	if e.SMask != nil {
		s := *e.SMask
		c.SMask = &s
	}
	if e.AdobeTransform != nil {
		t := *e.AdobeTransform
		c.AdobeTransform = &t
	}
	return &c
}

// imageTree is the result of one image walk: the index rows, the full page
// list per image object number, the per-page groups, and the /Page node id of
// each numbered page (index pageNum - 1; "" for a direct dictionary).
type imageTree struct {
	entries     []*ImageIndexEntry
	pages       map[int][]int
	groups      []ImagePageGroup
	pageNodeIDs []string
}

// imageTree returns the cached image walk of d, building it on first use.
// The imageIndex cache mutex covers the build, so concurrent callers wait on
// one build, and a built walk is returned without touching pdfMu. The build
// takes pdfMu itself, page by page (buildImageTree), so the image cache mutex
// is taken before pdfMu and callers must not hold pdfMu. The build fails only
// when the document is closed during it, and nothing is cached then; every
// other failure is an error row.
func (d *DocumentState) imageTree() (*imageTree, error) {
	return d.imageIndex.get(func() (*imageTree, error) {
		return d.buildImageTree(newImageWalker(d.PDFContext))
	})
}

// buildImageTree runs w over d's numbered pages. pdfMu is held while the page
// walk is fetched and then for one page at a time, so other pdfcpu calls on
// the document run between pages; the walker's own state is touched only by
// this goroutine. A close of d is checked between pages and between the
// annotations of a page.
func (d *DocumentState) buildImageTree(w *imageWalker) (*imageTree, error) {
	if w.beforeLock != nil {
		w.beforeLock(0)
	}
	pt := d.lockedPageTree()
	w.pdfMu = &d.pdfMu
	w.closed = func() bool { return docClosed(d) }
	return w.build(pt)
}

// imageRecord is one deduplicated image, the pages referencing it, in
// ascending order, its first maxImageFirstPages annotation uses and their
// count.
type imageRecord struct {
	entry       *ImageIndexEntry
	pages       []int
	annotations []ImageAnnotationRef
	annotCount  int
}

// resWalk is the walk of one resources dictionary: the images it reaches in
// walk order, each once, with paths relative to that dictionary, whether
// the walk was cut short, and the ids of the walk issues that cut it (an id
// may repeat). height is the number of Form XObject levels the walk
// entered below the dictionary, and capped is set when the nesting cap stopped
// a form in it. guard lists the forms in the walk that another walk could
// have above it, where they would be skipped as a cycle instead of entered:
// forms whose walk the cap cut, which may hide a path back up, and forms in a
// cycle that closes at the form whose walk this is. An id may repeat.
type resWalk struct {
	images     []ImagePageUse
	incomplete bool
	issues     []int
	height     int
	capped     bool
	guard      []int
}

// pageResKey identifies a page's /XObject dictionary for the walk memo: the
// object number of an indirect one, else the identity of a direct one. The
// page walk stores /Resources resolved, so pages sharing a resources
// dictionary, inherited or by reference, share the /XObject value too.
type pageResKey struct {
	num  int
	dict uintptr
}

// Kinds of walk issue: unreadable resources shared by pages, unreadable
// resources of one page, an unreadable /XObject entry or form /Resources, a
// form not walked because of the nesting cap, a page-tree node's /Resources
// entry that failed to resolve, an unreadable /Annots array, an unreadable
// annotation, and an unreadable /AP, /N, /R, /D or appearance-state value.
const (
	issueSharedResources = iota
	issuePageResources
	issueXObject
	issueDepth
	issueResourcesEntry
	issueAnnots
	issueAnnotation
	issueAppearance
)

// issueKey identifies the failing object behind a walk issue: res for shared
// page resources and for a page-tree node's /Resources entry, else num (the
// page for issuePageResources, the object number otherwise). A direct /Annots
// array or annotation has num 0 and is keyed by page, and by /Annots index
// for an annotation.
type issueKey struct {
	kind  int
	res   pageResKey
	num   int
	page  int
	index int
}

// walkIssue is one failing object, its error row, and the pages whose walk it
// cut short as ascending inclusive ranges. build writes the row's message as
// prefix, the page list, suffix.
type walkIssue struct {
	row            *ImageIndexEntry
	prefix, suffix string
	firstPage      int
	ranges         [][2]int
}

// formWalk is a finished Form XObject walk and the depth it was entered at.
// failure is the read error of a form whose resources could not be read,
// "" otherwise.
type formWalk struct {
	rw      resWalk
	depth   int
	failure string
}

// imageWalker carries the state of one image walk.
type imageWalker struct {
	ctx *pdfcpu_model.Context
	// pdfMu, when set, is held for each page's walk and released between
	// pages. closed, when set, reports a document close; the walk then ends
	// before the next page.
	pdfMu  *sync.Mutex
	closed func() bool
	// afterPage, when set, runs after each page's walk with pdfMu released.
	// Tests use it to act between pages.
	afterPage func(page int)
	// beforeLock, when set, runs just before pdfMu is taken: with 0 before
	// the page walk is fetched, then with each page number. Tests use it to
	// wait until the build is about to block.
	beforeLock func(page int)
	// budget is the number of /XObject entries the walk may examine.
	budget   int
	examined int
	// useLimit is the number of image uses the walk may retain; uses counts
	// them.
	useLimit int
	uses     int
	stopped  bool
	// readFacts reads one image dictionary; a field so tests can make it fail.
	readFacts func(*pdfcpu_model.XRefTable, *pdfcpu_types.StreamDict) imageDictFacts
	// records is keyed by object number alone, as pdfcpu resolves references.
	records map[int]*imageRecord
	errRows []*ImageIndexEntry
	// stopRow is the error row written when the walk stopped, at page
	// stopPage; build names the pages left unwalked in it.
	stopRow  *ImageIndexEntry
	stopPage int
	// issues holds one entry per failing object, indexed by the ids resWalk
	// carries; issueIDs finds them by key.
	issues   []*walkIssue
	issueIDs map[issueKey]int
	// pageMemo and formMemo hold finished walks, so resources shared by many
	// pages or forms are walked, charged to the budget and reported once.
	// formMemo is keyed by object number.
	pageMemo map[pageResKey]resWalk
	formMemo map[int]formWalk
	// fieldNames memoises the qualified field name of each /Parent reached
	// by reference, with its chain height, keyed by object number. widgetNames memoises each
	// widget's qualified field name and partNames each field dictionary's
	// /T, both keyed by the dictionary's address, which pdfcpu holds for the
	// document's lifetime. textNames memoises each /T string reached by
	// reference, keyed by object number. ownerNames memoises the cut
	// nameText of the annotation subtype and state names read. So an annotation or name met
	// many times is read and converted once, and its uses share one string.
	fieldNames  map[int]fieldMemo
	widgetNames map[uintptr]string
	partNames   map[uintptr]fieldText
	textNames   map[int]fieldText
	ownerNames  map[string]string
	// skipAnnotations turns the annotation walk off; a field for tests.
	skipAnnotations bool
}

func newImageWalker(ctx *pdfcpu_model.Context) *imageWalker {
	return &imageWalker{
		ctx:         ctx,
		budget:      maxImageWalkEntries,
		useLimit:    maxImageWalkUses,
		readFacts:   readImageDictFacts,
		records:     map[int]*imageRecord{},
		pageMemo:    map[pageResKey]resWalk{},
		formMemo:    map[int]formWalk{},
		issueIDs:    map[issueKey]int{},
		fieldNames:  map[int]fieldMemo{},
		widgetNames: map[uintptr]string{},
		partNames:   map[uintptr]fieldText{},
		textNames:   map[int]fieldText{},
		ownerNames:  map[string]string{},
	}
}

// build walks every numbered page of pt and assembles the index, the page
// lists and the groups. Every unnumbered page-tree error row becomes an
// error row, and a page pdfcpu failed to read writes its error and is marked
// incomplete, though its resources are still walked. A page whose own or
// inherited /Resources entry failed to resolve is marked incomplete, the
// failing entry gets one error row naming every page it affected, and the
// resources the page still has are walked. Every other failure writes one
// error row per failing object, naming every page it cut short. A page-tree
// walk that failed part way still yields the pages it reached, plus an error
// row naming the failure. Once the walk stops, later pages are not walked and
// get no group; the stop's error row names them. It fails only when closed
// reports a close before or during a page.
func (w *imageWalker) build(pt *pageTree) (*imageTree, error) {
	for _, e := range pt.entries {
		if e.PageNum != 0 || e.Err == "" {
			continue
		}
		if e.NodeID != "" {
			w.addErrorRow(fmt.Sprintf("page tree (%d %d R): %s", e.ObjNum, e.Gen, e.Err))
		} else {
			w.addErrorRow("page tree: " + e.Err)
		}
	}
	groups := make([]ImagePageGroup, 0, len(pt.leaves))
	pageNodeIDs := make([]string, len(pt.leaves))
	for i, leaf := range pt.leaves {
		if w.closed != nil && w.closed() {
			return nil, errImageIndexCanceled
		}
		if leaf.ref != nil {
			pageNodeIDs[i] = nodeIDForRef(*leaf.ref)
		}
		g := w.walkLeafLocked(leaf, i+1, pageNodeIDs[i])
		if w.closed != nil && w.closed() {
			return nil, errImageIndexCanceled
		}
		if w.afterPage != nil {
			w.afterPage(g.PageNum)
		}
		if w.stopped && g.PageNum > w.stopPage {
			continue
		}
		if len(g.Images) > 0 || g.Incomplete {
			groups = append(groups, g)
		}
	}
	for _, is := range w.issues {
		if len(is.ranges) == 0 {
			is.ranges = [][2]int{{is.firstPage, is.firstPage}}
		}
		is.row.Err = is.prefix + pageRangeList(is.ranges) + is.suffix
	}
	if w.stopRow != nil {
		switch first, last := w.stopPage+1, len(pt.leaves); {
		case first == last:
			w.stopRow.Err += fmt.Sprintf("; page %d was not walked", first)
		case first < last:
			w.stopRow.Err += fmt.Sprintf("; pages %d to %d were not walked", first, last)
		}
	}
	if pt.err != nil {
		w.addErrorRow(fmt.Sprintf("the page tree could not be read past page %d: %v", len(pt.leaves), pt.err))
	}

	t := &imageTree{entries: make([]*ImageIndexEntry, 0, len(w.records)+len(w.errRows)), pages: map[int][]int{}, groups: groups, pageNodeIDs: pageNodeIDs}
	for _, r := range w.records {
		if len(r.pages) == 0 {
			continue
		}
		e := r.entry
		e.FirstPage = r.pages[0]
		e.PageCount = len(r.pages)
		e.FirstPages = slices.Clone(r.pages[:min(len(r.pages), maxImageFirstPages)])
		e.FirstPageNodeIDs = make([]string, len(e.FirstPages))
		for i, n := range e.FirstPages {
			e.FirstPageNodeIDs[i] = pageNodeIDs[n-1]
		}
		e.AnnotationCount = r.annotCount
		if r.annotations != nil {
			e.Annotations = r.annotations
		}
		t.pages[e.ObjNum] = r.pages
		t.entries = append(t.entries, e)
	}
	slices.SortFunc(t.entries, func(a, b *ImageIndexEntry) int {
		if a.FirstPage != b.FirstPage {
			return a.FirstPage - b.FirstPage
		}
		if a.ObjNum != b.ObjNum {
			return a.ObjNum - b.ObjNum
		}
		return a.Gen - b.Gen
	})
	t.entries = append(t.entries, w.errRows...)
	return t, nil
}

// walkLeaf walks one numbered page, unless the walk has stopped, and returns
// its group: the page's resources, then the appearances of its annotations.
func (w *imageWalker) walkLeaf(leaf *pageLeaf, page int, nodeID string) ImagePageGroup {
	g := ImagePageGroup{PageNum: page, NodeID: nodeID, Images: []ImagePageUse{}}
	if leaf.err != nil {
		w.addErrorRow(leaf.err.Error())
		g.Incomplete = true
	}
	if w.stopped || w.ctx == nil {
		return g
	}
	if re := leaf.attrs.resourcesErr; re != nil {
		g.Incomplete = true
		w.noteIssuePage(w.issue(issueKey{kind: issueResourcesEntry, res: re.key}, page,
			"/Resources of "+re.node+" for ", " could not be read: "+re.err.Error()), page)
		if w.stopped {
			return g
		}
	}
	rw := w.walkPage(leaf.attrs.resources, page)
	g.Incomplete = g.Incomplete || rw.incomplete
	if !w.chargeUses(len(rw.images), page) {
		g.Incomplete = true
		return g
	}
	g.Images = append(g.Images, rw.images...)
	for _, u := range rw.images {
		if r := w.records[u.ObjNum]; r != nil {
			r.pages = append(r.pages, page)
		}
	}
	for _, id := range rw.issues {
		w.noteIssuePage(id, page)
	}
	if !w.skipAnnotations && !w.stopped {
		w.walkAnnots(leaf, page, nodeID, &g)
	}
	return g
}

// walkPage walks the resources of page, or returns the memoised walk of
// resources an earlier page shares. A failure to read them is one walk issue
// per resources object and marks every page sharing them incomplete.
func (w *imageWalker) walkPage(res pdfcpu_types.Object, page int) resWalk {
	key, shared := pageResourcesKey(res)
	if shared {
		if rw, ok := w.pageMemo[key]; ok {
			return rw
		}
	}
	var rw resWalk
	fail := func(msg string) {
		k := issueKey{kind: issuePageResources, num: page}
		if shared {
			k = issueKey{kind: issueSharedResources, res: key}
		}
		rw = resWalk{incomplete: true, issues: []int{w.issue(k, page, "the resources of ", " could not be read: "+msg)}}
	}
	guard(func() {
		var err error
		if rw, _, err = w.walkResources(res, page, 0, map[int]int{}); err != nil {
			fail(err.Error())
		}
	}, fail)
	// A walk the budget stopped is partial; no later page is walked anyway.
	if shared && !w.stopped {
		w.pageMemo[key] = rw
	}
	return rw
}

// pageResourcesKey returns the memo key for a page's resolved /Resources
// value, read without resolving anything, and false when it has no /XObject
// dictionary to share.
func pageResourcesKey(res pdfcpu_types.Object) (pageResKey, bool) {
	d, ok := res.(pdfcpu_types.Dict)
	if !ok {
		return pageResKey{}, false
	}
	switch x := ownEntry(d, "XObject").(type) {
	case pdfcpu_types.IndirectRef:
		return pageResKey{num: x.ObjectNumber.Value()}, true
	case pdfcpu_types.Dict:
		// The page tree holds the dictionary for the document's lifetime, so
		// its address is not reused while the walk runs.
		return pageResKey{dict: reflect.ValueOf(x).Pointer()}, true
	}
	return pageResKey{}, false
}

// walkResources walks the /XObject entries of one resources dictionary in
// sorted key order: images are listed, forms are walked through their own
// /Resources and their images merged in. Each object is reached once per
// walk, so a diamond is walked once. stack maps each form being walked above
// res to its position; a form on it is a cycle and is skipped. depth counts
// the forms entered above res. low is the lowest stack position a skipped
// cycle reached, math.MaxInt when none: the walk depends on the form at that
// position being above it. err is set when the resources dictionary or its /XObject
// dictionary fails to resolve; a missing, null or dangling one, or one that
// is not a dictionary, contributes nothing.
func (w *imageWalker) walkResources(res pdfcpu_types.Object, page, depth int, stack map[int]int) (rw resWalk, low int, err error) {
	low = math.MaxInt
	resObj, err := w.ctx.Dereference(res)
	if err != nil {
		return rw, low, err
	}
	resDict, ok := resObj.(pdfcpu_types.Dict)
	if !ok {
		return rw, low, nil
	}
	xobjObj, err := w.ctx.Dereference(ownEntry(resDict, "XObject"))
	if err != nil {
		return rw, low, fmt.Errorf("/XObject: %w", err)
	}
	xobjects, ok := xobjObj.(pdfcpu_types.Dict)
	if !ok {
		return rw, low, nil
	}
	seen := map[int]bool{}
	for _, key := range sortedKeys(xobjects) {
		if w.stopped {
			return rw, low, nil
		}
		if w.examined >= w.budget {
			rw.incomplete = true
			w.stop(fmt.Sprintf("image walk stopped after %d resource entries at page %d", w.examined, page), page)
			return rw, low, nil
		}
		w.examined++

		// pdfcpu cannot hold a direct stream, so a direct value is not an image.
		ref, ok := xobjects[key].(pdfcpu_types.IndirectRef)
		if !ok {
			continue
		}
		num := ref.ObjectNumber.Value()
		if seen[num] {
			continue
		}
		if pos, onStack := stack[num]; onStack {
			low = min(low, pos)
			continue
		}
		fail := func(msg string) {
			rw.incomplete = true
			rw.issues = append(rw.issues, w.issue(issueKey{kind: issueXObject, num: num}, page,
				fmt.Sprintf("/XObject entry /%s (%s) on ", nameText(key), refString(ref)), " could not be read: "+msg))
		}
		guard(func() {
			if err := w.visitXObject(ref, key, page, depth, stack, seen, &rw, &low); err != nil {
				fail(err.Error())
			}
		}, fail)
	}
	return rw, low, nil
}

// visitXObject classifies one referenced XObject and adds what it reaches to
// rw. /Subtype is read as a direct name, the way image extraction reads it,
// so every listed image previews; anything that is not an image or a form is
// skipped, as is a dangling reference. It returns the error when the XObject
// fails to resolve.
func (w *imageWalker) visitXObject(ref pdfcpu_types.IndirectRef, key string, page, depth int, stack map[int]int, seen map[int]bool, rw *resWalk, low *int) error {
	obj, err := w.ctx.Dereference(ref)
	if err != nil {
		return err
	}
	sd, ok := obj.(pdfcpu_types.StreamDict)
	if !ok {
		return nil
	}
	subtype, _ := sd.Find("Subtype")
	num, gen := ref.ObjectNumber.Value(), ref.GenerationNumber.Value()
	switch nameOf(subtype) {
	case "Image":
		seen[num] = true
		rw.images = append(rw.images, ImagePageUse{ObjNum: num, Gen: gen, Path: []string{nameText(key)}})
		w.recordImage(ref, sd)
	case "Form":
		if depth >= maxFormWalkDepth {
			rw.incomplete = true
			rw.capped = true
			rw.issues = append(rw.issues, w.issue(issueKey{kind: issueDepth, num: num}, page,
				fmt.Sprintf("Form XObject nesting deeper than %d at %s on ", maxFormWalkDepth, refString(ref)), "; deeper forms were not walked"))
			return nil
		}
		seen[num] = true
		prefix := func() string { return fmt.Sprintf("/XObject entry /%s (%s) on ", nameText(key), refString(ref)) }
		child, up := w.walkForm(ref, sd, issueXObject, prefix, page, depth, stack, low)
		rw.incomplete = rw.incomplete || child.incomplete
		rw.capped = rw.capped || child.capped
		rw.height = max(rw.height, child.height+1)
		if len(up) > 0 {
			if !w.chargeUses(len(up), page) {
				rw.incomplete = true
				return nil
			}
			rw.guard = append(rw.guard, up...)
		}
		for _, id := range child.issues {
			if !w.chargeUses(1, page) {
				rw.incomplete = true
				return nil
			}
			rw.issues = append(rw.issues, id)
		}
		for _, u := range child.images {
			if seen[u.ObjNum] {
				continue
			}
			if !w.chargeUses(1, page) {
				rw.incomplete = true
				return nil
			}
			seen[u.ObjNum] = true
			rw.images = append(rw.images, ImagePageUse{ObjNum: u.ObjNum, Gen: u.Gen, Path: append([]string{nameText(key)}, u.Path...)})
		}
	}
	return nil
}

// chargeUses counts n more retained image uses and reports whether they fit
// under the use limit. When they do not, nothing is counted and the walk
// stops with an error row, unless it has already stopped.
func (w *imageWalker) chargeUses(n, page int) bool {
	if w.uses+n > w.useLimit {
		if !w.stopped {
			w.stop(fmt.Sprintf("image walk stopped at the limit of %d image uses at page %d", w.useLimit, page), page)
		}
		return false
	}
	w.uses += n
	return true
}

// stop ends the walk at page with an error row carrying msg.
func (w *imageWalker) stop(msg string, page int) {
	w.stopped = true
	w.stopPage = page
	w.addErrorRow(msg)
	w.stopRow = w.errRows[len(w.errRows)-1]
}

// walkForm walks a form's own /Resources (a form without one contributes
// nothing), or returns its memoised walk. A memoised walk is reused only when
// no form in its guard is being walked above, so a fresh walk would enter the
// same forms and skip the same cycles. Then one the nesting cap did not cut
// is reused at any depth its height still fits under the cap, and one the cap
// cut only at the depth it was walked at, where the cap stops the same forms.
// A walk that skipped a cycle back to a form above this one depends on that
// form being above it, so it is not memoised; low carries the cycle up. A
// form whose resources cannot be read is one walk issue per route kind
// (issueXObject or issueAppearance), whose row starts with the prefix of the
// first use by that route, and the failure is memoised. prefix is built only
// for a failure row. up lists the forms
// the caller adds to its own guard: this form and its guard, when its walk
// was capped or depends on a form above it.
func (w *imageWalker) walkForm(ref pdfcpu_types.IndirectRef, sd pdfcpu_types.StreamDict, kind int, prefix func() string, page, depth int, stack map[int]int, low *int) (rw resWalk, up []int) {
	num := ref.ObjectNumber.Value()
	memo, memoised := w.formMemo[num]
	if memoised && memo.failure != "" {
		return resWalk{incomplete: true, issues: []int{w.issue(issueKey{kind: kind, num: num}, page, prefix(), memo.failure)}}, nil
	}
	if memoised && !slices.ContainsFunc(memo.rw.guard, func(f int) bool { _, on := stack[f]; return on }) {
		// The form's resources are walked at depth+1, so the deepest form in
		// them is checked against the cap at depth+height.
		if (memo.rw.capped && memo.depth == depth) || (!memo.rw.capped && depth+memo.rw.height < maxFormWalkDepth) {
			if memo.rw.capped {
				up = append([]int{num}, memo.rw.guard...)
			}
			return memo.rw, up
		}
	}
	pos := len(stack)
	stack[num] = pos
	childLow := math.MaxInt
	failure := ""
	fail := func(msg string) {
		failure = " could not be read: " + msg
		rw = resWalk{incomplete: true, issues: []int{w.issue(issueKey{kind: kind, num: num}, page, prefix(), failure)}}
	}
	guard(func() {
		var err error
		if rw, childLow, err = w.walkResources(ownEntry(sd.Dict, "Resources"), page, depth+1, stack); err != nil {
			fail("/Resources: " + err.Error())
		}
	}, fail)
	delete(stack, num)
	dependsAbove := childLow < pos
	if dependsAbove {
		*low = min(*low, childLow)
	} else if !w.stopped && (!memoised || depth <= memo.depth) {
		w.formMemo[num] = formWalk{rw: rw, depth: depth, failure: failure}
	}
	if dependsAbove || rw.capped {
		up = append(slices.Clone(rw.guard), num)
	}
	return rw, up
}

// recordImage notes the image ref, reading its facts the first time it is
// seen anywhere. A facts read that panics keeps the entry with Err set. The
// pages using it are added once each page's walk is done.
func (w *imageWalker) recordImage(ref pdfcpu_types.IndirectRef, sd pdfcpu_types.StreamDict) {
	num, gen := ref.ObjectNumber.Value(), ref.GenerationNumber.Value()
	if w.records[num] != nil {
		return
	}
	e := &ImageIndexEntry{ObjNum: num, Gen: gen, NodeID: nodeIDForRef(ref), Filters: []string{}, FirstPages: []int{}, FirstPageNodeIDs: []string{}, Annotations: []ImageAnnotationRef{}}
	guard(func() {
		setImageFacts(e, w.readFacts(w.ctx.XRefTable, &sd))
	}, func(msg string) {
		e.Err = "image dictionary could not be read: " + msg
	})
	w.records[num] = &imageRecord{entry: e}
}

// setImageFacts copies the dictionary facts into e. Warning joins the
// metadata-read warnings with a rejected /Decode.
func setImageFacts(e *ImageIndexEntry, f imageDictFacts) {
	e.Width = f.width
	e.Height = f.height
	e.BitsPerComponent = f.bitsPerComponent
	e.ColorSpace = f.colorSpace
	e.Filters = f.filters
	e.ImageMask = f.imageMask
	e.SMask = f.smask
	e.Decode = f.decode
	e.DecodeNonDefault = f.decodeNonDefault
	e.SampleInterpretation = f.sampleInterpretation
	e.AdobeMarker = f.adobeMarker
	e.AdobeTransform = f.adobeTransform
	e.EstimatedBytes = f.estimatedBytes
	e.Warning = f.warning
	if f.decodeErr != nil {
		e.Warning = appendWarning(e.Warning, fmt.Sprintf("decode array metadata: %v", f.decodeErr))
	}
}

// issue returns the id of the walk issue for k, first found on page, adding
// it and its error row when k is new. The row's message is prefix, the pages
// the issue cut short, suffix; build writes it once every page is walked.
func (w *imageWalker) issue(k issueKey, page int, prefix, suffix string) int {
	if id, ok := w.issueIDs[k]; ok {
		return id
	}
	w.addErrorRow(prefix + "page " + strconv.Itoa(page) + suffix)
	id := len(w.issues)
	w.issues = append(w.issues, &walkIssue{row: w.errRows[len(w.errRows)-1], prefix: prefix, suffix: suffix, firstPage: page})
	w.issueIDs[k] = id
	return id
}

// noteIssuePage adds page to the pages issue id cut short. Pages arrive in
// ascending order, so a page next to the last range extends it; a new range
// is charged as one image use, and is dropped when the use limit stops the
// walk, whose own row then names the page.
func (w *imageWalker) noteIssuePage(id, page int) {
	is := w.issues[id]
	if n := len(is.ranges); n > 0 && is.ranges[n-1][1] >= page-1 {
		is.ranges[n-1][1] = max(is.ranges[n-1][1], page)
		return
	}
	if w.chargeUses(1, page) {
		is.ranges = append(is.ranges, [2]int{page, page})
	}
}

// pageRangeList renders ascending inclusive page ranges as "page 3" or
// "pages 2-4, 7".
func pageRangeList(ranges [][2]int) string {
	if len(ranges) == 1 && ranges[0][0] == ranges[0][1] {
		return "page " + strconv.Itoa(ranges[0][0])
	}
	var b strings.Builder
	b.WriteString("pages ")
	for i, r := range ranges {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(strconv.Itoa(r[0]))
		if r[1] != r[0] {
			b.WriteString("-" + strconv.Itoa(r[1]))
		}
	}
	return b.String()
}

// addErrorRow appends an error row carrying msg.
func (w *imageWalker) addErrorRow(msg string) {
	w.errRows = append(w.errRows, &ImageIndexEntry{Filters: []string{}, FirstPages: []int{}, FirstPageNodeIDs: []string{}, Annotations: []ImageAnnotationRef{}, Err: msg})
}

// lockedPageTree returns d's cached page walk, holding pdfMu while it is
// fetched or built.
func (d *DocumentState) lockedPageTree() *pageTree {
	d.pdfMu.Lock()
	defer d.pdfMu.Unlock()
	pt, _ := d.pageTree()
	return pt
}

// walkLeafLocked runs walkLeaf with w.pdfMu held when it is set. The unlock is
// deferred so a panic in the walk cannot leave the document locked.
func (w *imageWalker) walkLeafLocked(leaf *pageLeaf, page int, nodeID string) ImagePageGroup {
	if w.beforeLock != nil {
		w.beforeLock(page)
	}
	if w.pdfMu != nil {
		w.pdfMu.Lock()
		defer w.pdfMu.Unlock()
	}
	return w.walkLeaf(leaf, page, nodeID)
}

// annotWalk is the walk of one annotation on one page: the owner fields every
// use it reaches shares (all but Appearance and State), its reference (nil
// for a direct dictionary) and /Annots index, and the page's group.
type annotWalk struct {
	owner ImageAnnotationRef
	ref   *pdfcpu_types.IndirectRef
	index int
	g     *ImagePageGroup
}

// name names the annotation in an error row: "annotation 7 0 R", or
// "annotation /Annots[2]" for a direct dictionary.
func (a *annotWalk) name() string {
	if a.ref != nil {
		return "annotation " + refString(*a.ref)
	}
	return fmt.Sprintf("annotation /Annots[%d]", a.index)
}

// appearanceEntries are the /AP entries the annotation walk reads, in order.
var appearanceEntries = []string{"N", "R", "D"}

// walkAnnots walks the appearances of the annotations in leaf's own /Annots,
// in array order, adding the image uses they reach to g after the page's own.
// Each element costs one budget entry, checked before the charge. An
// annotation listed twice in one /Annots is walked once. An /Annots
// reference that fails to resolve is one error row, and /Annots that is not
// an array contributes nothing. A close of the document ends the loop.
func (w *imageWalker) walkAnnots(leaf *pageLeaf, page int, pageNodeID string, g *ImagePageGroup) {
	raw := ownEntry(leaf.dict, "Annots")
	if raw == nil {
		return
	}
	key, prefix := issueKey{kind: issueAnnots, page: page}, "/Annots of "
	if ref, ok := raw.(pdfcpu_types.IndirectRef); ok {
		key, prefix = issueKey{kind: issueAnnots, num: ref.ObjectNumber.Value()}, "/Annots ("+refString(ref)+") of "
	}
	fail := func(msg string) {
		g.Incomplete = true
		w.noteIssuePage(w.issue(key, page, prefix, " could not be read: "+msg), page)
	}
	var annots pdfcpu_types.Array
	guard(func() {
		obj, err := w.ctx.Dereference(raw)
		if err != nil {
			fail(err.Error())
			return
		}
		annots, _ = obj.(pdfcpu_types.Array)
	}, fail)
	seen := map[int]bool{}
	for i, el := range annots {
		if w.stopped || (w.closed != nil && w.closed()) {
			return
		}
		if w.examined >= w.budget {
			g.Incomplete = true
			w.stop(fmt.Sprintf("image walk stopped after %d resource entries at page %d", w.examined, page), page)
			return
		}
		w.examined++
		w.walkAnnot(el, i, page, pageNodeID, seen, g)
	}
}

// walkAnnot walks the appearances of the /Annots element el at index i under
// guard, so a panic in it is one error row and the next element is walked.
// An element that fails to resolve is one error row; one that is not a
// dictionary, or is dangling, contributes nothing.
func (w *imageWalker) walkAnnot(el pdfcpu_types.Object, i, page int, pageNodeID string, seen map[int]bool, g *ImagePageGroup) {
	a := &annotWalk{owner: ImageAnnotationRef{PageNum: page, PageNodeID: pageNodeID}, index: i, g: g}
	key, prefix := issueKey{kind: issueAnnotation, page: page, index: i}, ""
	if ref, ok := el.(pdfcpu_types.IndirectRef); ok {
		num := ref.ObjectNumber.Value()
		if seen[num] {
			return
		}
		seen[num] = true
		a.ref = &ref
		a.owner.ObjNum, a.owner.Gen, a.owner.NodeID = num, ref.GenerationNumber.Value(), nodeIDForRef(ref)
		key = issueKey{kind: issueAnnotation, num: num}
	}
	fail := func(msg string) {
		g.Incomplete = true
		if a.ref != nil {
			prefix = fmt.Sprintf("annotation /Annots[%d] (%s) on ", i, refString(*a.ref))
		} else {
			prefix = fmt.Sprintf("annotation /Annots[%d] on ", i)
		}
		w.noteIssuePage(w.issue(key, page, prefix, " could not be read: "+msg), page)
	}
	guard(func() {
		obj, err := w.ctx.Dereference(el)
		if err != nil {
			fail(err.Error())
			return
		}
		if d, ok := obj.(pdfcpu_types.Dict); ok {
			w.walkAppearances(d, a)
		}
	}, fail)
}

// walkAppearances walks the /N, /R and /D entries of annotation d's /AP, in
// that order. An entry is an appearance stream or a dictionary of appearance
// states, whose streams are walked in sorted state order; any other value
// contributes nothing. An appearance stream entry and every entry of a state
// dictionary, stream or not, costs one budget entry, checked before the
// charge, so a state dictionary shared by many annotations stays within the
// budget. An /N, /R or /D reference is read only while budget remains; once
// the budget is spent or the walk stops, no further value is read.
func (w *imageWalker) walkAppearances(d pdfcpu_types.Dict, a *annotWalk) {
	ap, ok := w.resolveAppearanceValue(ownEntry(d, "AP"), func() string { return "/AP" }, a).(pdfcpu_types.Dict)
	if !ok {
		return
	}
	subtype := nameOf(ownEntry(d, "Subtype"))
	a.owner.Subtype = w.ownerName(subtype)
	if subtype == "Widget" {
		a.owner.FieldName = w.fieldName(d, a.ref)
	}
	for _, entry := range appearanceEntries {
		raw := ownEntry(ap, entry)
		if _, isRef := raw.(pdfcpu_types.IndirectRef); isRef && !w.budgetLeft(a) {
			return
		}
		switch v := w.resolveAppearanceValue(raw, func() string { return "/AP /" + entry }, a).(type) {
		case pdfcpu_types.StreamDict:
			// pdfcpu holds a stream only as an indirect object.
			if ref, ok := raw.(pdfcpu_types.IndirectRef); ok && w.chargeAppearance(a) {
				w.walkAppearance(ref, v, entry, "", a)
			}
		case pdfcpu_types.Dict:
			for _, key := range sortedKeys(v) {
				if !w.chargeAppearance(a) {
					return
				}
				state := w.ownerName(key)
				sd, isStream := w.resolveAppearanceValue(v[key], func() string { return "/AP /" + entry + " /" + state }, a).(pdfcpu_types.StreamDict)
				if ref, ok := v[key].(pdfcpu_types.IndirectRef); ok && isStream {
					w.walkAppearance(ref, sd, entry, state, a)
				}
			}
		}
		if w.stopped {
			return
		}
	}
}

// chargeAppearance charges one budget entry for an appearance value of a and
// reports whether it may be read: false when budgetLeft is false.
func (w *imageWalker) chargeAppearance(a *annotWalk) bool {
	if !w.budgetLeft(a) {
		return false
	}
	w.examined++
	return true
}

// budgetLeft reports whether the walk may read another appearance value of a:
// false once the walk has stopped, or when the budget is spent, which stops
// the walk at a's page.
func (w *imageWalker) budgetLeft(a *annotWalk) bool {
	if w.stopped {
		return false
	}
	if w.examined >= w.budget {
		a.g.Incomplete = true
		w.stop(fmt.Sprintf("image walk stopped after %d resource entries at page %d", w.examined, a.owner.PageNum), a.owner.PageNum)
		return false
	}
	return true
}

// ownerName returns nameText(name) cut to maxFieldNameBytes, ending in "..."
// when longer, for the subtype and state of an annotation owner, converted
// once per distinct name so every owner shares one string.
func (w *imageWalker) ownerName(name string) string {
	if t, ok := w.ownerNames[name]; ok {
		return t
	}
	t := clipFieldName(nameText(name)).s
	w.ownerNames[name] = t
	return t
}

// resolveAppearanceValue resolves the /AP value v that label names; label is
// built only for an error row. A reference that fails to resolve is one
// error row keyed by its object number, and nil is returned; a dangling one
// yields nil.
func (w *imageWalker) resolveAppearanceValue(v pdfcpu_types.Object, label func() string, a *annotWalk) pdfcpu_types.Object {
	ref, ok := v.(pdfcpu_types.IndirectRef)
	if !ok {
		return v
	}
	obj, err := w.ctx.Dereference(ref)
	if err != nil {
		a.g.Incomplete = true
		w.noteIssuePage(w.issue(issueKey{kind: issueAppearance, num: ref.ObjectNumber.Value()}, a.owner.PageNum,
			fmt.Sprintf("%s (%s) of %s on ", label(), refString(ref), a.name()), " could not be read: "+err.Error()), a.owner.PageNum)
		return nil
	}
	return obj
}

// walkAppearance walks one appearance stream, already charged to the budget,
// as a Form XObject at depth 0, whatever its /Subtype, and adds each image it
// reaches to the page's group and the image's record as a use owned by the
// annotation's appearance and state. Each use costs one image use.
func (w *imageWalker) walkAppearance(ref pdfcpu_types.IndirectRef, sd pdfcpu_types.StreamDict, appearance, state string, a *annotWalk) {
	page := a.owner.PageNum
	prefix := func() string {
		label := "/AP /" + appearance
		if state != "" {
			label += " /" + state
		}
		return fmt.Sprintf("%s (%s) of %s on ", label, refString(ref), a.name())
	}
	low := math.MaxInt
	rw, _ := w.walkForm(ref, sd, issueAppearance, prefix, page, 0, map[int]int{}, &low)
	a.g.Incomplete = a.g.Incomplete || rw.incomplete
	// Issues are kept per page range, which noteIssuePage charges, not per
	// visit, so a memoised appearance met again costs no use for them.
	for _, id := range rw.issues {
		w.noteIssuePage(id, page)
	}
	owner := a.owner
	owner.Appearance, owner.State = appearance, state
	for _, u := range rw.images {
		if !w.chargeUses(1, page) {
			a.g.Incomplete = true
			return
		}
		a.g.Images = append(a.g.Images, ImagePageUse{ObjNum: u.ObjNum, Gen: u.Gen, Path: u.Path, Annotation: &owner})
		r := w.records[u.ObjNum]
		if r == nil {
			continue
		}
		if n := len(r.pages); n == 0 || r.pages[n-1] != page {
			r.pages = append(r.pages, page)
		}
		r.annotCount++
		if len(r.annotations) < maxImageFirstPages {
			r.annotations = append(r.annotations, owner)
		}
	}
}

// fieldName returns the fully qualified name of widget d: the /T of each
// /Parent up the chain and of d, joined with ".", capped at
// maxFieldNameBytes. ref is d's reference, nil for a direct dictionary. The
// name is memoised per widget dictionary.
func (w *imageWalker) fieldName(d pdfcpu_types.Dict, ref *pdfcpu_types.IndirectRef) string {
	key := reflect.ValueOf(d).Pointer()
	if name, ok := w.widgetNames[key]; ok {
		return name
	}
	chain := map[int]bool{}
	if ref != nil {
		chain[ref.ObjectNumber.Value()] = true
	}
	parent, _, _ := w.qualifiedFieldName(ownEntry(d, "Parent"), 1, chain)
	name := joinFieldName(parent, w.partialFieldName(d)).s
	w.widgetNames[key] = name
	return name
}

// qualifiedFieldName returns the fully qualified name of the field obj at
// depth on a /Parent chain, the chain's height (the objects on it from obj
// up), and whether the chain was cut: at a field already on chain, past
// maxNodeIDDepth, or when the walk budget is spent, keeping the parts read.
// Each field dictionary read costs one budget entry; a memo hit costs none. The name of a field reached by
// reference whose chain was not cut is memoised with its height, and reused
// only at a depth where the whole chain still fits under maxNodeIDDepth, so
// a name does not depend on the order the walk meets its fields in.
func (w *imageWalker) qualifiedFieldName(obj pdfcpu_types.Object, depth int, chain map[int]bool) (fieldText, int, bool) {
	if obj == nil {
		return fieldText{}, 0, false
	}
	num := 0
	if ref, ok := obj.(pdfcpu_types.IndirectRef); ok {
		num = ref.ObjectNumber.Value()
		if chain[num] {
			return fieldText{}, 0, true
		}
		if m, ok := w.fieldNames[num]; ok && depth+m.height-1 <= maxNodeIDDepth {
			return m.name, m.height, false
		}
		chain[num] = true
	}
	if depth > maxNodeIDDepth {
		return fieldText{}, 0, true
	}
	// Each field read costs one budget entry; with none left the chain is cut
	// here, and the walk stops at its next budget check.
	if w.examined >= w.budget {
		return fieldText{}, 0, true
	}
	w.examined++
	d, ok := derefIn(w.ctx, obj).(pdfcpu_types.Dict)
	if !ok {
		return fieldText{}, 1, false
	}
	parent, height, cut := w.qualifiedFieldName(ownEntry(d, "Parent"), depth+1, chain)
	name := joinFieldName(parent, w.partialFieldName(d))
	height++
	if num != 0 && !cut {
		w.fieldNames[num] = fieldMemo{name: name, height: height}
	}
	return name, height, cut
}

// fieldMemo is a memoised qualified field name and the height of the /Parent
// chain it was read from.
type fieldMemo struct {
	name   fieldText
	height int
}

// partialFieldName returns d's /T, dereferenced, as text capped at
// maxFieldNameBytes; "" when absent. It is read once per dictionary, and a
// string shared by reference is decoded once.
func (w *imageWalker) partialFieldName(d pdfcpu_types.Dict) fieldText {
	key := reflect.ValueOf(d).Pointer()
	if part, ok := w.partNames[key]; ok {
		return part
	}
	raw := ownEntry(d, "T")
	ref, isRef := raw.(pdfcpu_types.IndirectRef)
	part, ok := w.textNames[ref.ObjectNumber.Value()]
	if !isRef || !ok {
		part = clipFieldName(textStringOrRaw(derefIn(w.ctx, raw)))
	}
	if isRef {
		w.textNames[ref.ObjectNumber.Value()] = part
	}
	w.partNames[key] = part
	return part
}

// fieldText is a field name, full or partial, and whether it was cut at
// maxFieldNameBytes.
type fieldText struct {
	s       string
	clipped bool
}

// joinFieldName joins a parent's qualified name and a partial name with ".",
// leaving out an empty part, capped at maxFieldNameBytes. A parent already
// cut is returned as is: nothing more fits.
func joinFieldName(parent, part fieldText) fieldText {
	switch {
	case parent.s == "":
		return part
	case part.s == "" || parent.clipped:
		return parent
	}
	return clipFieldName(parent.s + "." + part.s)
}

// clipFieldName returns s when it fits in maxFieldNameBytes, else its first
// maxFieldNameBytes bytes then "...", marked clipped. The cut backs off to
// the start of a UTF-8 character when one begins within utf8.UTFMax-1 bytes
// before the limit, else it falls at the limit.
func clipFieldName(s string) fieldText {
	if len(s) <= maxFieldNameBytes {
		return fieldText{s: s}
	}
	cut := maxFieldNameBytes
	for i := cut; i > maxFieldNameBytes-utf8.UTFMax; i-- {
		if utf8.RuneStart(s[i]) {
			cut = i
			break
		}
	}
	return fieldText{s: s[:cut] + "...", clipped: true}
}
