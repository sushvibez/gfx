package render

import "fmt"

// Sprites (roadmap G2-02): named regions of one atlas image, drawn as
// textured quads through the 2D batcher, so they keep their place in the
// draw order with everything else the 2D renderer draws (alpha blending
// is in call order).

// Atlas is an image with named pixel regions.
type Atlas struct {
	img     *Image
	w, h    int
	regions map[string]AtlasRegion
}

// AtlasRegion is a pixel rectangle of an atlas.
type AtlasRegion struct {
	atlas      *Atlas
	X, Y, W, H int
}

// NewAtlas wraps an image of w×h pixels (the size its regions are given
// in).
func NewAtlas(img *Image, w, h int) *Atlas {
	return &Atlas{img: img, w: w, h: h, regions: map[string]AtlasRegion{}}
}

// Add names a region; it must lie inside the atlas and have an area.
func (a *Atlas) Add(name string, x, y, w, h int) (AtlasRegion, error) {
	// Each extent against the space left, so x+w cannot wrap around.
	if w <= 0 || h <= 0 || x < 0 || y < 0 || w > a.w || h > a.h || x > a.w-w || y > a.h-h {
		return AtlasRegion{}, fmt.Errorf("render: atlas region %q (%d,%d %dx%d) is outside the %dx%d atlas", name, x, y, w, h, a.w, a.h)
	}
	if _, dup := a.regions[name]; dup {
		return AtlasRegion{}, fmt.Errorf("render: atlas region %q added twice", name)
	}
	r := AtlasRegion{atlas: a, X: x, Y: y, W: w, H: h}
	a.regions[name] = r
	return r, nil
}

// Region returns a named region.
func (a *Atlas) Region(name string) (AtlasRegion, bool) {
	r, ok := a.regions[name]
	return r, ok
}

// Sprite is how to draw an atlas region.
//
// Region isolation: a sprite samples only its own region. The texture
// coordinates run between the centres of the region's edge texels (the
// region inset by half a texel on each side), so linear filtering never
// reaches a neighbouring region's texels, however far the sprite is
// scaled; a 1x1 region draws as its one colour. Regions need no gutters.
type Sprite struct {
	Region AtlasRegion
	// W, H is the drawn size in pixels (zero: the region's own size).
	W, H float32
	// Pivot is the point of the sprite placed at the draw position, as a
	// fraction of its size: (0,0) the top-left (the zero value), (0.5,0.5)
	// the centre, (0.5,1) the middle of the bottom edge.
	Pivot [2]float32
	// Rot turns the sprite about its pivot, radians, clockwise on screen
	// (screen y points down).
	Rot float32
	// Tint multiplies the image's colour and alpha; the zero value draws
	// it as it is.
	Tint RGBA
	// FlipX and FlipY mirror the image inside its box. The box and the
	// pivot stay where they are: a sprite pivoted at its left edge and
	// flipped still has its box to the right of the draw position.
	FlipX, FlipY bool
}

// DrawSprite draws s with its pivot at (x, y), through the current
// transform.
func (r *Renderer2D) DrawSprite(s Sprite, x, y float32) {
	a := s.Region.atlas
	if a == nil || a.img == nil || s.Region.W <= 0 || s.Region.H <= 0 {
		return
	}
	w, h := s.W, s.H
	if w == 0 && h == 0 {
		w, h = float32(s.Region.W), float32(s.Region.H)
	}
	if w <= 0 || h <= 0 {
		return
	}
	// Half a texel in from each edge: see Sprite's region isolation. A
	// nearest-sampled atlas (pixel art) needs no inset — a pixel centre
	// never samples past the region at a whole-number scale — and must
	// not have one, which would move texel boundaries off whole pixels.
	in := float32(0.5)
	if a.img.nearest {
		in = 0
	}
	u0, v0 := (float32(s.Region.X)+in)/float32(a.w), (float32(s.Region.Y)+in)/float32(a.h)
	u1, v1 := (float32(s.Region.X+s.Region.W)-in)/float32(a.w), (float32(s.Region.Y+s.Region.H)-in)/float32(a.h)
	if s.FlipX {
		u0, u1 = u1, u0
	}
	if s.FlipY {
		v0, v1 = v1, v0
	}
	tint := s.Tint
	if tint == (RGBA{}) {
		tint = RGBA{1, 1, 1, 1}
	}
	x0, y0 := x-s.Pivot[0]*w, y-s.Pivot[1]*h
	if s.Rot != 0 {
		r.PushRotate(s.Rot, x, y)
		defer r.PopTransform()
	}
	r.quadUV(a.img.bind, x0, y0, w, h, u0, v0, u1, v1, tint)
}

// DrawSpriteAt draws s with its pivot at the origin of m: a node's world
// transform composed with a camera's view (scene/scene2d), say.
func (r *Renderer2D) DrawSpriteAt(s Sprite, m Affine2) {
	r.PushTransform(m)
	r.DrawSprite(s, 0, 0)
	r.PopTransform()
}
