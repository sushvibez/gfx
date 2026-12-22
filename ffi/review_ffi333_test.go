//go:build !js

package ffi

import (
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"
)

// Reviewer tests for the ticket "a Go callback moves the stack inside a
// native call" (#333). They do not share a comparator, a stack consumer
// or a way of moving the stack with callback_stack_test.go and
// escape_test.go:
//
//   - the comparator is rvCompare, which orders elements and runs, once,
//     whatever the element names (so each call has its own behaviour and
//     calls can overlap);
//   - the stack grows by a kilobyte a frame (rvDeep), and it shrinks
//     while the callback is parked on a channel and another goroutine
//     runs a collection, which is the ordinary way a goroutine's stack is
//     shrunk (the implementer's test calls runtime.GC from the callback
//     itself);
//   - every call that is said to have moved the stack is checked to have
//     moved it, call by call, not once in a batch.

// rvLibc is a function of the C library: msvcrt.dll's on Windows.
func rvLibc(t testing.TB, name string) uintptr {
	t.Helper()
	var lib *Lib
	if runtime.GOOS == "windows" {
		var err error
		if lib, err = Open("msvcrt.dll"); err != nil {
			t.Skip(err)
		}
	} else {
		lib = openLibc(t)
	}
	addr, err := lib.Sym(name)
	if err != nil {
		t.Skip(err)
	}
	return addr
}

// rvElem is what bsearch and qsort are given: an order, and the action
// the comparator runs when it meets the element.
type rvElem struct {
	order int64
	id    int64 // a key of rvActions, or 0
}

var (
	rvActions sync.Map // int64 -> func()
	rvNextID  atomic.Int64
)

// rvOnCompare registers f to run, once, the first time the comparator is
// handed an element carrying the returned id.
func rvOnCompare(f func()) int64 {
	id := rvNextID.Add(1)
	rvActions.Store(id, f)
	return id
}

var rvCompare = sync.OnceValue(func() uintptr {
	return Callback(func(a, b uintptr) uintptr {
		// a and b are addresses the C side was given; the indirection
		// through &a is the spelling vet accepts for that.
		x := *(**rvElem)(unsafe.Pointer(&a))
		y := *(**rvElem)(unsafe.Pointer(&b))
		ox, oy, id := x.order, y.order, x.id
		if id == 0 {
			id = y.id
		}
		if f, ok := rvActions.LoadAndDelete(id); ok {
			f.(func())()
		}
		switch {
		case ox < oy:
			return ^uintptr(0) // -1 as a C int
		case ox > oy:
			return 1
		}
		return 0
	})
})

// rvDeep uses about n KB of stack.
//
//go:noinline
func rvDeep(n int) byte {
	var pad [1024]byte
	pad[n&1023] = byte(n)
	if n <= 0 {
		return pad[0]
	}
	return rvDeep(n-1) + pad[n&1023]
}

// rvOutcome is one bsearch made through Call.
type rvOutcome struct {
	got, want uintptr // what Call returned, and the element it had to return
	moved     bool    // the caller's frame was somewhere else after the call
	ran       bool    // the comparator ran the action
}

// rvSearch asks bsearch for the one element of a one-element array, with
// a comparator that runs during first. The key and the element are heap
// objects; mark is a local that stays on the stack and tells whether the
// stack moved between the two reads of its address, which are the last
// thing before the call and the first after it.
//
//go:noinline
func rvSearch(bsearch uintptr, during func()) (o rvOutcome) {
	var mark [16]byte
	ran := new(bool)
	id := rvOnCompare(func() {
		*ran = true
		during()
	})
	defer rvActions.Delete(id)
	key := &rvElem{order: 7, id: id}
	elem := &rvElem{order: 7}
	o.want = uintptr(unsafe.Pointer(elem))
	before := uintptr(unsafe.Pointer(&mark))
	o.got = Call(bsearch, uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(elem)), 1, unsafe.Sizeof(*elem), rvCompare(), 0)
	o.moved = uintptr(unsafe.Pointer(&mark)) != before
	o.ran = *ran
	mark[0]++
	runtime.KeepAlive(key)
	runtime.KeepAlive(elem)
	return o
}

// rvGo runs f on a new goroutine, so on a stack of its own, and waits.
func rvGo(f func()) {
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	<-done
}

