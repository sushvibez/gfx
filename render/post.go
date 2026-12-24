package render

// Post is the camera after the 3D renderer: the scene is rendered in high
// dynamic range (linear radiance in an rgba16float target) and Post turns
// it into the displayed image the way a film camera would —
//
//	scene (HDR) → air and sky → temporal anti-aliasing → motion blur →
//	bloom (a 13-tap downsample chain with firefly suppression, tent
//	upsampled back) → auto exposure (the scene's
//	log-average luminance, eased over time) → tone curve (ACES pulled
//	toward AgX) → grade (split tone, S-curve, lifted blacks, saturation)
//	→ vignette and chromatic aberration → FXAA, sharpen and film grain.
//
// It is opt-in: a Renderer3D built for FormatRGBA16Float with
// FrameSettings.Tonemap = TonemapHDR writes radiance, Post displays it.
// Everything is a fullscreen WGSL pass, the same on wgpu-native and in the
// browser.
//
//	r3, _ := render.New3D(dev, queue, gpu.FormatRGBA16Float)
//	post, _ := render.NewPost(dev, queue, surfaceFormat)
//	post.Resize(w, h)
//	r3.Render(enc, post.SceneView(), post.DepthView(), clear) // HDR
//	post.Render(enc, surfaceView)                             // display
//
// A View3D does both steps itself when its Post field is set.

import (
	"fmt"
	"math"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/wgsl"
)

// TonemapHDR is the FrameSettings.Tonemap mode for rendering into Post:
// no tone curve, no clamp, no gamma — linear radiance out.
const TonemapHDR = 3

// PostSettings is the look. DefaultPostSettings is a neutral film look;
// the zero value is not meant to be used.
type PostSettings struct {
	// Exposure scales radiance before the tone curve (1 = as rendered).
	Exposure float32
	// AutoExposure (0…1) blends in eye adaptation: exposure follows the
	// scene's average luminance toward Key, within MinExposure…MaxExposure
	// (multipliers of Exposure), eased at AdaptRate per frame (0…1).
	AutoExposure, Key        float32
	MinExposure, MaxExposure float32
	AdaptRate                float32
	// Bloom (0…1) is how much of the blurred image replaces the sharp one
	// (an energy-conserving mix, so it glows without brightening).
	// BloomSpread (0…1) weights the wide mips against the tight ones.
	Bloom, BloomSpread float32
	// AgX (0…1) pulls the ACES tone curve toward AgX: 0 is punchy with
	// burning saturated highlights, 1 rolls highlights off to white.
	AgX float32
	// The grade, in display-linear: ShadowTint and HighlightTint multiply
	// the dark and bright ends (split toning), Contrast (0…1) mixes in an
	// S-curve, Lift is added to black, Saturation scales chroma (1 = as is).
	ShadowTint, HighlightTint [3]float32
	Contrast                  float32
	Lift                      [3]float32
	Saturation                float32
	// AO (0…1) is ambient occlusion's strength: corners, crevices and the
	// ground under things darken (0 skips the passes). AORadius is how far,
	// in world units, a surface looks for occluders. It needs the camera:
	// set Post.Projection each frame.
	AO, AORadius float32
	// Vignette (0…1) darkens the corners; ChromaticAberration is the
	// red/blue split at the corner, in UV units (0.002 is subtle).
	Vignette, ChromaticAberration float32
	// FXAA smooths edges after the tone curve; Sharpen (0…1) restores
	// some crispness; Grain is the film grain's amplitude (0.02 is fine).
	FXAA    bool
	Sharpen float32
	Grain   float32
	// The lens. All three work from what is brighter than white after
	// exposure (lamps, the sun, glints), so a dull picture shows none of
	// them, and a light that goes behind something loses its flare with it.
	// LensFlare (0…1) is the ghosts a bright light throws across the frame
	// through the lens's centre, and the halo round it; LensStreak (0…1) the
	// horizontal streak of an anamorphic lens; LensDirt (0…1) the dust and
	// smears on the front element that light up where a bright light falls
	// on them.
	LensFlare, LensStreak, LensDirt float32
	// Temporal (0…0.97; 0 is off) is how much of each pixel is its own
	// history: the lit picture averaged over the frames before, reprojected
	// as the camera moves (post_temporal.go). 0.9 is about twenty frames.
	// It takes the grain out of terms sampled with a few rays or taps a
	// pixel, provided they change their noise each frame
	// (FrameSettings.Temporal). It needs the camera: Post.Projection and
	// Post.View.
	Temporal float32
	// MotionBlur is the camera's motion blur (post_motion.go): 0 is off, 1
	// a shutter open 1/190 s (never more than half the frame), so the
	// streak is the camera's motion over that time, at most 1.8% of the
	// screen. It needs Post.View and Post.Projection every frame, and
	// DeltaTime for the right length at frame rates other than 60.
	MotionBlur float32
	// TAA is temporal anti-aliasing (post_taa.go): the scene renderer
	// jitters its projection by Post.Jitter each frame (View3D does it for a
	// Renderer3D) and Post blends each frame into a history that follows
	// the camera, so edges and sub-pixel detail (needles, wires, fences)
	// settle to a supersampled look instead of crawling. It needs
	// Post.View and Post.Projection (unjittered) every frame; FXAA is
	// skipped while it is on.
	TAA bool
	// TAAMovers is for scenes where things move by themselves in ways the
	// renderer is not told of: what TAA remembers is always held to what
	// is there now, so they leave no trail. Without it detail thinner than
	// a pixel is steadier, and only the places the renderer knows to move
	// are held so: the skinned models it draws and what Renderer3D.Mover
	// names (Post.UseShadow connects the two; View3D calls it).
	TAAMovers bool
}

// DefaultPostSettings is a gentle filmic look: mild bloom, eye
// adaptation, teal shadows against warm highlights, a soft vignette.
func DefaultPostSettings() PostSettings {
	return PostSettings{
		Exposure: 1, AutoExposure: 1, Key: 0.16, MinExposure: 0.35, MaxExposure: 4, AdaptRate: 0.04,
		Bloom: 0.07, BloomSpread: 0.6,
		AgX:        0.35,
		ShadowTint: [3]float32{0.86, 1.0, 1.10}, HighlightTint: [3]float32{1.06, 1.0, 0.92},
		Contrast: 0.2, Lift: [3]float32{0.004, 0.006, 0.008}, Saturation: 1.05,
		AO: 0.75, AORadius: 1.4,
		Vignette: 0.25, ChromaticAberration: 0.0012,
		FXAA: true, Sharpen: 0.15, Grain: 0.018,
	}
}

// postBloomMips caps the bloom chain; the smallest mip is at least 4 px.
const postBloomMips = 6

// postNoSkip makes Render run every pass, also those whose effect is off:
// the tests compare the picture with and without.
var postNoSkip bool

// postEager makes Resize allocate every target, also those of effects that
// are off, as it did before they were made on first use (and build every
// pass, as NewPost did): the tests compare the picture with and without.
var postEager bool

