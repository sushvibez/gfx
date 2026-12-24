package render

import (
	"fmt"
	"path"
	"strings"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/render/gltf"
)

// Pipeline warming (roadmap G3-06). Creating a render pipeline compiles
// shaders, a stall of milliseconds; the material pass builds its static
// variants when the renderer starts, but the skinned ones only when a
// skinned draw first asks — on the render path, mid-frame. A game warms
// what its cooked content declares before play, and the renderer reports
// every pipeline it creates, flagging one created on the render path that
// nothing declared (OnPipeline), so a trace says what to declare.
//
// The particle pass is built the same lazy way, and costs more: its two
// pipelines, the smoke atlas (made on the CPU) and, for an emitter, the
// two pipelines of its blend came to about 400 ms in the first frame that
// drew an emitter (an integrated GPU, 2026-12-24). NewEmitter therefore
// builds what its emitter's draw needs when the emitter is made, which is
// at load, and WarmParticles does it for SetParticles' sprites; both are
// reported and counted like the material pipelines (roadmap G3-30).

// MaterialVariant is one material pipeline: blended or opaque, culled or
// double-sided, static or skinned. Velocity is its twin that writes motion
// vectors beside the colour, which a frame under a Post with temporal
// anti-aliasing draws with (Post.UseVelocity): a game that turns TAA on
// warms the variants it draws with Velocity set too (WithVelocity).
type MaterialVariant struct {
	Blend, DoubleSided, Skinned bool
	Velocity                    bool
}

// WithVelocity is the variants and, after them, the twin of each that
// writes motion vectors: what WarmMaterials is given for a game that runs
// temporal anti-aliasing.
func WithVelocity(vs ...MaterialVariant) []MaterialVariant {
	out := append([]MaterialVariant(nil), vs...)
	for _, v := range vs {
		if !v.Velocity {
			v.Velocity = true
			out = append(out, v)
		}
	}
	return out
}

func (v MaterialVariant) String() string {
	var parts []string
	for _, p := range []struct {
		on   bool
		y, n string
	}{{v.Blend, "blended", "opaque"}, {v.DoubleSided, "double-sided", "culled"}, {v.Skinned, "skinned", "static"}} {
		if p.on {
			parts = append(parts, p.y)
		} else {
			parts = append(parts, p.n)
		}
	}
	if v.Velocity {
		parts = append(parts, "with motion vectors")
	}
	return strings.Join(parts, " ")
}

func (v MaterialVariant) index() int {
	i := matVariant(v.Blend, v.DoubleSided, v.Skinned)
	if v.Velocity {
		i |= matVelBit
	}
	return i
}

func variantOf(i int) MaterialVariant {
	return MaterialVariant{Blend: i&2 != 0, DoubleSided: i&1 != 0, Skinned: i&matSkinBit != 0, Velocity: i&matVelBit != 0}
}

// PipelineEvent is one pipeline the renderer created.
type PipelineEvent struct {
	// Pass is "material" (the material pipelines), "base" (the
	// base-colour pass's skinned pipeline, which an unmapped GPU-skinned
	// model draws with), "particles" (the particle pass's, which draw
	// SetParticles' sprites) or "emitter" (an emitter's draw).
	Pass    string
	Variant MaterialVariant // of "material" and "base"
	// Name is which pipeline of "particles" ("hard", against the pass's
	// depth, or "soft", fading against the stored depth) or of "emitter"
	// ("blended hard", "blended soft", "added hard", "added soft").
	Name string
	// Warm: created before play, by WarmMaterials, WarmParticles,
	// NewEmitter or SetParams. Otherwise a draw needed it on the render
	// path.
	Warm bool
}

func (e PipelineEvent) String() string {
	what := e.Pass + " " + e.Variant.String()
	hint := " was not declared — warm it before play (WarmMaterials, or cook a mesh that uses it)"
	switch e.Pass {
	case "particles":
		what, hint = e.Pass+" "+e.Name, " was not built before play (WarmParticles)"
	case "emitter":
		what, hint = e.Pass+" "+e.Name, " was not built before play (NewEmitter and SetParams build their emitter's)"
	}
	if e.Warm {
		return "pipeline warmed: " + what
	}
	return "pipeline created on the render path: " + what + hint
}

// WarmMaterials builds the pipelines for the variants before any draw
// needs them (those already built cost nothing). A skinned variant warms
// the base pass's skinned pipeline too: a skinned model without maps
// draws with that one.
func (r *Renderer3D) WarmMaterials(vs ...MaterialVariant) error {
	r.warming = true
	defer func() { r.warming = false }()
	for _, v := range vs {
		if !v.Skinned {
			if v.Velocity && !r.ensureMatVariant(v.index()) {
				return fmt.Errorf("render: material %s: the pipeline could not be built", v)
			}
			continue // the other static variants are built with the renderer
		}
		if !r.ensureMatSkin(v.index()) || !r.ensureLegacySkin() {
			return fmt.Errorf("render: material %s: the skinned pipeline could not be built", v)
		}
	}
	return nil
}

