package pdfout

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/gomono"

	"github.com/sushvibez/gfx/render/pdf"
)

// TestWritten reads a document back with this module's own reader.
func TestWritten(t *testing.T) {
	f, err := ParseFont(gomono.TTF)
	if err != nil {
		t.Fatal(err)
	}
	if !f.Has('ä') || f.Has('日') || f.Width(10, "abc") < 17 || f.Width(10, "abc") > 19 {
		t.Errorf("the font: %v, %v, %v", f.Has('ä'), f.Has('日'), f.Width(10, "abc"))
	}
	img := image.NewNRGBA(image.Rect(0, 0, 3, 2)) // see-through: white
	img.Set(1, 0, color.NRGBA{255, 0, 0, 255})
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, img, nil); err != nil {
		t.Fatal(err)
	}
	d := New("Größe (1).txt")
	p := d.AddPage(A4W, A4H)
	p.Text(f, 10, 50, 60, color.RGBA{A: 255}, "Hello ä")
	a := d.AddImage(img)
	b, ok := d.AddJPEG(jpg.Bytes())
	if !ok || b.W != 3 || b.H != 2 {
		t.Fatal("the JPEG")
	}
	if _, ok := d.AddJPEG([]byte("no")); ok {
		t.Error("what is no JPEG")
	}
	p.Draw(a, 50, 100, 30, 20)
	p2 := d.AddPage(300, 200)
	p2.Draw(b, 0, 0, 300, 200)
	p2.Rect(1, 2, 3, 4, color.RGBA{A: 255})
	var out bytes.Buffer
	if _, err := d.WriteTo(&out); err != nil {
		t.Fatal(err)
	}
	r, err := pdf.Load(out.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if r.PageCount() != 2 {
		t.Fatalf("%d pages", r.PageCount())
	}
	if w, h := r.Page(1).Size(); w != 300 || h != 200 {
		t.Errorf("%v x %v", w, h)
	}
	if c := string(r.Page(0).Content()); !strings.Contains(c, "50.00 781.89 Td") || !strings.Contains(c, "30.000 0 0 20.000 50.000 721.890 cm") {
		t.Errorf("content:\n%s", c)
	}
	// Every object is where the table says.
	b0 := out.Bytes()
	at := bytes.LastIndex(b0, []byte("startxref\n"))
	if at < 0 || !bytes.HasPrefix(b0[bytes.LastIndex(b0, []byte("\nxref\n"))+1:], []byte("xref")) {
		t.Fatal("no table")
	}
	if n := bytes.Count(b0, []byte(" 0 obj\n")); !bytes.Contains(b0, []byte("/Size "+itoa(n+1))) {
		t.Errorf("%d objects", n)
	}
	if _, err := New("x").WriteTo(&out); err == nil {
		t.Error("a document without a page")
	}
}

func itoa(n int) string {
	if n < 10 {
		return string(rune('0' + n))
	}
	return itoa(n/10) + string(rune('0'+n%10))
}
