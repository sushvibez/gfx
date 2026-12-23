//go:build !js

package gpu

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"sort"
	"strings"
	"testing"
)

// Nothing wgpu reads or writes may be on a goroutine's stack (ffi/call.go
// says why: the runtime moves a stack at any Go function's prologue, on
// the way into a native call and in a callback inside one, and a word
// made from a stack address does not follow). The compiler enforces that
// for a pointer converted in the argument list of ffi.Call, which is
// where the generated stubs convert theirs, and ffi.Ptr does it for an
// address stored inside a block. What neither can catch is a plain
// uintptr(unsafe.Pointer(&x)) written somewhere else: the object stays on
// the stack and the word looks like any other. This test reads the
// package's sources, for every platform at once, and holds them to the
// rule: a pointer becomes a uintptr only in the argument list of
// ffi.Call, ffi.CallStack or ffi.CallF, or through ffi.Ptr.
//
// What it sees is spelling, in every function body and every function
// literal, those of package-level variables included: a conversion to
// uintptr of
//
//   - an expression spelled unsafe.Pointer(...) or unsafe.Add(...);
//   - a name the same declaration gives the type unsafe.Pointer: a
//     parameter, a result, a var, or a name assigned such an expression
//     (p := unsafe.Pointer(&x), p = unsafe.Add(q, n), and names assigned
//     from those in turn).
//
// What it does not see:
//
//   - an unsafe.Pointer that reaches the conversion through a struct
//     field, an element, or the result of a call other than the two above
//     (it would take the types to know those: go/types over each
//     platform's file set);
//   - a word punned out of a pointer (*(*uintptr)(unsafe.Pointer(&p)))
//     or made through reflect, or a conversion in another package;
//   - the elements of the slices given to ffi.CallStack and ffi.CallF,
//     which are words by the time they are there: the directive does not
//     reach them, so an address among them needs ffi.Ptr like any nested
//     one;
//   - lifetime: an object ffi.Ptr moved to the heap has to be kept alive
//     across the call by hand (runtime.KeepAlive, or a later use), and
//     nothing here checks that one is there.
func TestNativePointersGoThroughFFI(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var bad []string
	files := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || strings.HasSuffix(name, "_js.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if jsOnly(f) {
			continue
		}
		files++
		for _, d := range f.Decls {
			where := "a package-level declaration"
			if fn, ok := d.(*ast.FuncDecl); ok {
				where = fn.Name.Name
			}
			for _, pos := range strayConversions(d) {
				bad = append(bad, fset.Position(pos).String()+" in "+where)
			}
		}
	}
	if files < 10 {
		t.Fatalf("read %d source files: the test is not looking at the package", files)
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Errorf("%s: a pointer becomes a uintptr outside an ffi call's arguments; use ffi.Ptr, so its object cannot be on the stack", b)
	}
}

// strayConversions is the positions, in one top-level declaration, of
// the conversions of a pointer to a uintptr that are not in the argument
// list of an ffi call.
func strayConversions(decl ast.Node) []token.Pos {
	pointers := unsafePointerNamesIn(decl)
	// allowed holds the conversions that sit in the argument list of an
	// ffi call.
	allowed := map[ast.Node]bool{}
	ast.Inspect(decl, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			switch selector(call.Fun) {
			case "ffi.Call", "ffi.CallStack", "ffi.CallF":
				for _, a := range call.Args {
					allowed[a] = true
				}
			}
		}
		return true
	})
	var stray []token.Pos
	ast.Inspect(decl, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || len(call.Args) != 1 || allowed[call] {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "uintptr" {
			return true
		}
		if isUnsafePointer(call.Args[0], pointers) {
			stray = append(stray, call.Pos())
		}
		return true
	})
	return stray
}

