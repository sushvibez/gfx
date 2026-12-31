package render

import (
	"github.com/chewxy/math32"

	"cmp"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/wgsl"
)

// Renderer3D is the 3D renderer (DESIGN.md §9): depth-tested, back-culled
// forward rendering of indexed meshes with Cook-Torrance PBR shading
// (metallic/roughness), one directional light with a shadow map, and
// per-draw data in an instance-indexed storage buffer. The legacy Draw*
// calls take the original shader, one instance a draw; DrawMaterial and
// DrawInstanced take the material pipelines (material.go, lights.go):
// texture sets, point and spot lights assigned to clusters (256 a frame by
// default, lightcluster.go), of which MaxSpotShadows spot lights may cast
// shadows, and HDR output for Post.
//
// Render records the depth-only passes whose maps may have changed
// (shadowcache.go: the directional light's, one per shadow-casting spot
// light, the sky map when the frame needs one), then the main pass
// sampling them.
type Renderer3D struct {
	// KeepDepth stores the depth buffer after Render instead of discarding
	// it, for what reads it afterwards (Post's ambient occlusion). The
	// depth target then needs TextureBinding; View3D sets this for its Post.
	KeepDepth bool
	// Cull leaves static draws wholly outside the camera's frustum out of
	// the main pass (cull.go); CullStats says what it saved. Off by
	// default, so a frame can be compared with and without it.
	Cull bool
	// OptimizeModels makes BuildModel order each primitive's triangles for
	// the vertex cache and its vertices for fetch (OptimizeMesh) before
	// upload; joints and weights follow their vertices. Blended primitives
	// are left alone. Off by default: the picture is the same triangles,
	// but a model's Mesh no longer has the document's vertex numbers and
	// triangle order (the dissolve of DrawFaded, which picks triangles by
	// number, takes other triangles), and triangles of one primitive at
	// exactly equal depth may swap which is seen.
	OptimizeModels bool
	// ModelMaterials sends every model primitive through the material
	// pipelines, as an HDR camera does (FrameSettings.Tonemap =
	// TonemapHDR). A primitive without maps otherwise takes the plain
	// path, which point and spot lights do not light, which reads no
	// baked light (SetProbes) and which casts into no spot's shadow map;
	// a CPU-skinned primitive keeps the plain path either way. Off by
	// default: the two paths shade differently. A scene with lamps or
	// with probes wants it on.
	ModelMaterials bool

	// LODBias multiplies the projected size of every model with levels of
	// detail before it is compared with the model's thresholds
	// (modellod.go): above 1 keeps finer levels to a greater distance,
	// below 1 gives them up sooner (a quality tier's QualityBudget.LODBias).
	// 0 means 1. ShadowLODBias 1 casts shadows from the level after the one
	// drawn (0: from the same). LODDebug tints models by their level
	// (LODDebugColor).
	LODBias       float32
	ShadowLODBias int
	LODDebug      bool
	lodStats      LODStats
	// caster is the mesh the next queued draw casts its shadow from when
	// that is not the mesh it is drawn with (Model.draw sets and clears it).
	caster *Mesh

	// DeferRain leaves the rain (FrameSettings.Rain) out of Render: the
	// caller draws it afterwards with RenderRain, over the finished picture.
	DeferRain bool

	// lastLightVP is the sun's shadow matrix as of the last Begin (Post's
	// light shafts read the shadow map with it).
	lastLightVP core.Mat4
	// lastLightCount is how many lights the last Begin packed.
	lastLightCount int

	device    *gpu.Device
	queue     *gpu.Queue
	pipeline  *gpu.RenderPipeline
	shadowPL  *gpu.RenderPipeline
	linePL    *gpu.RenderPipeline  // line-list twin of pipeline (DrawLines)
	lineBind  *gpu.BindGroup       // group 0 for linePL (auto layouts are per pipeline)
	lineWhite *gpu.BindGroup       // group 1: the white texture, for linePL
	layout    *gpu.BindGroupLayout // main group 0
	shLayout  *gpu.BindGroupLayout // shadow group 0
	texLayout *gpu.BindGroupLayout // group 1: sampler + texture
	sampler   *gpu.Sampler
	white     *Image3D // 1x1 white for untextured draws

	shadowMap     *gpu.Texture
	shadowSize    int // the sun's map, texels a side (SetShadowMapSize)
	shadowView    *gpu.TextureView
	shadowSampler *gpu.Sampler

	bind       *gpu.BindGroup
	shadowBind *gpu.BindGroup
	frame      *gpu.Buffer   // per-frame uniforms
	viewProj   core.Mat4     // the camera's, as given to Begin (Jitter offsets it)
	movers     moverSet      // where things move by themselves this frame (movers.go)
	mover      moverAcc      // the one being gathered
	frustum    [6][4]float32 // viewProj's planes, for culling (cull.go)
	cullStats  CullStats
	draws      *gpu.Buffer // per-draw array, instance-indexed
	format     gpu.TextureFormat

	// ---- GPU skinning (gpuskin.go) ----
	// Skinned twins of both pipeline families, built lazily on the first
	// skinned draw. skinFailed latches a device refusal so the model layer
	// falls back to CPU skinning instead of retrying every frame.
	skinFailed         bool
	skinPL             *gpu.RenderPipeline
	skinShadowPL       *gpu.RenderPipeline
	skinLayout         *gpu.BindGroupLayout // skinned main group 0
	skinTexLayout      *gpu.BindGroupLayout // skinned main group 1
	skinPalLayout      *gpu.BindGroupLayout // skinned main group 2 (palette)
	skinShLayout       *gpu.BindGroupLayout // skinned shadow group 0
	skinShPalLayout    *gpu.BindGroupLayout // skinned shadow group 1 (palette)
	skinBind           *gpu.BindGroup
	skinShadowBind     *gpu.BindGroup
	matSkinShadowPL    *gpu.RenderPipeline
	matSkinShLayout    *gpu.BindGroupLayout
	matSkinShPalLayout *gpu.BindGroupLayout
	matSkinShadowBind  *gpu.BindGroup
	matPalLayout       [matVariants]*gpu.BindGroupLayout // skinned variants only
	pal                framePalettes                     // the frame's joint palettes, one buffer

	items   []drawItem
	pickTag int // stamp applied to queued draws (SetPickTag); -1 = untagged

	lineRoom bool // SetLineRoom

	// Cached shared unit primitives (owned by the renderer).
	unitCube     *Mesh
	unitSphere   *Mesh
	unitCylinder *Mesh
	unitCone     *Mesh
	unitPlane    *Mesh
	data         []float32

	shadowCenter core.Vec3
	shadowRadius float32
	camPos       core.Vec3

	// ---- material pass (material.go, lights.go, matshader.go) ----
	// Four pipeline variants indexed by matVariant(blend, doubleSided);
	// each carries its own auto-derived layouts, so bind groups are built
	// per variant (an "auto" pipeline layout is only compatible with the
	// pipeline it came from).
	matPL [matVariants]*gpu.RenderPipeline
	// Pipeline warming (warm.go): OnPipeline hears every material
	// pipeline built after start-up; warming marks WarmMaterials' builds.
	OnPipeline             func(PipelineEvent)
	warming                bool
	pipesWarm, pipesOnPath int
	matLayout              [matVariants]*gpu.BindGroupLayout
	matTexLayout           [matVariants]*gpu.BindGroupLayout
	matBind                [matVariants]*gpu.BindGroup
	matShadowPL            *gpu.RenderPipeline
	matShLayout            *gpu.BindGroupLayout
	matShadowBind          *gpu.BindGroup
	// The masked shadow pipeline (vs_shadow_mask/fs_shadow_mask): its
	// group 0 bound once per depth pass (the sun, each spot, the sky:
	// maskSun, maskSpot+i, maskSky) and group 1 the material's base colour
	// (Material.maskBind).
	matMaskPL     *gpu.RenderPipeline
	matMaskLayout *gpu.BindGroupLayout
	matMaskTex    *gpu.BindGroupLayout
	matMaskBinds  [maskSky + 1]*gpu.BindGroup
	// Spot-light shadows: a depth map per slot, and for its pass a copy of
	// the frame block whose light matrix is that spot's.
	spotMaps    [MaxSpotShadows]*gpu.Texture
	spotViews   [MaxSpotShadows]*gpu.TextureView
	spotFrames  [MaxSpotShadows]*gpu.Buffer
	spotBinds   [MaxSpotShadows]*gpu.BindGroup
	spotShadows int // how many slots this frame uses
	// The sky map (what is open to the rain), drawn like a spot's shadow.
	skyMap   *gpu.Texture
	skyView  *gpu.TextureView
	skyFrame *gpu.Buffer
	// Whether the maps have their size yet (shadowmaps.go).
	sunSized, skySized bool
	spotSized          [MaxSpotShadows]bool
	skyBind            *gpu.BindGroup
	skyOn              bool
	// The trace scene (trace.go): the BVH and its shapes, for traced light.
	traceNodes, traceInsts *gpu.Buffer
	traceTris              *gpu.Buffer // the trace scene's mesh triangles
	traceMeshes            bool        // the trace scene holds meshes
	traceShapes            int
	noiseFrame             int              // FrameSettings.Temporal's counter
	renderW, renderH       int              // the target's size, when told (SetRenderSize)
	bounceView             *gpu.TextureView // Post's bounce pass result (not owned)
	sheenView              *gpu.TextureView // Post's sheen visibility pass result (not owned)
	cloudShadow            CloudShadowMap   // Post's cloud shadow on the ground; View is cloudCopy's when the copy works
	// cloudCopy is the renderer's own copy of the cloud shadow map: every
	// group binds it, so a renderer shared by views whose Posts each have
	// their own map never rebuilds them as it goes from view to view
	// (SetCloudShadow).
	cloudCopy       postTex
	cloudCopyPl     *gpu.RenderPipeline
	cloudCopyBG     *gpu.BindGroup
	cloudCopySrc    *gpu.TextureView
	cloudCopySerial uint64 // the CloudShadowMap.Serial the copy was made at
	cloudCopyErr    error
	// The rain pass (rain.go), built the first time it rains.
	rainPL     *gpu.RenderPipeline
	rainBind   *gpu.BindGroup
	rainFailed bool
	// The particles (particles3d.go), built the first time there are any,
	// and the GPU emitters (emitter3d.go).
	pt         particlePass
	em         emitterPass
	sunDir     core.Vec3 // toward the sun, this frame
	lastRainVP core.Mat4
	// The material draws' two storage buffers: an instance record per
	// instance (minst) and a record per material the frame draws with
	// (mmats); see matInst and matRec.
	minstBuf   *gpu.Buffer
	mmatBuf    *gpu.Buffer
	lightBuf   *gpu.Buffer
	mipSampler *gpu.Sampler
	flatNormal *Image3D // 1x1 (0.5,0.5,1) tangent-space "no bump"
	black      *Image3D // 1x1 black for the emissive fallback

	mitems   []matItem
	minst    []matInst // the frame's instance records, in the order queued
	mmats    []matRec  // the frame's material table
	matStamp uint64    // this Begin's number: whose records the materials' indices name
	settings FrameSettings
	points   []PointLight
	spots    []SpotLight
	lights   lightBlock
	// The clustered lights (lightcluster.go): the frame's kept lights as
	// the GPU and the assignment read them, the assignment, and the buffer
	// the material shader reads it from.
	lightAll     []gpuLight
	clusterIn    []clusterLight
	clusterCfg   LightClusterConfig
	clusters     lightClusters
	clusterWords []uint32
	lightBytes   []byte // uploadLights' scratch
	clusterBuf   *gpu.Buffer
	lightStats   LightStats
	// The baked indirect light (probes.go, probegpu.go).
	probes probeState
	// order is the material draw list as it is drawn (orderDraws): the
	// first opaque entries are the opaque items, the rest the blended ones.
	order  []int
	opaque int
	keys   []drawKey // orderDraws' scratch

	// noDrawSort leaves the opaque material draws in the order they were
	// queued, and noStateFilter makes the draw loops set every buffer and
	// group for every draw, as they did before: the tests' "before".
	noDrawSort, noStateFilter bool
	// noShadowIndex makes the depth-only passes draw with each mesh's own
	// index buffer, as they did before Mesh.sbuf.
	noShadowIndex bool

	// sc knows what each depth map holds, so a pass that would draw the
	// same again is left out (shadowcache.go); noShadowCache draws every
	// pass every frame, as before.
	sc            shadowCache
	noShadowCache bool
	// noInstCull keeps every instanced draw in every depth pass, as before
	// they were culled by their union box (matItem.blo): the tests' switch
	// that shows the cull leaves the pictures as they were.
	noInstCull bool

	// defaultMat is what a draw with a nil material uses; the renderer
	// owns its bind groups and releases them in Release.
	defaultMat Material

	grid gridPass

	// vel is the frame's motion vectors (velocity.go): the target a Post
	// asked the main pass to write them into, and what the frame before
	// drew, to tell how far each thing moved. motionKey names the draws of
	// a model, which have no mesh and material pair of their own.
	vel       velocityState
	motionKey uint64
	motionCut bool // the draws queued now were teleported (Teleported)
}

