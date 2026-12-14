package render

// Volumetric clouds, for Post: a layer of cloud between two altitudes,
// marched along each pixel's view ray (wgsl.CloudVolume) and lit by the
// Atmosphere's sun and sky.
//
//	noise   — once per device: two noise volumes and a weather map, built
//	          on the GPU (a compute shader writes the volumes).
//	march   — each frame, one texel in every 2×2 block of a half-resolution
//	          target: a sixteenth of the picture's pixels.
//	resolve — the half-resolution cloud: this frame's texels, and the rest
//	          from the frames before, carried to where the camera's move
//	          puts them and held to what this frame's texels allow.
//	combine — Post's own (post_atmos.go) lays it over the sky and over
//	          whatever stands beyond the layer's near edge, with depth as
//	          the guide.
//
// Everything is built on first use: a Post that draws no clouds pays for a
// uniform buffer and nothing else.

import (
	"fmt"
	"math"
	"sync"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/wgsl"
)

// Clouds is a layer of volumetric cloud in the Atmosphere's sky. The zero
// value is off. It is lit by Atmosphere.Sun from SunDir, by the sky's
// colours from above and by the sunlit ground from below.
type Clouds struct {
	// Coverage is how much of the sky has cloud: 0 none (off), 0.5 a
	// scattered sky, 1 overcast.
	Coverage float32
	// Kind is what the clouds are: 0 a thin stratus sheet low in the
	// layer, 0.5 stratocumulus, 1 cumulus filling it.
	Kind float32
	// Base and Top are the layer's altitudes over Ground, in world units
	// (metres): 0 = 1500 and Base + 2500. Ground is the world's y at sea
	// level.
	Base, Top, Ground float32
	// Shadow is how dark the clouds' shadows on the ground are (0 = 0.85,
	// the rest being light the cloud passes on; negative = no shadows, for
	// a look whose sun is already the light under a deck). A Renderer3D
	// drawn through View3D takes them; see Post.CloudShadow.
	Shadow float32
	// Density is the extinction per metre of full cloud (0 = 0.04): higher
	// makes clouds more opaque and their bases darker.
	Density float32
	// Detail is how deeply the fine noise erodes the clouds' edges
	// (0 = 0.35; negative = smooth edges).
	Detail float32
	// Scale stretches every feature (0 = 1): 2 makes clouds twice as wide.
	Scale float32
	// Wind is the clouds' velocity over the ground along x and z, in
	// metres a second, and Time the seconds it has blown for: the layer
	// has moved Wind × Time, and its detail has billowed for that long.
	Wind [2]float32
	Time float32
	// Brightness scales the sunlight the clouds scatter (0 = 1).
	Brightness float32
	// Visibility is the distance (metres) over which clouds fade into the
	// horizon's colour (0 = 60 km), and MaxDistance how far they are drawn
	// at all (0 = 150 km).
	Visibility, MaxDistance float32
	// Steps is the most samples along a view ray (0 = 96, up to 256) and
	// LightSteps the samples toward the sun at each lit one (0 = 6, up to
	// 8): the cost of the pass is about their product.
	Steps, LightSteps int
	// Resolution divides the picture's size to give the cloud target's:
	// 0 or 2 = half (soft at the clouds' edges, cheap), 1 = full (crisp;
	// about four times the cost). Either way a quarter of the target's
	// texels are marched each frame.
	Resolution int
	// PlanetRadius curves the layer (0 = the Earth's, 6 371 km).
	PlanetRadius float32
}

// cloudUniforms mirrors wgsl.CloudGeom's CloudU.
type cloudUniforms struct {
	PrevVP core.Mat4
	Eye    core.Vec4
	Layer  core.Vec4
	SunDir core.Vec4
	Sun    core.Vec4
	AmbTop core.Vec4
	AmbBot core.Vec4
	Scale  core.Vec4
	Wind   core.Vec4
	March  core.Vec4
	Size   core.Vec4
	Misc   core.Vec4
	Shadow core.Vec4
}

// CloudShadowMap is the clouds' shadow on the ground, for a renderer to
// dim its sunlight by: a square map seen from above, each texel what is
// left of the sunlight at that place on the ground. A zero View means
// there is none.
type CloudShadowMap struct {
	View     *gpu.TextureView // r: the sunlight left, 0…1 (not owned)
	Origin   [2]float32       // the world x and z of the map's corner (uv 0, 0)
	Size     float32          // its side, in metres
	Strength float32          // how dark a full shadow is, 0…1
	Sun      core.Vec3        // toward the sun
	Ground   float32          // the world's y the map is drawn for
	// Serial changes each time the map's texels are redrawn (Post redraws
	// them every fourth frame), so a renderer that keeps a copy makes it
	// again only then. 0: not counted, and copied at every SetCloudShadow.
	Serial uint64
}

