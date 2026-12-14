//go:build !js

package ui

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/png"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
)

// gradientPNG is a w by h picture with a gradient, in the tone of seed.
func gradientPNG(t testing.TB, w, h int, seed byte) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: byte(x * 255 / w), G: byte(y * 255 / h), B: seed, A: 255})
		}
	}
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// TestImageLoading runs the tests below on one device.
func TestImageLoading(t *testing.T) {
	inst, err := gpu.NewInstance(wgpuLib(t))
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Fatal(err)
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.New2DMSAA(device, device.Queue(), gpu.FormatRGBA8Unorm, 4)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	font, err := r.NewFont(goregular.TTF, 14)
	if err != nil {
		t.Fatal(err)
	}
	defer font.Release()
	for name, test := range map[string]func(*testing.T, *gpu.Device, *render.Renderer2D, *render.Font){
		"async": testAsyncImages, "scrolled past": testImagesScrolledPast, "sweep": testSweepImages, "other window": testImagesCollectedElsewhere,
	} {
		t.Run(name, func(t *testing.T) { test(t, device, r, font) })
	}
}

// awaitLoads waits until every decode under way is ready to be collected.
func awaitLoads(t *testing.T) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		left := 0
		for _, l := range imageLoads.running {
			if !l.done.Load() {
				left++
			}
		}
		if left == 0 {
			return
		}
		if time.Now().After(end) {
			t.Fatal("a decode does not end")
		}
	}
}

// settle runs frames until no image is being decoded, and returns the last.
func settle(t *testing.T, h *damageHost) []byte {
	t.Helper()
	pix := h.frame()
	for i := 0; core.ExternalAnimating(); i++ {
		if i > 50 {
			t.Fatal("images do not settle")
		}
		awaitLoads(t)
		pix = h.frame()
	}
	return pix
}

// testAsyncImages: an image decoded away from the UI goroutine is not there
// in the frame that asks, asks for frames until it is, and then the window
// looks as one that decoded it at once, though it repaints only what changed.
func testAsyncImages(t *testing.T, device *gpu.Device, r *render.Renderer2D, font *render.Font) {
	box := float32(90)
	data := gradientPNG(t, 900, 700, 40)
	type page struct{ photo, opened, broken, missing, icon ImageCell }
	pages := [2]*page{}
	var hosts [2]*damageHost
	for i := range hosts {
		p := &page{}
		p.photo.Data, p.broken.Data, p.icon.Data = data, []byte("not an image"), gradientPNG(t, 32, 32, 200)
		p.opened.Open = func() ([]byte, error) { return gradientPNG(t, 600, 600, 90), nil }
		p.missing.Open = func() ([]byte, error) { return nil, errors.New("gone") }
		pages[i] = p
		hosts[i] = newDamageHost(t, device, r, font, 1, i == 0, func() Element {
			return Div().Col().P(5).Gap(5).W(320).H(260).Bg(RGB(0x24303c)).Children(
				Div().Row().Gap(5).Children(LazyImage(&p.photo, box, box), LazyImage(&p.opened, 50, 50)),
				Div().Row().Gap(5).Children(LazyImage(&p.broken, 30, 30), LazyImage(&p.missing, 30, 30), LazyImage(&p.icon, 30, 30)),
			)
		})
	}
	async, sync := hosts[0], hosts[1]
	async.u.AsyncImages(true)
	same := func(when string, got, want []byte) {
		t.Helper()
		if !bytes.Equal(got, want) {
			t.Errorf("%s: differs from decoding at once; damage %v full=%v", when, async.last, async.lastFull)
		}
	}

	first := async.frame()
	if !core.ExternalAnimating() {
		t.Error("no frames are asked for while images are decoded")
	}
	want := sync.frame() // which may collect the other's images
	if pages[0].photo.img != nil || bytes.Equal(first, want) {
		t.Error("the first frame decoded the photo")
	}
	if pages[0].icon.img == nil {
		t.Error("the icon was not decoded at once")
	}
	same("settled", settle(t, async), want)
	if async.lastFull {
		t.Error("the whole window repainted")
	}

	// A box too big for the decode keeps showing it until the next is in.
	box = 160
	if async.frame(); pages[0].photo.img == nil || pages[0].photo.load == nil {
		t.Error("the bigger box shows nothing, or asks for nothing")
	}
	same("bigger", settle(t, async), sync.frame())

	// Other bytes, in the middle of a decode of the first.
	for i, h := range hosts {
		pages[i].photo.SetData(gradientPNG(t, 800, 800, 10))
		h.frame()
		pages[i].photo.SetData(gradientPNG(t, 800, 800, 250))
	}
	same("other bytes", settle(t, async), sync.frame())
}

