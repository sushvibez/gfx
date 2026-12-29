package pdf

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/goregular"
)

func TestMain(m *testing.M) {
	catching = false
	os.Exit(m.Run())
}

// file puts objects, numbered from 1, into a PDF. The first is the catalog.
func file(objs ...string) []byte {
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
	at := make([]int, len(objs))
	for i, o := range objs {
		at[i] = b.Len()
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objs)+1)
	for _, o := range at {
		fmt.Fprintf(&b, "%010d 00000 n \n", o)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(objs)+1, x)
	return b.Bytes()
}

func stream(dict, data string) string {
	return fmt.Sprintf("<< %s /Length %d >>\nstream\n%s\nendstream", dict, len(data), data)
}

func packed(dict, data string) string {
	var b bytes.Buffer
	w := zlib.NewWriter(&b)
	w.Write([]byte(data))
	w.Close()
	return stream(dict+" /Filter /FlateDecode", b.String())
}

// sheet is a page of 200 by 100 points with objects from 5 on.
func sheet(resources, content string, more ...string) []byte {
	return file(append([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Contents 4 0 R /Resources << " + resources + " >> >>",
		stream("", content),
	}, more...)...)
}

func paint(t testing.TB, b []byte) (*image.RGBA, []Lack) {
	t.Helper()
	d, err := Load(b)
	if err != nil {
		t.Fatal(err)
	}
	return drawPage(t, d, 0, 2)
}

// at is the colour at a place in points, from the lower left.
func at(img *image.RGBA, x, y float64) color.RGBA {
	return img.RGBAAt(int(x*2), 199-int(y*2))
}

func near(a, b color.RGBA) bool {
	d := func(x, y uint8) int { return max(int(x)-int(y), int(y)-int(x)) }
	return d(a.R, b.R) <= 3 && d(a.G, b.G) <= 3 && d(a.B, b.B) <= 3
}

func wantColor(t *testing.T, img *image.RGBA, x, y float64, c color.RGBA) {
	t.Helper()
	if got := at(img, x, y); !near(got, c) {
		t.Errorf("at %v,%v: %v, want %v", x, y, got, c)
	}
}

var (
	white = color.RGBA{255, 255, 255, 255}
	red   = color.RGBA{255, 0, 0, 255}
	green = color.RGBA{0, 255, 0, 255}
	blue  = color.RGBA{0, 0, 255, 255}
	black = color.RGBA{0, 0, 0, 255}
)

func TestShapesAndClips(t *testing.T) {
	img, lacks := paint(t, sheet("", `q 1 0 0 rg 10 10 30 30 re f Q
q 50 10 30 30 re 60 20 10 10 re W* n 0 0 1 rg 0 0 200 100 re f Q
q 0 1 0 RG 6 w 100 25 m 140 25 l S Q
0 0 0 rg q 0 1 -1 0 180 10 cm 0 0 20 5 re f Q`))
	if len(lacks) != 0 {
		t.Error(lacks)
	}
	wantColor(t, img, 20, 20, red)
	wantColor(t, img, 45, 20, white)
	wantColor(t, img, 55, 15, blue)
	wantColor(t, img, 65, 25, white)
	wantColor(t, img, 120, 27, green)
	wantColor(t, img, 120, 30, white)
	wantColor(t, img, 178, 28, black) // turned: 5 wide to the left, 20 high
	wantColor(t, img, 178, 32, white)
	wantColor(t, img, 182, 20, white)
}

func TestRotatedPage(t *testing.T) {
	for turn, want := range map[int][2]int{0: {10, 190}, 90: {10, 10}, 180: {390, 10}, 270: {190, 390}} {
		b := bytes.Replace(sheet("", "1 0 0 rg 0 0 10 10 re f"), []byte("/MediaBox"), fmt.Appendf(nil, "/Rotate %d /MediaBox", turn), 1)
		d, err := Load(b)
		if err != nil {
			t.Fatal(err)
		}
		img, _ := drawPage(t, d, 0, 2)
		if got := img.RGBAAt(want[0], want[1]); got != red {
			t.Errorf("turned by %d: %v at %v in %v", turn, got, want, img.Rect)
		}
	}
}