// cloudShadowSize is the shadow map's side in texels and cloudShadowSpan
// its side in metres: 31 m a texel, finer than a cloud's edge is sharp.
const (
	cloudShadowSize = 512
	cloudShadowSpan = 16000
)

// CloudShadow is the clouds' shadow on the ground as the last frame drew
// it (the clouds are drawn after the scene, so the scene reads the frame
// before's). View3D hands it to its Renderer3D; a renderer of your own
// takes it with SetCloudShadow.
func (p *Post) CloudShadow() CloudShadowMap {
	if !p.cloudsOn() {
		return CloudShadowMap{}
	}
	return p.cloud.shadowMap
}

// postClouds is Post's cloud state.
type postClouds struct {
	uni                *gpu.Buffer
	noise              *cloudNoise // the device's (not owned)
	plMarch, plResolve *gpu.RenderPipeline
	err                error      // building the passes failed: clouds stay off
	march              postTex    // a quarter of the cloud target's texels
	hist               [2]postTex // the cloud target, this frame's and the last's
	bgMarch            *gpu.BindGroup
	bgResolve          [2]*gpu.BindGroup // into hist[k], reading hist[1-k]
	bgCombine          [2]*gpu.BindGroup // Post's combine, reading hist[k]
	plShadow           *gpu.RenderPipeline
	shadow             [2]postTex // the ground shadow map, and the one before its last move
	shadowAt           int        // which of them is drawn
	shadowSerial       uint64     // how many times the map was redrawn (CloudShadowMap.Serial); never reset
	bgShadow           *gpu.BindGroup
	shadowMap          CloudShadowMap
	prevVP             core.Mat4
	div                int  // the picture's size over the cloud target's
	last               int  // the Post frame clouds were last drawn in
	have               bool // hist holds that frame's clouds
	n                  int  // cloud frames drawn
}

// cloudsOn says whether this frame draws clouds.
func (p *Post) cloudsOn() bool {
	return p.Atmosphere.Clouds.Coverage > 0 && p.Projection[0] != 0 && p.cloud.err == nil
}

// CloudsError is why the clouds are not drawn, when building their passes
// failed (nil otherwise).
func (p *Post) CloudsError() error { return p.cloud.err }

// cloudInit makes what the combine binds whether or not there are clouds.
func (p *Post) cloudInit() {
	if p.cloud.uni == nil {
		p.cloud.uni = p.device.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, int(unsafe.Sizeof(cloudUniforms{})))
		p.queue.WriteBuffer(p.cloud.uni, 0, make([]byte, unsafe.Sizeof(cloudUniforms{})))
	}
}

// cloudPipelines makes what the clouds need at any size, on the first
// frame with clouds or before (Post.Warm): the noise (a compute pass over
// two volumes, and the weather map), the three passes and the ground
// shadow's maps. False: it cannot be made (CloudsError).
func (p *Post) cloudPipelines() bool {
	c := &p.cloud
	if c.err != nil {
		return false
	}
	if c.noise != nil && c.plMarch != nil && c.plShadow != nil {
		return true
	}
	p.cloudInit()
	hdr := gpu.FormatRGBA16Float
	if c.noise == nil {
		if c.noise, c.err = cloudNoiseFor(p.device, p.queue); c.err != nil {
			return false
		}
	}
	if c.plMarch == nil {
		if c.plMarch, c.err = postPipeline(p.device, "post-cloud-march", postCommonWGSL+postCloudMarchWGSL, "fs", hdr); c.err != nil {
			c.err = fmt.Errorf("render: post clouds: %w", c.err)
			return false
		}
		if c.plResolve, c.err = postPipeline(p.device, "post-cloud-resolve", postCommonWGSL+postCloudResolveWGSL, "fs", hdr); c.err != nil {
			c.err = fmt.Errorf("render: post clouds: %w", c.err)
			return false
		}
	}
	if c.plShadow == nil {
		if c.plShadow, c.err = postPipeline(p.device, "post-cloud-shadow", postCommonWGSL+postCloudShadowWGSL, "fs", gpu.FormatRGBA8Unorm); c.err != nil {
			c.err = fmt.Errorf("render: post clouds: %w", c.err)
			return false
		}
		for i := range c.shadow {
			t := p.device.CreateTexture2D(cloudShadowSize, cloudShadowSize, gpu.FormatRGBA8Unorm, gpu.TextureRenderAttachment|gpu.TextureBinding)
			c.shadow[i] = postTex{tex: t, view: t.CreateView(), w: cloudShadowSize, h: cloudShadowSize}
		}
		l := c.plShadow.BindGroupLayout(0)
		c.bgShadow = p.device.CreateBindGroup(l,
			gpu.BindGroupEntry{Binding: 0, Buffer: c.uni},
			gpu.BindGroupEntry{Binding: 1, TextureView: c.noise.shapeView},
			gpu.BindGroupEntry{Binding: 3, TextureView: c.noise.weatherView},
			gpu.BindGroupEntry{Binding: 4, Sampler: c.noise.samp})
		l.Release()
	}
	return true
}

