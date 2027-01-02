//go:build linux || windows

package workbench

import (
	"image"
	"math"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// TestIconHover: an icon button takes the accent under the pointer, and has its
// own colour without it.
func TestIconHover(t *testing.T) {
	s := New(withTools(Options{Project: t.TempDir(), Theme: "dark", Sync: true}))
	c, err := NewCapture(s, 1000, 700, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	defer c.Close()
	var r ui.Rect
	var visit func(n *ui.AccessNode)
	visit = func(n *ui.AccessNode) {
		if n.Name == "Settings" {
			r = n.Bounds
		}
		for _, x := range n.Children {
			visit(x)
		}
	}
	visit(c.UI().AccessTree())
	if r.W == 0 {
		t.Fatal("no button for the settings")
	}
	shot := func(x, y float32) *image.RGBA {
		t.Helper()
		if err := c.Send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}}, nil); err != nil {
			t.Fatal(err)
		}
		img, err := c.Image()
		if err != nil {
			t.Fatal(err)
		}
		return img
	}
	// has is how many pixels of the button are about that colour.
	has := func(img *image.RGBA, want ui.RGBA) (n int) {
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X); x < int(r.X+r.W); x++ {
				p := img.RGBAAt(x, y)
				d := math.Abs(float64(p.R)-float64(want.R)*255) + math.Abs(float64(p.G)-float64(want.G)*255) + math.Abs(float64(p.B)-float64(want.B)*255)
				if d < 24 {
					n++
				}
			}
		}
		return n
	}
	cl := s.Colors()
	if n := has(shot(500, 400), cl.Hot); n != 0 {
		t.Errorf("%d pixels of the accent without the pointer", n)
	}
	on := shot(r.X+r.W/2, r.Y+r.H/2)
	if has(on, cl.Hot) < 10 || has(on, cl.Icon) > 3 {
		t.Errorf("under the pointer: %d pixels of the accent, %d of the plain colour", has(on, cl.Hot), has(on, cl.Icon))
	}
}