// rvCollector runs a collection for whoever asks, on a goroutine of its
// own, and tells them when it is over. Stop it with the returned func.
func rvCollector() (collect func(), stop func()) {
	ask := make(chan chan struct{})
	go func() {
		for done := range ask {
			runtime.GC()
			close(done)
		}
	}()
	collect = func() {
		done := make(chan struct{})
		ask <- done
		<-done // parked here while the collector scans this goroutine
	}
	return collect, func() { close(ask) }
}

// Acceptance, growth: the result of a call comes back when the comparator
// outgrows the stack, and in every such call the stack is seen to move.
func TestReviewFFI333ResultAfterCallbackGrowsStack(t *testing.T) {
	bsearch := rvLibc(t, "bsearch")
	for i := 0; i < 12; i++ {
		var o rvOutcome
		rvGo(func() { o = rvSearch(bsearch, func() { rvDeep(2048) }) }) // 2 MB under a new goroutine
		if !o.ran {
			t.Fatalf("call %d: the comparator never ran", i)
		}
		if !o.moved {
			t.Fatalf("call %d: the stack did not move; the call proves nothing", i)
		}
		if o.got != o.want {
			t.Fatalf("call %d: bsearch returned %#x, want the element %#x (the stack moved during the call)", i, o.got, o.want)
		}
	}
}

// Acceptance, shrink: the goroutine has a large stack it no longer uses,
// the comparator parks, and a collection run by another goroutine halves
// the stack under the native call. That the move was a shrink is shown
// from outside: the recursion that fitted before the call without moving
// the stack moves it again after.
func TestReviewFFI333ResultAfterCollectorShrinksStackInCallback(t *testing.T) {
	bsearch := rvLibc(t, "bsearch")
	collect, stop := rvCollector()
	defer stop()
	const deep = 1500 // KB
	shrunk := 0
	for i := 0; i < 6; i++ {
		var o rvOutcome
		var fitted, regrew bool
		rvGo(func() {
			var mark [16]byte
			rvDeep(deep) // the stack is now 2 MB or more, nearly all of it unused
			a := uintptr(unsafe.Pointer(&mark))
			rvDeep(deep)
			fitted = uintptr(unsafe.Pointer(&mark)) == a
			o = rvSearch(bsearch, collect)
			b := uintptr(unsafe.Pointer(&mark))
			rvDeep(deep)
			regrew = uintptr(unsafe.Pointer(&mark)) != b
			mark[0]++
		})
		if !o.ran {
			t.Fatalf("call %d: the comparator never ran", i)
		}
		if o.got != o.want {
			t.Fatalf("call %d: bsearch returned %#x, want the element %#x (stack moved during the call: %v)", i, o.got, o.want, o.moved)
		}
		if o.moved && fitted && regrew {
			shrunk++
		}
	}
	if shrunk == 0 {
		t.Fatal("no call had its stack shrunk under it; the test proves nothing")
	}
	t.Logf("%d of 6 calls had their stack shrunk under them", shrunk)
}

// rvSortLocal has qsort sort two elements the caller declares as a local.
// qsort swaps them after the comparator has returned, so if the array
// were on the stack and the comparator moved it, the swap would land in
// the stack the goroutine has left and the caller would see them unsorted.
//
//go:noinline
func rvSortLocal(qsort uintptr, during func()) (sorted, moved bool) {
	var mark [16]byte
	id := rvOnCompare(during)
	defer rvActions.Delete(id)
	pair := [2]rvElem{{order: 2, id: id}, {order: 1, id: id}}
	before := uintptr(unsafe.Pointer(&mark))
	Call(qsort, uintptr(unsafe.Pointer(&pair)), 2, unsafe.Sizeof(pair[0]), rvCompare(), 0, 0)
	moved = uintptr(unsafe.Pointer(&mark)) != before
	sorted = pair[0].order == 1 && pair[1].order == 2
	mark[0]++
	return sorted, moved
}