// cloudBuild makes the noise, the pipelines and the targets, on the first
// frame with clouds and after a resize.
func (p *Post) cloudBuild() bool {
	c := &p.cloud
	if !p.cloudPipelines() {
		return false
	}
	hdr := gpu.FormatRGBA16Float
	div := 2
	if _, _, full := p.Atmosphere.cloudCost(); full {
		div = 1
	}
	if c.hist[0].tex != nil && c.div == div {
		return true
	}
	p.cloudReleaseTargets()
	c.div = div
	d := p.device
	tex := func(w, h int) postTex {
		t := d.CreateTexture2D(w, h, hdr, gpu.TextureRenderAttachment|gpu.TextureBinding)
		return postTex{tex: t, view: t.CreateView(), w: w, h: h}
	}
	cw, ch := max(p.w/div, 1), max(p.h/div, 1)
	c.hist[0], c.hist[1] = tex(cw, ch), tex(cw, ch)
	c.march = tex((cw+1)/2, (ch+1)/2)
	c.have = false
	group := func(pl *gpu.RenderPipeline, entries ...gpu.BindGroupEntry) *gpu.BindGroup {
		l := pl.BindGroupLayout(0)
		defer l.Release()
		return d.CreateBindGroup(l, entries...)
	}
	c.bgMarch = group(c.plMarch,
		gpu.BindGroupEntry{Binding: 0, TextureView: p.depthView},
		gpu.BindGroupEntry{Binding: 1, Buffer: p.atmosUni},
		gpu.BindGroupEntry{Binding: 2, Buffer: c.uni},
		gpu.BindGroupEntry{Binding: 3, TextureView: c.noise.shapeView},
		gpu.BindGroupEntry{Binding: 4, TextureView: c.noise.detailView},
		gpu.BindGroupEntry{Binding: 5, TextureView: c.noise.weatherView},
		gpu.BindGroupEntry{Binding: 6, Sampler: c.noise.samp})
	for k := 0; k < 2; k++ {
		c.bgResolve[k] = group(c.plResolve,
			gpu.BindGroupEntry{Binding: 0, TextureView: p.depthView},
			gpu.BindGroupEntry{Binding: 1, Buffer: p.atmosUni},
			gpu.BindGroupEntry{Binding: 2, Buffer: c.uni},
			gpu.BindGroupEntry{Binding: 3, TextureView: c.march.view},
			gpu.BindGroupEntry{Binding: 4, TextureView: c.hist[1-k].view},
			gpu.BindGroupEntry{Binding: 5, Sampler: p.linear})
	}
	return true
}