// matVariants is the number of material pipeline variants: opaque/blended
// crossed with back-face-culled/double-sided crossed with static/skinned,
// and each of those again writing motion vectors beside the colour
// (matVelBit, velocity.go). The four static variants are built eagerly by
// initMaterialPass; the skinned ones (matSkinBit) and all that write
// motion are built on demand by ensureMatVariant.
const matVariants = 16

// matSkinBit marks the skinned half of the variant space.
const matSkinBit = 4

func matVariant(blend, doubleSided, skinned bool) int {
	v := 0
	if blend {
		v |= 2
	}
	if doubleSided {
		v |= 1
	}
	if skinned {
		v |= matSkinBit
	}
	return v
}

// matItem is one queued material draw: a mesh, its material, and the range
// of instance records it occupies in the frame's list (more than one for
// DrawInstanced, which issues a single instanced draw call).
type matItem struct {
	mesh    *Mesh
	mat     *Material
	base    int // first instance index
	count   int // instance count
	variant int
	depth   float32 // view depth of the first instance, for blend sorting
	model   core.Mat4
	tag     int
	hidden  bool // outside the view's frustum: left out of the main pass (cull.go)
	mask    bool // casts its shadow through its base colour's holes (fs_shadow_mask)
	noCast  bool // a sea: left out of every depth pass (shadowSignatures marks it out)
	// An instanced draw's world box: around every instance's bounds, a
	// little larger. boxed says there is one (more than one instance of a
	// mesh that has bounds); the depth passes cull the draw by it.
	blo, bhi core.Vec3
	boxed    bool

	// GPU skinning: the primitive's joint/weight vertex buffer (slot 1)
	// and its joint palette (in the frame's buffer, bound at group 2).
	// nil = static geometry.
	sattrs *gpu.Buffer
	spal   *skinPalette

	// caster is the mesh the depth passes draw in place of mesh (a coarser
	// level of detail, Renderer3D.ShadowLODBias); nil: mesh.
	caster *Mesh

	// motion names the draw from frame to frame for the motion vectors
	// (velocity.go): a model's primitive; 0 = by its mesh and material.
	motion uint64
	// cut: the draw's place a frame ago is not comparable (Teleported).
	cut bool
}

// Image3D is a texture usable as a 3D base-color map.
type Image3D struct {
	tex  *gpu.Texture
	view *gpu.TextureView
	bind *gpu.BindGroup
	// sbind is the same texture bound for the SKINNED legacy pipeline,
	// whose auto-derived group-1 layout is its own object. Built on demand
	// (skinImageBind), nil until a skinned draw uses the image.
	sbind *gpu.BindGroup
	// holes: some texel's alpha is below 1, so a masked material over
	// this map casts its shadow through the holes (matItem.mask).
	holes bool
	// levels is the texture's mip count (1: NewImage3D). An image with a
	// chain is bound with the trilinear sampler in every pipeline.
	levels int
	sigid  uint64 // its number in the depth passes' signatures (shadowcache.go)
}

// hasHoles reports whether any texel of RGBA8 pixels is less than opaque.
func hasHoles(rgba []byte) bool {
	for i := 3; i < len(rgba); i += 4 {
		if rgba[i] < 255 {
			return true
		}
	}
	return false
}

func (i *Image3D) Release() {
	i.bind.Release()
	rel(i.sbind)
	i.view.Release()
	i.tex.Release()
}

// Vertex3D is the mesh vertex layout: position + normal + texcoord +
// tangent. Tan is the tangent-space basis normal mapping needs: xyz is the
// unit tangent (the +U direction on the surface) and w the handedness
// (+1/-1) that orients the bitangent. NewMesh fills it in from the UV
// parametrisation when a mesh source leaves it zero; a zero tangent is
// legal and makes the material shader fall back to a screen-space
// derivative frame.
//
// Color tints the vertex in the material pipelines (DrawMaterial,
// DrawInstanced, models): the material's base colour is multiplied by it,
// interpolated across the triangle, so one mesh and one draw can carry
// many paints, a wall's grime toward its foot, a field's change from
// grass to earth. Make it with Tint. The zero value is no tint (white), so
// meshes that never set it draw as before; the plain pipelines (Draw,
// DrawLambert, DrawPBR, …) ignore it.
type Vertex3D struct {
	Pos    core.Vec3
	Normal core.Vec3
	U, V   float32
	Tan    core.Vec4
	Color  [4]uint8
}

// Tint is a linear colour as a Vertex3D.Color. The bytes hold the square
// root of each channel (the shader squares them), so dark tints keep their
// steps in eight bits; alpha is 255, which marks the colour as set.
func Tint(r, g, b float32) [4]uint8 {
	q := func(v float32) uint8 {
		return uint8(math32.Sqrt(min(max(v, 0), 1))*255 + 0.5)
	}
	return [4]uint8{q(r), q(g), q(b), 255}
}

// Mesh is GPU-resident indexed geometry; build with NewMesh. The CPU-side
// vertices/indices are retained for ray picking (see pick.go), along with
// the model-space AABB used as the pick broad phase.
type Mesh struct {
	vbuf    *gpu.Buffer
	ibuf    *gpu.Buffer
	indices int

	verts      []Vertex3D
	idx        []uint32
	bmin, bmax core.Vec3
	lines      bool // indices are segment pairs (NewLines)

	// sbuf is the index buffer of the depth-only passes (shadowindex.go):
	// the same triangles, every corner on the first vertex at its
	// position. nil when that names no fewer vertices than ibuf does.
	// shadowStale: the vertex buffer holds positions the indices were not
	// made from (a dissolve), so the depth passes use ibuf.
	sbuf        *gpu.Buffer
	shadowStale bool

	// For the depth passes' signatures (shadowcache.go): the mesh's
	// number, and how many times its vertices were rewritten.
	sigid   uint64
	version uint32

	// Its rank among the frame's meshes (Renderer3D.orderDraws).
	orderStamp uint64
	orderRank  int32

	// For picking (pick.go): the vertices the buffer holds once they are
	// not verts (uploadVerts), a skinned primitive's joints and weights
	// (one per vertex, the slices newMesh was given), and what a pick has
	// built for the mesh.
	shown   []Vertex3D
	joints  [][4]uint16
	weights [][4]float32
	pick    *meshPick
}

// Bounds returns the mesh's model-space AABB.
func (m *Mesh) Bounds() (lo, hi core.Vec3) { return m.bmin, m.bmax }

// Stats returns the vertex and triangle counts.
func (m *Mesh) Stats() (verts, tris int) { return len(m.verts), len(m.idx) / 3 }

func (m *Mesh) Release() {
	m.vbuf.Release()
	m.ibuf.Release()
	if m.sbuf != nil {
		m.sbuf.Release()
		m.sbuf = nil
	}
}

type drawItem struct {
	mesh   *Mesh
	img    *Image3D
	model  core.Mat4 // retained for ray picking
	tag    int       // pick tag (SetPickTag); -1 = untagged
	lines  bool      // drawn with the line pipeline; never picked, never shadowed
	hidden bool      // outside the view's frustum: left out of the main pass (cull.go)

	// GPU skinning: the primitive's joint/weight vertex buffer (slot 1)
	// and its joint palette (in the frame's buffer, bound at group 2).
	// nil = static geometry.
	sattrs *gpu.Buffer
	spal   *skinPalette

	// caster is the mesh the depth passes draw in place of mesh (a coarser
	// level of detail, Renderer3D.ShadowLODBias); nil: mesh.
	caster *Mesh
}

// frameUniforms mirrors the WGSL Frame struct (frameWGSL in matshader.go).
// The first four members are the original 160-byte layout the legacy shader
// reads; the rest is the environment the material pass adds.
type frameUniforms struct {
	ViewProj   core.Mat4
	LightVP    core.Mat4
	LightDir   core.Vec4 // xyz normalized, w sun intensity
	CamPos     core.Vec4
	Ambient    core.Vec4 // rgb ambient radiance, w exposure
	FogColor   core.Vec4 // rgb, w density
	FogParams  core.Vec4 // height, height density, aerial perspective, enabled
	SkyTop     core.Vec4 // rgb, w how far the ambient light follows the sky
	SkyHorizon core.Vec4
	Misc       core.Vec4 // tonemap mode, light count
	Sun        core.Vec4 // rgb the sun's radiance (colour times energy)
	Env        core.Vec4 // sky reflection strength, time in seconds
	View       core.Vec4 // x, y the render target's size in pixels (SetRenderSize; zero when not told), z snow, w SkyLightSide
	RT         core.Vec4 // x what is traced (1 the sun's shadow, 2 the lights' shadows, added), y traced occlusion's strength, z its reach, w the sun jitter's half-angle
	SkyLight   core.Vec4 // rgb the sky's light on an upward face (SkyLight), w SkyOcclusion
	SkyOccl    core.Vec4 // x SkyOcclusion's reach in metres, y SunSpecular, z GroundReflection, w GroundRadiance
	Sheen      core.Vec4 // x SkySheen, y SkySheenG, z SkySheenReach, w 1 when SkySheenTrace reads Post's sheen pass (white until it has drawn)
	Cloud      core.Vec4 // the clouds' ground shadow map: xy its corner's x and z, z its side, w its strength (0: none)
	CloudSun   core.Vec4 // xy sun.xz / sun.y, z the ground's y; w what material pixels do about point and spot lights (lightsNone, …)
	Glow       core.Vec4 // x GlowSkyLight, y SkyView, z SkyViewReach in metres, w the sky map's depth range in metres
}

// sunIntensity is the directional light's radiance, matching the constant
// the original PBR shader hard-coded.
const sunIntensity = 2.6

const shadowMapSize = 2048