func transparent() []byte {
	res := `/ExtGState << /H << /ca 0.5 >> /M << /BM /Multiply >> /S << /SMask << /S /Luminosity /G 5 0 R >> >> /N << /SMask /None >> >>
/XObject << /G 6 0 R >>`
	group := "/Type /XObject /Subtype /Form /BBox [0 0 200 100] /Group << /S /Transparency /CS /DeviceGray >>"
	return sheet(res, `q /H gs 1 0 0 rg 0 0 20 20 re f Q
q 1 1 0 rg 30 0 20 20 re f /M gs 0 1 1 rg 30 0 20 20 re f Q
q /M gs 0.6 g 1 0 0 RG 4 w 60 10 20 20 re B Q
q /H gs /G Do Q
q /S gs 0 0 1 rg 120 0 40 40 re f /N gs 170 0 10 10 re f Q`,
		stream(group, "1 g 120 0 20 40 re f"),
		stream(strings.Replace(group, "Gray", "RGB", 1), "1 0 0 rg 90 0 20 20 re f 0 0 1 rg 95 5 10 10 re f"))
}

func TestTransparency(t *testing.T) {
	img, lacks := paint(t, transparent())
	if len(lacks) != 0 {
		t.Error(lacks)
	}
	wantColor(t, img, 10, 10, color.RGBA{255, 127, 127, 255})
	wantColor(t, img, 40, 10, green)
	wantColor(t, img, 60.5, 20, red) // the stroke does not lie on its own fill
	wantColor(t, img, 70, 20, color.RGBA{153, 153, 153, 255})
	wantColor(t, img, 100, 10, color.RGBA{127, 127, 255, 255}) // a group is mixed as a whole
	wantColor(t, img, 92, 10, color.RGBA{255, 127, 127, 255})
	wantColor(t, img, 130, 20, blue)
	wantColor(t, img, 150, 20, white)
	wantColor(t, img, 175, 5, blue)
}

func gradients() []byte {
	fn := "<< /FunctionType 2 /Domain [0 1] /N 1 /C0 [1 0 0] /C1 [0 0 1] >>"
	return sheet(`/Shading << /A << /ShadingType 2 /ColorSpace /DeviceRGB /Coords [10 0 90 0] /Function `+fn+` >>
/R << /ShadingType 3 /ColorSpace /DeviceRGB /Coords [150 30 0 150 30 20] /Function `+fn+` >> >>
/Pattern << /T 5 0 R >>`, `q 0 0 100 40 re W n /A sh Q q /R sh Q /Pattern cs /T scn 0 50 40 40 re f`,
		stream("/PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 10 10] /XStep 10 /YStep 10 /Resources << >>", "1 0 0 rg 0 0 5 10 re f 0 1 0 rg 5 0 5 10 re f"))
}

func TestGradientsAndTiles(t *testing.T) {
	img, lacks := paint(t, gradients())
	if len(lacks) != 0 {
		t.Error(lacks)
	}
	wantColor(t, img, 5, 10, white) // it does not go on past its ends
	wantColor(t, img, 10.5, 10, color.RGBA{253, 0, 2, 255})
	wantColor(t, img, 50, 10, color.RGBA{127, 0, 128, 255})
	wantColor(t, img, 150, 30, color.RGBA{250, 0, 5, 255})
	wantColor(t, img, 160, 30, color.RGBA{124, 0, 131, 255})
	wantColor(t, img, 172, 30, white)
	for _, x := range []float64{2, 12, 32} {
		wantColor(t, img, x, 60, red)
		wantColor(t, img, x+5, 60, green)
	}
}