// cloudRender marches and resolves this frame's clouds and returns the
// combine's bind group that reads them (nil: no clouds this frame). The
// atmosphere's uniforms must already be written: the passes read the
// camera from them.
func (p *Post) cloudRender(enc *gpu.CommandEncoder) *gpu.BindGroup {
	if !p.cloudsOn() || p.scene == nil || p.atmosPipeline() == nil || !p.cloudBuild() {
		p.cloud.shadowMap = CloudShadowMap{}
		return nil
	}
	c := &p.cloud
	a := p.Atmosphere
	s := a.Clouds
	inv, ok := p.View.Inverse()
	if !ok {
		c.shadowMap = CloudShadowMap{}
		return nil
	}
	k := c.n & 1
	def := func(v, d float32) float32 {
		if v > 0 {
			return v
		}
		return d
	}
	base := def(s.Base, 1500)
	top := s.Top
	if top <= base {
		top = base + 2500
	}
	scale := def(s.Scale, 1)
	detail := float32(0.35)
	if s.Detail > 0 {
		detail = min(s.Detail, 1)
	} else if s.Detail < 0 {
		detail = 0
	}
	steps, light, _ := a.cloudCost()
	var u cloudUniforms
	u.PrevVP = c.prevVP
	u.Eye = core.V4(inv[12], inv[13], inv[14], inv[13]-s.Ground)
	u.Layer = core.V4(base, top, def(s.PlanetRadius, 6371000), def(s.Density, 0.04))
	sd := a.SunDir.Normalize().Scale(-1)
	// 0.52: with the five octaves of cl_march, a thick cloud seen from the
	// sun's side then sends back about 0.85 of what a white wall would.
	u.SunDir = core.V4(sd.X, sd.Y, sd.Z, 0.52*def(s.Brightness, 1))
	u.Sun = core.V4(a.Sun[0], a.Sun[1], a.Sun[2], 0)
	// The sky's light on a cloud is the dome's average; the ground's is
	// what it reflects of the sun (less under more cloud) and of the sky.
	sunUp := max(sd.Y, 0) * (1 - 0.6*min(s.Coverage, 1))
	var ambTop, ambBot [3]float32
	for i := 0; i < 3; i++ {
		sky := 0.5 * (a.Zenith[i] + a.Horizon[i])
		if !a.Sky {
			sky = a.Ambient[i]
		}
		ambTop[i] = sky
		ambBot[i] = 0.2*(a.Sun[i]*sunUp+sky) + 0.25*sky
	}
	u.AmbTop = core.V4(ambTop[0], ambTop[1], ambTop[2], min(s.Coverage, 1))
	u.AmbBot = core.V4(ambBot[0], ambBot[1], ambBot[2], min(max(s.Kind, 0), 1))
	u.Scale = core.V4(5000*scale, 700*scale, 30000*scale, detail)
	// The noise repeats, so the wind's carry may wrap at a common multiple
	// of the repeats (the weather map is read at three sizes, ×1, ×3.3 and
	// ×0.1925, the shape and detail at 5000 and 700; 0.1925 because it
	// divides the wrap where 0.19 did not, and the clouds jumped when the
	// carry wrapped): it stays small enough for 32-bit floats however long
	// the wind blows.
	wrap := float64(30000*scale) * 3.3 * 70
	wx := wrapf(float64(s.Wind[0])*float64(s.Time), wrap)
	wz := wrapf(float64(s.Wind[1])*float64(s.Time), wrap)
	u.Wind = core.V4(-float32(wx), 0, -float32(wz), def(s.Visibility, 60000))
	u.March = core.V4(float32(min(steps, 256)), float32(min(light, 8)), def(s.MaxDistance, 150000), float32(c.n%1024))
	off := [4][2]float32{{0, 0}, {1, 1}, {1, 0}, {0, 1}}[c.n&3]
	u.Size = core.V4(float32(c.hist[0].w), float32(c.hist[0].h), off[0], off[1])
	have := float32(0)
	if c.have && c.last == p.frame-1 {
		have = 1
	}
	// The detail rises through the shape as time passes: clouds billow.
	rise := wrapf(float64(s.Time)*2.5, float64(700*scale))
	u.Misc = core.V4(have, s.Ground, 40*scale, float32(rise))
	// The ground shadow: redrawn every fourth frame (the wind moves a cloud
	// well under a texel in that time). The map stays where it is until
	// the eye is a quarter of its span from its middle, then moves to a
	// second texture: a renderer still holding the old map and its place
	// for a frame reads them together.
	strength := float32(0.85)
	if s.Shadow > 0 {
		strength = min(s.Shadow, 1)
	} else if s.Shadow < 0 {
		strength = 0
	}
	drawShadow := false
	if strength == 0 || sd.Y <= 0.02 {
		c.shadowMap = CloudShadowMap{}
	} else {
		m := c.shadowMap
		far := float32(cloudShadowSpan) / 4
		if m.View == nil || abs32(inv[12]-m.Origin[0]-cloudShadowSpan/2) > far || abs32(inv[14]-m.Origin[1]-cloudShadowSpan/2) > far {
			texel := float64(cloudShadowSpan) / cloudShadowSize
			ox := float32(math.Floor(float64(inv[12])/texel)*texel - cloudShadowSpan/2)
			oz := float32(math.Floor(float64(inv[14])/texel)*texel - cloudShadowSpan/2)
			c.shadowAt ^= 1
			c.shadowMap = CloudShadowMap{View: c.shadow[c.shadowAt].view, Origin: [2]float32{ox, oz}, Size: cloudShadowSpan}
			drawShadow = true
		} else if c.n%4 == 0 {
			drawShadow = true
		}
		if drawShadow {
			c.shadowSerial++
		}
		c.shadowMap.Serial = c.shadowSerial
		c.shadowMap.Strength, c.shadowMap.Sun, c.shadowMap.Ground = strength, sd, s.Ground
		u.Shadow = core.V4(c.shadowMap.Origin[0], c.shadowMap.Origin[1], cloudShadowSpan, 0)
	}
	p.queue.WriteBuffer(c.uni, 0, unsafe.Slice((*byte)(unsafe.Pointer(&u)), unsafe.Sizeof(u)))

	pass := func(view *gpu.TextureView, pl *gpu.RenderPipeline, bg *gpu.BindGroup) {
		rp := enc.BeginRenderPass(view, gpu.Color{A: 1})
		rp.SetPipeline(pl)
		rp.SetBindGroup(0, bg)
		rp.Draw(3, 1, 0, 0)
		rp.End()
	}
	if drawShadow {
		pass(c.shadow[c.shadowAt].view, c.plShadow, c.bgShadow)
	}
	pass(c.march.view, c.plMarch, c.bgMarch)
	pass(c.hist[k].view, c.plResolve, c.bgResolve[k])
	c.prevVP = p.Projection.Mul(p.View)
	c.last, c.have = p.frame, true
	c.n++
	if c.bgCombine[k] == nil {
		c.bgCombine[k] = p.atmosCombineGroup(c.hist[k].view)
	}
	return c.bgCombine[k]
}

