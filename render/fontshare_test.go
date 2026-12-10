//go:build !js

package render

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/gpu"
)

// The fonts these tests draw with: the UI face and a CJK face behind it,
// from GFX_FONT / GFX_CJK_FONT or build/fonts (scripts/fetch-fonts.sh).
// Without them the tests still run, on the Go face and with no fallback.
func shareTestFonts(t testing.TB) (main, cjk []byte, names string) {
	t.Helper()
	read := func(env, name string) ([]byte, string) {
		paths := []string{os.Getenv(env), filepath.Join("..", "build", "fonts", name)}
		for _, p := range paths {
			if p == "" {
				continue
			}
			if b, err := os.ReadFile(p); err == nil {
				return b, filepath.Base(p)
			}
		}
		return nil, ""
	}
	main, names = read("GFX_FONT", "Inter-Regular.ttf")
	if main == nil {
		main, names = goregular.TTF, "Go Regular"
	}
	cjk, cn := read("GFX_CJK_FONT", "NotoSansCJKsc-Regular.otf")
	if cjk != nil {
		names += " + " + cn
	}
	return main, cjk, names
}

// oldFontPath switches to what the code did before faces were shared and
// sheets grew: a parse for every Font, and every sheet 1024 square from
// its first glyph.
func oldFontPath(t testing.TB) {
	t.Helper()
	share, start, lead := shareFontFaces, atlasStartSize, atlasLead
	shareFontFaces, atlasStartSize, atlasLead = false, atlasSize, 0
	t.Cleanup(func() { shareFontFaces, atlasStartSize, atlasLead = share, start, lead })
}

// fontTree is a font, the sizes derived from it and the fallback faces
// any of them built.
func fontTree(base *Font) []*Font {
	var all []*Font
	add := func(f *Font) {
		for ; f != nil; f = f.fb {
			all = append(all, f)
		}
	}
	add(base)
	for _, g := range base.sizes {
		add(g)
	}
	return all
}

type fontCost struct {
	parses   int64
	fonts    int
	sheets   int
	cpuBytes int
	gpuBytes int64
	// What a size nobody has asked for yet costs on the frame that asks:
	// AtSize, and the first rune the main face lacks. Averages over
	// timedSizes sizes, because the clock here ticks in half milliseconds.
	atSize   time.Duration
	fallback time.Duration
}

const timedSizes = 200

var shareSizes = []float64{14, 10, 11, 12, 13, 16, 18, 20, 24, 28, 32, 48}

// measureFontCost builds one face at twelve sizes, draws a short string at
// each, and says what that cost.
func measureFontCost(t *testing.T, lcd bool) fontCost {
	t.Helper()
	device, queue := headlessDevice(t)
	const W, H = 640, 640
	target := device.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
	defer target.Release()
	view := target.CreateView()
	defer view.Release()
	r, err := New2D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("New2D: %v", err)
	}
	defer r.Release()
	r.SetSubpixelText(lcd)
	if lcd && !r.SubpixelTextEnabled() {
		t.Skip("no subpixel pipeline on this device")
	}
	main, cjk, _ := shareTestFonts(t)

	var c fontCost
	parses0, gpu0 := fontParses.Load(), device.AllocatedBytes()
	base, err := r.NewFont(main, shareSizes[0])
	if err != nil {
		t.Fatalf("NewFont: %v", err)
	}
	if cjk != nil {
		base.SetFallback(cjk)
	}
	text := "Hello, World 12"
	white := RGBA{R: 1, G: 1, B: 1, A: 1}
	r.Begin(W, H)
	y := float32(4)
	for _, size := range shareSizes {
		f := base.AtSize(size)
		if cjk != nil {
			r.DrawText(f, 300, y, "你好", white)
		}
		r.DrawText(f, 4, y, text, white)
		y += f.Height() + 2
	}
	enc := device.CreateCommandEncoder()
	pass := enc.BeginRenderPass(view, gpu.Color{A: 1})
	if err := r.Flush(pass); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	pass.End()
	queue.Submit(enc.Finish())
	r.sweepRetired(true)

	c.parses = fontParses.Load() - parses0
	c.gpuBytes = device.AllocatedBytes() - gpu0
	all := fontTree(base)
	c.fonts = len(all)
	for _, f := range all {
		for _, pages := range [][]*atlasSheet{f.pages, f.epages, f.spages} {
			for _, s := range pages {
				c.sheets++
				c.cpuBytes += len(s.pix)
			}
		}
	}
	for _, f := range all {
		f.Release()
	}

	// The time, on a font of its own so the counts above are of the
	// twelve sizes alone.
	timed, err := r.NewFont(main, shareSizes[0])
	if err != nil {
		t.Fatalf("NewFont: %v", err)
	}
	if cjk != nil {
		timed.SetFallback(cjk)
	}
	derived := make([]*Font, timedSizes)
	t0 := time.Now()
	for i := range derived {
		derived[i] = timed.AtSize(20 + float64(i)/16)
	}
	c.atSize = time.Since(t0) / timedSizes
	if cjk != nil {
		t0 = time.Now()
		for _, f := range derived {
			f.pick('你')
		}
		c.fallback = time.Since(t0) / timedSizes
	}
	for _, f := range fontTree(timed) {
		f.Release()
	}
	return c
}

