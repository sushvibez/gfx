package pdf

import (
	"context"
	"errors"
	"math"
	"strings"
	"testing"
)

func textOf(t *testing.T, b []byte) []Char {
	t.Helper()
	d, err := Load(b)
	if err != nil {
		t.Fatal(err)
	}
	chars, err := NewPainter(d, Options{}).Text(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return chars
}

// even is a font in which every character is 0.6 wide.
func even(more string) []string {
	return ttf(5, "/FirstChar 32 /LastChar 255 /Widths ["+strings.Repeat("600 ", 224)+"] /Encoding /WinAnsiEncoding "+more)
}

func written(content string, font ...string) []byte {
	if font == nil {
		font = even("")
	}
	return sheet("/Font << /F 5 0 R >>", "BT /F 10 Tf "+content+" ET", font...)
}

// nameless is one whose 7 has a name that says nothing.
func nameless(more string) []string {
	return ttf(5, "/FirstChar 55 /LastChar 55 /Widths [556] /Encoding << /Differences [55 /g17] >> "+more)
}

func says(text string) string {
	return stream("", "begincmap 1 begincodespacerange <00> <ff> endcodespacerange 1 beginbfchar <37> "+text+" endbfchar endcmap")
}

func TestTextOfAPage(t *testing.T) {
	for _, c := range []struct {
		name string
		file []byte
		want string
	}{
		{"words", written("10 50 Td (12.5 mm) Tj"), "12.5 mm"},
		{"kerning", written("10 50 Td [(1) 60 (2) -90 (3)] TJ"), "123"},
		{"a gap for a space", written("10 50 Td [(12) -400 (mm)] TJ"), "12 mm"},
		{"lines", written("10 50 Td (one) Tj 0 -12 Td (two) Tj"), "one\ntwo"},
		{"cells", written("10 50 Td (a) Tj 60 0 Td (b) Tj"), "a b"},
		{"spaced letters", written("1 Tc 10 50 Td (abc) Tj"), "abc"},
		{"printed twice", written("10 50 Td (77) Tj 0.3 0 Td (77) Tj"), "77"},
		{"mirrored", written("-1 0 0 1 100 50 Tm (abc) Tj"), "abc"},
		{"on its side", written("0 1 -1 0 100 20 Tm (abc) Tj"), "abc"},
		{"hidden", written("3 Tr 10 50 Td (abc) Tj"), "abc"},
		{"beside the page", written("10 50 Td (in) Tj 500 0 Td (out) Tj"), "in"},
		{"what is drawn counts, not what a table says of it", written("10 50 Td (7) Tj", append(even("/ToUnicode 8 0 R"), says("<0031>"))...), "7"},
		{"a glyph that only the table explains", written("10 50 Td (7) Tj", append(nameless("/ToUnicode 8 0 R"), says("<00660069>"))...), "fi"},
		{"one that nothing explains", written("10 50 Td (7) Tj", nameless("")...), Unknown},
	} {
		chars := textOf(t, c.file)
		if got := Join(chars); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		for _, x := range chars {
			if x.Hidden != (c.name == "hidden") {
				t.Errorf("%s: hidden is %v", c.name, x.Hidden)
				break
			}
		}
	}

	// Text that draws nothing is there and hidden: transparent, clipped away,
	// or of a font whose glyphs are empty.
	empty := func(draws string) []string {
		return []string{"<< /Type /Font /Subtype /Type3 /FontBBox [0 0 1000 1000] /FontMatrix [.001 0 0 .001 0 0] /CharProcs << /one 6 0 R >> " +
			"/Encoding << /Differences [49 /one] >> /FirstChar 49 /LastChar 49 /Widths [600] >>", stream("", "600 0 0 0 500 700 d1 "+draws)}
	}
	for name, c := range map[string]struct {
		file []byte
		want bool
	}{
		"an empty glyph":   {written("10 50 Td (1) Tj", empty("")...), true},
		"a drawn glyph":    {written("10 50 Td (1) Tj", empty("0 0 500 700 re f")...), false},
		"transparent":      {sheet("/Font << /F 5 0 R >> /ExtGState << /G << /ca 0 >> >>", "/G gs BT /F 10 Tf 10 50 Td (1) Tj ET", even("")...), true},
		"half transparent": {sheet("/Font << /F 5 0 R >> /ExtGState << /G << /ca .5 >> >>", "/G gs BT /F 10 Tf 10 50 Td (1) Tj ET", even("")...), false},
		"clipped away":     {sheet("/Font << /F 5 0 R >>", "0 0 0 0 re W n BT /F 10 Tf 10 50 Td (1) Tj ET", even("")...), true},
		"with a space":     {written("10 50 Td (1 1) Tj"), false},
	} {
		chars := textOf(t, c.file)
		if len(chars) == 0 {
			t.Errorf("%s: no text", name)
		}
		for _, x := range chars {
			if x.Hidden != c.want {
				t.Errorf("%s: %q hidden is %v", name, x.Text, x.Hidden)
			}
		}
	}

	// Places: from the top left, y down.
	chars := textOf(t, written("10 50 Td (ab) Tj"))
	b := chars[1]
	for _, x := range [][2]float32{{b.X, 16}, {b.Y, 50}, {b.DX, 6}, {b.DY, 0}, {b.UX, 0}, {b.UY, -10}} {
		if math.Abs(float64(x[0]-x[1])) > 0.05 {
			t.Fatalf("the b is at %+v", b)
		}
	}
}

func TestGlyphNames(t *testing.T) {
	for name, want := range map[Name]rune{"alpha": 0x3b1, "Alpha": 0x391, "sigma1": 0x3c2, "sigma": 0x3c3, "Sigma": 0x3a3, "omega": 0x3c9,
		"Rho": 0x3a1, "omegatonos": 0x3ce, "afii10017": 0x410, "afii10049": 0x42f, "afii10097": 0x44f, "afii10071": 0x451, "afii10109": 0x45c,
		"five.oldstyle": '5', "uni2603.alt": 0x2603, "mu": 0xb5} {
		if got, ok := glyphRune(name); !ok || got != want {
			t.Errorf("%s: %U, want %U", name, got, want)
		}
	}
	for _, name := range []Name{"", ".notdef", "g17", "afii1", "afii99999", "Sigma1"} {
		if got, ok := glyphRune(name); ok {
			t.Errorf("%q: %U", name, got)
		}
	}
}

func TestFindInAPage(t *testing.T) {
	chars := textOf(t, written("10 50 Td (Supply 5 V, max) Tj 0 -12 Td (supply 50 \\265A) Tj"))
	for q, want := range map[string]int{"SUPPLY": 2, "max supply": 1, "50 \u03bca": 1, "5": 2, "  5   v ": 1, "volt": 0, "": 0} {
		if got := Find(chars, FoldQuery(q)); len(got) != want {
			t.Errorf("%q: %v, want %d", q, got, want)
		}
	}
	at := Find(chars, FoldQuery("max supply"))[0]
	if got := Join(chars[at[0]:at[1]]); got != "max\nsupply" {
		t.Errorf("found %q", got)
	}
}

func TestTextCancelled(t *testing.T) {
	d, err := Load(written("10 50 Td (abc) Tj"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p := NewPainter(d, Options{})
	if chars, err := p.Text(ctx, 0); !errors.Is(err, context.Canceled) || chars != nil {
		t.Errorf("cancelled: %v, %v", chars, err)
	}
	if chars, err := p.Text(context.Background(), 0); err != nil || Join(chars) != "abc" {
		t.Errorf("after that: %q, %v", Join(chars), err)
	}
	if _, err := p.Text(context.Background(), 1); err == nil {
		t.Error("a page that is not there")
	}
}

// A page that is mostly a picture of a kind that can't be read says that,
// not only that some picture is missing.
func TestAPageThatIsAScan(t *testing.T) {
	scan := stream("/Type /XObject /Subtype /Image /Width 10 /Height 10 /BitsPerComponent 1 /ColorSpace /DeviceGray /Filter /JBIG2Decode", "abc")
	for size, want := range map[string]Lack{"200 0 0 100 0 0": LackScan, "50 0 0 50 0 0": LackCodec} {
		_, lacks := paint(t, sheet("/XObject << /I 5 0 R >>", "q "+size+" cm /I Do Q", scan))
		if len(lacks) != 1 || lacks[0] != want {
			t.Errorf("%s: %q", size, lacks)
		}
	}
}
