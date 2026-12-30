//go:build !js

package gpu

import (
	"bytes"
	"math"
	"os"
	"slices"
	"testing"
	"time"
)

// bandDevice opens a device for the upload tests, or skips.
func bandDevice(t *testing.T) (*Device, *Queue) {
	t.Helper()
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
	// A device that does not open fails the test with what the driver said:
	// the library loaded and an adapter was found, so this is no machine
	// without a GPU. (The error was dropped, and the test went on with a
	// nil device and no word of the cause: #339.)
	device, err := adapter.RequestDevice()
	if err != nil || device == nil {
		t.Fatalf("RequestDevice: %v", err)
	}
	return device, device.Queue()
}

// bandPattern fills n bytes so that every row, and every band of rows,
// differs from its neighbours: a band written at the wrong origin or from
// the wrong offset cannot read back equal.
func bandPattern(n, seed int) []byte {
	b := make([]byte, n)
	x := uint32(seed)*2654435761 + 1
	for i := range b {
		x = x*1664525 + 1013904223
		b[i] = byte(x >> 24)
	}
	return b
}

// wantRegion is a w×h RGBA8 image of zeros with the rw×rh block data at
// (rx, ry): what a layer holds after one region upload into a new texture.
func wantRegion(w, h, rx, ry, rw, rh int, data []byte) []byte {
	out := make([]byte, w*h*4)
	for r := range rh {
		copy(out[((ry+r)*w+rx)*4:], data[r*rw*4:(r+1)*rw*4])
	}
	return out
}

const bandUsage = TextureCopySrc | TextureCopyDst | TextureBinding

// A mip level goes up in bands of whole rows and reads back as written:
// level 0 is 1024 texels wide (256 rows to the megabyte) and 601 rows high,
// so it takes three bands and the last is short; the lower levels fit one
// band each and must land in their own level.
func TestWriteTextureMipBanded(t *testing.T) {
	device, queue := bandDevice(t)
	const w, h, levels = 1024, 601, 3
	if rows := writeChunk / (w * 4); h <= 2*rows || h%rows == 0 {
		t.Fatalf("level 0 is %d rows and a band %d: the test wants a short last band", h, rows)
	}
	tex := device.CreateTexture2DMips(w, h, FormatRGBA8Unorm, bandUsage, levels)
	defer tex.Release()
	var want [levels][]byte
	for l := range levels {
		lw, lh := max(w>>l, 1), max(h>>l, 1)
		want[l] = bandPattern(lw*lh*4, l+1)
		queue.WriteTextureMip(tex, l, lw, lh, want[l])
	}
	for l := range levels {
		lw, lh := max(w>>l, 1), max(h>>l, 1)
		got, err := device.readTextureAt(queue, tex, l, 0, lw, lh)
		if err != nil {
			t.Fatalf("level %d: %v", l, err)
		}
		if !bytes.Equal(got, want[l]) {
			t.Errorf("level %d (%dx%d): read back bytes differ from those written, first at %d", l, lw, lh, firstDiff(got, want[l]))
		}
	}
}

// A region away from the origin, in a layer other than the first, with a
// height no band divides, reads back as written and leaves the rest of its
// layer and the other layers alone. A whole layer through WriteTextureLayer
// is the same path from the origin.
func TestWriteTextureRegionBanded(t *testing.T) {
	device, queue := bandDevice(t)
	const w, h, layers = 2048, 700, 3
	const rx, ry, rw, rh, rlayer = 37, 91, 1500, 523, 2
	if rows := writeChunk / (rw * 4); rh <= 2*rows || rh%rows == 0 {
		t.Fatalf("the region is %d rows and a band %d: the test wants a short last band", rh, rows)
	}
	tex := device.CreateTexture2DArray(w, h, layers, FormatRGBA8Unorm, bandUsage)
	defer tex.Release()
	region := bandPattern(rw*rh*4, 7)
	whole := bandPattern(w*h*4, 8)
	queue.WriteTextureRegion(tex, rlayer, rx, ry, rw, rh, region)
	queue.WriteTextureLayer(tex, 1, w, h, whole)
	want := [layers][]byte{
		make([]byte, w*h*4), // never written: a new texture reads zero
		whole,
		wantRegion(w, h, rx, ry, rw, rh, region),
	}
	for l := range layers {
		got, err := device.readTextureAt(queue, tex, 0, l, w, h)
		if err != nil {
			t.Fatalf("layer %d: %v", l, err)
		}
		if !bytes.Equal(got, want[l]) {
			i := firstDiff(got, want[l])
			t.Errorf("layer %d: read back bytes differ from those written, first at byte %d (x %d, y %d)", l, i, i/4%w, i/4/w)
		}
	}
}