// wrapf is v modulo m, in 0…m.
func wrapf(v, m float64) float64 {
	if m <= 0 {
		return 0
	}
	v -= m * float64(int64(v/m))
	if v < 0 {
		v += m
	}
	return v
}

// cloudReleaseCombine drops the combine's groups (the atmosphere's bindings
// changed).
func (p *Post) cloudReleaseCombine() {
	for i, g := range p.cloud.bgCombine {
		if g != nil {
			g.Release()
			p.cloud.bgCombine[i] = nil
		}
	}
}

func (p *Post) cloudReleaseTargets() {
	c := &p.cloud
	p.cloudReleaseCombine()
	for _, g := range []**gpu.BindGroup{&c.bgMarch, &c.bgResolve[0], &c.bgResolve[1]} {
		if *g != nil {
			(*g).Release()
			*g = nil
		}
	}
	c.march.release()
	c.hist[0].release()
	c.hist[1].release()
	c.have = false
}

func (p *Post) cloudRelease() {
	c := &p.cloud
	p.cloudReleaseTargets()
	for _, pl := range []**gpu.RenderPipeline{&c.plMarch, &c.plResolve, &c.plShadow} {
		if *pl != nil {
			(*pl).Release()
			*pl = nil
		}
	}
	if c.bgShadow != nil {
		c.bgShadow.Release()
		c.bgShadow = nil
	}
	c.shadow[0].release()
	c.shadow[1].release()
	c.shadowMap = CloudShadowMap{}
	if c.uni != nil {
		c.uni.Release()
		c.uni = nil
	}
	c.noise = nil
}

// ---- the noise ---------------------------------------------------------

// cloudNoise is a device's cloud noise: built once, shared by its Posts,
// released with the device.
type cloudNoise struct {
	shape, detail, weather             *gpu.Texture
	shapeView, detailView, weatherView *gpu.TextureView
	samp                               *gpu.Sampler
}

const (
	cloudShapeSize   = 128
	cloudDetailSize  = 64
	cloudWeatherSize = 512
)

var cloudNoises struct {
	sync.Mutex
	m map[*gpu.Device]*cloudNoise
}

