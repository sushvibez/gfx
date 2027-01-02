//go:build linux || windows

package mdpane

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui/workbench"
)

func TestMarks(t *testing.T) {
	m := []mark{{1, 0}, {1, 20}, {3, 60}, {4, 70}, {10, 300}}
	for _, x := range []struct{ line, y float64 }{{2, 40}, {3, 60}, {3.5, 65}, {7, 185}, {10, 300}} {
		if y := yOf(m, x.line); y != x.y {
			t.Errorf("line %v is at %v, want %v", x.line, y, x.y)
		}
		if l := lineOf(m, x.y); math.Abs(l-x.line) > 1e-9 {
			t.Errorf("at %v is line %v, want %v", x.y, l, x.line)
		}
	}
	if yOf(m, 50) != 300 || lineOf(m, 900) != 10 || lineOf(m, -3) != 1 {
		t.Error("beyond the ends")
	}
}

// sample is a text whose page is much longer in some places than its lines.
func sample() string {
	var b strings.Builder
	b.WriteString("# A guide\n\n")
	for i := 1; i <= 30; i++ {
		fmt.Fprintf(&b, "## Part %d\n\n%s\n\n- one\n- two\n  - three\n\n", i, strings.Repeat("A long paragraph on one line of the text. ", 12))
		if i%5 == 0 {
			b.WriteString("```go\nfunc main() {\n}\n```\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n")
		}
	}
	b.WriteString("The end.\n")
	return b.String()
}

// TestBeside: page and text scroll together, and the page keeps its place while
// the text is edited.
func TestBeside(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "guide.md")
	if err := os.WriteFile(file, []byte(sample()), 0o666); err != nil {
		t.Fatal(err)
	}
	var p *page
	v := Viewer()
	make := v.New
	v.New = func(d workbench.Document) (workbench.DocumentView, error) {
		x, err := make(d)
		p, _ = x.(*page)
		return x, err
	}
	out := os.Getenv("MDPANE_SHOTS")
	for _, theme := range []string{"dark", "light"} {
		s := workbench.New(workbench.Options{Name: "tests", Project: dir, Theme: theme, Sync: true, Tools: []workbench.Tool{workbench.FileTool(v)}})
		c, err := workbench.NewCapture(s, 1300, 800, 1)
		if err != nil {
			t.Skip("no GPU to draw with: ", err)
		}
		shot := func(name string) {
			if out != "" {
				if err := c.Save(filepath.Join(out, name+"-"+theme+".png")); err != nil {
					t.Error(err)
				}
			}
		}
		send := func(m []app.MouseEvent, k ...app.KeyEvent) {
			t.Helper()
			if err := c.Send(m, k); err != nil {
				t.Fatal(err)
			}
			core.BumpRevision()
			if err := c.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		wheel := func(x, by float32) {
			send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: 400}, {Kind: app.MouseScroll, X: x, Y: 400, ScrollY: by}})
		}
		s.OpenFile(file)
		s.RunCommand("page.both")
		send(nil)
		if p.scroll.ViewH() == 0 || p.scroll.MaxY() < 1000 {
			t.Fatalf("the page is %v of %v", p.scroll.ViewH(), p.scroll.MaxY())
		}

		// The text leads.
		wheel(300, 900)
		mid := p.line
		if mid < 20 || p.scroll.Y < 300 {
			t.Errorf("after the text was scrolled the page is at line %v, %v", mid, p.scroll.Y)
		}
		if l := lineOf(p.marks, float64(p.scroll.Y+p.scroll.ViewH()*p.scroll.Y/p.scroll.MaxY())); math.Abs(l-mid) > 1 {
			t.Errorf("it shows line %v, and should %v", l, mid)
		}
		shot("beside")
		wheel(300, 1e6)
		if p.scroll.Y < p.scroll.MaxY()-1 {
			t.Errorf("the end of the text is %v of %v on the page", p.scroll.Y, p.scroll.MaxY())
		}

		// The page leads, and stays where it was scrolled to.
		wheel(900, -1500)
		y := p.scroll.Y
		send(nil)
		if p.scroll.Y != y || y > p.scroll.MaxY()-1400 {
			t.Errorf("the page went from %v to %v", y, p.scroll.Y)
		}
		wheel(900, -1e6)
		if p.scroll.Y != 0 || p.line != 1 {
			t.Errorf("at the top it is at %v, line %v", p.scroll.Y, p.line)
		}

		// An edit: the page has it, without leaving its place.
		wheel(300, 900)
		y = p.scroll.Y
		pics := p.images
		send([]app.MouseEvent{{Kind: app.MouseMove, X: 300, Y: 400}, {Kind: app.MouseDown, Button: 1, X: 300, Y: 400}})
		send([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: 300, Y: 400}})
		send(nil, app.KeyEvent{Down: true, Rune: 'Q'})
		if !strings.Contains(p.src, "Q") || p.images != pics {
			t.Error("the page does not have the letter, or its pictures were read again")
		}
		if d := math.Abs(float64(p.scroll.Y - y)); d > 40 {
			t.Errorf("a letter moved the page by %v", d)
		}
		shot("typed")

		// It is laid out for another width in the same place.
		line := p.line
		s.RunCommand("page.show")
		send(nil)
		if math.Abs(p.line-line) > 0.01 {
			t.Errorf("by itself the page is at %v, before at %v", p.line, line)
		}
		shot("page")
		c.Close()

		n := workbench.New(workbench.Options{Name: "tests", Project: dir, Theme: theme, Sync: true, Tools: []workbench.Tool{workbench.FileTool(v)}})
		if c, err = workbench.NewCapture(n, 560, 760, 1); err != nil {
			t.Fatal(err)
		}
		n.OpenFile(file)
		n.RunCommand("page.both")
		send(nil)
		shot("narrow")
		c.Close()
	}
}

