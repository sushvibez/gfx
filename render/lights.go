package render

// Punctual lights and per-frame environment settings for the 3D renderer
// (DESIGN.md §9). The directional light with its shadow map stays where it
// was — on Begin — and this adds the local lights a level needs (lamps,
// muzzle flashes, neon) plus the frame-wide look: ambient, exposure, tone
// map, height fog and a sky gradient the fog fades into.
//
// A frame holds LightClusterConfig.MaxLights point + spot lights (256 by
// default). Material draws shade each pixel with the lights of its cluster
// (lightcluster.go); the first maxLights of them are also uploaded into one
// storage block, which is what the particles, the rain and the haze's lamps
// loop over. Point lights cast no shadows; a spot light with Shadow set
// does (MaxSpotShadows a frame).

import (
	"unsafe"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// maxLights is how many punctual lights the frame's plain block holds
// (matching the WGSL array): what the particles, the rain and the haze's
// lamps loop over, and what a material pass with LightClusterConfig.Plain
// is held to. The first of the frame's lights go in it, nearest-first being
// the caller's job.
const maxLights = 16

// PointLight is an omnidirectional light with a smooth range cutoff.
type PointLight struct {
	Pos    core.Vec3
	Color  RGBA
	Energy float32 // brightness multiplier (zero = 1)
	Range  float32 // distance at which the light reaches zero (zero = 10)
	// Decay, when above zero, lights surfaces the way Godot's OmniLight3D
	// does: Energy reaches a surface as Energy·d^−Decay inside the same
	// range window (Godot's "attenuation", 1 by default), without the
	// Lambert 1/π, as Godot scales light energy by π. Zero keeps the
	// renderer's own bounded 1/(1+d²). Only surface shading reads it; the
	// lit air, rain and particles keep the renderer's falloff.
	Decay float32
}

// SpotLight is a PointLight restricted to a cone.
type SpotLight struct {
	Pos    core.Vec3
	Dir    core.Vec3 // cone axis, pointing away from Pos
	Color  RGBA
	Energy float32 // zero = 1
	Range  float32 // zero = 10
	Angle  float32 // half-angle of the cone in radians (zero = 0.6)
	// AngleAttenuation softens the cone edge: 0 is a hard edge, larger
	// values fade further in (zero = 0.2).
	AngleAttenuation float32
	// Shadow makes the light cast shadows: the first MaxSpotShadows such
	// lights of a frame get a shadow map each (material draws, unskinned
	// casters); the rest light without one.
	Shadow bool
}

// MaxSpotShadows is how many spot lights can cast shadows in one frame.
const MaxSpotShadows = 4

// The sky map: a depth map looking straight down on skyMapRadius metres
// round the camera, drawn when the frame is wet or rained on, so that
// what has a roof over it stays dry, or when a roof takes skylight
// (FrameSettings.SkyOcclusion).
const (
	skyMapSize   = 1024
	skyMapRadius = 64
	skyMapNear   = 0.5
	skyMapFar    = 320
	// skyMapDepth is the metres one unit of the sky map's depth spans.
	skyMapDepth = skyMapFar - skyMapNear
)

// spotShadowSize is the side of one spot light's shadow map.
const spotShadowSize = 1024

// FrameSettings is the per-frame environment: ambient light, camera
// exposure and tone map, fog and the sky gradient distant fog fades into.
// The zero value is not used directly — SetFrameSettings normalises it, so
// leaving Exposure at 0 still gives exposure 1.
type FrameSettings struct {
	// Ambient is the constant environment term (colour premultiplied by
	// energy); it is modulated by a material's AO channel.
	Ambient RGBA
	// Sun is the directional light's radiance: colour times energy (zero =
	// white at 2.6, the renderer's original sun). A low golden sun is
	// something like {3.4, 2.3, 1.2}. Material draws only.
	Sun RGBA
	// SunSoftness makes the sun's shadow soft the way a real one is (PCSS):
	// crisp where it touches the ground, wider with distance from what
	// casts it. It is the tangent of the light's apparent half-angle,
	// scaled for look: 0 keeps the hard single-tap shadow, 0.02 is a
	// pleasing sun, 0.06 an overcast-soft one. Material draws only.
	SunSoftness float32
	// SkyReflection (0…1) makes surfaces mirror the sky (SkyTop, SkyHorizon
	// and the sun's glow): by Fresnel, sharp on glossy materials and smeared
	// on rough ones. It is the environment's specular light; scene geometry
	// is not reflected. 0 (the default) leaves materials as they were.
	SkyReflection float32
	// SkyAmbient (0…1) shapes the ambient light by direction: from above it
	// is the sky's (SkyTop, SkyHorizon), from the side the horizon's, warmer
	// toward the sun, and from below the sunlit ground's. Its strength,
	// averaged over every direction, stays Ambient's. It is what gives the
	// shaded side of a thing its form. 0 (the default) is Ambient alike from
	// every side.
	SkyAmbient float32
	// SkyLight is the open sky's diffuse light, in Ambient's units (colour
	// times energy), on a surface that faces straight up: it is added to
	// the ambient light, a surface facing sideways takes half of it and one
	// facing down none (the share of the sky it can see), and the
	// material's AO dims it as it dims Ambient. It sets the skylight apart
	// from the sun, so a hazy day (a strong sky, a weak sun) can be lit
	// without lifting downward faces. Material draws only; zero (the
	// default) adds nothing.
	SkyLight RGBA
	// SkyLightSide (0…1; 0 = 0.5) is the share of SkyLight a vertical face
	// takes; a face between up and sideways takes between it and all, one
	// turned down from sideways toward none. 0.5 is a uniform sky over open
	// ground. A hazy sky is far brighter overhead and round the sun than in
	// the half turned from it, and a wall in a street sees buildings and
	// crowns where the low sky would be, beyond what SkyView can reach, so
	// a shaded facade takes well under half what the road does.
	SkyLightSide float32
	// SkyOcclusion (0…1) is how much of SkyLight a roof takes: a point with
	// something drawn above it (by the sky map, a depth map looking down on
	// 64 m round the camera; any opaque material draw, masked ones through
	// their holes) keeps 1-SkyOcclusion of it. SkyOcclusionReach is the
	// radius in metres (zero = 3) of the ring the map is read on round the
	// point (moved out along a wall's normal, so a wall is not its own
	// roof): the shade under a deck or a crown fades out past its edge over
	// about that distance. 0 (the default) draws no sky map for it.
	SkyOcclusion, SkyOcclusionReach float32
	// SunSpecular scales the sun's specular reflection, not its diffuse
	// light (zero = 1). A hazy sun is a glare several degrees across: its
	// bright aureole, mirrored by rough ground at a grazing angle, is a
	// sheen the point sun's lobe alone underestimates once Sun is the
	// disc's weakened direct light. Material draws only.
	SunSpecular float32
	// GroundReflection (0…1) turns a rough surface's sky reflection
	// toward the hemisphere it faces. SkyReflection mirrors the sky's
	// average on anything rough, whichever way it faces, so the underside
	// of a deck or a beam, which faces the ground, shows a sky it cannot
	// see. At 1 a face turned straight down mirrors what a sharp
	// reflection below the horizon shows (SkyHorizon / 4), a wall half
	// that and half the sky, a face turned up the sky alone. 0 (the
	// default) keeps the sky's average on every face. GroundRadiance is
	// that ground's radiance as a fraction of SkyHorizon (0 = 0.25): set
	// it near the real ground's (a shaded road reflects far less than a
	// quarter of the horizon's light), so a soffit over it stays dark.
	GroundReflection, GroundRadiance float32
	// SkySheen is the bright sky round the sun as a rough surface mirrors
	// it, in units of Sun: a Henyey-Greenstein lobe (asymmetry SkySheenG,
	// 0 = 0.7) round the sun's direction, added to the sky's average in a
	// rough reflection (a glossy one mirrors the sky itself), weighted by
	// the surface's Fresnel; a face turned away from the sun gets none. A hazy sun's glow is tens of degrees wide, so
	// a rough road in a cast shadow still shines toward the sun: the sun's
	// shadow does not take this, a roof overhead does (the sky map's ring
	// of SkyOcclusionReach, when SkyOcclusion draws it; see SkySheenReach). 0 (the default)
	// adds nothing. Material draws only.
	SkySheen, SkySheenG float32
	// SkySheenReach (metres; 0 = off) hides the sheen behind what stands
	// near the point toward the glow instead of under a roof only: the sky
	// map is read on four steps out to this distance along the direction
	// between the mirrored ray and the sun, and a step that passes below
	// the top of something there (a row of crowns, a wall) hides it. The
	// map cannot see under a deck, so keep it shorter than the distance to
	// the nearest overhead structure that the low sky shows beneath.
	SkySheenReach float32
	// SkySheenTrace (metres; 0 = off) hides the sheen behind what the
	// picture shows toward the glow: render.Post marches its depth buffer
	// from each surface toward the lobe's centre (between the mirrored ray
	// and the sun) on a few rays out to this distance, and the share that
	// pass behind something (a deck overhead, crowns toward the sun) is
	// taken off the sheen, the frame after. Unlike SkySheenReach it sees
	// under a deck; what is off screen it does not see. It needs a Post
	// connected through View3D (Renderer3D.SetSheenVisibility).
	SkySheenTrace float32
	// SkySheenTraceBias (0…1; 0 = 0.5) aims SkySheenTrace's rays between
	// the mirrored ray (toward 0) and the sun (1): a hazy sun's glow is
	// brightest near the sun, so what hides the sky beside it matters more
	// than what stands in the mirror direction.
	SkySheenTraceBias float32
	// GlowSkyLight (in units of Sun; 0, the default, adds nothing) is the
	// diffuse light of the low sky round a hazy sun on faces turned toward
	// it: such a sky is far brighter there than overhead, so a shaded wall,
	// kerb or hedge facing the sun's azimuth takes much more than the even
	// half of SkyLight. A cosine to the sun's horizontal direction on the
	// vertical part of the face (up and down faces get none; the ground's
	// share stays in SkyLight), not taken by the sun's shadow; with
	// SkySheenTrace, what that trace finds in the way (a deck, crowns)
	// hides it as it hides the sheen. A material takes its Material.GlowSky
	// share of it (none by default; a metal none). It is added inside a
	// probe volume too (a bake's sky has no glow): indoors only that trace
	// keeps it out.
	GlowSkyLight float32
	// SkyView (0…1; 0, the default, is off) dims SkyLight by the share of
	// the sky a point sees past what stands round it out to SkyViewReach
	// metres (zero = 30): the floor of a street between tall buildings, a
	// hedge's foot or the lower part of a wall facing a row of trees take
	// less of the sky's light than an open road or a roof, which the short
	// ring of SkyOcclusion cannot tell. Rays in eight directions at three
	// elevations are marched over the sky map (SkyOcclusion's, 64 m round
	// the camera; drawn when this is on), each weighted by the light it
	// would bring a face turned the point's way. SkyView mixes from no
	// dimming (0) to the full sky-view factor (1), on top of SkyOcclusion.
	// From under a roof only thin things (a deck's slab) block, since the
	// map cannot see beneath it. Material draws only.
	SkyView, SkyViewReach float32
	// SceneReflection (0…1) makes glossy surfaces mirror the scene itself:
	// where the reflected ray meets something on screen, that replaces the
	// sky's reflection (screen-space, traced by render.Post through the
	// depth buffer, so it needs SkyReflection, TonemapHDR and a Post; what
	// is off screen or hidden is not reflected). Opaque material draws
	// carry their mirror strength in the HDR target's alpha.
	SceneReflection float32
	// Temporal makes every term the renderer samples with per-pixel noise
	// (soft shadows, traced occlusion and shadows) draw new noise each
	// frame, for PostSettings.Temporal to average; traced occlusion then
	// sends one ray a pixel, not three. Without that filter it only makes
	// the grain crawl, so set the two together.
	Temporal bool
	// TracedShadows makes the sun's shadow a traced ray instead of a shadow
	// map lookup: each shaded point asks the trace scene (SetTraceScene)
	// whether anything stands between it and the sun, so shadows are exact
	// to the shapes at any distance. SunSoftness still softens them (the
	// ray is jittered across the sun's disc, one ray a pixel, so the
	// penumbra is grainy until something filters it). Material draws only;
	// see docs/notes/raytracing.md.
	TracedShadows bool
	// TracedLightShadows makes every point and spot light cast a traced
	// shadow: a ray from the shaded point to each light that reaches it,
	// through the trace scene. All of them, not the MaxSpotShadows that have
	// a map (SpotLight.Shadow is then not consulted by the surface shader;
	// the haze still reads the maps). With Temporal the ray goes to a point
	// of a small disc at the light, for a soft edge. A light must stand
	// clear of the shapes round it, or they shadow everything it lights.
	TracedLightShadows bool
	// TracedReflections lets mirror-like surfaces reflect what the
	// screen-space reflection (SceneReflection, which this adds to) cannot
	// see: where the mirrored ray leaves the screen or goes behind
	// something, Post traces it through the trace scene and shows the shape
	// it meets in its plain colour (TraceInstance.Color), lit by the sun and
	// the sky. Half resolution, mirror pixels only.
	TracedReflections bool
	// TracedHaze makes the light shafts and the lamps' beams in the haze
	// (Atmosphere.Shafts, Atmosphere.Lamps) ask the trace scene, not the
	// shadow maps, what stands between a point of air and its light: shafts
	// at any distance (the sun's map covers only the ground near the eye),
	// and a beam cut for every lamp, not only the MaxSpotShadows with a map.
	TracedHaze bool
	// TracedBounce adds one bounce of the sun's light: for each surface on
	// screen one ray goes into the hemisphere over it, and if it meets a
	// shape the sun (or the sky) lights, that shape's colour times that
	// light comes back as light on the surface. A sunlit wall then lights
	// the shade beside it, in its own colour. It is traced by Post's bounce
	// pass (at quarter resolution, used a frame later), so it needs a Post
	// (View3D connects them), the shapes' colours (TraceInstance.Color),
	// and Temporal with PostSettings.Temporal: one ray is very grainy.
	// Inside a probe volume (Renderer3D.SetProbes) it adds nothing: a bake
	// holds that bounce, and it comes in across the volume's fade.
	TracedBounce bool
	// TracedAO (0…1) is ambient occlusion from rays: each shaded point
	// sends three short rays into the hemisphere over it and the ambient
	// light dims by how many are stopped, so corners and the ground under
	// things darken by the real geometry around them, on screen or not.
	// TracedAORadius is how far the rays reach, in world units (zero = 3).
	// Use it in place of PostSettings.AO, not with it. It needs the trace
	// scene (SetTraceScene); three rays a pixel leave a fine grain.
	TracedAO, TracedAORadius float32
	// Wetness (0…1) wets every material surface open to the sky: damp
	// surfaces darken and gloss over, and standing water gathers in puddles
	// on level ground (placed by a noise over world x and z, more of them as
	// it rises). With SceneReflection the puddles mirror the scene. What
	// has a roof over it (any opaque material draw above it, within 64 m of
	// the camera) stays dry.
	Wetness float32
	// Rain (0…1) is rain falling on the wet: each drop leaves a pale fleck
	// where it lands, rings spread across the puddles and their mirror
	// ripples (see Atmosphere.Rain for the streaks in the air).
	Rain float32
	// Snow (0…1) fills the air round the camera with falling flakes in
	// place of the rain's drops (particles.Precip), stopped by roofs as the
	// rain is.
	Snow float32
	// Time, in seconds, moves what animates in the shader (Material.Water).
	Time float32
	// Exposure scales linear radiance before the tone map (zero = 1).
	Exposure float32
	// Tonemap: 0 = none (clamp), 1 = filmic, 2 = ACES, TonemapHDR (3) =
	// linear radiance for a Post to display (material draws only: the
	// legacy Draw* calls always write display colour).
	Tonemap int

	Fog struct {
		Enabled bool
		Color   RGBA
		// Density is the extinction per world unit at the fog height.
		Density float32
		// Height is the world Y at which Density applies, and
		// HeightDensity how fast the fog thins going up (0 = uniform).
		Height        float32
		HeightDensity float32
		// AerialPerspective blends the fog colour toward the sky
		// gradient in the view direction (0 = flat fog colour, 1 = full
		// sky).
		AerialPerspective float32
	}

	// SkyTop / SkyHorizon define the gradient used for aerial perspective
	// (and available to callers as a matching clear colour).
	SkyTop, SkyHorizon RGBA
}

// DefaultFrameSettings is what a Renderer3D starts with: neutral ambient,
// exposure 1, ACES tone map, no fog.
func DefaultFrameSettings() FrameSettings {
	fs := FrameSettings{
		Sun:        RGBA{R: sunIntensity, G: sunIntensity, B: sunIntensity, A: 1},
		Ambient:    RGBA{R: 0.05, G: 0.055, B: 0.07, A: 1},
		Exposure:   1,
		Tonemap:    2,
		SkyTop:     RGBA{R: 0.20, G: 0.34, B: 0.60, A: 1},
		SkyHorizon: RGBA{R: 0.62, G: 0.70, B: 0.82, A: 1},
	}
	fs.Fog.Color = RGBA{R: 0.60, G: 0.66, B: 0.76, A: 1}
	return fs
}

// SetFrameSettings installs the environment used by material draws from the
// next Begin. Call it once at setup, or per frame for time-of-day changes.
func (r *Renderer3D) SetFrameSettings(fs FrameSettings) {
	if fs.Exposure <= 0 {
		fs.Exposure = 1
	}
	if fs.Sun.R == 0 && fs.Sun.G == 0 && fs.Sun.B == 0 {
		fs.Sun = RGBA{R: sunIntensity, G: sunIntensity, B: sunIntensity, A: 1}
	}
	if fs.Tonemap < 0 || fs.Tonemap > TonemapHDR {
		fs.Tonemap = 0
	}
	r.settings = fs
}

// FrameSettingsOf returns the current environment settings.
func (r *Renderer3D) FrameSettingsOf() FrameSettings { return r.settings }

// SetPointLights replaces the frame's point lights. Point and spot lights
// together, in that order, are kept up to LightClusterConfig.MaxLights
// (SetLightClusters; 256 by default), and where more of them reach one
// cluster than MaxPerCluster the first in that order are shaded there, so
// put the lights that matter most first. Call before Begin, which packs
// them.
func (r *Renderer3D) SetPointLights(ls []PointLight) {
	r.points = append(r.points[:0], ls...)
}

// SetSpotLights replaces the frame's spot lights; they share the budget
// with SetPointLights.
func (r *Renderer3D) SetSpotLights(ls []SpotLight) {
	r.spots = append(r.spots[:0], ls...)
}

// gpuLight mirrors the WGSL Light struct (64 bytes).
type gpuLight struct {
	PosRange core.Vec4 // xyz position, w range
	Color    core.Vec4 // rgb colour * energy, w kind (0 point, 1 spot)
	DirCos   core.Vec4 // xyz cone axis, w cos(outer half-angle)
	Params   core.Vec4 // x cos(inner half-angle), y shadow slot + 1 (0 = none), z world size of a shadow texel per metre of distance, w PointLight.Decay
}

// lightBlock mirrors the WGSL Lights storage block. In the renderer's
// buffer the frame's kept lights follow it (the material shader's
// Lights.all), up to clusterLightsMax of them.
type lightBlock struct {
	Items  [maxLights]gpuLight
	SpotVP [MaxSpotShadows]core.Mat4 // the shadow-casting spots' view-projections, by slot
	RainVP core.Mat4                 // the sky map's view-projection (all zero when there is none)
}

// packLights flattens the frame's point and spot lights: all that the
// frame keeps into r.lightAll (and r.clusterIn, the same lights as the
// cluster assignment reads them), the first maxLights of them into the GPU
// block. It returns how many the block holds.
func (r *Renderer3D) packLights(dst *lightBlock) int {
	limit := r.clusterCfg.normalized().MaxLights
	r.lightAll, r.clusterIn = r.lightAll[:0], r.clusterIn[:0]
	n := 0 // lights kept
	r.spotShadows = 0
	put := func(l gpuLight, angle float32) {
		if n < limit {
			r.lightAll = append(r.lightAll, l)
			r.clusterIn = append(r.clusterIn, clusterLight{
				Pos: core.V3(l.PosRange.X, l.PosRange.Y, l.PosRange.Z), Range: l.PosRange.W,
				Dir: core.V3(l.DirCos.X, l.DirCos.Y, l.DirCos.Z), Angle: angle,
			})
			n++
		}
	}
	for _, p := range r.points {
		e, rng := p.Energy, p.Range
		if e == 0 {
			e = 1
		}
		if rng <= 0 {
			rng = 10
		}
		put(gpuLight{
			PosRange: core.V4(p.Pos.X, p.Pos.Y, p.Pos.Z, rng),
			Color:    core.V4(p.Color.R*e, p.Color.G*e, p.Color.B*e, 0),
			DirCos:   core.V4(0, -1, 0, -1),
			Params:   core.V4(-1, 0, 0, max(p.Decay, 0)),
		}, 0)
	}
	for _, s := range r.spots {
		e, rng := s.Energy, s.Range
		if e == 0 {
			e = 1
		}
		if rng <= 0 {
			rng = 10
		}
		ang := s.Angle
		if ang <= 0 {
			ang = 0.6
		}
		soft := s.AngleAttenuation
		if soft <= 0 {
			soft = 0.2
		}
		d := s.Dir
		if d.Length() < 1e-6 {
			d = core.V3(0, -1, 0)
		}
		d = d.Normalize()
		outer := math32.Cos(ang)
		inner := math32.Cos(max(ang*(1-soft), 0))
		var slot, texel float32
		if s.Shadow && r.spotShadows < MaxSpotShadows && n < limit {
			// The map covers the whole cone: a square frustum just wider
			// than it, from close under the lamp out to its range.
			fov := min(2*ang+0.08, 2.9)
			up := core.V3(0, 1, 0)
			if d.Y > 0.99 || d.Y < -0.99 {
				up = core.V3(1, 0, 0)
			}
			vp := core.Mat4Perspective(fov, 1, max(rng*0.01, 0.05), rng).Mul(core.Mat4LookAt(s.Pos, s.Pos.Add(d), up))
			dst.SpotVP[r.spotShadows] = vp
			r.spotShadows++
			slot, texel = float32(r.spotShadows), 2*math32.Tan(fov/2)/spotShadowSize
		}
		put(gpuLight{
			PosRange: core.V4(s.Pos.X, s.Pos.Y, s.Pos.Z, rng),
			Color:    core.V4(s.Color.R*e, s.Color.G*e, s.Color.B*e, 1),
			DirCos:   core.V4(d.X, d.Y, d.Z, outer),
			Params:   core.V4(inner, slot, texel, 0),
		}, ang)
	}
	n = min(n, maxLights)
	copy(dst.Items[:], r.lightAll[:n])
	for i := n; i < maxLights; i++ {
		dst.Items[i] = gpuLight{}
	}
	return n
}

// SetLightClusters sets the grid the lights are assigned to and its
// budgets (zero fields take DefaultLightClusterConfig's), from the next
// Begin. Call it between frames: a grid that needs more room than any
// before it makes the buffer and the material bind groups anew.
func (r *Renderer3D) SetLightClusters(cfg LightClusterConfig) {
	cfg = cfg.normalized()
	r.clusterCfg = cfg
	if r.clusterBuf != nil && cfg.bufferSize() <= r.clusterBuf.Size() {
		return
	}
	rel(r.clusterBuf)
	r.clusterBuf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, cfg.bufferSize())
	if r.minstBuf != nil {
		r.rebuildMDraws() // the material bind groups hold the buffer
	}
}

