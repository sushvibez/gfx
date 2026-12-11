//go:build !js

package render

import (
	"bufio"
	"crypto/sha256"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// The material path's pictures, held byte for byte across a change that
// must not move a pixel (issue 148 stage B was the first: the per-instance
// record split from the material constants). The hashes are of one
// machine's rasteriser and are not committed; the scenes are:
//
//	GFX_IDENTITY_WRITE=/path/before.txt go test ./render -run TestMaterialIdentity   # on the old tree
//	GFX_IDENTITY_CHECK=/path/before.txt go test ./render -run TestMaterialIdentity   # on the new one
//
// Without either the scenes are still drawn, twice each, and the test
// holds that a scene's second frame is its first (nothing in a frame's
// records is left over from the one before).

// identityRig is what a scene draws with.
type identityRig struct {
	t      *testing.T
	r      *Renderer3D
	ground *Mesh
	check  *Image3D // an 8x8 checker with a mip chain
	holes  *Image3D // a checker whose dark squares are holes
	bump   *Image3D // a normal map
	arm    *Image3D
	keep   []interface{ Release() }
}

func (g *identityRig) mat(m *Material) *Material {
	g.keep = append(g.keep, m)
	return m
}

// identityScene is one picture: settings, lights, and the draws.
type identityScene struct {
	name  string
	fs    func(fs *FrameSettings)
	spots []SpotLight
	draw  func(g *identityRig) func(r *Renderer3D) // builds what it needs once, returns the frame's draws
}

func identityScenes() []identityScene {
	at := func(x, y, z float32) core.Mat4 { return core.Mat4Translate(core.V3(x, y, z)) }
	white := RGBA{R: 1, G: 1, B: 1, A: 1}
	return []identityScene{
		{name: "plain", draw: func(g *identityRig) func(r *Renderer3D) {
			floor := g.mat(&Material{Albedo: g.check, UVScale: 12, Roughness: 0.8})
			red := g.mat(&Material{Color: RGBA{R: 0.8, G: 0.2, B: 0.1, A: 1}, Roughness: 0.5, Metallic: 0.2, Emission: 0.1})
			return func(r *Renderer3D) {
				r.DrawMaterial(g.ground, core.Mat4Identity(), floor)
				r.DrawMaterial(r.CubeMesh(), at(-1.5, 0.5, -2), red)
				r.DrawMaterial(r.SphereMesh(), at(1.5, 0.8, -3).Mul(core.Mat4RotateY(0.6)).Mul(core.Mat4Scale(core.V3(1.2, 0.7, 1))), nil)
			}
		}},
		{name: "maps", draw: func(g *identityRig) func(r *Renderer3D) {
			m := g.mat(&Material{Albedo: g.check, Normal: g.bump, ARM: g.arm, Emissive: g.check, Emission: 0.3,
				UVScale: 6, Roughness: 1, Metallic: 1, NormalScale: 1.5, AntiTile: true, Macro: 0.4, MacroScale: 0.3})
			rough := g.mat(&Material{Albedo: g.check, RoughnessMap: g.arm, RoughnessChannel: 1, UVScale: 2, DoubleSided: true, SunSpecular: 2, GlowSky: 0.5})
			return func(r *Renderer3D) {
				r.DrawMaterial(g.ground, core.Mat4Identity(), m)
				r.DrawMaterial(g.ground, at(0, 1, -6).Mul(core.Mat4RotateX(1.2)).Mul(core.Mat4Scale(core.V3(0.1, 1, 0.1))), rough)
			}
		}},
		{name: "mask", draw: func(g *identityRig) func(r *Renderer3D) {
			floor := g.mat(&Material{Color: RGBA{R: 0.7, G: 0.7, B: 0.7, A: 1}, Roughness: 0.9})
			leaf := g.mat(&Material{Albedo: g.holes, UVScale: 3, AlphaCutoff: 0.5, DoubleSided: true, Canopy: 0.6, CanopyTransmit: 0.3})
			tri := g.mat(&Material{Albedo: g.holes, UVScale: 2, Triplanar: true, AlphaCutoff: 0.4, Color: RGBA{R: 0.4, G: 0.8, B: 0.3, A: 1}})
			return func(r *Renderer3D) {
				r.DrawMaterial(g.ground, core.Mat4Identity(), floor)
				r.DrawMaterial(g.ground, at(-1.5, 2, -3).Mul(core.Mat4Scale(core.V3(0.08, 1, 0.08))), leaf)
				r.DrawInstanced(r.CubeMesh(), []core.Mat4{at(1, 0.5, -2), at(2.5, 1.5, -4), at(0, 2.5, -5)}, tri)
			}
		}},
		{name: "blend", draw: func(g *identityRig) func(r *Renderer3D) {
			floor := g.mat(&Material{Albedo: g.check, UVScale: 12, Roughness: 0.8})
			glass := g.mat(&Material{Color: RGBA{R: 0.2, G: 0.5, B: 0.9, A: 1}, Alpha: 0.5, Roughness: 0.2})
			smoke := g.mat(&Material{Color: RGBA{R: 0.9, G: 0.4, B: 0.2, A: 0.6}, Alpha: 0.7, DoubleSided: true, Unlit: true})
			return func(r *Renderer3D) {
				r.DrawMaterial(r.CubeMesh(), at(0.3, 0.6, -1), glass)
				r.DrawMaterial(g.ground, core.Mat4Identity(), floor)
				r.DrawMaterial(r.SphereMesh(), at(-0.4, 0.8, -3), smoke)
				r.DrawInstanced(r.CubeMesh(), []core.Mat4{at(1.5, 0.5, -5), at(-2, 0.5, 0)}, glass)
			}
		}},
		{name: "splat-triplanar", draw: func(g *identityRig) func(r *Renderer3D) {
			hill := g.mat(&Material{Albedo: g.check, UVScale: 8, Roughness: 0.8,
				Splat: &SplatLayer{Albedo: g.check, Normal: g.bump, Color: RGBA{R: 1, G: 0.3, B: 0.2, A: 1}, Roughness: 0.7}})
			rock := g.mat(&Material{Albedo: g.check, Normal: g.bump, UVScale: 0.7, Triplanar: true, AntiTile: true, AntiTileRotation: 0.5, Roughness: 0.9})
			return func(r *Renderer3D) {
				r.DrawMaterial(g.ground, core.Mat4RotateX(0.9), hill)
				r.DrawMaterial(g.ground, core.Mat4Identity(), hill)
				r.DrawMaterial(r.SphereMesh(), at(0, 1, -2).Mul(core.Mat4Scale(core.V3(2, 2, 2))), rock)
			}
		}},
		{name: "uv-transform", draw: func(g *identityRig) func(r *Renderer3D) {
			c, s := float32(math.Cos(0.5)), float32(math.Sin(0.5))
			turned := g.mat(&Material{Albedo: g.check, Normal: g.bump, UVTransform: [6]float32{3 * c, 3 * s, -3 * s, 3 * c, 0.25, 0.1}, Roughness: 0.6})
			plain := g.mat(&Material{Albedo: g.check, UVScale: 3, Roughness: 0.6})
			return func(r *Renderer3D) {
				r.DrawMaterial(g.ground, at(-4, 0, 0).Mul(core.Mat4Scale(core.V3(0.2, 1, 0.5))), turned)
				r.DrawMaterial(g.ground, at(4, 0, 0).Mul(core.Mat4Scale(core.V3(0.2, 1, 0.5))), plain)
			}
		}},
		{name: "sea", fs: func(fs *FrameSettings) {
			fs.Ambient, fs.Time, fs.SkyReflection, fs.Wetness = RGBA{R: 0.5, G: 0.5, B: 0.5, A: 1}, 3, 1, 0.5
		}, spots: []SpotLight{{Pos: core.V3(0, 6, -2), Dir: core.V3(0, -1, 0), Color: white, Energy: 80, Range: 20, Angle: 0.8, Shadow: true}},
			draw: func(g *identityRig) func(r *Renderer3D) {
				sea := g.mat(&Material{Color: RGBA{R: 0.05, G: 0.1, B: 0.5, A: 1}, Roughness: 0.4,
					Sea: &Sea{Height: 0.6, Length: 3, Choppy: 0.5, Heading: 0.4, Foam: 0.5}})
				box := g.mat(&Material{Color: RGBA{R: 0.8, G: 0.7, B: 0.2, A: 1}, Roughness: 0.7})
				shore := g.mat(&Material{Albedo: g.check, UVScale: 4, Roughness: 0.9})
				return func(r *Renderer3D) {
					// The sea first and last: the depth passes leave it out
					// wherever it stands in the order.
					r.DrawMaterial(g.ground, at(0, 0.2, 0), sea)
					r.DrawMaterial(g.ground, at(0, -1, -20).Mul(core.Mat4RotateX(-0.3)), shore)
					r.DrawInstanced(r.CubeMesh(), []core.Mat4{at(-1, 1.5, -2), at(1.5, 2.5, -4)}, box)
					r.DrawMaterial(g.ground, at(0, 0.1, -45), sea)
				}
			}},
		{name: "instanced-materials", draw: func(g *identityRig) func(r *Renderer3D) {
			var mats []*Material
			for i := 0; i < 5; i++ {
				f := float32(i) / 4
				mats = append(mats, g.mat(&Material{Color: RGBA{R: 0.9 * f, G: 0.5, B: 1 - 0.8*f, A: 1}, Roughness: 0.3 + 0.5*f, Metallic: f}))
			}
			mats[3].Albedo, mats[3].UVScale = g.check, 2
			groups := make([][]core.Mat4, len(mats))
			for i := 0; i < 400; i++ {
				m := at(float32(i%20)-9.5, 0.3+0.2*float32(i%3), -float32(i/20)).Mul(core.Mat4RotateY(float32(i) * 0.37)).Mul(core.Mat4Scale(core.V3(0.5, 0.6, 0.5)))
				groups[i%len(mats)] = append(groups[i%len(mats)], m)
			}
			floor := g.mat(&Material{Albedo: g.check, UVScale: 12, Roughness: 0.8})
			changing := g.mat(&Material{Roughness: 0.5})
			return func(r *Renderer3D) {
				r.DrawMaterial(g.ground, core.Mat4Identity(), floor)
				for i, m := range mats {
					r.DrawInstanced(r.CubeMesh(), groups[i], m)
				}
				// One material, changed between its draws.
				for i := 0; i < 6; i++ {
					changing.Color = RGBA{R: float32(i%2) * 0.9, G: float32(i%3) * 0.4, B: 0.3, A: 1}
					r.DrawMaterial(r.SphereMesh(), at(float32(i)*1.2-3, 2.2, -2), changing)
				}
			}
		}},
		{name: "spots-sun-sky", fs: func(fs *FrameSettings) { fs.Wetness, fs.Rain = 0.6, 0.3 }, spots: []SpotLight{
			{Pos: core.V3(-3, 6, -2), Dir: core.V3(0.2, -1, 0), Color: white, Energy: 80, Range: 20, Angle: 0.7, Shadow: true},
			{Pos: core.V3(3, 5, -4), Dir: core.V3(-0.2, -1, 0.1), Color: RGBA{R: 1, G: 0.6, B: 0.3, A: 1}, Energy: 60, Range: 20, Angle: 0.6, Shadow: true},
			{Pos: core.V3(0, 4, 2), Dir: core.V3(0, -1, -0.5), Color: white, Energy: 30, Range: 12, Angle: 0.5},
		}, draw: func(g *identityRig) func(r *Renderer3D) {
			floor := g.mat(&Material{Albedo: g.check, UVScale: 12, Roughness: 0.8})
			leaf := g.mat(&Material{Albedo: g.holes, UVScale: 3, AlphaCutoff: 0.5, DoubleSided: true})
			grey := g.mat(&Material{Color: RGBA{R: 0.6, G: 0.6, B: 0.6, A: 1}, Roughness: 0.6})
			return func(r *Renderer3D) {
				r.SetPointLights([]PointLight{{Pos: core.V3(0, 1.5, 0), Color: RGBA{R: 0.3, G: 0.9, B: 0.4, A: 1}, Energy: 10, Range: 6}})
				r.DrawMaterial(g.ground, core.Mat4Identity(), floor)
				r.DrawInstanced(r.CubeMesh(), []core.Mat4{at(-3, 1.5, -2), at(3, 1, -4), at(0, 0.5, -1), at(60, 0.5, 60)}, grey)
				r.DrawMaterial(g.ground, at(2, 2.5, -3).Mul(core.Mat4Scale(core.V3(0.06, 1, 0.06))), leaf)
				r.DrawMaterial(r.SphereMesh(), at(-1, 1, -4), grey)
			}
		}},
		{name: "skinned-hdr", fs: func(fs *FrameSettings) { fs.Tonemap = TonemapHDR },
			draw: func(g *identityRig) func(r *Renderer3D) {
				floor := g.mat(&Material{Color: RGBA{R: 0.3, G: 0.3, B: 0.3, A: 1}, Roughness: 0.9})
				a, b := g.model(skinnedBarDoc()), g.model(skinnedBarDoc())
				bend(a, 0.9)
				bend(b, -0.5)
				return func(r *Renderer3D) {
					r.DrawMaterial(g.ground, core.Mat4Identity(), floor)
					// Under an HDR camera a model is drawn by the material
					// pipelines: GPU-skinned, with its shadow.
					a.Draw(r, at(-1, 0, -2))
					b.Draw(r, at(1, 0, -3))
					a.Draw(r, at(2.5, 0, -1).Mul(core.Mat4RotateY(1)))
				}
			}},
		{name: "skinned-faded", draw: func(g *identityRig) func(r *Renderer3D) {
			floor := g.mat(&Material{Albedo: g.check, UVScale: 12, Roughness: 0.8})
			a := g.model(skinnedBarDoc())
			bend(a, 0.7)
			return func(r *Renderer3D) {
				r.DrawMaterial(g.ground, core.Mat4Identity(), floor)
				a.Draw(r, at(-1.5, 0, -2))
				a.DrawFaded(r, at(0, 0, -2), 0.5)
				a.DrawFaded(r, at(1.5, 0, -2), 0.25)
			}
		}},
	}
}

// model builds a model the rig releases.
func (g *identityRig) model(doc *gltf.Document) *Model {
	g.t.Helper()
	m, err := g.r.BuildModel(doc)
	if err != nil {
		g.t.Fatalf("BuildModel: %v", err)
	}
	g.keep = append(g.keep, m)
	return m
}

// identityFrames draws a scene's frame twice on a renderer of its own and
// returns both pictures.
func identityFrames(t *testing.T, sc identityScene) [2][]byte {
	t.Helper()
	matLibPath = wgpuLib(t)
	device, queue := matDevice()
	if device == nil {
		t.Skip("no headless device")
	}
	const W, H = 200, 200
	target, view, dview, release := drawTargets(device, W, H)
	defer release()
	r, err := New3D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatalf("New3D: %v", err)
	}
	defer r.Release()
	g := &identityRig{t: t, r: r}
	defer func() {
		for _, k := range g.keep {
			k.Release()
		}
	}()
	const n = 8
	check, holes, bump, arm := make([]byte, n*n*4), make([]byte, n*n*4), make([]byte, n*n*4), make([]byte, n*n*4)
	for y := range n {
		for x := range n {
			i := (y*n + x) * 4
			dark := (x/2+y/2)%2 == 0
			v, a := byte(230), byte(255)
			if dark {
				v, a = 60, 0
			}
			copy(check[i:], []byte{v, v, v, 255})
			copy(holes[i:], []byte{v, 200, v, a})
			copy(bump[i:], []byte{byte(128 + 40*(x%2)), byte(128 - 30*(y%2)), 230, 255})
			copy(arm[i:], []byte{byte(255 - 20*x), byte(60 + 20*y), byte(30 * x), 255})
		}
	}
	g.check, g.holes = r.NewImage3DMipmapped(n, n, check), r.NewImage3DMipmapped(n, n, holes)
	g.bump, g.arm = r.NewImage3DMipmapped(n, n, bump), r.NewImage3DMipmapped(n, n, arm)
	g.ground = groundQuad(r)
	g.keep = append(g.keep, g.check, g.holes, g.bump, g.arm, g.ground)

	fs := DefaultFrameSettings()
	if sc.fs != nil {
		sc.fs(&fs)
	}
	r.SetFrameSettings(fs)
	draw := sc.draw(g)
	cam := core.V3(0, 2.6, 6)
	vp := core.Mat4Perspective(math.Pi/3, 1, 0.1, 200).Mul(core.Mat4LookAt(cam, core.V3(0, 0, -4), core.V3(0, 1, 0)))
	var out [2][]byte
	for f := range out {
		r.SetShadowArea(core.V3(0, 0, -4), 14)
		r.SetSpotLights(sc.spots)
		r.SetPointLights(nil)
		r.Begin(vp, core.V3(-0.35, -1, -0.4), cam)
		draw(r)
		enc := device.CreateCommandEncoder()
		if err := r.Render(enc, view, dview, gpu.Color{R: 0.1, G: 0.1, B: 0.1, A: 1}); err != nil {
			t.Fatalf("Render: %v", err)
		}
		queue.Submit(enc.Finish())
		if out[f], err = device.ReadTexture(queue, target, W, H); err != nil {
			t.Fatalf("ReadTexture: %v", err)
		}
	}
	return out
}

