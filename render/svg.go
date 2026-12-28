package render

import (
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"

	"github.com/chewxy/math32"
	"github.com/sushvibez/gfx/core"
)

// SVG is a parsed vector image: a flat list of filled/stroked shapes in the
// document's coordinate space (GPUI svg / icon rendering). Subset: <path>
// (M,L,H,V,C,Q,S,T,Z, absolute + relative), <rect>, <circle>, <line>,
// <polygon>, <polyline>, with fill/stroke/stroke-width and <g> grouping
// (style inheritance; transforms beyond the root viewBox are not applied).
type SVG struct {
	W, H float32
	// dispW/dispH are the document's DECLARED size — its width/height
	// attributes ("48px"), which is what a page means by an image's
	// intrinsic size. They differ from W/H, the viewBox the paths are drawn
	// in: a Material icon declares 48x48 over a 960-unit viewBox, and
	// sizing an icon by the viewBox paints it across the whole page.
	dispW, dispH float32
	// offX/offY translate path coordinates into the 0..W/0..H box —
	// viewBox min-x/min-y negated (Google Material icons use
	// viewBox="0 -960 960 960").
	offX, offY float32
	shapes     []svgShape
	// Hinted fits the strokes to the pixel grid when the drawing is small
	// (icons.Parse sets it on the stroke icons): each stroke is a whole
	// number of device pixels wide, and the ends of a horizontal or
	// vertical run sit on pixel centres (odd widths) or edges (even), so a
	// 2-unit stroke on a 24-unit grid drawn at 14–18 px is one crisp
	// pixel instead of 1.2–1.5 px straddling two rows. It applies only to
	// the tessellated path: an upright small drawing goes through the
	// coverage raster (svgraster.go), which draws the exact geometry as a
	// browser does, so the flag does not change it.
	Hinted bool
}

type svgShape struct {
	path      *Path
	fill      RGBA
	hasFill   bool
	stroke    RGBA
	strokeW   float32
	hasStroke bool
	round     bool     // stroke-linecap/linejoin = round
	rule      FillRule // fill-rule; SVG's default is nonzero
	dash      []float32
	dashOff   float32
	// tris is the shape's fill TRIANGULATED ONCE, in the document's own
	// coordinates. Ear clipping is by far the most expensive thing an SVG
	// does — re-triangulating three toolbar icons was 79% of a live frame
	// on the buttons page — and it does not depend on where the icon is
	// drawn: an affine transform maps a triangulation to the transformed
	// polygon's triangulation, so the draw only has to move the vertices.
	tris []core.Vec2
}

type svgStyle struct {
	fill, stroke       RGBA
	hasFill, hasStroke bool
	strokeW            float32
	round              bool
	rule               FillRule
	dash               []float32
	dashOff            float32
}

// ParseSVG parses an SVG document.
func ParseSVG(data []byte) (*SVG, error) {
	dec := xml.NewDecoder(strings.NewReader(string(data)))
	s := &SVG{}
	// SVG default: black fill, no stroke, stroke-width 1.
	stack := []svgStyle{{fill: RGBA{A: 1}, hasFill: true, strokeW: 1, rule: NonZero}}
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			st := mergeStyle(stack[len(stack)-1], t.Attr)
			switch t.Name.Local {
			case "svg":
				s.W, s.H, s.offX, s.offY, s.dispW, s.dispH = svgSize(t.Attr)
				stack = append(stack, st)
			case "g":
				stack = append(stack, st)
			default:
				if p := shapePath(t, svgFlatness(s)); p != nil {
					s.shapes = append(s.shapes, styledShape(p, st))
				}
				stack = append(stack, st) // shapes can nest (rare) — keep balanced
			}
		case xml.EndElement:
			if len(stack) > 1 {
				stack = stack[:len(stack)-1]
			}
		}
	}
	if len(s.shapes) == 0 {
		return nil, fmt.Errorf("render: SVG has no supported shapes")
	}
	if s.W == 0 {
		s.W, s.H = 24, 24
	}
	return s, nil
}

// svgFlatness is the chord error curves are flattened to, in viewBox
// units: a thousandth of the document's own extent. A Material icon's
// 960-unit box gives about one unit, which is a fortieth of a pixel at
// the 24px these are actually drawn at — and a couple of hundred points
// per icon instead of a couple of thousand.
func svgFlatness(s *SVG) float32 {
	ext := max(s.W, s.H)
	if ext <= 0 {
		ext = 24 // no viewBox yet: the default box ParseSVG falls back to
	}
	return ext / 1000
}

