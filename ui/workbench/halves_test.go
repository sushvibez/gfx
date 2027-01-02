//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// pageView is a page that stands beside its text.
type pageView struct {
	data    string
	follows int
	updates int
	line    float64
	caret   int
	moved   bool
	keys    string
}

func (p *pageView) View() ui.Element {
	return ui.Div().Grow().CrossFill().Role(ui.RoleGroup, "the page").Children()
}
func (p *pageView) HandleKey(ev app.KeyEvent) bool {
	if ev.Down && ev.Rune == 'p' {
		p.keys += "p"
		return true
	}
	return false
}
func (p *pageView) Update(b []byte) error { p.data, p.updates = string(b), p.updates+1; return nil }
func (p *pageView) Follow(b []byte) error { p.data, p.follows = string(b), p.follows+1; return nil }
func (p *pageView) Close() error          { return nil }
func (p *pageView) Place() (float64, bool) {
	m := p.moved
	p.moved = false
	return max(p.line, 1), m
}
func (p *pageView) ShowPlace(line float64, caret int) { p.line, p.caret = line, caret }

func pageViewer(made *[]*pageView) Viewer {
	return Viewer{Name: "page", Exts: []string{".md"}, Beside: true, New: func(d Document) (DocumentView, error) {
		p := &pageView{data: string(d.Data)}
		*made = append(*made, p)
		return p, nil
	}}
}

// TestPageAndText: a file with a page shows as that, as its text or both, by the
// buttons and the key, and other files and the next start do as the last choice.
func TestPageAndText(t *testing.T) {
	dir, conf := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{"a.md": strings.Repeat("line\n", 400), "b.md": "b", "c.txt": "c"})
	var made []*pageView
	w := open(t, Options{Project: dir, ConfigDir: conf})
	if err := w.s.Register(FileTool(pageViewer(&made))); err != nil {
		t.Fatal(err)
	}
	show := func(name string) *filePane {
		t.Helper()
		w.s.OpenFile(filepath.Join(dir, name))
		w.frame()
		return w.document("file:" + name)
	}
	f := show("a.md")
	if f.mode != asPage || len(f.Actions()) != 3 || !f.Actions()[0].On {
		t.Fatalf("it begins as %v with %d buttons", f.mode, len(f.Actions()))
	}
	w.key('m', 0, "cs")
	if f.mode != asBoth || !f.Actions()[1].On {
		t.Fatalf("the key shows %v", f.mode)
	}
	if b := f.pageBox.Rect(); b.W < 200 || b.H < 200 {
		t.Errorf("the page's half is %v", b)
	}

	// Typing goes into the text, and the page follows with the line in sight.
	p := made[0]
	w.typed("xyz")
	if !strings.HasPrefix(p.data, "xyzline") || p.follows != 3 || p.updates != 0 || p.caret != 1 {
		t.Errorf("the page has %.10q after %d and %d, the cursor's line is %d", p.data, p.follows, p.updates, p.caret)
	}
	if !f.doc.Dirty() {
		t.Error("typing leaves nothing to save")
	}

	// Keys go to the half that was pressed on; what only the text has goes there.
	r := f.pageBox.Rect()
	w.click(r.X+r.W/2, r.Y+r.H/2)
	w.typed("p")
	if p.keys != "p" || strings.Contains(p.data, "pxyz") {
		t.Errorf("the page got %q", p.keys)
	}
	w.key('z', 0, "c")
	if f.onPage || f.doc.Dirty() {
		t.Errorf("Undo on the page: dirty %v", f.doc.Dirty())
	}

	// The divider, and what is remembered.
	w.drag(r.X-3, r.Y+200, r.X-103, r.Y+200, true)
	w.frame()
	if got := f.pageBox.Rect(); got.X > r.X-95 || got.X < r.X-110 {
		t.Errorf("the page begins at %v, before at %v", got.X, r.X)
	}
	if g := show("b.md"); g.mode != asBoth {
		t.Errorf("the next one shows as %v", g.mode)
	}
	if g := show("c.txt"); g.mode != asText || g.Actions() != nil {
		t.Errorf("one without a page shows as %v", g.mode)
	}
	if w.s.commands["page.both"].Enabled() {
		t.Error("a text without a page can be split")
	}
	again := open(t, Options{Project: t.TempDir(), ConfigDir: conf})
	if b := again.s.beside; b.mode() != asBoth || b.part() > 0.45 {
		t.Errorf("after a start it is %+v", b)
	}
	if b := (beside{Show: "?", Part: 7}); b.mode() != asPage || b.part() != 0.5 {
		t.Error("a damaged setting counts")
	}

	// The key goes back to what showed before.
	show("a.md")
	w.key('m', 0, "cs")
	if f.mode != asPage || w.s.beside.mode() != asPage {
		t.Errorf("back to %v", f.mode)
	}
	w.s.OpenLine(f.path, 3) // not the user's choice of how files show
	if f.mode != asText || w.s.beside.mode() != asPage {
		t.Errorf("a line shows as %v, files as %v", f.mode, w.s.beside.mode())
	}
}

