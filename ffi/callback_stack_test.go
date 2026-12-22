//go:build !js

package ffi

import (
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"
)

// A Go callback runs on the goroutine that made the native call, inside
// the call, and while it runs the runtime may move that goroutine's stack:
// by growing it when the callback needs more than is left, and by
// shrinking it when a garbage collection finds little of it in use. These
// tests make both happen under libc's bsearch, whose comparator is a Go
// callback, and hold Call to its result. Before the argument block left
// the goroutine stack, Call returned 0 here on linux/amd64 (the trampoline
// wrote the result into the stack the goroutine had left).

// burn uses about n*300 bytes of stack.
//
//go:noinline
func burn(n int) int {
	var pad [256]byte
	pad[n%256] = byte(n)
	if n == 0 {
		return int(pad[0])
	}
	return burn(n-1) + int(pad[n%256])
}

// What the comparator does on its next calls.
var (
	cmpDepth atomic.Int64 // burn this deep: grows the stack
	cmpGC    atomic.Bool  // run a collection: shrinks a stack that is mostly unused
	cmpYield atomic.Bool  // yield, so a collection running elsewhere can scan this goroutine
	cmpCalls atomic.Int64
)

var bsearchCmp = sync.OnceValue(func() uintptr {
	return Callback(func(a, b uintptr) uintptr {
		cmpCalls.Add(1)
		if d := cmpDepth.Load(); d > 0 {
			burn(int(d))
		}
		if cmpGC.Load() {
			runtime.GC()
		}
		if cmpYield.Load() {
			runtime.Gosched()
		}
		return 0 // equal: bsearch returns the element it compared
	})
})

func bsearchAddr(t testing.TB) uintptr {
	t.Helper()
	lib := openLibc(t)
	if runtime.GOOS == "windows" {
		var err error
		if lib, err = Open("msvcrt.dll"); err != nil {
			t.Skip(err)
		}
	}
	addr, err := lib.Sym("bsearch")
	if err != nil {
		t.Skip(err)
	}
	return addr
}

// searchResult is one bsearch made through Call on a new goroutine.
type searchResult struct {
	got, lo, hi uintptr // what Call returned, and the array's bounds
	moved       bool    // the goroutine's stack was somewhere else after the call
	calls       int64   // comparator calls
}

func (r searchResult) ok() bool { return r.got >= r.lo && r.got < r.hi }

// search runs bsearch over an array that is not on any stack, from a new
// goroutine whose stack has first been grown to hold pre frames of burn.
//
//go:noinline
func search(bsearch uintptr, pre int) searchResult {
	done := make(chan searchResult)
	go func() {
		burn(pre)
		done <- searchOnce(bsearch)
	}()
	return <-done
}

// The key and the array bsearch reads are package variables: the native
// side reads them after the comparator has run, so they may not be on the
// stack either (TestCallMovesItsPointerArgumentsOffTheStack is about the
// case where the caller declares them as locals).
var (
	searchKey  = [1]int64{7}
	searchBase = [4]int64{7, 7, 7, 7}
)

//go:noinline
func searchOnce(bsearch uintptr) searchResult {
	var mark [8]byte // stays on the stack: its address tells whether the stack moved
	before := uintptr(unsafe.Pointer(&mark))
	calls := cmpCalls.Load()
	r := searchResult{lo: uintptr(unsafe.Pointer(&searchBase)), hi: uintptr(unsafe.Pointer(&searchBase)) + unsafe.Sizeof(searchBase)}
	r.got = Call(bsearch, uintptr(unsafe.Pointer(&searchKey)), r.lo, 4, 8, bsearchCmp(), 0)
	r.moved = uintptr(unsafe.Pointer(&mark)) != before
	r.calls = cmpCalls.Load() - calls
	runtime.KeepAlive(&mark)
	return r
}

func resetCmp() {
	cmpDepth.Store(0)
	cmpGC.Store(false)
	cmpYield.Store(false)
}

// The result of a call survives a callback that did nothing: on a new
// goroutine the way into the callback alone can outgrow the stack.
func TestCallResultAfterCallback(t *testing.T) {
	bsearch := bsearchAddr(t)
	defer resetCmp()
	resetCmp()
	for i := 0; i < 200; i++ {
		r := search(bsearch, 0)
		if r.calls == 0 {
			t.Fatal("the comparator never ran")
		}
		if !r.ok() {
			t.Fatalf("run %d: bsearch returned %#x, want an element of [%#x, %#x) (stack moved: %v)", i, r.got, r.lo, r.hi, r.moved)
		}
	}
}

// The result survives a callback that grows the stack.
func TestCallResultAfterCallbackGrowsStack(t *testing.T) {
	bsearch := bsearchAddr(t)
	defer resetCmp()
	resetCmp()
	cmpDepth.Store(4000) // about 1.2 MB: far more than a new goroutine has
	moved := 0
	for i := 0; i < 50; i++ {
		r := search(bsearch, 0)
		if r.moved {
			moved++
		}
		if !r.ok() {
			t.Fatalf("run %d: bsearch returned %#x, want an element of [%#x, %#x) (stack moved: %v)", i, r.got, r.lo, r.hi, r.moved)
		}
	}
	if moved == 0 {
		t.Fatal("the stack never moved: the test did not test anything")
	}
}

// The result survives a callback during which the stack shrinks: the
// goroutine has a large stack it is no longer using, and the callback runs
// a collection, which halves it.
func TestCallResultAfterCallbackShrinksStack(t *testing.T) {
	bsearch := bsearchAddr(t)
	defer resetCmp()
	resetCmp()
	cmpGC.Store(true)
	moved := 0
	for i := 0; i < 20; i++ {
		r := search(bsearch, 4000)
		if r.moved {
			moved++
		}
		if !r.ok() {
			t.Fatalf("run %d: bsearch returned %#x, want an element of [%#x, %#x) (stack moved: %v)", i, r.got, r.lo, r.hi, r.moved)
		}
	}
	if moved == 0 {
		t.Fatal("the stack never moved: the test did not test anything")
	}
}

// The same with the collector running on its own goroutines while several
// goroutines call: stacks grow and shrink at times nobody chose.
func TestCallResultUnderConcurrentGC(t *testing.T) {
	bsearch := bsearchAddr(t)
	defer resetCmp()
	resetCmp()
	cmpYield.Store(true)
	stop := make(chan struct{})
	var gcDone sync.WaitGroup
	gcDone.Add(1)
	go func() {
		defer gcDone.Done()
		for {
			select {
			case <-stop:
				return
			default:
				runtime.GC()
			}
		}
	}()
	var wg sync.WaitGroup
	var bad, moved atomic.Int64
	var first atomic.Pointer[searchResult]
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 150; i++ {
				pre := 0
				if (i+g)%2 == 0 {
					pre = 3000 // a large stack, mostly unused by the time of the call
				}
				cmpDepth.Store(int64((i % 3) * 500))
				r := search(bsearch, pre)
				if r.moved {
					moved.Add(1)
				}
				if !r.ok() {
					bad.Add(1)
					first.CompareAndSwap(nil, &r)
				}
			}
		}(g)
	}
	wg.Wait()
	close(stop)
	gcDone.Wait()
	if n := bad.Load(); n != 0 {
		r := first.Load()
		t.Fatalf("%d of 1200 calls lost their result; the first returned %#x, want an element of [%#x, %#x)", n, r.got, r.lo, r.hi)
	}
	if moved.Load() == 0 {
		t.Fatal("no stack ever moved: the test did not test anything")
	}
	t.Logf("%d of 1200 calls had their stack moved under them", moved.Load())
}