// Post owns the HDR scene target and the passes that display it.
type Post struct {
	// Settings is the look, read each Render.
	Settings PostSettings
	// UseGraph records the bloom chain through a render Graph (roadmap
	// G3-11): its targets imported, its passes ordered and validated by
	// what they read and write. The picture is the same either way.
	UseGraph bool
	graph    *Graph
	bloomVia bloomGraphState // what bloomGraph keeps from frame to frame
	// Projection is the camera's projection matrix (perspective, depth 0…1)
	// for the frame in the scene target: ambient occlusion rebuilds
	// positions from depth with it. Zero disables the depth-based passes.
	// With TAA on it is the projection without Jitter's offset.
	Projection core.Mat4
	// View is the camera's view matrix for that frame; with Projection it
	// gives the atmosphere its view rays.
	View core.Mat4
	// Atmosphere is the air and the sky (post_atmos.go); zero is off.
	Atmosphere Atmosphere
	// LogDepth, when above zero, says the depth target holds logarithmic
	// depth, as a planet-scale renderer writes it: d = log2(1 + z) ·
	// LogDepth for a point z in front of the camera (LogDepth is then
	// 1 / log2(far + 1)). Ambient occlusion rebuilds positions from it
	// instead of from Projection's depth terms, and so do the atmosphere's
	// passes (shafts, haze, rain, reflections); Projection's x and y
	// scales are still needed.
	LogDepth float32
	// DeltaTime is the time the frame covers, in seconds (0 = 1/60): motion
	// blur's shutter is open a fixed time, so its share of the frame's
	// motion depends on it.
	DeltaTime float32
	// RideRadius, when above zero, is how far round the eye things ride
	// with the camera: a cockpit, a cabin, the aircraft a chase camera
	// follows. Motion blur and temporal anti-aliasing reproject a point
	// nearer than this by the camera's turn alone, so what travels with
	// the eye is neither smeared nor ghosted by the travel, while the world
	// beyond streams past; a radius larger than the scene makes everything
	// ride (only the camera's turn is seen).
	RideRadius float32

	device *gpu.Device
	queue  *gpu.Queue
	format gpu.TextureFormat

	// The two sizes. w×h is the scene's (Resize): what is rendered, jittered
	// and lit, and every pass up to anti-aliasing. outW×outH is the output
	// size asked for (SetOutputSize; 0: none, the scene's), and ow×oh the
	// size the targets after anti-aliasing have now: the output size while
	// temporal anti-aliasing reconstructs it, else the scene's.
	w, h       int
	outW, outH int
	ow, oh     int

	scene, depth         *gpu.Texture
	sceneView, depthView *gpu.TextureView
	down, up             []postTex // down[i] is 1/2^(i+1) size; up[i] matches down[i]
	adapt                [2]postTex
	ldr                  postTex
	ao                   [2]postTex // half resolution: the estimate, and blur scratch
	frame                int        // which adapt texture is current

	linear *gpu.Sampler
	uni    *gpu.Buffer
	time   float32

	plDownFirst, plDown, plUp, plAdapt, plComposite, plFinal *gpu.RenderPipeline
	plAO, plAOBlurH, plAOBlurV                               *gpu.RenderPipeline

	bgDown []*gpu.BindGroup // into down[i]
	// What reads the lit picture, reading the scene target instead: for the
	// frames whose atmosphere has nothing to add (litIsScene).
	bgDownScene      *gpu.BindGroup
	bgCompositeScene [2]*gpu.BindGroup
	adaptGap         bool             // the eye was not metered last frame: no history to ease from
	bgUp             []*gpu.BindGroup // into up[i]
	bgAdapt          [2]*gpu.BindGroup
	bgComposite      [2]*gpu.BindGroup
	bgFinal          *gpu.BindGroup
	bgAO             *gpu.BindGroup
	// A target the camera's bind groups read was made (or all were
	// released): cameraBinds builds them again.
	cameraDirty bool

	// The atmosphere (post_atmos.go).
	shadowView *gpu.TextureView // the sun's shadow map (not owned)
	lightBuf   *gpu.Buffer      // the renderer's light list (not owned)
	lightCount int
	reflect    bool                             // trace scene reflections (the renderer asked for them)
	skyView    *gpu.TextureView                 // the renderer's sky map (not owned)
	spotViews  [MaxSpotShadows]*gpu.TextureView // the renderer's spot shadow maps (not owned)
	// sunFrom is the renderer the sun's map and its matrix (lightVP) are
	// taken from: the one UseShadow named, until UseSunShadow gives a map
	// of its own (then nil: the matrix is the caller's and Render leaves it
	// alone). Set by those two calls and nowhere else.
	sunFrom *Renderer3D
	// The bounce pass (post_bounce.go).
	plBounce               [2]*gpu.RenderPipeline // without and with mesh traversal
	bounce                 postTex
	bgBounce               *gpu.BindGroup
	bounceUni              *gpu.Buffer
	traceNodes, traceInsts *gpu.Buffer // the renderer's trace scene (not owned)
	traceTris              *gpu.Buffer
	traceMeshes            bool // the trace scene holds meshes: which variant of a tracing pass to use
	bounceOn, bounceDirty  bool
	bframe                 int

	// The sheen's visibility pass (post_sheen.go).
	plSheen                *gpu.RenderPipeline
	sheen                  postTex
	bgSheen                *gpu.BindGroup
	sheenUni               *gpu.Buffer
	sheenReach             float32          // FrameSettings.SkySheenTrace (0: the pass is off)
	sheenBias              float32          // FrameSettings.SkySheenTraceBias (0.5 when unset)
	sheenSun               core.Vec3        // toward the sun
	sheenTemporal          bool             // FrameSettings.Temporal: new noise each frame
	sheenMap               *gpu.TextureView // the sun map the bind group holds (not owned)
	sheenDirty, sheenDrawn bool
	sframe                 int

	// The traced reflection pass (post_reflect.go).
	plReflect                [2]*gpu.RenderPipeline // without and with mesh traversal
	refl                     postTex
	bgReflect                *gpu.BindGroup
	reflectTraced, reflDirty bool

	// AfterLight, when set, is called once the lit picture is finished
	// (the air added, the frames averaged) and before the camera's passes
	// (bloom, exposure, the tone curve): it may draw over color, linear
	// radiance, tested against depth. View3D uses it for the rain.
	AfterLight func(enc *gpu.CommandEncoder, color, depth *gpu.TextureView)

	// The temporal filter (post_temporal.go).
	plTemporal, plCopy                     *gpu.RenderPipeline
	hist                                   [2]postTex
	bgTemporal, bgCopy                     [2]*gpu.BindGroup
	temporalUni                            *gpu.Buffer
	prevVP                                 core.Mat4
	histValid                              bool
	histAge                                int // frames averaged since the history began
	temporalDirty                          bool
	tframe                                 int
	rainVP                                 core.Mat4
	noLights                               *gpu.Buffer
	lightVP                                core.Mat4
	atmosDirty                             bool
	vol                                    [2]postTex // half resolution: the shafts, and blur scratch
	lit                                    postTex    // the scene with the air and the sky: what the camera sees
	noShadow                               postTex
	atmosUni                               *gpu.Buffer
	plVol, plVolBlurH, plVolBlurV, plAtmos *gpu.RenderPipeline
	plVolTraced                            *gpu.RenderPipeline // the shafts by rays (FrameSettings.TracedHaze)
	bgVolTraced                            *gpu.BindGroup
	hazeTraced                             bool
	hazeFrame                              int
	bgVol, bgAtmos                         *gpu.BindGroup
	atmosSky, atmosReflSky                 *gpu.TextureView // what the combine's sky bindings hold (not owned)
	cloud                                  postClouds       // volumetric clouds (clouds.go)
	cloudShView                            *gpu.TextureView // the clouds' shadow map the shafts are bound to (not owned)
	bgVolBlur                              [2]*gpu.BindGroup
	bgAOBlur                               [2]*gpu.BindGroup // H: ao[0]→ao[1], V: ao[1]→ao[0]

	// A foreign renderer's reflections (UseReflection) and a stand-in for
	// its sky map.
	foreignRefl *Reflection
	noSky       postTex

	// The pipelines of the effects are built when first used (pipe): err is
	// the first that could not be, and pipeFailed the fields not to try
	// again.
	err        error
	pipeFailed map[**gpu.RenderPipeline]bool
	chainOff   bool // the bloom chain's passes could not be built: no bloom, lens or metering

	motion postMotion // camera motion blur (post_motion.go)
	taa    postTAA    // temporal anti-aliasing (post_taa.go)
	pre    postTex    // the scene with the air, before anti-aliasing and blur (allocated on first use)

	outDepth postOutputDepth // the depth at the output size, for AfterLight (post_output.go)
}

type postTex struct {
	tex  *gpu.Texture
	view *gpu.TextureView
	w, h int
}

func (t *postTex) release() {
	if t.view != nil {
		t.view.Release()
	}
	if t.tex != nil {
		t.tex.Release()
	}
	*t = postTex{}
}

// NewPost makes a Post for a display target of the given format (the
// surface's, or a View3D's). It builds the two passes every frame runs (the
// tone curve and the last pass) and fails if it cannot; the pass of an
// effect is built by the first frame that uses the effect, which waits for
// the driver to compile it (tens of milliseconds a pass, more on a cold
// driver cache). Warm, WarmTraced or WarmAll build them before play
// instead. The pipelines are shared with the device's other Posts
// (post_cache.go): only the first of a format builds them.
func NewPost(device *gpu.Device, queue *gpu.Queue, format gpu.TextureFormat) (*Post, error) {
	p := &Post{Settings: DefaultPostSettings(), device: device, queue: queue, format: format}
	p.linear = device.CreateSampler(true)
	p.uni = device.CreateBuffer(gpu.BufferUniform|gpu.BufferCopyDst, postUniformSize)
	p.pipe(&p.plComposite, "post-composite", postCompositeWGSL, "fs", gpu.FormatRGBA8Unorm)
	p.pipe(&p.plFinal, "post-final", postFinalWGSL, "fs", format)
	if err := p.err; err != nil {
		p.Release()
		return nil, err
	}
	return p, nil
}

// pipe is the pipeline in *slot, built now if this is the first use of it;
// nil if it cannot be built (Err then says why, and it is not tried again).
// A caller whose body is not a constant checks wants first, so that a frame
// does not put the source together to find the pipeline already there.
func (p *Post) pipe(slot **gpu.RenderPipeline, label, body, entry string, format gpu.TextureFormat) *gpu.RenderPipeline {
	if *slot != nil || p.pipeFailed[slot] {
		return *slot
	}
	pl, err := postPipeline(p.device, label, postCommonWGSL+body, entry, format)
	if err != nil {
		if p.pipeFailed == nil {
			p.pipeFailed = map[**gpu.RenderPipeline]bool{}
		}
		p.pipeFailed[slot] = true
		if p.err == nil {
			p.err = fmt.Errorf("render: post %s: %w", label, err)
		}
		return nil
	}
	*slot = pl
	return pl
}

// wants reports whether pipe would build *slot now.
func (p *Post) wants(slot **gpu.RenderPipeline) bool { return *slot == nil && !p.pipeFailed[slot] }

// Err is why an effect is missing from the picture: the first error from
// building a pass when it was first used (or warmed), nil when every pass
// asked for so far was built. A pass that cannot be built is left out of
// every frame, as if its effect were off, and is not tried again; NewPost
// used to fail for any of them. A game checks Err after Warm, or after its
// first frames.
func (p *Post) Err() error {
	if p.err != nil {
		return p.err
	}
	return p.cloud.err
}

// Warm builds the passes that frames with this look and this air would
// build on first use, so that no frame waits for a shader to compile:
// call it while loading, and again before switching to a look that turns
// more on. What is already built costs nothing. It needs no size (Resize)
// and does not change Settings or Atmosphere. With clouds in the air it
// also makes their noise and the pass a Renderer3D copies their ground
// shadow with. The passes Post runs for a Renderer3D's traced terms are
// WarmTraced's. It returns Err.
func (p *Post) Warm(s PostSettings, a Atmosphere) error {
	if s.Bloom != 0 || s.LensFlare+s.LensStreak+s.LensDirt > 0 || s.AutoExposure != 0 {
		p.bloomPipelines()
	}
	if s.AO > 0 {
		p.aoPipelines()
	}
	if s.Temporal > 0 {
		p.temporalPipelines()
	}
	if s.MotionBlur > 0 {
		p.motionPipeline()
	}
	if s.TAA {
		p.taaPipelines()
		if p.outW > 0 {
			p.taaUpPipeline()       // the resolve that reconstructs an output size
			p.outputDepthPipeline() // and the depth at that size, for AfterLight
		}
	}
	if a.Shafts > 0 {
		p.shaftPipelines(false)
	}
	// The combine runs for the sky, the shafts, the rain and the clouds,
	// and for anti-aliasing, motion blur and the temporal filter, which
	// read what it writes.
	// The same for a foreign renderer's reflections (UseReflection).
	if a.Sky || a.Shafts > 0 || a.Rain > 0 || a.Clouds.Coverage > 0 || s.TAA || s.MotionBlur > 0 || s.Temporal > 0 || p.reflect {
		p.atmosPipeline()
	}
	if a.Clouds.Coverage > 0 {
		p.cloudPipelines()
		// A Renderer3D's copy of the clouds' ground shadow
		// (copyCloudShadow): built into the device's cache here, it is
		// there when the renderer asks (which binds Post's own map if
		// the copy cannot be built).
		if pl, err := postPipeline(p.device, "cloud-shadow-copy", postCommonWGSL+cloudCopyWGSL, "fs", gpu.FormatRGBA8Unorm); err == nil {
			pl.Release()
		}
	}
	return p.Err()
}