// LightClusters returns the grid and the budgets in force: what was set,
// with its defaults filled in and its limits applied (a very fine grid
// lowers MaxPerCluster).
func (r *Renderer3D) LightClusters() LightClusterConfig { return r.clusterCfg.normalized() }

// LightStats reports what the last Begin did with the frame's lights: how
// many it was given, kept and culled, and how full the clusters are.
func (r *Renderer3D) LightStats() LightStats { return r.lightStats }

// What a frame's material pixels do about point and spot lights (the
// frame block's cloud_sun.w).
const (
	lightsNone      = 0 // the frame has none
	lightsClustered = 1 // the list of the pixel's cluster
	lightsHeat      = 2 // as clustered, and the pixel shows how full its list is
)

// uploadLights writes the plain block and, after it, the frame's kept
// lights for the clusters' lists to index, in one write.
func (r *Renderer3D) uploadLights() {
	block := unsafe.Slice((*byte)(unsafe.Pointer(&r.lights)), unsafe.Sizeof(r.lights))
	if len(r.lightAll) == 0 {
		r.queue.WriteBuffer(r.lightBuf, 0, block)
		return
	}
	r.lightBytes = append(r.lightBytes[:0], block...)
	r.lightBytes = append(r.lightBytes, unsafe.Slice((*byte)(unsafe.Pointer(&r.lightAll[0])), len(r.lightAll)*int(unsafe.Sizeof(gpuLight{})))...)
	r.queue.WriteBuffer(r.lightBuf, 0, r.lightBytes)
}