// Acceptance, arguments: what Call is pointed at is where the caller
// still sees it after the stack moved, by growth and by shrink, when the
// native side writes to it after the callback.
func TestReviewFFI333NativeWriteAfterCallbackLandsInCallersLocal(t *testing.T) {
	qsort := rvLibc(t, "qsort")
	collect, stop := rvCollector()
	defer stop()
	for i := 0; i < 8; i++ {
		var sorted, moved bool
		rvGo(func() { sorted, moved = rvSortLocal(qsort, func() { rvDeep(2048) }) })
		if !moved {
			t.Fatalf("growth, call %d: the stack did not move; the call proves nothing", i)
		}
		if !sorted {
			t.Fatalf("growth, call %d: qsort's swap did not reach the caller's array", i)
		}
	}
	shrunk := 0
	for i := 0; i < 6; i++ {
		var sorted, moved bool
		rvGo(func() {
			rvDeep(1500)
			sorted, moved = rvSortLocal(qsort, collect)
		})
		if moved {
			shrunk++
		}
		if !sorted {
			t.Fatalf("shrink, call %d: qsort's swap did not reach the caller's array (stack moved: %v)", i, moved)
		}
	}
	if shrunk == 0 {
		t.Fatal("shrink: no call had its stack moved under it; the test proves nothing")
	}
}

// A call made from inside a callback, 80 deep: more calls in flight on
// one goroutine than the 64 blocks ffi keeps, so the innermost ones use
// the fallback, and the innermost comparator grows the stack under all
// of them. Each level must get its own element back.
func TestReviewFFI333NestedCallsDeeperThanTheBlockArray(t *testing.T) {
	bsearch := rvLibc(t, "bsearch")
	const depth = 80
	var wrong, reached atomic.Int64
	var nest func(level int)
	nest = func(level int) {
		if level == depth {
			reached.Add(1)
			rvDeep(512)
			return
		}
		o := rvSearch(bsearch, func() { nest(level + 1) })
		if !o.ran || o.got != o.want {
			wrong.Add(1)
		}
	}
	for i := 0; i < 3; i++ {
		rvGo(func() { nest(0) })
	}
	if reached.Load() != 3 {
		t.Fatalf("the innermost level was reached %d times, want 3", reached.Load())
	}
	if n := wrong.Load(); n != 0 {
		t.Fatalf("%d of %d nested calls did not get their own element back", n, 3*depth)
	}
}

// More calls inside native code at the same moment than ffi has blocks:
// 96 goroutines are held in their comparators until all 96 are there,
// then each grows its stack and returns. Every call must come back with
// its own element, whichever kind of block it was lent.
func TestReviewFFI333MoreCallsInFlightThanBlocks(t *testing.T) {
	bsearch := rvLibc(t, "bsearch")
	const n = 96
	for round := 0; round < 3; round++ {
		var inside, finished sync.WaitGroup
		inside.Add(n)
		finished.Add(n)
		release := make(chan struct{})
		out := make([]rvOutcome, n)
		for g := 0; g < n; g++ {
			go func(g int) {
				defer finished.Done()
				out[g] = rvSearch(bsearch, func() {
					inside.Done()
					<-release
					rvDeep(64 + g)
				})
			}(g)
		}
		inside.Wait() // n calls are in flight
		close(release)
		finished.Wait()
		seen := map[uintptr]bool{}
		for g, o := range out {
			if !o.ran || o.got != o.want {
				t.Fatalf("round %d, goroutine %d: bsearch returned %#x, want its own element %#x", round, g, o.got, o.want)
			}
			if seen[o.got] {
				t.Fatalf("round %d: two calls returned the same element %#x", round, o.got)
			}
			seen[o.got] = true
		}
	}
}

// rvCopyBorrowed has memcpy read the first word of a block this function
// declares as a local into seen. The block's first word is the block's own
// address, which the runtime rewrites when it moves the stack; so memcpy
// read the block where the caller has it exactly when what it copied is
// the block's address after the call. No callback runs.
//
// (Adapted by the implementer in the fix round, as the review asked for
// the case that Borrowed went: the word was made with ffi.Borrowed, which
// no longer exists; it is now the plain conversion in Call's argument
// list, which is what an upload's bytes go through since. Nothing else in
// the test changed but the name and these comments.)
//
//go:noinline
func rvCopyBorrowed(memcpy uintptr, seen *uintptr) (fromBlock bool) {
	var block struct {
		self unsafe.Pointer
		pad  [56]byte
	}
	block.self = unsafe.Pointer(&block)
	Call(memcpy, uintptr(unsafe.Pointer(seen)), uintptr(unsafe.Pointer(&block)), unsafe.Sizeof(block.self), 0, 0, 0)
	fromBlock = *seen == uintptr(unsafe.Pointer(&block))
	block.pad[0]++
	return fromBlock
}