func styledShape(p *Path, st svgStyle) svgShape {
	p.flushSub() // open (un-Closed) subpaths must reach p.subs for DrawSVG
	return svgShape{path: p, fill: st.fill, hasFill: st.hasFill,
		stroke: st.stroke, strokeW: st.strokeW, hasStroke: st.hasStroke, round: st.round,
		rule: st.rule, dash: st.dash, dashOff: st.dashOff}
}

// Size returns the coordinate space the paths are drawn in (the viewBox
// when the document declares one).
func (s *SVG) Size() (w, h float32) { return s.W, s.H }

// IntrinsicSize returns the size the document says it should be DRAWN at —
// its width/height attributes, or the viewBox when it states none. This is
// the size QML reports as an Image's sourceSize.
func (s *SVG) IntrinsicSize() (w, h float32) {
	if s.dispW > 0 && s.dispH > 0 {
		return s.dispW, s.dispH
	}
	return s.W, s.H
}

// DrawSVG renders s at (x,y), uniformly scaled, tinted by c (White = none).
func (r *Renderer2D) DrawSVG(s *SVG, x, y, scale float32, c RGBA) {
	r.DrawSVGRotated(s, x, y, scale, 0, c)
}

// DrawSVGRotated is DrawSVG rotated by angleRad around the drawn image's
// center (QML rotation / GPUI with_transformation). Paths are already
// transformed CPU-side per draw, so rotation composes with the scale free.
func (r *Renderer2D) DrawSVGRotated(s *SVG, x, y, scale, angleRad float32, c RGBA) {
	r.drawSVG(s, x, y, scale, scale, angleRad, c, mulColor, false)
}

// DrawSVGScaled scales the two axes INDEPENDENTLY — what an
// `Image { fillMode: Image.Stretch }` does to a vector source, which the
// uniform scale cannot express (it letterboxes instead).
func (r *Renderer2D) DrawSVGScaled(s *SVG, x, y, sx, sy, angleRad float32, c RGBA) {
	r.drawSVG(s, x, y, sx, sy, angleRad, c, mulColor, false)
}

// DrawSVGColorized draws s recoloured to c at each shape's own luminance,
// keeping its alpha — QML's `MultiEffect { colorization: 1 }`, how a
// Controls style tints an icon. A multiply (DrawSVG) can only darken, so a
// coloured icon comes out muddy instead of recoloured.
func (r *Renderer2D) DrawSVGColorized(s *SVG, x, y, scale, angleRad float32, c RGBA) {
	r.drawSVG(s, x, y, scale, scale, angleRad, c, lumColor, true)
}

// DrawSVGScaledColorized is DrawSVGScaled with a colorization.
func (r *Renderer2D) DrawSVGScaledColorized(s *SVG, x, y, sx, sy, angleRad float32, c RGBA) {
	r.drawSVG(s, x, y, sx, sy, angleRad, c, lumColor, true)
}