// cloudNoiseFor is device's cloud noise, built on first use.
func cloudNoiseFor(device *gpu.Device, queue *gpu.Queue) (*cloudNoise, error) {
	cloudNoises.Lock()
	defer cloudNoises.Unlock()
	if n, ok := cloudNoises.m[device]; ok {
		return n, nil
	}
	n := &cloudNoise{}
	fail := func(err error) (*cloudNoise, error) {
		n.release()
		return nil, fmt.Errorf("render: cloud noise: %w", err)
	}
	// The volumes: a compute shader writes them a slab of four slices at a
	// time, each slab its own submission (one long dispatch can outlast a
	// driver's patience on a slow GPU).
	mod, err := device.CreateShaderModuleWGSL("cloud-noise", wgsl.CloudNoise+cloudNoiseWGSL)
	if err != nil {
		return fail(err)
	}
	defer mod.Release()
	pl, err := device.CreateComputePipeline(mod, "main")
	if err != nil {
		return fail(err)
	}
	defer pl.Release()
	uni := device.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, 16)
	defer uni.Release()
	volume := func(size int, kind float32) (*gpu.Texture, *gpu.TextureView) {
		t := device.CreateTexture3D(size, size, size, gpu.FormatRGBA8Unorm, gpu.TextureStorageBinding|gpu.TextureBinding)
		v := t.CreateView3D()
		lay := pl.BindGroupLayout(0)
		bg := device.CreateBindGroup(lay,
			gpu.BindGroupEntry{Binding: 0, TextureView: v},
			gpu.BindGroupEntry{Binding: 1, Buffer: uni})
		lay.Release()
		for z := 0; z < size; z += 4 {
			queue.WriteBuffer(uni, 0, floatBytes([]float32{float32(z), float32(size), kind, 0}))
			enc := device.CreateCommandEncoder()
			cp := enc.BeginComputePass()
			cp.SetPipeline(pl)
			cp.SetBindGroup(0, bg)
			cp.Dispatch(size/4, size/4, 1)
			cp.End()
			queue.Submit(enc.Finish())
		}
		bg.Release()
		return t, v
	}
	n.shape, n.shapeView = volume(cloudShapeSize, 0)
	n.detail, n.detailView = volume(cloudDetailSize, 1)

	// The weather map: one fullscreen pass.
	wpl, err := postPipeline(device, "cloud-weather", postCommonWGSL+wgsl.CloudNoise+cloudWeatherWGSL, "fs", gpu.FormatRGBA8Unorm)
	if err != nil {
		return fail(err)
	}
	defer wpl.Release()
	n.weather = device.CreateTexture2D(cloudWeatherSize, cloudWeatherSize, gpu.FormatRGBA8Unorm, gpu.TextureRenderAttachment|gpu.TextureBinding)
	n.weatherView = n.weather.CreateView()
	enc := device.CreateCommandEncoder()
	rp := enc.BeginRenderPass(n.weatherView, gpu.Color{})
	rp.SetPipeline(wpl)
	rp.Draw(3, 1, 0, 0)
	rp.End()
	queue.Submit(enc.Finish())
	n.samp = device.CreateSamplerRepeat(true)

	if cloudNoises.m == nil {
		cloudNoises.m = map[*gpu.Device]*cloudNoise{}
	}
	cloudNoises.m[device] = n
	device.OnRelease(func() {
		cloudNoises.Lock()
		defer cloudNoises.Unlock()
		if n := cloudNoises.m[device]; n != nil {
			n.release()
			delete(cloudNoises.m, device)
		}
	})
	return n, nil
}

func (n *cloudNoise) release() {
	for _, v := range []**gpu.TextureView{&n.shapeView, &n.detailView, &n.weatherView} {
		if *v != nil {
			(*v).Release()
			*v = nil
		}
	}
	for _, t := range []**gpu.Texture{&n.shape, &n.detail, &n.weather} {
		if *t != nil {
			(*t).Release()
			*t = nil
		}
	}
	if n.samp != nil {
		n.samp.Release()
		n.samp = nil
	}
}

// ---- shaders -----------------------------------------------------------

// cloudNoiseWGSL writes a slab of a noise volume. The shape volume: r
// billowed Perlin noise lifted by Worley noise (round lumps with creased
// seams), gba Worley noise at three sizes. The detail volume: rgb Worley
// noise at three sizes.
const cloudNoiseWGSL = `
struct NoiseU { p : vec4f }; // x the slab's first slice, y the volume's size, z 0 shape / 1 detail
@group(0) @binding(0) var dst : texture_storage_3d<rgba8unorm, write>;
@group(0) @binding(1) var<uniform> N : NoiseU;
@compute @workgroup_size(4, 4, 4)
fn main(@builtin(global_invocation_id) id : vec3u) {
    let c = vec3u(id.x, id.y, id.z + u32(N.p.x));
    let size = u32(N.p.y);
    if (c.x >= size || c.y >= size || c.z >= size) { return; }
    let p = (vec3f(c) + 0.5) / N.p.y;
    var v = vec4f(0.0);
    if (N.p.z < 0.5) {
        let billow = abs(cn_perlin_fbm(p, 4.0, 6) * 2.0 - 1.0);
        let g = cn_worley_fbm(p, 4.0);
        v = vec4f(g + billow * (1.0 - g), g, cn_worley_fbm(p, 8.0), cn_worley_fbm(p, 16.0));
    } else {
        v = vec4f(cn_worley_fbm(p, 2.0), cn_worley_fbm(p, 4.0), cn_worley_fbm(p, 8.0), 1.0);
    }
    textureStore(dst, c, v);
}
`

