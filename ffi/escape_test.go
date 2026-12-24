//go:build !js

package ffi

import (
	"runtime"
	"sync"
	"testing"
	"unsafe"
)

// What Call is given may not be on the caller's stack, and the caller does
// not have to arrange that: converting a pointer in Call's argument list
// makes its object escape. Here the key and the array bsearch reads are
// declared as locals of a function running on a new goroutine, and the
// comparator grows the stack, which moves it. bsearch reads the array
// after the comparator has run and returns the address of an element: it
// has to be an element of the array where the caller still sees it.
// Without the escape the array is on the stack, bsearch reads the copy the
// goroutine left behind, and the address it returns is in memory the
// runtime has freed (which is what this returned on Windows, where Call
// was a plain function, and on the SysV platforms from 2026-12-22 until
// the directive came back).
func TestCallMovesItsPointerArgumentsOffTheStack(t *testing.T) {
	bsearch := bsearchAddr(t)
	defer resetCmp()
	resetCmp()
	cmpDepth.Store(4000)
	type result struct {
		got, lo, hi uintptr
		moved       bool
	}
	run := func() result {
		done := make(chan result)
		go func() {
			var mark [8]byte // stays on the stack: tells whether the stack moved
			before := uintptr(unsafe.Pointer(&mark))
			key := [1]int64{7}
			base := [4]int64{7, 7, 7, 7}
			got := Call(bsearch, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&base)), 4, 8, bsearchCmp(), 0)
			lo := uintptr(unsafe.Pointer(&base))
			r := result{got: got, lo: lo, hi: lo + unsafe.Sizeof(base), moved: uintptr(unsafe.Pointer(&mark)) != before}
			runtime.KeepAlive(&mark)
			done <- r
		}()
		return <-done
	}
	moved := 0
	for i := 0; i < 50; i++ {
		r := run()
		if r.moved {
			moved++
		}
		if r.got < r.lo || r.got >= r.hi {
			t.Fatalf("run %d: bsearch returned %#x, want an element of the caller's array [%#x, %#x) (stack moved: %v)", i, r.got, r.lo, r.hi, r.moved)
		}
	}
	if moved == 0 {
		t.Fatal("the stack never moved: the test did not test anything")
	}
}

// copyOwnAddress has memcpy copy the first word of a local of this frame
// into seen. That word is the local's own address, which the runtime
// rewrites when it moves the stack, so memcpy read the local where the
// caller has it exactly when what it copied is the local's address after
// the call.
//
//go:noinline
func copyOwnAddress(memcpy uintptr, seen *uintptr) bool {
	var block struct {
		self unsafe.Pointer
		pad  [56]byte
	}
	block.self = unsafe.Pointer(&block)
	Call(memcpy, uintptr(unsafe.Pointer(seen)), uintptr(unsafe.Pointer(&block)), unsafe.Sizeof(block.self), 0, 0, 0)
	ok := *seen == uintptr(unsafe.Pointer(&block))
	block.pad[0]++
	return ok
}

//go:noinline
func descend(n int, f func() bool) bool {
	if n == 0 {
		return f()
	}
	return descend(n-1, f) && n > 0
}

// No callback is needed for a stack to move under a word: Call is an
// ordinary function, and its prologue (and borrowBlock's under it) grows
// the stack when the caller happens to have left too little. The call is
// made at every depth of a small recursion on a new goroutine, so at some
// depths that is where the stack runs out; memcpy, which calls nothing
// back, has to have read the caller's local where the caller has it. It
// does because the local is not on the stack. With a word made from a
// stack address (the first version of this fix had a function for that,
// for upload bytes) 17 of these 4096 calls read the stack the goroutine
// had left on Windows and 68 on Linux.
func TestCallArgumentIsReadWhereTheCallerHasItAtEveryDepth(t *testing.T) {
	lib := openLibc(t)
	if runtime.GOOS == "windows" {
		var err error
		if lib, err = Open("msvcrt.dll"); err != nil {
			t.Skip(err)
		}
	}
	memcpy, err := lib.Sym("memcpy")
	if err != nil {
		t.Skip(err)
	}
	seen := new(uintptr)
	stale, first := 0, -1
	for d := 0; d < 4096; d++ {
		done := make(chan bool)
		go func() { done <- descend(d, func() bool { return copyOwnAddress(memcpy, seen) }) }()
		if !<-done {
			if stale++; first < 0 {
				first = d
			}
		}
	}
	if stale != 0 {
		t.Errorf("%d of 4096 calls (the first at depth %d): memcpy read the caller's local from where the stack had been", stale, first)
	}
}

// staysPut makes the calling goroutine's stack move (burn needs far more
// than a new goroutine has) and reports whether the object that was at p
// is still there.
//
//go:noinline
func staysPut(p uintptr, at func() uintptr) bool {
	burn(4000)
	return at() == p
}