// drawSVG walks the shapes, mapping every shape colour through mix (a
// multiply, or a colorization).
func (r *Renderer2D) drawSVG(s *SVG, x, y, sx, sy, angleRad float32, c RGBA, mix func(a, b RGBA) RGBA, colorize bool) {
	if angleRad == 0 && r.drawSVGRaster(s, x, y, sx, sy, c, colorize) {
		return
	}
	cx, cy := x+s.W*sx/2, y+s.H*sy/2
	sin, cos := math32.Sincos(angleRad)
	xf := func(px, py float32) (float32, float32) {
		X, Y := x+(px+s.offX)*sx, y+(py+s.offY)*sy
		if angleRad == 0 {
			return X, Y
		}
		dx, dy := X-cx, Y-cy
		return cx + dx*cos - dy*sin, cy + dx*sin + dy*cos
	}
	// A stroke has ONE width: under a non-uniform scale take the geometric
	// mean, the way a renderer approximates a scaled pen.
	scale := math32.Sqrt(max(sx*sy, 0))
	hint, ex, ey, dpi := r.svgHint(s, sx, sy, angleRad)
	for i := range s.shapes {
		sh := &s.shapes[i]
		// The fill: cached triangles, transformed straight into the
		// batch. Only the STROKE still needs the transformed path.
		if sh.hasFill {
			if sh.tris == nil {
				lp := NewPath()
				for si, poly := range sh.path.subs {
					for j, pt := range poly {
						if j == 0 {
							lp.MoveTo(pt.X, pt.Y)
						} else {
							lp.LineTo(pt.X, pt.Y)
						}
					}
					if sh.path.closed[si] {
						lp.Close()
					}
				}
				lp.flushSub()
				sh.tris = triangulateRule(lp.subs, sh.rule, nil)
				if sh.tris == nil {
					sh.tris = []core.Vec2{} // triangulated to nothing; do not retry
				}
			}
			if angleRad == 0 {
				r.fillTrisAffine(sh.tris, mix(sh.fill, c),
					x+s.offX*sx, y+s.offY*sy, sx, sy)
			} else {
				r.fillTrisXF(sh.tris, mix(sh.fill, c), xf)
			}
			if r.smooth {
				subs := make([][]core.Vec2, len(sh.path.subs))
				for k, poly := range sh.path.subs {
					subs[k] = make([]core.Vec2, len(poly))
					for j, pt := range poly {
						subs[k][j].X, subs[k][j].Y = xf(pt.X, pt.Y)
					}
				}
				r.featherFill(subs, mix(sh.fill, c))
			}
		}
		if !sh.hasStroke || sh.strokeW <= 0 {
			continue
		}
		tp := NewPath()
		width := sh.strokeW * scale
		snap := func(v float32) float32 { return v }
		if hint {
			// Whole device pixels: one from about 1.2 px down to nothing,
			// two from 1.65 px (an icon of 20 px and up).
			px := max(1, math32.Floor(width*dpi+0.35))
			width = px / dpi
			odd := int(px)%2 == 1
			snap = func(v float32) float32 {
				if odd {
					return (math32.Floor(v*dpi) + 0.5) / dpi
				}
				return math32.Round(v*dpi) / dpi
			}
		}
		for si, poly := range sh.path.subs {
			for j, pt := range poly {
				X, Y := xf(pt.X, pt.Y)
				if hint {
					// A point on a vertical run (its neighbour has the
					// same x) snaps its x; on a horizontal run its y. The
					// transform's translation (ex, ey) is where the grid is.
					prev, next := poly[(j+len(poly)-1)%len(poly)], poly[(j+1)%len(poly)]
					if (j > 0 || sh.path.closed[si]) && prev.X == pt.X || (j < len(poly)-1 || sh.path.closed[si]) && next.X == pt.X {
						X = snap(X+ex) - ex
					}
					if (j > 0 || sh.path.closed[si]) && prev.Y == pt.Y || (j < len(poly)-1 || sh.path.closed[si]) && next.Y == pt.Y {
						Y = snap(Y+ey) - ey
					}
				}
				if j == 0 {
					tp.MoveTo(X, Y)
				} else {
					tp.LineTo(X, Y)
				}
			}
			if sh.path.closed[si] {
				tp.Close()
			}
		}
		{
			if len(sh.dash) > 0 {
				// stroke-dasharray is in user units, so it scales with the
				// drawing like the geometry does.
				pat := make([]float32, len(sh.dash))
				for i, d := range sh.dash {
					pat[i] = d * scale
				}
				r.StrokePathDashed(tp, width, mix(sh.stroke, c),
					pat, sh.dashOff*scale, sh.round)
				continue
			}
			if sh.round {
				r.StrokePathRound(tp, width, mix(sh.stroke, c))
			} else {
				r.StrokePath(tp, width, mix(sh.stroke, c))
			}
		}
	}
}

// svgHint says whether s's strokes are fitted to the pixel grid on this
// draw, and the grid: the current transform's translation (logical px) and
// device pixels per logical pixel. Only an upright, evenly scaled small
// drawing under no transform but a translation (and no 2D camera) is
// hinted; past 48 device px a stroke is wide enough to need none.
func (r *Renderer2D) svgHint(s *SVG, sx, sy, angle float32) (bool, float32, float32, float32) {
	if !s.Hinted || angle != 0 || sx != sy || r.camZoom != 0 {
		return false, 0, 0, 0
	}
	var ex, ey float32
	if len(r.xforms) > 0 {
		m := r.xform()
		if m.A != 1 || m.B != 0 || m.C != 0 || m.D != 1 {
			return false, 0, 0, 0
		}
		ex, ey = m.E, m.F
	}
	dpi := r.sc()
	if max(s.W, s.H)*sx*dpi > 48 {
		return false, 0, 0, 0
	}
	return true, ex, ey, dpi
}