// WarmTraced builds the passes Post runs for a Renderer3D with these
// settings (UseShadow; a View3D connects the two): reflections in the
// air's combine, and the traced shafts, bounce, reflections and the
// sheen's visibility. The traced passes exist in two forms, for a trace
// scene of boxes alone and for one with meshes (SetTraceScene), and both
// are built, since the scene may come later. It returns Err.
func (p *Post) WarmTraced(fs FrameSettings) error {
	reflect := fs.SceneReflection > 0 && fs.SkyReflection > 0
	if reflect {
		p.atmosPipeline()
	}
	if fs.TracedHaze {
		p.shaftPipelines(true)
	}
	for _, mesh := range []bool{false, true} {
		if fs.TracedBounce {
			p.bouncePipeline(mesh)
		}
		if fs.TracedReflections && reflect {
			p.reflectVariant(mesh)
		}
	}
	if fs.SkySheen > 0 && fs.SkySheenTrace > 0 {
		p.sheenPipeline()
	}
	return p.Err()
}

// WarmAll builds every pass Post has, as NewPost did before the passes were
// built on first use: for a tool that switches looks freely, or a loading
// screen with time to spare (about a second on a warm driver cache). It
// returns Err.
func (p *Post) WarmAll() error {
	all := PostSettings{Bloom: 1, AutoExposure: 1, AO: 1, Temporal: 0.9, MotionBlur: 1, TAA: true}
	p.Warm(all, Atmosphere{Sky: true, Shafts: 1, Clouds: Clouds{Coverage: 1}})
	p.shaftPipelines(false) // and the shafts from the shadow map
	fs := FrameSettings{SceneReflection: 1, SkyReflection: 1, TracedHaze: true, TracedBounce: true, TracedReflections: true, SkySheen: 1, SkySheenTrace: 1}
	return p.WarmTraced(fs)
}

// bloomPipelines makes sure the bloom chain's passes are built: the
// downsamples, the upsample and the eye's metering (one chain, whichever
// of bloom, lens and auto exposure asks for it). False: they cannot be.
func (p *Post) bloomPipelines() bool {
	if p.plDownFirst != nil && p.plDown != nil && p.plUp != nil && p.plAdapt != nil {
		return true
	}
	hdr := gpu.FormatRGBA16Float
	p.pipe(&p.plDownFirst, "post-down-first", postDownWGSL, "fs_first", hdr)
	p.pipe(&p.plDown, "post-down", postDownWGSL, "fs", hdr)
	p.pipe(&p.plUp, "post-up", postUpWGSL, "fs", hdr)
	p.pipe(&p.plAdapt, "post-adapt", postAdaptWGSL, "fs", hdr)
	return p.plDownFirst != nil && p.plDown != nil && p.plUp != nil && p.plAdapt != nil
}

// aoPipelines makes sure ambient occlusion's three passes are built.
func (p *Post) aoPipelines() bool {
	if p.plAO != nil && p.plAOBlurH != nil && p.plAOBlurV != nil {
		return true
	}
	p.pipe(&p.plAO, "post-ao", postAOWGSL, "fs", gpu.FormatRGBA8Unorm)
	p.pipe(&p.plAOBlurH, "post-ao-blur-h", postAOBlurWGSL, "fs_h", gpu.FormatRGBA8Unorm)
	p.pipe(&p.plAOBlurV, "post-ao-blur-v", postAOBlurWGSL, "fs_v", gpu.FormatRGBA8Unorm)
	return p.plAO != nil && p.plAOBlurH != nil && p.plAOBlurV != nil
}

// Size is the scene target's size in pixels (0, 0 before Resize): the
// internal size, at which the scene is rendered.
func (p *Post) Size() (int, int) { return p.w, p.h }

// SetOutputSize sets the size of the picture after anti-aliasing, apart
// from the size the scene is rendered at (Resize): temporal anti-aliasing
// then reconstructs it (post_taa.go). The scene, its depth, its motion
// vectors and every pass before anti-aliasing stay at the scene's size,
// with the jitter a fraction of a scene pixel; the history, and motion
// blur, the temporal filter, the bloom, the tone curve and the last pass
// after it, are at w×h. Over frames each output pixel gathers the scene
// samples that fall nearest it, so a scene rendered at half the size each
// way gains detail a stretched picture never has.
//
// It takes effect while PostSettings.TAA is on and the camera is known
// (Projection): without anti-aliasing nothing reconstructs, the passes run
// at the scene's size and the last pass stretches the picture over its
// target, as it does with no output size. (0, 0), the default, is that
// too: one size, the scene's. Call it before the frame's Jitter; a View3D
// does, from its Reconstruct.
//
// The output size is meant to be larger than the scene's. A smaller one
// is taken as given (the targets are that size, and the picture is one of
// the scene), but it is worse than not asking: the resolve reduces the
// picture where the last pass would have, with fewer samples to each
// pixel (8.98 against 6.87 of 255 from the supersampled picture, a
// 480×320 scene shown at 240×160).
//
// The output size and the history are kept when the scene's size changes
// (a render scale that follows the frame time): the history is in output
// pixels and needs neither resetting nor resampling, the next frame's
// samples simply land in it at their new spacing. A change of the output
// size itself, and any change of size without one, starts the history
// again, as a cut does.
func (p *Post) SetOutputSize(w, h int) {
	if w <= 0 || h <= 0 {
		w, h = 0, 0
	}
	p.outW, p.outH = w, h
}

// OutputSize is the size of the picture after anti-aliasing this frame:
// the size set with SetOutputSize while temporal anti-aliasing
// reconstructs it, else the scene's (Size).
func (p *Post) OutputSize() (int, int) {
	if p.reconstructs() {
		return p.outW, p.outH
	}
	return p.w, p.h
}

// reconstructs reports whether temporal anti-aliasing resolves into an
// output size of its own: one is set that is not the scene's, and the
// pass can run.
func (p *Post) reconstructs() bool {
	return p.outW > 0 && (p.outW != p.w || p.outH != p.h) && p.w > 0 && p.Settings.TAA && p.Projection[0] != 0 && p.taaPipelines() && p.taaUpPipeline()
}

// SceneView is the HDR colour target the Renderer3D draws into.
func (p *Post) SceneView() *gpu.TextureView { return p.sceneView }

// DepthView is the depth target that goes with SceneView.
func (p *Post) DepthView() *gpu.TextureView { return p.depthView }

// Resize sets the scene's size, w×h pixels (the picture's too, unless
// SetOutputSize says otherwise); a no-op at the same size. It allocates
// what every frame needs (the scene and depth targets, the display-space
// picture); the targets of the effects are made the first time a frame
// uses them at this size (bloomTargets, aoTargets, litTarget and the
// like), so a look pays only for what it has had on since the last Resize.
// Turning an effect off frees nothing until the next Resize. What is at
// the output size (SetOutputSize) is kept while that size stays.
func (p *Post) Resize(w, h int) {
	w, h = max(w, 1), max(h, 1)
	if w == p.w && h == p.h && p.scene != nil {
		return
	}
	p.releaseScene()
	p.w, p.h = w, h
	d := p.device
	hdr := gpu.FormatRGBA16Float
	p.scene = d.CreateTexture2D(w, h, hdr, gpu.TextureRenderAttachment|gpu.TextureBinding)
	p.sceneView = p.scene.CreateView()
	p.depth = d.CreateTexture2D(w, h, gpu.FormatDepth32Float, gpu.TextureRenderAttachment|gpu.TextureBinding)
	p.depthView = p.depth.CreateView()
	// The eye's adaptation is history, and no size: it outlives a resize
	// (a new pair would start from black, and the exposure would flash to
	// its maximum each time a render scale stepped).
	if p.adapt[0].tex == nil {
		p.adapt[0], p.adapt[1] = p.target(1, 1, hdr), p.target(1, 1, hdr)
		p.frame = 0 // no history yet: the first frames adapt at once
	}
	p.atmosSetup()
	p.syncOutput()
	p.cameraDirty = true
	if postEager {
		p.WarmAll() // the targets' bind groups name the passes
		p.bloomTargets(true)
		p.aoTargets()
		p.litTarget()
		p.shaftTargets()
		p.reflectTarget()
		p.temporalTargets()
		p.bounceTarget()
		p.sheenTarget()
	}
}

// syncOutput makes sure the targets after anti-aliasing are at the size
// this frame has them (OutputSize): when it changed, they are released
// (and with them the histories kept there) and the display-space picture
// made again; the others are made on first use.
func (p *Post) syncOutput() {
	ow, oh := p.OutputSize()
	if ow == p.ow && oh == p.oh && p.ldr.tex != nil {
		return
	}
	p.releaseOutput()
	p.ow, p.oh = ow, oh
	p.ldr = p.target(ow, oh, gpu.FormatRGBA8Unorm)
	p.bgFinal = p.group(p.plFinal, gpu.BindGroupEntry{Binding: 0, Sampler: p.linear},
		gpu.BindGroupEntry{Binding: 1, TextureView: p.ldr.view}, gpu.BindGroupEntry{Binding: 2, Buffer: p.uni})
	p.cameraDirty = true
}

// target makes a render target of Post's that later passes sample.
func (p *Post) target(w, h int, f gpu.TextureFormat) postTex {
	t := p.device.CreateTexture2D(w, h, f, gpu.TextureRenderAttachment|gpu.TextureBinding)
	return postTex{tex: t, view: t.CreateView(), w: w, h: h}
}

// group makes a bind group for pl. The pipeline's layout is taken, used
// and released (a kept layout keeps its pipeline alive).
func (p *Post) group(pl *gpu.RenderPipeline, entries ...gpu.BindGroupEntry) *gpu.BindGroup {
	l := pl.BindGroupLayout(0)
	defer l.Release()
	return p.device.CreateBindGroup(l, entries...)
}