// TestPageWaits: the page follows after a pause, one of a long text when it is
// saved.
func TestPageWaits(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": "a\n", "long.md": strings.Repeat("a line of text\n", followMax/15+10)})
	var made []*pageView
	w := open(t, Options{Project: dir})
	if err := w.s.Register(FileTool(pageViewer(&made))); err != nil {
		t.Fatal(err)
	}
	open := func(name string) (*filePane, *pageView) {
		w.s.OpenFile(filepath.Join(dir, name))
		w.frame()
		f := w.document("file:" + name)
		f.choose(asBoth)
		w.frame()
		return f, made[len(made)-1]
	}
	f, p := open("a.md")
	w.s.opts.Sync = false
	w.typed("x")
	w.frame()
	if p.follows != 0 {
		t.Error("the page follows each letter")
	}
	f.due = time.Now()
	w.frame()
	if p.follows != 1 || p.data != "xa\n" {
		t.Errorf("after the pause it has %q", p.data)
	}
	w.s.opts.Sync = true
	f, p = open("long.md")
	w.s.opts.Sync = false
	w.typed("x")
	f.due = time.Now().Add(-time.Hour)
	w.frame()
	if p.follows != 0 || !w.named("This text is long. The page follows when you save.") {
		t.Error("the page of a long text follows, or nothing says that it waits")
	}
	w.s.opts.Sync = true
	w.s.RunCommand("file.save")
	w.frame()
	if b, _ := os.ReadFile(f.path); p.follows != 1 || !strings.HasPrefix(p.data, "xa line") || string(b) != p.data {
		t.Errorf("after saving it followed %d times", p.follows)
	}
}

// TestHalvesNarrow: in a narrow tab the page is below the text.
func TestHalvesNarrow(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": "a\n"})
	var made []*pageView
	w := open(t, Options{Project: dir})
	if err := w.s.Register(FileTool(pageViewer(&made))); err != nil {
		t.Fatal(err)
	}
	w.s.OpenFile(filepath.Join(dir, "a.md"))
	f := w.document("file:a.md")
	f.choose(asBoth)
	w.s.w, w.s.h = 480, 600
	w.frame()
	w.frame()
	if r := f.pageBox.Rect(); r.W < 100 || r.H < 100 || r.Y < 150 {
		t.Errorf("the page is at %v", r)
	}
}

// TestHalvesTogether: each half leads the other, and is not sent back by it.
func TestHalvesTogether(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": strings.Repeat("line\n", 400)})
	var made []*pageView
	s := New(withTools(Options{Project: dir, Sync: true}))
	if err := s.Register(FileTool(pageViewer(&made))); err != nil {
		t.Fatal(err)
	}
	c, err := NewCapture(s, 1200, 800, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	defer c.Close()
	frame := func() {
		t.Helper()
		s.Redraw()
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	s.OpenAt(filepath.Join(dir, "a.md"), 200, 0)
	f := s.panes["file:a.md"].pane.(*filePane)
	f.choose(asBoth)
	frame()
	p := made[0]
	if at := f.text.Place(); at < 190 || at > 210 || p.line != at {
		t.Fatalf("opened at line 200 the text is at %v, the page at %v", at, p.line)
	}
	f.text.GoTo(300)
	frame()
	if at := f.text.Place(); at < 280 || at > 310 || p.line != at {
		t.Errorf("the page is at %v, the text at %v", p.line, at)
	}
	p.line, p.moved = 120.5, true
	frame()
	if at := f.text.Place(); at < 120 || at > 121 || p.line != 120.5 {
		t.Errorf("the page is at %v, the text at %v", p.line, at)
	}
	p.line, p.moved = 1000, true
	frame()
	if at := f.text.Place(); at != 402 {
		t.Errorf("at the end the text is at %v", at)
	}
	// From the page alone to both: the text comes to it.
	f.choose(asPage)
	p.line = 77
	frame()
	f.choose(asBoth)
	frame()
	if at := f.text.Place(); at < 76.5 || at > 77.5 || p.line != 77 {
		t.Errorf("the page is at %v, the text at %v", p.line, at)
	}
}