func TestPictures(t *testing.T) {
	var jpg bytes.Buffer
	pic := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for i := range pic.Pix {
		pic.Pix[i] = []uint8{0, 0, 255, 255}[i%4]
	}
	if err := jpeg.Encode(&jpg, pic, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	img, lacks := paint(t, sheet("/XObject << /A 5 0 R /B 6 0 R /C 8 0 R /D 9 0 R >>", `q 20 0 0 20 0 0 cm /A Do Q
q 20 0 0 20 30 0 cm /B Do Q q 20 0 0 20 60 0 cm /C Do Q q 0 0.5 0 rg 20 0 0 20 90 0 cm /D Do Q
q 20 0 0 20 120 0 cm BI /W 2 /H 2 /BPC 8 /CS /G ID `+"\x00 EI"+` EI Q`,
		packed("/Subtype /Image /Width 2 /Height 2 /BitsPerComponent 8 /ColorSpace /DeviceRGB", "\xff\x00\x00\x00\xff\x00\x00\x00\xff\x00\x00\x00"),
		packed("/Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /SMask 7 0 R", "\x00"),
		packed("/Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray", "\x80"),
		stream("/Subtype /Image /Width 16 /Height 16 /BitsPerComponent 8 /ColorSpace /DeviceRGB /Filter /DCTDecode", jpg.String()),
		stream("/Subtype /Image /Width 2 /Height 1 /BitsPerComponent 1 /ImageMask true", "\x40")))
	if len(lacks) != 0 {
		t.Error(lacks)
	}
	wantColor(t, img, 3, 17, red) // the first row is the upper one
	wantColor(t, img, 17, 17, green)
	wantColor(t, img, 3, 3, blue)
	wantColor(t, img, 17, 3, black)
	wantColor(t, img, 40, 10, color.RGBA{127, 127, 127, 255})
	wantColor(t, img, 70, 10, blue)
	wantColor(t, img, 93, 10, color.RGBA{0, 128, 0, 255})
	wantColor(t, img, 107, 10, white)
	wantColor(t, img, 123, 17, black)
}

// ttf is an embedded Go Regular as objects n to n+2: the font, its
// descriptor and the file.
func ttf(n int, more string) []string {
	return []string{
		fmt.Sprintf("<< /Type /Font /Subtype /TrueType /BaseFont /ABCDEF+Some /FontDescriptor %d 0 R %s >>", n+1, more),
		fmt.Sprintf("<< /Type /FontDescriptor /FontName /ABCDEF+Some /Flags 32 /FontBBox [-200 -300 1200 1000] /ItalicAngle 0 /Ascent 900 /Descent -200 /CapHeight 700 /StemV 80 /FontFile2 %d 0 R >>", n+2),
		packed(fmt.Sprintf("/Length1 %d", len(goregular.TTF)), string(goregular.TTF)),
	}
}

func hasInk(img *image.RGBA, r image.Rectangle) bool {
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			if img.RGBAAt(x, y).R < 100 {
				return true
			}
		}
	}
	return false
}

// A file must never show another character than it asks for, nor leave one
// out, without saying so.
func TestTextIsRightOrSaidToBeWrong(t *testing.T) {
	const say = "BT /F 40 Tf 10 30 Td (%s) Tj ET"
	draw := func(text string, font ...string) (*image.RGBA, []Lack) {
		return paint(t, sheet("/Font << /F 5 0 R >>", fmt.Sprintf(say, text), font...))
	}
	widths := "/FirstChar 48 /LastChar 57 /Widths [556 556 556 556 556 556 556 556 556 556] "
	win := "/Encoding /WinAnsiEncoding "
	seven, lacks := draw("7", ttf(5, widths+win)...)
	if len(lacks) != 0 || !hasInk(seven, seven.Rect) {
		t.Fatal("7 is not there", lacks)
	}
	cmap := func(line string) string {
		return stream("", "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar "+line+" endbfchar endcmap")
	}
	cid := func(enc, more string) string {
		return "<< /Type /Font /Subtype /Type0 /BaseFont /Some /Encoding /" + enc + more + " /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Some /DW 556 >>] >>"
	}
	broken := ttf(5, widths+win)
	broken[2] = packed("", string(goregular.TTF[:3000]))
	blind := ttf(5, widths)
	blind[2] = broken[2]
	for _, c := range []struct {
		name, text string
		font       []string
		same       bool // as the 7 of the font in the file
		lacks      []Lack
	}{
		{"named in the differences", "1", ttf(5, widths+"/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [49 /seven] >>"), true, nil},
		{"ToUnicode says something else", "7", append(ttf(5, widths+win+"/ToUnicode 8 0 R"), cmap("<37> <0031>")), true, nil},
		{"a name the font does not have", "7", ttf(5, widths+"/Encoding << /BaseEncoding /WinAnsiEncoding /Differences [55 /uni2603] >>"), false, []Lack{LackText}},
		{"a damaged font with an encoding", "7", broken, false, []Lack{LackFont}},
		{"a damaged font without one", "7", blind, false, []Lack{LackText}},
		{"not in the file", "7", []string{"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"}, false, []Lack{LackFont}},
		{"glyph numbers of a font that is missing", "\\000\\032", []string{cid("Identity-H", "")}, false, []Lack{LackText}},
		{"the same with their text", "\\000\\032", []string{cid("Identity-H", " /ToUnicode 6 0 R"), cmap("<001a> <0037>")}, false, []Lack{LackFont}},
		{"two characters in one code", "\\000\\032", []string{cid("Identity-H", " /ToUnicode 6 0 R"), cmap("<001a> <00370038>")}, false, []Lack{LackText}},
		{"a table that is not here", "\\000\\032", []string{cid("90ms-RKSJ-H", "")}, false, []Lack{LackText}},
		{"a symbol font that is missing", "7", []string{"<< /Type /Font /Subtype /TrueType /BaseFont /Odd /FontDescriptor << /Flags 4 >> >>"}, false, []Lack{LackText}},
		{"no such font", "7", nil, false, []Lack{LackText}},
	} {
		img, lacks := draw(c.text, c.font...)
		if !slices.Equal(lacks, c.lacks) {
			t.Errorf("%s: %q, want %q", c.name, lacks, c.lacks)
		}
		if !hasInk(img, img.Rect) {
			t.Errorf("%s: nothing is shown", c.name)
		}
		if c.same && !bytes.Equal(img.Pix, seven.Pix) {
			t.Errorf("%s: it is not the 7", c.name)
		}
	}
}