const shader3D = frameWGSL + wgsl.CloudShadow + `
struct Draw {
    model : mat4x4f,
    color : vec4f,
    params : vec4f, // metallic, roughness (below 0: with room for lines), shade mode (0 pbr, 1 unlit, 2 lambert, 3 lambert unshadowed), ambient
}
@group(0) @binding(0) var<storage, read> frame : Frame;
@group(0) @binding(1) var<storage, read> draws : array<Draw>;
@group(0) @binding(2) var shadow_samp : sampler_comparison;
@group(0) @binding(3) var shadow_tex : texture_depth_2d;
@group(0) @binding(4) var cloud_tex : texture_2d<f32>;

@group(1) @binding(0) var samp : sampler;
@group(1) @binding(1) var tex : texture_2d<f32>;

struct VSOut {
    @builtin(position) pos : vec4f,
    @location(0) world : vec3f,
    @location(1) normal : vec3f,
    @location(2) uv : vec2f,
    @location(3) @interpolate(flat) draw_id : u32,
}

fn world_pos(pos : vec3f, iid : u32) -> vec4f {
    return draws[iid].model * vec4f(pos, 1.0);
}

// line_room moves a mesh away from the eye by as much as lines on it need to
// be drawn whole (SetLineRoom), and gives its new depth in the clip space of
// clip, where it stays in its place. A line's pixel takes its depth from the
// line, up to half a pixel beside the pixel's middle, where the face may be
// nearer: by a pixel's width times the face's slope. So a face goes back by
// that, and by half a pixel for places that are not quite on it. What lies a
// pixel behind it or more stays hidden, however steep the face is.
fn line_room(world : vec3f, normal : vec3f, clip : vec4f) -> f32 {
    let vp = frame.view_proj;
    let up = vec3f(vp[0].y, vp[1].y, vp[2].y);
    var ahead = vec3f(vp[0].w, vp[1].w, vp[2].w);
    var ray = vec3f(0.0); // to the point, as long as it goes ahead by 1
    if (dot(ahead, ahead) > 1e-12) {
        ahead = normalize(ahead);
        let to = world - frame.cam_pos.xyz;
        ray = to / max(dot(to, ahead), 1e-20);
    } else { // no perspective
        ahead = normalize(vec3f(vp[0].z, vp[1].z, vp[2].z));
        ray = ahead;
    }
    let pixel = 2.0 * clip.w / (length(up) * select(frame.view.y, 1000.0, frame.view.y < 1.0));
    // Seen from the edge a face is no wider than a few pixels: no more room.
    let across = length(normal - ahead * dot(normal, ahead));
    let slope = min(across / max(abs(dot(normal, ray)), 1e-6), 32.0);
    let back = vp * vec4f(world + ray * (pixel * (slope + 0.5)), 1.0);
    return min(back.z / back.w, 1.0) * clip.w;
}

@vertex
fn vs(@location(0) pos : vec3f, @location(1) normal : vec3f, @location(2) uv : vec2f,
      @builtin(instance_index) iid : u32) -> VSOut {
    let world = world_pos(pos, iid);
    var out : VSOut;
    out.pos = frame.view_proj * world;
    out.world = world.xyz;
    // Uniform-scale assumption: rotate normals by the model matrix.
    out.normal = (draws[iid].model * vec4f(normal, 0.0)).xyz;
    if (draws[iid].params.y < 0.0 && out.pos.w > 0.0) {
        out.pos.z = line_room(world.xyz, normalize(out.normal), out.pos);
    }
    out.uv = uv;
    out.draw_id = iid;
    return out;
}

// Depth-only vertex stage for the shadow pass.
@vertex
fn vs_shadow(@location(0) pos : vec3f, @location(1) normal : vec3f, @location(2) uv : vec2f,
             @builtin(instance_index) iid : u32) -> @builtin(position) vec4f {
    return frame.light_vp * world_pos(pos, iid);
}

const PI = 3.14159265;

fn shadow_factor(world : vec3f, n_dot_l : f32) -> f32 {
    let sc = frame.light_vp * vec4f(world, 1.0);
    let uv = vec2f(sc.x * 0.5 + 0.5, -sc.y * 0.5 + 0.5);
    if (any(uv < vec2f(0.0)) || any(uv > vec2f(1.0))) {
        return 1.0; // outside the shadow map: lit
    }
    let bias = clamp(0.002 * (1.0 - n_dot_l) + 0.0006, 0.0005, 0.004);
    return textureSampleCompareLevel(shadow_tex, shadow_samp, uv, sc.z - bias);
}

@fragment
fn fs(in : VSOut) -> @location(0) vec4f {
    let d = draws[in.draw_id];
    let texel = textureSample(tex, samp, in.uv);
    // Alpha cutout: the pipeline is opaque, so transparent texels (hair /
    // foliage cards) are discarded rather than blended. Texture alpha only —
    // a translucent instance color still renders (opaquely) as before.
    if (texel.a < 0.5) {
        discard;
    }
    // Base color textures are sRGB-encoded; shade in linear space.
    let albedo = d.color.rgb * pow(texel.rgb, vec3f(2.2));
    let metallic = d.params.x;
    let roughness = max(abs(d.params.y), 0.05);

    let n = normalize(in.normal);
    let v = normalize(frame.cam_pos.xyz - in.world);
    let l = normalize(-frame.light_dir.xyz);
    let h = normalize(l + v);
    let ndl = max(dot(n, l), 0.0);
    let ndv = max(dot(n, v), 1e-4);
    let ndh = max(dot(n, h), 0.0);
    let hdv = max(dot(h, v), 0.0);

    // Cook-Torrance: GGX distribution, Smith geometry, Schlick fresnel.
    let a = roughness * roughness;
    let a2 = a * a;
    let denom = ndh * ndh * (a2 - 1.0) + 1.0;
    let ndf = a2 / (PI * denom * denom);
    let k = (roughness + 1.0) * (roughness + 1.0) / 8.0;
    let g = (ndv / (ndv * (1.0 - k) + k)) * (ndl / (ndl * (1.0 - k) + k));
    let f0 = mix(vec3f(0.04), albedo, metallic);
    let f = f0 + (vec3f(1.0) - f0) * pow(1.0 - hdv, 5.0);
    let specular = ndf * g * f / (4.0 * ndv * ndl + 1e-4);
    let kd = (vec3f(1.0) - f) * (1.0 - metallic);

    // The sun's shadow, and the clouds' (1 unless SetCloudShadow gave a map).
    let cloud_lit = cloud_shadow_at(cloud_tex, in.world, frame.cloud, frame.cloud_sun);
    let shadow = shadow_factor(in.world, ndl) * cloud_lit;
    let light = vec3f(2.6); // white directional intensity
    let lo = (kd * albedo / PI + specular) * light * ndl * shadow;
    if (d.params.z > 0.5 && d.params.z < 1.5) {
        // Unlit (grids, gizmos, debug draw): the caller's color is already
        // display-space — skip lighting, tone map and gamma.
        return vec4f(d.color.rgb * texel.rgb, d.color.a * texel.a);
    }
    if (d.params.z >= 1.5) {
        // QtQuick3D's DefaultMaterial: diffuse only, no PBR, no tone map
        // and no gamma — the colour is scaled straight by the light term.
        // MEASURED off a Qt render: the unlit side of a white sphere under
        // an ambientColor of 0.2 reads 50/255 and the lit crown clips at
        // 255, which is clamp(0.2 + N·L) in DISPLAY space.
        // A light casts shadows only when asked to (QtQuick3D's
        // DirectionalLight.castsShadow is false by default), so mode 3
        // skips the shadow map entirely.
        var sh = 1.0;
        if (d.params.z < 2.5) { sh = shadow_factor(in.world, ndl) * cloud_lit; }
        let lam = clamp(d.params.w + ndl * sh, 0.0, 1.0);
        return vec4f(d.color.rgb * texel.rgb * lam, d.color.a * texel.a);
    }
    let ambient = albedo * (0.05 + d.params.w);
    var c = ambient + lo;
    // Reinhard tone map + gamma encode for the unorm target.
    c = c / (c + vec3f(1.0));
    c = pow(c, vec3f(1.0 / 2.2));
    return vec4f(c, d.color.a * texel.a);
}` + skinCommonWGSL + "@group(2) " + skinBasesWGSL + `
// Skinned twin of vs: the palette deforms position and normal in mesh
// space, then the ordinary per-draw model matrix places the result. The
// fragment stage is shared, so a skinned actor shades identically to a
// static mesh.
@vertex
fn vs_skin(@location(0) pos : vec3f, @location(1) normal : vec3f, @location(2) uv : vec2f,
           @location(4) joints : vec4<u32>, @location(5) weights : vec4f,
           @builtin(instance_index) iid : u32) -> VSOut {
    let s = skin_matrix(` + legacySkinBase + `, joints, weights);
    let sp = (s * vec4f(pos, 1.0)).xyz;
    let sn = skin_dir((s * vec4f(normal, 0.0)).xyz);
    let world = world_pos(sp, iid);
    var out : VSOut;
    out.pos = frame.view_proj * world;
    out.world = world.xyz;
    out.normal = (draws[iid].model * vec4f(sn, 0.0)).xyz;
    out.uv = uv;
    out.draw_id = iid;
    return out;
}`

// New3D builds the renderer for a target format.
func New3D(device *gpu.Device, queue *gpu.Queue, format gpu.TextureFormat) (*Renderer3D, error) {
	// The device's one set of these (post_cache.go); the skinned base
	// pipeline is made from the same module (ensureLegacySkin).
	base := func(name string, desc gpu.RenderPipelineDesc) (*gpu.RenderPipeline, error) {
		return basePipeline(device, "renderer3d", shader3D, name, format, desc)
	}
	layouts := vertexLayout3D(3)
	pipeline, err := base("solid", gpu.RenderPipelineDesc{
		VertexEntry: "vs", FragmentEntry: "fs",
		Format: format, DepthTest: true, CullBack: true,
		VertexLayouts: layouts,
	})
	if err != nil {
		return nil, err
	}
	shadowPL, err := base("shadow", gpu.RenderPipelineDesc{
		VertexEntry: "vs_shadow",
		DepthTest:   true, CullBack: true,
		VertexLayouts: vertexLayout3D(4),
	})
	if err != nil {
		return nil, err
	}
	linePL, err := base("lines", gpu.RenderPipelineDesc{
		VertexEntry: "vs", FragmentEntry: "fs",
		Format: format, DepthTest: true, Lines: true,
		VertexLayouts: layouts,
	})
	if err != nil {
		return nil, err
	}

	r := &Renderer3D{
		device:        device,
		queue:         queue,
		format:        format,
		pipeline:      pipeline,
		shadowPL:      shadowPL,
		linePL:        linePL,
		layout:        pipeline.BindGroupLayout(0),
		shLayout:      shadowPL.BindGroupLayout(0),
		texLayout:     pipeline.BindGroupLayout(1),
		sampler:       device.CreateSamplerRepeat(true), // tiling UVs; [0,1] UVs unaffected
		shadowSampler: device.CreateComparisonSampler(),
		shadowRadius:  10,
	}
	r.shadowSize = shadowMapSize
	r.makeShadowMaps()
	r.frame = device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, int(unsafe.Sizeof(frameUniforms{})))
	r.white = r.NewImage3D(1, 1, []byte{255, 255, 255, 255}) // before the groups: it stands in for the clouds' shadow map
	r.growDraws(24 * 1024)
	lineTex := linePL.BindGroupLayout(1)
	r.lineWhite = r.device.CreateBindGroup(lineTex,
		gpu.BindGroupEntry{Binding: 0, Sampler: r.sampler},
		gpu.BindGroupEntry{Binding: 1, TextureView: r.white.view},
	)
	lineTex.Release()
	if err := r.initMaterialPass(format); err != nil {
		r.Release()
		return nil, err
	}
	return r, nil
}

// vertexLayout3D is the full Vertex3D layout (position, normal, uv,
// tangent, colour). The legacy pipelines declare only the first three
// attributes; the material pipelines take all five. The colour is at
// location 6: 4 and 5 are the skinned pipelines' joints and weights.
func vertexLayout3D(attrs int) []gpu.VertexLayout {
	all := []gpu.VertexAttr{
		{Format: gpu.VertexFloat32x3, Offset: 0, Location: 0},
		{Format: gpu.VertexFloat32x3, Offset: 12, Location: 1},
		{Format: gpu.VertexFloat32x2, Offset: 24, Location: 2},
		{Format: gpu.VertexFloat32x4, Offset: 32, Location: 3},
		{Format: gpu.VertexUnorm8x4, Offset: 48, Location: 6},
	}
	return []gpu.VertexLayout{{Stride: int(unsafe.Sizeof(Vertex3D{})), Attrs: all[:attrs]}}
}

// initMaterialPass compiles the material shader into its four pipeline
// variants plus a depth-only shadow pipeline, and allocates the per-draw,
// light and fallback-texture resources they need.
func (r *Renderer3D) initMaterialPass(format gpu.TextureFormat) error {
	// The device's one set of these (post_cache.go); the skinned variants are
	// made from the same module (ensureMatSkin).
	base := func(name string, desc gpu.RenderPipelineDesc) (*gpu.RenderPipeline, error) {
		return basePipeline(r.device, "renderer3d-material", shaderMaterial, name, format, desc)
	}
	var err error
	layouts := vertexLayout3D(5)
	for v := range matSkinBit {
		pl, err := base(fmt.Sprint("material ", v), gpu.RenderPipelineDesc{
			VertexEntry: "vs", FragmentEntry: "fs",
			Format: format, DepthTest: true,
			CullBack:      v&1 == 0,
			AlphaBlend:    v&2 != 0,
			VertexLayouts: layouts,
		})
		if err != nil {
			return err
		}
		r.matPL[v] = pl
		r.matLayout[v] = pl.BindGroupLayout(0)
		r.matTexLayout[v] = pl.BindGroupLayout(1)
	}
	r.matShadowPL, err = base("material shadow", gpu.RenderPipelineDesc{
		VertexEntry: "vs_shadow",
		DepthTest:   true, CullBack: true,
		VertexLayouts: layouts,
	})
	if err != nil {
		return err
	}
	r.matShLayout = r.matShadowPL.BindGroupLayout(0)
	r.matMaskPL, err = base("material mask", gpu.RenderPipelineDesc{
		VertexEntry: "vs_shadow_mask", FragmentEntry: "fs_shadow_mask",
		NoColorTarget: true, Format: format,
		DepthTest: true, CullBack: true,
		VertexLayouts: layouts,
	})
	if err != nil {
		return err
	}
	r.matMaskLayout = r.matMaskPL.BindGroupLayout(0)
	r.matMaskTex = r.matMaskPL.BindGroupLayout(1)
	// The plain block, and room after it for every light a frame can keep.
	r.lightBuf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, int(unsafe.Sizeof(lightBlock{}))+clusterLightsMax*int(unsafe.Sizeof(gpuLight{})))
	r.SetLightClusters(r.clusterCfg) // the default grid, and its buffer
	for i := range r.spotFrames {
		r.spotFrames[i] = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, int(unsafe.Sizeof(frameUniforms{})))
	}
	r.SetTraceScene(nil) // the empty scene: the buffers the shader binds
	// No probes: the buffer the shader binds.
	if err := r.SetProbes(nil); err != nil {
		return err
	}
	r.skyFrame = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, int(unsafe.Sizeof(frameUniforms{})))
	r.mipSampler = r.device.CreateSamplerMip(true, 8)
	r.flatNormal = r.NewImage3D(1, 1, []byte{128, 128, 255, 255})
	r.black = r.NewImage3D(1, 1, []byte{0, 0, 0, 255})
	r.settings = DefaultFrameSettings()
	r.growMDraws(16*1024, 16*1024)
	return nil
}