// One face at twelve sizes is one parse (two with a fallback face behind
// it), and its sheets are the size of what is on them.
//
// Before: a parse of the file for every size, another of the fallback
// file for every size on the frame that first needed it, a third for the
// LCD face; and a 1024-square sheet for each of them.
func TestFontSizesShareFaceAndSheets(t *testing.T) {
	_, cjk, names := shareTestFonts(t)
	files := int64(1)
	if cjk != nil {
		files = 2
	}
	for _, lcd := range []bool{false, true} {
		name := "grey"
		if lcd {
			name = "lcd"
		}
		t.Run(name, func(t *testing.T) {
			var before fontCost
			t.Run("before", func(t *testing.T) {
				oldFontPath(t)
				before = measureFontCost(t, lcd)
			})
			after := measureFontCost(t, lcd)
			for _, row := range []struct {
				label string
				c     fontCost
			}{{"before", before}, {"after ", after}} {
				c := row.c
				t.Logf("%s: %s, %d sizes: %d parses, %d fonts, %d sheets, %.2f MB cpu, %.2f MB gpu; a new size: AtSize %v, first fallback rune %v",
					row.label, names, len(shareSizes), c.parses, c.fonts, c.sheets,
					float64(c.cpuBytes)/(1<<20), float64(c.gpuBytes)/(1<<20), c.atSize, c.fallback)
			}
			if after.parses != files {
				t.Errorf("%d sizes of %d font file(s) took %d parses, want %d", len(shareSizes), files, after.parses, files)
			}
			if before.cpuBytes > 0 && after.cpuBytes*4 > before.cpuBytes {
				t.Errorf("sheets hold %d bytes against %d before: a short string a size should need far less than a full sheet each",
					after.cpuBytes, before.cpuBytes)
			}
			if before.gpuBytes > 0 && after.gpuBytes*4 > before.gpuBytes {
				t.Errorf("textures hold %d bytes against %d before", after.gpuBytes, before.gpuBytes)
			}
		})
	}
}

// Releasing one size takes nothing from the others: the parsed face is
// shared, and has no Release of its own to be called too early.
func TestFontReleaseLeavesSharedFace(t *testing.T) {
	device, queue := headlessDevice(t)
	r, err := New2D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("New2D: %v", err)
	}
	defer r.Release()
	r.SetSubpixelText(false)
	main, cjk, _ := shareTestFonts(t)
	base, err := r.NewFont(main, 14)
	if err != nil {
		t.Fatalf("NewFont: %v", err)
	}
	if cjk != nil {
		base.SetFallback(cjk)
	}
	const s = "Tomorrow, 你好"
	small, big := base.AtSize(11), base.AtSize(22)
	if small.fd != base.fd || big.fd != base.fd {
		t.Fatal("derived sizes do not share the base font's parsed face")
	}
	want := big.TextWidth(s)
	if want <= 0 {
		t.Fatal("nothing measured")
	}
	small.TextWidth(s)
	if cjk != nil && (small.fb == nil || big.fb == nil || small.fb.fd != big.fb.fd) {
		t.Fatal("the fallback face is not shared between sizes")
	}
	parses := fontParses.Load()
	small.Release()
	if big.fb != nil {
		big.fb.Release()
	}
	// The released size's sheets are gone; the face behind the others is
	// not, and a new size still needs no parse.
	if got := base.AtSize(22).TextWidth(s); got != want {
		t.Errorf("width after releasing another size = %v, want %v", got, want)
	}
	if w := base.AtSize(33).TextWidth(s); w <= want {
		t.Errorf("33px measures %v, no wider than 22px at %v", w, want)
	}
	if !base.Covers('T') || base.kern('T', 'o') != base.AtSize(14).kern('T', 'o') {
		t.Error("the base font lost its face")
	}
	if n := fontParses.Load() - parses; n != 0 {
		t.Errorf("%d parses after the first use of each file", n)
	}
	for _, f := range fontTree(base) {
		if f != small {
			f.Release()
		}
	}
}

