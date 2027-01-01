package pdfcore

import (
	"cmp"
	"fmt"
	"reflect"
	"unicode/utf8"

	pdfcpu_types "github.com/pdfcpu/pdfcpu/pkg/pdfcpu/types"
)

// URIs of the namespaces whose structure types are standard (ISO 32000-2
// 14.8.6).
const (
	pdf17NamespaceURI  = "http://iso.org/pdf/ssn"
	pdf2NamespaceURI   = "http://iso.org/pdf2/ssn"
	mathMLNamespaceURI = "http://www.w3.org/1998/Math/MathML"
)

// maxRoleSteps caps how many role mappings the namespaced walk of one
// structure type follows, so a file with an element per type of a long chain
// does not cost the chain's length for every element.
const maxRoleSteps = 1000

// maxShownText is how many bytes of a type name or namespace URI a message
// shows.
const maxShownText = 200

// structNamespace is one structure namespace: a namespace dictionary, or the
// default namespace of an element without a usable /NS.
type structNamespace struct {
	// id is the same for two namespaces exactly when they have the same URI.
	// A dictionary with no usable /NS string has an id of its own.
	id     int
	uri    string
	hasURI bool
	// ref and nodeID locate the dictionary; "" when it is direct, and for the
	// default namespace.
	ref, nodeID string
	isDefault   bool
	// roleMap is the /RoleMapNS value, not resolved, so a dictionary whose
	// mappings cannot be read still names its namespace.
	roleMap pdfcpu_types.Object
	// checked is set once the dictionary's own problems were recorded.
	checked bool
	// badTargets holds the /RoleMapNS keys whose unusable target namespace was
	// recorded.
	badTargets map[string]bool
}

// text names the namespace in a message.
func (ns *structNamespace) text() string {
	switch {
	case ns.isDefault:
		return "the default namespace"
	case ns.uri != "":
		return "namespace " + shortText(ns.uri, asciiText)
	case ns.hasURI:
		return "the namespace with an empty /NS string"
	case ns.ref != "":
		return "namespace dictionary " + ns.ref + " (no usable /NS string)"
	}
	return "a direct namespace dictionary (no usable /NS string)"
}

// dictText names the namespace's indirect dictionary in a message.
func (ns *structNamespace) dictText() string {
	s := "namespace dictionary " + ns.ref
	if ns.uri != "" {
		s += " (" + shortText(ns.uri, asciiText) + ")"
	}
	return s
}

// structType is a structure type: a raw name in a namespace.
type structType struct {
	name string
	ns   *structNamespace
}

// standard reports whether t is a standard structure type of its namespace. A
// dictionary with no usable /NS string is judged by the PDF 1.7 list.
func (t structType) standard() bool {
	switch {
	case t.name == "":
		return false
	case !t.ns.hasURI || t.ns.uri == pdf17NamespaceURI:
		return standardStructTypes[t.name]
	case t.ns.uri == pdf2NamespaceURI:
		return pdf2StructTypes[t.name] || isHeadingType(t.name)
	}
	return t.ns.uri == mathMLNamespaceURI
}

// text names the type and its namespace in a message.
func (t structType) text() string {
	return typeText(t.name) + " in " + t.ns.text()
}

// typeText prints a raw type name for a message.
func typeText(name string) string {
	if name == "" {
		return "an empty name"
	}
	return "/" + shortText(name, func(s string) string { return asciiText(nameText(s)) })
}

// shortText returns s printed by render, cut to maxShownText bytes with "..."
// when it is longer.
func shortText(s string, render func(string) string) string {
	if len(s) <= maxShownText {
		return render(s)
	}
	n := maxShownText
	for n > maxShownText-utf8.UTFMax && !utf8.RuneStart(s[n]) {
		n--
	}
	return render(s[:n]) + "..."
}