// WarmParticles builds the particle pass before any frame needs it: its
// two pipelines and the smoke atlas, which the first frame with
// SetParticles' sprites in it otherwise waits for. (An emitter needs no
// call: NewEmitter builds what its draw needs.)
func (r *Renderer3D) WarmParticles() error {
	was := r.warming
	r.warming = true
	defer func() { r.warming = was }()
	if !r.initParticles() {
		return fmt.Errorf("render: the particle pass could not be built")
	}
	return nil
}

// warmEmitterDraw builds what drawing an emitter of one blend needs,
// outside a frame (NewEmitter, SetParams): the particle pass, whose atlas
// and camera block the draw shares, and the blend's own two pipelines.
// What cannot be built is left for the frame to find (and to skip).
func (r *Renderer3D) warmEmitterDraw(additive bool) {
	was := r.warming
	r.warming = true
	defer func() { r.warming = was }()
	added := 0
	if additive {
		added = 1
	}
	if r.initParticles() {
		r.emitterPipelines(added)
	}
}

// notePipeline reports a material or base pipeline built now.
func (r *Renderer3D) notePipeline(pass string, variant int) {
	r.notePipelineEvent(PipelineEvent{Pass: pass, Variant: variantOf(variant), Warm: r.warming})
}

// notePassPipeline reports a pipeline of the particle pass or of an
// emitter's draw built now.
func (r *Renderer3D) notePassPipeline(pass, name string) {
	r.notePipelineEvent(PipelineEvent{Pass: pass, Name: name, Warm: r.warming})
}

func (r *Renderer3D) notePipelineEvent(e PipelineEvent) {
	if e.Warm {
		r.pipesWarm++
	} else {
		r.pipesOnPath++
	}
	if r.OnPipeline != nil {
		r.OnPipeline(e)
	}
}

// PipelineCounts is how many pipelines were built by warming and on the
// render path since the renderer started: the material and base ones, the
// particle pass's and the emitters' draw pipelines (those OnPipeline
// hears of; an emitter's compute pipeline is built by the first
// NewEmitter and is not among them).
func (r *Renderer3D) PipelineCounts() (warm, onPath int) { return r.pipesWarm, r.pipesOnPath }

// MaterialVariantsOf lists the material variants a document's primitives
// draw with through Model.Draw, each once, in order of first use.
// Skinned primitives use the skinned variants only while GPUSkinning is
// on (the CPU path deforms into a static mesh).
func MaterialVariantsOf(doc *gltf.Document) []MaterialVariant {
	skinnedMesh := map[int]bool{}
	for _, n := range doc.Nodes {
		if n.Mesh >= 0 && n.Skin >= 0 {
			skinnedMesh[n.Mesh] = true
		}
	}
	seen := map[MaterialVariant]bool{}
	var out []MaterialVariant
	for mi, m := range doc.Meshes {
		for _, p := range m.Primitives {
			v := MaterialVariant{Skinned: skinnedMesh[mi] && GPUSkinning}
			if p.Material >= 0 && p.Material < len(doc.Materials) {
				mat := doc.Materials[p.Material]
				v.Blend, v.DoubleSided = mat.AlphaMode == "BLEND", mat.DoubleSided
			}
			if !seen[v] {
				seen[v] = true
				out = append(out, v)
			}
		}
	}
	return out
}

// WarmFromManifest warms the variants every cooked mesh in a manifest
// uses and returns them. read opens a cooked output by its manifest path;
// a mesh's "content:<id>" references resolve through the manifest.
func (r *Renderer3D) WarmFromManifest(m *content.Manifest, read func(outPath string) ([]byte, error)) ([]MaterialVariant, error) {
	resolve := func(uri string) ([]byte, error) {
		idText, ok := strings.CutPrefix(uri, "content:")
		if !ok {
			return nil, fmt.Errorf("render: %q is not a content reference", uri)
		}
		id, err := content.ParseID(idText)
		if err != nil {
			return nil, err
		}
		e := m.Find(id)
		if e == nil || len(e.Outputs) == 0 {
			return nil, fmt.Errorf("render: content %s is not in the manifest", id)
		}
		return read(e.Outputs[0].Path)
	}
	seen := map[MaterialVariant]bool{}
	var all []MaterialVariant
	for _, e := range m.Entries {
		if e.Kind != "mesh" {
			continue
		}
		for _, o := range e.Outputs {
			if ext := strings.ToLower(path.Ext(o.Path)); ext != ".gltf" && ext != ".glb" {
				continue
			}
			data, err := read(o.Path)
			if err != nil {
				return nil, fmt.Errorf("render: warm %s: %w", e.Source, err)
			}
			doc, err := gltf.Parse(data, resolve)
			if err != nil {
				return nil, fmt.Errorf("render: warm %s: %w", e.Source, err)
			}
			for _, v := range MaterialVariantsOf(doc) {
				if !seen[v] {
					seen[v] = true
					all = append(all, v)
				}
			}
		}
	}
	return all, r.WarmMaterials(all...)
}