func mulColor(a, b RGBA) RGBA {
	return RGBA{a.R * b.R, a.G * b.G, a.B * b.B, a.A * b.A}
}

// lumColor takes b's hue at a's luminance, keeping both alphas — the
// colorization counterpart of mulColor.
func lumColor(a, b RGBA) RGBA {
	lum := 0.2126*a.R + 0.7152*a.G + 0.0722*a.B
	return RGBA{b.R * lum, b.G * lum, b.B * lum, a.A * b.A}
}

func svgSize(attr []xml.Attr) (w, h, offX, offY, dispW, dispH float32) {
	var vb string
	for _, a := range attr {
		switch a.Name.Local {
		case "width":
			w = parseLen(a.Value)
		case "height":
			h = parseLen(a.Value)
		case "viewBox":
			vb = a.Value
		}
	}
	// The declared size, before the viewBox replaces it below.
	dispW, dispH = w, h
	// Path coordinates live in the viewBox space, so when one is declared it
	// defines the document size and origin — the width/height attributes only
	// set the DISPLAY size, which DrawSVG's scale parameter handles.
	if vb != "" {
		f := strings.Fields(vb)
		if len(f) == 4 {
			offX, offY = -parseLen(f[0]), -parseLen(f[1])
			w = parseLen(f[2])
			h = parseLen(f[3])
		}
	}
	return
}

func parseLen(s string) float32 {
	s = strings.TrimRight(s, "px")
	v, _ := strconv.ParseFloat(strings.TrimSpace(s), 32)
	return float32(v)
}

// parseLenList reads an SVG length list ("4 2", "4,2", "4, 2"): the form
// stroke-dasharray takes.
func parseLenList(s string) []float32 {
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n'
	})
	out := make([]float32, 0, len(fields))
	for _, f := range fields {
		out = append(out, parseLen(f))
	}
	return out
}

func mergeStyle(parent svgStyle, attr []xml.Attr) svgStyle {
	st := parent
	apply := func(k, v string) {
		switch k {
		case "fill":
			if v == "none" {
				st.hasFill = false
			} else if c, ok := svgColor(v); ok {
				st.fill, st.hasFill = c, true
			}
		case "stroke":
			if v == "none" {
				st.hasStroke = false
			} else if c, ok := svgColor(v); ok {
				st.stroke, st.hasStroke = c, true
			}
		case "stroke-width":
			st.strokeW = parseLen(v)
		case "stroke-linecap", "stroke-linejoin":
			if v == "round" {
				st.round = true
			}
		case "stroke-dasharray":
			if v == "none" {
				st.dash = nil
			} else {
				st.dash = parseLenList(v)
			}
		case "stroke-dashoffset":
			st.dashOff = parseLen(v)
		case "fill-rule", "clip-rule":
			// SVG's default is nonzero; evenodd is the one worth spelling.
			if strings.Contains(v, "even") {
				st.rule = EvenOdd
			} else {
				st.rule = NonZero
			}
		}
	}
	for _, a := range attr {
		if a.Name.Local == "style" {
			for _, decl := range strings.Split(a.Value, ";") {
				kv := strings.SplitN(decl, ":", 2)
				if len(kv) == 2 {
					apply(strings.TrimSpace(kv[0]), strings.TrimSpace(kv[1]))
				}
			}
			continue
		}
		apply(a.Name.Local, a.Value)
	}
	return st
}

var svgNamed = map[string]uint32{
	"black": 0x000000, "white": 0xffffff, "red": 0xff0000, "green": 0x008000,
	"blue": 0x0000ff, "yellow": 0xffff00, "gray": 0x808080, "grey": 0x808080,
	"orange": 0xffa500, "purple": 0x800080, "none": 0,
}

