package render

// Material is the 3D renderer's surface description (DESIGN.md §9): a
// Cook-Torrance PBR material with the texture set a Poly Haven / glTF asset
// actually ships — base colour, tangent-space normal map, packed ARM
// (occlusion/roughness/metalness) or a standalone grayscale roughness map,
// and emission — plus two projection tricks that matter for level geometry:
// world-space TRIPLANAR projection (no UVs needed, no stretching on cliffs)
// and stochastic HEX TILING, which kills the visible grid a tiled texture
// otherwise stamps across a large surface.
//
// Every numeric field treats its zero value as "the sensible default", so a
// bare &Material{Albedo: img} is a white, opaque, unit-scaled surface:
// Color black-zero means white, Alpha 0 means opaque, UVScale/NormalScale 0
// mean 1, and Roughness 0 with a roughness texture bound means "take the
// texture".
//
//	r.DrawMaterial(wall, model, &render.Material{
//	        Albedo: diff, Normal: nor, ARM: arm,
//	        UVScale: 4, AntiTile: true,
//	})

import (
	"math"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// Material describes a surface for DrawMaterial / DrawInstanced.
type Material struct {
	// Texture maps. All are optional; nil falls back to a neutral 1x1.
	Albedo *Image3D // base colour, sRGB-encoded
	Normal *Image3D // tangent-space normal map (OpenGL +Y convention)
	ARM    *Image3D // packed: R = ambient occlusion, G = roughness, B = metallic
	// RoughnessMap is a standalone grayscale roughness map, the
	// alternative to a packed ARM (the scalar Roughness below keeps the
	// plain name, so the map takes the -Map suffix).
	RoughnessMap *Image3D
	Emissive     *Image3D // emission colour, sRGB-encoded

	// RoughnessChannel selects which channel of RoughnessMap to read
	// (0 = R, 1 = G, 2 = B). Ignored when ARM is set.
	RoughnessChannel uint8

	Color       RGBA    // base colour tint (zero = opaque white)
	Metallic    float32 // 0..1, multiplied with the ARM blue channel
	Roughness   float32 // 0..1, multiplied with the roughness texture
	NormalScale float32 // normal-map strength (zero = 1)
	UVScale     float32 // texture repeats per UV/world unit (zero = 1)

	// UVTransform moves the mesh's UVs before every map of the material is
	// read (and before UVScale): the 3x2 matrix, by columns,
	//
	//	u' = m[0]*u + m[2]*v + m[4]
	//	v' = m[1]*u + m[3]*v + m[5]
	//
	// which is what glTF's KHR_texture_transform is (gltf.TextureTransform's
	// Matrix). All zero means none. One transform serves all the maps; a
	// normal map under it takes its tangent frame from the transformed UVs'
	// derivatives, not the mesh's tangents. Triplanar and Sea materials
	// read no UVs and ignore it.
	UVTransform [6]float32

	// Triplanar projects the maps from world space on the three axis
	// planes, blended by |n|^4 — no UVs needed and no stretching.
	Triplanar bool
	// AntiTileRotation scales the per-cell random rotation hex tiling
	// applies, as a fraction of a full turn: zero means the technique's
	// default of 1 (fully random), which is right for rock, sand, grass
	// and other unoriented material. An ORIENTED texture — a brick bond,
	// planks, tiles — scrambles under full rotation; give it something
	// like 0.05 to break the repetition while keeping the courses
	// readable, or a value near zero for offsets only.
	AntiTileRotation float32

	// AntiTile enables stochastic hex tiling: three hex-lattice samples
	// with a per-cell random offset and rotation, blended by sharpened
	// barycentric weights through a variance-preserving mix. This is the
	// fix for the repeating-grid look of a tiled texture.
	AntiTile bool

	// Water animates the surface as water: Normal is a wave map, sampled as
	// two layers scrolling across each other in the horizontal plane
	// (FrameSettings.Time moves them; UVScale sets the wave size,
	// NormalScale their height). Pair it with a dark Color, a low
	// Roughness and FrameSettings.SkyReflection.
	Water bool

	// Sea makes it open water with real waves, foam and a ship's wake (see
	// Sea). Nil costs a skipped branch.
	Sea *Sea

	// Splat blends a second texture set over this one by the surface's
	// slope: the material reads as itself on the flats and as the splat
	// layer on the steeps (grass and rock on a heightfield), with a soft
	// seam broken by a noise so it follows the slope, not the triangles.
	// Nil costs nothing.
	Splat *SplatLayer

	// Macro breaks up a tiled texture's repeat at the scale the eye finds
	// it (a stain or a light stone recurring every tile): the albedo, and
	// lightly the roughness, vary by 1 ± Macro over a two-octave value
	// noise in world space (3D, so walls and ceilings vary as floors do),
	// and a second sample of the albedo at about a fifth of the scale is
	// mixed in at Macro strength. 0 is off and costs a skipped branch;
	// 0.1–0.2 suits floors and walls.
	Macro float32
	// MacroScale is the macro noise's cell size in metres (0 = 6).
	MacroScale float32

	Emission float32 // emissive multiplier (0 = no emission unless Emissive is set)
	Unlit    bool    // skip lighting entirely (still tonemapped-free, display colour)

	DoubleSided bool    // draw back faces too, with flipped normals
	Alpha       float32 // 1 (or 0) = opaque; <1 = alpha-blended, drawn after opaques back-to-front

	// AlphaCutoff is an opaque material's alpha mask (glTF alphaMode
	// MASK): a texel whose alpha (texture times Color.A) is below it is
	// discarded, the rest drawn fully opaque. 0 means the default cutout
	// at 0.5 (foliage, grates); a negative value draws every texel (no
	// mask). Blended materials (Alpha < 1) are not masked.
	AlphaCutoff float32

	// Canopy (0…1) shades the sunlight on a mass of leaves (a tree's
	// crown, a hedge) as seen from where the camera stands: what is seen
	// of a crown is leaves, and only the ones on the sun's side of it are
	// lit, so a crown seen from the sun's side is bright and one seen
	// toward the sun shows its shaded leaves. The direct sun is scaled by
	// mix(1, (1 + v·l)/2, Canopy), v toward the eye and l toward the sun,
	// and the shaded side gains what the leaves pass through, 0.2 of the
	// light, Canopy · 0.2 · albedo/π · sun · max(−n·l, 0) · (1 − v·l)/2
	// (strongest looking into the sun). 0 is off.
	Canopy float32
	// CanopyTransmit is the share of the sunlight a leaf of a Canopy
	// material passes on (the 0.2 above; 0 = 0.2): what lights a crown
	// seen toward the sun.
	CanopyTransmit float32

	// GlowSky (0…1) is the share of FrameSettings.GlowSkyLight this
	// material takes: 0, the default, none. The glow round a hazy sun
	// lights rough, matte things standing low in the street (a hedge, a
	// kerb); glass and glossy facades mirror the sky instead, and a crown
	// seen from its shaded side shows its own leaves' shade.
	GlowSky float32

	// SunSpecular scales the sun's specular lobe on this material, on top
	// of FrameSettings.SunSpecular (0 = 1): leaves lit at a grazing angle
	// shine more than the ground's sun lobe allows when that is set for
	// the road.
	SunSpecular float32

	// Cached GPU bind groups for this texture set, one per material
	// pipeline variant (an "auto" pipeline layout is only compatible with
	// the pipeline that derived it), rebuilt when the maps change. Not
	// part of the public value.
	bind    [matVariants]*gpu.BindGroup
	bindKey [7]*Image3D
	bindOf  *Renderer3D
	// maskBind is the base colour bound for the masked shadow pipeline
	// (fs_shadow_mask), for maskKey on maskOf.
	mask    *gpu.BindGroup
	maskKey *Image3D
	maskOf  *Renderer3D
	// Its rank among the frame's materials (Renderer3D.orderDraws).
	orderStamp uint64
	orderRank  int32
	// Its record in the frame's material table (Renderer3D.matIndex): the
	// last one written for it, in the frame recStamp numbers.
	recStamp uint64
	recIndex uint32
}

// SplatLayer is a Material's steep layer: a second texture set sampled
// with the material's own projection (UVs or Triplanar, AntiTile alike)
// and blended in where the surface is steeper than SlopeDegrees. Per
// pixel, with n the world normal and j a noise in 0…1 over the ground,
//
//	th = cos(SlopeDegrees) + (j − 0.5)·Jitter
//	t  = smoothstep(th − Softness, th + Softness, n.y)
//
// and every channel (colour, normal, occlusion, roughness, metalness) is
// mix(splat, material, t). Zero values mean the defaults, as on Material.
type SplatLayer struct {
	Albedo *Image3D // base colour, sRGB-encoded (nil: white)
	Normal *Image3D // tangent-space normal map (nil: the geometry's normal)
	ARM    *Image3D // packed occlusion, roughness, metalness (nil: 1, 1, 1)

	Color       RGBA    // tint (zero = opaque white)
	Metallic    float32 // multiplied with ARM's blue channel
	Roughness   float32 // multiplied with ARM's green channel (0 with ARM bound: the texture's)
	NormalScale float32 // normal-map strength (zero = 1)

	// SlopeDegrees is the slope at the middle of the seam, from level
	// (zero = 35°).
	SlopeDegrees float32
	// Softness is the seam's half-width in cosine units (zero = 0.12).
	Softness float32
	// Jitter is how far the noise moves the threshold, in cosine units
	// (zero = 0.12; negative = none).
	Jitter float32
	// JitterFrequency is the noise's cells per metre (zero = 0.5, so the
	// seam breaks up at about two metres and its finer octave at half one).
	JitterFrequency float32
}

// resolve applies the zero-means-default rules; the flags say which maps
// are bound.
func (s *SplatLayer) resolve() (color RGBA, p2 [3]float32, p4 [4]float32, flags int) {
	color = s.Color
	if color == (RGBA{}) {
		color = RGBA{R: 1, G: 1, B: 1, A: 1}
	}
	deg := s.SlopeDegrees
	if deg == 0 {
		deg = 35
	}
	soft := s.Softness
	if soft == 0 {
		soft = 0.12
	}
	jit := s.Jitter
	if jit == 0 {
		jit = 0.12
	}
	jit = max(jit, 0)
	freq := s.JitterFrequency
	if freq == 0 {
		freq = 0.5
	}
	ns := s.NormalScale
	if ns == 0 {
		ns = 1
	}
	metal, rough := s.Metallic, s.Roughness
	flags = matSplat
	if s.Normal != nil {
		flags |= matSplatNormal
	}
	if s.ARM != nil {
		flags |= matSplatARM
		if rough == 0 {
			rough = 1
		}
		if metal == 0 {
			metal = 1
		}
	}
	p2 = [3]float32{float32(math.Cos(float64(deg) * math.Pi / 180)), soft, jit}
	p4 = [4]float32{metal, rough, ns, freq}
	return
}

// Release frees the material's cached bind group. Textures are owned by the
// caller and are not released.
func (m *Material) Release() {
	if m.mask != nil {
		m.mask.Release()
		m.mask = nil
	}
	for v := range m.bind {
		if m.bind[v] != nil {
			m.bind[v].Release()
			m.bind[v] = nil
		}
	}
	m.bindKey, m.bindOf = [7]*Image3D{}, nil
}

// material flag bits, mirrored by the WGSL fragment stage.
const (
	matTriplanar = 1 << iota
	matAntiTile
	matUnlit
	matHasNormal
	matHasARM
	matHasRough
	matHasEmissive
	matWater
	matSplat
	matSplatNormal
	matSplatARM
	matMacro
	matSea
	matSampleAll // tests only: read the ARM maps even when none is bound
	matUVTransform
)

// uvIdentity is the UV transform that moves nothing.
var uvIdentity = [6]float32{1, 0, 0, 1, 0, 0}

// matForceUVTransform makes every material resolve with matUVTransform (the
// identity when it has none), so a test can render the same scene through
// the transformed and the plain UV paths.
var matForceUVTransform bool

// matForceSamples makes every material resolve with matSampleAll, so a
// test can render the same scene with and without the gated texture reads.
var matForceSamples bool

// resolved is the material flattened to what the shader consumes, with
// every "zero means default" rule already applied on the CPU.
type resolved struct {
	color                         RGBA
	metallic, roughness           float32
	normalScale, uvScale          float32
	flags, emission, alpha, rchan float32
	antiRot                       float32
	// The splat layer (zeros when none): its colour, the threshold's
	// cosine, softness and jitter, and its metallic, roughness, normal
	// scale and noise frequency.
	splatColor RGBA
	splatP2    [3]float32
	splatP4    [4]float32
	// Macro variation: strength and noise frequency (per metre); zeros
	// when off.
	macro [2]float32
	// cutoff is the alpha mask threshold (0.5 unless set; 0: none).
	cutoff   float32
	canopy   float32
	sunSpec  float32
	glowSky  float32
	transmit float32
	// uvXform is Material.UVTransform (the identity unless matUVTransform
	// is among the flags).
	uvXform [6]float32
}

func (m *Material) resolve() resolved {
	r := resolved{
		color:       m.Color,
		metallic:    m.Metallic,
		roughness:   m.Roughness,
		normalScale: m.NormalScale,
		uvScale:     m.UVScale,
		alpha:       m.Alpha,
		emission:    m.Emission,
		rchan:       float32(m.RoughnessChannel),
		antiRot:     m.AntiTileRotation,
	}
	if r.antiRot == 0 {
		r.antiRot = 1
	}
	r.canopy = min(max(m.Canopy, 0), 1)
	r.glowSky = min(max(m.GlowSky, 0), 1)
	r.transmit = m.CanopyTransmit
	if r.transmit <= 0 {
		r.transmit = canopyTransmitDefault
	}
	r.sunSpec = m.SunSpecular
	if r.sunSpec <= 0 {
		r.sunSpec = 1
	}
	switch {
	case m.AlphaCutoff == 0:
		r.cutoff = 0.5
	case m.AlphaCutoff > 0:
		r.cutoff = m.AlphaCutoff
	}
	if r.color == (RGBA{}) {
		r.color = RGBA{R: 1, G: 1, B: 1, A: 1}
	}
	if r.color.A == 0 {
		r.color.A = 1
	}
	if r.normalScale == 0 {
		r.normalScale = 1
	}
	if r.uvScale == 0 {
		r.uvScale = 1
	}
	if r.alpha == 0 {
		r.alpha = 1
	}
	var flags int
	if m.Triplanar {
		flags |= matTriplanar
	}
	if m.AntiTile {
		flags |= matAntiTile
	}
	if m.Unlit {
		flags |= matUnlit
	}
	if m.Normal != nil {
		flags |= matHasNormal
	}
	switch {
	case m.ARM != nil:
		flags |= matHasARM
	case m.RoughnessMap != nil:
		flags |= matHasRough
	}
	if m.Water && m.Normal != nil {
		flags |= matWater
	}
	if s := m.Sea; s != nil {
		// In the splat's and macro's places: a sea has neither.
		flags |= matSea | matWater
		flags &^= matHasNormal | matTriplanar
		r.antiRot = s.Height
		r.splatP2 = [3]float32{s.peak(), s.Heading, min(max(s.Choppy, 0), 1)}
		r.splatColor = RGBA{R: s.DriftX, G: s.DriftZ, B: s.Speed, A: s.Foam}
		r.splatP4 = [4]float32{s.HullLength / 2, s.HullBeam / 2, s.CutX, s.HullX}
		r.macro = [2]float32{s.CutHalf, s.CutWide}
	}
	if m.Emissive != nil {
		flags |= matHasEmissive
		if r.emission == 0 {
			r.emission = 1
		}
	}
	// A bound roughness/metalness map with no explicit scalar means "use
	// the texture", i.e. a multiplier of 1 rather than 0.
	if flags&(matHasARM|matHasRough) != 0 && r.roughness == 0 {
		r.roughness = 1
	}
	if flags&matHasARM != 0 && r.metallic == 0 {
		r.metallic = 1
	}
	if m.Splat != nil && m.Sea == nil {
		var sf int
		r.splatColor, r.splatP2, r.splatP4, sf = m.Splat.resolve()
		flags |= sf
	}
	if m.Macro > 0 && m.Sea == nil {
		flags |= matMacro
		scale := m.MacroScale
		if scale <= 0 {
			scale = 6
		}
		r.macro = [2]float32{m.Macro, 1 / scale}
	}
	if matForceSamples {
		flags |= matSampleAll
	}
	r.uvXform = uvIdentity
	if m.Sea == nil && !m.Triplanar {
		if m.UVTransform != ([6]float32{}) && m.UVTransform != uvIdentity {
			flags |= matUVTransform
			r.uvXform = m.UVTransform
		} else if matForceUVTransform {
			flags |= matUVTransform
		}
	}
	r.flags = float32(flags)
	return r
}

// bindGroup returns (building or rebuilding as needed) the group-1 bind
// group holding this material's four texture views plus the mip/aniso
// sampler, for one material pipeline variant.
//
// Materials without textures share the group of the renderer's own: only the
// colour tells them apart, and a program may well make one for each draw and
// never release it.
func (r *Renderer3D) bindGroup(m *Material, variant int) *gpu.BindGroup {
	if m != &r.defaultMat && m.Albedo == nil && m.Normal == nil && m.ARM == nil && m.RoughnessMap == nil && m.Emissive == nil &&
		(m.Splat == nil || m.Splat.Albedo == nil && m.Splat.Normal == nil && m.Splat.ARM == nil) {
		return r.bindGroup(&r.defaultMat, variant)
	}
	pick := func(img, fallback *Image3D) *Image3D {
		if img == nil {
			return fallback
		}
		return img
	}
	albedo := pick(m.Albedo, r.white)
	normal := pick(m.Normal, r.flatNormal)
	rough := m.ARM
	if rough == nil {
		rough = m.RoughnessMap
	}
	rough = pick(rough, r.white)
	emis := pick(m.Emissive, r.black)
	var sp SplatLayer
	if m.Splat != nil {
		sp = *m.Splat
	}
	sAlb, sNor, sARM := pick(sp.Albedo, r.white), pick(sp.Normal, r.flatNormal), pick(sp.ARM, r.white)
	key := [7]*Image3D{albedo, normal, rough, emis, sAlb, sNor, sARM}
	if m.bindKey != key || m.bindOf != r {
		for v := range m.bind {
			if m.bind[v] != nil {
				m.bind[v].Release()
				m.bind[v] = nil
			}
		}
		m.bindKey, m.bindOf = key, r
	}
	if m.bind[variant] == nil {
		m.bind[variant] = r.device.CreateBindGroup(r.matTexLayout[variant],
			gpu.BindGroupEntry{Binding: 0, Sampler: r.mipSampler},
			gpu.BindGroupEntry{Binding: 1, TextureView: albedo.view},
			gpu.BindGroupEntry{Binding: 2, TextureView: normal.view},
			gpu.BindGroupEntry{Binding: 3, TextureView: rough.view},
			gpu.BindGroupEntry{Binding: 4, TextureView: emis.view},
			gpu.BindGroupEntry{Binding: 5, TextureView: sAlb.view},
			gpu.BindGroupEntry{Binding: 6, TextureView: sNor.view},
			gpu.BindGroupEntry{Binding: 7, TextureView: sARM.view},
		)
	}
	return m.bind[variant]
}

// maskBind is a masked material's group 1 for the masked shadow pipeline:
// its base colour and the sampler, which is all fs_shadow_mask reads.
func (r *Renderer3D) maskBind(m *Material) *gpu.BindGroup {
	if m.Albedo == nil {
		m = &r.defaultMat
	}
	albedo := m.Albedo
	if albedo == nil {
		albedo = r.white
	}
	if m.mask != nil && (m.maskKey != albedo || m.maskOf != r) {
		m.mask.Release()
		m.mask = nil
	}
	if m.mask == nil {
		m.mask = r.device.CreateBindGroup(r.matMaskTex,
			gpu.BindGroupEntry{Binding: 0, Sampler: r.mipSampler},
			gpu.BindGroupEntry{Binding: 1, TextureView: albedo.view},
		)
		m.maskKey, m.maskOf = albedo, r
	}
	return m.mask
}

// ---- mipmapped textures ----------------------------------------------------

// NewImage3DMipmapped uploads RGBA8 pixels as a 3D texture with a full mip
// chain, box-filtered on the CPU. Minified material maps alias badly
// without it — and the hex-tiling and triplanar paths rely on the smallest
// level being the texture's average colour, which is what the
// variance-preserving blend needs.
func (r *Renderer3D) NewImage3DMipmapped(w, h int, rgba []byte) *Image3D {
	levels := gpu.MipLevels(w, h)
	tex := r.device.CreateTexture2DMips(w, h, gpu.FormatRGBA8Unorm,
		gpu.TextureBinding|gpu.TextureCopyDst, levels)
	r.queue.WriteTextureMip(tex, 0, w, h, rgba)
	lw, lh, src := w, h, rgba
	for level := 1; level < levels; level++ {
		src, lw, lh = downsampleRGBA(src, lw, lh)
		r.queue.WriteTextureMip(tex, level, lw, lh, src)
	}
	// The base pipelines (DrawPBR and the rest) read the image through its
	// own bind group: give it the trilinear sampler too, or they would
	// snap between levels (the plain sampler has no mip filter).
	view := tex.CreateView()
	bind := r.device.CreateBindGroup(r.texLayout,
		gpu.BindGroupEntry{Binding: 0, Sampler: r.mipSampler},
		gpu.BindGroupEntry{Binding: 1, TextureView: view},
	)
	return &Image3D{tex: tex, view: view, bind: bind, holes: hasHoles(rgba), levels: levels}
}

// downsampleRGBA box-filters one mip level to the next, halving each
// dimension (floor, minimum 1) the way WebGPU sizes a mip chain.
func downsampleRGBA(src []byte, w, h int) ([]byte, int, int) {
	nw, nh := max(w/2, 1), max(h/2, 1)
	dst := make([]byte, nw*nh*4)
	for y := range nh {
		y0 := min(2*y, h-1)
		y1 := min(2*y+1, h-1)
		for x := range nw {
			x0 := min(2*x, w-1)
			x1 := min(2*x+1, w-1)
			o := (y*nw + x) * 4
			a := (y0*w + x0) * 4
			b := (y0*w + x1) * 4
			c := (y1*w + x0) * 4
			d := (y1*w + x1) * 4
			for k := range 4 {
				dst[o+k] = byte((uint32(src[a+k]) + uint32(src[b+k]) + uint32(src[c+k]) + uint32(src[d+k]) + 2) / 4)
			}
		}
	}
	return dst, nw, nh
}

// ---- tangents --------------------------------------------------------------

// generateTangents fills in per-vertex tangents from the UV parametrisation
// (a MikkTSpace-lite: accumulate each triangle's UV-derived tangent and
// bitangent at its corners, then Gram-Schmidt against the normal and store
// the handedness in W). Normal mapping needs a tangent frame, and neither
// the primitive builders nor most mesh sources supply one. Triangles with a
// degenerate UV triangle (a cube built without texcoords, say) contribute
// nothing, leaving a zero tangent that the shader detects and replaces with
// a screen-space derivative frame.
func generateTangents(verts []Vertex3D, idx []uint32) {
	tan := make([]core.Vec3, len(verts))
	bit := make([]core.Vec3, len(verts))
	for i := 0; i+2 < len(idx); i += 3 {
		i0, i1, i2 := idx[i], idx[i+1], idx[i+2]
		if int(i0) >= len(verts) || int(i1) >= len(verts) || int(i2) >= len(verts) {
			continue
		}
		v0, v1, v2 := &verts[i0], &verts[i1], &verts[i2]
		e1 := v1.Pos.Sub(v0.Pos)
		e2 := v2.Pos.Sub(v0.Pos)
		du1, dv1 := v1.U-v0.U, v1.V-v0.V
		du2, dv2 := v2.U-v0.U, v2.V-v0.V
		det := du1*dv2 - du2*dv1
		if det > -1e-12 && det < 1e-12 {
			continue
		}
		f := 1 / det
		t := e1.Scale(dv2 * f).Sub(e2.Scale(dv1 * f))
		b := e2.Scale(du1 * f).Sub(e1.Scale(du2 * f))
		for _, j := range [3]uint32{i0, i1, i2} {
			tan[j] = tan[j].Add(t)
			bit[j] = bit[j].Add(b)
		}
	}
	for i := range verts {
		t := tan[i]
		if t.Length() < 1e-9 {
			verts[i].Tan = core.Vec4{}
			continue
		}
		n := verts[i].Normal
		if n.Length() > 1e-9 {
			n = n.Normalize()
			t = t.Sub(n.Scale(n.Dot(t))) // Gram-Schmidt
		}
		if t.Length() < 1e-9 {
			verts[i].Tan = core.Vec4{}
			continue
		}
		t = t.Normalize()
		w := float32(1)
		if n.Cross(t).Dot(bit[i]) < 0 {
			w = -1
		}
		verts[i].Tan = core.V4(t.X, t.Y, t.Z, w)
	}
}

// hasTangents reports whether any vertex already carries a tangent, so a
// mesh source that supplies its own (glTF) is left alone.
func hasTangents(verts []Vertex3D) bool {
	for i := range verts {
		if verts[i].Tan != (core.Vec4{}) {
			return true
		}
	}
	return false
}
