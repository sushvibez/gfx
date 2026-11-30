package gml

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

// Strict validation (roadmap UI-17): the type and member metadata in
// typeinfo.go checked against a document before it runs. It reports
// element types nothing defines, attributes a type does not have, and
// handlers whose names no signal or property explains, each with its
// file, line and column.
//
// The rules:
//
//   - It is opt-in. Load, LoadString and Live keep their lenient
//     behaviour; Validate reports, and LoadChecked refuses a document
//     with diagnostics.
//   - A type is known if it is built in (typeinfo.go), registered with
//     RegisterPaintedType, a Templates control (T.Button with `import
//     QtQuick.Templates as T`), an inline `component`, a file component
//     beside the document, or a type from an imported module's qmldir.
//     File and module components are validated too, once each, and their
//     diagnostics name their own file.
//   - Members are checked only on types whose metadata lists them;
//     the others (effects, particles, 3D, charts, ...) are open: their
//     attributes are not checked, only their children.
//   - A member is valid if the type or a base has it, the element or its
//     component declares it (property, alias, signal), it is a group
//     (anchors.fill: the group must be a member) or an attached property
//     (Layout.fillWidth, Keys.onPressed: an upper-case first part).
//   - A handler is `on` + an upper-case letter. onFooChanged needs a
//     member foo; onFoo needs a signal foo, declared or in the metadata.

// Diagnostic codes.
const (
	DiagParse         = "parse"          // the file does not parse
	DiagUnknownType   = "unknown-type"   // no type of that name
	DiagUnknownMember = "unknown-member" // the type has no such attribute
	DiagBadHandler    = "bad-handler"    // no signal or property explains the handler name
)

// Diagnostic is one strict-validation finding.
type Diagnostic struct {
	Code string
	Path string
	Line int
	Col  int
	Msg  string
}

func (d Diagnostic) String() string {
	return fmt.Sprintf("%s:%d:%d: %s: %s", d.Path, d.Line, d.Col, d.Code, d.Msg)
}

// Diagnostics is a document's findings; as an error it lists them.
type Diagnostics []Diagnostic

func (ds Diagnostics) Error() string {
	var b strings.Builder
	for i, d := range ds {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(d.String())
	}
	return b.String()
}

// Validate checks a .gml or .qml file and the component files it uses.
// The error is only for a file that cannot be read.
func Validate(path string) (Diagnostics, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ValidateString(string(src), path), nil
}

// ValidateString checks source as if it were the file at path (its
// directory resolves file components and imports; path may be a bare
// name for markup with no directory).
func ValidateString(src, path string) Diagnostics {
	v := &validator{seen: map[string]bool{}}
	v.source(src, path)
	sort.SliceStable(v.diags, func(i, j int) bool {
		a, b := v.diags[i], v.diags[j]
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return a.Col < b.Col
	})
	return v.diags
}

// LoadChecked is Load for hosts that want strict validation: a document
// with any diagnostic is not loaded, and the error is its Diagnostics.
func LoadChecked(path string, env *Env) (*Document, error) {
	ds, err := Validate(path)
	if err != nil {
		return nil, err
	}
	if len(ds) > 0 {
		return nil, ds
	}
	return Load(path, env)
}

type validator struct {
	diags []Diagnostic
	seen  map[string]bool // files validated (or being validated)
	cache map[string]*node
}

// vfile is the per-file context: imports are per file in QML.
type vfile struct {
	path      string
	dir       string
	root      *node
	inline    map[string]*node  // inline components: name -> its element
	modTypes  map[string]string // imported module types: name -> file
	templates string            // the QtQuick.Templates alias
}

func (v *validator) report(f *vfile, code string, line, col int, format string, args ...any) {
	v.diags = append(v.diags, Diagnostic{Code: code, Path: f.path, Line: line, Col: col, Msg: fmt.Sprintf(format, args...)})
}