// rvDescend calls rvCopyBorrowed n small frames down.
//
//go:noinline
func rvDescend(n int, memcpy uintptr, seen *uintptr) bool {
	if n == 0 {
		return rvCopyBorrowed(memcpy, seen)
	}
	return rvDescend(n-1, memcpy, seen) && n > 0
}

// Was a DEFECT with ffi.Borrowed (round 1, finding 1): the word a call is
// given is made before Call is entered, and Call is an ordinary Go
// function (as is borrowBlock under it on the SysV platforms), so its
// prologue can move the stack, by growth or at a preemption, after the
// word was made and before the native function runs. A word made from a
// stack address was then read from the stack the goroutine had left
// (Windows 17 of 4096 depths, Linux 68), with no callback involved.
//
// Here the call is made at every depth of a small recursion on a new
// goroutine, so that at some depths the stack runs out in Call's own
// prologue. memcpy, which calls nothing back, must have read the block
// where the caller has it.
func TestReviewFFI333WordForCallIsReadWhereTheCallerHasIt(t *testing.T) {
	memcpy := rvLibc(t, "memcpy")
	seen := new(uintptr)
	const depths = 4096
	stale := 0
	first := -1
	for d := 0; d < depths; d++ {
		ok := true
		rvGo(func() { ok = rvDescend(d, memcpy, seen) })
		if !ok {
			stale++
			if first < 0 {
				first = d
			}
		}
	}
	if stale != 0 {
		t.Errorf("%d of %d calls (the first at depth %d): memcpy read the block from where the stack was before Call's own prologue moved it, not from the block; no callback ran", stale, depths, first)
	}
}

// rvPanicChild is the environment variable that makes
// TestReviewFFI333CallReturnsItsBlockWhenCallbackPanics do the damage, in
// a process of its own (a leaked block would otherwise stay lent for
// every test that runs after it).
const rvPanicChild = "GFX_REVIEW_FFI333_PANIC_CHILD"

var rvSink uintptr

// DEFECT (where the call's block is lent: the SysV platforms). A panic in
// a Go callback unwinds through the native frames to whoever recovers it
// (the runtime supports that: cgocallbackg1's unwindm), and Call gives its
// block back only on the ordinary return, so each such panic leaves a
// block lent for good. After 64 of them every call allocates its block.
// A call is given back its block on every way out; purego's SyscallN does
// it with a defer.
func TestReviewFFI333CallReturnsItsBlockWhenCallbackPanics(t *testing.T) {
	bsearch := rvLibc(t, "bsearch")
	labs := rvLibc(t, "labs")
	if os.Getenv(rvPanicChild) == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestReviewFFI333CallReturnsItsBlockWhenCallbackPanics$", "-test.v")
		cmd.Env = append(os.Environ(), rvPanicChild+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("a call whose callback panicked 100 times, in a process of its own: %v\n%s", err, lastLines(string(out), 12))
		}
		return
	}
	allocs := func() float64 {
		return testing.AllocsPerRun(200, func() { rvSink = Call(labs, ^uintptr(4), 0, 0, 0, 0, 0) })
	}
	if a := allocs(); a != 0 {
		t.Fatalf("before any panic a call allocates %.0f times, want 0", a)
	}
	recovered := 0
	for i := 0; i < 100; i++ {
		rvGo(func() {
			defer func() {
				if recover() != nil {
					recovered++
				}
			}()
			rvSearch(bsearch, func() { panic("review: the comparator panics") })
		})
	}
	if recovered != 100 {
		t.Fatalf("%d of 100 panics came out of the call", recovered)
	}
	if a := allocs(); a != 0 {
		t.Errorf("after 100 calls whose callback panicked, a call allocates %.0f times, want 0: their blocks were never given back", a)
	}
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// ---- round 2 (commit 0280084) ----

// rvCopyMarked is rvCopyBorrowed with a second local beside the block.
// mark's address is taken into a variable and handed to nothing, so mark
// stays on the stack and its address before and after the call tells
// whether the stack moved in between. memcpy calls nothing back and a
// goroutine in native code is not moved, so a move seen here happened in
// a prologue under the call expression: Call's own or, on the platforms
// with a trampoline, borrowBlock's, which is the interval round 1's
// finding 1 was about. Nothing native reads mark.
//
//go:noinline
func rvCopyMarked(memcpy uintptr, seen *uintptr) (fromBlock, moved bool) {
	var mark [8]uintptr
	before := uintptr(unsafe.Pointer(&mark))
	var block struct {
		self unsafe.Pointer
		pad  [56]byte
	}
	block.self = unsafe.Pointer(&block)
	Call(memcpy, uintptr(unsafe.Pointer(seen)), uintptr(unsafe.Pointer(&block)), unsafe.Sizeof(block.self), 0, 0, 0)
	fromBlock = *seen == uintptr(unsafe.Pointer(&block))
	moved = uintptr(unsafe.Pointer(&mark)) != before
	mark[0]++
	block.pad[0]++
	return fromBlock, moved
}