func TestMaterialIdentity(t *testing.T) {
	writeTo, checkAt := os.Getenv("GFX_IDENTITY_WRITE"), os.Getenv("GFX_IDENTITY_CHECK")
	want := map[string]string{}
	if checkAt != "" {
		f, err := os.Open(checkAt)
		if err != nil {
			t.Fatal(err)
		}
		for s := bufio.NewScanner(f); s.Scan(); {
			if name, hash, ok := strings.Cut(s.Text(), " "); ok {
				want[name] = hash
			}
		}
		f.Close()
	}
	var written strings.Builder
	before := gpu.ErrorCount()
	for _, sc := range identityScenes() {
		frames := identityFrames(t, sc)
		lit := 0
		for i := 0; i < len(frames[0]); i += 4 {
			if int(frames[0][i])+int(frames[0][i+1])+int(frames[0][i+2]) > 120 {
				lit++
			}
		}
		if lit < len(frames[0])/4/10 {
			t.Errorf("%s: %d of %d pixels lit: the scene is not drawn", sc.name, lit, len(frames[0])/4)
		}
		if n := diffBytes(frames[0], frames[1]); n != 0 {
			t.Errorf("%s: the second frame differs from the first in %d bytes", sc.name, n)
		}
		name := sc.name
		if !GPUSkinning {
			name += "/cpu-skin"
		}
		hash := fmt.Sprintf("%x", sha256.Sum256(frames[0]))
		fmt.Fprintf(&written, "%s %s\n", name, hash)
		if checkAt != "" {
			switch w, ok := want[name]; {
			case !ok:
				t.Errorf("%s: no hash in %s", name, checkAt)
			case w != hash:
				t.Errorf("%s: the picture changed: %s, was %s", name, hash, w)
			}
		}
	}
	if n := gpu.ErrorCount() - before; n != 0 {
		t.Errorf("%d GPU validation errors", n)
	}
	if writeTo != "" {
		if err := os.WriteFile(writeTo, []byte(written.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("%d scenes\n%s", len(identityScenes()), written.String())
}