// The guard catches what it says it catches, and nothing in the argument
// list of an ffi call.
func TestNativePointerGuardCases(t *testing.T) {
	cases := []struct {
		name, src string
		want      int
	}{
		{"one expression", `func f() { var x int; d.next = uintptr(unsafe.Pointer(&x)) }`, 1},
		{"var with a type", `func f() { var x int; var p unsafe.Pointer = unsafe.Pointer(&x); d.next = uintptr(p) }`, 1},
		{"var without a type", `func f() { var x int; var p = unsafe.Pointer(&x); d.next = uintptr(p) }`, 1},
		{"short variable declaration", `func f() { var x int; p := unsafe.Pointer(&x); d.next = uintptr(p) }`, 1},
		{"assigned later", `func f() { var x int; p := unsafe.Pointer(nil); _ = p; q := p; d.next = uintptr(q) }`, 1},
		{"unsafe.Add", `func f() { var x [2]int; d.next = uintptr(unsafe.Add(unsafe.Pointer(&x), 8)) }`, 1},
		{"a parameter", `func f(p unsafe.Pointer) { d.next = uintptr(p) }`, 1},
		{"a function literal of a package-level variable", `var cb = func() { var x int; p := unsafe.Pointer(&x); d.next = uintptr(p) }`, 1},
		{"a function literal in a function", `func f() { g := func() { var x int; d.next = uintptr(unsafe.Pointer(&x)) }; g() }`, 1},
		{"in an ffi call's arguments", `func f() { var x int; ffi.Call(fn, uintptr(unsafe.Pointer(&x)), 0, 0, 0, 0, 0) }`, 0},
		{"through ffi.Ptr", `func f() { var x int; d.next = ffi.Ptr(unsafe.Pointer(&x)) }`, 0},
		{"an integer", `func f() { n := 3; d.next = uintptr(n) }`, 0},
		// The blind spots the comment above lists, so that a change which
		// closes one shows up here.
		{"through a field (not seen)", `func f() { var x int; s.p = unsafe.Pointer(&x); d.next = uintptr(s.p) }`, 0},
		{"through a call (not seen)", `func f() { d.next = uintptr(ptrOf()) }`, 0},
	}
	for _, c := range cases {
		src := "package gpu\nimport (\"unsafe\"; \"github.com/sushvibez/gfx/ffi\")\nvar d struct{ next uintptr }\n" + c.src + "\n"
		f, err := parser.ParseFile(token.NewFileSet(), "case.go", src, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := len(strayConversions(f.Decls[len(f.Decls)-1]))
		if got != c.want {
			t.Errorf("%s: the guard reports %d conversions, want %d", c.name, got, c.want)
		}
	}
}

// jsOnly reports whether a file is built for js alone.
func jsOnly(f *ast.File) bool {
	for _, g := range f.Comments {
		if g.Pos() > f.Package {
			break
		}
		for _, c := range g.List {
			if strings.TrimSpace(c.Text) == "//go:build js" {
				return true
			}
		}
	}
	return false
}

// selector is "pkg.Name" for a selector on a plain identifier.
func selector(e ast.Expr) string {
	s, ok := e.(*ast.SelectorExpr)
	if !ok {
		return ""
	}
	x, ok := s.X.(*ast.Ident)
	if !ok {
		return ""
	}
	return x.Name + "." + s.Sel.Name
}

// unsafePointerNames is the names a function gives the type
// unsafe.Pointer (see unsafePointerNamesIn).
func unsafePointerNames(fn *ast.FuncDecl) map[string]bool { return unsafePointerNamesIn(fn) }

// unsafePointerNamesIn is the names one top-level declaration gives the
// type unsafe.Pointer: parameters and results (of the function and of the
// literals in it), vars declared with that type, and names declared or
// assigned from an expression spelled as an unsafe.Pointer, which may be
// one of the names already found (so it runs until it finds no more).
// A name is taken for the whole declaration: scopes are not told apart,
// which errs towards reporting.
func unsafePointerNamesIn(decl ast.Node) map[string]bool {
	names := map[string]bool{}
	add := func(fl *ast.FieldList) {
		if fl == nil {
			return
		}
		for _, f := range fl.List {
			if selector(f.Type) == "unsafe.Pointer" {
				for _, n := range f.Names {
					names[n.Name] = true
				}
			}
		}
	}
	ast.Inspect(decl, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncType:
			add(n.Params)
			add(n.Results)
		case *ast.ValueSpec:
			if selector(n.Type) == "unsafe.Pointer" {
				for _, id := range n.Names {
					names[id.Name] = true
				}
			}
		}
		return true
	})
	for found := true; found; {
		found = false
		note := func(lhs ast.Expr, rhs ast.Expr) {
			id, ok := lhs.(*ast.Ident)
			if ok && id.Name != "_" && !names[id.Name] && isUnsafePointer(rhs, names) {
				names[id.Name] = true
				found = true
			}
		}
		ast.Inspect(decl, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.AssignStmt:
				if len(n.Lhs) == len(n.Rhs) {
					for i := range n.Lhs {
						note(n.Lhs[i], n.Rhs[i])
					}
				}
			case *ast.ValueSpec:
				if len(n.Names) == len(n.Values) {
					for i := range n.Names {
						note(n.Names[i], n.Values[i])
					}
				}
			}
			return true
		})
	}
	return names
}

// isUnsafePointer reports whether e is spelled as an unsafe.Pointer: a
// conversion to it, unsafe.Add, or one of the declaration's names of that
// type.
func isUnsafePointer(e ast.Expr, names map[string]bool) bool {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return isUnsafePointer(e.X, names)
	case *ast.CallExpr:
		f := selector(e.Fun)
		return f == "unsafe.Pointer" || f == "unsafe.Add"
	case *ast.Ident:
		return names[e.Name]
	}
	return false
}
