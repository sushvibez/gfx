// Package pdfout writes PDF files: text in a TrueType font that goes into the
// file, pictures and lines. It needs no window and no graphics library.
//
//	d := pdfout.New("a.txt")
//	f, err := pdfout.ParseFont(ttf)
//	p := d.AddPage(pdfout.A4W, pdfout.A4H)
//	p.Text(f, 10, 50, 60, color.RGBA{A: 255}, "Hello")
//	_, err = d.WriteTo(file)
//
// Places are in points, 72 to the inch, from the page's top left corner. Text
// can be searched and copied. render/pdf reads what this writes.
package pdfout

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"maps"
	"slices"
	"strings"
	"unicode/utf16"

	"golang.org/x/image/font"
	"golang.org/x/image/font/sfnt"
	"golang.org/x/image/math/fixed"
)

// A4, upright.
const (
	A4W = 595.28
	A4H = 841.89
)

// Font is a face to write with. It belongs to one goroutine, and may be used
// in several documents one after the other.
type Font struct {
	ttf  []byte
	f    *sfnt.Font
	upem fixed.Int26_6
	buf  sfnt.Buffer
	gids map[rune]uint16
	wide map[uint16]float64 // in thousandths of the size
}

// ParseFont reads a font file with TrueType outlines (.ttf).
func ParseFont(ttf []byte) (*Font, error) {
	f, err := sfnt.Parse(ttf)
	if err != nil {
		return nil, err
	}
	if len(ttf) < 4 || string(ttf[:4]) == "OTTO" {
		return nil, errors.New("pdfout: only fonts with TrueType outlines can be written")
	}
	return &Font{ttf: ttf, f: f, upem: fixed.I(int(f.UnitsPerEm())), gids: map[rune]uint16{}, wide: map[uint16]float64{}}, nil
}

func (f *Font) glyph(r rune) uint16 {
	g, ok := f.gids[r]
	if !ok {
		i, _ := f.f.GlyphIndex(&f.buf, r) // 0: none
		g = uint16(i)
		f.gids[r] = g
	}
	return g
}

func (f *Font) advance(g uint16) float64 {
	w, ok := f.wide[g]
	if !ok {
		a, _ := f.f.GlyphAdvance(&f.buf, sfnt.GlyphIndex(g), f.upem, font.HintingNone)
		w = 1000 * float64(a) / float64(f.upem)
		f.wide[g] = w
	}
	return w
}

// Has reports whether the font has a letter. One that it has not shows as the
// font's mark for that.
func (f *Font) Has(r rune) bool { return f.glyph(r) != 0 }

// Width is how wide a text is.
func (f *Font) Width(size float64, s string) float64 {
	w := 0.0
	for _, r := range s {
		w += f.advance(f.glyph(r))
	}
	return w * size / 1000
}

// Document is a PDF in the making.
type Document struct {
	title string
	pages []*Page
	fonts []*fontUse
	pics  []*Picture
}

type fontUse struct {
	f    *Font
	used map[uint16]rune
}

// New begins a document. The title is what a viewer shows above it.
func New(title string) *Document { return &Document{title: title} }

// Page is one page.
type Page struct {
	d       *Document
	w, h    float64
	c       bytes.Buffer
	fill    color.RGBA
	hasFill bool
}

// AddPage adds a page of a size.
func (d *Document) AddPage(w, h float64) *Page {
	p := &Page{d: d, w: w, h: h}
	d.pages = append(d.pages, p)
	return p
}

// Pages is how many there are.
func (d *Document) Pages() int { return len(d.pages) }

func (d *Document) use(f *Font) int {
	i := slices.IndexFunc(d.fonts, func(u *fontUse) bool { return u.f == f })
	if i < 0 {
		i = len(d.fonts)
		d.fonts = append(d.fonts, &fontUse{f: f, used: map[uint16]rune{}})
	}
	return i
}

func (p *Page) colour(c color.RGBA) {
	if !p.hasFill || c != p.fill {
		fmt.Fprintf(&p.c, "%.3f %.3f %.3f rg\n", float64(c.R)/255, float64(c.G)/255, float64(c.B)/255)
		p.fill, p.hasFill = c, true
	}
}