// The band loop itself, with chunks no real texture reaches: a row longer
// than the chunk (each row its own band), a chunk of exactly one row, one
// that holds two rows and a part (an odd height leaves a one-row band), and
// one larger than the block (a single write, the path before banding). Each
// case writes a region off the origin of a mip level and a layer that are
// not the first.
func TestWriteTextureBandsChunks(t *testing.T) {
	device, queue := bandDevice(t)
	const w, h, layers, mip = 256, 64, 2, 1
	const mw, mh = w >> mip, h >> mip
	const rx, ry, rw, rh, layer = 9, 5, 100, 7, 1
	const rowBytes = rw * 4
	for i, chunk := range []int{64, rowBytes, 2*rowBytes + 100, math.MaxInt} {
		desc := textureDescriptor{
			usage:         uint64(bandUsage),
			dimension:     dimension2D,
			size:          extent3D{w, h, layers},
			format:        uint32(FormatRGBA8Unorm),
			mipLevelCount: mip + 1,
			sampleCount:   1,
		}
		tex := device.newTexture(&desc, FormatRGBA8Unorm)
		data := bandPattern(rowBytes*rh, 20+i)
		queue.writeTextureBands(tex, mip, rx, ry, layer, rw, rh, rowBytes, chunk, data)
		got, err := device.readTextureAt(queue, tex, mip, layer, mw, mh)
		if err != nil {
			t.Fatalf("chunk %d: %v", chunk, err)
		}
		if want := wantRegion(mw, mh, rx, ry, rw, rh, data); !bytes.Equal(got, want) {
			j := firstDiff(got, want)
			t.Errorf("chunk %d: read back bytes differ from those written, first at byte %d (x %d, y %d)", chunk, j, j/4%mw, j/4/mw)
		}
		// The other layer of the level, and level 0 of the written layer,
		// stay untouched.
		for _, at := range [][4]int{{mip, 0, mw, mh}, {0, layer, w, h}} {
			other, err := device.readTextureAt(queue, tex, at[0], at[1], at[2], at[3])
			if err != nil {
				t.Fatalf("chunk %d: %v", chunk, err)
			}
			if j := slices.IndexFunc(other, func(b byte) bool { return b != 0 }); j >= 0 {
				t.Errorf("chunk %d: level %d layer %d was written (byte %d)", chunk, at[0], at[1], j)
			}
		}
		tex.Release()
	}
}

// Every band is accounted as staging: a 16 MB level reaches the queue's
// flush threshold on its own, which one unaccounted write never did.
func TestWriteTextureMipAccountsStaging(t *testing.T) {
	device, queue := bandDevice(t)
	if queue.pending == nil {
		t.Skip("this queue does not account staging")
	}
	const w, h = 1024, 1024 // 4 MB
	tex := device.CreateTexture2DMips(w, h, FormatRGBA8Unorm, bandUsage, 1)
	defer tex.Release()
	arr := device.CreateTexture2DArray(w, h, 1, FormatRGBA8Unorm, bandUsage)
	defer arr.Release()
	pix := make([]byte, w*h*4)
	queue.Flush()
	queue.WriteTextureMip(tex, 0, w, h, pix)
	if got := queue.pending.Load(); got != int64(len(pix)) {
		t.Errorf("after one 4 MB level the queue counts %d staged bytes, want %d", got, len(pix))
	}
	queue.WriteTextureRegion(arr, 0, 0, 0, w, h, pix)
	if got := queue.pending.Load(); got != 2*int64(len(pix)) {
		t.Errorf("after a 4 MB level and a 4 MB region the queue counts %d staged bytes, want %d", got, 2*len(pix))
	}
	queue.WriteTextureMip(tex, 0, w, h, pix)
	queue.WriteTextureMip(tex, 0, w, h, pix) // 16 MB staged: the queue flushes itself
	if got := queue.pending.Load(); got != 0 {
		t.Errorf("after %d MB the queue still counts %d staged bytes, want a flush", stagingFlush>>20, got)
	}
}