func (v *validator) source(src, path string) {
	if v.seen[path] {
		return
	}
	v.seen[path] = true
	root, err := Parse(src)
	if err != nil {
		line, col, msg := 0, 0, err.Error()
		se := locate(path, err)
		line, col, msg = se.Line, se.Col, se.Msg
		v.diags = append(v.diags, Diagnostic{Code: DiagParse, Path: path, Line: line, Col: col, Msg: msg})
		return
	}
	f := &vfile{path: path, root: root, inline: map[string]*node{}, modTypes: map[string]string{}}
	if path != "" && strings.ContainsAny(path, `/\`) {
		f.dir = filepath.Dir(path)
	}
	f.templates = templatesAlias(root)
	if f.dir != "" {
		for _, m := range root.imports {
			if dir := findModuleDir(f.dir, m); dir != "" {
				for name, file := range qmldirTypes(dir) {
					f.modTypes[name] = file
				}
			}
		}
	}
	collectInline(root, f.inline)
	v.element(f, root, nil)
}

// qmldirTypes lists a module directory's component types.
func qmldirTypes(dir string) map[string]string {
	data, err := os.ReadFile(filepath.Join(dir, "qmldir"))
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		fs := strings.Fields(line)
		if len(fs) < 2 || strings.HasPrefix(fs[0], "#") {
			continue
		}
		if fs[0] == "singleton" && len(fs) >= 4 {
			out[fs[1]] = filepath.Join(dir, fs[len(fs)-1])
			continue
		}
		last := fs[len(fs)-1]
		if len(fs) >= 2 && (strings.HasSuffix(last, ".qml") || strings.HasSuffix(last, ".gml")) && unicode.IsUpper(rune(fs[0][0])) {
			out[fs[0]] = filepath.Join(dir, last)
		}
	}
	return out
}

// collectInline records `component Name: Type {}` declarations anywhere
// in the file (they are in scope file-wide).
func collectInline(n *node, out map[string]*node) {
	if n.inline != "" && len(n.children) == 1 {
		out[n.inline] = n.children[0]
	}
	for _, c := range n.children {
		collectInline(c, out)
	}
}

// fileComponent parses a sibling or module component file, validating it
// once, and returns its root (nil when there is none).
func (v *validator) fileComponent(f *vfile, name string) *node {
	var paths []string
	if f.dir != "" {
		paths = append(paths, filepath.Join(f.dir, name+".gml"), filepath.Join(f.dir, name+".qml"))
	}
	if p, ok := f.modTypes[name]; ok {
		paths = append(paths, p)
	}
	for _, p := range paths {
		if v.cache == nil {
			v.cache = map[string]*node{}
		}
		if n, ok := v.cache[p]; ok {
			return n
		}
		src, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		root, err := Parse(string(src))
		if err != nil {
			root = nil
		}
		v.cache[p] = root
		v.source(string(src), p)
		if root == nil {
			return &node{typeName: "Item"} // reported as a parse error there
		}
		return root
	}
	return nil
}

// members is what an element of some type accepts.
type members struct {
	open    bool // no member metadata: attributes are not checked
	props   map[string]bool
	signals map[string]bool
}

func (m *members) addNode(n *node) {
	for _, p := range n.props {
		m.props[p.name] = true
	}
	for _, s := range n.signals {
		m.signals[s.name] = true
	}
	for _, fd := range n.funcs {
		m.props[fd.name] = true
	}
}

// resolve finds the members of a type, or reports false when no type of
// that name exists.
func (v *validator) resolve(f *vfile, typeName string, depth int) (*members, bool) {
	m := &members{props: map[string]bool{}, signals: map[string]bool{}}
	if depth > 16 {
		m.open = true
		return m, true
	}
	if isPaintedType(typeName) {
		m.open = true
		return m, true
	}
	if root, ok := f.inline[typeName]; ok {
		return v.componentMembers(f, root, depth)
	}
	name := typeName
	if f.templates != "" && strings.HasPrefix(name, f.templates+".") {
		name = strings.TrimPrefix(name, f.templates+".")
		if t := builtinType(name); t != nil {
			t.fill(m)
			return m, true
		}
		m.open = true
		return m, true
	}
	if i := strings.IndexByte(name, '.'); i >= 0 {
		if _, aliased := f.root.nsAliases[name[:i]]; aliased {
			name = name[i+1:] // QQC2.Button: a Qt module under an alias
		}
	}
	if !strings.Contains(name, ".") {
		if root := v.fileComponent(f, name); root != nil {
			return v.componentMembers(f, root, depth)
		}
	}
	if t := builtinType(name); t != nil {
		t.fill(m)
		return m, true
	}
	return nil, false
}

// componentMembers are a component's: its root type's members plus what
// its root declares.
func (v *validator) componentMembers(f *vfile, root *node, depth int) (*members, bool) {
	m, ok := v.resolve(f, root.typeName, depth+1)
	if !ok {
		m = &members{open: true, props: map[string]bool{}, signals: map[string]bool{}}
	}
	m.addNode(root)
	return m, true
}

func (v *validator) element(f *vfile, n *node, _ *members) {
	if n.typeName == "" || unicode.IsLower(rune(n.typeName[0])) {
		return // a group block folded into attributes, or a lone value
	}
	m, ok := v.resolve(f, n.typeName, 0)
	if !ok {
		v.report(f, DiagUnknownType, n.line, n.col, "unknown type %q", n.typeName)
	} else {
		// Copy before adding the element's own declarations.
		own := &members{open: m.open, props: map[string]bool{}, signals: map[string]bool{}}
		for k := range m.props {
			own.props[k] = true
		}
		for k := range m.signals {
			own.signals[k] = true
		}
		own.addNode(n)
		v.attrs(f, n, own)
	}
	for _, c := range n.children {
		v.element(f, c, nil)
	}
	for _, a := range n.attrs {
		if a.elem != nil {
			v.element(f, a.elem, nil)
		}
		v.exprElements(f, a.expr)
	}
	for _, p := range n.props {
		v.exprElements(f, p.def)
	}
}

// exprElements validates the elements inside a list value (states: [State {}]).
func (v *validator) exprElements(f *vfile, e expr) {
	switch x := e.(type) {
	case *elemExpr:
		v.element(f, x.n, nil)
	case *listExpr:
		for _, it := range x.items {
			v.exprElements(f, it)
		}
	}
}

func (v *validator) attrs(f *vfile, n *node, m *members) {
	for _, a := range n.attrs {
		name := a.name
		if name == "id" {
			continue
		}
		first, rest, dotted := strings.Cut(name, ".")
		if dotted && unicode.IsUpper(rune(first[0])) {
			continue // attached: Layout.fillWidth, Keys.onPressed, Component.onCompleted
		}
		last := name
		if dotted {
			last = name[strings.LastIndexByte(name, '.')+1:]
		}
		if a.stmt != nil || (len(last) > 2 && strings.HasPrefix(last, "on")) {
			if dotted {
				// A group's handler (drag.onActiveChanged): the group must exist.
				if !m.open && !m.props[first] {
					v.report(f, DiagUnknownMember, a.line, a.col, "%s has no member %q", n.typeName, first)
				}
				continue
			}
			v.handler(f, n, m, a)
			continue
		}
		_ = rest
		if m.open || m.props[first] {
			continue
		}
		v.report(f, DiagUnknownMember, a.line, a.col, "%s has no member %q", n.typeName, first)
	}
}

func (v *validator) handler(f *vfile, n *node, m *members, a attr) {
	rest := a.name[2:]
	under := len(rest) - len(strings.TrimLeft(rest, "_")) // on_FooChanged: the property _foo
	if under == len(rest) || !unicode.IsUpper(rune(rest[under])) {
		v.report(f, DiagBadHandler, a.line, a.col, "handler %q: a handler is on followed by an upper-case letter", a.name)
		return
	}
	if m.open {
		return
	}
	lower := rest[:under] + strings.ToLower(rest[under:under+1]) + rest[under+1:]
	if m.signals[lower] {
		return
	}
	if p, ok := strings.CutSuffix(lower, "Changed"); ok && p != "" && m.props[p] {
		return
	}
	if p, ok := strings.CutSuffix(lower, "Changed"); ok && p != "" {
		v.report(f, DiagBadHandler, a.line, a.col, "handler %q: %s has no property %q", a.name, n.typeName, p)
		return
	}
	v.report(f, DiagBadHandler, a.line, a.col, "handler %q: %s has no signal %q", a.name, n.typeName, lower)
}