// namespaceWalk is the namespace state of a structure walk.
type namespaceWalk struct {
	// def is the default namespace.
	def *structNamespace
	// byDict holds every namespace dictionary read, direct ones included, by
	// the address of its parsed form, which stays the same while the document
	// is open.
	byDict map[uintptr]*structNamespace
	// strings holds the decoded indirect /NS strings, by object number, so one
	// long string named by many dictionaries is decoded once.
	strings map[int]namespaceString
	// uriIDs maps each URI seen to its namespace id.
	uriIDs map[string]int
	nextID int
	// listed holds the ids of the namespaces in the root's /Namespaces.
	listed map[int]bool
	// unlisted says why a namespace missing from listed is not listed.
	unlisted string
	// types holds the typeResultOf results.
	types map[structType]*typeResult
	// roleMapNotName maps each raw /RoleMap key whose value is not a name to
	// that value's kind.
	roleMapNotName map[string]string
	// nodes holds the types the walks met with their mappings, and typeKeys the
	// key each shares with the same name in another dictionary of its namespace.
	nodes    map[structType]*typeNode
	typeKeys map[typeKeyID]*typeKey
	// walks counts the namespacedType walks.
	walks int
}

// typeNode is a structure type with its mapping, so following it again costs
// no lookup.
type typeNode struct {
	structType
	std bool
	key *typeKey
	// step is the type's mapping and next the node it leads to; both are set
	// once read is.
	read bool
	step roleStep
	next *typeNode
}

// typeKeyID is a type name in a namespace id.
type typeKeyID struct {
	name string
	ns   int
}

// typeKey tells whether a walk already met a type: walk is the number of the
// last one that did.
type typeKey struct{ walk int }

// typeNodeOf returns the node of t.
func (w *structureWalker) typeNodeOf(t structType) *typeNode {
	if n, ok := w.ns.nodes[t]; ok {
		return n
	}
	id := typeKeyID{t.name, t.ns.id}
	key := w.ns.typeKeys[id]
	if key == nil {
		key = &typeKey{}
		w.ns.typeKeys[id] = key
	}
	n := &typeNode{structType: t, std: t.standard(), key: key}
	w.ns.nodes[t] = n
	return n
}

// follow reads the mapping of n on its first use. It panics as roleStepOf does.
func (w *structureWalker) follow(n *typeNode) {
	if n.read {
		return
	}
	n.step = w.roleStepOf(n.structType)
	if n.step.mapped {
		n.next = w.typeNodeOf(n.step.to)
	}
	n.read = true
}

// namespaceString is a decoded /NS string; ok is false when the value is not a
// text string.
type namespaceString struct {
	uri string
	ok  bool
}

func newNamespaceWalk() *namespaceWalk {
	nw := &namespaceWalk{
		byDict:  map[uintptr]*structNamespace{},
		strings: map[int]namespaceString{},
		uriIDs:  map[string]int{},
		listed:  map[int]bool{},
		types:   map[structType]*typeResult{},

		roleMapNotName: map[string]string{},
		nodes:          map[structType]*typeNode{},
		typeKeys:       map[typeKeyID]*typeKey{},
	}
	nw.def = &structNamespace{id: nw.uriID(pdf17NamespaceURI), uri: pdf17NamespaceURI, hasURI: true, isDefault: true}
	return nw
}

// newID returns an unused namespace id.
func (nw *namespaceWalk) newID() int {
	nw.nextID++
	return nw.nextID
}

// uriID returns the namespace id of uri.
func (nw *namespaceWalk) uriID(uri string) int {
	id, ok := nw.uriIDs[uri]
	if !ok {
		id = nw.newID()
		nw.uriIDs[uri] = id
	}
	return id
}

// guardNamespaces is guard for the namespace reads: the error of an unreadable
// object reaches fail as it is, not as a panic.
func guardNamespaces(fn func(), fail func(msg string)) {
	guard(func() {
		defer func() {
			if r := recover(); r != nil {
				u, ok := r.(unreadable)
				if !ok {
					panic(r)
				}
				fail(u.err.Error())
			}
		}()
		fn()
	}, fail)
}

// mustDeref resolves o and panics with an unreadable when o cannot be read, so
// guardNamespaces reports it instead of taking the object for a missing one.
func (w *structureWalker) mustDeref(o pdfcpu_types.Object) pdfcpu_types.Object {
	v, err := w.tryDeref(o)
	if err != nil {
		panic(unreadable{err})
	}
	return v
}

