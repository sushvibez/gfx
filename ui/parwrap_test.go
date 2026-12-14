//go:build !js

package ui

import (
	"fmt"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
)

// benchRenderer is a headless renderer and a font.
func benchRenderer(t testing.TB) (*gpu.Device, *render.Renderer2D, *render.Font) {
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
	font, err := r.NewFont(goregular.TTF, 14)
	if err != nil {
		t.Fatal(err)
	}
	return device, r, font
}

func paragraphPage(texts []string, rows bool) func() Element {
	return func() Element {
		page := Div().Col().P(10).Gap(6).Grow()
		for _, s := range texts {
			if rows {
				page.Children(Div().Row().Gap(8).Children(Div().Size(20, 20), Wrapped(s, RGB(0), 0).Grow()))
			} else {
				page.Children(Wrapped(s, RGB(0), 500))
			}
		}
		return page
	}
}

func paragraphTexts(words int) []string {
	out := make([]string, 20)
	for i := range out {
		out[i] = strings.TrimSpace(strings.Repeat(fmt.Sprintf("paragraph %d has words that wrap over lines ", i), words/8))
	}
	return out
}

// TestParagraphsWrapOnce: a page drawn again wraps nothing, and one whose
// text, width, size or clamp changed shows it.
func TestParagraphsWrapOnce(t *testing.T) {
	_, r, font := benchRenderer(t)
	ctx := &Context{R: r, Font: font}
	text := paragraphTexts(40)[0]
	lines := func(p *Paragraph) []string { return p.wrapped(ctx, p.font(ctx)) }
	first := lines(Wrapped(text, RGB(0), 200))
	if len(first) < 3 {
		t.Fatalf("%d lines, want the text to wrap", len(first))
	}
	if again := lines(Wrapped(text, RGB(1), 200)); &again[0] != &first[0] {
		t.Error("the same text at the same width was wrapped again")
	}
	if n := testing.AllocsPerRun(50, func() { ctx.wraps.get(wrapKey{font, text, 200, 0, false}, nil) }); n != 0 {
		t.Errorf("a remembered wrapping costs %v allocations", n)
	}
	if n := len(lines(Wrapped(text, RGB(0), 400))); n >= len(first) {
		t.Errorf("twice as wide: %d lines, were %d", n, len(first))
	}
	if n := len(lines(Wrapped(text, RGB(0), 200).SizePx(28))); n <= len(first) {
		t.Errorf("twice the size: %d lines, were %d", n, len(first))
	}
	if got := lines(Wrapped(text, RGB(0), 200).Lines(2)); len(got) != 2 || !strings.HasSuffix(got[1], "…") {
		t.Errorf("clamped to 2: %q", got)
	}
	if got := lines(Wrapped(text, RGB(0), 200).Lines(2).NoEllipsis()); len(got) != 2 || got[1] != first[1] {
		t.Errorf("clamped to 2, cut clean: %q", got)
	}
	if got := lines(Wrapped(text, RGB(0), 200)); len(got) != len(first) || got[1] != first[1] {
		t.Errorf("clamping another paragraph changed this one: %q", got)
	}
	if got := lines(Wrapped(text+" more", RGB(0), 200)); strings.Join(got, " ") != text+" more" {
		t.Errorf("after an edit: %q", got)
	}
}

// TestWrapCacheBound: it holds no more than two generations, keeps what is
// used every frame, and takes a text bigger than a generation.
func TestWrapCacheBound(t *testing.T) {
	var c wrapCache
	wraps := 0
	long := strings.Repeat("x", 100<<10)
	for i := 0; i < 400; i++ {
		c.get(wrapKey{s: long, w: float32(i)}, func() wrappedText { return wrappedText{} })
		c.get(wrapKey{s: "kept"}, func() wrappedText { wraps++; return wrappedText{} })
	}
	if wraps != 1 {
		t.Errorf("a paragraph asked for every frame was wrapped %d times", wraps)
	}
	if n := (len(c.young) + len(c.old)) * len(long); n > 2*wrapCacheBytes+2*len(long) {
		t.Errorf("%d bytes of text remembered, want at most %d", n, 2*wrapCacheBytes)
	}
	book := wrapKey{s: strings.Repeat("y", 2*wrapCacheBytes)}
	c.get(book, func() wrappedText { return wrappedText{} })
	c.get(book, func() wrappedText { t.Error("a book was wrapped again on the next frame"); return wrappedText{} })
}

func BenchmarkParagraphPage(b *testing.B) {
	_, r, font := benchRenderer(b)
	for _, words := range []int{40, 400} {
		for _, c := range []struct {
			name         string
			rows, resize bool
		}{{"fixed width", false, false}, {"in rows", true, false}, {"in rows, resizing", true, true}} {
			b.Run(fmt.Sprintf("%d words, %s", words, c.name), func(b *testing.B) {
				u := New(r, font, paragraphPage(paragraphTexts(words), c.rows))
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					w := float32(600)
					if c.resize {
						w += float32(i % 200)
					}
					r.Begin(800, 2000)
					u.Layout(w, 2000)
					u.Frame(w, 2000)
				}
			})
		}
	}
}
