package render

import (
	"math"
	"testing"
)

// disc is a circle as a path of straight pieces, either way round.
func disc(cx, cy, r float64, back bool) *Path {
	p := NewPath()
	for i := range 48 {
		a := 2 * math.Pi * float64(i) / 48
		if back {
			a = -a
		}
		x, y := float32(cx+r*math.Cos(a)), float32(cy+r*math.Sin(a))
		if i == 0 {
			p.MoveTo(x, y)
		} else {
			p.LineTo(x, y)
		}
	}
	p.Close()
	return p
}

// TestSmoothPaths: without multisampling the edges of fills and strokes have
// colours between, and what is inside keeps its own.
func TestSmoothPaths(t *testing.T) {
	const w, h = 64, 64
	white, half := RGBA{R: 1, G: 1, B: 1, A: 1}, RGBA{R: 1, G: 1, B: 1, A: 0.5}
	between := func(pix []byte, full int) (n, over int) {
		for i := 0; i < len(pix); i += 4 {
			switch v := int(pix[i]); {
			case v > full+3:
				over++
			case v > 12 && v < full-12:
				n++
			}
		}
		return n, over
	}
	at := func(pix []byte, x, y int) int { return int(pix[(y*w+x)*4]) }
	for _, x := range []struct {
		name  string
		full  int
		draw  func(r *Renderer2D)
		solid [2]int
		empty [2]int
	}{
		{"fill", 255, func(r *Renderer2D) { r.FillPath(disc(32, 32, 20, false), white) }, [2]int{32, 32}, [2]int{4, 4}},
		{"fill, the other way round", 255, func(r *Renderer2D) { r.FillPath(disc(32, 32, 20, true), white) }, [2]int{32, 32}, [2]int{4, 4}},
		{"translucent", 128, func(r *Renderer2D) { r.FillPath(disc(32, 32, 20, false), half) }, [2]int{32, 32}, [2]int{4, 4}},
		{"translucent, the other way round", 128, func(r *Renderer2D) { r.FillPath(disc(32, 32, 20, true), half) }, [2]int{32, 32}, [2]int{4, 4}},
		{"stroke", 255, func(r *Renderer2D) { r.StrokePath(disc(32, 32, 20, false), 4, white) }, [2]int{52, 32}, [2]int{32, 32}},
	} {
		hard, _ := between(drawClipped(t, w, h, x.draw), x.full)
		pix := drawClipped(t, w, h, func(r *Renderer2D) { r.SetSmoothPaths(true); x.draw(r) })
		soft, over := between(pix, x.full)
		if hard > 8 || soft < 60 {
			t.Errorf("%s: %d pixels between with hard edges, %d with soft ones", x.name, hard, soft)
		}
		if over > 0 {
			t.Errorf("%s: %d pixels are brighter than the colour: the soft edge covers the fill", x.name, over)
		}
		if v := at(pix, x.solid[0], x.solid[1]); v < x.full-3 {
			t.Errorf("%s: inside it is %d, want %d", x.name, v, x.full)
		}
		if v := at(pix, x.empty[0], x.empty[1]); v != 0 {
			t.Errorf("%s: outside it is %d", x.name, v)
		}
	}
}

// TestSmoothPathsOddShapes: nothing to draw, a point and a line are no edges
// to follow.
func TestSmoothPathsOddShapes(t *testing.T) {
	pix := drawClipped(t, 32, 32, func(r *Renderer2D) {
		r.SetSmoothPaths(true)
		for _, n := range []int{0, 1, 2, 3} {
			p := NewPath()
			for i := range n {
				if i == 0 {
					p.MoveTo(10, 10)
				} else {
					p.LineTo(10+10*float32(i%2), 10)
				}
			}
			p.Close()
			r.FillPath(p, RGBA{R: 1, A: 1})
		}
	})
	for i := 0; i < len(pix); i += 4 {
		if y := i / 4 / 32; pix[i] != 0 && (y < 7 || y > 12) {
			t.Fatalf("row %d is painted", y)
		}
	}
}
