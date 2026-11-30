//go:build !js

package render

import (
	"math"
	"testing"
)

// spriteAtlas is an 8x4 atlas: "quads" (0,0 4x4) is red, green, blue and
// white quadrants (top-left, top-right, bottom-left, bottom-right);
// "glass" (4,0 4x4) is white at half alpha.
func spriteAtlas(r *Renderer2D) (quads, glass AtlasRegion) {
	pix := make([]byte, 8*4*4)
	set := func(x, y int, c [4]byte) { copy(pix[(y*8+x)*4:], c[:]) }
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			c := [4]byte{255, 255, 255, 255}
			switch {
			case x < 2 && y < 2:
				c = [4]byte{255, 0, 0, 255}
			case y < 2:
				c = [4]byte{0, 255, 0, 255}
			case x < 2:
				c = [4]byte{0, 0, 255, 255}
			}
			set(x, y, c)
			set(x+4, y, [4]byte{255, 255, 255, 128})
		}
	}
	a := NewAtlas(r.NewImage(8, 4, pix), 8, 4)
	quads, _ = a.Add("quads", 0, 0, 4, 4)
	glass, _ = a.Add("glass", 4, 0, 4, 4)
	return quads, glass
}

const spriteW, spriteH = 100, 100

func spx(pix []byte, x, y int) [3]int {
	i := (y*spriteW + x) * 4
	return [3]int{int(pix[i]), int(pix[i+1]), int(pix[i+2])}
}

func near3(a, b [3]int, tol int) bool {
	for i := range a {
		if d := a[i] - b[i]; d > tol || d < -tol {
			return false
		}
	}
	return true
}

var (
	red   = [3]int{255, 0, 0}
	green = [3]int{0, 255, 0}
	blue  = [3]int{0, 0, 255}
	white = [3]int{255, 255, 255}
	black = [3]int{0, 0, 0}
)

// Quadrant colours and flips: the image mirrors inside its box.
func TestSpriteQuadrantsAndFlips(t *testing.T) {
	cases := []struct {
		name           string
		fx, fy         bool
		tl, tr, bl, br [3]int
	}{
		{"plain", false, false, red, green, blue, white},
		{"flip x", true, false, green, red, white, blue},
		{"flip y", false, true, blue, white, red, green},
		{"flip both", true, true, white, blue, green, red},
	}
	for _, c := range cases {
		pix := drawClipped(t, spriteW, spriteH, func(r *Renderer2D) {
			q, _ := spriteAtlas(r)
			r.DrawSprite(Sprite{Region: q, W: 40, H: 40, FlipX: c.fx, FlipY: c.fy}, 10, 10)
		})
		got := [4][3]int{spx(pix, 20, 20), spx(pix, 40, 20), spx(pix, 20, 40), spx(pix, 40, 40)}
		want := [4][3]int{c.tl, c.tr, c.bl, c.br}
		for i := range got {
			if !near3(got[i], want[i], 8) {
				t.Errorf("%s: quadrant %d = %v, want %v", c.name, i, got[i], want[i])
			}
		}
		// Nothing outside the box.
		if !near3(spx(pix, 5, 5), black, 2) || !near3(spx(pix, 55, 55), black, 2) {
			t.Errorf("%s: drew outside its box", c.name)
		}
	}
}

// The pivot is the point placed at the draw position; a rotation turns
// about it.
func TestSpritePivotAndRotation(t *testing.T) {
	pix := drawClipped(t, spriteW, spriteH, func(r *Renderer2D) {
		q, _ := spriteAtlas(r)
		// Centre pivot at (50,50): the box spans 30..70.
		r.DrawSprite(Sprite{Region: q, W: 40, H: 40, Pivot: [2]float32{0.5, 0.5}}, 50, 50)
	})
	for _, p := range []struct {
		x, y int
		want [3]int
	}{{40, 40, red}, {60, 40, green}, {40, 60, blue}, {60, 60, white}, {25, 50, black}, {75, 50, black}} {
		if got := spx(pix, p.x, p.y); !near3(got, p.want, 8) {
			t.Errorf("centre pivot: (%d,%d) = %v, want %v", p.x, p.y, got, p.want)
		}
	}
	// Bottom-centre pivot: the sprite stands on the point.
	pix = drawClipped(t, spriteW, spriteH, func(r *Renderer2D) {
		q, _ := spriteAtlas(r)
		r.DrawSprite(Sprite{Region: q, W: 40, H: 40, Pivot: [2]float32{0.5, 1}}, 50, 90)
	})
	if !near3(spx(pix, 40, 60), red, 8) || !near3(spx(pix, 60, 85), white, 8) || !near3(spx(pix, 50, 95), black, 2) {
		t.Errorf("bottom pivot: %v %v %v", spx(pix, 40, 60), spx(pix, 60, 85), spx(pix, 50, 95))
	}
	// A quarter turn clockwise about the centre: the red top-left
	// quadrant moves to the top-right.
	pix = drawClipped(t, spriteW, spriteH, func(r *Renderer2D) {
		q, _ := spriteAtlas(r)
		r.DrawSprite(Sprite{Region: q, W: 40, H: 40, Pivot: [2]float32{0.5, 0.5}, Rot: math.Pi / 2}, 50, 50)
	})
	for _, p := range []struct {
		x, y int
		want [3]int
	}{{60, 40, red}, {60, 60, green}, {40, 40, blue}, {40, 60, white}} {
		if got := spx(pix, p.x, p.y); !near3(got, p.want, 8) {
			t.Errorf("rotated: (%d,%d) = %v, want %v", p.x, p.y, got, p.want)
		}
	}
	// DrawSpriteAt places the pivot at a transform's origin.
	pix = drawClipped(t, spriteW, spriteH, func(r *Renderer2D) {
		q, _ := spriteAtlas(r)
		r.DrawSpriteAt(Sprite{Region: q, W: 40, H: 40, Pivot: [2]float32{0.5, 0.5}}, Translate2(50, 50))
	})
	if !near3(spx(pix, 40, 40), red, 8) || !near3(spx(pix, 60, 60), white, 8) {
		t.Errorf("DrawSpriteAt: %v %v", spx(pix, 40, 40), spx(pix, 60, 60))
	}
}