// cloudWeatherWGSL draws the weather map: r and g two fields of cover, b
// the kind's variation, each stretched to use the whole range.
const cloudWeatherWGSL = `
fn stretch(v : f32) -> f32 { return clamp((v - 0.5) * 2.4 + 0.5, 0.0, 1.0); }
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    let r = stretch(cn_perlin_fbm(vec3f(in.uv, 0.37), 4.0, 5));
    let g = stretch(cn_perlin_fbm(vec3f(in.uv, 0.81), 4.0, 5));
    let b = stretch(cn_perlin_fbm(vec3f(in.uv, 0.55), 2.0, 3));
    return vec4f(r, g, b, 1.0);
}
`

// postCloudShadowWGSL draws the ground shadow map: each texel a place on
// the ground, its value the sunlight left there.
const postCloudShadowWGSL = `
@group(0) @binding(0) var<uniform> CL : CloudU;
@group(0) @binding(1) var cl_shape : texture_3d<f32>;
@group(0) @binding(2) var cl_detail : texture_3d<f32>;
@group(0) @binding(3) var cl_weather : texture_2d<f32>;
@group(0) @binding(4) var cl_samp : sampler;
` + wgsl.Light + wgsl.CloudGeom + wgsl.CloudVolume + `
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    let t = cl_ground_light(CL.shadow.xy + in.uv * CL.shadow.z);
    return vec4f(t, t, t, 1.0);
}
`

// postCloudMarchWGSL marches one texel of each 2×2 block of the cloud
// target. Output: rgb the cloud's light toward the eye, with the air in
// front of it; a what is left of the light behind.
const postCloudMarchWGSL = `
@group(0) @binding(0) var depth : texture_depth_2d;
@group(0) @binding(1) var<uniform> A : AtmU;
@group(0) @binding(2) var<uniform> CL : CloudU;
@group(0) @binding(3) var cl_shape : texture_3d<f32>;
@group(0) @binding(4) var cl_detail : texture_3d<f32>;
@group(0) @binding(5) var cl_weather : texture_2d<f32>;
@group(0) @binding(6) var cl_samp : sampler;
` + postAtmosCommonWGSL + wgsl.CloudGeom + wgsl.CloudVolume + `
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    let c = vec2i(in.pos.xy) * 2 + vec2i(CL.size.zw); // the cloud target's texel
    let uv = (vec2f(c) + 0.5) / CL.size.xy;
    let vr = view_ray(uv);
    let rd = world_dir(vr);
    let dims = vec2i(textureDimensions(depth));
    let d = textureLoad(depth, clamp(vec2i(uv * vec2f(dims)), vec2i(0), dims - 1), 0);
    var tmax = 1e9;
    if (d < 0.99999) { tmax = view_dist(d) * length(vr); }
    let jit = fract(ign(vec2f(c)) + CL.march.w * 0.61803399);
    let o = cl_march(A.cam.xyz, rd, tmax, jit);
    // The air between: far cloud fades into the horizon's colour.
    let vis = exp(-cl_dist / CL.wind.w);
    return vec4f(o.rgb * vis + horizon_color(rd) * (1.0 - o.a) * (1.0 - vis), o.a);
}
`

