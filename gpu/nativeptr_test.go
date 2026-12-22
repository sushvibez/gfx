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
// says why: a Go callback inside the call can move the stack). The
// compiler enforces that for a pointer converted in the argument list of
// ffi.Call, which is where the generated stubs convert theirs, and
// ffi.Ptr does it for an address stored inside a block. What neither can
// catch is a plain uintptr(unsafe.Pointer(&x)) written somewhere else:
// the object stays on the stack and the word looks like any other. This
// test reads the package's sources, for every platform at once, and
// holds them to the rule:
//
//   - a pointer becomes a uintptr only in the argument list of ffi.Call,
//     ffi.CallStack or ffi.CallF, or through ffi.Ptr;
//   - ffi.Borrowed, which leaves its object where it is, is used in
//     writePayload and nowhere else.
//
// What it sees is syntax: a conversion of an expression spelled
// unsafe.Pointer(...), or of a name declared unsafe.Pointer in the same
// function. A pointer that reaches a uintptr some other way (through
// reflect, or a conversion in another package) is not seen.
func TestNativePointersGoThroughFFI(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var bad []string
	borrowed := map[string]int{}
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
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			pointers := unsafePointerNames(fn)
			// allowed holds the conversions that sit in the argument list
			// of an ffi call.
			allowed := map[ast.Node]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				switch selector(call.Fun) {
				case "ffi.Call", "ffi.CallStack", "ffi.CallF":
					for _, a := range call.Args {
						allowed[a] = true
					}
				case "ffi.Borrowed":
					borrowed[fn.Name.Name]++
				}
				return true
			})
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 1 || allowed[call] {
					return true
				}
				if id, ok := call.Fun.(*ast.Ident); !ok || id.Name != "uintptr" {
					return true
				}
				if !isUnsafePointer(call.Args[0], pointers) {
					return true
				}
				bad = append(bad, fset.Position(call.Pos()).String()+" in "+fn.Name.Name)
				return true
			})
		}
	}
	if files < 10 {
		t.Fatalf("read %d source files: the test is not looking at the package", files)
	}
	sort.Strings(bad)
	for _, b := range bad {
		t.Errorf("%s: a pointer becomes a uintptr outside an ffi call's arguments; use ffi.Ptr, so its object cannot be on the stack", b)
	}
	if len(borrowed) != 1 || borrowed["writePayload"] != 1 {
		t.Errorf("ffi.Borrowed is used in %v; it is for writePayload alone (one use), and each further use needs the argument written there", borrowed)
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

// unsafePointerNames is the names a function declares with the type
// unsafe.Pointer: parameters, results and var declarations.
func unsafePointerNames(fn *ast.FuncDecl) map[string]bool {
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
	add(fn.Type.Params)
	add(fn.Type.Results)
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if v, ok := n.(*ast.ValueSpec); ok && selector(v.Type) == "unsafe.Pointer" {
			for _, n := range v.Names {
				names[n.Name] = true
			}
		}
		return true
	})
	return names
}

// isUnsafePointer reports whether e is spelled as an unsafe.Pointer: a
// conversion to it, or one of the function's names of that type.
func isUnsafePointer(e ast.Expr, names map[string]bool) bool {
	switch e := e.(type) {
	case *ast.ParenExpr:
		return isUnsafePointer(e.X, names)
	case *ast.CallExpr:
		return selector(e.Fun) == "unsafe.Pointer"
	case *ast.Ident:
		return names[e.Name]
	}
	return false
}
