//go:build linux || windows

package workbench

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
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
	if f.Status() != "src/main.go   Line 1, column 1   UTF-8   LF" || f.Actions() != nil {
		t.Errorf("status %q", f.Status())
	}
	// It changes on disk: seen when the window comes to the front, not before.
	write(t, dir, map[string]string{"src/main.go": "package main\n\nvar x int\n"})
	w.frame()
	text := func(f *filePane) string { return f.text.Source().(*codeview.Doc).String() }
	if text(f) != "package main\n" {
		t.Error("it was read again without a reason")
	}
	w.s.Refresh()
	if !strings.Contains(text(f), "var x") {
		t.Error("the change is not seen")
	}
	before := f.doc.Buffer().State()
	w.s.Refresh()
	if f.doc.Buffer().State() != before {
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
	w.s.OpenAsText(at("a.png")) // which it has not
	w.frame()
	if p := w.document("file:a.png"); p.mode != asPage || p.Actions() != nil || w.named("Show the text") {
		t.Error("a picture's bytes are offered as text")
	}
	w.s.OpenFile(at("b.png"))
	w.frame()
	w.press("Show the text")
	if p := w.document("file:b.png"); text(p) != "no picture" {
		t.Error("what is no picture cannot be read")
	}
	// Not text.
	w.s.OpenFile(at("c.bin"))
	w.frame()
	if p := w.document("file:c.bin"); !p.binary || p.text != nil || w.named("Open as text") || !w.named(showLabel()) {
		t.Error("a program is shown or offered as text")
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

// TestAsText: text is offered where there is text, by the content, in the
// tree's menu and in the tab.
func TestAsText(t *testing.T) {
	const byDefault = "Open in another program"
	dir := t.TempDir()
	pic := testPicture()
	img, _, err := image.Decode(strings.NewReader(pic))
	if err != nil {
		t.Fatal(err)
	}
	var photo bytes.Buffer
	if err := jpeg.Encode(&photo, img, nil); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		name, data string
		menu       bool   // "Open as text" in the tree's menu
		button     string // to the text, in the tab
		fails      bool   // the tab offers other programs instead of showing it
	}{
		{"a.png", pic, false, "", false},
		{"b.jpg", photo.String(), false, "", false},
		{"c.svg", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 9 9"><rect width="9" height="9"/></svg>`, true, "Show the text", false},
		{"d.md", "# Page\n", true, "Show the text", false},
		{"e.dat", "\x00\x01\x02", false, "", true},
		{"f.dat", "words\n", true, "", false},
		{"g.png", pic[:len(pic)/2], false, "", true},
		{"h.png", "\x89PNG\r\n\x1a\n\x00\x00", false, "", true},
		{"i.png", "words\n", true, "Show the text", true},
		// Of NoViewer: text, and it does not matter. A viewer wins.
		{"j.DXF", "0\nSECTION\n", false, "", true},
		{"k.svg", `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 9 9"><rect width="9" height="9"/></svg>`, true, "Show the text", false},
	} {
		write(t, dir, map[string]string{x.name: x.data})
		w := open(t, Options{Project: dir, NoViewer: []string{".dxf", ".svg"}})
		page := Viewer{Name: "page", Exts: []string{".md"}, New: func(d Document) (DocumentView, error) { return &picture{d: d, s: d.Shell}, nil }}
		if err := w.s.Register(FileTool(page)); err != nil {
			t.Fatal(err)
		}
		menu := map[string]bool{}
		for _, r := range w.s.panes[FilesID].pane.(*files).list() {
			if r.Label == x.name {
				for _, it := range r.Menu() {
					menu[it.Label] = true
				}
			}
		}
		if menu["Open as text"] != x.menu || !menu[byDefault] || !menu[showLabel()] {
			t.Errorf("%s: the tree's menu has %v", x.name, menu)
		}
		w.s.OpenFile(filepath.Join(dir, x.name))
		w.frame()
		w.frame()
		for _, label := range []string{"Show the text", "Open as text"} {
			if w.named(label) != (label == x.button) {
				t.Errorf("%s: %q is offered: %v", x.name, label, w.named(label))
			}
		}
		if x.fails != (w.named(byDefault) && w.named(showLabel())) {
			t.Errorf("%s: the ways out are offered: %v", x.name, !x.fails)
		}
		for _, it := range w.s.paneMenu(FileID + ":" + x.name) {
			if strings.Contains(strings.ToLower(it.Label), "text") {
				t.Errorf("%s: the tab's menu has %q", x.name, it.Label)
			}
		}
		if x.name == "j.DXF" {
			w.s.OpenLine(filepath.Join(dir, x.name), 1) // whoever asks for it
			w.frame()
			if p := w.document("file:" + x.name); p.text != nil || p.data != nil || !w.named(byDefault) {
				t.Error("its text was read")
			}
		}
	}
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