// growMDraws (re)allocates the material draws' storage buffers (the
// instance records and the material table, of these sizes) and the bind
// groups that reference them.
func (r *Renderer3D) growMDraws(size, matSize int) {
	for v := range matVariants {
		if r.matBind[v] != nil {
			r.matBind[v].Release()
			r.matBind[v] = nil
		}
	}
	if r.matShadowBind != nil {
		r.matShadowBind.Release()
	}
	for i, b := range r.matMaskBinds {
		rel(b)
		r.matMaskBinds[i] = nil
	}
	for i, b := range r.spotBinds {
		if b != nil {
			b.Release()
			r.spotBinds[i] = nil
		}
	}
	if r.skyBind != nil {
		r.skyBind.Release()
	}
	rel(r.minstBuf)
	rel(r.mmatBuf)
	r.minstBuf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, size)
	r.mmatBuf = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, matSize)
	for v := range matVariants {
		if r.matLayout[v] == nil {
			continue // a skinned variant no draw has asked for yet
		}
		r.matBind[v] = r.device.CreateBindGroup(r.matLayout[v], r.matFrameEntries(v)...)
	}
	r.matShadowBind = r.device.CreateBindGroup(r.matShLayout,
		gpu.BindGroupEntry{Binding: 0, Buffer: r.frame},
		gpu.BindGroupEntry{Binding: 1, Buffer: r.minstBuf},
	)
	for i := range r.spotBinds {
		r.spotBinds[i] = r.device.CreateBindGroup(r.matShLayout,
			gpu.BindGroupEntry{Binding: 0, Buffer: r.spotFrames[i]},
			gpu.BindGroupEntry{Binding: 1, Buffer: r.minstBuf},
		)
	}
	r.skyBind = r.device.CreateBindGroup(r.matShLayout,
		gpu.BindGroupEntry{Binding: 0, Buffer: r.skyFrame},
		gpu.BindGroupEntry{Binding: 1, Buffer: r.minstBuf},
	)
	for i := range r.matMaskBinds {
		frame := r.frame
		switch {
		case i == maskSky:
			frame = r.skyFrame
		case i >= maskSpot:
			frame = r.spotFrames[i-maskSpot]
		}
		r.matMaskBinds[i] = r.device.CreateBindGroup(r.matMaskLayout,
			gpu.BindGroupEntry{Binding: 0, Buffer: frame},
			gpu.BindGroupEntry{Binding: 1, Buffer: r.minstBuf},
			gpu.BindGroupEntry{Binding: 16, Buffer: r.mmatBuf},
		)
	}
	r.rebuildMatSkinShadowBind()
}

// rebuildMDraws makes the material bind groups again, for a buffer or a
// view they hold that was replaced.
func (r *Renderer3D) rebuildMDraws() { r.growMDraws(r.minstBuf.Size(), r.mmatBuf.Size()) }

// matFrameEntries is group 0 of a material pipeline variant: the frame
// block, the instances and the material table, the sun's shadow map, the
// lights and the spot lights' shadow maps; for a variant that writes motion
// vectors, where the instances were a frame ago and the two cameras.
func (r *Renderer3D) matFrameEntries(variant int) []gpu.BindGroupEntry {
	e := []gpu.BindGroupEntry{
		{Binding: 0, Buffer: r.frame},
		{Binding: 1, Buffer: r.minstBuf},
		{Binding: 16, Buffer: r.mmatBuf},
		{Binding: 2, Sampler: r.shadowSampler},
		{Binding: 3, TextureView: r.shadowView},
		{Binding: 4, Buffer: r.lightBuf},
		{Binding: 19, Buffer: r.clusterBuf},
		{Binding: 20, Buffer: r.probes.buf},
	}
	for i, v := range r.spotViews {
		e = append(e, gpu.BindGroupEntry{Binding: 5 + i, TextureView: v})
	}
	bounce := r.bounceView
	if bounce == nil {
		bounce = r.black.view // no bounce pass: no bounced light
	}
	sheen := r.sheenView
	if sheen == nil {
		sheen = r.white.view // no sheen pass (yet): all of the glow seen
	}
	e = append(e, gpu.BindGroupEntry{Binding: 15, TextureView: r.cloudShadowView()})
	if variant&matVelBit != 0 {
		e = append(e, gpu.BindGroupEntry{Binding: 17, Buffer: r.vel.prevBuf},
			gpu.BindGroupEntry{Binding: 18, Buffer: r.vel.uni})
	}
	return append(e, gpu.BindGroupEntry{Binding: 9, TextureView: r.skyView},
		gpu.BindGroupEntry{Binding: 10, Buffer: r.traceNodes},
		gpu.BindGroupEntry{Binding: 11, Buffer: r.traceInsts},
		gpu.BindGroupEntry{Binding: 12, TextureView: bounce},
		gpu.BindGroupEntry{Binding: 13, Buffer: r.traceTris},
		gpu.BindGroupEntry{Binding: 14, TextureView: sheen})
}

func (r *Renderer3D) growDraws(size int) {
	if r.bind != nil {
		r.bind.Release()
	}
	if r.shadowBind != nil {
		r.shadowBind.Release()
	}
	if r.draws != nil {
		r.draws.Release()
	}
	r.draws = r.device.CreateBuffer(gpu.BufferStorage|gpu.BufferCopyDst, size)
	r.bind = r.device.CreateBindGroup(r.layout,
		gpu.BindGroupEntry{Binding: 0, Buffer: r.frame},
		gpu.BindGroupEntry{Binding: 1, Buffer: r.draws},
		gpu.BindGroupEntry{Binding: 2, Sampler: r.shadowSampler},
		gpu.BindGroupEntry{Binding: 3, TextureView: r.shadowView},
		gpu.BindGroupEntry{Binding: 4, TextureView: r.cloudShadowView()},
	)
	r.shadowBind = r.device.CreateBindGroup(r.shLayout,
		gpu.BindGroupEntry{Binding: 0, Buffer: r.frame},
		gpu.BindGroupEntry{Binding: 1, Buffer: r.draws},
	)
	if r.lineBind != nil {
		r.lineBind.Release()
	}
	lineLayout := r.linePL.BindGroupLayout(0)
	r.lineBind = r.device.CreateBindGroup(lineLayout,
		gpu.BindGroupEntry{Binding: 0, Buffer: r.frame},
		gpu.BindGroupEntry{Binding: 1, Buffer: r.draws},
		gpu.BindGroupEntry{Binding: 2, Sampler: r.shadowSampler},
		gpu.BindGroupEntry{Binding: 3, TextureView: r.shadowView},
		gpu.BindGroupEntry{Binding: 4, TextureView: r.cloudShadowView()},
	)
	lineLayout.Release()
	r.rebuildSkinBinds()
}

// NewImage3D uploads tightly packed RGBA8 pixels as a 3D texture map.
func (r *Renderer3D) NewImage3D(w, h int, rgba []byte) *Image3D {
	tex := r.device.CreateTexture2D(w, h, gpu.FormatRGBA8Unorm, gpu.TextureBinding|gpu.TextureCopyDst)
	r.queue.WriteTexture(tex, w, h, rgba)
	view := tex.CreateView()
	bind := r.device.CreateBindGroup(r.texLayout,
		gpu.BindGroupEntry{Binding: 0, Sampler: r.sampler},
		gpu.BindGroupEntry{Binding: 1, TextureView: view},
	)
	return &Image3D{tex: tex, view: view, bind: bind, holes: hasHoles(rgba), levels: 1}
}

func (r *Renderer3D) Release() {
	for _, m := range []*Mesh{r.unitCube, r.unitSphere, r.unitCylinder, r.unitCone, r.unitPlane} {
		if m != nil {
			m.Release()
		}
	}
	r.releaseCloudCopy()
	r.defaultMat.Release()
	rel(r.white)
	rel(r.flatNormal)
	rel(r.black)
	rel(r.sampler)
	rel(r.mipSampler)
	rel(r.shadowSampler)
	rel(r.shadowView)
	rel(r.shadowMap)
	rel(r.bind)
	rel(r.lineBind)
	rel(r.lineWhite)
	rel(r.linePL)
	rel(r.shadowBind)
	rel(r.draws)
	rel(r.frame)
	rel(r.lightBuf)
	rel(r.clusterBuf)
	rel(r.probes.buf)
	rel(r.minstBuf)
	rel(r.mmatBuf)
	rel(r.matShadowBind)
	for _, b := range r.matMaskBinds {
		rel(b)
	}
	rel(r.matMaskLayout)
	rel(r.matMaskTex)
	rel(r.matMaskPL)
	r.releaseRain()
	r.releaseGrids()
	r.releaseEmitters()
	r.releaseParticles()
	rel(r.traceNodes)
	rel(r.traceInsts)
	rel(r.traceTris)
	rel(r.skyBind)
	rel(r.skyFrame)
	rel(r.skyView)
	rel(r.skyMap)
	for i := range r.spotMaps {
		rel(r.spotBinds[i])
		rel(r.spotFrames[i])
		rel(r.spotViews[i])
		rel(r.spotMaps[i])
	}
	rel(r.matShLayout)
	rel(r.matShadowPL)
	rel(r.layout)
	rel(r.shLayout)
	rel(r.texLayout)
	rel(r.pipeline)
	rel(r.shadowPL)
	r.releaseSkin()
	r.vel.release()
	for v := range matVariants {
		rel(r.matBind[v])
		rel(r.matLayout[v])
		rel(r.matTexLayout[v])
		rel(r.matPL[v])
	}
}

// releasable is a GPU resource handle: a pointer type with a Release
// method. rel releases one unless it is nil, which keeps Release usable on
// a partially constructed renderer (New3D's error path).
type releasable interface {
	comparable
	Release()
}

func rel[T releasable](x T) {
	var zero T
	if x != zero {
		x.Release()
	}
}

// NewMesh uploads indexed geometry.
func (r *Renderer3D) NewMesh(verts []Vertex3D, indices []uint32) *Mesh {
	return r.newMesh(verts, indices, nil, nil)
}

// newMesh is NewMesh for a primitive that may be drawn skinned: joints and
// weights (nil, or one per vertex) are what else its depth-only vertex
// stage reads, so its shadow indices merge only vertices equal in them too.
func (r *Renderer3D) newMesh(verts []Vertex3D, indices []uint32, joints [][4]uint16, weights [][4]float32) *Mesh {
	return r.Upload(prepareMesh(verts, indices, joints, weights))
}

// uploadVerts overwrites a mesh's vertex buffer (CPU skinning re-upload;
// verts must have the mesh's original count).
func (r *Renderer3D) uploadVerts(m *Mesh, verts []Vertex3D) {
	if len(verts) == 0 {
		return
	}
	r.queue.WriteBuffer(m.vbuf, 0, unsafe.Slice((*byte)(unsafe.Pointer(&verts[0])), len(verts)*int(unsafe.Sizeof(Vertex3D{}))))
	m.rewritten(verts) // a depth map drawn from the old vertices is out of date, a pick tests these
}

// SetBounceLight gives the renderer the bounced light to add to its
// surfaces: the result of Post's bounce pass from the frame before (nil:
// none). With FrameSettings.TracedBounce each material pixel adds it,
// times its own colour. View3D connects the two; the view is not owned,
// and must be given again when Post is resized.
func (r *Renderer3D) SetBounceLight(view *gpu.TextureView) {
	if view == r.bounceView {
		return
	}
	r.bounceView = view
	if r.minstBuf != nil {
		r.rebuildMDraws()
	}
}

// setPostViews is SetBounceLight and SetSheenVisibility in one step: a
// Post's Resize releases both views, and giving them one at a time would
// rebuild the bind group with the other still the released one.
func (r *Renderer3D) setPostViews(bounce, sheen *gpu.TextureView) {
	if bounce == r.bounceView && sheen == r.sheenView {
		return
	}
	r.bounceView, r.sheenView = bounce, sheen
	if r.minstBuf != nil {
		r.rebuildMDraws()
	}
}

