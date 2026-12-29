package theme

import (
	"math"

	"github.com/sushvibez/gfx/ui"
)

// readableText is the contrast that small text needs.
const readableText = 4.5

// FromPage gives colours that were chosen for a white page a place on a panel:
// those behind and of a text in a document. One with A = 0 is none, and what
// comes back then is the panel's and the text's own. The hues stay what they
// are. In a dark theme pale colours become dark ones, so that they don't glare,
// and in every theme the text can be read on what is behind it.
func (c Colors) FromPage(fill, ink ui.RGBA) (back, text ui.RGBA) {
	back, text = c.Panel, c.Text
	base, _, _ := lab(c.Panel)
	if fill.A > 0 {
		back = fill
		if c.Dark {
			l, a, b := lab(fill)
			low := base + 0.07
			if l > 0.6 {
				l = min(low+(1-l)*0.9, 0.55)
			} else {
				l *= 0.55 / 0.6
			}
			back = fromLab(max(l, low), a, b)
		} else if l, a, b := lab(fill); apart(back, c.Panel) < 0.035 {
			// Not every light panel is white: a pale colour may be the panel's.
			for l = min(l, base); apart(back, c.Panel) < 0.035; {
				l -= 0.01
				back = fromLab(l, a, b)
			}
		}
	}
	if ink.A > 0 {
		// Nearly black is what most programs write for "as usual".
		if l, a, b := lab(ink); l > 0.4 || math.Hypot(a, b) > 0.04 {
			return back, ReadableOn(back, ink)
		}
	}
	if fill.A > 0 {
		text = ReadableOn(back, text)
	}
	return back, text
}

// ReadableOn is a text's colour, lighter or darker by as much as it takes to
// read it on what is behind it.
func ReadableOn(back, c ui.RGBA) ui.RGBA {
	c.A = 1
	if contrast(back, c) >= readableText {
		return c
	}
	white, black := ui.RGB(0xffffff), ui.RGB(0)
	to, step := 1.0, 0.03
	if contrast(back, black) > contrast(back, white) {
		to, step = 0, -0.03
	}
	l, a, b := lab(c)
	for l += step; (to-l)*step > 0; l += step {
		if m := fromLab(l, a, b); contrast(back, m) >= readableText {
			return m
		}
	}
	if to == 1 {
		return white
	}
	return black
}

// lab is a colour in Oklab: how light it is as the eye sees it, from 0 to 1,
// and its hue and strength in the other two.
func lab(c ui.RGBA) (l, a, b float64) {
	f := func(v float32) float64 {
		x := float64(v)
		if x <= 0.04045 {
			return x / 12.92
		}
		return math.Pow((x+0.055)/1.055, 2.4)
	}
	r, g, bl := f(c.R), f(c.G), f(c.B)
	x := math.Cbrt(0.4122214708*r + 0.5363325363*g + 0.0514459929*bl)
	y := math.Cbrt(0.2119034982*r + 0.6806995451*g + 0.1073969566*bl)
	z := math.Cbrt(0.0883024619*r + 0.2817188376*g + 0.6299787005*bl)
	return 0.2104542553*x + 0.7936177850*y - 0.0040720468*z,
		1.9779984951*x - 2.4285922050*y + 0.4505937099*z,
		0.0259040371*x + 0.7827717662*y - 0.8086757660*z
}

// fromLab goes back. What a screen can't show loses strength, not its hue.
func fromLab(l, a, b float64) ui.RGBA {
	for k := 1.0; ; k -= 0.05 {
		x := l + 0.3963377774*a*k + 0.2158037573*b*k
		y := l - 0.1055613458*a*k - 0.0638541728*b*k
		z := l - 0.0894841775*a*k - 1.2914855480*b*k
		x, y, z = x*x*x, y*y*y, z*z*z
		r := 4.0767416621*x - 3.3077115913*y + 0.2309699292*z
		g := -1.2684380046*x + 2.6097574011*y - 0.3413193965*z
		bl := -0.0041960863*x - 0.7034186147*y + 1.7076147010*z
		const e = 0.002
		if k > 0.02 && (min(r, g, bl) < -e || max(r, g, bl) > 1+e) {
			continue
		}
		f := func(v float64) float32 {
			v = min(max(v, 0), 1)
			if v <= 0.0031308 {
				return float32(v * 12.92)
			}
			return float32(1.055*math.Pow(v, 1/2.4) - 0.055)
		}
		return ui.RGBA{R: f(r), G: f(g), B: f(bl), A: 1}
	}
}