// Ptr makes its object escape: it is not on the stack, so it does not move
// when the stack does, and a plain conversion leaves its object where the
// caller declared it. The pair is checked by moving the stack, which is
// the only thing that tells the two apart from outside the runtime; if a
// compiler change stopped Ptr's escape (it rests on the compiler having
// to assume a package variable may be true, as cgo's generated code does),
// the first half fails. The second half is the control: it shows the
// stack did move, and what a word made without Ptr is worth afterwards.
func TestPtrEscapes(t *testing.T) {
	type block struct{ a, b uint64 }
	var wg sync.WaitGroup
	wg.Add(1)
	var ptrStayed, plainStayed bool
	go func() {
		defer wg.Done()
		var viaPtr, plain block
		p := Ptr(unsafe.Pointer(&viaPtr))
		m := uintptr(unsafe.Pointer(&plain))
		ptrStayed = staysPut(p, func() uintptr { return uintptr(unsafe.Pointer(&viaPtr)) })
		plainStayed = uintptr(unsafe.Pointer(&plain)) == m
		runtime.KeepAlive(&viaPtr)
		runtime.KeepAlive(&plain)
	}()
	wg.Wait()
	if plainStayed {
		t.Fatal("the stack did not move: the test did not test anything")
	}
	if !ptrStayed {
		t.Error("an object passed to Ptr moved with the stack: Ptr no longer makes its object escape")
	}
}

// strlenAddr is libc's strlen: it takes a pointer and calls nothing back.
func strlenAddr(t testing.TB) uintptr {
	t.Helper()
	lib := openLibc(t)
	if runtime.GOOS == "windows" {
		var err error
		if lib, err = Open("msvcrt.dll"); err != nil {
			t.Skip(err)
		}
	}
	addr, err := lib.Sym("strlen")
	if err != nil {
		t.Skip(err)
	}
	return addr
}

// A pointer to an object that is already off the stack costs a call
// nothing: this is what lets a frame hand wgpu its descriptors without
// allocating (render/allocs_test.go holds the frames to it), given that
// the descriptors live in a long-lived object or a Pool. A pointer to a
// local costs the one allocation that moves it.
func TestCallPointerArgAllocation(t *testing.T) {
	strlen := strlenAddr(t)
	type owner struct{ text [8]byte }
	o := &owner{text: [8]byte{'h', 'e', 'l', 'l', 'o'}}
	var got uintptr
	offStack := testing.AllocsPerRun(100, func() {
		got = Call(strlen, uintptr(unsafe.Pointer(&o.text)), 0, 0, 0, 0, 0)
	})
	if got != 5 {
		t.Fatalf("strlen of a long-lived object's field = %d, want 5", got)
	}
	if offStack != 0 {
		t.Errorf("a call given a long-lived object's field: %.0f allocs, want 0", offStack)
	}
	local := testing.AllocsPerRun(100, func() {
		text := [8]byte{'h', 'e', 'l', 'l', 'o'}
		got = Call(strlen, uintptr(unsafe.Pointer(&text)), 0, 0, 0, 0, 0)
	})
	if got != 5 {
		t.Fatalf("strlen of a local = %d, want 5", got)
	}
	if local != 1 {
		t.Errorf("a call given a local: %.0f allocs, want 1 (the local, moved off the stack)", local)
	}
}

// A Pool lends each borrower its own value, gives an allocated one when
// all are lent, and takes them back.
func TestPool(t *testing.T) {
	var p Pool[[4]uint64]
	seen := map[*[4]uint64]bool{}
	var slots []int
	for i := 0; i < poolItems+3; i++ {
		v, slot := p.Get()
		if seen[v] {
			t.Fatalf("Get %d lent a value that is already lent", i)
		}
		seen[v] = true
		inPool := uintptr(unsafe.Pointer(v)) >= uintptr(unsafe.Pointer(&p.items[0])) &&
			uintptr(unsafe.Pointer(v)) < uintptr(unsafe.Pointer(&p.items[0]))+unsafe.Sizeof(p.items)
		if want := i < poolItems; inPool != want {
			t.Fatalf("Get %d: value in the pool's own memory = %v, want %v", i, inPool, want)
		}
		slots = append(slots, slot)
	}
	for _, s := range slots {
		p.Put(s)
	}
	if b := p.busy.Load(); b != 0 {
		t.Fatalf("after every Put the busy mask is %#x", b)
	}
	// Borrowing in a loop allocates nothing.
	if n := testing.AllocsPerRun(100, func() {
		_, slot := p.Get()
		p.Put(slot)
	}); n != 0 {
		t.Errorf("Get and Put: %.0f allocs, want 0", n)
	}
	// From many goroutines at once nobody is lent a value somebody holds.
	var wg sync.WaitGroup
	var clash sync.Map
	for g := 0; g < 32; g++ {
		wg.Add(1)
		go func(g uint64) {
			defer wg.Done()
			for i := 0; i < 2000; i++ {
				v, slot := p.Get()
				v[0] = g
				runtime.Gosched()
				if v[0] != g {
					clash.Store(g, true)
				}
				p.Put(slot)
			}
		}(uint64(g) + 1)
	}
	wg.Wait()
	clash.Range(func(k, _ any) bool {
		t.Errorf("goroutine %v had its borrowed value written by another", k)
		return true
	})
}