// SetCloudShadow gives the renderer the clouds' shadow on the ground
// (Post.CloudShadow, from the frame before; a zero map: none): materials
// dim their sunlight by it. View3D connects the two; the view is not
// owned. Call it before Begin. The renderer binds a copy of the map, made
// again when the view or the map's Serial is another than the last copy's
// (a map with Serial 0 is copied at every call).
func (r *Renderer3D) SetCloudShadow(m CloudShadowMap) {
	if m.View != nil {
		if v := r.copyCloudShadow(m.View, m.Serial); v != nil {
			m.View = v
		}
	}
	changed := m.View != r.cloudShadow.View
	r.cloudShadow = m
	if !changed {
		return
	}
	// Every group that binds the map: the materials', the plain and line
	// pipelines' (and the skinned), the particles'.
	if r.minstBuf != nil {
		r.rebuildMDraws()
	}
	if r.draws != nil {
		r.growDraws(r.draws.Size())
	}
	r.particleFrameBinds()
}

// cloudCopyWGSL copies a cloud shadow map texel for texel.
const cloudCopyWGSL = `
@group(0) @binding(0) var src : texture_2d<f32>;
@fragment fn fs(@builtin(position) pos : vec4f) -> @location(0) vec4f {
    return textureLoad(src, vec2i(pos.xy), 0);
}
`

// copyCloudShadow copies a Post's cloud shadow map into the renderer's own
// and returns that (nil when the copy cannot be made: then the Post's map
// is bound itself, as before). A small submit of its own, before Begin,
// and none when the copy already holds this view's map at this serial.
func (r *Renderer3D) copyCloudShadow(src *gpu.TextureView, serial uint64) *gpu.TextureView {
	if r.cloudCopyErr != nil {
		return nil
	}
	if r.cloudCopyPl == nil {
		if r.cloudCopyPl, r.cloudCopyErr = postPipeline(r.device, "cloud-shadow-copy", postCommonWGSL+cloudCopyWGSL, "fs", gpu.FormatRGBA8Unorm); r.cloudCopyErr != nil {
			return nil
		}
		t := r.device.CreateTexture2D(cloudShadowSize, cloudShadowSize, gpu.FormatRGBA8Unorm, gpu.TextureRenderAttachment|gpu.TextureBinding|gpu.TextureCopySrc)
		r.cloudCopy = postTex{tex: t, view: t.CreateView(), w: cloudShadowSize, h: cloudShadowSize}
	}
	if src != r.cloudCopySrc {
		if r.cloudCopyBG != nil {
			r.cloudCopyBG.Release()
		}
		r.cloudCopyBG = r.device.CreateBindGroup(r.cloudCopyPl.BindGroupLayout(0), gpu.BindGroupEntry{Binding: 0, TextureView: src})
		r.cloudCopySrc = src
	} else if serial != 0 && serial == r.cloudCopySerial {
		return r.cloudCopy.view
	}
	r.cloudCopySerial = serial
	enc := r.device.CreateCommandEncoder()
	rp := enc.BeginRenderPass(r.cloudCopy.view, gpu.Color{R: 1, G: 1, B: 1, A: 1})
	rp.SetPipeline(r.cloudCopyPl)
	rp.SetBindGroup(0, r.cloudCopyBG)
	rp.Draw(3, 1, 0, 0)
	rp.End()
	r.queue.Submit(enc.Finish())
	return r.cloudCopy.view
}

// releaseCloudCopy frees the renderer's copy of the cloud shadow map.
func (r *Renderer3D) releaseCloudCopy() {
	if r.cloudCopyBG != nil {
		r.cloudCopyBG.Release()
		r.cloudCopyBG = nil
	}
	if r.cloudCopyPl != nil {
		r.cloudCopyPl.Release()
		r.cloudCopyPl = nil
	}
	r.cloudCopy.release()
	r.cloudCopySrc, r.cloudCopySerial = nil, 0
}

// cloudShadowView is the clouds' shadow map to bind: white (all of the
// sun) when there is none.
func (r *Renderer3D) cloudShadowView() *gpu.TextureView {
	if v := r.cloudShadow.View; v != nil {
		return v
	}
	return r.white.view
}

// SetSheenVisibility gives the renderer how much of the glow toward the
// sun each pixel sees: the result of Post's sheen pass from the frame
// before (nil: none). With FrameSettings.SkySheenTrace the sheen is
// multiplied by it. View3D connects the two; the view is not owned, and
// must be given again when Post is resized.
func (r *Renderer3D) SetSheenVisibility(view *gpu.TextureView) {
	if view == r.sheenView {
		return
	}
	r.sheenView = view
	if r.minstBuf != nil {
		r.rebuildMDraws()
	}
}

// SetRenderSize tells the renderer how many pixels the frame is drawn at.
// What is sized in pixels needs it (rain streaks keep a pixel's width at
// any resolution; screen-space lookups find their texel). View3D calls it;
// call it yourself, before Begin or after, when rendering to your own
// target.
func (r *Renderer3D) SetRenderSize(w, h int) {
	if w == r.renderW && h == r.renderH {
		return
	}
	r.renderW, r.renderH = w, h
	// Into the frame block as it stands, so a frame already begun sees it
	// (the size alone: the lanes after it are the frame's settings).
	v := [2]float32{float32(w), float32(h)}
	r.queue.WriteBlock(r.frame, int(unsafe.Offsetof(frameUniforms{}.View)), unsafe.Slice((*byte)(unsafe.Pointer(&v)), unsafe.Sizeof(v)))
}

// SetShadowMapSize sets the sun's shadow map to n texels a side (2048 by
// default; a quality tier's QualityBudget.ShadowSize): a smaller map is
// cheaper and blurrier over the same area. The map and every bind group
// that reads it are remade when the size changes. Until something first
// casts a shadow the map takes no memory, whatever its size.
func (r *Renderer3D) SetShadowMapSize(n int) {
	if n <= 0 || n == r.shadowSize {
		return
	}
	r.shadowSize = n
	if r.sunSized {
		r.sizeSunMap()
	}
}

// SetShadowArea centers the directional light's shadow volume; everything
// within radius of center casts and receives shadows.
func (r *Renderer3D) SetShadowArea(center core.Vec3, radius float32) {
	r.shadowCenter, r.shadowRadius = center, radius
}

// Begin starts a frame with the camera and light setup.
func (r *Renderer3D) Begin(viewProj core.Mat4, lightDir, camPos core.Vec3) {
	r.beginEmitters()
	ld := lightDir.Normalize()
	up := core.V3(0, 1, 0)
	if ld.Y > 0.99 || ld.Y < -0.99 {
		up = core.V3(1, 0, 0)
	}
	s := r.shadowRadius
	// Snap the shadow volume to whole texels of its own map (in the light's
	// plane): a volume that follows the camera continuously slides its
	// texels across the ground, and every shadow edge shimmers as you move.
	center := r.shadowCenter
	if s > 0 {
		lz := ld.Scale(-1)
		lx := up.Cross(lz).Normalize()
		ly := lz.Cross(lx)
		texel := 2 * s / float32(r.shadowSize)
		cx, cy, cz := center.Dot(lx), center.Dot(ly), center.Dot(lz)
		step := 64 * texel // along the light: coarse, so stored depths hold still too
		center = center.Add(lx.Scale(math32.Floor(cx/texel)*texel - cx)).
			Add(ly.Scale(math32.Floor(cy/texel)*texel - cy)).
			Add(lz.Scale(math32.Floor(cz/step)*step - cz))
	}
	eye := center.Sub(ld.Scale(2 * s))
	lightView := core.Mat4LookAt(eye, center, up)
	lightProj := core.Mat4Ortho(-s, s, -s, s, 0.1, 4.5*s)

	fs := r.settings
	if fs.Exposure <= 0 {
		fs.Exposure = 1
	}
	n := r.packLights(&r.lights)
	// The sky map looks straight down on the camera's surroundings, snapped
	// to its own texels so the edge of a roof's shelter holds still.
	r.skyOn = fs.Wetness > 0 || fs.Rain > 0 || fs.Snow > 0 || ((fs.SkyOcclusion > 0 || fs.SkyView > 0) && fs.SkyLight != RGBA{})
	r.sizeMaps(r.spotShadows, r.skyOn)
	r.lights.RainVP = core.Mat4{}
	if r.skyOn {
		const texel = 2.0 * skyMapRadius / skyMapSize
		cx, cz := math32.Floor(camPos.X/texel)*texel, math32.Floor(camPos.Z/texel)*texel
		top := math32.Floor(camPos.Y/8)*8 + 120
		r.lights.RainVP = core.Mat4Ortho(-skyMapRadius, skyMapRadius, -skyMapRadius, skyMapRadius, skyMapNear, skyMapFar).
			Mul(core.Mat4LookAt(core.V3(cx, top, cz), core.V3(cx, top-1, cz), core.V3(0, 0, -1)))
	}
	r.lastRainVP = r.lights.RainVP
	r.lastLightCount = n
	r.uploadLights()
	lightMode := r.clusterLights(viewProj, camPos)

	fogOn := float32(0)
	if fs.Fog.Enabled {
		fogOn = 1
	}
	r.lastLightVP = lightProj.Mul(lightView)
	// The noise's frame: 0 holds it still, 1…64 turns it each frame.
	noiseFrame := float32(0)
	if fs.Temporal {
		r.noiseFrame = r.noiseFrame%64 + 1
		noiseFrame = float32(r.noiseFrame)
	}
	traced, tracedAO := float32(0), float32(0)
	if r.traceShapes > 0 {
		if fs.TracedShadows {
			traced = 1
		}
		if fs.TracedLightShadows {
			traced += 2
		}
		if fs.TracedBounce && r.bounceView != nil {
			traced += 4
		}
		tracedAO = min(max(fs.TracedAO, 0), 1)
	}
	aoReach := fs.TracedAORadius
	if aoReach <= 0 {
		aoReach = 3
	}
	skyReach := fs.SkyOcclusionReach
	if skyReach <= 0 {
		skyReach = 3
	}
	sunSpec := fs.SunSpecular
	if sunSpec <= 0 {
		sunSpec = 1
	}
	groundRad := fs.GroundRadiance
	if groundRad <= 0 {
		groundRad = 0.25
	}
	var cloud, cloudSun core.Vec4
	if m := r.cloudShadow; m.View != nil && m.Size > 0 {
		cloud = core.V4(m.Origin[0], m.Origin[1], m.Size, min(max(m.Strength, 0), 1))
		sy := max(m.Sun.Y, 0.05)
		cloudSun = core.V4(m.Sun.X/sy, m.Sun.Z/sy, m.Ground, 0)
	}
	cloudSun.W = lightMode
	sheenG := fs.SkySheenG
	if sheenG <= 0 {
		sheenG = 0.7
	}
	skySide := fs.SkyLightSide
	if skySide <= 0 {
		skySide = 0.5
	}
	skySide = min(skySide, 1)
	viewReach := fs.SkyViewReach
	if viewReach <= 0 {
		viewReach = 30
	}
	sheenTrace := float32(0)
	if fs.SkySheenTrace > 0 {
		sheenTrace = 1
	}
	u := frameUniforms{
		ViewProj:   viewProj,
		LightVP:    lightProj.Mul(lightView),
		LightDir:   core.V4(ld.X, ld.Y, ld.Z, sunIntensity),
		CamPos:     core.V4(camPos.X, camPos.Y, camPos.Z, noiseFrame),
		Ambient:    core.V4(fs.Ambient.R, fs.Ambient.G, fs.Ambient.B, fs.Exposure),
		FogColor:   core.V4(fs.Fog.Color.R, fs.Fog.Color.G, fs.Fog.Color.B, fs.Fog.Density),
		FogParams:  core.V4(fs.Fog.Height, fs.Fog.HeightDensity, fs.Fog.AerialPerspective, fogOn),
		SkyTop:     core.V4(fs.SkyTop.R, fs.SkyTop.G, fs.SkyTop.B, min(max(fs.SkyAmbient, 0), 1)),
		SkyHorizon: core.V4(fs.SkyHorizon.R, fs.SkyHorizon.G, fs.SkyHorizon.B, 1),
		Misc:       core.V4(float32(fs.Tonemap), float32(n), fs.SunSoftness*(4.5*s-0.1)/(2*s), 2*s/float32(r.shadowSize)),
		Sun:        core.V4(fs.Sun.R, fs.Sun.G, fs.Sun.B, fs.Rain),
		Env:        core.V4(fs.SkyReflection, fs.Time, fs.SceneReflection, fs.Wetness),
		RT:         core.V4(traced, tracedAO, aoReach, fs.SunSoftness*0.6),
		View:       core.V4(float32(r.renderW), float32(r.renderH), fs.Snow, skySide),
		SkyLight:   core.V4(fs.SkyLight.R, fs.SkyLight.G, fs.SkyLight.B, min(max(fs.SkyOcclusion, 0), 1)),
		SkyOccl:    core.V4(skyReach, sunSpec, min(max(fs.GroundReflection, 0), 1), groundRad),
		Sheen:      core.V4(max(fs.SkySheen, 0), min(sheenG, 0.99), max(fs.SkySheenReach, 0), sheenTrace),
		Cloud:      cloud,
		CloudSun:   cloudSun,
		Glow:       core.V4(max(fs.GlowSkyLight, 0), min(max(fs.SkyView, 0), 1), viewReach, skyMapDepth),
	}
	r.queue.WriteBlock(r.frame, 0, unsafe.Slice((*byte)(unsafe.Pointer(&u)), unsafe.Sizeof(u)))
	r.viewProj = viewProj
	r.sunDir = ld.Scale(-1)
	// Each shadow-casting spot renders its map through the same depth-only
	// pipeline as the sun, reading its own copy of the block.
	for i := 0; i < r.spotShadows; i++ {
		su := u
		su.LightVP = r.lights.SpotVP[i]
		r.queue.WriteBlock(r.spotFrames[i], 0, unsafe.Slice((*byte)(unsafe.Pointer(&su)), unsafe.Sizeof(su)))
	}
	if r.skyOn {
		su := u
		su.LightVP = r.lights.RainVP
		r.queue.WriteBlock(r.skyFrame, 0, unsafe.Slice((*byte)(unsafe.Pointer(&su)), unsafe.Sizeof(su)))
	}
	r.items = r.items[:0]
	r.data = r.data[:0]
	r.mitems = r.mitems[:0]
	r.grid.list = r.grid.list[:0]
	r.velBegin() // r.minst starts empty; what it held may be kept as the frame before
	r.mmats = r.mmats[:0]
	r.matStamp = matStamps.Add(1)
	r.camPos = camPos
	r.frustum, r.cullStats = frustumPlanes(viewProj), CullStats{}
	r.lodStats = LODStats{}
	r.pickTag, r.lineRoom = -1, false
	r.movers.n = 0
	r.beginPalettes()
}