// namespaceOf resolves o to a namespace dictionary. ns is nil when o does not
// lead to a dictionary. msg says what o is instead of a reference to a
// namespace dictionary, or is "" when it is one; a direct dictionary has both.
func (w *structureWalker) namespaceOf(o pdfcpu_types.Object) (ns *structNamespace, msg string) {
	ref, isRef := o.(pdfcpu_types.IndirectRef)
	if !isRef {
		if d, ok := o.(pdfcpu_types.Dict); ok {
			return w.readNamespace(d), "a direct dictionary, not a reference to a namespace dictionary"
		}
		return nil, objKind(o) + ", not a reference to a namespace dictionary"
	}
	target := w.mustDeref(ref)
	d, ok := target.(pdfcpu_types.Dict)
	switch {
	case target == nil:
		return nil, refString(ref) + ", which does not resolve to an object"
	case !ok:
		return nil, fmt.Sprintf("%s, which is %s, not a namespace dictionary", refString(ref), objKind(target))
	}
	ns = w.readNamespace(d)
	if ns.ref == "" {
		ns.ref, ns.nodeID = refString(ref), nodeIDForRef(ref)
	}
	return ns, ""
}

// readNamespace reads the /NS string of namespace dictionary d, once per
// dictionary.
func (w *structureWalker) readNamespace(d pdfcpu_types.Dict) *structNamespace {
	addr := reflect.ValueOf(d).Pointer()
	if ns, ok := w.ns.byDict[addr]; ok {
		return ns
	}
	ns := &structNamespace{roleMap: d["RoleMapNS"]}
	if s := w.readNamespaceString(d["NS"]); s.ok {
		ns.uri, ns.hasURI, ns.id = s.uri, true, w.ns.uriID(s.uri)
	} else {
		ns.id = w.ns.newID()
	}
	w.ns.byDict[addr] = ns
	return ns
}

// readNamespaceString decodes the /NS value o of a namespace dictionary.
func (w *structureWalker) readNamespaceString(o pdfcpu_types.Object) namespaceString {
	ref, isRef := o.(pdfcpu_types.IndirectRef)
	if isRef {
		if s, ok := w.ns.strings[ref.ObjectNumber.Value()]; ok {
			return s
		}
	}
	uri, ok := decodeTextStringOK(w.mustDeref(o))
	s := namespaceString{uri, ok && utf8.ValidString(uri)}
	if isRef {
		w.ns.strings[ref.ObjectNumber.Value()] = s
	}
	return s
}

// readNamespaces reads the root's /Namespaces array.
func (w *structureWalker) readNamespaces(root pdfcpu_types.Dict) {
	v := w.mustDeref(root["Namespaces"])
	arr, ok := v.(pdfcpu_types.Array)
	switch {
	case v == nil:
		w.ns.unlisted = "the structure tree root has no /Namespaces array"
		return
	case !ok:
		w.ns.unlisted = fmt.Sprintf("the structure tree root's /Namespaces is %s, not an array", objKind(v))
		return
	}
	w.ns.unlisted = "it is not listed in the structure tree root's /Namespaces"
	for _, o := range arr {
		if ns, _ := w.namespaceOf(o); ns != nil {
			w.ns.listed[ns.id] = true
		}
	}
}

// readElementNamespace reads the /NS of element d into e and, when the raw
// structure type rawS is not "", judges that type.
func (w *structureWalker) readElementNamespace(d pdfcpu_types.Dict, e *StructElem, rawS string) {
	ns := w.ns.def
	if o := d["NS"]; o != nil {
		named, msg := w.namespaceOf(o)
		if msg != "" {
			e.nsErr = "/NS is " + msg
		}
		if named != nil {
			ns = named
			w.checkNamespace(ns)
		}
	}
	e.nsRead = true
	if rawS == "" {
		return
	}
	r := w.typeResultOf(structType{rawS, ns})
	e.nsTargetErr = r.badTarget
	if r.failed != nil {
		panic(r.failed)
	}
	e.nsTypeErr = r.err
	e.nsWalked = true
	if ns == w.ns.def && e.nsErr == "" && r.err == "" && (pdf2StructTypes[r.standard] || isHeadingType(r.standard)) {
		e.nsNeeded = r.standard
	}
}

