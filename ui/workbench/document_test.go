//go:build linux || windows

package workbench

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui/codeview"
)

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func testPicture() string {
	m := image.NewNRGBA(image.Rect(0, 0, 300, 200))
	for y := range 200 {
		for x := range 300 {
			m.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), 120, uint8(min(255, x*2))})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, m)
	return b.String()
}

func (w *window) document(id string) *filePane {
	w.t.Helper()
	h := w.s.panes[id]
	if h == nil || h.pane == nil {
		w.t.Fatalf("no pane %s", id)
	}
	return h.pane.(*filePane)
}

func TestDocuments(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"src/main.go": "package main\n", "a.png": testPicture(), "b.png": "no picture", "c.bin": "MZ\x00\x01x", "e.txt": ""})
	w := open(t, Options{Project: dir})
	if err := w.s.Register(FileTool()); err != nil {
		t.Fatal(err)
	}
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }

	w.s.OpenFile(at("src/main.go"))
	w.frame()
	f := w.document("file:src/main.go")
	if f.Status() != "src/main.go   13 bytes   UTF-8   2 lines" || f.Actions() != nil {
		t.Errorf("status %q", f.Status())
	}
	// It changes on disk: seen when the window comes to the front, not before.
	write(t, dir, map[string]string{"src/main.go": "package main\n\nvar x int\n"})
	w.frame()
	text := func(f *filePane) string { return f.text.Source().(*codeview.Text).String() }
	if text(f) != "package main\n" {
		t.Error("it was read again without a reason")
	}
	w.s.Refresh()
	if !strings.Contains(text(f), "var x") {
		t.Error("the change is not seen")
	}
	before := f.text.Source()
	w.s.Refresh()
	if f.text.Source() != before {
		t.Error("an unchanged file is read again")
	}
	// Out of sight it is left alone, and looked at when it shows again.
	w.s.OpenFile(at("e.txt"))
	w.frame()
	write(t, dir, map[string]string{"src/main.go": "package other\n"})
	_ = os.Chtimes(at("src/main.go"), time.Now(), time.Now().Add(time.Minute))
	w.s.Refresh()
	w.frame()
	if strings.Contains(text(f), "other") {
		t.Error("a file out of sight was read")
	}
	w.s.Open("file:src/main.go")
	w.frame()
	if !strings.Contains(text(f), "other") {
		t.Error("the change is not seen when the tab shows")
	}
	if err := os.Remove(at("src/main.go")); err != nil {
		t.Fatal(err)
	}
	w.s.Refresh()
	w.frame()
	if !f.gone || !strings.Contains(text(f), "other") {
		t.Error("a deleted file loses what was shown")
	}

	// A picture, its text, and one that is none.
	w.s.OpenFile(at("a.png"))
	w.frame()
	if p := w.document("file:a.png"); p.mode != asPage || p.pageE != "" || p.page.(*picture).w != 300 {
		t.Errorf("the picture: %q", p.pageE)
	}
	w.press("Show the text")
	if p := w.document("file:a.png"); p.mode != asText || p.binary || p.text == nil {
		t.Error("the picture's bytes are not shown")
	}
	w.s.OpenFile(at("b.png"))
	w.frame()
	w.press("Show the text")
	if p := w.document("file:b.png"); text(p) != "no picture" {
		t.Error("what is no picture cannot be read")
	}
	// Not text, until the user wants it.
	w.s.OpenFile(at("c.bin"))
	w.frame()
	if p := w.document("file:c.bin"); !p.binary {
		t.Error("a program is shown as text")
	}
	w.press("Open as text")
	if p := w.document("file:c.bin"); p.binary || !strings.HasPrefix(text(p), "MZ") {
		t.Error("it cannot be opened as text")
	}
	// What cannot be read says why.
	w.s.OpenFile(at("src"))
	w.frame()
	if p := w.document("file:src"); p.err != "This is a folder." {
		t.Errorf("a folder: %q", p.err)
	}
	w.s.OpenFile(at("none.txt"))
	w.frame()
	w.find("Try again")
	w.s.OpenLine(at("e.txt"), 1)
	w.key('f', 0, "c")
	w.find("Find")
	w.key(0, app.KeyEscape, "")
}

// TestDocumentPictures draws a source file, a picture and a search; with
// WORKBENCH_SHOTS set it writes them there.
func TestDocumentPictures(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	dir := t.TempDir()
	src, err := os.ReadFile("document.go")
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{"document.go": string(src), "a.png": testPicture()})
	for _, theme := range []string{"dark", "light"} {
		o := withTools(Options{Project: dir, Theme: theme, Sync: true})
		o.Tools = append(o.Tools, FileTool())
		s := New(o)
		s.layout.Hide(chatID)
		c, err := NewCapture(s, 1437, 851, 1)
		if err != nil {
			t.Skip("no GPU to draw with: ", err)
		}
		save := func(name string) {
			t.Helper()
			if err := c.Frame(); err != nil {
				t.Fatal(err)
			}
			if out != "" {
				if err := c.Save(filepath.Join(out, name+"-"+theme+".png")); err != nil {
					t.Fatal(err)
				}
			}
		}
		s.OpenFile(filepath.Join(dir, "a.png"))
		save("file-picture")
		s.OpenLine(filepath.Join(dir, "document.go"), 60)
		save("file-source")
		s.panes["file:document.go"].pane.(*filePane).text.Find("viewer")
		save("file-find")
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