// bloomTargets makes sure the bloom chain's downsamples exist (the bloom,
// the lens and the eye read them) and, with up, its upsamples (the bloom
// and the lens).
func (p *Post) bloomTargets(up bool) {
	hdr := gpu.FormatRGBA16Float
	texEntry := func(b int, v *gpu.TextureView) gpu.BindGroupEntry {
		return gpu.BindGroupEntry{Binding: b, TextureView: v}
	}
	samp := gpu.BindGroupEntry{Binding: 0, Sampler: p.linear}
	uni := func(b int) gpu.BindGroupEntry { return gpu.BindGroupEntry{Binding: b, Buffer: p.uni} }
	if len(p.down) == 0 {
		mw, mh := p.ow, p.oh
		for i := 0; i < postBloomMips; i++ {
			mw, mh = max(mw/2, 1), max(mh/2, 1)
			p.down = append(p.down, p.target(mw, mh, hdr))
			if min(mw, mh) <= 4 {
				break
			}
		}
		// bgDown[0] reads the lit picture: cameraBinds makes it.
		p.bgDown = make([]*gpu.BindGroup, len(p.down))
		for i := 1; i < len(p.down); i++ {
			p.bgDown[i] = p.group(p.plDown, samp, texEntry(1, p.down[i-1].view))
		}
		small := p.down[len(p.down)-1].view
		for k := 0; k < 2; k++ {
			// Frame k reads adapt[1-k] and writes adapt[k].
			p.bgAdapt[k] = p.group(p.plAdapt, samp, texEntry(1, small), texEntry(2, p.adapt[1-k].view), uni(3))
		}
		p.cameraDirty = true
	}
	if up && len(p.up) == 0 && len(p.down) > 1 {
		for i := 0; i < len(p.down)-1; i++ {
			p.up = append(p.up, p.target(p.down[i].w, p.down[i].h, hdr))
		}
		for i := range p.up {
			low := p.down[len(p.down)-1].view
			if i+1 < len(p.up) {
				low = p.up[i+1].view
			}
			p.bgUp = append(p.bgUp, p.group(p.plUp, samp, texEntry(1, low), texEntry(2, p.down[i].view), uni(3)))
		}
		p.cameraDirty = true
	}
}

// aoTargets makes sure ambient occlusion's two half-resolution targets
// exist.
func (p *Post) aoTargets() {
	if p.ao[0].tex != nil {
		return
	}
	hw, hh := max(p.w/2, 1), max(p.h/2, 1)
	p.ao[0], p.ao[1] = p.target(hw, hh, gpu.FormatRGBA8Unorm), p.target(hw, hh, gpu.FormatRGBA8Unorm)
	texEntry := func(b int, v *gpu.TextureView) gpu.BindGroupEntry {
		return gpu.BindGroupEntry{Binding: b, TextureView: v}
	}
	uni := func(b int) gpu.BindGroupEntry { return gpu.BindGroupEntry{Binding: b, Buffer: p.uni} }
	p.bgAO = p.group(p.plAO, texEntry(0, p.depthView), uni(1))
	p.bgAOBlur[0] = p.group(p.plAOBlurH, texEntry(0, p.depthView), texEntry(1, p.ao[0].view), uni(2))
	p.bgAOBlur[1] = p.group(p.plAOBlurV, texEntry(0, p.depthView), texEntry(1, p.ao[1].view), uni(2))
	p.cameraDirty = true
}

// litTarget makes sure p.lit exists: the scene with the air and the sky,
// anti-aliased, blurred and averaged, when any of that is on. (With none of
// it the camera's passes read the scene target itself.)
func (p *Post) litTarget() *gpu.TextureView {
	if p.lit.tex == nil {
		p.lit = p.target(p.ow, p.oh, gpu.FormatRGBA16Float)
		p.cameraDirty = true
	}
	return p.lit.view
}

// cameraBinds returns the bind groups of the camera's passes that read the
// lit picture (the scene target itself with fromScene): the bloom chain's
// first downsample (nil without the chain) and the tone curve's two. They
// are built again whenever a target they read was made. Where the tone
// curve reads a target that does not exist (the bloom with bloom and lens
// off, the occlusion with AO off) a 1×1 stand-in is bound: the shader
// multiplies the one by zero and does not read the other.
func (p *Post) cameraBinds(fromScene bool) (down0 *gpu.BindGroup, composite [2]*gpu.BindGroup) {
	if p.cameraDirty {
		p.cameraDirty = false
		p.cameraReleaseBinds()
		texEntry := func(b int, v *gpu.TextureView) gpu.BindGroupEntry {
			return gpu.BindGroupEntry{Binding: b, TextureView: v}
		}
		samp := gpu.BindGroupEntry{Binding: 0, Sampler: p.linear}
		uni := gpu.BindGroupEntry{Binding: 4, Buffer: p.uni}
		bloom, ao := p.noSky.view, p.noSky.view
		switch {
		case len(p.up) > 0:
			bloom = p.up[0].view
		case len(p.down) > 0:
			bloom = p.down[0].view
		}
		if p.ao[0].view != nil {
			ao = p.ao[0].view
		}
		for k := 0; k < 2; k++ {
			p.bgCompositeScene[k] = p.group(p.plComposite, samp, texEntry(1, p.sceneView), texEntry(2, bloom), texEntry(3, p.adapt[k].view), uni, texEntry(5, ao), texEntry(6, p.depthView))
			if p.lit.view != nil {
				p.bgComposite[k] = p.group(p.plComposite, samp, texEntry(1, p.lit.view), texEntry(2, bloom), texEntry(3, p.adapt[k].view), uni, texEntry(5, ao), texEntry(6, p.depthView))
			}
		}
		if len(p.down) > 0 {
			p.bgDownScene = p.group(p.plDownFirst, samp, texEntry(1, p.sceneView))
			if p.lit.view != nil {
				p.bgDown[0] = p.group(p.plDownFirst, samp, texEntry(1, p.lit.view))
			}
		}
	}
	if fromScene {
		return p.bgDownScene, p.bgCompositeScene
	}
	if len(p.bgDown) > 0 {
		down0 = p.bgDown[0]
	}
	return down0, p.bgComposite
}

// cameraReleaseBinds drops what cameraBinds builds.
func (p *Post) cameraReleaseBinds() {
	gs := []**gpu.BindGroup{&p.bgDownScene, &p.bgComposite[0], &p.bgComposite[1], &p.bgCompositeScene[0], &p.bgCompositeScene[1]}
	if len(p.bgDown) > 0 {
		gs = append(gs, &p.bgDown[0])
	}
	for _, g := range gs {
		if *g != nil {
			(*g).Release()
			*g = nil
		}
	}
}

// Render displays the scene target into dst (the surface, or a view's
// colour target). Call after the Renderer3D rendered into SceneView.
func (p *Post) Render(enc *gpu.CommandEncoder, dst *gpu.TextureView) {
	if p.scene == nil {
		return
	}
	p.time += 1.0 / 60
	p.syncShadowMatrices() // as the renderer's Render left them (shadowbudget.go)
	p.syncOutput()
	cam := p.camera()
	p.taaSetup(cam)
	p.chainOff = false
	// The bloom chain is three things' input: the bloom itself and the lens
	// (the upsampled picture), and the eye, which meters the smallest mip.
	// With none of them on, none of it runs: the tone curve multiplies each
	// by zero (bloomOn and meterOn are its conditions).
	bloom, meter := p.bloomOn() || postNoSkip, p.meterOn() || postNoSkip
	if (bloom || meter) && !p.bloomPipelines() {
		bloom, meter, p.chainOff = false, false, true // the tone curve is told (uniforms)
	}
	p.queue.WriteBuffer(p.uni, 0, floatBytes(p.uniforms()))
	black := gpu.Color{}
	pass := func(view *gpu.TextureView, pl *gpu.RenderPipeline, bg *gpu.BindGroup) {
		rp := enc.BeginRenderPass(view, black)
		rp.SetPipeline(pl)
		rp.SetBindGroup(0, bg)
		rp.Draw(3, 1, 0, 0)
		rp.End()
	}
	// The PassLabel calls name the passes that follow for GPU pass timing
	// (passtimer.go); they do nothing unless a PassTimer is timing enc.
	enc.PassLabel(PassPostBounce)
	p.bounceRender(enc) // the light this frame's surfaces bounce, for the next frame
	enc.PassLabel(PassPostSheen)
	p.sheenRender(enc) // how much of the glow toward the sun they see, for the next frame
	// The air and the sky, then temporal anti-aliasing, the camera's
	// motion and the temporal filter: p.lit is what the camera sees.
	k := p.frame & 1
	blur := p.motionSetup(cam)
	// The air's combine writes p.lit (nil: made if the combine runs), or
	// p.pre when anti-aliasing or the blur come between and write p.lit.
	pre := p.taa.on || blur
	var lit *gpu.TextureView
	if pre {
		p.preTarget()
		p.litTarget()
		lit = p.pre.view
	}
	// With nothing of the air's to add, its combine pass would copy the
	// scene into p.lit: the camera's passes read the scene target instead.
	// Only when nothing else writes or filters p.lit this frame.
	enc.PassLabel(PassPostAtmos)
	fromScene := !p.atmosRender(enc, lit, !pre && !p.temporalOn() && !postNoSkip)
	switch {
	case pre && fromScene:
		// The combine could not be built (Err): nothing wrote p.pre, and
		// the frame goes without anti-aliasing and blur.
		p.taa.valid = false
	case p.taa.on:
		enc.PassLabel(PassPostTAA)
		p.taaRender(enc, k, blur)
		if blur {
			enc.PassLabel(PassPostMotion)
			p.motionRender(enc, p.taa.hist[k].view)
		}
	case blur:
		enc.PassLabel(PassPostMotion)
		p.motionRender(enc, p.pre.view)
	}
	p.motionRemember()
	enc.PassLabel(PassPostTemporal)
	p.temporalRender(enc) // averaged over the frames before, when asked
	// What this frame's passes need, made if this is the first to need it.
	if bloom || meter {
		p.bloomTargets(bloom)
	}
	if p.aoOn() {
		p.aoTargets()
	}
	litView := p.lit.view
	if fromScene {
		litView = p.sceneView
	}
	bgDown0, bgComposite := p.cameraBinds(fromScene)
	if p.AfterLight != nil {
		enc.PassLabel(PassPostAfter)
		// What it draws is tested against the depth: at the lit picture's
		// size, which is not the scene's while the output size is
		// reconstructed.
		depth := p.depthView
		if !fromScene && (p.ow != p.w || p.oh != p.h) {
			depth = p.outputDepth(enc)
		}
		if depth != nil {
			p.AfterLight(enc, litView, depth)
		}
	}
	enc.PassLabel(PassPostBloom)
	if (bloom || meter) && (!p.UseGraph || p.bloomGraph(enc, litView, fromScene, bgDown0, bloom) != nil) {
		for i := range p.down {
			pl, bg := p.plDown, p.bgDown[i]
			if i == 0 {
				pl, bg = p.plDownFirst, bgDown0
			}
			pass(p.down[i].view, pl, bg)
		}
		for i := len(p.up) - 1; i >= 0 && bloom; i-- {
			pass(p.up[i].view, p.plUp, p.bgUp[i])
		}
	}
	if p.aoOn() {
		enc.PassLabel(PassPostAO)
		white := gpu.Color{R: 1, G: 1, B: 1, A: 1}
		aoPass := func(view *gpu.TextureView, pl *gpu.RenderPipeline, bg *gpu.BindGroup) {
			rp := enc.BeginRenderPass(view, white)
			rp.SetPipeline(pl)
			rp.SetBindGroup(0, bg)
			rp.Draw(3, 1, 0, 0)
			rp.End()
		}
		aoPass(p.ao[0].view, p.plAO, p.bgAO)
		aoPass(p.ao[1].view, p.plAOBlurH, p.bgAOBlur[0])
		aoPass(p.ao[0].view, p.plAOBlurV, p.bgAOBlur[1])
	}
	if meter {
		enc.PassLabel(PassPostExposure)
		pass(p.adapt[k].view, p.plAdapt, p.bgAdapt[k])
	}
	p.adaptGap = !meter
	enc.PassLabel(PassPostComposite)
	pass(p.ldr.view, p.plComposite, bgComposite[k])
	enc.PassLabel(PassPostFinal)
	pass(dst, p.plFinal, p.bgFinal)
	enc.PassLabel("")
	p.frame++
}