// clusterLights assigns the frame's kept lights (packLights) to the
// clusters of this view and uploads that. It returns what the frame's
// pixels are to do: with no light nothing, and then nothing of the
// clusters is uploaded or read.
func (r *Renderer3D) clusterLights(viewProj core.Mat4, eye core.Vec3) float32 {
	submitted := len(r.points) + len(r.spots)
	cfg := r.clusterCfg.normalized()
	if len(r.lightAll) == 0 && !cfg.Heat {
		r.lightStats = LightStats{Submitted: submitted, Dropped: submitted}
		return lightsNone
	}
	if cfg.Plain {
		r.clusters.assignAll(cfg, len(r.clusterIn))
	} else {
		r.clusters.assign(cfg, viewProj, eye, r.clusterIn)
	}
	r.clusters.Stats.Submitted, r.clusters.Stats.Dropped = submitted, submitted-len(r.lightAll)
	r.lightStats = r.clusters.Stats
	r.clusterWords = r.clusters.pack(r.clusterWords)
	r.queue.WriteBuffer(r.clusterBuf, 0, unsafe.Slice((*byte)(unsafe.Pointer(&r.clusterWords[0])), 4*len(r.clusterWords)))
	if cfg.Heat {
		return lightsHeat
	}
	return lightsClustered
}
