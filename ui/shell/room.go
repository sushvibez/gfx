package shell

import (
	"runtime"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/gpu"
)

// room keeps the place of the window's multisampled target free up to the
// size it has when the window fills the display.
//
// The GPU library takes graphics memory in blocks, the first of 128 MB and
// the next of 256, and gives textures their places in them. The target is by
// far the largest: 80 MB for a 2880x1800 window. When a window is maximised,
// its new target no longer fits where the old one was, because small textures
// have settled behind it, and a second block is taken for it and kept. So
// what a maximised window needs beyond the present size is taken by a texture
// that is used for nothing. It costs nothing: it lies in the first block,
// which is there anyway.
type room struct {
	device *gpu.Device
	format gpu.TextureFormat
	full   int // tiles of the largest target
	tex    *gpu.Texture
}

// The unit is the 4 MB that D3D12 aligns multisampled textures to: 64 rows of
// 4096 pixels, at 4 bytes and 4 samples.
const (
	roomUnit = 4 << 20
	roomW    = 4096
	roomH    = 64
	// roomMost is what fits in the first block beside everything else.
	roomMost = 112 << 20 / roomUnit
)

// newRoom returns nil where it would be of no use: there are no blocks
// (Metal, the browser), or a full window doesn't fit in the first.
func newRoom(device *gpu.Device, format gpu.TextureFormat, samples int) *room {
	if samples != 4 || gpu.BytesPerTexel(format) != 4 || runtime.GOOS != "windows" && runtime.GOOS != "linux" {
		return nil
	}
	mons, err := app.Monitors()
	if err != nil {
		return nil
	}
	r := &room{device: device, format: format}
	for _, m := range mons {
		r.full = max(r.full, roomUnits(m.Width, m.Height))
	}
	if r.full == 0 || r.full > roomMost {
		return nil
	}
	return r
}

// roomUnits is how much a w×h target takes: whole tiles of 64x64 pixels, in
// whole units.
func roomUnits(w, h int) int {
	tiles := ((w + 63) / 64) * ((h + 63) / 64)
	return (tiles*64*64*16 + roomUnit - 1) / roomUnit
}

// fill takes what a w×h target leaves. Call it right after making the target,
// and release before letting that go.
func (r *room) fill(w, h int) {
	if r == nil {
		return
	}
	if n := r.full - roomUnits(w, h); n > 0 {
		r.tex = r.device.CreateMSAATexture(roomW, n*roomH, r.format, 4)
	}
}

func (r *room) release() {
	if r != nil && r.tex != nil {
		r.tex.Release()
		r.tex = nil
	}
}
