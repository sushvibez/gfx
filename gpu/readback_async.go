package gpu

// Readback is a texture copy on its way back to the CPU without blocking:
// Device.ReadTextureAsync starts it after the frame that drew the texture
// is submitted, and Poll, called on later frames, returns the pixels once
// the GPU has got there. For per-frame capture (session video), where
// ReadTexture's wait for the whole queue would stall every frame it takes.
type Readback struct {
	d       *Device
	staging *Buffer
	row     int // bytes per tightly packed row
	padded  int // bytes per row in staging (256-aligned)
	height  int
	id      uintptr // native: the map request's key
	data    []byte  // web: read already
	done    bool
	err     error
}

// Size is the readback's byte count once packed: row × height.
func (r *Readback) Size() int { return r.row * r.height }

// Release frees the staging buffer; a Readback still in flight is dropped.
func (r *Readback) Release() {
	if r == nil {
		return
	}
	r.forget()
	if r.staging != nil {
		r.staging.Release()
		r.staging = nil
	}
}
