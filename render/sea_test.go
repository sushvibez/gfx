//go:build !js

package render

import (
	"math"
	"testing"
)

// The significant height is the one asked for, and At is the surface that the
// waves' own displacement makes.
func TestSeaAt(t *testing.T) {
	s := &Sea{Height: 3, Heading: 0.7, Choppy: 0.8, DriftX: 40, DriftZ: -7}
	sum, n := 0.0, 0.0
	for i := range 60 {
		for j := range 60 {
			y, nrm := s.At(float32(i)*17.3, float32(j)*13.1, 5)
			sum += float64(y * y)
			n++
			if l := nrm.Length(); math.Abs(float64(l-1)) > 1e-3 || nrm.Y < 0.5 {
				t.Fatalf("normal %v", nrm)
			}
		}
	}
	if hs := 4 * math.Sqrt(sum/n); hs < 2.4 || hs > 3.6 {
		t.Errorf("significant height %.2f, want about 3", hs)
	}
	for _, p := range [][2]float32{{0, 0}, {31, -12}, {-200, 85}} {
		d, _, _ := s.sum(p[0], p[1], 9)
		y, _ := s.At(p[0]+d.X-s.DriftX, p[1]+d.Z-s.DriftZ, 9)
		if math.Abs(float64(y-d.Y)) > 0.05 {
			t.Errorf("the water from %v is at %.3f, At says %.3f", p, d.Y, y)
		}
	}
}

func TestSeaGrid(t *testing.T) {
	v, idx := SeaGrid(5000, 1.5, 200)
	lo, hi := v[0].Pos, v[len(v)-1].Pos
	if lo.X > -4999 || hi.X < 4999 || lo.Z > -4999 || hi.Z < 4999 {
		t.Errorf("from %v to %v", lo, hi)
	}
	mid := v[len(v)/2]
	if mid.Pos.Length() > 0.01 || mid.U < 1.4 || mid.U > 1.6 {
		t.Errorf("in the middle at %v the lines are %v apart", mid.Pos, mid.U)
	}
	for i := 0; i < len(idx); i += 3 {
		a, b, c := v[idx[i]].Pos, v[idx[i+1]].Pos, v[idx[i+2]].Pos
		if b.Sub(a).Cross(c.Sub(a)).Y <= 0 {
			t.Fatal("a triangle faces down")
		}
	}
}

// Drawn, the surface is where At says: a wave's crest hides what stands
// behind it. And a hull's inside is dry.
func TestSeaDrawn(t *testing.T) {
	blue := RGBA{R: 0.05, G: 0.1, B: 0.9, A: 1}
	shot := func(sea *Sea) []byte {
		return floorScene(t, &Material{Color: blue, Roughness: 0.6, Sea: sea}, func(fs *FrameSettings) {
			fs.Ambient, fs.Time, fs.SkyReflection = RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, 3, 1
		})
	}
	calm, rough := shot(&Sea{Height: 0.001}), shot(&Sea{Height: 1, Length: 3, Choppy: 0.5})
	diff := 0
	for i := range calm {
		if d := int(calm[i]) - int(rough[i]); d > 20 || d < -20 {
			diff++
		}
	}
	if diff < len(calm)/50 {
		t.Errorf("waves changed %d of %d bytes", diff, len(calm))
	}
	dry := shot(&Sea{Height: 0.001, HullLength: 1000, HullBeam: 1000})
	same := 0
	for i := 0; i < len(dry); i += 4 {
		if dry[i+2] > 60 && dry[i+2] > dry[i]+30 {
			same++
		}
	}
	if same > 0 {
		t.Errorf("%d pixels of water inside the hull", same)
	}
	// A cut takes away one side, or a strip of either.
	wet := func(half, wide float32) (n int) {
		px := shot(&Sea{Height: 0.001, CutHalf: half, CutWide: wide})
		for i := 0; i < len(px); i += 4 {
			if px[i+2] > 60 && px[i+2] > px[i]+30 {
				n++
			}
		}
		return n
	}
	all, side, near, far := wet(0, 0), wet(1000, 0), wet(1000, 0.5), wet(1000, -0.5)
	if !(all > near && near > side && all > far) {
		t.Errorf("water pixels: %d uncut, %d with a strip cut, %d on the other side, %d with a side cut", all, near, far, side)
	}
	if both := wet(1000, 1000); both != side {
		t.Errorf("a strip as wide as the sea leaves %d, the whole side %d", both, side)
	}
}
