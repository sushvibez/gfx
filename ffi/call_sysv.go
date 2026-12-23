//go:build (linux || android || darwin || freebsd) && (amd64 || arm64)

package ffi

import (
	"math/bits"
	"sync/atomic"
	"unsafe"
	_ "unsafe" // for go:linkname

	_ "github.com/ebitengine/purego" // sets up the (fake) cgo runtime
)

// runtime.cgocall switches to the g0 stack, tells the scheduler we are in
// a syscall, and calls fn(arg) with the C convention. It is the same entry
// purego uses. The one Go file serves both architectures; the trampoline
// it enters is call_sysv_amd64.s or call_sysv_arm64.s.
//
//go:noescape
//go:linkname cgocall runtime.cgocall
func cgocall(fn uintptr, arg unsafe.Pointer) int32

// call6ABI0 holds the address of the assembly trampoline.
var call6ABI0 uintptr

// The trampoline reads its arguments from a callArgs block and writes the
// result back into it after the native function returns. That block may
// not be on the goroutine's stack: a Go callback that runs inside the call
// can move the stack (see call.go), and the trampoline, which holds the
// block's address in a register of the system stack, would then write the
// result into the stack the goroutine has left. So the blocks are package
// memory, which never moves, lent to one call at a time: blockShards
// groups of blocksPerShard, a call taking the first free block of the
// group its stack address picks. One goroutine therefore keeps using the
// same block (warm in the cache), and goroutines calling at the same time
// mostly work in different groups, on different cache lines. A call made
// from inside a callback, or while other calls of the group are still in
// native code, takes the next free block; when every block is lent (that
// many calls in flight at once) the call allocates one. The block goes
// back on every way out of the call (a defer): a panic in a Go callback
// that somebody above recovers, or runtime.Goexit, unwinds through the
// native frames and through Call, and would otherwise leave the block
// lent for good.
const (
	blockShards    = 16 // a power of two
	shardBits      = 4  // its logarithm
	blocksPerShard = 4
)

// A block is padded to a whole number of cache lines so two goroutines'
// blocks never share one.
type paddedArgs struct {
	callArgs
	_ [256 - unsafe.Sizeof(callArgs{})]byte
}

type blockShard struct {
	busy   atomic.Uint32 // bit i set: blocks[i] is lent
	_      [60]byte      // the mask on a cache line of its own
	blocks [blocksPerShard]paddedArgs
}

var blockPool [blockShards]blockShard

// heapBlock is the shard number of a block that was allocated.
const heapBlock = -1

// borrowBlock lends a block to the caller, who is at stack address sp. It
// is not inlined, so that the block it allocates when all are lent cannot
// be placed on its caller's stack (cgocall is go:noescape).
//
//go:noinline
func borrowBlock(sp uintptr) (c *callArgs, shard, slot int) {
	// Stacks are at least 2 KB apart; the multiplier spreads their
	// addresses over the shards.
	first := int((sp >> 11) * 0x9E3779B97F4A7C15 >> (64 - shardBits))
	for n := 0; n < blockShards; n++ {
		shard = (first + n) & (blockShards - 1)
		s := &blockPool[shard]
		for {
			busy := s.busy.Load()
			slot = bits.TrailingZeros32(^busy)
			if slot >= blocksPerShard {
				break // this shard is all lent: try the next
			}
			if s.busy.CompareAndSwap(busy, busy|1<<slot) {
				return &s.blocks[slot].callArgs, shard, slot
			}
		}
	}
	return new(callArgs), heapBlock, 0
}

func returnBlock(shard, slot int) {
	if shard != heapBlock {
		blockPool[shard].busy.And(^uint32(1 << slot))
	}
}

// Call makes its pointer arguments escape (go:uintptrescapes): see the
// note on pointers in call.go.
//
//go:uintptrescapes
func Call(fn, a1, a2, a3, a4, a5, a6 uintptr) uintptr {
	c, shard, slot := borrowBlock(uintptr(unsafe.Pointer(&fn)))
	defer returnBlock(shard, slot)
	*c = callArgs{fn: fn, a: [6]uintptr{a1, a2, a3, a4, a5, a6}}
	cgocall(call6ABI0, unsafe.Pointer(c))
	return c.r1
}

// CallStack is Call with up to eight further integer arguments — the
// seventh onwards — placed where the ABI puts them: on amd64 all on the
// stack, on arm64 the first two in X6/X7 and the rest on the stack. The
// words are laid out whether or not the callee reads them, and they are
// copied into the call's block, so the slice itself may be anywhere. (A
// by-value struct is NOT the same on the two: amd64 copies one larger
// than two words onto the stack as these words, arm64 passes a pointer to
// it in the next integer register — see gpu's request calls.)
//
//go:uintptrescapes
func CallStack(fn, a1, a2, a3, a4, a5, a6 uintptr, stack []uintptr) uintptr {
	c, shard, slot := borrowBlock(uintptr(unsafe.Pointer(&fn)))
	defer returnBlock(shard, slot)
	*c = callArgs{fn: fn, a: [6]uintptr{a1, a2, a3, a4, a5, a6}}
	copy(c.stack[:], stack)
	cgocall(call6ABI0, unsafe.Pointer(c))
	return c.r1
}

// CallF is Call with up to eight floating-point arguments in the vector
// registers (XMM0–7 / D0–7), given as F32 / F64 words, in the order the
// signature lists its float parameters — the SysV convention counts
// integer and float arguments separately.
//
//go:uintptrescapes
func CallF(fn, a1, a2, a3, a4, a5, a6 uintptr, floats []uint64) uintptr {
	c, shard, slot := borrowBlock(uintptr(unsafe.Pointer(&fn)))
	defer returnBlock(shard, slot)
	*c = callArgs{fn: fn, a: [6]uintptr{a1, a2, a3, a4, a5, a6}}
	copy(c.f[:], floats)
	cgocall(call6ABI0, unsafe.Pointer(c))
	return c.r1
}
