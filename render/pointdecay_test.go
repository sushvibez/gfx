package render

import "testing"

// PointLight.Decay reaches the GPU block in Params.w; zero (the default)
// keeps the renderer's own falloff.
func TestPointLightDecayPacked(t *testing.T) {
	r := &Renderer3D{}
	r.points = []PointLight{{Range: 5}, {Range: 5, Decay: 1}, {Range: 5, Decay: -2}}
	var b lightBlock
	if n := r.packLights(&b); n != 3 {
		t.Fatalf("packed %d lights", n)
	}
	for i, want := range []float32{0, 1, 0} {
		if got := b.Items[i].Params.W; got != want {
			t.Errorf("light %d: Params.W = %v, want %v", i, got, want)
		}
	}
}