// postCloudResolveWGSL builds the cloud target: the texel marched this
// frame, blended into its history; the others from the history alone,
// found where the camera's move puts it and held to the range of this
// frame's texels round it (so cloud that has moved or changed does not
// trail).
const postCloudResolveWGSL = `
@group(0) @binding(0) var depth : texture_depth_2d;
@group(0) @binding(1) var<uniform> A : AtmU;
@group(0) @binding(2) var<uniform> CL : CloudU;
@group(0) @binding(3) var cur : texture_2d<f32>;
@group(0) @binding(4) var hist : texture_2d<f32>;
@group(0) @binding(5) var lin : sampler;
` + postAtmosCommonWGSL + wgsl.CloudGeom + `
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    let c = vec2i(in.pos.xy);
    let off = vec2i(CL.size.zw);
    let mdims = vec2i(textureDimensions(cur));
    let fresh = (c.x & 1) == off.x && (c.y & 1) == off.y;
    // This frame's estimate: the texel itself, or its neighbours' blend.
    let cur_uv = (vec2f(c - off) * 0.5 + 0.5) / vec2f(mdims);
    var now = textureSampleLevel(cur, lin, cur_uv, 0.0);
    if (fresh) { now = textureLoad(cur, min(c / 2, mdims - 1), 0); }
    if (CL.misc.x < 0.5) { return now; }
    // Where this texel's cloud was a frame ago: a point on its ray at the
    // layer's near edge (or what stands in the layer, when nearer).
    let uv = (vec2f(c) + 0.5) / CL.size.xy;
    let vr = view_ray(uv);
    let rd = world_dir(vr);
    let seg = cl_segment(rd.y);
    var dist = 100000.0;
    if (seg.hit) { dist = max(seg.t0, 1500.0); }
    let dims = vec2i(textureDimensions(depth));
    let d = textureLoad(depth, clamp(vec2i(uv * vec2f(dims)), vec2i(0), dims - 1), 0);
    if (d < 0.99999) {
        let zs = view_dist(d) * length(vr);
        if (zs > seg.t0) { dist = min(dist, zs); }
    }
    let pc = CL.prev_vp * vec4f(A.cam.xyz + rd * dist, 1.0);
    if (pc.w <= 0.0) { return now; }
    let puv = pc.xy / pc.w * vec2f(0.5, -0.5) + 0.5;
    if (puv.x < 0.0 || puv.y < 0.0 || puv.x > 1.0 || puv.y > 1.0) { return now; }
    var h = textureSampleLevel(hist, lin, puv, 0.0);
    let mc = (c - off + vec2i(1)) / 2;
    var lo = vec4f(1e9);
    var hi = vec4f(-1e9);
    for (var k = 0; k < 9; k++) {
        let q = clamp(mc + vec2i(k % 3, k / 3) - 1, vec2i(0), mdims - 1);
        let v = textureLoad(cur, q, 0);
        lo = min(lo, v);
        hi = max(hi, v);
    }
    let pad = (hi - lo) * 0.25 + 0.01;
    h = clamp(h, lo - pad, hi + pad);
    return mix(h, now, select(0.06, 0.4, fresh));
}
`

// postCloudCombineWGSL is the combine's share (post_atmos.go splices it
// in): the cloud laid over col. A pixel whose surface is nearer than the
// layer shows no cloud; any other takes the four cloud texels round it,
// weighted by how like its own their depths are.
const postCloudCombineWGSL = `
fn cloud_over(col : vec3f, c : vec2i, d : f32, is_sky : bool) -> vec3f {
    let dims = vec2f(textureDimensions(depth));
    let uv = (vec2f(c) + 0.5) / dims;
    let vr = view_ray(uv);
    let seg = cl_segment(world_dir(vr).y);
    var zs = 1e7;
    if (!is_sky) { zs = min(view_dist(d) * length(vr), 1e7); }
    if (!seg.hit || zs <= seg.t0) { return col; }
    let cdims = vec2i(textureDimensions(cloud));
    let hp = uv * vec2f(cdims) - 0.5;
    let base = vec2i(floor(hp));
    let f = fract(hp);
    let g0 = log2(zs);
    var acc = vec4f(0.0);
    var ws = 0.0;
    for (var k = 0; k < 4; k++) {
        let o = vec2i(k & 1, k >> 1);
        let q = clamp(base + o, vec2i(0), cdims - 1);
        let quv = (vec2f(q) + 0.5) / vec2f(cdims);
        let qd = textureLoad(depth, clamp(vec2i(quv * dims), vec2i(0), vec2i(dims) - 1), 0);
        // A texel whose surface is nearer than the layer was marched as
        // open sky.
        var qz = 1e7;
        if (qd < 0.99999) {
            let qr = view_ray(quv);
            let z = view_dist(qd) * length(qr);
            if (z > cl_segment(world_dir(qr).y).t0) { qz = min(z, 1e7); }
        }
        var w = select(1.0 - f.x, f.x, o.x == 1) * select(1.0 - f.y, f.y, o.y == 1);
        w = max(w / (0.05 + abs(log2(qz) - g0)), 1e-5);
        acc += textureLoad(cloud, q, 0) * w;
        ws += w;
    }
    let cv = acc / ws;
    return col * cv.a + cv.rgb;
}
`