// Text writes a line of text that begins at x and stands on y.
func (p *Page) Text(f *Font, size, x, y float64, c color.RGBA, s string) {
	if s == "" {
		return
	}
	i := p.d.use(f)
	p.colour(c)
	fmt.Fprintf(&p.c, "BT /F%d %.2f Tf %.2f %.2f Td <", i, size, x, p.h-y)
	for _, r := range s {
		g := f.glyph(r)
		if _, ok := p.d.fonts[i].used[g]; !ok {
			p.d.fonts[i].used[g] = r
		}
		fmt.Fprintf(&p.c, "%04x", g)
	}
	p.c.WriteString("> Tj ET\n")
}

// Rect fills a rectangle.
func (p *Page) Rect(x, y, w, h float64, c color.RGBA) {
	p.colour(c)
	fmt.Fprintf(&p.c, "%.2f %.2f %.2f %.2f re f\n", x, p.h-y-h, w, h)
}

// Picture is a picture of a document. It is in the file once, wherever it is
// drawn.
type Picture struct {
	W, H          int
	data          []byte
	filter, space string
}

// AddImage takes a picture in. What shines through does so on white.
func (d *Document) AddImage(img image.Image) *Picture {
	b := img.Bounds()
	p := &Picture{W: b.Dx(), H: b.Dy(), filter: "FlateDecode", space: "DeviceRGB"}
	var out bytes.Buffer
	z := zlib.NewWriter(&out)
	row := make([]byte, 3*p.W)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := range p.W {
			r, g, bl, a := img.At(b.Min.X+x, y).RGBA() // with the alpha worked in
			white := 0xffff - a
			row[3*x], row[3*x+1], row[3*x+2] = uint8((r+white)>>8), uint8((g+white)>>8), uint8((bl+white)>>8)
		}
		_, _ = z.Write(row) // to memory
	}
	_ = z.Close()
	p.data = out.Bytes()
	d.pics = append(d.pics, p)
	return p
}

// AddJPEG takes a JPEG file in as it is, where a PDF can hold it so; ok is
// false otherwise.
func (d *Document) AddJPEG(data []byte) (p *Picture, ok bool) {
	c, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, false
	}
	p = &Picture{W: c.Width, H: c.Height, data: data, filter: "DCTDecode"}
	switch c.ColorModel {
	case color.YCbCrModel:
		p.space = "DeviceRGB"
	case color.GrayModel:
		p.space = "DeviceGray"
	default:
		return nil, false
	}
	d.pics = append(d.pics, p)
	return p, true
}

// Draw draws a picture into a rectangle.
func (p *Page) Draw(pic *Picture, x, y, w, h float64) {
	i := slices.Index(p.d.pics, pic)
	if i < 0 {
		return
	}
	fmt.Fprintf(&p.c, "q %.3f 0 0 %.3f %.3f %.3f cm /P%d Do Q\n", w, h, x, p.h-y-h, i)
}

// ---- the file ---------------------------------------------------------------

type writer struct {
	b   bytes.Buffer
	at  []int // where each object begins; [0] is no object
	err error
}

// next is the number that the next object gets.
func (w *writer) next() int { return len(w.at) }

func (w *writer) object(format string, a ...any) int {
	n := w.next()
	w.at = append(w.at, w.b.Len())
	fmt.Fprintf(&w.b, "%d 0 obj\n", n)
	fmt.Fprintf(&w.b, format, a...)
	w.b.WriteString("\nendobj\n")
	return n
}

func (w *writer) stream(dict string, data []byte) int {
	n := w.next()
	w.at = append(w.at, w.b.Len())
	fmt.Fprintf(&w.b, "%d 0 obj\n<<%s /Length %d>>\nstream\n", n, dict, len(data))
	w.b.Write(data)
	w.b.WriteString("\nendstream\nendobj\n")
	return n
}

func (w *writer) packed(dict string, data []byte) int {
	var out bytes.Buffer
	z := zlib.NewWriter(&out)
	_, _ = z.Write(data) // to memory
	_ = z.Close()
	return w.stream(dict+" /Filter /FlateDecode", out.Bytes())
}

func hex16(s string) string {
	var b strings.Builder
	for _, u := range utf16.Encode([]rune(s)) {
		fmt.Fprintf(&b, "%04X", u)
	}
	return b.String()
}