func svgColor(s string) (RGBA, bool) {
	s = strings.TrimSpace(s)
	// currentColor inherits the DrawSVG tint: White here, multiplied by c later.
	if s == "currentColor" {
		return White, true
	}
	if hx, ok := svgNamed[strings.ToLower(s)]; ok && s != "none" {
		return rgbFromHex(hx), true
	}
	if strings.HasPrefix(s, "#") {
		h := s[1:]
		if len(h) == 3 { // #rgb -> #rrggbb
			h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
		}
		if len(h) == 6 {
			v, err := strconv.ParseUint(h, 16, 32)
			if err == nil {
				return rgbFromHex(uint32(v)), true
			}
		}
	}
	return RGBA{}, false
}

func rgbFromHex(h uint32) RGBA {
	return RGBA{float32(h>>16&0xff) / 255, float32(h>>8&0xff) / 255, float32(h&0xff) / 255, 1}
}

// shapePath builds a Path for a single SVG shape element (nil if
// unsupported).
func shapePath(t xml.StartElement, tol float32) *Path {
	attr := func(name string) string {
		for _, a := range t.Attr {
			if a.Name.Local == name {
				return a.Value
			}
		}
		return ""
	}
	switch t.Name.Local {
	case "path":
		return parsePathD(attr("d"), tol)
	case "rect":
		x, y := parseLen(attr("x")), parseLen(attr("y"))
		w, h := parseLen(attr("width")), parseLen(attr("height"))
		// Rounded corners (rx/ry; either alone sets both, each at most
		// half its side) — a Lucide square's rx="2" was drawn sharp.
		rx, ry := parseLen(attr("rx")), parseLen(attr("ry"))
		if attr("rx") == "" {
			rx = ry
		}
		if attr("ry") == "" {
			ry = rx
		}
		rx, ry = clampf(rx, 0, w/2), clampf(ry, 0, h/2)
		if rx <= 0 || ry <= 0 {
			return NewPath().MoveTo(x, y).LineTo(x+w, y).LineTo(x+w, y+h).LineTo(x, y+h).Close()
		}
		p := NewPath().Flatness(tol).MoveTo(x+rx, y).LineTo(x+w-rx, y)
		arcTo(p, x+w-rx, y, rx, ry, 0, false, true, x+w, y+ry)
		p.LineTo(x+w, y+h-ry)
		arcTo(p, x+w, y+h-ry, rx, ry, 0, false, true, x+w-rx, y+h)
		p.LineTo(x+rx, y+h)
		arcTo(p, x+rx, y+h, rx, ry, 0, false, true, x, y+h-ry)
		p.LineTo(x, y+ry)
		arcTo(p, x, y+ry, rx, ry, 0, false, true, x+rx, y)
		return p.Close()
	case "circle":
		return ellipsePath(parseLen(attr("cx")), parseLen(attr("cy")), parseLen(attr("r")), parseLen(attr("r")))
	case "ellipse":
		return ellipsePath(parseLen(attr("cx")), parseLen(attr("cy")), parseLen(attr("rx")), parseLen(attr("ry")))
	case "line":
		return NewPath().MoveTo(parseLen(attr("x1")), parseLen(attr("y1"))).
			LineTo(parseLen(attr("x2")), parseLen(attr("y2")))
	case "polygon", "polyline":
		nums := parseNums(attr("points"))
		if len(nums) < 4 {
			return nil
		}
		p := NewPath().MoveTo(nums[0], nums[1])
		for i := 2; i+1 < len(nums); i += 2 {
			p.LineTo(nums[i], nums[i+1])
		}
		if t.Name.Local == "polygon" {
			p.Close()
		}
		return p
	}
	return nil
}

func ellipsePath(cx, cy, rx, ry float32) *Path {
	p := NewPath()
	const seg = 32
	for i := 0; i <= seg; i++ {
		a := float32(i) / seg * 2 * math32.Pi
		x, y := cx+rx*math32.Cos(a), cy+ry*math32.Sin(a)
		if i == 0 {
			p.MoveTo(x, y)
		} else {
			p.LineTo(x, y)
		}
	}
	return p.Close()
}

func parseNums(s string) []float32 {
	var out []float32
	for _, f := range strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == ',' || r == '\n' || r == '\t'
	}) {
		if v, err := strconv.ParseFloat(f, 32); err == nil {
			out = append(out, float32(v))
		}
	}
	return out
}