func TestType3(t *testing.T) {
	img, lacks := paint(t, sheet("/Font << /F 5 0 R >>", "1 0 0 rg BT /F 20 Tf 10 10 Td (aba) Tj ET",
		"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] /FirstChar 97 /LastChar 98 /Widths [1000 1000] "+
			"/Encoding << /Differences [97 /one /two] >> /CharProcs << /one 6 0 R /two 7 0 R >> >>",
		stream("", "1000 0 0 0 1000 1000 d1 0 1 0 rg 0 0 1000 1000 re f"),
		stream("", "1000 0 d0 0 0 1 rg 0 0 1000 500 re f")))
	if len(lacks) != 0 {
		t.Error(lacks)
	}
	wantColor(t, img, 20, 20, red) // it has no colours of its own
	wantColor(t, img, 40, 15, blue)
	wantColor(t, img, 40, 25, white)
	wantColor(t, img, 60, 20, red)
	wantColor(t, img, 75, 20, white)
}

func TestLayersAndNotes(t *testing.T) {
	b := file(
		"<< /Type /Catalog /Pages 2 0 R /OCProperties << /OCGs [6 0 R 7 0 R] /D << /OFF [7 0 R] >> >> >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		`<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 100] /Contents 4 0 R /Resources << /Properties << /On 6 0 R /Off 7 0 R >> >>
/Annots [<< /Subtype /Stamp /Rect [100 10 140 50] /AP << /N 5 0 R >> >> << /Subtype /Stamp /F 2 /Rect [150 10 190 50] /AP << /N 5 0 R >> >>] >>`,
		stream("", "1 0 0 rg /OC /On BDC 0 0 20 20 re f EMC /OC /Off BDC 30 0 20 20 re f /X BMC EMC 40 0 20 20 re f EMC 70 0 20 20 re f"),
		stream("/Subtype /Form /BBox [0 0 10 10]", "0 0 1 rg 0 0 5 10 re f"),
		"<< /Type /OCG /Name (a) >>", "<< /Type /OCG /Name (b) >>")
	img, _ := paint(t, b)
	wantColor(t, img, 10, 10, red)
	wantColor(t, img, 45, 10, white)
	wantColor(t, img, 80, 10, red)
	wantColor(t, img, 110, 30, blue)
	wantColor(t, img, 130, 30, white)
	wantColor(t, img, 160, 30, white)
}

// Damage is said: a part of the drawing, or a number in it, may be wrong.
func TestDamageIsSaid(t *testing.T) {
	good := packed("", "1 0 0 rg 0 0 20 20 re f "+strings.Repeat("0 0 1 rg 30 0 20 20 re f ", 40))
	page := func(content string) []byte {
		b := sheet("", "", content)
		return bytes.Replace(b, []byte("/Contents 4"), []byte("/Contents 5"), 1)
	}
	if _, lacks := paint(t, page(good)); len(lacks) != 0 {
		t.Error("nothing is damaged:", lacks)
	}
	end := strings.Index(good, "\nendstream")
	flip := func(at int) string { // the same length, so that the table still fits
		b := []byte(good)
		b[at] ^= 1
		return string(b)
	}
	for name, content := range map[string]string{
		"the checksum":       flip(end - 1),
		"the packed data":    flip(end - 12),
		"no content":         "null",
		"an unknown filter":  stream("/Filter /Nonsense", "0 0 1 1 re f"),
		"an unknown command": stream("", "0 0 1 1 re xf"),
		"a missing number":   stream("", "0 0 1 re f"),
		"a stray bracket":    stream("", "0 0 1 1 re f ) 1 0 0 rg"),
	} {
		if _, lacks := paint(t, page(content)); !slices.Contains(lacks, LackDamaged) {
			t.Errorf("%s: %q", name, lacks)
		}
	}
}

func TestWrongTableIsSaid(t *testing.T) {
	b := bytes.Replace(sheet("", "1 0 0 rg 0 0 20 20 re f"), []byte("%PDF-1.7\n"), []byte("%PDF-1.7\n%moved\n"), 1)
	img, lacks := paint(t, b)
	wantColor(t, img, 10, 10, red)
	if !slices.Equal(lacks, []Lack{LackTable}) {
		t.Errorf("%q", lacks)
	}
}

func TestUnknownEncryptionIsRefused(t *testing.T) {
	b := bytes.Replace(buildPDF("0 0 1 1 re f"), []byte("/Root 1 0 R"), []byte("/Root 1 0 R /Encrypt << /Filter /Standard >>"), 1)
	if _, err := Load(b); !errors.Is(err, ErrEncrypted) {
		t.Error(err)
	}
}

func TestPaintLimitsAndCancel(t *testing.T) {
	d, err := Load(buildPDF("0 0 10 10 re f"))
	if err != nil {
		t.Fatal(err)
	}
	p := NewPainter(d, Options{})
	ctx, cancel := context.WithCancel(context.Background())
	r := image.Rect(0, 0, 200, 100)
	for name, f := range map[string]func() error{
		"no page":   func() error { _, _, err := p.Paint(ctx, 1, 1, r); return err },
		"no scale":  func() error { _, _, err := p.Paint(ctx, 0, 0, r); return err },
		"too large": func() error { _, _, err := p.Paint(ctx, 0, 1, image.Rect(0, 0, 60000, 60000)); return err },
	} {
		if f() == nil {
			t.Error(name)
		}
	}
	cancel()
	if _, _, err := p.Paint(ctx, 0, 1, r); !errors.Is(err, context.Canceled) {
		t.Error("cancelled:", err)
	}
	if _, _, err := p.Paint(context.Background(), 0, 1, r); err != nil {
		t.Error("and again:", err)
	}
}

// hostile are files that ask for time or memory without end.
func hostile() map[string][]byte {
	form := "/Subtype /Form /BBox [0 0 200 100] /Resources << /XObject << /X 5 0 R /Y 6 0 R >> >>"
	many := strings.Repeat("/X Do /Y Do ", 50)
	kids := strings.Repeat("2 0 R ", 200)
	return map[string][]byte{
		"a form in itself":       sheet("/XObject << /X 5 0 R >>", "/X Do", stream(form, many), stream(form, many)),
		"a group in itself":      sheet("/XObject << /X 5 0 R >>", "/X Do", stream(form+" /Group << /S /Transparency /I true >>", many), stream(form, many)),
		"a mask in itself":       sheet("/ExtGState << /G 5 0 R >>", "/G gs 0 0 9 9 re f", "<< /SMask << /S /Alpha /G 6 0 R >> >>", stream("/Subtype /Form /BBox [0 0 200 100] /Resources << /ExtGState << /G 5 0 R >> >>", "/G gs 0 0 9 9 re f")),
		"a pattern in itself":    sheet("/Pattern << /P 5 0 R >>", "/Pattern cs /P scn 0 0 200 100 re f", stream("/PatternType 1 /PaintType 1 /BBox [0 0 100 100] /XStep 1 /YStep 1 /Resources << /Pattern << /P 5 0 R >> >>", "/Pattern cs /P scn 0 0 200 100 re f")),
		"a letter in itself":     sheet("/Font << /F 5 0 R >>", "BT /F 20 Tf (aaaa) Tj ET", "<< /Subtype /Type3 /FontMatrix [1 0 0 1 0 0] /Encoding << /Differences [97 /a] >> /CharProcs << /a 6 0 R >> /Resources << /Font << /F 5 0 R >> >> >>", stream("", "BT /F 1 Tf (aaaaaaaaaaaaaaaaaaaaaaaa) Tj ET")),
		"a function in itself":   sheet("/Shading << /S << /ShadingType 1 /ColorSpace /DeviceGray /Function 5 0 R >> >>", "/S sh", "<< /FunctionType 3 /Domain [0 1] /Functions [5 0 R 5 0 R] /Bounds [0.5] /Encode [0 1 0 1] >>"),
		"a length in itself":     sheet("", "", "<< /Length 5 0 R >>\nstream\n0 0 1 1 re f\nendstream"),
		"pages in themselves":    file("<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids ["+kids+"3 0 R] >>", "<< /Type /Page /MediaBox [0 0 9 9] >>"),
		"deep brackets":          sheet("", strings.Repeat("[", 100_000)+" 0 0 1 1 re f"),
		"deep states":            sheet("", strings.Repeat("q ", 300_000)),
		"a bomb":                 bytes.Replace(sheet("", "", packed("", strings.Repeat("0 0 200 100 re f ", 4_000_000))), []byte("/Contents 4"), []byte("/Contents 5"), 1),
		"large numbers":          sheet("", "1e30 w 1e30 -1e30 m 1e30 1e30 l S 1e9 0 0 1e9 -5e8 -5e8 cm 0 0 1 1 re B [1e-9] 0 d 0 0 m 1 1 l S"),
		"small dashes":           sheet("", "[0.000001 0.000001] 0 d 0.1 w "+strings.Repeat("0 0 m 200 100 l S ", 2000)),
		"a large picture":        sheet("/XObject << /X 5 0 R >>", "200 0 0 100 0 0 cm /X Do", stream("/Subtype /Image /Width 60000 /Height 60000 /BitsPerComponent 16 /ColorSpace /DeviceCMYK", "x")),
		"a picture as its mask":  sheet("/XObject << /X 5 0 R >>", "200 0 0 100 0 0 cm /X Do", stream("/Subtype /Image /Width 1 /Height 1 /BitsPerComponent 8 /ColorSpace /DeviceGray /SMask 5 0 R", "x")),
		"a page without an area": bytes.Replace(sheet("", "0 0 1 1 re f"), []byte("[0 0 200 100]"), []byte("[0 0 1e30 0]"), 1),
	}
}

// look reads and draws a file as a viewer would, whatever is in it.
func look2(b []byte) {
	d, err := Load(b)
	if err != nil {
		return
	}
	p := NewPainter(d, Options{Font: func(Want) []byte { return goregular.TTF }})
	for i := range min(d.PageCount(), 3) {
		p.Paint(context.Background(), i, 0.5, image.Rect(0, 0, 100, 50))
	}
}

func TestHostileFilesEnd(t *testing.T) {
	for name, b := range hostile() {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			look2(b)
			if d := time.Since(start); d > 20*time.Second {
				t.Errorf("it took %v", d)
			} else {
				t.Log(d)
			}
		})
	}
}

// rich is a page with something of everything.
func rich() []byte {
	fn := "<< /FunctionType 2 /Domain [0 1] /N 1 /C0 [1 0 0] /C1 [0 0 1] >>"
	return sheet(`/Font << /F 5 0 R /G 8 0 R /T 9 0 R /C 17 0 R >> /XObject << /I 11 0 R /X 12 0 R >> /Pattern << /P 13 0 R >>
/Shading << /A << /ShadingType 2 /ColorSpace /DeviceRGB /Coords [0 0 200 0] /Function `+fn+` >> /B << /ShadingType 3 /ColorSpace [/Separation /Spot /DeviceRGB 15 0 R] /Coords [100 50 0 100 50 40] /Function 16 0 R >> >>
/ExtGState << /S << /SMask << /S /Luminosity /G 12 0 R >> /ca 0.5 >> /M << /BM /Multiply /CA 0.3 >> >>`,
		`q 0 0 200 20 re W n /A sh Q /B sh BT /F 12 Tf 10 80 Td (Hello 123) Tj /G 10 Tf 0 -14 Td [(ab) -50 (c)] TJ /T 10 Tf (aa) Tj 1 Tr /F 20 Tf (Q) Tj ET
q 30 5 -5 30 150 50 cm /I Do Q q /S gs /X Do Q /Pattern cs /P scn 10 10 30 30 re f /M gs 0.2 0.4 0.6 rg 3 w [4 2] 1 d 60 10 m 70 40 80 40 90 10 c b
q BT 7 Tr /F 30 Tf 100 60 Td (Clip) Tj ET /A sh Q BT /C 12 Tf 10 30 Td <00240025> Tj ET q 20 0 0 20 100 0 cm BI /W 2 /H 2 /BPC 8 /CS /G /F /AHx ID 00ff7f33> EI Q`,
		append(ttf(5, "/FirstChar 32 /LastChar 34 /Widths [250 300 300] /Encoding /WinAnsiEncoding"),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Times-Italic >>",
			"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [0.001 0 0 0.001 0 0] /FirstChar 97 /LastChar 97 /Widths [1000] /Encoding << /Differences [97 /a] >> /CharProcs << /a 10 0 R >> >>",
			stream("", "1000 0 0 0 900 900 d1 0 0 900 900 re f"),
			packed("/Subtype /Image /Width 4 /Height 2 /BitsPerComponent 4 /ColorSpace [/Indexed /DeviceRGB 1 <ff000000ff00>] /Mask [0 0] /DecodeParms << /Predictor 15 /Colors 1 /BitsPerComponent 4 /Columns 4 >>", "\x00\x01\x01\x02\x10\x10"),
			packed("/Subtype /Form /BBox [0 0 200 100] /Matrix [1 0 0 1 5 5] /Group << /S /Transparency /I true >> /Resources << >>", "0.7 g 100 0 50 50 re f 1 0 0 RG 100 0 m 150 50 l S"),
			stream("/PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 5 5] /XStep 5 /YStep 5 /Matrix [1 0.2 0 1 0 0] /Resources << >>", "1 0 1 rg 0 0 3 3 re f"),
			"null",
			stream("/FunctionType 4 /Domain [0 1] /Range [0 1 0 1 0 1]", "{ dup 0.5 mul exch 1 exch sub dup }"),
			stream("/FunctionType 0 /Domain [0 1] /Range [0 1] /Size [2] /BitsPerSample 8", "\x00\xff"),
			"<< /Type /Font /Subtype /Type0 /BaseFont /Some /Encoding /Identity-H /DescendantFonts [<< /Type /Font /Subtype /CIDFontType2 /BaseFont /Some /CIDSystemInfo << /Registry (Adobe) /Ordering (Identity) /Supplement 0 >> /CIDToGIDMap /Identity /DW 600 /W [36 [700] 37 40 650] /FontDescriptor 6 0 R >>] >>",
		)...)
}

func TestRichPage(t *testing.T) {
	img, lacks := paint(t, rich())
	if !slices.Equal(lacks, []Lack{LackFont}) { // Times
		t.Errorf("%q", lacks)
	}
	if !hasInk(img, img.Rect) {
		t.Error("the page is empty")
	}
}

// Bytes changed, cut out and cut off, always the same ones: reading and
// drawing may fail, and must end without a panic.
func TestDamagedFiles(t *testing.T) {
	n := 1500
	if testing.Short() {
		n = 200
	}
	rnd := rand.New(rand.NewSource(1))
	whole := rich()
	// The font file is most of it: most damage goes elsewhere.
	font := bytes.Index(whole, []byte("7 0 obj"))
	fontEnd := font + bytes.Index(whole[font:], []byte("8 0 obj"))
	words := []string{"0", "-1", "99999999999", "1e9", "null", "[", "]", "<<", ">>", "5 0 R", "12 0 R", "/", "(", "stream", "endobj", "q", "Do", "f"}
	var slowest time.Duration
	for i := range n {
		b := bytes.Clone(whole)
		for range 1 + rnd.Intn(6) {
			at := rnd.Intn(len(b))
			if rnd.Intn(8) != 0 && len(b) > fontEnd {
				if at = rnd.Intn(len(b) - (fontEnd - font)); at >= font {
					at += fontEnd - font
				}
			}
			switch rnd.Intn(6) {
			case 0, 1:
				b[at] = byte(rnd.Intn(256))
			case 2:
				b[at] ^= 1 << rnd.Intn(8)
			case 3:
				w := words[rnd.Intn(len(words))]
				copy(b[at:], " "+w+" ")
			case 4:
				to := min(at+rnd.Intn(40), len(b))
				b = append(b[:at:at], b[to:]...)
			case 5:
				if rnd.Intn(10) == 0 {
					b = b[:max(at, 100)]
				}
			}
		}
		start := time.Now()
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("file %d: %v", i, r)
					panic(r)
				}
			}()
			look2(b)
		}()
		slowest = max(slowest, time.Since(start))
	}
	t.Log("slowest:", slowest)
	if slowest > 20*time.Second {
		t.Error("one takes too long:", slowest)
	}
}

// The same with the programs of the fonts themselves.
func TestDamagedFonts(t *testing.T) {
	fonts := map[string][]byte{"TrueType": goregular.TTF}
	for name, path := range map[string]string{
		"CFF":    "golang.org/x/image@v0.47.0/font/testdata/CFFTest.otf",
		"Type 1": "github.com/go-pdf/fpdf@v0.9.0/font/CalligrapherRegular.pfb",
	} {
		if root := os.Getenv("GOMODCACHE"); root != "" {
			if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path))); err == nil {
				fonts[name] = b
			}
		}
	}
	for name, whole := range fonts {
		t.Run(name, func(t *testing.T) {
			f, err := readFont(whole)
			if err != nil {
				t.Fatal(err)
			}
			bad := 0
			for g := range f.n {
				if _, ok := f.glyph(g); !ok {
					bad++
				}
			}
			if bad > 0 {
				t.Errorf("%d of %d glyphs of a good font are refused", bad, f.n)
			}
			rnd := rand.New(rand.NewSource(1))
			for range 400 {
				b := bytes.Clone(whole)
				for range 1 + rnd.Intn(8) {
					at := rnd.Intn(len(b))
					if rnd.Intn(2) == 0 {
						at = rnd.Intn(min(len(b), 3000)) // the tables
					}
					b[at] = byte(rnd.Intn(256))
				}
				if rnd.Intn(5) == 0 {
					b = b[:rnd.Intn(len(b))]
				}
				if f, err := readFont(b); err == nil {
					for range 30 {
						f.glyph(rnd.Intn(f.n))
					}
				}
			}
		})
	}
}

func steps(g []glyphStep) string {
	var b strings.Builder
	for _, s := range g {
		b.WriteByte(s.op)
		n := 1
		if s.op == 'c' {
			n = 3
		}
		for _, p := range s.p[:n] {
			fmt.Fprintf(&b, " %g,%g", p.x, p.y)
		}
		b.WriteByte(' ')
	}
	return strings.TrimSpace(b.String())
}

// Type 2 charstrings, the operators that are easy to get wrong.
func TestCharstrings(t *testing.T) {
	n := func(v int) string { return string([]byte{byte(v + 139)}) }
	args := func(v ...int) string {
		s := ""
		for _, x := range v {
			s += n(x)
		}
		return s
	}
	for _, c := range []struct{ name, code, want string }{
		{"width and move", args(50, 1, 2) + "\x15" + args(3, 4) + "\x05\x0e", "m 1,2 l 4,6"},
		{"a width before hmoveto", args(50, 7) + "\x16\x0e", "m 7,0"},
		{"lines by turns", args(0) + "\x16" + args(1, 2, 3) + "\x06\x0e", "m 0,0 l 1,0 l 1,2 l 4,2"},
		// Two stems, then a mask whose stems follow without an operator:
		// three make one byte of mask, which must not be read as code.
		{"hintmask", args(0, 1, 2, 3) + "\x12" + args(5, 6) + "\x13\x15" + args(9, 9) + "\x15\x0e", "m 9,9"},
		{"rrcurveto", args(0) + "\x16" + args(1, 1, 1, 1, 1, 1) + "\x08\x0e", "m 0,0 c 1,1 2,2 3,3"},
		{"rcurveline", args(0) + "\x16" + args(1, 1, 1, 1, 1, 1, 5, 6) + "\x18\x0e", "m 0,0 c 1,1 2,2 3,3 l 8,9"},
		{"rlinecurve", args(0) + "\x16" + args(5, 6, 1, 1, 1, 1, 1, 1) + "\x19\x0e", "m 0,0 l 5,6 c 6,7 7,8 8,9"},
		{"vvcurveto", args(0) + "\x16" + args(9, 1, 2, 3, 4) + "\x1a\x0e", "m 0,0 c 9,1 11,4 11,8"},
		{"hhcurveto", args(0) + "\x16" + args(9, 1, 2, 3, 4) + "\x1b\x0e", "m 0,0 c 1,9 3,12 7,12"},
		{"hvcurveto", args(0) + "\x16" + args(1, 2, 3, 4, 5) + "\x1f\x0e", "m 0,0 c 1,0 3,3 8,7"},
		{"vhcurveto", args(0) + "\x16" + args(1, 2, 3, 4) + "\x1e\x0e", "m 0,0 c 0,1 2,4 6,4"},
		{"subroutine", args(0) + "\x16" + args(-107) + "\x0a\x0e", "m 0,0 l 2,3"},
	} {
		r := &charstring{m: unit, local: []be{be(args(2, 3) + "\x05\x0b")}, left: 1000}
		r.run(be(c.code), 0)
		if got := steps(r.out); got != c.want || r.bad {
			t.Errorf("%s: %s, want %s (damaged: %v)", c.name, got, c.want, r.bad)
		}
	}
}

func FuzzPaint(f *testing.F) {
	f.Add(rich())
	f.Add(buildPDF("0 0 10 10 re f"))
	for _, b := range hostile() {
		if len(b) < 100_000 {
			f.Add(b)
		}
	}
	f.Fuzz(func(t *testing.T, b []byte) { look2(b) })
}
