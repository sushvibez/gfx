//go:build linux || windows

package model

import (
	"math"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// TestGround: the grid lies under the lowest point, has the file's unit, stays
// as it is while the model is turned, and can be turned off for good.
func TestGround(t *testing.T) {
	m := sample()
	m.Origin = Point{4_000_000, -2_500_000, 35} // the lines count from the file's zero
	w := open(t, "dark", give(m))
	w.press("Side panel")
	v := w.v
	v.turnTo(35, 28)
	w.send(nil)
	c := v.s.Colors()
	off := func(x, y float32) float64 { // from the surface behind
		p := w.image().RGBAAt(int(x), int(y))
		return math.Abs(float64(p.R)-float64(c.Panel.R*255)) + math.Abs(float64(p.G)-float64(c.Panel.G*255)) + math.Abs(float64(p.B)-float64(c.Panel.B*255))
	}
	lit := func() (n int) { // pixels of lines in a corner that the model leaves free
		img := w.image()
		for y := int(v.rect.Y) + 4; y < int(v.rect.Y)+90; y++ {
			for x := int(v.rect.X) + 4; x < int(v.rect.X)+160; x++ {
				p := img.RGBAAt(x, y)
				if math.Abs(float64(p.R)-float64(c.Panel.R*255)) > 12 {
					n++
				}
			}
		}
		return n
	}
	if n := lit(); n < 100 {
		t.Errorf("%d pixels of the grid in a corner", n)
	}
	w.save("ground-dark")

	// A strong line runs where a coordinate of the file is a multiple of ten
	// steps: here through the block's corner in x.
	g := v.ground(1)
	if g.Origin.Z != 0 {
		t.Errorf("the ground lies at %v", g.Origin.Z)
	}
	step := float64(g.Step())
	text := v.groundText()
	if text != "Grid 2 mm" && text != "Grid 5 mm" {
		t.Errorf("it says %q", text)
	}
	v.turnTo(0, 90)
	v.look(camera{center: Point{-20, 25, 0}, yaw: v.cam.yaw, pitch: v.cam.pitch, scale: 12})
	w.send(nil)
	for _, p := range []Point{{-20, 23.7, 0}, {-10, 23.7, 0}} {
		x, y := w.at(p)
		best := 0.0
		for d := float32(-1); d <= 1; d++ {
			best = max(best, off(x+d, y))
		}
		if best < 60 {
			t.Errorf("no strong line at %v: %.0f", p, best)
		}
	}

	// Turned, moved and seen from below it keeps its step.
	v.turnTo(35, 28)
	w.send(nil)
	text, step = v.groundText(), float64(v.ground(1).Step())
	for pitch := -1.5; pitch < 1.6; pitch += 0.25 {
		for yaw := 0.0; yaw < 6; yaw += 0.5 {
			v.cam.yaw, v.cam.pitch = yaw, pitch
			if v.groundText() != text || float64(v.ground(1).Step()) != step {
				t.Fatalf("turned to %v, %v it is %q, was %q", yaw, pitch, v.groundText(), text)
			}
		}
	}

	// From below, the face that lies on the ground hides it.
	v.turnTo(0, -90)
	w.send(nil)
	x0, y0 := w.at(Point{4, 4, 0})
	x1, y1 := w.at(Point{36, 26, 0})
	img := w.image()
	first := img.RGBAAt(int(x0+x1)/2, int(y0+y1)/2)
	for y := int(min(y0, y1)); y < int(max(y0, y1)); y++ {
		for x := int(min(x0, x1)); x < int(max(x0, x1)); x++ {
			if p := img.RGBAAt(x, y); p != first {
				t.Fatalf("the grid shows through the block at %d, %d: %v, not %v", x, y, p, first)
			}
		}
	}

	// Off, by the button, for other views and other times too.
	v.turnTo(35, 28)
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: 1, Y: 1}})
	w.press("Grid")
	w.send(nil)
	if n := lit(); n != 0 || v.groundText() != "" || v.s.Switch(gridSwitch, true) {
		t.Errorf("turned off, %d pixels of it are left, and it says %q", n, v.groundText())
	}
	w.key('g', app.KeyNone)
	if lit() < 100 {
		t.Error("the key does not bring it back")
	}

	m.Unit = ""
	if s := v.groundText(); s != "" {
		t.Errorf("without a unit it says %q", s)
	}
}

// TestGroundYUp: a file whose Y points up has the ground at its lowest Y.
func TestGroundYUp(t *testing.T) {
	m := &Model{YUp: true, Unit: "m", Parts: []Part{block("block", Point{0, 5, 0}, Point{4, 7, 3})}}
	w := open(t, "light", give(m))
	g := w.v.ground(1)
	if g == nil || g.Origin.Y != 5 || g.U.Y != 0 || g.V.Y != 0 {
		t.Fatalf("the ground is %+v", g)
	}
	w.save("ground-yup")
	x, y := w.at(Point{2, 7, 1.5}) // the top
	if p := w.image().RGBAAt(int(x), int(y)); p.R < 100 {
		t.Errorf("the block's top is %v", p)
	}
}

// TestGroundNothing: no grid where there is nothing to stand on it.
func TestGroundNothing(t *testing.T) {
	w := open(t, "dark", give(&Model{Unit: "mm"}))
	if g := w.v.ground(1); g != nil || w.v.groundText() != "" {
		t.Errorf("an empty model has the ground %+v", g)
	}
}
