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
	for _, l := range strings.Fields(string(b)) {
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
		boxes := 0
		p.trace = func(r rune, ok bool) {
			if ok {
				ours[r]++
			} else {
				boxes++
			}
		}
		var page int
		fmt.Sscan(no, &page)
		w, h := d.Page(page - 1).Size()
		if _, _, err := p.Paint(context.Background(), page-1, 0.5, image.Rect(0, 0, int(w/2), int(h/2))); err != nil {
			t.Error(path, err)
			continue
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
		f, err := os.OpenFile(filepath.Join(to, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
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
