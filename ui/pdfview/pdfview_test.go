//go:build linux || windows

package pdfview

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render/pdf"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

func TestMain(m *testing.M) {
	release := workbench.ShareCaptures()
	code := m.Run()
	release()
	os.Exit(code)
}

// sheets is a PDF with one page for each content, of 300 by 400 points. /F is
// Helvetica, /U a font whose 7 nobody can tell, /I a picture of a kind that
// can't be read.
func sheets(contents ...string) []byte {
	n := len(contents)
	objs := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	kids := ""
	for i, c := range contents {
		kids += fmt.Sprintf("%d 0 R ", 3+2*i)
		objs = append(objs, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 400] /Contents %d 0 R /Resources << /Font << /F %d 0 R /U %d 0 R >> /XObject << /I %d 0 R >> >> >>", 4+2*i, 3+2*n, 4+2*n, 5+2*n),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(c), c))
	}
	objs[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, n)
	objs = append(objs, "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Odd /FirstChar 55 /LastChar 55 /Widths [600] /FontDescriptor << /Type /FontDescriptor /Flags 4 >> /Encoding << /Differences [55 /g17] >> >>",
		"<< /Type /XObject /Subtype /Image /Width 10 /Height 10 /BitsPerComponent 1 /ColorSpace /DeviceGray /Filter /JBIG2Decode /Length 3 >>\nstream\nabc\nendstream")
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

func line(s string) string { return "BT /F 20 Tf 30 340 Td (" + s + ") Tj ET" }

func numbered(n int) (out []string) {
	for i := range n {
		out = append(out, line(fmt.Sprintf("Page %d says word%d", i+1, i%3)))
	}
	return out
}

type window struct {
	t    *testing.T
	s    *workbench.Workbench
	c    *workbench.Capture
	v    *view
	file string
}

func open(t *testing.T, theme string, data []byte) *window {
	t.Helper()
	w := opened(t, theme, data, true)
	w.settle()
	return w
}

// opened has the work done at once, or in the background as in a real window.
func opened(t *testing.T, theme string, data []byte, sync bool) *window {
	t.Helper()
	dir := t.TempDir()
	w := &window{t: t, file: filepath.Join(dir, "sheet.pdf")}
	if err := os.WriteFile(w.file, data, 0o644); err != nil {
		t.Fatal(err)
	}
	viewer := Viewer()
	make := viewer.New
	viewer.New = func(d workbench.Document) (workbench.DocumentView, error) {
		x, err := make(d)
		w.v = x.(*view)
		return x, err
	}
	w.s = workbench.New(workbench.Options{Name: "tests", Project: dir, Theme: theme, Sync: sync, Tools: []workbench.Tool{workbench.FilesTool(), workbench.FileTool(viewer)}})
	c, err := workbench.NewCapture(w.s, 1200, 800, 1)
	if err != nil {
		t.Skip("no GPU to draw with: ", err)
	}
	w.c = c
	t.Cleanup(func() {
		if err := c.Close(); err != nil {
			t.Error(err)
		}
	})
	w.s.OpenFile(w.file)
	return w
}

// TestInTheBackground: work that is no longer wanted is dropped, one thing
// goes on at a time, and it comes to rest.
func TestInTheBackground(t *testing.T) {
	// Enough to be at work when the next frame comes.
	busy := line("Slow") + strings.Repeat(" 0 0 m 300 400 l 10 390 l 290 5 l 0.5 g f*", 80)
	w := opened(t, "dark", sheets(append(numbered(60), busy, busy, busy)...), false)
	wait := func(what string, ok func() bool) {
		t.Helper()
		for until := time.Now().Add(40 * time.Second); !ok(); time.Sleep(time.Millisecond) {
			if time.Now().After(until) {
				t.Fatal("not in time: " + what)
			}
			w.send(nil)
		}
	}
	rest := func() bool {
		_, more := w.v.next()
		return !more && !w.v.busy
	}
	wait("the file", func() bool { return w.v != nil && w.v.book != nil && w.v.last > 0 })
	v := w.v
	for i := range 80 { // over all pages, while they are being drawn
		v.goTo(i)
		w.send(nil)
	}
	v.goTo(61)
	for i := range 20 {
		v.zoomBy(1 + 0.05*float64(i%3))
		w.send(nil)
	}
	wait("rest", rest)
	if _, part := v.needs(v.current()); !part.Empty() || len(drawn(v)) == 0 {
		t.Errorf("not drawn: %v", part)
	}
	// Read anew and closed in the middle of it.
	v.LetGo()
	w.send(nil)
	if err := v.Update(sheets(append(numbered(2), busy)...)); err != nil {
		t.Fatal(err)
	}
	wait("the new file", func() bool { return len(v.pages) == 3 && rest() })
	v.zoomBy(1.3)
	w.send(nil)
	w.s.ClosePane(workbench.FileID + ":sheet.pdf")
	for range 50 {
		w.send(nil)
		time.Sleep(time.Millisecond)
	}
	if v.book != nil || v.busy || len(v.pages) != 0 {
		t.Error("it goes on after it is closed")
	}
}

func (w *window) send(mouse []app.MouseEvent, ks ...app.KeyEvent) {
	w.t.Helper()
	if err := w.c.Send(mouse, ks); err != nil {
		w.t.Fatal(err)
	}
}

// settle draws until there is nothing left to do.
func (w *window) settle() {
	w.t.Helper()
	for range 400 {
		w.send(nil)
		if w.v == nil || w.v.book == nil {
			return
		}
		if _, more := w.v.next(); !more && !w.v.busy {
			w.send(nil)
			return
		}
	}
	w.t.Fatal("it never comes to rest")
}

func (w *window) key(k app.KeyEvent) {
	w.t.Helper()
	k.Down = true
	w.send(nil, k)
	w.settle()
}

func (w *window) write(s string) {
	w.t.Helper()
	for _, r := range s {
		w.send(nil, app.KeyEvent{Down: true, Rune: r})
	}
	w.settle()
}

func (w *window) node(name string) *ui.AccessNode {
	var hit *ui.AccessNode
	var visit func(n *ui.AccessNode)
	visit = func(n *ui.AccessNode) {
		if n == nil {
			return
		}
		if hit == nil && n.Name == name {
			hit = n
		}
		for _, c := range n.Children {
			visit(c)
		}
	}
	visit(w.c.UI().AccessTree())
	return hit
}

func (w *window) shows(name string) {
	w.t.Helper()
	if w.node(name) == nil {
		w.t.Errorf("%q does not show", name)
	}
}

func (w *window) press(name string) {
	w.t.Helper()
	n := w.node(name)
	if n == nil {
		w.t.Fatalf("nothing on screen is called %q", name)
	}
	w.click(n.Bounds.X+n.Bounds.W/2, n.Bounds.Y+n.Bounds.H/2)
	w.settle()
}

func (w *window) click(x, y float32) {
	w.t.Helper()
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
	w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: x, Y: y}})
	w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: x, Y: y}})
}

