package render

import "github.com/sushvibez/gfx/gpu"

// The GPU library takes memory in blocks, each new one up to twice as large
// as the one before, and gives a block back when nothing is in it any more. It
// looks for room in the newest block first. So what is made while much memory
// is in use, the letters of a new size or an icon, lies in the newest blocks,
// and as it stays in use they stay as well, long after everything large in
// them is gone: a few letters can hold 256 MB. The library can't move what it
// has placed. Repack does it from outside.

// repacked is something the renderer keeps in graphics memory for long and
// can make again from what it has in ordinary memory.
type repacked interface {
	letGo()
	makeAgain(r *Renderer2D)
}

// Repack moves what the renderer keeps in graphics memory, its glyph sheets,
// pictures of vector drawings and buffers, into the oldest blocks of memory
// that have room, so that the GPU library can give the other ones back. It is
// for the time after a peak, when gpu.DriverBlocks is much more than
// Device.AllocatedBytes: it waits for the GPU and uploads everything again,
// which takes some milliseconds.
//
// Call it between frames: before Begin, and once the commands of the last
// frame are submitted. Images that the caller made with NewImage are the
// caller's to move: letGo releases them, along with anything else on this
// device that can be made again, and makeAgain makes them. Either may be nil.
func (r *Renderer2D) Repack(letGo, makeAgain func()) {
	r.sweepRetired(true)
	r.releaseSVGRasters() // drawn again when they are next needed
	for k := range r.repacks {
		k.letGo()
	}
	for i := range r.clipPool {
		r.clipPool[i].releaseGroups()
		r.clipPool[i].buf.Release()
	}
	r.clipPool = nil
	r.releaseMasks()
	r.releaseGroups()
	for _, b := range r.msdfSlots {
		b.Release()
	}
	r.msdfSlots, r.msdfSlotVals = nil, nil
	for _, b := range []**gpu.Buffer{&r.spriteBuf, &r.glyphInstBuf} {
		if *b != nil {
			(*b).Release()
			*b = nil
		}
	}
	rel(r.quadBind)
	rel(r.quadBuf)
	rel(r.shadowBind)
	rel(r.shadowBuf)
	r.quadBind, r.quadBuf, r.shadowBind, r.shadowBuf = nil, nil, nil, nil
	r.white.Release()
	if r.textParamsBuf != nil {
		r.textParamsBuf.Release()
	}
	if letGo != nil {
		letGo()
	}

	// Released memory is free once the GPU has done with it, and uploads that
	// have not been handed over yet hold what they write to.
	r.queue.Flush()
	r.device.WaitIdle()

	if r.textParamsBuf != nil {
		r.textParamsBuf = r.device.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, 32)
		r.writeTextParams()
	}
	r.growQuadBuf(quadBufMin)
	r.growShadowBuf(quadBufMin)
	*r.white = *r.NewImage(1, 1, []byte{255, 255, 255, 255})
	for k := range r.repacks {
		k.makeAgain(r)
	}
	if makeAgain != nil {
		makeAgain()
	}
}

// keep has Repack move k from now on.
func (r *Renderer2D) keep(k repacked) {
	if r.repacks == nil {
		r.repacks = map[repacked]struct{}{}
	}
	r.repacks[k] = struct{}{}
}