// bloomOn reports whether the tone curve reads the upsampled bloom chain:
// for the bloom, or for the lens (its conditions in postCompositeWGSL).
func (p *Post) bloomOn() bool {
	s := &p.Settings
	return s.Bloom != 0 || s.LensFlare+s.LensStreak+s.LensDirt > 0
}

// meterOn reports whether the exposure follows the eye (postExposureWGSL),
// which meters the bloom chain's smallest mip. While it does not, the eye
// is not metered at all, and adapts at once when it is again (it used to
// keep adapting unseen).
func (p *Post) meterOn() bool { return p.Settings.AutoExposure != 0 }

// bloomGraph records the bloom chain through the graph: the lit picture
// (lit, read by first) and the chain's targets imported, each pass
// declaring what it reads; without up, the downsamples alone.
func (p *Post) bloomGraph(enc *gpu.CommandEncoder, lit *gpu.TextureView, fromScene bool, first *gpu.BindGroup, upsample bool) error {
	if p.graph == nil {
		p.graph = NewGraph(p.device, p.queue)
	}
	g, k := p.graph, &p.bloomVia
	k.size(len(p.down), len(p.up))
	hdr := gpu.FormatRGBA16Float
	lw, lh := p.ow, p.oh
	if fromScene {
		lw, lh = p.w, p.h
	}
	src := g.Import("lit", lit, lw, lh, hdr)
	down, up := k.down, k.up
	for i, d := range p.down {
		down[i] = g.Import(k.downName[i], d.view, d.w, d.h, hdr)
		pl, bg := p.plDown, p.bgDown[i]
		if i == 0 {
			pl, bg = p.plDownFirst, first
		}
		reads := k.reads[i : i+1 : i+1]
		reads[0] = src
		g.AddPass(k.downPass[i], PassDesc{Color: down[i], Reads: reads}, k.downDraw[i].of(pl, bg))
		src = down[i]
	}
	if !upsample {
		return g.ExecuteInto(enc, nil)
	}
	for i := range p.up {
		up[i] = g.Import(k.upName[i], p.up[i].view, p.up[i].w, p.up[i].h, hdr)
	}
	for i := len(p.up) - 1; i >= 0; i-- {
		low := down[len(down)-1]
		if i+1 < len(up) {
			low = up[i+1]
		}
		at := len(down) + 2*i
		reads := k.reads[at : at+2 : at+2]
		reads[0], reads[1] = low, down[i]
		g.AddPass(k.upPass[i], PassDesc{Color: up[i], Reads: reads}, k.upDraw[i].of(p.plUp, p.bgUp[i]))
	}
	return g.ExecuteInto(enc, nil)
}

// bloomGraphState is what bloomGraph declares its frame with, kept so that
// a frame makes none of it again: the names, the handle lists, the lists
// of what each pass reads, and the passes' draws.
type bloomGraphState struct {
	downName, downPass, upName, upPass []string
	down, up, reads                    []*GraphTexture
	downDraw, upDraw                   []fullDraw
}

// size makes the state fit a chain of nDown downsamples and nUp upsamples.
func (k *bloomGraphState) size(nDown, nUp int) {
	for i := len(k.downName); i < nDown; i++ {
		k.downName = append(k.downName, fmt.Sprintf("bloom.down%d", i))
		k.downPass = append(k.downPass, fmt.Sprintf("bloom down %d", i))
	}
	for i := len(k.upName); i < nUp; i++ {
		k.upName = append(k.upName, fmt.Sprintf("bloom.up%d", i))
		k.upPass = append(k.upPass, fmt.Sprintf("bloom up %d", i))
	}
	if len(k.down) != nDown || len(k.up) != nUp {
		k.down, k.up = make([]*GraphTexture, nDown), make([]*GraphTexture, nUp)
		k.reads = make([]*GraphTexture, nDown+2*nUp)
		k.downDraw, k.upDraw = make([]fullDraw, nDown), make([]fullDraw, nUp)
	}
}

// fullDraw is a pass that draws one triangle over its target with a
// pipeline and a bind group; of returns its callback, the one it returned
// before while the two are the same.
type fullDraw struct {
	pl *gpu.RenderPipeline
	bg *gpu.BindGroup
	fn func(*gpu.RenderPass)
}

func (d *fullDraw) of(pl *gpu.RenderPipeline, bg *gpu.BindGroup) func(*gpu.RenderPass) {
	if d.fn == nil || d.pl != pl || d.bg != bg {
		d.pl, d.bg = pl, bg
		d.fn = func(rp *gpu.RenderPass) {
			rp.SetPipeline(pl)
			rp.SetBindGroup(0, bg)
			rp.Draw(3, 1, 0, 0)
		}
	}
	return d.fn
}

// postUniformSize is the uniform block: ten vec4f.
const postUniformSize = 10 * 16

// aoOn reports whether ambient occlusion runs: asked for, the camera
// known, and its passes built (this builds them on first use).
func (p *Post) aoOn() bool { return p.Settings.AO > 0 && p.Projection[0] != 0 && p.aoPipelines() }

func (p *Post) uniforms() []float32 {
	s := p.Settings
	b := func(v bool) float32 {
		if v {
			return 1
		}
		return 0
	}
	ao := s.AO
	if !p.aoOn() {
		ao = 0
	}
	sharpen := s.Sharpen
	// TAA's history softens a still picture a little, so it sharpens more;
	// a moving one is mostly the new frame, aliased like one without TAA,
	// so FXAA smooths it as it would without (and sharpens only as much).
	fxaa := s.FXAA && (!p.taa.on || p.taa.moving)
	if s.TAA && !p.taa.moving {
		sharpen += taaSharpen
	}
	if p.chainOff {
		s.Bloom, s.LensFlare, s.LensStreak, s.LensDirt, s.AutoExposure = 0, 0, 0, 0, 0
	}
	rate := s.AdaptRate
	if p.frame < 2 || p.adaptGap {
		rate = 1 // the first frames have no history: adapt at once
	}
	return []float32{
		s.Exposure, s.AutoExposure, s.Key, s.Bloom,
		s.MinExposure, s.MaxExposure, rate, s.AgX,
		s.Saturation, s.Vignette, s.ChromaticAberration, s.Grain,
		float32(math.Mod(float64(p.time), 64)), b(fxaa), sharpen, s.BloomSpread,
		s.ShadowTint[0], s.ShadowTint[1], s.ShadowTint[2], s.Contrast,
		s.HighlightTint[0], s.HighlightTint[1], s.HighlightTint[2], s.LensFlare,
		s.Lift[0], s.Lift[1], s.Lift[2], s.LensStreak,
		ao, max(s.AORadius, 0.05), s.LensDirt, max(p.LogDepth, 0),
		// What rebuilds a view position from depth: the projection's x and y
		// scales and its two depth terms (column-major: [0], [5], [10], [14]).
		p.Projection[0], p.Projection[5], p.Projection[10], p.Projection[14],
		p.taa.jit[0], p.taa.jit[1], b(p.taa.on), 0,
	}
}

// releaseTargets frees every target and the bind groups that name them.
func (p *Post) releaseTargets() {
	p.releaseOutput()
	p.releaseScene()
}

// releaseOutput frees the targets after anti-aliasing (those at ow×oh: the
// anti-aliasing's and the temporal filter's histories, the lit picture,
// the bloom chain, the display-space picture) and the bind groups that
// name them.
func (p *Post) releaseOutput() {
	rel := func(gs ...*gpu.BindGroup) {
		for _, g := range gs {
			if g != nil {
				g.Release()
			}
		}
	}
	p.cameraReleaseBinds()
	rel(p.bgDown...)
	rel(p.bgUp...)
	rel(p.bgAdapt[0], p.bgAdapt[1], p.bgFinal)
	p.bgDown, p.bgUp, p.bgFinal = nil, nil, nil
	p.bgAdapt = [2]*gpu.BindGroup{}
	for i := range p.down {
		p.down[i].release()
	}
	for i := range p.up {
		p.up[i].release()
	}
	p.down, p.up = nil, nil
	p.ldr.release()
	p.lit.release()
	p.temporalReleaseTargets()
	p.motionReleaseTargets()
	p.taaReleaseOutput()
	p.outputDepthRelease()
	p.cameraDirty = true
	p.ow, p.oh = 0, 0
}

// releaseScene frees the targets at the scene's size (the scene and its
// depth, and those of the passes before anti-aliasing) and the bind groups
// that name them, those of the passes after it too: their targets, and
// the histories in them, stay.
func (p *Post) releaseScene() {
	rel := func(gs ...*gpu.BindGroup) {
		for _, g := range gs {
			if g != nil {
				g.Release()
			}
		}
	}
	p.cameraReleaseBinds()
	p.cameraDirty = true
	rel(p.bgAO, p.bgAOBlur[0], p.bgAOBlur[1])
	p.bgAO, p.bgAOBlur = nil, [2]*gpu.BindGroup{}
	p.ao[0].release()
	p.ao[1].release()
	p.atmosReleaseTargets()
	p.bounceReleaseTargets()
	p.sheenReleaseTargets()
	p.reflectReleaseTargets()
	p.motionReleaseTargets()
	p.taaReleaseScene()
	p.outputDepthUnbind()
	// The temporal filter reads the depth: its groups are made again, its
	// history kept.
	p.temporalReleaseBinds()
	p.temporalDirty = p.hist[0].tex != nil
	p.pre.release()
	if p.sceneView != nil {
		p.sceneView.Release()
		p.sceneView = nil
	}
	if p.scene != nil {
		p.scene.Release()
		p.scene = nil
	}
	if p.depthView != nil {
		p.depthView.Release()
		p.depthView = nil
	}
	if p.depth != nil {
		p.depth.Release()
		p.depth = nil
	}
	p.w, p.h = 0, 0
}