// checkNamespace records the problems of a namespace dictionary an element
// names, once per dictionary. A direct dictionary is reported on its element.
func (w *structureWalker) checkNamespace(ns *structNamespace) {
	if ns.checked || ns.ref == "" {
		return
	}
	ns.checked = true
	if !ns.hasURI {
		w.namespaceProblem(ns, "has no usable /NS string to name its namespace")
	}
	if !w.ns.listed[ns.id] {
		w.namespaceProblem(ns, "is named by a structure element, but "+w.ns.unlisted)
	}
}

// namespaceProblem records a finding on the indirect dictionary of ns.
func (w *structureWalker) namespaceProblem(ns *structNamespace, msg string) {
	w.report.nsProblems = append(w.report.nsProblems, objHit(ns.ref, ns.nodeID, ns.dictText()+" "+msg))
}

// typeResult is the outcome of one namespacedType walk.
type typeResult struct {
	// err is what namespacedType returned.
	err string
	// standard is the last standard type the walk reached, "" for none.
	standard string
	// badTarget describes the first /RoleMapNS array of a direct namespace
	// dictionary the walk met that does not name its target namespace by a
	// reference to a dictionary.
	badTarget string
	// failed is what the walk panicked with, nil when it ended.
	failed any
}

// typeResultOf walks t with namespacedType, once per type, a walk that panics
// included.
func (w *structureWalker) typeResultOf(t structType) (r *typeResult) {
	if r, ok := w.ns.types[t]; ok {
		return r
	}
	r = &typeResult{}
	w.ns.types[t] = r
	defer func() { r.failed = recover() }()
	r.err = w.namespacedType(t, r)
	return r
}

// roleStep is what a structure type maps to.
type roleStep struct {
	to structType
	// mapped is false when the type has no usable mapping; bad then describes
	// an entry whose value is not a mapping.
	mapped bool
	bad    string
	// viaRoleMap is set when the root's /RoleMap maps the type, not a
	// /RoleMapNS.
	viaRoleMap bool
	// badTarget says why the target namespace of a /RoleMapNS array is not a
	// reference to a namespace dictionary.
	badTarget string
}

// roleStepOf returns the mapping of t: the /RoleMapNS of its namespace when it
// has one, else /RoleMap for a type in the PDF 1.7 namespace. A /RoleMapNS
// name, and an array whose second item leads to no dictionary, give a type in
// the default namespace. It panics with an unreadable when the mapping cannot
// be read.
func (w *structureWalker) roleStepOf(t structType) roleStep {
	roleMap, ok := w.mustDeref(t.ns.roleMap).(pdfcpu_types.Dict)
	if !ok {
		if !t.ns.hasURI || t.ns.uri != pdf17NamespaceURI {
			return roleStep{}
		}
		if err := cmp.Or(w.roleMapErr, w.roleMapErrs[t.name]); err != nil {
			panic(unreadable{err})
		}
		if to, ok := w.roleMap[t.name]; ok {
			return roleStep{to: structType{to, w.ns.def}, mapped: true, viaRoleMap: true}
		}
		if kind, ok := w.ns.roleMapNotName[t.name]; ok {
			return roleStep{bad: fmt.Sprintf("/RoleMap maps %s to %s, not a name", typeText(t.name), kind)}
		}
		return roleStep{}
	}
	switch v := w.mustDeref(roleMap[t.name]).(type) {
	case nil:
		return roleStep{}
	case pdfcpu_types.Name:
		return roleStep{to: structType{v.Value(), w.ns.def}, mapped: true}
	case pdfcpu_types.Array:
		if len(v) >= 2 {
			if name, ok := w.mustDeref(v[0]).(pdfcpu_types.Name); ok {
				ns, msg := w.namespaceOf(v[1])
				if ns == nil {
					ns = w.ns.def
				}
				return roleStep{to: structType{name.Value(), ns}, mapped: true, badTarget: msg}
			}
		}
		return roleStep{bad: fmt.Sprintf("/RoleMapNS maps %s to an array that is not a name and a namespace", typeText(t.name))}
	default:
		return roleStep{bad: fmt.Sprintf("/RoleMapNS maps %s to %s, not a name or an array of a name and a namespace", typeText(t.name), objKind(v))}
	}
}