// Jitter offsets the camera's projection for this frame by (dx, dy) in
// NDC, after Begin: Post's temporal anti-aliasing (Post.Jitter). View3D
// calls it when its Post has TAA on.
func (r *Renderer3D) Jitter(dx, dy float32) {
	vp := JitterProjection(r.viewProj, dx, dy)
	r.queue.WriteBlock(r.frame, 0, unsafe.Slice((*byte)(unsafe.Pointer(&vp)), unsafe.Sizeof(vp)))
}

// DrawMaterial queues a mesh shaded by a full Material: albedo, normal, ARM
// or roughness and emissive maps, optionally projected triplanar and/or
// hex-tiled, lit by the directional light (with its shadow) plus every
// point and spot light set for the frame, then fogged and tone mapped.
//
// A material with Alpha < 1 is drawn after all opaque geometry, sorted back
// to front.
// Draws reports how many draw records have been queued since the last
// Begin (an instanced draw is one record) — a performance overlay's
// "draw calls" figure. Read it after the frame's draws, before the next
// Begin.
func (r *Renderer3D) Draws() int { return len(r.items) + len(r.mitems) }

func (r *Renderer3D) DrawMaterial(mesh *Mesh, model core.Mat4, m *Material) {
	r.DrawInstanced(mesh, []core.Mat4{model}, m)
}

// DrawInstanced queues one mesh drawn once per model matrix as a single
// instanced draw call — the path for thousands of foliage or debris
// instances. Every instance shares the material: the material's constants
// are written once, and each instance is a 64-byte record (its transform
// and the material's index) that the vertex stage indexes by
// instance_index.
//
// A model matrix must be affine, its bottom row (0, 0, 0, 1), as every
// translation, rotation, scale and shear and their products are: the record
// holds the other three rows. A matrix that is not (a projection) is drawn
// as its affine part, and the first one is reported on standard error. This
// holds for DrawMaterial and for models too.
func (r *Renderer3D) DrawInstanced(mesh *Mesh, models []core.Mat4, m *Material) {
	r.drawInstanced(mesh, models, m, nil, nil)
}

// drawInstanced is DrawInstanced plus the optional GPU-skinning binding a
// Model attaches to a skinned primitive (one instance only: a palette
// describes a single pose).
func (r *Renderer3D) drawInstanced(mesh *Mesh, models []core.Mat4, m *Material,
	sattrs *gpu.Buffer, spal *skinPalette) {
	if mesh == nil || len(models) == 0 {
		return
	}
	if m == nil {
		// One default for every draw without a material: a fresh Material
		// per draw was garbage, a bind group made per draw and never
		// released, and a pointer of its own that kept the draws apart in
		// the opaque order.
		m = &r.defaultMat
	}
	res := m.resolve()
	base := len(r.minst)
	inst := matInst{mat: r.matIndex(m, &res)}
	if spal != nil {
		inst.palette = uint32(spal.base) // its first matrix in the frame's palettes
	}
	first := models[0]
	// The instances' world box, found in the walk that writes their records
	// (the main pass's cull stops at the first instance in view, and is not
	// made with Cull off).
	var ub unionBox
	boxed := len(models) > 1 && spal == nil && !r.noInstCull && ub.start(mesh)
	// The records are written in place: one growth of the list, then the
	// twelve floats and the indices of each.
	r.minst = slices.Grow(r.minst, len(models))[:base+len(models)]
	out := r.minst[base:]
	for i := range models {
		model := &models[i]
		if boxed {
			ub.add(model)
		}
		if model[3] != 0 || model[7] != 0 || model[11] != 0 || model[15] != 1 {
			// Not affine: the record has no place for the bottom row, and
			// the draw is of the other three (the culls read those alone).
			warnNonAffine(model)
			if i == 0 {
				first[3], first[7], first[11], first[15] = 0, 0, 0, 1
			}
		}
		o := &out[i]
		o.rows = [12]float32{
			model[0], model[4], model[8], model[12],
			model[1], model[5], model[9], model[13],
			model[2], model[6], model[10], model[14],
		}
		o.mat, o.palette, o.tint, o.user = inst.mat, inst.palette, 0, 0
	}
	blend := res.alpha < 1
	if spal != nil && !r.ensureMatSkin(matVariant(blend, m.DoubleSided, true)) {
		// The device refused the skinned material pipelines: draw the bind
		// pose rather than nothing (the CPU fallback is chosen per model in
		// Model.useGPUSkin, and cannot be switched mid-frame).
		sattrs, spal = nil, nil
	}
	it := matItem{
		mesh:    mesh,
		mat:     m,
		base:    base,
		count:   len(models),
		variant: matVariant(blend, m.DoubleSided, spal != nil),
		model:   first,
		tag:     r.pickTag,
		sattrs:  sattrs,
		spal:    spal,
		caster:  r.caster,
		motion:  r.motionKey,
		cut:     r.motionCut,
		noCast:  spal == nil && int(res.flags)&matSea != 0,
		mask:    !blend && spal == nil && res.cutoff > 0 && int(res.flags)&(matSea|matWater) == 0 && (res.color.A < 1 || m.Albedo != nil && m.Albedo.holes),
	}
	if boxed {
		it.blo, it.bhi, it.boxed = ub.box()
	}
	if spal == nil {
		it.hidden = r.culled(mesh, models)
	}
	if blend {
		// Sort key: distance from the camera to the first instance's
		// origin, so transparent surfaces composite back to front.
		o := core.V3(models[0][12], models[0][13], models[0][14])
		it.depth = o.Sub(r.camPos).Length()
	}
	r.mitems = append(r.mitems, it)
}

// matInst is one instance of a material draw as the shaders read it (WGSL
// MInst, 64 bytes): the three rows of its affine model matrix, then the
// index of its material's record and, for a skinned draw, of its first
// matrix in the frame's joint palettes. The last two words are reserved.
type matInst struct {
	rows       [12]float32
	mat        uint32
	palette    uint32
	tint, user uint32
}

// model is the instance's model matrix.
func (i *matInst) model() core.Mat4 {
	r := &i.rows
	return core.Mat4{
		r[0], r[4], r[8], 0,
		r[1], r[5], r[9], 0,
		r[2], r[6], r[10], 0,
		r[3], r[7], r[11], 1,
	}
}

// matRecFloats is the float count of one WGSL MMat record: ten vec4s.
const matRecFloats = 10 * 4

// matRec is one material's constants as the shaders read them (WGSL MMat,
// 160 bytes): what Material.resolve made of it when it was queued.
type matRec [matRecFloats]float32

// matStamps numbers the frames (Begin), so that a material knows whether
// the index it holds is into this frame's table and this renderer's.
var matStamps atomic.Uint64

// matIndex is the place of a material's constants in the frame's table.
// The table is deduplicated by content, not by pointer: a Material may be
// changed between two draws of one frame (a model's shared material takes
// each primitive's colour, Model.mappedMaterial), so it keeps the index of
// the record last written for it and takes a new one when what it resolves
// to is no longer that record, bit for bit.
func (r *Renderer3D) matIndex(m *Material, res *resolved) uint32 {
	rec := matRec{
		res.color.R, res.color.G, res.color.B, res.color.A,
		res.metallic, res.roughness, res.normalScale, res.uvScale,
		res.flags, res.emission, res.alpha, res.rchan,
		res.antiRot, res.splatP2[0], res.splatP2[1], res.splatP2[2],
		res.splatColor.R, res.splatColor.G, res.splatColor.B, res.splatColor.A,
		res.splatP4[0], res.splatP4[1], res.splatP4[2], res.splatP4[3],
		res.macro[0], res.macro[1], res.cutoff, res.canopy,
		res.sunSpec, res.glowSky, res.transmit, 0,
		res.uvXform[0], res.uvXform[1], res.uvXform[2], res.uvXform[3],
		res.uvXform[4], res.uvXform[5], 0, 0,
	}
	if m.recStamp == r.matStamp && int(m.recIndex) < len(r.mmats) &&
		*(*[matRecFloats]uint32)(unsafe.Pointer(&r.mmats[m.recIndex])) == *(*[matRecFloats]uint32)(unsafe.Pointer(&rec)) {
		return m.recIndex
	}
	m.recStamp, m.recIndex = r.matStamp, uint32(len(r.mmats))
	r.mmats = append(r.mmats, rec)
	return m.recIndex
}

var (
	nonAffineOnce sync.Once
	nonAffineOut  io.Writer = os.Stderr
)

// warnNonAffine reports, once, a model matrix the material path cannot
// hold (DrawInstanced).
func warnNonAffine(m *core.Mat4) {
	row := [4]float32{m[3], m[7], m[11], m[15]}
	nonAffineOnce.Do(func() {
		fmt.Fprintf(nonAffineOut, "render: DrawMaterial/DrawInstanced: a model matrix with the bottom row %v is not affine; "+
			"its bottom row is taken as (0, 0, 0, 1) (reported once)\n", row)
	})
}

// Draw queues one mesh with a model transform and base color
// (non-metallic, mid roughness).
func (r *Renderer3D) Draw(mesh *Mesh, model core.Mat4, color RGBA) {
	r.DrawPBR(mesh, model, color, 0, 0.6, nil)
}

// DrawTextured queues a textured mesh (nil = plain color).
func (r *Renderer3D) DrawTextured(mesh *Mesh, model core.Mat4, color RGBA, img *Image3D) {
	r.DrawPBR(mesh, model, color, 0, 0.6, img)
}

// DrawPBR queues a mesh with full material parameters.
func (r *Renderer3D) DrawPBR(mesh *Mesh, model core.Mat4, color RGBA, metallic, roughness float32, img *Image3D) {
	r.push(mesh, model, color, metallic, roughness, 0, img)
}

// DrawUnlit queues a mesh drawn with its flat color, ignoring lighting —
// grids, gizmos, debug shapes.
func (r *Renderer3D) DrawUnlit(mesh *Mesh, model core.Mat4, color RGBA) {
	r.push(mesh, model, color, 0, 0.6, 1, r.white)
}

// DrawLambert queues a mesh shaded the way QtQuick3D's DefaultMaterial is:
// diffuse only, in display space, no tone map — colour * clamp(ambient +
// N·L). It is deliberately NOT the PBR path: a DefaultMaterial page states
// flat-ish colours and expects them back (a white sphere stays white).
func (r *Renderer3D) DrawLambert(mesh *Mesh, model core.Mat4, color RGBA, ambient float32, shadows bool) {
	mode := float32(3) // lambert, shadow map skipped
	if shadows {
		mode = 2
	}
	r.pushA(mesh, model, color, 0, 0.6, mode, ambient, nil)
}

