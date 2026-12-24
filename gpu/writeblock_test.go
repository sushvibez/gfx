//go:build !js

package gpu

import (
	"bytes"
	"testing"

	"github.com/sushvibez/gfx/ffi"
)

// freeSlots is how many values of a pool are not lent right now.
func freeSlots[T any](p *ffi.Pool[T]) int {
	var slots []int
	for {
		_, slot := p.Get()
		if slot < 0 {
			break
		}
		slots = append(slots, slot)
	}
	for _, slot := range slots {
		p.Put(slot)
	}
	return len(slots)
}

// A block built in a local reaches the buffer through WriteBlock without
// an allocation, which is what a frame's uniform writes rest on
// (render/allocs_test.go): the local stays on the stack, and what wgpu is
// given is gpu's own copy. The same local through WriteBuffer costs the
// allocation that moves it off the stack. If that ever measured 0, the
// bytes would be reaching wgpu from the caller's stack, which is the hole
// ffi/call.go describes.
func TestWriteBlock(t *testing.T) {
	if err := Load(libPath(t)); err != nil {
		t.Skip(err)
	}
	inst, err := NewInstance()
	if err != nil {
		t.Skip(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Skip(err)
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		t.Skip(err)
	}
	queue := device.Queue()
	const size = 2048
	buf := device.CreateBuffer(BufferStorage|BufferCopyDst|BufferCopySrc, size)
	defer buf.Release()
	free := freeSlots(&writeBlocks)

	var small [64]byte
	for i := range small {
		small[i] = byte(i + 1)
	}
	queue.WriteBlock(buf, 16, small[:])
	var large [WriteBlockMax + 200]byte // more than a borrowed block holds
	for i := range large {
		large[i] = byte(i*7 + 3)
	}
	queue.WriteBlock(buf, 256, large[:])
	got, err := device.ReadBuffer(queue, buf, size)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got[16:16+len(small)], small[:]) {
		t.Errorf("a %d-byte block written with WriteBlock did not arrive as it was", len(small))
	}
	if !bytes.Equal(got[256:256+len(large)], large[:]) {
		t.Errorf("a %d-byte block written with WriteBlock did not arrive as it was", len(large))
	}

	queue.WriteBlock(buf, 0, small[:]) // warm
	block := testing.AllocsPerRun(100, func() {
		var u [64]byte
		u[0], u[63] = 1, 2
		queue.WriteBlock(buf, 0, u[:])
	})
	if block != 0 {
		t.Errorf("WriteBlock of a local: %.0f allocs, want 0", block)
	}
	plain := testing.AllocsPerRun(100, func() {
		var u [64]byte
		u[0], u[63] = 1, 2
		queue.WriteBuffer(buf, 0, u[:])
	})
	if plain != 1 {
		t.Errorf("WriteBuffer of a local: %.0f allocs, want 1 (the local, moved off the stack: wgpu may not read a stack)", plain)
	}
	if now := freeSlots(&writeBlocks); now != free {
		t.Errorf("%d of WriteBlock's blocks are still lent", free-now)
	}
}

// WriteBlock gives its block back when the write panics.
func TestWriteBlockReturnsItsBlockOnPanic(t *testing.T) {
	free := freeSlots(&writeBlocks)
	for i := 0; i < 3; i++ {
		func() {
			defer func() {
				if recover() == nil {
					t.Fatal("WriteBlock to a nil buffer did not panic; the test needs another way in")
				}
			}()
			var q Queue
			q.WriteBlock(nil, 0, []byte{1, 2, 3, 4})
		}()
	}
	if now := freeSlots(&writeBlocks); now != free {
		t.Errorf("%d of WriteBlock's blocks were not given back after the write panicked", free-now)
	}
}
