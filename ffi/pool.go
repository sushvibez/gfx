//go:build !js

package ffi

import (
	"math/bits"
	"sync/atomic"
	"unsafe"
)

// Pool lends out values of T that stay where they are: scratch for the
// blocks a native call reads (a descriptor, the array it points to, the
// struct a result is written into) when the caller has no long-lived
// object of its own to keep them in. Nothing native code reads or writes
// may be on a goroutine's stack (call.go says why), and a block made with
// new for every call would put an allocation on the path; a block
// borrowed here costs two atomic operations.
//
// Declare a Pool as a package variable. Get never blocks: when all of its
// values are lent it allocates one, which is correct and only costs the
// allocation. A value comes back as its last borrower left it. Give a
// loan back with a defer (defer p.Put(slot), right after Get) whenever a
// native call or anything else that can panic lies between the two: a
// panic that unwinds past a plain Put leaves the value lent for good.
type Pool[T any] struct {
	busy  atomic.Uint64 // bit i set: items[i] is lent
	items [poolItems]T
}

const poolItems = 16

// Get lends a value and the slot to give back to Put.
func (p *Pool[T]) Get() (v *T, slot int) {
	for {
		busy := p.busy.Load()
		slot = bits.TrailingZeros64(^busy)
		if slot >= poolItems {
			// The spare value has to be on the heap wherever Get is
			// inlined, so it escapes the way Ptr's argument does.
			v = new(T)
			if alwaysFalse {
				escapeSink = unsafe.Pointer(v)
			}
			return v, -1
		}
		if p.busy.CompareAndSwap(busy, busy|1<<slot) {
			return &p.items[slot], slot
		}
	}
}

// Put ends the loan Get made. The value must not be used afterwards.
func (p *Pool[T]) Put(slot int) {
	if slot >= 0 {
		p.busy.And(^uint64(1 << slot))
	}
}