// TestQueueRoom: what is written and submitted takes room until it is copied,
// and never more than there is.
func TestQueueRoom(t *testing.T) {
	device, queue := bandDevice(t)
	defer device.Release()
	b := device.CreateBuffer(BufferVertex|BufferCopyDst, 16<<20)
	defer b.Release()
	data := make([]byte, 16<<20)
	if got := queue.Room(); got != stagingMost {
		t.Fatalf("room for %d bytes at first", got)
	}
	queue.WriteBuffer(b, 0, data[:4<<20])
	if got := queue.Room(); got != stagingMost-4<<20 {
		t.Errorf("room for %d bytes after 4 MB", got)
	}
	device.WaitIdle() // copies nothing: it is not submitted
	if got := queue.Room(); got != stagingMost-4<<20 {
		t.Errorf("room for %d bytes after a wait", got)
	}
	queue.Flush()
	device.WaitIdle()
	if got := queue.Room(); got != stagingMost {
		t.Errorf("room for %d bytes once all is copied", got)
	}
	for range 12 {
		queue.WriteBuffer(b, 0, data)
		if had := queue.sent.total.Load() - queue.sent.done.Load() + queue.pending.Load(); had > stagingMost+stagingSlack {
			t.Fatalf("%d MB are alive at once", had>>20)
		}
	}
	// A GPU that never says it is done: no room, but not for good.
	device.WaitIdle()
	queue.Room()
	queue.pending.Store(stagingMost)
	if queue.Room() != 0 || queue.Room() != 0 {
		t.Error("there is room beyond the bound")
	}
	queue.sent.full.Store(time.Now().Add(-11 * time.Second).UnixNano())
	if got := queue.Room(); got != stagingFlush {
		t.Errorf("room for %d bytes after eleven seconds without", got)
	}
	queue.pending.Store(0)
}

// TestQueueRoomNeverWaits: with work always on its way the queue is never
// empty. Room says so at once, and there is room again when the GPU has passed
// what was written.
func TestQueueRoomNeverWaits(t *testing.T) {
	device, queue := bandDevice(t)
	defer device.Release()
	const size = 32 << 20
	a := device.CreateBuffer(BufferCopySrc|BufferCopyDst, size)
	defer a.Release()
	b := device.CreateBuffer(BufferCopySrc|BufferCopyDst, size)
	defer b.Release()
	busy := func() { // some milliseconds of copies
		enc := device.CreateCommandEncoder()
		for range 8 {
			enc.CopyBufferToBuffer(a, 0, b, 0, size)
		}
		queue.Submit(enc.Finish())
	}
	data := make([]byte, 4<<20)
	for range 6 {
		busy()
	}
	queue.WriteBuffer(a, 0, data)
	busy()
	if got := queue.Room(); got != stagingMost-len(data) {
		t.Errorf("room for %d bytes while the GPU is busy, want %d", got, stagingMost-len(data))
	}
	// All that there is room for, and a frame's own.
	if n := queue.Room(); n > 0 {
		for i := 0; i < n; i += len(data) {
			queue.WriteBuffer(a, 0, data[:min(len(data), n-i)])
		}
	}
	queue.WriteBuffer(a, 0, data[:1<<20])
	if device.Idle() {
		t.Skip("the GPU is too fast for this test")
	}
	queue.Flush()
	marks := []*Mark{queue.Mark()}
	for end := time.Now().Add(20 * time.Second); queue.Room() != stagingMost; {
		if time.Now().After(end) {
			t.Fatal("no room again in 20 s, with work always on its way")
		}
		busy()
		busy()
		marks = append(marks, queue.Mark())
		device.WaitFor(marks[len(marks)-2]) // the last two are left
	}
	device.WaitIdle()
	if !wgpuDevicePoll(device.h, 0, nil) {
		t.Error("the queue is not empty after a wait")
	}
}