// DrawShaded queues a mesh with a CAD-viewer look: PBR shading lifted by a
// strong ambient term so unlit faces stay readable (Shapr3D "Shaded").
// img is an optional texture (nil = plain color).
func (r *Renderer3D) DrawShaded(mesh *Mesh, model core.Mat4, color RGBA, ambient float32, img *Image3D) {
	r.pushA(mesh, model, color, 0.1, 0.55, 0, ambient, img)
}

func (r *Renderer3D) push(mesh *Mesh, model core.Mat4, color RGBA, metallic, roughness, unlit float32, img *Image3D) {
	r.pushA(mesh, model, color, metallic, roughness, unlit, 0, img)
}

// drawSkinnedPBR is DrawPBR for a GPU-skinned primitive: the same per-draw
// record, plus the joint/weight buffer and palette the skinned pipeline
// needs. Used by Model.draw; not public, because the bindings only make
// sense for geometry a Model owns.
func (r *Renderer3D) drawSkinnedPBR(mesh *Mesh, model core.Mat4, color RGBA,
	metallic, roughness float32, img *Image3D, sattrs *gpu.Buffer, spal *skinPalette) {
	r.pushSkin(mesh, model, color, metallic, roughness, 0, 0, img, sattrs, spal)
}

func (r *Renderer3D) pushA(mesh *Mesh, model core.Mat4, color RGBA, metallic, roughness, unlit, ambient float32, img *Image3D) {
	r.pushSkin(mesh, model, color, metallic, roughness, unlit, ambient, img, nil, nil)
}

func (r *Renderer3D) pushSkin(mesh *Mesh, model core.Mat4, color RGBA, metallic, roughness, unlit, ambient float32,
	img *Image3D, sattrs *gpu.Buffer, spal *skinPalette) {
	if img == nil {
		img = r.white
	}
	if spal != nil {
		r.pal.skinBase(len(r.items), spal)
	}
	if r.lineRoom {
		roughness = -max(roughness, 0.05)
	}
	r.items = append(r.items, drawItem{mesh: mesh, img: img, model: model, tag: r.pickTag,
		sattrs: sattrs, spal: spal, caster: r.caster, hidden: spal == nil && r.culled(mesh, []core.Mat4{model})})
	r.data = append(r.data, model[:]...)
	r.data = append(r.data, color.R, color.G, color.B, color.A)
	r.data = append(r.data, metallic, roughness, unlit, ambient)
}

// Render uploads the frame's draw list and records both passes — the
// shadow pass from the light, then the lit main pass — into enc.
func (r *Renderer3D) Render(enc *gpu.CommandEncoder, color, depth *gpu.TextureView, clear gpu.Color) error {
	// Motion vectors, when a Post asked for them: the instance records are
	// marked before they are written below.
	vel := r.velPrepare()
	r.simulateEmitters(enc)
	r.prepareGrids()
	if len(r.items) == 0 && len(r.mitems) == 0 && len(r.grid.list) == 0 {
		if vel {
			r.velPasses(enc, color, depth, clear) // nothing moves: the target says so
			return nil
		}
		enc.PassLabel(PassMain)
		pass := enc.BeginRenderPassDepth(color, depth, clear)
		pass.End()
		enc.PassLabel("")
		return nil
	}
	if !r.sunSized && r.sunCasts() {
		r.sizeSunMap() // before the uploads: it makes their buffers again
	}
	if len(r.items) > 0 {
		data := floatBytes(r.data)
		if r.draws.Size() < len(data) {
			r.growDraws(max(len(data), 2*r.draws.Size()))
		}
		r.queue.WriteBuffer(r.draws, 0, data)
	}
	if len(r.mitems) > 0 {
		inst := unsafe.Slice((*byte)(unsafe.Pointer(&r.minst[0])), len(r.minst)*int(unsafe.Sizeof(matInst{})))
		mats := unsafe.Slice((*byte)(unsafe.Pointer(&r.mmats[0])), len(r.mmats)*int(unsafe.Sizeof(matRec{})))
		if is, ms := r.minstBuf.Size(), r.mmatBuf.Size(); is < len(inst) || ms < len(mats) {
			if is < len(inst) {
				is = max(len(inst), 2*is)
			}
			if ms < len(mats) {
				ms = max(len(mats), 2*ms)
			}
			r.growMDraws(is, ms)
		}
		r.queue.WriteBuffer(r.minstBuf, 0, inst)
		r.queue.WriteBuffer(r.mmatBuf, 0, mats)
		r.orderDraws()
	}
	r.uploadPalettes()
	if vel {
		r.uploadPrevPalettes()
	}

	// A depth pass is recorded only when its map would come out different
	// from what it holds (shadowcache.go): beginning one clears the map.
	r.shadowSignatures()
	if r.sc.draw[maskSun] {
		// One shadow pass for both draw lists — the second BeginShadowPass
		// would clear what the first wrote.
		enc.PassLabel(PassShadowSun) // labels: GPU pass timing (passtimer.go)
		sp := enc.BeginShadowPass(r.shadowView)
		if len(r.items) > 0 {
			r.drawItems(sp, false)
		}
		if len(r.mitems) > 0 {
			r.drawMatItems(sp, false, 0)
		}
		sp.End()
	}
	if len(r.mitems) > 0 {
		for i := 0; i < r.spotShadows; i++ {
			if !r.sc.draw[maskSpot+i] {
				continue
			}
			enc.PassLabel(spotPassLabels[i])
			sp := enc.BeginShadowPass(r.spotViews[i])
			r.drawMatShadows(sp, r.spotBinds[i], maskSpot+i)
			sp.End()
		}
		if r.skyOn && r.sc.draw[maskSky] {
			enc.PassLabel(PassShadowSky)
			sp := enc.BeginShadowPass(r.skyView)
			r.drawMatShadows(sp, r.skyBind, maskSky)
			sp.End()
		}
	}

	r.prepareParticles()
	if vel {
		r.velPasses(enc, color, depth, clear)
		return nil
	}
	enc.PassLabel(PassMain)
	var mp *gpu.RenderPass
	if r.KeepDepth {
		mp = enc.BeginRenderPassDepthStore(color, depth, clear)
	} else {
		mp = enc.BeginRenderPassDepth(color, depth, clear)
	}
	if len(r.items) > 0 {
		r.drawItems(mp, true)
	}
	if len(r.mitems) > 0 {
		r.drawMatItems(mp, true, 0)
	} else if !r.DeferRain {
		r.drawGrids(mp)
	}
	if !r.DeferRain {
		r.drawParticles(mp)
		r.drawRain(mp)
	}
	mp.End()
	enc.PassLabel("")
	return nil
}

// drawKey is one material item's place in the draw order.
type drawKey struct {
	variant   int
	mat, mesh int32   // the order their material and mesh first came in this frame
	depth     float32 // blended items: distance from the camera
	item      int     // index into mitems
}

// drawStamp numbers the calls of orderDraws, so that a material or a mesh
// knows whether its rank is this frame's and this renderer's.
var drawStamp atomic.Uint64

// orderDraws orders the material draw list into r.order. The opaque items
// come first, grouped by pipeline variant, then material, then mesh, so
// that the pipeline, the material's textures and the mesh's buffers are
// each set once per run instead of once per change of hands in the order
// the scene queued them (the depth test makes their order immaterial, and
// each item still reads its own records through its base). Materials and
// meshes rank in the order they first appear, so the same frame always
// draws in the same order. The blended items follow, far to near, so that
// alpha composites correctly.
func (r *Renderer3D) orderDraws() {
	stamp := drawStamp.Add(1)
	var mats, meshes int32
	keys := r.keys[:0]
	for i := range r.mitems {
		it := &r.mitems[i]
		if it.variant&2 != 0 {
			continue
		}
		k := drawKey{variant: it.variant, item: i}
		if !r.noDrawSort {
			if it.mat.orderStamp != stamp {
				it.mat.orderStamp, it.mat.orderRank = stamp, mats
				mats++
			}
			if it.mesh.orderStamp != stamp {
				it.mesh.orderStamp, it.mesh.orderRank = stamp, meshes
				meshes++
			}
			k.mat, k.mesh = it.mat.orderRank, it.mesh.orderRank
		}
		keys = append(keys, k)
	}
	r.opaque = len(keys)
	if !r.noDrawSort {
		slices.SortFunc(keys, compareOpaque)
	}
	for i := range r.mitems {
		if it := &r.mitems[i]; it.variant&2 != 0 {
			keys = append(keys, drawKey{depth: it.depth, item: i})
		}
	}
	slices.SortStableFunc(keys[r.opaque:], compareBlended)
	r.order = r.order[:0]
	for i := range keys {
		r.order = append(r.order, keys[i].item)
	}
	r.keys = keys
}

// compareOpaque orders opaque draws by variant, material, mesh, and then
// as they were queued.
func compareOpaque(a, b drawKey) int {
	if c := cmp.Compare(a.variant, b.variant); c != 0 {
		return c
	}
	if c := cmp.Compare(a.mat, b.mat); c != 0 {
		return c
	}
	if c := cmp.Compare(a.mesh, b.mesh); c != 0 {
		return c
	}
	return cmp.Compare(a.item, b.item)
}

// compareBlended orders blended draws far to near.
func compareBlended(a, b drawKey) int { return cmp.Compare(b.depth, a.depth) }

// boundBuffers is what a draw loop last bound in its pass: the vertex
// buffer in slot 0, the skin attributes in slot 1 and the index buffer. A
// pass keeps its buffers across draws and across pipeline changes, so a
// draw that uses the ones already bound sets nothing (each set is a call
// into wgpu). all sets everything regardless (Renderer3D.noStateFilter).
type boundBuffers struct {
	vbuf, skin, ibuf *gpu.Buffer
	all              bool
	plainIndex       bool // depthMesh binds the mesh's own indices (Renderer3D.noShadowIndex)
}

// mesh binds a mesh's vertex and index buffers.
func (b *boundBuffers) mesh(pass *gpu.RenderPass, m *Mesh) {
	b.bind(pass, m.vbuf, m.ibuf)
}

// depthMesh binds a mesh for a draw whose vertex stage reads position only
// (and joints and weights when skinned): with its shadow index buffer when
// it has one. Not for the masked shadow pipeline, which reads UVs.
func (b *boundBuffers) depthMesh(pass *gpu.RenderPass, m *Mesh) {
	ibuf := m.ibuf
	if m.sbuf != nil && !m.shadowStale && !b.plainIndex {
		ibuf = m.sbuf
	}
	b.bind(pass, m.vbuf, ibuf)
}

func (b *boundBuffers) bind(pass *gpu.RenderPass, vbuf, ibuf *gpu.Buffer) {
	if b.all || vbuf != b.vbuf {
		pass.SetVertexBuffer(0, vbuf)
		b.vbuf = vbuf
	}
	if b.all || ibuf != b.ibuf {
		pass.SetIndexBuffer(ibuf)
		b.ibuf = ibuf
	}
}

// shadowMesh is the mesh a depth pass draws for a draw of mesh: its caster
// when it has one (a coarser level of detail).
func shadowMesh(mesh, caster *Mesh) *Mesh {
	if caster != nil {
		return caster
	}
	return mesh
}

// skinAttrs binds a skinned primitive's joint/weight buffer.
func (b *boundBuffers) skinAttrs(pass *gpu.RenderPass, attrs *gpu.Buffer) {
	if b.all || attrs != b.skin {
		pass.SetVertexBuffer(1, attrs)
		b.skin = attrs
	}
}

