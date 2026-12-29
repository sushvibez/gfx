package theme

import (
	"math"
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// TestFromPage: every colour of a document can be read in every theme, none
// glares in a dark one, and the pale ones can still be told apart.
func TestFromPage(t *testing.T) {
	steps := []uint32{0, 0x33, 0x66, 0x99, 0xcc, 0xf2, 0xff}
	var all []ui.RGBA
	for _, r := range steps {
		for _, g := range steps {
			for _, b := range steps {
				all = append(all, ui.RGB(r<<16|g<<8|b))
			}
		}
	}
	inks := []ui.RGBA{{}, ui.RGB(0), ui.RGB(0xffffff), ui.RGB(0xc00000), ui.RGB(0x808080), ui.RGB(0x0000ff), ui.RGB(0xffff00), ui.RGB(0x006100)}
	// What spreadsheets offer for good, bad, open and so on.
	pale := []uint32{0xfff2cc, 0xe2efda, 0xfce4d6, 0xddebf7, 0xffc7ce, 0xededed}
	for _, p := range All() {
		c := p.Theme().Colors
		if back, text := c.FromPage(ui.RGBA{}, ui.RGBA{}); back != c.Panel || text != c.Text {
			t.Errorf("%s: no colours are not the theme's own", p.ID)
		}
		base, _, _ := lab(c.Panel)
		for _, fill := range append([]ui.RGBA{{}}, all...) {
			for _, ink := range inks {
				back, text := c.FromPage(fill, ink)
				if got := contrast(back, text); got < readableText && (fill.A > 0 || ink.A > 0 && text != c.Text) {
					t.Fatalf("%s: %v with %v: %.2f", p.ID, fill, ink, got)
				}
				if l, _, _ := lab(back); c.Dark && l > max(0.58, base+0.1) {
					t.Fatalf("%s: %v glares, %.2f", p.ID, fill, l)
				}
			}
		}
		for i, a := range pale {
			x, _ := c.FromPage(ui.RGB(a), ui.RGBA{})
			if apart(x, c.Panel) < 0.03 {
				t.Errorf("%s: %06X looks like the panel, %.3f", p.ID, a, apart(x, c.Panel))
			}
			for _, b := range pale[:i] {
				y, _ := c.FromPage(ui.RGB(b), ui.RGBA{})
				if apart(x, y) < 0.02 {
					t.Errorf("%s: %06X and %06X look the same, %.3f", p.ID, a, b, apart(x, y))
				}
			}
		}
	}
}

func TestLab(t *testing.T) {
	for _, h := range []uint32{0, 0xffffff, 0xff0000, 0x123456, 0xfff2cc, 0x00ff00} {
		c := ui.RGB(h)
		d := fromLab(lab(c))
		if math.Abs(float64(c.R-d.R))+math.Abs(float64(c.G-d.G))+math.Abs(float64(c.B-d.B)) > 0.01 {
			t.Errorf("%06X comes back as %v", h, d)
		}
	}
}