func firstDiff(a, b []byte) int {
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			return i
		}
	}
	return min(len(a), len(b))
}

// TestUploadBandingTiming measures what banding a mip level costs or saves
// (GFX_UPLOAD_MEASURE=1; it asserts nothing). Level 0 of a 2K RGBA8 map,
// 16 MB, goes up three ways, interleaved: through WriteTextureMip (banded),
// through the same loop with a chunk larger than the level (the single
// wgpuQueueWriteTexture WriteTextureMip issued before it was banded), and
// through WriteTextureRows on a plain 2D texture. Each is timed for the
// write alone and for the write, a submit and a wait for the device.
func TestUploadBandingTiming(t *testing.T) {
	if os.Getenv("GFX_UPLOAD_MEASURE") == "" {
		t.Skip("set GFX_UPLOAD_MEASURE=1 to measure")
	}
	device, queue := bandDevice(t)
	const w, h, reps = 2048, 2048, 15
	pix := bandPattern(w*h*4, 3)
	mipTex := device.CreateTexture2DMips(w, h, FormatRGBA8Unorm, bandUsage, MipLevels(w, h))
	defer mipTex.Release()
	rawTex := device.CreateTexture2DMips(w, h, FormatRGBA8Unorm, bandUsage, MipLevels(w, h))
	defer rawTex.Release()
	rowTex := device.CreateTexture2D(w, h, FormatRGBA8Unorm, bandUsage)
	defer rowTex.Release()
	small := make([]byte, 900*1024)
	buf := device.CreateBuffer(BufferVertex|BufferCopyDst, len(small))
	defer buf.Release()

	type variant struct {
		name        string
		write       func()
		call, total []float64
		small       []float64
	}
	variants := []*variant{
		{name: "WriteTextureMip (banded)", write: func() { queue.WriteTextureMip(mipTex, 0, w, h, pix) }},
		{name: "one write (as before)", write: func() { queue.writeTextureBands(rawTex, 0, 0, 0, 0, w, h, w*4, math.MaxInt, pix) }},
		{name: "WriteTextureRows", write: func() { queue.WriteTextureRows(rowTex, w, 0, h, pix) }},
	}
	ms := func(d time.Duration) float64 { return d.Seconds() * 1000 }
	submit := func() {
		queue.Submit(device.CreateCommandEncoder().Finish())
		device.WaitIdle()
	}
	for rep := range reps + 1 {
		for _, v := range variants {
			ResetUploadStats()
			c0 := ReadCounters()
			t0 := time.Now()
			v.write()
			t1 := time.Now()
			submit()
			t2 := time.Now()
			// The cost the staging cliff left behind: a 900 KB buffer
			// write right after.
			queue.WriteBuffer(buf, 0, small)
			submit()
			t3 := time.Now()
			if rep == 0 { // warm-up: the first write grows the staging belt
				_, _, tc, tb := UploadStats()
				t.Logf("%-26s counters: %d upload bytes, UploadStats %d texture calls, %d texture bytes", v.name, ReadCounters().UploadBytes-c0.UploadBytes-uint64(len(small)), tc, tb)
				continue
			}
			v.call = append(v.call, ms(t1.Sub(t0)))
			v.total = append(v.total, ms(t2.Sub(t0)))
			v.small = append(v.small, ms(t3.Sub(t2)))
		}
	}
	stat := func(v []float64) (med, worst float64) {
		s := slices.Clone(v)
		slices.Sort(s)
		return s[len(s)/2], s[len(s)-1]
	}
	for _, v := range variants {
		cm, cw := stat(v.call)
		tm, tw := stat(v.total)
		sm, sw := stat(v.small)
		t.Logf("%-26s write %6.2f ms median, %6.2f worst | with submit+wait %6.2f median, %6.2f worst | 900 KB buffer write after %5.2f median, %5.2f worst (%d reps)",
			v.name, cm, cw, tm, tw, sm, sw, len(v.call))
	}
}
