//go:build (linux || android || darwin || freebsd) && (amd64 || arm64)

package ffi

import (
	"sync"
	"sync/atomic"
	"testing"
	"unsafe"
)

// callOnStack is Call as it was before the argument block left the
// goroutine's stack: the block a local, passed to cgocall as it is. It is
// kept for the benchmark that says what the borrowed block costs. It is
// not to be called with a function that calls back: when the callback
// moves the stack, the trampoline writes the result into the stack the
// goroutine has left, which by then may be another goroutine's.
func callOnStack(fn, a1, a2, a3, a4, a5, a6 uintptr) uintptr {
	c := callArgs{fn: fn, a: [6]uintptr{a1, a2, a3, a4, a5, a6}}
	cgocall(call6ABI0, unsafe.Pointer(&c))
	return c.r1
}

// BenchmarkCallBlock is one native call with the block borrowed from the
// pool (Call) against one with the block on the stack (what Call was).
func BenchmarkCallBlock(b *testing.B) {
	labs := labsAddr(b)
	b.Run("Pool", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			Call(labs, ^uintptr(6), 0, 0, 0, 0, 0)
		}
	})
	b.Run("Stack", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			callOnStack(labs, ^uintptr(6), 0, 0, 0, 0, 0)
		}
	})
	b.Run("PoolParallel", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				Call(labs, ^uintptr(6), 0, 0, 0, 0, 0)
			}
		})
	})
	b.Run("StackParallel", func(b *testing.B) {
		b.ReportAllocs()
		b.RunParallel(func(pb *testing.PB) {
			for pb.Next() {
				callOnStack(labs, ^uintptr(6), 0, 0, 0, 0, 0)
			}
		})
	})
}

// A call allocates nothing: its block is borrowed, not made.
func TestCallDoesNotAllocate(t *testing.T) {
	labs := labsAddr(t)
	var got uintptr
	allocs := testing.AllocsPerRun(100, func() {
		got = Call(labs, ^uintptr(41), 0, 0, 0, 0, 0)
	})
	if got != 42 {
		t.Fatalf("labs(-42) = %d", got)
	}
	if allocs != 0 {
		t.Errorf("a call: %.0f allocs, want 0", allocs)
	}
}

// Every block is given back: after any number of calls, none is lent.
func lentBlocks() (n int) {
	for i := range blockPool {
		for b := blockPool[i].busy.Load(); b != 0; b &= b - 1 {
			n++
		}
	}
	return n
}

// Calls made from many goroutines at once each get a block of their own
// and their own result, including when more are in flight than there are
// blocks (the callback holds every caller inside its native call until
// all of them are there, so the pool runs out and the rest allocate).
func TestCallBlocksUnderLoad(t *testing.T) {
	bsearch := bsearchAddr(t)
	const callers = blockShards*blocksPerShard + 40
	var inside sync.WaitGroup
	inside.Add(callers)
	release := make(chan struct{})
	var entered atomic.Int64
	hold := Callback(func(a, b uintptr) uintptr {
		if entered.Add(1) <= callers {
			inside.Done()
		}
		<-release
		return 0
	})
	// Each caller searches its own one-element array, so the element it
	// gets back says whose result it was given.
	type cell struct {
		key, base [1]int64
		_         [48]byte
	}
	cells := make([]cell, callers)
	got := make([]uintptr, callers)
	var done sync.WaitGroup
	for i := 0; i < callers; i++ {
		done.Add(1)
		go func(i int) {
			defer done.Done()
			c := &cells[i]
			got[i] = Call(bsearch, uintptr(unsafe.Pointer(&c.key)), uintptr(unsafe.Pointer(&c.base)), 1, 8, hold, 0)
		}(i)
	}
	inside.Wait() // every caller is inside bsearch, in the comparator
	if n := lentBlocks(); n != blockShards*blocksPerShard {
		t.Errorf("with %d calls in flight %d blocks are lent, want all %d", callers, n, blockShards*blocksPerShard)
	}
	close(release)
	done.Wait()
	for i := range got {
		if want := uintptr(unsafe.Pointer(&cells[i].base)); got[i] != want {
			t.Fatalf("caller %d: bsearch returned %#x, want its own element %#x", i, got[i], want)
		}
	}
	if n := lentBlocks(); n != 0 {
		t.Errorf("%d blocks still lent after every call returned", n)
	}
}

// A call made from inside a callback (so inside another call on the same
// goroutine) takes another block and leaves the outer call's alone.
func TestCallNestedInCallback(t *testing.T) {
	bsearch := bsearchAddr(t)
	labs := labsAddr(t)
	var inner uintptr
	var lent int
	nested := Callback(func(a, b uintptr) uintptr {
		inner = Call(labs, ^uintptr(41), 0, 0, 0, 0, 0)
		lent = lentBlocks()
		return 0
	})
	got := Call(bsearch, uintptr(unsafe.Pointer(&searchKey)), uintptr(unsafe.Pointer(&searchBase)), 4, 8, nested, 0)
	lo := uintptr(unsafe.Pointer(&searchBase))
	if got < lo || got >= lo+unsafe.Sizeof(searchBase) {
		t.Fatalf("outer call returned %#x, want an element of the array at %#x", got, lo)
	}
	if inner != 42 {
		t.Fatalf("inner call returned %d, want 42", inner)
	}
	if lent != 1 {
		t.Errorf("inside the callback %d blocks were lent after the inner call returned, want 1 (the outer call's)", lent)
	}
}
