//go:build !js

package render

import (
	"testing"

	"github.com/chewxy/math32"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// Every instance is picked through the renderer too, from DrawInstanced's
// own records (TestPickInstance builds them by hand).
func TestPickInstanceDrawn(t *testing.T) {
	matLibPath = wgpuLib(t)
	device, queue := matDevice()
	if device == nil {
		t.Skip("no headless device")
	}
	r, err := New3D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("New3D: %v", err)
	}
	defer r.Release()
	cam := core.V3(0, 0, -10)
	vp := core.Mat4Perspective(math32.Pi/3, 1, 0.1, 100).Mul(core.Mat4LookAt(cam, core.V3(0, 0, 0), core.V3(0, 1, 0)))
	r.Begin(vp, core.V3(-0.35, -1, -0.4), cam)
	var models []core.Mat4
	for i := 0; i < 5; i++ {
		models = append(models, core.Mat4Translate(core.V3(float32(i)*3-6, 0, 0)))
	}
	r.SetPickTag(8)
	r.DrawMaterial(r.CubeMesh(), core.Mat4Translate(core.V3(0, 5, 0)), nil)
	r.SetPickTag(9)
	r.DrawInstanced(r.CubeMesh(), models, nil)
	lo, hi := r.CubeMesh().Bounds()
	hit, ok := r.Pick(core.V3(0, 0, -10), core.V3(0, 0, 1))
	if !ok || hit.Instance != 2 || hit.Tag != 9 || hit.Index != 1 {
		t.Fatalf("third instance: %+v %v, want instance 2 of tag 9 at index 1", hit, ok)
	}
	if want := 10 + lo.Z; math32.Abs(hit.T-want) > 1e-4 {
		t.Fatalf("third instance: T %v, want %v", hit.T, want)
	}
	if hit, ok := r.Pick(core.V3(6, 0, -10), core.V3(0, 0, 1)); !ok || hit.Instance != 4 {
		t.Fatalf("fifth instance: %+v %v", hit, ok)
	}
	if hit, ok := r.Pick(core.V3(0, 5, -10), core.V3(0, 0, 1)); !ok || hit.Instance != 0 || hit.Tag != 8 || hit.Index != 0 {
		t.Fatalf("the single draw: %+v %v", hit, ok)
	}
	if _, ok := r.Pick(core.V3((hi.X+3+lo.X)/2, 0, -10), core.V3(0, 0, 1)); ok && hi.X < 1.5 {
		t.Fatal("a ray between two instances hit")
	}
}

// A skinned model is picked where its pose puts it. The bar's upper half,
// turned a quarter about its joint, lies along -x at the joint's height:
// a ray there hits now and found nothing in the bind pose, and a ray where
// the upper half stood finds nothing.
func TestPickSkinnedPose(t *testing.T) {
	down := core.V3(0, 0, -1)
	arm := core.V3(-0.7, 1, 4) // onto the turned upper half
	was := core.V3(0, 1.8, 4)  // onto the upper half as bound
	for _, c := range []struct {
		name     string
		gpu      bool
		instance bool
		fade     float32
	}{
		{"gpu", true, false, 1},
		{"gpu material path", true, false, 0.5},
		{"gpu instance", true, true, 1},
		{"cpu", false, false, 1},
		{"cpu instance", false, true, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			matLibPath = wgpuLib(t)
			device, queue := matDevice()
			if device == nil {
				t.Skip("no headless device")
			}
			defer swapGPUSkinning(c.gpu)()
			r, err := New3D(device, queue, gpu.FormatRGBA8Unorm)
			if err != nil {
				t.Fatalf("New3D: %v", err)
			}
			defer r.Release()
			base, err := r.BuildModel(skinnedBarDoc())
			if err != nil {
				t.Fatalf("BuildModel: %v", err)
			}
			defer base.Release()
			model := base
			if c.instance {
				model = base.Instance(r)
				defer model.Release()
			}
			cam := core.V3(0, 1.2, 4)
			vp := core.Mat4Perspective(math32.Pi/3, 1, 0.1, 100).Mul(core.Mat4LookAt(cam, core.V3(0, 1, 0), core.V3(0, 1, 0)))
			frame := func(angle float32) {
				bend(model, angle)
				r.Begin(vp, core.V3(-0.35, -1, -0.4), cam)
				r.SetPickTag(5)
				if c.fade < 1 {
					model.DrawFaded(r, core.Mat4Identity(), c.fade)
				} else {
					model.Draw(r, core.Mat4Identity())
				}
				if c.instance {
					// The base beside it, in the pose it was built in.
					r.SetPickTag(6)
					base.Draw(r, core.Mat4Translate(core.V3(5, 0, 0)))
				}
			}

			frame(0)
			if c.gpu != model.gpuSkin {
				t.Fatalf("gpuSkin = %v, want %v", model.gpuSkin, c.gpu)
			}
			if hit, ok := r.Pick(arm, down); ok {
				t.Fatalf("bind pose: the ray beside the bar hit %+v", hit)
			}
			if hit, ok := r.Pick(was, down); !ok || hit.Tag != 5 || math32.Abs(hit.T-3.75) > 1e-3 {
				t.Fatalf("bind pose: the ray onto the upper half: %+v %v, want T 3.75", hit, ok)
			}

			frame(math32.Pi / 2)
			hit, ok := r.Pick(arm, down)
			if !ok || hit.Tag != 5 || math32.Abs(hit.T-3.75) > 1e-3 {
				t.Fatalf("posed: the ray onto the turned arm: %+v %v, want T 3.75", hit, ok)
			}
			if math32.Abs(hit.Point.X+0.7) > 1e-3 || math32.Abs(hit.Point.Z-0.25) > 1e-3 {
				t.Fatalf("posed: hit at %v, want (-0.7, 1, 0.25)", hit.Point)
			}
			if hit, ok := r.Pick(was, down); ok {
				t.Fatalf("posed: the ray where the upper half stood hit %+v", hit)
			}
			// The lower half has not moved.
			if hit, ok := r.Pick(core.V3(0, 0.3, 4), down); !ok || math32.Abs(hit.T-3.75) > 1e-3 {
				t.Fatalf("posed: the lower half: %+v %v", hit, ok)
			}
			if c.instance {
				// Two poses of one mesh in one frame: each where it is drawn.
				if hit, ok := r.Pick(was.Add(core.V3(5, 0, 0)), down); !ok || hit.Tag != 6 {
					t.Fatalf("the base in its bind pose beside the instance: %+v %v", hit, ok)
				}
				if hit, ok := r.Pick(arm.Add(core.V3(5, 0, 0)), down); ok {
					t.Fatalf("the base has no arm there: %+v", hit)
				}
			}
			// Posed again after the frame was queued: the pick is still of
			// what the frame drew.
			if c.gpu {
				bend(model, 0)
				model.applyPose(r, 1, 0)
				if _, ok := r.Pick(arm, down); !ok {
					t.Fatal("the pick followed a pose the frame did not draw")
				}
			}
		})
	}
}