// Release frees everything Post made.
func (p *Post) Release() {
	if p.graph != nil {
		p.graph.Release()
	}
	p.releaseTargets()
	p.temporalRelease()
	p.bounceRelease()
	p.sheenRelease()
	p.reflectRelease()
	p.adapt[0].release()
	p.adapt[1].release()
	p.atmosRelease()
	p.motionRelease()
	p.taaRelease()
	p.outputDepthFree()
	for _, pl := range []**gpu.RenderPipeline{&p.plDownFirst, &p.plDown, &p.plUp, &p.plAdapt, &p.plComposite, &p.plFinal, &p.plAO, &p.plAOBlurH, &p.plAOBlurV} {
		if *pl != nil {
			(*pl).Release()
			*pl = nil
		}
	}
	if p.uni != nil {
		p.uni.Release()
		p.uni = nil
	}
	if p.linear != nil {
		p.linear.Release()
		p.linear = nil
	}
}

// ---- shaders ---------------------------------------------------------------

// postCommonWGSL: the fullscreen triangle and the shared uniform block.
const postCommonWGSL = `
struct VOut { @builtin(position) pos : vec4f, @location(0) uv : vec2f };
@vertex fn vs(@builtin(vertex_index) i : u32) -> VOut {
    var o : VOut;
    let p = vec2f(f32((i << 1u) & 2u), f32(i & 2u));
    o.pos = vec4f(p * 2.0 - 1.0, 0.0, 1.0);
    o.uv = vec2f(p.x, 1.0 - p.y);
    return o;
}
struct PostU {
    p0 : vec4f,     // exposure, auto exposure, key, bloom
    p1 : vec4f,     // min exposure, max exposure, adapt rate, agx mix
    p2 : vec4f,     // saturation, vignette, chromatic aberration, grain
    p3 : vec4f,     // time, fxaa, sharpen, bloom spread
    shadow : vec4f, // rgb shadow tint, w contrast
    high : vec4f,   // rgb highlight tint, w lens flare
    lift : vec4f,   // rgb lift, w lens streak
    p4 : vec4f,     // ambient occlusion strength, radius (world), lens dirt, log depth scale (0 = perspective)
    proj : vec4f,   // projection: x scale, y scale, depth terms [10] and [14]
    jit : vec4f,    // xy the projection's jitter this frame (NDC; temporal anti-aliasing), z 1 = TAA on
};
fn luma(c : vec3f) -> f32 { return dot(c, vec3f(0.2126, 0.7152, 0.0722)); }
`

// postDownWGSL: the 13-tap downsample (Jimenez, "Next Generation Post
// Processing in Call of Duty: Advanced Warfare"); the first step weights
// its five 2×2 groups by 1/(1+luma) (a partial Karis average) so a single
// hot pixel cannot become a firefly blob.
const postDownWGSL = `
@group(0) @binding(0) var samp : sampler;
@group(0) @binding(1) var src : texture_2d<f32>;
fn s(uv : vec2f, o : vec2f, t : vec2f) -> vec3f {
    return min(max(textureSampleLevel(src, samp, uv + o * t, 0.0).rgb, vec3f(0.0)), vec3f(400.0));
}
fn kw(c : vec3f) -> f32 { return 1.0 / (1.0 + luma(c) * 0.08); }
fn down(uv : vec2f, first : bool) -> vec3f {
    let t = 1.0 / vec2f(textureDimensions(src));
    let a = s(uv, vec2f(-2.0, 2.0), t); let b = s(uv, vec2f(0.0, 2.0), t); let c = s(uv, vec2f(2.0, 2.0), t);
    let d = s(uv, vec2f(-2.0, 0.0), t); let e = s(uv, vec2f(0.0, 0.0), t); let f = s(uv, vec2f(2.0, 0.0), t);
    let g = s(uv, vec2f(-2.0, -2.0), t); let h = s(uv, vec2f(0.0, -2.0), t); let i = s(uv, vec2f(2.0, -2.0), t);
    let j = s(uv, vec2f(-1.0, 1.0), t); let k = s(uv, vec2f(1.0, 1.0), t);
    let l = s(uv, vec2f(-1.0, -1.0), t); let m = s(uv, vec2f(1.0, -1.0), t);
    if (first) {
        let g0 = (a + b + d + e) * 0.25; let g1 = (b + c + e + f) * 0.25;
        let g2 = (d + e + g + h) * 0.25; let g3 = (e + f + h + i) * 0.25;
        let g4 = (j + k + l + m) * 0.25;
        let w0 = kw(g0) * 0.125; let w1 = kw(g1) * 0.125; let w2 = kw(g2) * 0.125;
        let w3 = kw(g3) * 0.125; let w4 = kw(g4) * 0.5;
        return (g0 * w0 + g1 * w1 + g2 * w2 + g3 * w3 + g4 * w4) / (w0 + w1 + w2 + w3 + w4);
    }
    return e * 0.125 + (a + c + g + i) * 0.03125 + (b + d + f + h) * 0.0625 + (j + k + l + m) * 0.125;
}
@fragment fn fs_first(in : VOut) -> @location(0) vec4f { return vec4f(down(in.uv, true), 1.0); }
@fragment fn fs(in : VOut) -> @location(0) vec4f { return vec4f(down(in.uv, false), 1.0); }
`

// postUpWGSL: a 3×3 tent of the lower mip mixed into this one.
const postUpWGSL = `
@group(0) @binding(0) var samp : sampler;
@group(0) @binding(1) var low : texture_2d<f32>;
@group(0) @binding(2) var high : texture_2d<f32>;
@group(0) @binding(3) var<uniform> U : PostU;
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    let o = 1.0 / vec2f(textureDimensions(low));
    let uv = in.uv;
    var t = textureSampleLevel(low, samp, uv, 0.0).rgb * 4.0;
    t += (textureSampleLevel(low, samp, uv + vec2f(o.x, 0.0), 0.0).rgb + textureSampleLevel(low, samp, uv - vec2f(o.x, 0.0), 0.0).rgb
        + textureSampleLevel(low, samp, uv + vec2f(0.0, o.y), 0.0).rgb + textureSampleLevel(low, samp, uv - vec2f(0.0, o.y), 0.0).rgb) * 2.0;
    t += textureSampleLevel(low, samp, uv + o, 0.0).rgb + textureSampleLevel(low, samp, uv - o, 0.0).rgb
        + textureSampleLevel(low, samp, uv + vec2f(o.x, -o.y), 0.0).rgb + textureSampleLevel(low, samp, uv + vec2f(-o.x, o.y), 0.0).rgb;
    t *= 1.0 / 16.0;
    return vec4f(mix(textureSampleLevel(high, samp, uv, 0.0).rgb, t, U.p3.w), 1.0);
}
`

// postAdaptWGSL: the eye. The smallest bloom mip is metered (log average,
// centre weighted) and eased toward over time; the 1×1 result is the
// adapted luminance.
const postAdaptWGSL = `
@group(0) @binding(0) var samp : sampler;
@group(0) @binding(1) var small : texture_2d<f32>;
@group(0) @binding(2) var prev : texture_2d<f32>;
@group(0) @binding(3) var<uniform> U : PostU;
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    var ls = 0.0; var ws = 0.0;
    for (var y = 0; y < 5; y++) {
        for (var x = 0; x < 7; x++) {
            let uv = (vec2f(f32(x), f32(y)) + 0.5) / vec2f(7.0, 5.0);
            let w = 1.0 - 0.75 * smoothstep(0.1, 0.55, length(uv - 0.5));
            let l = luma(textureSampleLevel(small, samp, uv, 0.0).rgb);
            ls += log(max(l, 1e-4)) * w; ws += w;
        }
    }
    let avg = clamp(exp(ls / ws), 0.002, 40.0);
    let p = textureLoad(prev, vec2i(0, 0), 0).r;
    var a = mix(p, avg, U.p1.z);
    if (!(a > 0.0) || a > 1e4) { a = avg; }   // NaN and first-frame guard
    return vec4f(a, 0.0, 0.0, 1.0);
}
`