// WriteTo writes the file.
func (d *Document) WriteTo(to io.Writer) (int64, error) {
	if len(d.pages) == 0 {
		return 0, errors.New("pdfout: a document needs a page")
	}
	w := &writer{at: []int{0}}
	w.b.WriteString("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")
	var res strings.Builder
	res.WriteString("<<")
	if len(d.fonts) > 0 {
		res.WriteString(" /Font <<")
		for i, u := range d.fonts {
			fmt.Fprintf(&res, " /F%d %d 0 R", i, w.font(u, i))
		}
		res.WriteString(" >>")
	}
	if len(d.pics) > 0 {
		res.WriteString(" /XObject <<")
		for i, p := range d.pics {
			n := w.stream(fmt.Sprintf("/Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /%s /BitsPerComponent 8 /Filter /%s", p.W, p.H, p.space, p.filter), p.data)
			fmt.Fprintf(&res, " /P%d %d 0 R", i, n)
		}
		res.WriteString(" >>")
	}
	res.WriteString(" >>")
	resources := w.object("%s", res.String())
	// Each page is two objects, its content first, and then comes their list.
	list := w.next() + 2*len(d.pages)
	var kids strings.Builder
	for _, p := range d.pages {
		c := w.packed("", p.c.Bytes())
		n := w.object("<</Type /Page /Parent %d 0 R /MediaBox [0 0 %.2f %.2f] /Resources %d 0 R /Contents %d 0 R>>", list, p.w, p.h, resources, c)
		fmt.Fprintf(&kids, "%d 0 R ", n)
	}
	w.object("<</Type /Pages /Count %d /Kids [%s]>>", len(d.pages), kids.String())
	root := w.object("<</Type /Catalog /Pages %d 0 R /ViewerPreferences <</DisplayDocTitle true>>>>", list)
	info := w.object("<</Title <FEFF%s>>>", hex16(d.title))
	xref := w.b.Len()
	fmt.Fprintf(&w.b, "xref\n0 %d\n0000000000 65535 f \n", len(w.at))
	for _, at := range w.at[1:] {
		fmt.Fprintf(&w.b, "%010d 00000 n \n", at)
	}
	fmt.Fprintf(&w.b, "trailer\n<</Size %d /Root %d 0 R /Info %d 0 R>>\nstartxref\n%d\n%%%%EOF\n", len(w.at), root, info, xref)
	return w.b.WriteTo(to)
}

// font writes a font whole, with the widths of the letters in use and what
// they mean.
func (w *writer) font(u *fontUse, i int) int {
	f := u.f
	file := w.packed(fmt.Sprintf("/Length1 %d", len(f.ttf)), f.ttf)
	used := slices.Sorted(maps.Keys(u.used))
	var wide, text strings.Builder
	for _, g := range used {
		fmt.Fprintf(&wide, "%d [%.0f] ", g, f.advance(g))
	}
	text.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n/CIDSystemInfo <</Registry (Adobe) /Ordering (UCS) /Supplement 0>> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	for part := range slices.Chunk(used, 100) {
		fmt.Fprintf(&text, "%d beginbfchar\n", len(part))
		for _, g := range part {
			fmt.Fprintf(&text, "<%04x> <%s>\n", g, hex16(string(u.used[g])))
		}
		text.WriteString("endbfchar\n")
	}
	text.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	unicode := w.packed("", []byte(text.String()))
	k := func(v fixed.Int26_6) int { return int(1000 * float64(v) / float64(f.upem)) }
	m, _ := f.f.Metrics(&f.buf, f.upem, font.HintingNone)
	b, _ := f.f.Bounds(&f.buf, f.upem, font.HintingNone) // y downwards
	name := fmt.Sprintf("Embedded%d", i)
	about := w.object("<</Type /FontDescriptor /FontName /%s /Flags 4 /FontBBox [%d %d %d %d] /ItalicAngle 0 /Ascent %d /Descent %d /CapHeight %d /StemV 80 /FontFile2 %d 0 R>>",
		name, k(b.Min.X), -k(b.Max.Y), k(b.Max.X), -k(b.Min.Y), k(m.Ascent), -k(m.Descent), k(m.CapHeight), file)
	cid := w.object("<</Type /Font /Subtype /CIDFontType2 /BaseFont /%s /CIDSystemInfo <</Registry (Adobe) /Ordering (Identity) /Supplement 0>> /FontDescriptor %d 0 R /DW 1000 /W [%s] /CIDToGIDMap /Identity>>",
		name, about, wide.String())
	return w.object("<</Type /Font /Subtype /Type0 /BaseFont /%s /Encoding /Identity-H /DescendantFonts [%d 0 R] /ToUnicode %d 0 R>>", name, cid, unicode)
}
