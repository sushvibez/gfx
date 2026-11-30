package scene2d

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
)

// Pixel art (roadmap G2-23): a game drawn at a low resolution of whole
// texels and shown at a whole-number scale, with hard edges.
//
// The rules:
//
//   - Images for pixel art are sampled nearest-texel
//     (render.Renderer2D.NewImageNearest), and a nearest atlas's sprites
//     are drawn without the half-texel inset, so texel boundaries fall on
//     whole pixels at any whole-number scale.
//   - SpriteQueue.PixelSnap rounds every sprite's screen position to a
//     whole pixel; Camera.Snapped moves the camera to the nearest
//     whole-texel position. Together a camera moving by less than a texel
//     shows the same picture, and one moving by n texels shifts it by
//     exactly n texels: motion is in whole steps, never a shimmer.
//   - The game renders into a PixelViewport-sized target, which Present
//     draws onto the output at the largest whole-number scale that fits,
//     centred; the rest (the letterbox) is left as the output was cleared.
//     A HUD drawn on the output afterwards at the window's own DPI is
//     independent of that scale.

// PixelViewport is a pixel-art game's resolution, in texels.
type PixelViewport struct{ W, H int }

// Fit is the largest whole-number scale (at least 1) at which the
// viewport fits an output of outW×outH pixels, and the top-left corner
// that centres it (whole pixels).
func (v PixelViewport) Fit(outW, outH int) (scale, x, y int) {
	scale = max(min(outW/max(v.W, 1), outH/max(v.H, 1)), 1)
	return scale, (outW - v.W*scale) / 2, (outH - v.H*scale) / 2
}

// Present draws the game's target image (img, v.W×v.H, made with
// render.Renderer2D.ImageFromViewNearest) onto an output of outW×outH
// pixels at the Fit scale. It draws in physical pixels whatever DPI scale
// the renderer has (restored afterwards for the HUD).
func (v PixelViewport) Present(r *render.Renderer2D, img *render.Image, outW, outH int) {
	s, x, y := v.Fit(outW, outH)
	dpi := r.Scale()
	r.SetScale(1)
	r.DrawImage(img, float32(x), float32(y), float32(v.W*s), float32(v.H*s), render.RGBA{R: 1, G: 1, B: 1, A: 1})
	r.SetScale(dpi)
}

// OutputToGame maps an output pixel (a pointer) to the game's texel
// coordinates; ok is false in the letterbox.
func (v PixelViewport) OutputToGame(p core.Vec2, outW, outH int) (core.Vec2, bool) {
	s, x, y := v.Fit(outW, outH)
	g := core.V2((p.X-float32(x))/float32(s), (p.Y-float32(y))/float32(s))
	return g, g.X >= 0 && g.Y >= 0 && g.X < float32(v.W) && g.Y < float32(v.H)
}

// Snapped is the camera moved to the nearest position that puts world
// texels on whole viewport pixels (rotation is not snapped).
func (c Camera) Snapped() Camera {
	k := one(c.PixelsPerUnit) * one(c.Zoom)
	c.Pos = core.V2(math32.Round(c.Pos.X*k)/k, math32.Round(c.Pos.Y*k)/k)
	return c
}
