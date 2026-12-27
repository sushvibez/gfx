package render

import "github.com/sushvibez/gfx/gpu"

// The depth maps shadows are read from are the largest things a Renderer3D
// owns: 16 MB for the sun's, 4 for each spot light's and for the sky's. Many
// renderers never fill one (a product shot, a view cube, a scene whose
// shadow volume stands elsewhere), so each map starts as a single texel and
// gets its size when something is to be drawn into it. An empty map lights
// everything, however large it is, so the picture is the same.

// makeShadowMaps makes the single texels.
func (r *Renderer3D) makeShadowMaps() {
	r.remakeMap(&r.shadowMap, &r.shadowView, 1)
	for i := range r.spotMaps {
		r.remakeMap(&r.spotMaps[i], &r.spotViews[i], 1)
	}
	r.remakeMap(&r.skyMap, &r.skyView, 1)
}

func (r *Renderer3D) remakeMap(t **gpu.Texture, v **gpu.TextureView, size int) {
	rel(*v)
	rel(*t)
	*t = r.device.CreateShadowMap(size)
	*v = (*t).CreateView()
}

// sizeSunMap makes the sun's map at its size, and every bind group that
// reads it.
func (r *Renderer3D) sizeSunMap() {
	r.sunSized = true
	r.remakeMap(&r.shadowMap, &r.shadowView, r.shadowSize)
	r.sc.valid[maskSun] = false // a new map holds nothing
	r.growDraws(r.draws.Size())
	r.rebuildMDraws()
	r.particleFrameBinds() // the emitters look for themselves (prepareEmitters)
}

// sizeMaps gives the maps of the first n spot lights, and the sky's, their
// size.
func (r *Renderer3D) sizeMaps(n int, sky bool) {
	made := false
	for i := range n {
		if !r.spotSized[i] {
			r.spotSized[i], made = true, true
			r.remakeMap(&r.spotMaps[i], &r.spotViews[i], spotShadowSize)
			r.sc.valid[maskSpot+i] = false
		}
	}
	if sky && !r.skySized {
		r.skySized, made = true, true
		r.remakeMap(&r.skyMap, &r.skyView, skyMapSize)
		r.sc.valid[maskSky] = false
	}
	if made {
		r.rebuildMDraws()
	}
}

// sunCasts reports whether anything queued stands in the sun's shadow
// volume.
func (r *Renderer3D) sunCasts() bool {
	vp := &r.lastLightVP
	for i := range r.items {
		it := &r.items[i]
		if !it.lines && (it.spal != nil || !outsideLight(vp, it.mesh.bmin, it.mesh.bmax, &it.model)) {
			return true
		}
	}
	for i := range r.mitems {
		it := &r.mitems[i]
		if !it.noCast && (it.spal != nil || !r.outsidePass(it, vp)) {
			return true
		}
	}
	return false
}
