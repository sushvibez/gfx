//go:build linux || windows

package workbench

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// partView is a viewer's view that takes the pointer itself.
type partView struct {
	data  string
	mouse int
	moves bool
}

func (p *partView) View() ui.Element                        { return ui.Div() }
func (p *partView) HandleKey(app.KeyEvent) bool             { return false }
func (p *partView) Update(b []byte) error                   { p.data = string(b); return nil }
func (p *partView) Close() error                            { return nil }
func (p *partView) Frame(_ float32, mouse []app.MouseEvent) { p.mouse += len(mouse) }
func (p *partView) Animating() bool                         { return p.moves }

// TestOwnViewer: a file that only a viewer can show is never text, whatever
// becomes of it, and the viewer gets the pointer.
func TestOwnViewer(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.part": "good\n", "b.part": "bad\n", "c.part": strings.Repeat("x", 200)})
	pages := map[string]*partView{}
	w := open(t, Options{Project: dir, NoViewer: []string{".part"}})
	tool := FileTool(Viewer{Name: "part", Exts: []string{".part"}, Own: true, Limit: 100, Scene3D: true, New: func(d Document) (DocumentView, error) {
		if string(d.Data) == "bad\n" {
			return nil, errors.New("It is broken.")
		}
		p := &partView{data: string(d.Data)}
		pages[filepath.Base(d.Path)] = p
		return p, nil
	}})
	if !tool.Scene3D {
		t.Error("the tool does not draw in 3D")
	}
	if err := w.s.Register(tool); err != nil {
		t.Fatal(err)
	}
	for _, r := range w.s.panes[FilesID].pane.(*files).list() {
		if strings.HasSuffix(r.Label, ".part") {
			for _, it := range r.Menu() {
				if it.Label == "Open as text" {
					t.Errorf("the tree offers the text of %s", r.Label)
				}
			}
		}
	}
	if got := w.s.withText(); got != "!*.part " {
		t.Errorf("a search leaves out %q", got)
	}

	w.s.OpenFile(filepath.Join(dir, "a.part"))
	w.frame()
	a := w.document("file:a.part")
	p := pages["a.part"]
	if p == nil || p.data != "good\n" || a.data != nil || a.doc != nil || w.named("Show the text") {
		t.Fatalf("a.part: %+v, the pane keeps %d bytes", p, len(a.data))
	}
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: 700, Y: 400}})
	if p.mouse == 0 {
		t.Error("the viewer gets no pointer")
	}
	if a.Animating() {
		t.Error("it moves")
	}
	if p.moves = true; !a.Animating() {
		t.Error("the viewer moves, and the pane does not")
	}
	write(t, dir, map[string]string{"a.part": "better\n"})
	w.s.Refresh()
	w.frame()
	if p.data != "better\n" || a.data != nil {
		t.Errorf("after a change: %q, %d bytes are kept", p.data, len(a.data))
	}

	// A broken file has no text to show, and is tried again when it changes.
	w.s.OpenFile(filepath.Join(dir, "b.part"))
	w.frame()
	w.frame()
	b := w.document("file:b.part")
	if b.pageE != "It is broken." || w.named("Show the text") || w.named("Open as text") || !w.named(showLabel()) {
		t.Errorf("b.part: %q", b.pageE)
	}
	write(t, dir, map[string]string{"b.part": "mended\n"})
	w.s.Refresh()
	w.frame()
	w.frame()
	if b.pageE != "" || pages["b.part"] == nil || pages["b.part"].data != "mended\n" {
		t.Errorf("a mended file is not shown: %q", b.pageE)
	}

	w.s.OpenFile(filepath.Join(dir, "c.part"))
	w.frame()
	if c := w.document("file:c.part"); !strings.HasPrefix(c.err, "It is too large to be shown here: ") || c.data != nil {
		t.Errorf("c.part: %q", c.err)
	}
}