// drawItems records the legacy draw list into one pass (main = the lit
// pass, false = the depth-only shadow pass). Items carrying a joint palette
// go to the skinned pipeline, which reads the joint/weight buffer from
// vertex slot 1 and the palette from its own bind group; the pipeline is
// switched only when the kind changes, so a run of actors costs one switch.
func (r *Renderer3D) drawItems(pass *gpu.RenderPass, main bool) {
	var lastBind, lastPal *gpu.BindGroup
	bufs := boundBuffers{all: r.noStateFilter, plainIndex: r.noShadowIndex}
	kind := -1
	for i, it := range r.items {
		k := 0
		if it.spal != nil {
			k = 1
		}
		if it.lines {
			if !main {
				continue // lines cast no shadow
			}
			k = 2
		}
		if main && it.hidden {
			continue // outside the view (cull.go); shadows still drew it
		}
		if k != kind {
			kind = k
			switch {
			case main && k == 2:
				pass.SetPipeline(r.linePL)
				pass.SetBindGroup(0, r.lineBind)
			case main && k == 1:
				pass.SetPipeline(r.skinPL)
				pass.SetBindGroup(0, r.skinBind)
			case main:
				pass.SetPipeline(r.pipeline)
				pass.SetBindGroup(0, r.bind)
			case k == 1:
				pass.SetPipeline(r.skinShadowPL)
				pass.SetBindGroup(0, r.skinShadowBind)
			default:
				pass.SetPipeline(r.shadowPL)
				pass.SetBindGroup(0, r.shadowBind)
			}
			lastBind, lastPal = nil, nil
		}
		if main {
			b := it.img.bind
			if k == 1 {
				b = r.skinImageBind(it.img)
			}
			if k == 2 {
				b = r.lineWhite
			}
			if b != lastBind {
				pass.SetBindGroup(1, b)
				lastBind = b
			}
		}
		if k == 1 {
			// One buffer holds every palette of the frame, so a run of
			// skinned items binds it once. Main pass: palette at group 2
			// (group 1 is the texture set). The shadow module numbers the
			// palette group 1.
			if main {
				if g := r.paletteGroup(it.spal, palLegacy, r.skinPalLayout); g != lastPal {
					pass.SetBindGroup(2, g)
					lastPal = g
				}
			} else if g := r.paletteGroup(it.spal, palLegacyShadow, r.skinShPalLayout); g != lastPal {
				pass.SetBindGroup(1, g)
				lastPal = g
			}
			bufs.skinAttrs(pass, it.sattrs)
		}
		if main {
			bufs.mesh(pass, it.mesh)
			pass.DrawIndexedInstanced(it.mesh.indices, 1, i)
		} else {
			cm := shadowMesh(it.mesh, it.caster)
			bufs.depthMesh(pass, cm)
			pass.DrawIndexedInstanced(cm.indices, 1, i)
		}
	}
}

// The masked shadow pipeline's group 0, one per depth pass.
const (
	maskSun  = 0
	maskSpot = 1
	maskSky  = maskSpot + MaxSpotShadows
)

// drawMatShadows records the unskinned opaque material draws, in r.order,
// into a spot light's or the sky's depth pass; frame is that light's group 0 and mask
// the index of its masked twin (matMaskBinds), which is also the pass's
// number: a draw that shadowSignatures found wholly outside the light's
// volume (by outsideLight: a single instance's bounds, an instanced draw's
// union box) is skipped. A spot's pass takes the skinned ones after them.
func (r *Renderer3D) drawMatShadows(pass *gpu.RenderPass, frame *gpu.BindGroup, mask int) {
	masked := false
	var lastMask *gpu.BindGroup // the masked pipeline's group 1
	bufs := boundBuffers{all: r.noStateFilter, plainIndex: r.noShadowIndex}
	pass.SetPipeline(r.matShadowPL)
	pass.SetBindGroup(0, frame)
	for _, i := range r.order[:r.opaque] {
		it := &r.mitems[i]
		if it.spal != nil {
			continue
		}
		if r.sc.out[i]&(1<<mask) != 0 {
			continue
		}
		if it.mask != masked {
			masked = it.mask
			if masked {
				pass.SetPipeline(r.matMaskPL)
				pass.SetBindGroup(0, r.matMaskBinds[mask])
			} else {
				pass.SetPipeline(r.matShadowPL)
				pass.SetBindGroup(0, frame)
			}
			lastMask = nil
		}
		cm := shadowMesh(it.mesh, it.caster)
		if masked {
			if b := r.maskBind(it.mat); b != lastMask || r.noStateFilter {
				pass.SetBindGroup(1, b)
				lastMask = b
			}
			bufs.mesh(pass, cm) // the mask reads UVs
		} else {
			bufs.depthMesh(pass, cm)
		}
		pass.DrawIndexedInstanced(cm.indices, it.count, it.base)
	}
	r.drawSkinnedShadows(pass, mask) // a spot's pass: the skinned casters (shadowskin.go)
}

// outsideLight reports whether a mesh's bounds, placed by model, lie
// wholly outside a light's clip volume: all eight corners beyond one of
// its sides or past its far plane. The near side is not tested: what
// stands between the light and its near plane is left to the pipeline. A
// box that straddles a side is kept, so nothing that could cast is lost.
func outsideLight(vp *core.Mat4, lo, hi core.Vec3, model *core.Mat4) bool {
	m := vp.Mul(*model)
	var out [5]int
	for c := 0; c < 8; c++ {
		p := core.V3(lo.X, lo.Y, lo.Z)
		if c&1 != 0 {
			p.X = hi.X
		}
		if c&2 != 0 {
			p.Y = hi.Y
		}
		if c&4 != 0 {
			p.Z = hi.Z
		}
		x := m[0]*p.X + m[4]*p.Y + m[8]*p.Z + m[12]
		y := m[1]*p.X + m[5]*p.Y + m[9]*p.Z + m[13]
		z := m[2]*p.X + m[6]*p.Y + m[10]*p.Z + m[14]
		w := m[3]*p.X + m[7]*p.Y + m[11]*p.Z + m[15]
		if x < -w {
			out[0]++
		}
		if x > w {
			out[1]++
		}
		if y < -w {
			out[2]++
		}
		if y > w {
			out[3]++
		}
		if z > w {
			out[4]++
		}
	}
	for _, n := range out {
		if n == 8 {
			return true
		}
	}
	return false
}

// drawMatItems records the material draw list. In the main pass it walks
// r.order (opaques first, then blended back-to-front) and switches pipeline
// only when the variant changes; in the shadow pass it draws the opaque
// items, in the same order, with the depth-only pipelines. vbit is
// matVelBit in a main pass that writes motion vectors too (velPasses), and
// 0 otherwise.
func (r *Renderer3D) drawMatItems(pass *gpu.RenderPass, textures bool, vbit int) {
	bufs := boundBuffers{all: r.noStateFilter, plainIndex: r.noShadowIndex}
	if !textures {
		kind := -1
		var lastGroup *gpu.BindGroup // group 1: a palette or a mask's texture
		// Blended surfaces do not cast shadows.
		for _, i := range r.order[:r.opaque] {
			it := &r.mitems[i]
			// What lies wholly outside the light's volume casts nothing
			// into the map: a city queues thousands of meshes and the
			// shadow area holds a street of them (shadowSignatures marks
			// them by outsideLight: a single instance by its bounds, an
			// instanced draw by the box around all its instances).
			if r.sc.out[i]&(1<<maskSun) != 0 {
				continue
			}
			k := 0
			switch {
			case it.spal != nil:
				k = 1
			case it.mask:
				k = 2
			}
			if k != kind {
				kind = k
				switch k {
				case 1:
					pass.SetPipeline(r.matSkinShadowPL)
					pass.SetBindGroup(0, r.matSkinShadowBind)
				case 2:
					pass.SetPipeline(r.matMaskPL)
					pass.SetBindGroup(0, r.matMaskBinds[maskSun])
				default:
					pass.SetPipeline(r.matShadowPL)
					pass.SetBindGroup(0, r.matShadowBind)
				}
				lastGroup = nil
			}
			var group *gpu.BindGroup
			switch k {
			case 1:
				group = r.paletteGroup(it.spal, palMatShadow, r.matSkinShPalLayout)
				bufs.skinAttrs(pass, it.sattrs)
			case 2:
				group = r.maskBind(it.mat)
			}
			if k != 0 && (group != lastGroup || r.noStateFilter) {
				pass.SetBindGroup(1, group)
				lastGroup = group
			}
			cm := shadowMesh(it.mesh, it.caster)
			if k == 2 {
				bufs.mesh(pass, cm) // the mask reads UVs
			} else {
				bufs.depthMesh(pass, cm)
			}
			pass.DrawIndexedInstanced(cm.indices, it.count, it.base)
		}
		return
	}
	variant := -1
	var lastBind, lastPal *gpu.BindGroup
	// The grids come between the opaque and the see-through. A pass with
	// motion vectors has another target, so there they are drawn after it.
	grids := vbit == 0 && !r.DeferRain
	if grids && r.opaque == len(r.order) {
		defer r.drawGrids(pass)
		grids = false
	}
	for k, i := range r.order {
		it := r.mitems[i]
		if grids && k == r.opaque {
			r.drawGrids(pass)
			variant = -1
		}
		if it.hidden {
			continue // outside the view (cull.go); shadows still drew it
		}
		if it.variant|vbit != variant {
			variant = it.variant | vbit
			pass.SetPipeline(r.matPL[variant])
			pass.SetBindGroup(0, r.matBind[variant])
			lastBind, lastPal = nil, nil
		}
		if b := r.bindGroup(it.mat, variant); b != lastBind {
			pass.SetBindGroup(1, b)
			lastBind = b
		}
		if it.spal != nil {
			// One buffer holds every palette of the frame.
			if b := r.paletteGroup(it.spal, palMat+variant, r.matPalLayout[variant]); b != lastPal || r.noStateFilter {
				pass.SetBindGroup(2, b)
				lastPal = b
			}
			bufs.skinAttrs(pass, it.sattrs)
		}
		bufs.mesh(pass, it.mesh)
		pass.DrawIndexedInstanced(it.mesh.indices, it.count, it.base)
	}
}

// CubeMesh returns the shared unit cube (cached; owned by the renderer).
func (r *Renderer3D) CubeMesh() *Mesh {
	if r.unitCube == nil {
		r.unitCube = r.buildCubeMesh()
	}
	return r.unitCube
}

func (r *Renderer3D) buildCubeMesh() *Mesh {
	type face struct {
		n          core.Vec3
		a, b, c, d core.Vec3
	}
	h := float32(0.5)
	faces := []face{
		{core.V3(0, 0, 1), core.V3(-h, -h, h), core.V3(h, -h, h), core.V3(h, h, h), core.V3(-h, h, h)},
		{core.V3(0, 0, -1), core.V3(h, -h, -h), core.V3(-h, -h, -h), core.V3(-h, h, -h), core.V3(h, h, -h)},
		{core.V3(1, 0, 0), core.V3(h, -h, h), core.V3(h, -h, -h), core.V3(h, h, -h), core.V3(h, h, h)},
		{core.V3(-1, 0, 0), core.V3(-h, -h, -h), core.V3(-h, -h, h), core.V3(-h, h, h), core.V3(-h, h, -h)},
		{core.V3(0, 1, 0), core.V3(-h, h, h), core.V3(h, h, h), core.V3(h, h, -h), core.V3(-h, h, -h)},
		{core.V3(0, -1, 0), core.V3(-h, -h, -h), core.V3(h, -h, -h), core.V3(h, -h, h), core.V3(-h, -h, h)},
	}
	var verts []Vertex3D
	var idx []uint32
	for _, f := range faces {
		base := uint32(len(verts))
		for _, p := range []core.Vec3{f.a, f.b, f.c, f.d} {
			verts = append(verts, Vertex3D{Pos: p, Normal: f.n})
		}
		idx = append(idx, base, base+1, base+2, base, base+2, base+3)
	}
	return r.NewMesh(verts, idx)
}

// NewLines uploads a line mesh: verts joined by indices in pairs. It is
// drawn with DrawLines (1px line segments), never picked and casts no
// shadow. Vertex normals/UVs are unused.
func (r *Renderer3D) NewLines(verts []Vertex3D, indices []uint32) *Mesh {
	return r.Upload(prepareLines(verts, indices))
}

// NewSegments is NewLines over a flat list of segment endpoints (pairs).
func (r *Renderer3D) NewSegments(pts []core.Vec3) *Mesh {
	return r.Upload(PrepareSegments(pts))
}

// SetLineRoom is for meshes with lines on them, such as a model and its
// edges: those queued by Draw, DrawShaded and their like while it is on lie
// about a pixel further back in depth, more where they are steep, so that
// lines at their surface are drawn whole and not in dashes. They look the
// same otherwise, and hide what is a pixel or more behind them. The normals
// have to be those of the faces. A skinned mesh gets none. Begin turns it
// off. The renderer has to know the picture's size (SetRenderSize).
func (r *Renderer3D) SetLineRoom(on bool) { r.lineRoom = on }

// DrawLines queues a line mesh (NewLines/NewSegments) unlit in the colour.
// Width is one pixel; draw a segment twice with a small offset for a
// heavier stroke. On a mesh it needs SetLineRoom.
func (r *Renderer3D) DrawLines(mesh *Mesh, model core.Mat4, color RGBA) {
	if mesh == nil || !mesh.lines {
		return
	}
	r.items = append(r.items, drawItem{mesh: mesh, img: r.white, model: model, tag: -1, lines: true})
	r.data = append(r.data, model[:]...)
	r.data = append(r.data, color.R, color.G, color.B, color.A)
	r.data = append(r.data, 0, 0.6, 1, 0)
}