// at is where a place of a page shows, in points from its upper left corner.
func (w *window) at(page int, x, y float64) (float32, float32) {
	v := w.v
	p := &v.pages[page]
	return v.rect.X + float32(v.left(page, v.last)+x*v.last-v.x), v.rect.Y + float32(p.top+p.strip()+y*v.last-v.y)
}

// save keeps a picture if PDF_SHOTS is a folder.
func (w *window) save(name string) {
	w.t.Helper()
	if out := os.Getenv("PDF_SHOTS"); out != "" {
		if err := w.c.Save(filepath.Join(out, name+".png")); err != nil {
			w.t.Fatal(err)
		}
	}
}

func (w *window) copied() string {
	in := ui.NewInput("").Multiline()
	if paste := in.EditAction(ui.EditPaste); paste != nil {
		paste()
	}
	return in.Text.Get()
}

func drawn(v *view) (out []int) {
	for i := range v.pages {
		if len(v.pages[i].pics) > 0 {
			out = append(out, i)
		}
	}
	return out
}

// TestPages: only what is looked at is drawn, sizes and pages change as asked
// and what was looked at stays.
func TestPages(t *testing.T) {
	w := open(t, "dark", sheets(numbered(300)...))
	v := w.v
	w.save("pages")
	if got := drawn(v); len(got) == 0 || got[0] != 0 || len(got) > 2 {
		t.Fatalf("drawn at first: %v", got)
	}
	w.shows("Page 1 of 300. A font is not in the file. Another one stands in for it, so letters can look different")
	if v.scale() <= 1 {
		t.Errorf("it does not fit the width: %v", v.scale())
	}
	v.goTo(200)
	w.settle()
	if v.current() != 200 || len(drawn(v)) > 6 {
		t.Errorf("page %d, drawn %v", v.current()+1, drawn(v))
	}
	w.press("Fit the page")
	if p := &v.pages[200]; p.h*v.last > float64(v.h) || v.fit != fitPage {
		t.Errorf("the page does not fit: %v of %v", p.h*v.last, v.h)
	}
	if v.current() != 200 {
		t.Errorf("fitting the page goes to %d", v.current()+1)
	}
	was := v.spotAt(300, 200)
	v.zoomTo(3, 300, 200)
	w.settle()
	if now := v.spotAt(300, 200); now.page != was.page || abs(now.x-was.x) > 0.01 || abs(now.y-was.y) > 0.01 {
		t.Errorf("zooming moves the page under the pointer: %+v to %+v", was, now)
	}
	w.key(app.KeyEvent{Key: app.KeyEnd})
	if v.current() != 299 {
		t.Errorf("End goes to %d", v.current()+1)
	}
	w.key(app.KeyEvent{Rune: 'g', Ctrl: true})
	w.write("12")
	w.key(app.KeyEvent{Key: app.KeyEnter})
	if v.current() != 11 || v.num.HasFocus() {
		t.Errorf("asked for 12, and it is %d", v.current()+1)
	}

	// Scrolling through all of it keeps the memory bounded.
	v.zoomTo(1.5, 0, 0)
	for i := range v.pages {
		v.goTo(i)
		w.settle()
		sum, has := 0, 0
		for n := range v.pages {
			for _, c := range v.pages[n].pics {
				sum += c.bytes()
			}
			if v.pages[n].has {
				has++
			}
		}
		if sum > keepPics+20<<20 || has > keepRead+3 {
			t.Fatalf("at page %d: %d MB of pictures, %d pages of text", i+1, sum>>20, has)
		}
	}

	// Given back, and drawn again.
	v.LetGo()
	if len(drawn(v)) != 0 {
		t.Error("LetGo keeps pictures")
	}
	if err := v.MakeAgain(); err != nil {
		t.Fatal(err)
	}
	w.settle()
	if len(drawn(v)) == 0 {
		t.Error("nothing is drawn after it")
	}
}

