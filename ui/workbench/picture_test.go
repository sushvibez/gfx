//go:build linux || windows

package workbench

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/png"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/image/tiff"
)

// tiffFile is a picture as TIFF; twice: with a second page, which is the first
// once more.
func tiffFile(t *testing.T, twice bool) []byte {
	t.Helper()
	m, err := png.Decode(strings.NewReader(testPicture()))
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := tiff.Encode(&b, m, &tiff.Options{Compression: tiff.Deflate}); err != nil {
		t.Fatal(err)
	}
	f := b.Bytes()
	if twice {
		o := binary.LittleEndian
		at := int(o.Uint32(f[4:]))
		end := at + 2 + 12*int(o.Uint16(f[at:]))
		page := bytes.Clone(f[at : end+4]) // ends with a zero: none follows
		o.PutUint32(f[end:], uint32(len(f)))
		f = append(f, page...)
	}
	return f
}

func TestTIFF(t *testing.T) {
	dir := t.TempDir()
	two := tiffFile(t, true)
	circle := bytes.Clone(two)
	copy(circle[len(circle)-4:], circle[4:8])
	write(t, dir, map[string]string{"one.tif": string(tiffFile(t, false)), "two.tiff": string(two), "circle.tif": string(circle), "cut.tif": string(two[:len(two)/2])})
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	for name, want := range map[string]string{"one.tif": "TIFF", "two.tiff": "TIFF, the first of 2 pages", "circle.tif": "TIFF, the first of 1000 pages"} {
		w.s.OpenFile(filepath.Join(dir, name))
		w.frame()
		p, ok := w.document("file:" + name).page.(*picture)
		if !ok || p.format != want || p.err != "" || p.w != 300 || p.pix == nil || p.pix.Bounds() != image.Rect(0, 0, 300, 200) {
			t.Errorf("%s: %+v", name, p)
		}
	}
	w.s.OpenFile(filepath.Join(dir, "cut.tif"))
	w.frame()
	if p := w.document("file:cut.tif"); p.page != nil && p.page.(*picture).pix != nil {
		t.Error("half a file is shown")
	}
	if n := tiffPages([]byte("II*\x00\xff\xff\xff\xff")); n != 0 {
		t.Errorf("a place outside the file: %d pages", n)
	}
}