// A face nobody holds any more is not kept by the renderer's table.
func TestFontFaceTableIsWeak(t *testing.T) {
	device, queue := headlessDevice(t)
	r, err := New2D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("New2D: %v", err)
	}
	defer r.Release()
	ttf := bytes.Clone(goregular.TTF)
	a, err := r.fontFaceFor(ttf)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := r.fontFaceFor(ttf); b != a {
		t.Fatal("the same bytes parsed twice")
	}
	// Equal bytes somewhere else are another file as far as identity
	// goes, and must not be handed the first one's face by mistake.
	if c, _ := r.fontFaceFor(bytes.Clone(ttf)); c == a {
		t.Fatal("different bytes were given the same face")
	}
	if len(r.faces) != 2 {
		t.Fatalf("%d entries, want 2", len(r.faces))
	}
}

// mixedSizeFrames draws three frames of text at many sizes — enough glyphs
// that sheets grow, in the middle of a frame — and reads each back. With
// oblique, every other line is synthetic italic and the rest tracked;
// without, the lines are upright, plain and tracked.
func mixedSizeFrames(t *testing.T, lcd, oblique bool) (frames [][]byte, grown, sheets int) {
	t.Helper()
	device, queue := headlessDevice(t)
	const W, H = 1100, 900
	target := device.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
	defer target.Release()
	view := target.CreateView()
	defer view.Release()
	r, err := New2D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("New2D: %v", err)
	}
	defer r.Release()
	r.SetSubpixelText(lcd)
	if lcd && !r.SubpixelTextEnabled() {
		t.Skip("no subpixel pipeline on this device")
	}
	main, cjk, _ := shareTestFonts(t)
	base, err := r.NewFont(main, 14)
	if err != nil {
		t.Fatalf("NewFont: %v", err)
	}
	if cjk != nil {
		base.SetFallback(cjk)
	}
	sizes := []float64{9, 11, 12, 13, 14, 15, 16, 18, 20, 22, 24, 28, 32, 40, 56}
	lines := []string{
		"The quick brown fox jumps over the lazy dog. To Av WA 0123456789",
		"SPHINX OF BLACK QUARTZ, JUDGE MY VOW! (#$%&@) [{}] <=> ~^_ 你好世界",
		"Tomorrow's kerning: fi fl ffi AVATAR Type \"quoted\" 3/4 + 5*6 = ?",
	}
	draw := func(frame int) {
		r.Begin(W, H)
		y := float32(2)
		for i, size := range sizes {
			f := base.AtSize(size)
			// A different line each frame, so later frames add glyphs
			// to sheets earlier frames already drew from, and a
			// fractional x, so LCD text takes several phases.
			s := lines[(i+frame)%len(lines)]
			x := 3 + float32(i)*0.37 + float32(frame)*0.21
			c := RGBA{R: 1, G: 1 - float32(i)*0.04, B: 0.6 + float32(frame)*0.1, A: 1}
			switch {
			case oblique && i%2 == 0:
				r.DrawTextItalic(f, x, y, s, c)
			case i%2 == 1:
				r.DrawTextTracked(f, x, y, s, c, 0.6)
			default:
				r.DrawText(f, x, y, s, c)
			}
			y += f.Height() + 3
		}
		enc := device.CreateCommandEncoder()
		pass := enc.BeginRenderPass(view, gpu.Color{R: 0.1, G: 0.12, B: 0.15, A: 1})
		if err := r.Flush(pass); err != nil {
			t.Fatalf("Flush: %v", err)
		}
		pass.End()
		queue.Submit(enc.Finish())
		pix, err := device.ReadTexture(queue, target, W, H)
		if err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
		frames = append(frames, pix)
	}
	for frame := range 3 {
		draw(frame)
	}
	all := fontTree(base)
	for _, f := range all {
		for _, pages := range [][]*atlasSheet{f.pages, f.epages, f.spages} {
			for _, s := range pages {
				sheets++
				if s.size > atlasStartSize {
					grown++
				}
			}
		}
	}
	for _, f := range all {
		f.Release()
	}
	return frames, grown, sheets
}