// namespacedType follows start through /RoleMapNS and /RoleMap and returns ""
// when it is, or maps to, a standard structure type of its namespace, else the
// fault as a clause that follows the element's name. The first standard type
// after start decides, but the walk goes on past it to find a mapping that
// returns to a type already met, or that stays in or returns to a namespace
// already met, which are faults too. Once a walk that began in /RoleMapNS has
// a standard type, /RoleMap is not followed further. Unusable target namespaces
// met on the way are recorded, those of direct dictionaries in r, as is the last
// standard type reached.
func (w *structureWalker) namespacedType(start structType, r *typeResult) string {
	at := "/S " + start.text()
	w.ns.walks++
	walk := w.ns.walks
	cur := w.typeNodeOf(start)
	cur.key.walk = walk
	firstIn := map[int]structType{start.ns.id: start}
	var sameNS, bad string
	fromNS, standard := false, false
	if cur.std {
		r.standard = cur.name
	}
	for steps := 0; cur.name != ""; steps++ {
		w.follow(cur)
		st := &cur.step
		if !st.mapped {
			bad = st.bad
			break
		}
		if st.viaRoleMap && fromNS && standard {
			break
		}
		if steps == maxRoleSteps {
			// A same-namespace mapping is certain whatever the unread rest of
			// the chain holds.
			if sameNS != "" {
				return at + sameNS
			}
			return fmt.Sprintf("%s: role mapping has more than %d steps; not followed further", at, maxRoleSteps)
		}
		if st.badTarget != "" {
			w.badTargetProblem(cur.structType, st.badTarget, r)
		}
		cur = cur.next
		if cur.std {
			standard, r.standard = true, cur.name
		}
		if st.viaRoleMap && fromNS && standard {
			break
		}
		if cur.key.walk == walk {
			return fmt.Sprintf("%s: role mapping returns to %s", at, cur.text())
		}
		cur.key.walk = walk
		if st.viaRoleMap {
			continue
		}
		fromNS = true
		// Only the first mapping within a namespace is named, and with no URI
		// there is nothing to compare.
		if sameNS != "" || !cur.ns.hasURI {
			continue
		}
		first, met := firstIn[cur.ns.id]
		switch {
		case !met:
			firstIn[cur.ns.id] = cur.structType
		case first == start:
			sameNS = fmt.Sprintf(" is role mapped to %s in the same namespace", typeText(cur.name))
		default:
			sameNS = fmt.Sprintf(" is role mapped to %s and from there to %s in the same namespace", first.text(), typeText(cur.name))
		}
	}

	if sameNS != "" {
		return at + sameNS
	}
	if standard || cur.structType == start && start.standard() {
		return ""
	}
	if bad != "" {
		bad = ", and " + bad
	}
	switch {
	case start.standard():
		return fmt.Sprintf("%s is a standard structure type that role mapping takes to %s, which is not one%s", at, cur.text(), bad)
	case cur.structType != start:
		return fmt.Sprintf("%s is role mapped to %s, which is not a standard structure type%s", at, cur.text(), bad)
	case bad != "":
		return at + " is not a standard structure type" + bad
	}
	return at + " is not a standard structure type and is not role mapped"
}

// badTargetProblem records that the /RoleMapNS array of t does not name its
// target namespace by a reference to a dictionary: once per namespace
// dictionary and key, or in r when that dictionary is direct.
func (w *structureWalker) badTargetProblem(t structType, msg string, r *typeResult) {
	if t.ns.ref == "" {
		if r.badTarget == "" {
			r.badTarget = fmt.Sprintf("the target namespace in the /RoleMapNS entry of %s is %s", t.text(), msg)
		}
		return
	}
	if t.ns.badTargets[t.name] {
		return
	}
	if t.ns.badTargets == nil {
		t.ns.badTargets = map[string]bool{}
	}
	t.ns.badTargets[t.name] = true
	w.namespaceProblem(t.ns, fmt.Sprintf("has a /RoleMapNS entry %s whose target namespace is %s", typeText(t.name), msg))
}
