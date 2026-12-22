//go:build !js

package gpu

import (
	"go/ast"
	"go/parser"
	"go/token"
	"runtime"
	"testing"
	"unsafe"

	"github.com/sushvibez/gfx/ffi"
)

// Reviewer tests for the ticket "a Go callback moves the stack inside a
// native call" (#333), on gpu's side of it. None needs a GPU.

// rvStrlen is the C library's strlen, which reads its argument and calls
// nothing back.
func rvStrlen(t *testing.T) uintptr {
	t.Helper()
	names := []string{"libc.so.6", "libc.so"}
	switch runtime.GOOS {
	case "windows":
		names = []string{"msvcrt.dll"}
	case "darwin":
		names = []string{"/usr/lib/libSystem.B.dylib"}
	}
	lib, err := ffi.Open(names...)
	if err != nil {
		t.Skip(err)
	}
	addr, err := lib.Sym("strlen")
	if err != nil {
		t.Skip(err)
	}
	return addr
}

// rvStub has the shape of a generated stub (zffi_gen.go): a typed pointer
// parameter, converted in ffi.Call's argument list.
func rvStub(fn uintptr, text *[8]byte) uintptr {
	return ffi.Call(fn, uintptr(unsafe.Pointer(text)), 0, 0, 0, 0, 0)
}

type rvOwner struct{ text [8]byte }

var rvLen uintptr

// The rule's second leg is the compiler's: an object whose address is
// converted in ffi.Call's argument list is on the heap. gpu is another
// package than ffi, and its conversions sit in stubs that are inlined
// into their callers, so the directive has to travel with ffi.Call's
// export data and survive the inlining. Seen from here as the one
// allocation a local costs, directly and through a stub, and none for an
// object that is already off the stack.
func TestReviewFFI333CallMakesAnotherPackagesLocalEscape(t *testing.T) {
	strlen := rvStrlen(t)
	direct := testing.AllocsPerRun(100, func() {
		text := [8]byte{'h', 'e', 'l', 'l', 'o'}
		rvLen = ffi.Call(strlen, uintptr(unsafe.Pointer(&text)), 0, 0, 0, 0, 0)
	})
	if rvLen != 5 || direct != 1 {
		t.Errorf("a local passed to ffi.Call from gpu: strlen %d (want 5), %.0f allocs (want 1: the local, moved off the stack)", rvLen, direct)
	}
	stub := testing.AllocsPerRun(100, func() {
		text := [8]byte{'h', 'e', 'l', 'l', 'o', '!'}
		rvLen = rvStub(strlen, &text)
	})
	if rvLen != 6 || stub != 1 {
		t.Errorf("a local passed through a stub: strlen %d (want 6), %.0f allocs (want 1: the local, moved off the stack)", rvLen, stub)
	}
	o := &rvOwner{text: [8]byte{'h', 'i'}}
	held := testing.AllocsPerRun(100, func() {
		rvLen = rvStub(strlen, &o.text)
	})
	if rvLen != 2 || held != 0 {
		t.Errorf("a long-lived object's field through a stub: strlen %d (want 2), %.0f allocs (want 0)", rvLen, held)
	}
}

// rvFree is the slots of a pool that are free right now. Borrowing them
// all and giving them back leaves the pool as it was.
func rvFree[T any](p *ffi.Pool[T]) map[int]bool {
	free := map[int]bool{}
	for {
		_, slot := p.Get()
		if slot < 0 {
			break
		}
		free[slot] = true
	}
	for slot := range free {
		p.Put(slot)
	}
	return free
}

// rvPanics runs f and reports whether it panicked.
func rvPanics(f func()) (panicked bool) {
	defer func() { panicked = recover() != nil }()
	f()
	return false
}

// DEFECT (minor). The four places gpu borrows from an ffi.Pool give the
// loan back on the ordinary way out only. A panic between Get and Put
// that somebody recovers (a nil view or buffer here; anything a callback
// or a later line raises in general) leaves the slot lent for good, and
// once 16 are gone that path allocates on every call for the rest of the
// process, which is what the pool was there to avoid. Nothing wrong is
// read or written; the loss is silent.
func TestReviewFFI333PoolLoanReturnedWhenTheCallPanics(t *testing.T) {
	passesBefore, submitsBefore := rvFree(&passBlockPool), rvFree(&submitBatches)
	// Whatever this test leaves lent, give back, so later tests see the
	// pools as they were.
	defer func() {
		for slot := range passesBefore {
			passBlockPool.Put(slot)
		}
		for slot := range submitsBefore {
			submitBatches.Put(slot)
		}
	}()
	const n = 3
	for i := 0; i < n; i++ {
		var e CommandEncoder
		if !rvPanics(func() { e.BeginRenderPassTargets([]PassColor{{}}, nil) }) { // a nil view
			t.Fatal("BeginRenderPassTargets with a nil view did not panic; the test needs another way in")
		}
		var q Queue
		if !rvPanics(func() { q.Submit(nil) }) { // a nil command buffer
			t.Fatal("Submit of a nil buffer did not panic; the test needs another way in")
		}
	}
	if lost := len(passesBefore) - len(rvFree(&passBlockPool)); lost != 0 {
		t.Errorf("%d pass-block loans were not given back after %d begin calls panicked", lost, n)
	}
	if lost := len(submitsBefore) - len(rvFree(&submitBatches)); lost != 0 {
		t.Errorf("%d submit-batch loans were not given back after %d Submit calls panicked", lost, n)
	}
}

// DEFECT (minor). TestNativePointersGoThroughFFI says it sees "a
// conversion of an expression spelled unsafe.Pointer(...), or of a name
// declared unsafe.Pointer in the same function". A name declared with :=,
// which is how Go code declares most of its names, is not seen: the two
// lines below turn the address of a stack object into a word wgpu would
// read, outside any ffi call, and the guard's own helpers call the
// conversion harmless. The first case is the control: the one-line
// spelling is seen.
func TestReviewFFI333GuardSeesPointerDeclaredWithShortVarDecl(t *testing.T) {
	cases := []struct {
		name, body string
	}{
		{"one expression", `var desc struct{ next uintptr }; var x int
			desc.next = uintptr(unsafe.Pointer(&x))`},
		{"var with a type", `var desc struct{ next uintptr }; var x int
			var p unsafe.Pointer = unsafe.Pointer(&x)
			desc.next = uintptr(p)`},
		{"short variable declaration", `var desc struct{ next uintptr }; var x int
			p := unsafe.Pointer(&x)
			desc.next = uintptr(p)`},
	}
	for _, c := range cases {
		src := "package gpu\nimport \"unsafe\"\nfunc f() {\n" + c.body + "\n}\n"
		f, err := parser.ParseFile(token.NewFileSet(), "case.go", src, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		fn := f.Decls[len(f.Decls)-1].(*ast.FuncDecl)
		names := unsafePointerNames(fn)
		seen := 0
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "uintptr" && isUnsafePointer(call.Args[0], names) {
				seen++
			}
			return true
		})
		if seen != 1 {
			t.Errorf("%s: the guard sees %d pointer-to-uintptr conversions, want 1", c.name, seen)
		}
	}
}