// Sharing the parsed face and growing the sheets changes no pixel: the
// same mixed-size frames, drawn the old way and the new, read back the
// same byte for byte.
func TestMixedSizeTextUnchangedBySharing(t *testing.T) {
	for _, lcd := range []bool{false, true} {
		name := "grey"
		if lcd {
			name = "lcd"
		}
		t.Run(name, func(t *testing.T) {
			var want [][]byte
			t.Run("before", func(t *testing.T) {
				oldFontPath(t)
				want, _, _ = mixedSizeFrames(t, lcd, false)
			})
			got, grown, sheets := mixedSizeFrames(t, lcd, false)
			if len(want) == 0 || len(got) != len(want) {
				t.Fatalf("%d frames against %d", len(got), len(want))
			}
			if grown == 0 {
				t.Errorf("none of %d sheets grew: the test is not reaching the growing path", sheets)
			}
			for i := range want {
				if lit := litPixels(want[i]); lit < 2000 {
					t.Fatalf("frame %d: only %d lit pixels, the text did not draw", i, lit)
				}
				if n, _ := sheetPixelDiff(got[i], want[i]); n != 0 {
					t.Errorf("frame %d: %d of %d pixels differ from the old path", i, n, len(want[i])/4)
				}
			}
			t.Logf("%d frames identical; %d of %d sheets grew past %d", len(want), grown, sheets, atlasStartSize)
		})
	}
}

// Synthetic italic is the one text that is sampled BETWEEN texels (it is
// a shear), so where a glyph sits on its sheet shows in it, and it cannot
// be the same to the byte once glyphs sit somewhere else. Two things
// differ, and this holds them to exactly those:
//
//   - rounding: the same texels interpolated from a different uv, a level
//     or two either way;
//   - the first glyph of each shelf on the old sheets sat at texel 0 with
//     nothing to its left, and its left edge was drawn heavier than it
//     should be (atlasLead). The new sheets keep that column clear, so
//     those edges come out LIGHTER than before and nothing comes out
//     heavier.
//
// With the old sheets given the same clear column, only the rounding is
// left.
func TestObliqueTextDiffersOnlyAtSheetEdge(t *testing.T) {
	for _, lcd := range []bool{false, true} {
		name := "grey"
		if lcd {
			name = "lcd"
		}
		t.Run(name, func(t *testing.T) {
			var old, oldLead [][]byte
			t.Run("before", func(t *testing.T) {
				oldFontPath(t)
				old, _, _ = mixedSizeFrames(t, lcd, true)
				atlasLead = atlasPad
				oldLead, _, _ = mixedSizeFrames(t, lcd, true)
			})
			got, _, _ := mixedSizeFrames(t, lcd, true)
			if len(old) == 0 || len(got) != len(old) || len(oldLead) != len(old) {
				t.Fatalf("%d frames against %d and %d", len(got), len(old), len(oldLead))
			}
			for i := range got {
				// Against the old sheets with the column clear: rounding.
				n, worst := sheetPixelDiff(got[i], oldLead[i])
				if worst > 3 {
					t.Errorf("frame %d: a pixel is %d levels from the old sheets with a clear edge column, want rounding only", i, worst)
				}
				// Against the old sheets as they were: never heavier (the
				// text is lighter than its background, so heavier is
				// brighter).
				m, _ := sheetPixelDiff(got[i], old[i])
				heavier := 0
				for p := range got[i] {
					if int(got[i][p]) > int(old[i][p])+3 {
						heavier++
					}
				}
				if heavier != 0 {
					t.Errorf("frame %d: %d channel values are heavier than on the old path", i, heavier)
				}
				if total := len(got[i]) / 4; m*1000 > total {
					t.Errorf("frame %d: %d of %d pixels differ from the old path, more than shelf-leading edges account for", i, m, total)
				}
				t.Logf("frame %d: %d pixels differ from the old path (none heavier), %d by rounding alone (worst %d levels)", i, m, n, worst)
			}
		})
	}
}

func litPixels(pix []byte) (n int) {
	for p := 0; p < len(pix); p += 4 {
		if pix[p] > 128 {
			n++
		}
	}
	return n
}

// sheetPixelDiff counts the pixels that differ and the largest difference in
// any channel.
func sheetPixelDiff(a, b []byte) (n, worst int) {
	for p := 0; p+4 <= len(a) && p+4 <= len(b); p += 4 {
		d := 0
		for c := range 4 {
			d = max(d, int(a[p+c])-int(b[p+c]), int(b[p+c])-int(a[p+c]))
		}
		if d != 0 {
			n++
		}
		worst = max(worst, d)
	}
	return n, worst
}