// postCompositeWGSL: bloom, exposure, the tone curve and the grade, into
// display space with luma in alpha for FXAA.
const postCompositeWGSL = wgsl.Hash + wgsl.Depth + `
@group(0) @binding(0) var samp : sampler;
@group(0) @binding(1) var scene : texture_2d<f32>;
@group(0) @binding(2) var bloom : texture_2d<f32>;
@group(0) @binding(3) var adapt : texture_2d<f32>;
@group(0) @binding(4) var<uniform> U : PostU;
@group(0) @binding(5) var aotex : texture_2d<f32>;
@group(0) @binding(6) var depth : texture_depth_2d;

// The occlusion at full resolution from the half-resolution estimate, by
// depth (a bilateral upsample): of the four half-resolution texels round
// the pixel, those whose depth (the depth texel the AO pass estimated at,
// 2q) lies near the pixel's own count, each by its bilinear weight. A
// filtered lookup would mix a wall's occlusion with the floor's behind its
// edge and draw a band down the silhouette.
fn ao_upsample(uv : vec2f) -> f32 {
    let ddims = vec2i(textureDimensions(depth));
    let adims = vec2i(textureDimensions(aotex));
    let pix = clamp(vec2i(uv * vec2f(ddims)), vec2i(0), ddims - 1);
    let z0 = depth_dist(textureLoad(depth, pix, 0), U.p4.w, U.proj.z, U.proj.w);
    let h = (vec2f(pix) + 0.5) * 0.5 - 0.5;   // in half-resolution texels
    let b = vec2i(floor(h));
    let f = h - floor(h);
    let tol = 0.04 * z0 + 0.02;
    var acc = 0.0; var ws = 0.0;
    var best = 1.0; var bestd = 1e30;
    for (var j = 0; j < 4; j++) {
        let o = vec2i(j & 1, j >> 1);
        let q = clamp(b + o, vec2i(0), adims - 1);
        let z = depth_dist(textureLoad(depth, min(q * 2, ddims - 1), 0), U.p4.w, U.proj.z, U.proj.w);
        let a = textureLoad(aotex, q, 0).r;
        let fo = vec2f(o);
        let wb = mix(1.0 - f.x, f.x, fo.x) * mix(1.0 - f.y, f.y, fo.y);
        let dz = abs(z - z0);
        let w = (wb + 1e-3) * max(0.0, 1.0 - dz / tol);
        acc += a * w; ws += w;
        if (dz < bestd) { bestd = dz; best = a; }
    }
    if (ws > 1e-4) { return acc / ws; }
    return best;   // nothing at this depth: the nearest in depth
}

// ACES, Stephen Hill's fit (RRT and ODT).
fn rrt_odt(v : vec3f) -> vec3f {
    let a = v * (v + 0.0245786) - 0.000090537;
    let b = v * (0.983729 * v + 0.4329510) + 0.238081;
    return a / b;
}
fn aces(c : vec3f) -> vec3f {
    let m_in = mat3x3f(vec3f(0.59719, 0.07600, 0.02840), vec3f(0.35458, 0.90834, 0.13383), vec3f(0.04823, 0.01566, 0.83777));
    let m_out = mat3x3f(vec3f(1.60475, -0.10208, -0.00327), vec3f(-0.53108, 1.10813, -0.07276), vec3f(-0.07367, -0.00605, 1.07602));
    return clamp(m_out * rrt_odt(m_in * (c * 1.3)), vec3f(0.0), vec3f(1.0));
}
// AgX (Troy Sobotka), the Filament/Blender fit.
fn agx_contrast(x : vec3f) -> vec3f {
    let x2 = x * x; let x4 = x2 * x2;
    return 15.5 * x4 * x2 - 40.14 * x4 * x + 31.96 * x4 - 6.868 * x2 * x + 0.4298 * x2 + 0.1191 * x - 0.00232;
}
fn agx(c : vec3f) -> vec3f {
    let to2020 = mat3x3f(vec3f(0.6274, 0.0691, 0.0164), vec3f(0.3293, 0.9195, 0.0880), vec3f(0.0433, 0.0113, 0.8956));
    let from2020 = mat3x3f(vec3f(1.6605, -0.1246, -0.0182), vec3f(-0.5876, 1.1329, -0.1006), vec3f(-0.0728, -0.0083, 1.1187));
    let inset = mat3x3f(vec3f(0.856627153315983, 0.137318972929847, 0.11189821299995), vec3f(0.0951212405381588, 0.761241990602591, 0.0767994186031903), vec3f(0.0482516061458583, 0.101439036467562, 0.811302368396859));
    let outset = mat3x3f(vec3f(1.1271005818144368, -0.1413297634984383, -0.14132976349843826), vec3f(-0.11060664309660323, 1.157823702216272, -0.11060664309660294), vec3f(-0.016493938717834573, -0.016493938717834257, 1.2519364065950405));
    let min_ev = -12.47393; let max_ev = 4.026069;
    var v = inset * (to2020 * c);
    v = clamp((log2(max(v, vec3f(1e-10))) - min_ev) / (max_ev - min_ev), vec3f(0.0), vec3f(1.0));
    v = agx_contrast(v);
    v = outset * v;
    v = pow(max(v, vec3f(0.0)), vec3f(2.2));
    return clamp(from2020 * v, vec3f(0.0), vec3f(1.0));
}
fn to_srgb(c : vec3f) -> vec3f {
    return mix(c * 12.92, 1.055 * pow(max(c, vec3f(0.0)), vec3f(1.0 / 2.4)) - 0.055, step(vec3f(0.0031308), c));
}
` + postExposureWGSL + `
// What the lens sees of the bright: the bloom chain's blurred picture, less
// everything at or below white for the current exposure.
fn bright(uv : vec2f, thr : f32) -> vec3f {
    let inside = step(0.0, uv.x) * step(uv.x, 1.0) * step(0.0, uv.y) * step(uv.y, 1.0);
    return max(textureSampleLevel(bloom, samp, uv, 0.0).rgb - thr, vec3f(0.0)) * inside;
}
// The dirt on the front element: specks of dust as soft discs of several
// sizes, and a broad smear.
fn lens_dirt(uv : vec2f, asp : f32) -> f32 {
    let p = vec2f(uv.x * asp, uv.y);
    var m = 0.0;
    for (var k = 0; k < 3; k++) {
        let scale = 5.0 + 6.0 * f32(k);
        let q = p * scale + 11.3 * f32(k);
        let cell = floor(q);
        let h = hash12s(cell + 2.7 * f32(k));
        let centre = vec2f(0.3 + 0.4 * h, 0.3 + 0.4 * fract(h * 31.7));
        let radius = 0.10 + 0.22 * fract(h * 7.3);
        let disc = 1.0 - smoothstep(radius * 0.75, radius, length(fract(q) - centre));
        m += disc * step(0.45, fract(h * 13.1)) * (0.35 + 0.65 * fract(h * 5.1));
    }
    let i = floor(p * 2.3);
    let f = fract(p * 2.3);
    let u = f * f * (3.0 - 2.0 * f);
    let smear = mix(mix(hash12s(i), hash12s(i + vec2f(1.0, 0.0)), u.x),
                    mix(hash12s(i + vec2f(0.0, 1.0)), hash12s(i + vec2f(1.0, 1.0)), u.x), u.y);
    return clamp(m * 0.5 + smear * smear * 0.35, 0.0, 1.0);
}
// The lens's own light, added before exposure: ghosts and a halo (after
// John Chapman's image-based flare: the bright picture mirrored through
// the centre and repeated along that line, each colour bent a little
// differently), an anamorphic streak, and the dirt.
fn lens(uv : vec2f, asp : f32, e : f32) -> vec3f {
    let thr = 1.15 / max(e, 1e-4);
    var add = vec3f(0.0);
    if (U.high.w > 0.0) {
        // Ghosts come only from what is far brighter than white (a lamp, the
        // sun's disc), not from a bright sky, which would mirror the whole view.
        let thr = thr * 2.6;
        let fuv = vec2f(1.0) - uv;
        let step_v = (vec2f(0.5) - fuv) * 0.42;
        let bend = normalize(step_v + vec2f(1e-5)) * 0.006;
        var ghosts = vec3f(0.0);
        for (var i = 0; i < 4; i++) {
            let g = fuv + step_v * f32(i);
            let w = pow(1.0 - min(length(vec2f(0.5) - g) / 0.7071, 1.0), 5.0);
            ghosts += vec3f(bright(g + bend, thr).r, bright(g, thr).g, bright(g - bend, thr).b) * w;
        }
        // The halo: the bright picture pushed out to a ring round the centre.
        let dir = normalize(vec2f(step_v.x * asp, step_v.y) + vec2f(1e-5));
        let h = fuv + vec2f(dir.x / asp, dir.y) * 0.36;
        let hw = pow(1.0 - min(abs(length(vec2f(0.5) - h) - 0.0) / 0.7071, 1.0), 8.0);
        ghosts += vec3f(bright(h + bend * 2.0, thr).r, bright(h, thr).g, bright(h - bend * 2.0, thr).b) * hw * 0.6;
        add += ghosts * vec3f(0.9, 1.0, 1.1) * U.high.w * 0.16;
    }
    if (U.lift.w > 0.0) {
        var streak = vec3f(0.0);
        // Taps closer together than the bloom's own blur, so the streak is
        // a line and not a row of copies.
        // (and each pixel shifts its taps by its own fraction of a step, which
        // turns what beading is left into grain).
        let jit = hash12s(uv * 913.0) - 0.5;
        for (var k = 1; k <= 10; k++) {
            let o = vec2f((f32(k) + jit) * 0.0176, 0.0);
            let w = 1.0 - f32(k) / 11.0;
            streak += (bright(uv + o, thr) + bright(uv - o, thr)) * w * w;
        }
        add += streak * vec3f(0.55, 0.75, 1.0) * U.lift.w * 0.056;
    }
    if (U.p4.z > 0.0) {
        add += bright(uv, thr) * lens_dirt(uv, asp) * U.p4.z * 1.2;
    }
    return add;
}
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    let uv = in.uv;
    let c = uv - 0.5;
    let dims = vec2f(textureDimensions(scene));
    let asp = dims.x / dims.y;
    let ca = c * vec2f(asp, 1.0);
    let r2 = dot(ca, ca) / (0.25 * (asp * asp + 1.0));   // 0 centre … 1 corner
    // radial chromatic aberration
    let off = c * r2 * U.p2.z;
    var col = vec3f(textureSampleLevel(scene, samp, uv + off, 0.0).r,
                    textureSampleLevel(scene, samp, uv, 0.0).g,
                    textureSampleLevel(scene, samp, uv - off, 0.0).b);
    col = max(col, vec3f(0.0));
    // Ambient occlusion belongs to ambient light: it fades on brightly lit
    // pixels, so sunlit surfaces never get dirty halos; faintly cool.
    let e = exposure();
    var occ = 1.0;
    if (U.p4.x > 0.0) { occ = ao_upsample(uv); }
    let lit = smoothstep(0.16, 0.85, luma(col) * e);
    let a = mix(1.0, occ, U.p4.x * (1.0 - 0.8 * lit));
    col *= mix(vec3f(a), vec3f(1.0), vec3f(0.0, 0.03, 0.07));
    // bloom: an energy-conserving mix
    col = mix(col, textureSampleLevel(bloom, samp, uv, 0.0).rgb, U.p0.w);
    if (U.high.w + U.lift.w + U.p4.z > 0.0) {
        col += lens(uv, asp, e);
    }
    col *= e;
    // the film curve: ACES for punch, pulled toward AgX so highlights roll off to white
    col = mix(aces(col), agx(col), U.p1.w);
    // ---- grade (display-linear) ----
    var l = luma(col);
    col *= mix(U.shadow.rgb, U.high.rgb, smoothstep(0.03, 0.55, l));   // split tone
    col = mix(col, col * col * (3.0 - 2.0 * col), U.shadow.w);          // S-curve
    col = col * (1.0 - max(U.lift.r, max(U.lift.g, U.lift.b))) + U.lift.rgb;
    l = luma(col);
    col = mix(vec3f(l), col, U.p2.x);                                    // saturation
    let vr = smoothstep(0.15, 1.05, r2);
    col *= 1.0 - U.p2.y * vr * vr * (3.0 - 2.0 * vr);                    // vignette
    col = to_srgb(clamp(col, vec3f(0.0), vec3f(1.0)));
    return vec4f(col, dot(col, vec3f(0.299, 0.587, 0.114)));
}
`