// Tint multiplies; transparent sprites blend in draw order.
func TestSpriteTintAndAlphaOrder(t *testing.T) {
	pix := drawClipped(t, spriteW, spriteH, func(r *Renderer2D) {
		q, _ := spriteAtlas(r)
		r.DrawSprite(Sprite{Region: q, W: 40, H: 40, Tint: RGBA{1, 0.5, 0.25, 1}}, 10, 10)
	})
	if got := spx(pix, 40, 40); !near3(got, [3]int{255, 128, 64}, 6) {
		t.Errorf("tinted white = %v, want (255,128,64)", got)
	}
	if got := spx(pix, 20, 20); !near3(got, red, 6) {
		t.Errorf("tinted red = %v, want red", got)
	}
	// Half-transparent red, then half-transparent green over black: the
	// one drawn last dominates. Reversed order gives the reverse mix.
	order := func(first, second RGBA) [3]int {
		pix := drawClipped(t, spriteW, spriteH, func(r *Renderer2D) {
			_, g := spriteAtlas(r)
			r.DrawSprite(Sprite{Region: g, W: 40, H: 40, Tint: first}, 10, 10)
			r.DrawSprite(Sprite{Region: g, W: 40, H: 40, Tint: second}, 30, 30) // overlaps 30..50
		})
		return spx(pix, 40, 40)
	}
	redThenGreen := order(RGBA{1, 0, 0, 1}, RGBA{0, 1, 0, 1})
	greenThenRed := order(RGBA{0, 1, 0, 1}, RGBA{1, 0, 0, 1})
	if !near3(redThenGreen, [3]int{64, 128, 0}, 8) || !near3(greenThenRed, [3]int{128, 64, 0}, 8) {
		t.Fatalf("overlap: red then green %v (want ~64,128,0), green then red %v (want ~128,64,0)", redThenGreen, greenThenRed)
	}
}

func TestAtlasRegions(t *testing.T) {
	a := NewAtlas(nil, 16, 16)
	if _, err := a.Add("a", 0, 0, 8, 8); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][4]int{{12, 0, 8, 8}, {0, 0, 0, 4}, {-1, 0, 4, 4}} {
		if _, err := a.Add("x", bad[0], bad[1], bad[2], bad[3]); err == nil {
			t.Errorf("region %v accepted", bad)
		}
	}
	if _, err := a.Add("a", 8, 8, 8, 8); err == nil {
		t.Error("a duplicate name was accepted")
	}
	if r, ok := a.Region("a"); !ok || r.W != 8 {
		t.Errorf("Region(a) = %+v %v", r, ok)
	}
}

// A region between two others samples only itself at both edges, flipped
// or not: the half-texel inset keeps linear filtering inside the region
// (review G2-02 r1).
func TestSpriteRegionIsolatedAtBothEdges(t *testing.T) {
	for _, flip := range []bool{false, true} {
		pix := drawClipped(t, spriteW, spriteH, func(r *Renderer2D) {
			// green | red red | blue
			img := r.NewImage(4, 1, []byte{0, 255, 0, 255, 255, 0, 0, 255, 255, 0, 0, 255, 0, 0, 255, 255})
			a := NewAtlas(img, 4, 1)
			region, err := a.Add("red", 1, 0, 2, 1)
			if err != nil {
				t.Fatal(err)
			}
			r.DrawSprite(Sprite{Region: region, W: 80, H: 40, FlipX: flip}, 10, 10)
		})
		for _, x := range []int{11, 50, 88} {
			if got := spx(pix, x, 30); !near3(got, red, 3) {
				t.Errorf("flip %v: x=%d sampled %v, want red only", flip, x, got)
			}
		}
	}
}
