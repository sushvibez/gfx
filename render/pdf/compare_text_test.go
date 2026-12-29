package pdf

import (
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"
)

// TestCompareText holds the characters that are drawn against what the
// program pdftotext finds, for the files of PDF_LIST (see TestCompare).
func TestCompareText(t *testing.T) {
	list := os.Getenv("PDF_LIST")
	if list == "" || os.Getenv("PDF_TEXT") == "" {
		t.Skip("only by hand")
	}
	b, err := os.ReadFile(list)
	if err != nil {
		t.Fatal(err)
	}
	pages, chars := 0, 0
	var list2 []string // each page of "path|from-to/step"
	for l := range strings.Lines(string(b)) {
		path, no, _ := strings.Cut(strings.TrimSpace(l), "|")
		var from, to, step int
		if n, _ := fmt.Sscanf(no, "%d-%d/%d", &from, &to, &step); n == 3 && step > 0 {
			for i := from; i <= to; i += step {
				list2 = append(list2, fmt.Sprintf("%s|%d", path, i))
			}
		} else if path != "" {
			list2 = append(list2, path+"|"+no)
		}
	}
	for _, l := range list2 {
		path, no, _ := strings.Cut(l, "|")
		out, err := exec.Command("pdftotext", "-enc", "UTF-8", "-f", no, "-l", no, path, "-").Output()
		if err != nil {
			t.Error(path, err)
			continue
		}
		theirs, ours := map[rune]int{}, map[rune]int{}
		for _, r := range string(out) {
			theirs[r]++
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		d, err := Load(raw)
		if err != nil {
			t.Error(path, err)
			continue
		}
		p := NewPainter(d, Options{Font: SystemFont})
		var page int
		fmt.Sscan(no, &page)
		w, h := d.Page(page - 1).Size()
		if _, _, err := p.Paint(context.Background(), page-1, 0.5, image.Rect(0, 0, int(w/2), int(h/2))); err != nil {
			t.Error(path, err)
			continue
		}
		boxes := p.boxes
		text, err := p.Text(context.Background(), page-1)
		if err != nil {
			t.Error(path, err)
			continue
		}
		for _, c := range text {
			for _, r := range c.Text {
				ours[r]++
			}
		}
		if os.Getenv("PDF_TEXT") == "all" {
			fmt.Println(Join(text))
		}
		pages++
		diff := ""
		for r, n := range theirs {
			if unicode.IsSpace(r) || unicode.IsControl(r) {
				continue
			}
			chars += n
			if ours[r] != n {
				diff += fmt.Sprintf(" %q %d here, %d there;", r, ours[r], n)
			}
		}
		for r, n := range ours {
			if theirs[r] == 0 && !unicode.IsSpace(r) {
				diff += fmt.Sprintf(" %q %d here only;", r, n)
			}
		}
		if diff != "" || boxes > 0 {
			fmt.Printf("%s %s: %d boxes;%s\n", filepath.Base(path), no, boxes, diff)
		}
	}
	fmt.Printf("%d pages, %d characters\n", pages, chars)
}

// TestWriteOwn puts PDFs of our own into the folder PDF_OWN, for drawing
// them with another program too. It writes over nothing.
func TestWriteOwn(t *testing.T) {
	to, cache := os.Getenv("PDF_OWN"), os.Getenv("GOMODCACHE")
	if to == "" || cache == "" {
		t.Skip("only by hand")
	}
	put := func(name string, b []byte) {
		f, err := os.OpenFile(filepath.Join(to, filepath.Base(to)+strings.TrimPrefix(name, "own")), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.Write(b); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	read := func(path string) []byte {
		b, err := os.ReadFile(filepath.Join(cache, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	put("own-rich.pdf", rich())
	put("own-transparent.pdf", transparent())
	put("own-gradients.pdf", gradients())
	put("own-lines.pdf", sheet(`/Pattern << /P 5 0 R /U 6 0 R >> /ColorSpace << /U [/Pattern /DeviceRGB] >> /Font << /F 7 0 R >>`,
		`q /Pattern cs /P scn 10 10 30 30 re f Q q /U cs 0 0.5 1 /U scn 10 55 30 30 re f Q
q 0.2 0.4 0.6 rg 3 w [4 2] 1 d 60 10 m 70 40 80 40 90 10 c b Q q 5 w 1 J 1 j 60 60 m 75 85 l 90 60 l S Q q 5 w 2 J 0 j 110 60 m 125 85 l 140 60 l S Q
q 5 w 2 j 110 20 m 125 45 l 140 20 l s Q q 1 0 0 rg BT 7 Tr /F 30 Tf 150 40 Td (Hi) Tj ET 150 30 50 25 re f Q
q 20 0 0 20 160 5 cm BI /W 2 /H 2 /BPC 8 /CS /G /F /AHx ID 00ff7f33> EI Q`,
		stream("/PatternType 1 /PaintType 1 /TilingType 1 /BBox [0 0 5 5] /XStep 5 /YStep 5 /Matrix [1 0.2 0 1 0 0] /Resources << >>", "1 0 1 rg 0 0 3 3 re f"),
		stream("/PatternType 1 /PaintType 2 /TilingType 1 /BBox [0 0 8 8] /XStep 6 /YStep 6 /Resources << >>", "1 w 0 0 m 8 8 l S"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"))
	const text = "BT /F 20 Tf 10 70 Td (ABC abc 0123) Tj 0 -24 Td (456789 .,-+()) Tj 0 -24 Td (Q\\344\\366\\374\\337 fgjy) Tj ET"
	widths := "/FirstChar 32 /LastChar 255 /Widths [" + strings.Repeat("600 ", 224) + "] /Encoding /WinAnsiEncoding"
	put("own-truetype.pdf", sheet("/Font << /F 5 0 R >>", text, ttf(5, widths)...))

	pfb := read("github.com/go-pdf/fpdf@v0.9.0/font/CalligrapherRegular.pfb")
	var parts [3]string // without the headers of its segments
	for i := range parts {
		if len(pfb) < 6 || pfb[0] != 0x80 || pfb[1] == 3 {
			break
		}
		n := int(binary.LittleEndian.Uint32(pfb[2:]))
		parts[i], pfb = string(pfb[6:6+n]), pfb[6+n:]
	}
	type1 := func(key, file, sub string) []string {
		return []string{
			"<< /Type /Font /Subtype /" + sub + " /BaseFont /ABCDEF+Some /FontDescriptor 6 0 R " + widths + " >>",
			"<< /Type /FontDescriptor /FontName /ABCDEF+Some /Flags 32 /FontBBox [-200 -300 1200 1000] /ItalicAngle 0 /Ascent 800 /Descent -200 /CapHeight 700 /StemV 80 /" + key + " 7 0 R >>",
			file,
		}
	}
	put("own-type1.pdf", sheet("/Font << /F 5 0 R >>", text, type1("FontFile",
		packed(fmt.Sprintf("/Length1 %d /Length2 %d /Length3 %d", len(parts[0]), len(parts[1]), len(parts[2])), strings.Join(parts[:], "")), "Type1")...))

	otf := read("golang.org/x/image@v0.47.0/font/testdata/CFFTest.otf")
	for i := range int(binary.BigEndian.Uint16(otf[4:])) {
		rec := otf[12+16*i:]
		if string(rec[:4]) == "CFF " {
			at, n := binary.BigEndian.Uint32(rec[8:]), binary.BigEndian.Uint32(rec[12:])
			put("own-cff.pdf", sheet("/Font << /F 5 0 R >>", "BT /F 40 Tf 10 50 Td (01Q) Tj 0 -40 Td (A1) Tj ET",
				type1("FontFile3", packed("/Subtype /Type1C", string(otf[at:at+n])), "Type1")...))
		}
	}
}