// postFinalWGSL: FXAA (the luma is in alpha), a little sharpening, and
// film grain, into the display target.
const postFinalWGSL = `
@group(0) @binding(0) var samp : sampler;
@group(0) @binding(1) var src : texture_2d<f32>;
@group(0) @binding(2) var<uniform> U : PostU;
fn hash12(p : vec2f) -> f32 {
    var p3 = fract(vec3f(p.xyx) * 0.1031);
    p3 += dot(p3, p3.yzx + 33.33);
    return fract((p3.x + p3.y) * p3.z);
}
fn t(uv : vec2f) -> vec4f { return textureSampleLevel(src, samp, uv, 0.0); }
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    let uv = in.uv;
    let px = 1.0 / vec2f(textureDimensions(src));
    let M = t(uv);
    var col = M.rgb;
    let NW = t(uv + vec2f(-1.0, -1.0) * px); let NE = t(uv + vec2f(1.0, -1.0) * px);
    let SW = t(uv + vec2f(-1.0, 1.0) * px);  let SE = t(uv + vec2f(1.0, 1.0) * px);
    let l_min = min(M.a, min(min(NW.a, NE.a), min(SW.a, SE.a)));
    let l_max = max(M.a, max(max(NW.a, NE.a), max(SW.a, SE.a)));
    if (U.p3.y > 0.5 && (l_max - l_min) > max(0.0312, l_max * 0.10)) {
        var dir = vec2f(-((NW.a + NE.a) - (SW.a + SE.a)), (NW.a + SW.a) - (NE.a + SE.a));
        let reduce = max((NW.a + NE.a + SW.a + SE.a) * 0.03125, 0.0078125);
        let rcp = 1.0 / (min(abs(dir.x), abs(dir.y)) + reduce);
        dir = clamp(dir * rcp, vec2f(-8.0), vec2f(8.0)) * px;
        let A = 0.5 * (t(uv + dir * (1.0 / 3.0 - 0.5)) + t(uv + dir * (2.0 / 3.0 - 0.5)));
        let B = A * 0.5 + 0.25 * (t(uv - dir * 0.5) + t(uv + dir * 0.5));
        if (B.a < l_min || B.a > l_max) { col = A.rgb; } else { col = B.rgb; }
    } else {
        // sharpen only where FXAA left the pixel alone
        let blur = (NW.rgb + NE.rgb + SW.rgb + SE.rgb) * 0.25;
        // Keep the sharpened colour inside the sampled neighbourhood.
        // An unbounded unsharp mask outlines a dark crown against a bright sky.
        let lo = min(M.rgb, min(min(NW.rgb, NE.rgb), min(SW.rgb, SE.rgb)));
        let hi = max(M.rgb, max(max(NW.rgb, NE.rgb), max(SW.rgb, SE.rgb)));
        // Allow one display code of headroom so very faint, subpixel
        // details surviving TAA can still gain contrast.
        col = clamp(col + (col - blur) * U.p3.z, lo - 1.0/255.0, hi + 1.0/255.0);
    }
    // film grain: stronger in the mid tones, moving with time
    let n = hash12(in.pos.xy + vec2f(U.p3.x * 61.0, U.p3.x * 37.0)) - 0.5;
    let lum = dot(col, vec3f(0.299, 0.587, 0.114));
    col += n * U.p2.w * (1.0 - 0.6 * abs(lum * 2.0 - 1.0));
    return vec4f(clamp(col, vec3f(0.0), vec3f(1.0)), 1.0);
}
`

// postExposureWGSL: the exposure the eye has adapted to (the 1×1 adapt
// texture bound as adapt), times the set exposure.
const postExposureWGSL = `
fn exposure() -> f32 {
    let a = textureLoad(adapt, vec2i(0, 0), 0).r;
    let e = clamp(pow(U.p0.z / max(a, 1e-4), 0.85), U.p1.x, U.p1.y);
    return U.p0.x * mix(1.0, e, U.p0.y);
}
`

// postDepthWGSL: view-space position from the depth buffer and the
// projection (depth 0…1, right-handed: the camera looks down -z).
const postDepthWGSL = wgsl.Hash + wgsl.Depth + `
fn view_dist(d : f32) -> f32 {
    return depth_dist(d, U.p4.w, U.proj.z, U.proj.w); // U.p4.w > 0: logarithmic depth (Post.LogDepth)
}
// The scene was drawn with its projection offset by U.jit.xy (in NDC), so
// the pixel at uv saw the point that lies at uv less that offset.
fn view_pos(uv : vec2f, z : f32) -> vec3f {
    let ndc = vec2f(uv.x * 2.0 - 1.0, 1.0 - uv.y * 2.0) - U.jit.xy;
    return vec3f(ndc.x / U.proj.x * z, ndc.y / U.proj.y * z, -z);
}
// Where a pixel's point lies on the screen without the jitter, in uv.
fn unjitter(uv : vec2f) -> vec2f { return uv - vec2f(U.jit.x, -U.jit.y) * 0.5; }
`

// postAOWGSL: ambient occlusion at half resolution (the Alchemy / Scalable
// Ambient Obscurance estimator, McGuire et al.): the normal comes from the
// depth buffer's nearer neighbours, the taps spiral out over the projected
// radius with a per-pixel rotation, and each contributes by how far it
// rises above the surface's tangent plane.
const postAOWGSL = `
@group(0) @binding(0) var depth : texture_depth_2d;
@group(0) @binding(1) var<uniform> U : PostU;
` + postDepthWGSL + `
const AO_TAPS = 10;
// The view position of the depth texel under uv: the position is rebuilt
// at that texel's centre, not at uv, or a slanted surface read through
// nearest texels would look stepped and occlude itself.
fn pos_texel(c : vec2i, dims : vec2f) -> vec3f {
    let t = clamp(c, vec2i(0), vec2i(dims) - 1);
    return view_pos((vec2f(t) + 0.5) / dims, view_dist(textureLoad(depth, t, 0)));
}
fn pos_at(uv : vec2f, dims : vec2f) -> vec3f { return pos_texel(vec2i(floor(uv * dims)), dims); }
@fragment fn fs(in : VOut) -> @location(0) vec4f {
    let dims = vec2f(textureDimensions(depth));
    // This half-resolution pixel's depth texel, by integer: its centre sits
    // exactly on a corner between four depth texels, where a UV lookup
    // would pick rows unpredictably and band the result.
    let c0 = min(vec2i(in.pos.xy) * 2, vec2i(dims) - 1);
    let uv = (vec2f(c0) + 0.5) / dims;
    let d0 = textureLoad(depth, c0, 0);
    if (d0 >= 0.99999) { return vec4f(1.0); }   // the sky
    let z0 = view_dist(d0);
    if (z0 > 140.0) { return vec4f(1.0); }
    let P = pos_texel(c0, dims);
    let pl = pos_texel(c0 - vec2i(1, 0), dims); let pr = pos_texel(c0 + vec2i(1, 0), dims);
    let pu = pos_texel(c0 - vec2i(0, 1), dims); let pd = pos_texel(c0 + vec2i(0, 1), dims);
    // The nearer neighbour on each axis: no normals bent across an edge.
    var dx = pr - P;
    if (abs(pl.z - P.z) < abs(pr.z - P.z)) { dx = P - pl; }
    var dy = pd - P;
    if (abs(pu.z - P.z) < abs(pd.z - P.z)) { dy = P - pu; }
    var n = normalize(cross(dx, dy));
    if (dot(n, P) > 0.0) { n = -n; }             // face the camera
    let R = U.p4.y * (0.6 + 0.4 * clamp(z0 / 12.0, 0.0, 1.0));
    let r_uv = clamp(R * U.proj.y / (2.0 * z0), 3.0 / dims.y, 0.14);
    let R2 = R * R;
    let aspect = dims.x / dims.y;
    let rot = ign(in.pos.xy) * 6.2831853;
    var sum = 0.0;
    for (var i = 0; i < AO_TAPS; i++) {
        let a = (f32(i) + 0.5) / f32(AO_TAPS);
        let th = a * 6.2831853 * 3.0 + rot;
        var o = vec2f(cos(th), sin(th)) * a * r_uv;
        o.x /= aspect;
        let uv2 = uv + o;
        let v = pos_at(uv2, dims) - P;
        let vv = dot(v, v);
        let vn = dot(v, n);
        let f = max(R2 - vv, 0.0);
        sum += f * f * f * max((vn - (0.015 + 0.004 * z0)) / (vv + 0.004), 0.0);
    }
    var ao = max(0.0, 1.0 - sum * 5.0 / (R2 * R2 * R2 * f32(AO_TAPS)));
    ao = mix(ao, 1.0, smoothstep(70.0, 140.0, z0));
    return vec4f(ao, ao, ao, 1.0);
}
`

// postAOBlurWGSL: a separable blur that does not cross depth edges.
const postAOBlurWGSL = `
@group(0) @binding(0) var depth : texture_depth_2d;
@group(0) @binding(1) var src : texture_2d<f32>;
@group(0) @binding(2) var<uniform> U : PostU;
` + postDepthWGSL + `
fn blur(frag : vec2f, dir : vec2i) -> vec4f {
    // Integer texels throughout (see the AO pass): this pixel is p in the
    // half-resolution source and 2p in the depth buffer.
    let dmax = vec2i(textureDimensions(depth)) - 1;
    let smax = vec2i(textureDimensions(src)) - 1;
    let p = vec2i(frag);
    let z0 = min(view_dist(textureLoad(depth, min(p * 2, dmax), 0)), 300.0);
    var acc = 0.0; var ws = 0.0;
    for (var i = -3; i <= 3; i++) {
        let q = clamp(p + dir * i, vec2i(0), smax);
        let z = min(view_dist(textureLoad(depth, min(q * 2, dmax), 0)), 300.0);
        let w = (1.0 - abs(f32(i)) * 0.22) * max(0.0, 1.0 - abs(z - z0) / (0.04 * z0 + 0.02));
        acc += textureLoad(src, q, 0).r * w; ws += w;
    }
    var v = textureLoad(src, min(p, smax), 0).r;
    if (ws > 1e-4) { v = acc / ws; }
    return vec4f(v, v, v, 1.0);
}
@fragment fn fs_h(in : VOut) -> @location(0) vec4f { return blur(in.pos.xy, vec2i(1, 0)); }
@fragment fn fs_v(in : VOut) -> @location(0) vec4f { return blur(in.pos.xy, vec2i(0, 1)); }
`