// testImagesScrolledPast: what has left the tree by its turn is not decoded.
func testImagesScrolledPast(t *testing.T, device *gpu.Device, r *render.Renderer2D, font *render.Font) {
	cells := make([]ImageCell, 40)
	data := gradientPNG(t, 600, 600, 1)
	for i := range cells {
		cells[i].Data = data
	}
	at, n := 0, 20
	h := newDamageHost(t, device, r, font, 1, true, func() Element {
		row := Div().Row()
		for i := at; i < at+n; i++ {
			row.Children(LazyImage(&cells[i], 10, 10))
		}
		return row
	})
	h.u.AsyncImages(true)
	h.frame()
	if n := len(imageLoads.running); n > maxImageLoads() {
		t.Errorf("%d decodes at once", n)
	}
	at = 20
	settle(t, h)
	decoded := 0
	for i := range cells {
		if i < 20 && cells[i].img != nil {
			decoded++
		}
		if i >= 20 && cells[i].img == nil {
			t.Errorf("image %d is shown and not decoded", i)
		}
	}
	if decoded > maxImageLoads() {
		t.Errorf("%d images decoded that are gone", decoded)
	}
	at = 0
	settle(t, h)
	for i := range cells[:20] {
		if cells[i].img == nil {
			t.Errorf("image %d is back and not decoded", i)
		}
	}
}

// testSweepImages: images that have left the tree keep no more than
// imageSpare of texture memory, those in it are left alone, and one that
// comes back is decoded again.
func testSweepImages(t *testing.T, device *gpu.Device, r *render.Renderer2D, font *render.Font) {
	const side = 1024 // 4 MB each
	cells := make([]ImageCell, 24)
	for i := range cells {
		cells[i].Data = gradientPNG(t, side, side, byte(i*10))
	}
	from, to := 0, len(cells)
	h := newDamageHost(t, device, r, font, 1, true, func() Element {
		row := Div().Row()
		for i := from; i < to; i++ {
			row.Children(LazyImage(&cells[i], 10, 10).Fill(FillTile)) // a tile is decoded whole
		}
		return row
	})
	total := func() (n int) {
		for i := range cells {
			n += cells[i].textureBytes()
		}
		return n
	}
	before := h.frame()
	h.frame()
	if n := total(); n != 4*side*side*len(cells) {
		t.Fatalf("%d MB for images all of which are shown", n>>20)
	}
	from, to = 22, 24
	h.frame()
	if n := total(); n > imageSpare+2*4*side*side || n < imageSpare {
		t.Errorf("%d MB left", n>>20)
	}
	if cells[22].img == nil || cells[23].img == nil {
		t.Error("an image on show lost its texture")
	}
	from, to = 0, len(cells)
	if !bytes.Equal(h.frame(), before) {
		t.Error("the images did not come back as they were")
	}
}

// testImagesCollectedElsewhere: the frame that collects a decode can be
// another window's, after which nothing is being decoded; the window that
// shows the image has to draw all the same.
func testImagesCollectedElsewhere(t *testing.T, device *gpu.Device, r *render.Renderer2D, font *render.Font) {
	var photo ImageCell
	photo.Data = gradientPNG(t, 600, 600, 1)
	mine := newDamageHost(t, device, r, font, 1, true, func() Element { return LazyImage(&photo, 90, 90) })
	mine.u.AsyncImages(true)
	other := newDamageHost(t, device, r, font, 1, true, func() Element { return Div().W(10).H(10) })
	mine.frame()
	other.frame()
	awaitLoads(t)
	rev := core.Revision()
	other.frame()
	if core.ExternalAnimating() || core.Revision() == rev {
		t.Errorf("collected by the other window: still decoding %v, revision moved %v", core.ExternalAnimating(), core.Revision() != rev)
	}
	mine.frame()
	if photo.img == nil {
		t.Error("the image is not shown")
	}
	// Its own window collecting it is no change of state.
	photo.SetData(gradientPNG(t, 600, 600, 2))
	mine.frame()
	awaitLoads(t)
	rev = core.Revision()
	if mine.frame(); photo.load != nil || core.Revision() != rev {
		t.Error("collecting its own image moved the revision")
	}
}