func abs(x float64) float64 { return max(x, -x) }

// TestSharp: however large, what shows is drawn at that size, and only that.
func TestSharp(t *testing.T) {
	w := open(t, "light", sheets(line("Small")))
	v := w.v
	for _, z := range []float64{0.1, 1, 8, 32} {
		v.zoomTo(z, 100, 100)
		w.settle()
		scale, part := v.needs(0)
		if !part.Empty() {
			t.Errorf("at %v it is not drawn", z)
		}
		for _, c := range v.pages[0].pics {
			if c.scale == scale && c.part.Dx()*c.part.Dy() > maxPic {
				t.Errorf("at %v it draws %v", z, c.part)
			}
		}
	}
}

func TestSelectAndCopy(t *testing.T) {
	w := open(t, "light", sheets("BT /F 20 Tf 30 340 Td (first line) Tj 0 -30 Td (1.27 mm) Tj ET", line("other page"), "BT /U 20 Tf 30 340 Td (7) Tj ET"))
	v := w.v
	v.setFit(fitPage)
	w.settle()
	drag := func(p0 int, x0, y0 float64, p1 int, x1, y1 float64) {
		t.Helper()
		a, b := w.at(p0, x0, y0)
		c, d := w.at(p1, x1, y1)
		w.send([]app.MouseEvent{{Kind: app.MouseMove, X: a, Y: b}})
		w.send([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: a, Y: b}})
		w.send([]app.MouseEvent{{Kind: app.MouseMove, X: c, Y: d}})
		w.send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: c, Y: d}})
	}
	drag(0, 28, 57, 0, 200, 87)
	w.save("select")
	w.key(app.KeyEvent{Rune: 'c', Ctrl: true})
	if got := w.copied(); got != "first line\n1.27 mm" {
		t.Errorf("copied %q", got)
	}
	drag(0, 200, 87, 0, 28, 87) // backwards
	w.key(app.KeyEvent{Rune: 'c', Ctrl: true})
	if got := w.copied(); got != "1.27 mm" {
		t.Errorf("copied %q", got)
	}
	if got := v.Selection(); got != "Page 1\n1.27 mm" {
		t.Errorf("for a note: %q", got)
	}
	x, y := w.at(0, 40, 57)
	for range 2 {
		w.click(x, y)
	}
	w.key(app.KeyEvent{Rune: 'c', Ctrl: true})
	if got := w.copied(); got != "first" {
		t.Errorf("a double click takes %q", got)
	}

	// All of it, also what is out of sight. What nobody can tell is marked,
	// and said.
	w.key(app.KeyEvent{Rune: 'a', Ctrl: true})
	w.key(app.KeyEvent{Rune: 'c', Ctrl: true})
	if got := w.copied(); got != "first line\n1.27 mm\nother page\n"+pdf.Unknown {
		t.Errorf("copied %q", got)
	}
	w.shows("Copied. The file does not say what 1 character is; " + pdf.Unknown + " stands for it.")
	w.key(app.KeyEvent{Key: app.KeyEscape})
	if v.hasSel() || v.EditAction(ui.EditCopy) != nil {
		t.Error("Esc leaves the selection")
	}
}