// rvDescendMarked calls rvCopyMarked n small frames down.
//
//go:noinline
func rvDescendMarked(n int, memcpy uintptr, seen *uintptr) (fromBlock, moved bool) {
	if n == 0 {
		return rvCopyMarked(memcpy, seen)
	}
	fromBlock, moved = rvDescendMarked(n-1, memcpy, seen)
	return fromBlock && n > 0, moved
}

// The control that TestReviewFFI333WordForCallIsReadWhereTheCallerHasIt
// lost when it was adapted. With ffi.Borrowed the test proved the stack
// moved under Call by failing; with the plain conversion the block is on
// the heap, the count of stale reads is 0, and 0 is also what a scan that
// never crossed a move would give (as would the implementer's
// TestCallArgumentIsReadWhereTheCallerHasItAtEveryDepth). So this is the
// same scan with the move observed: in some of the 4096 calls the
// caller's stack is somewhere else when Call returns, a word made from a
// stack address before the call (mark's) no longer names the object, and
// in every call memcpy still read the block where the caller has it.
func TestReviewFFI333R2DepthScanMovesTheStackUnderCall(t *testing.T) {
	memcpy := rvLibc(t, "memcpy")
	seen := new(uintptr)
	const depths = 4096
	stale, moves, first := 0, 0, -1
	for d := 0; d < depths; d++ {
		var ok, moved bool
		rvGo(func() { ok, moved = rvDescendMarked(d, memcpy, seen) })
		if moved {
			moves++
		}
		if !ok {
			if stale++; first < 0 {
				first = d
			}
		}
	}
	t.Logf("the stack moved under Call in %d of %d calls", moves, depths)
	if moves == 0 {
		t.Errorf("the stack never moved under Call in %d depths: the scan does not reach the interval it is there for, and a count of 0 stale reads says nothing", depths)
	}
	if stale != 0 {
		t.Errorf("%d of %d calls (the first at depth %d): memcpy read the block from where the stack had been", stale, depths, first)
	}
}

// rvCallAllocs is the allocations of one call that is given a local.
func rvCallAllocs(strlen uintptr) float64 {
	return testing.AllocsPerRun(100, func() {
		text := [8]byte{'h', 'e', 'l', 'l', 'o'}
		rvSink = Call(strlen, uintptr(unsafe.Pointer(&text)), 0, 0, 0, 0, 0)
	})
}

// What closes round 1's finding 1 by construction is that a pointer has
// one way into a call's six words, the conversion in the argument list,
// and that the compiler moves that object to the heap at every entry
// point. Call is pinned by the implementer's TestCallPointerArgAllocation;
// CallStack, which gpu's by-value struct calls go through on amd64,
// carries the same directive and nothing else checked that it works
// there. (CallF does too, for SetViewport; it exists only where there is
// a trampoline, so a file that also builds on Windows cannot name it.)
// The measure is the allocation: 1 for a local, which is the local
// leaving the stack; 0 would be a stack address handed to native code.
func TestReviewFFI333R2EveryEntryPointMovesALocalOffTheStack(t *testing.T) {
	strlen := rvLibc(t, "strlen")
	if a := rvCallAllocs(strlen); a != 1 || rvSink != 5 {
		t.Errorf("Call given a local: strlen %d (want 5), %.0f allocs (want 1)", rvSink, a)
	}
	var none []uintptr // no further words: nothing else of the call can allocate
	viaStack := testing.AllocsPerRun(100, func() {
		text := [8]byte{'h', 'e', 'l', 'l'}
		rvSink = CallStack(strlen, uintptr(unsafe.Pointer(&text)), 0, 0, 0, 0, 0, none)
	})
	if rvSink != 4 || viaStack != 1 {
		t.Errorf("CallStack given a local: strlen %d (want 4), %.0f allocs (want 1: the local, moved off the stack)", rvSink, viaStack)
	}
}