func TestFind(t *testing.T) {
	pages := append(numbered(9), "", "BT /U 20 Tf 30 340 Td (7) Tj ET")
	w := open(t, "dark", sheets(pages...))
	v := w.v
	w.key(app.KeyEvent{Rune: 'f', Ctrl: true})
	w.write("WORD1")
	if !v.has1 || v.now.page != 1 || v.current() != 1 {
		t.Fatalf("it is at %+v, page %d", v.now, v.current()+1)
	}
	w.shows("1 of 3")
	w.shows("1 page has no text, 1 page has characters that can't be told")
	w.save("find")
	for _, c := range []struct {
		key  app.KeyEvent
		page int
		says string
	}{
		{app.KeyEvent{Key: app.KeyEnter}, 4, "2 of 3"},
		{app.KeyEvent{Key: app.KeyF3}, 7, "3 of 3"},
		{app.KeyEvent{Key: app.KeyF3}, 1, "1 of 3"}, // around
		{app.KeyEvent{Key: app.KeyF3, Shift: true}, 7, "3 of 3"},
	} {
		w.key(c.key)
		if v.now.page != c.page {
			t.Errorf("at page %d, not %d", v.now.page+1, c.page+1)
		}
		w.shows(c.says)
		if y := v.pages[c.page].top + v.pages[c.page].strip(); v.y > y+80*v.last || v.y+float64(v.h) < y {
			t.Errorf("the match on page %d is out of sight", c.page+1)
		}
	}
	w.write("x") // word1x
	w.shows("Not found")
	w.key(app.KeyEvent{Key: app.KeyEscape})
	if v.open || v.q.HasFocus() {
		t.Error("Esc leaves it open")
	}
	w.key(app.KeyEvent{Key: app.KeyHome})
	if v.current() != 0 {
		t.Error("the keys do not reach the pages after it")
	}
}

// TestFindUnseen: text that the page does not show is found, and that it can
// be another one than what shows is said, also when nothing is found.
func TestFindUnseen(t *testing.T) {
	w := open(t, "light", sheets(line("Sheet 16"), "BT /F 20 Tf 3 Tr 30 340 Td (Sheet 10) Tj ET"))
	w.key(app.KeyEvent{Rune: 'f', Ctrl: true})
	w.write("10")
	w.shows("1 of 1")
	w.shows("1 page has text that can differ from what is seen")
	w.save("find-unseen")
	w.write("7")
	w.shows("Not found")
	w.shows("1 page has text that can differ from what is seen")
}

// TestSaid: what is not as it should be is said at the page.
func TestSaid(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		w := open(t, theme, sheets("300 0 0 400 0 0 cm /I Do", line("Fine")+" q 40 0 0 40 30 200 cm /I Do Q"))
		w.save("scan-" + theme)
		w.shows("Page 1 of 2. This page is a scan that can't be shown here")
		if v := w.v; v.y != 0 || len(v.pages[0].lines) != 1 {
			t.Errorf("the note is not in view: %v, %q", v.y, v.pages[0].lines)
		}
		w.shows("Open in another program")
		w.v.goTo(1)
		w.settle()
		w.save("note-" + theme)
		if got := w.v.pages[1].notes; len(got) != 2 {
			t.Errorf("page 2 says %q", got)
		}
	}
}

func TestRefused(t *testing.T) {
	for name, data := range map[string][]byte{"It is not a PDF file, or its beginning is damaged.": []byte("nothing"),
		"It is damaged: no pages can be found in it.": []byte("%PDF-1.7\n1 0 obj << /Type /Catalog >> endobj")} {
		w := open(t, "dark", data)
		w.shows("The PDF can't be shown.")
		w.shows(name)
		w.shows("Open in another program")
	}
	if got := why(pdf.ErrPassword); !strings.Contains(got, "password") {
		t.Error(got)
	}
}

// TestReadAgain: the file was written anew. The page stays, and a file that is
// broken for a moment empties nothing.
func TestReadAgain(t *testing.T) {
	w := open(t, "dark", sheets(numbered(20)...))
	v := w.v
	v.goTo(9)
	w.settle()
	if err := v.Update([]byte("%PDF-1.7 half")); err != nil {
		t.Fatal(err)
	}
	w.settle()
	if len(v.pages) != 20 || v.current() != 9 || v.err == "" {
		t.Errorf("half a file: %d pages, at %d, says %q", len(v.pages), v.current()+1, v.err)
	}
	if err := v.Update(sheets(numbered(30)...)); err != nil {
		t.Fatal(err)
	}
	w.settle()
	if len(v.pages) != 30 || v.current() != 9 || v.err != "" {
		t.Errorf("after that: %d pages, at %d, says %q", len(v.pages), v.current()+1, v.err)
	}
	if err := v.Update(sheets(numbered(3)...)); err != nil {
		t.Fatal(err)
	}
	w.settle()
	if len(v.pages) != 3 || v.current() != 2 || len(drawn(v)) == 0 {
		t.Errorf("shorter: %d pages, at %d", len(v.pages), v.current()+1)
	}
}
