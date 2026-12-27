package results

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/search"
	"github.com/sushvibez/gfx/ui"
)

func file(path string, lines ...string) search.File {
	f := search.File{Path: path}
	for i, s := range lines {
		at := strings.Index(s, "x")
		f.Matches = append(f.Matches, search.Match{From: i * 100, Line: i + 1, Column: at + 1, Text: s, Mark: [2]int{at, at + 1}, New: "new"})
	}
	return f
}

type probe struct {
	v      *View
	opened []string
	copied string
}

func list() *probe {
	p := &probe{}
	p.v = New(Options{Copy: func(s string) { p.copied = s }, Open: func(path string, m search.Match) {
		p.opened = append(p.opened, fmt.Sprintf("%s:%d", path, m.Line))
	}})
	p.v.Add(file("a/b.go", "one x", "x two"))
	p.v.Add(file("c.go", "x"))
	return p
}

func (p *probe) press(keys ...app.KeyEvent) {
	for _, k := range keys {
		k.Down = true
		p.v.HandleKey(k)
	}
}

func key(k app.Key) app.KeyEvent { return app.KeyEvent{Key: k} }

func TestKeys(t *testing.T) {
	p := list()
	v := p.v
	down, enter := key(app.KeyDown), key(app.KeyEnter)
	p.press(down, down, down, enter, down, down, enter)
	if got := fmt.Sprint(p.opened); got != "[a/b.go:2 c.go:1]" {
		t.Errorf("opened %s", got)
	}
	p.press(key(app.KeyHome), key(app.KeyLeft))
	if len(v.rows) != 3 || v.at != (row{0, -1}) {
		t.Errorf("folded: %v at %v", v.rows, v.at)
	}
	p.press(down)
	if v.at != (row{1, -1}) {
		t.Errorf("down over a folded file: %v", v.at)
	}
	// Next goes into the folded one, and round.
	p.opened = nil
	v.Next(-1)
	v.Next(1)
	v.Next(1)
	v.Next(-1)
	if got := fmt.Sprint(p.opened); got != "[a/b.go:2 c.go:1 a/b.go:1 c.go:1]" || len(v.rows) != 5 {
		t.Errorf("next: %s", got)
	}
	p.press(key(app.KeyLeft), key(app.KeyLeft), key(app.KeyRight), key(app.KeyRight))
	if v.at != (row{1, 0}) {
		t.Errorf("left and right: %v", v.at)
	}
	copyKey := app.KeyEvent{Rune: 'c', Ctrl: true}
	if p.press(copyKey); p.copied != "c.go:1:1: x" {
		t.Errorf("copied %q", p.copied)
	}
	p.press(key(app.KeyHome), copyKey)
	if want := "a/b.go:1:5: one x\na/b.go:2:1: x two\n"; p.copied != want {
		t.Errorf("copied %q", p.copied)
	}
	copyKey.Shift = true
	if p.press(copyKey); strings.Count(p.copied, "\n") != 3 {
		t.Errorf("copied %q", p.copied)
	}
	v.Clear()
	v.Next(1)
	if p.press(down, enter); v.HandleKey(app.KeyEvent{Down: true, Key: app.KeyDown}) {
		t.Error("an empty list takes keys")
	}
}

func TestChoose(t *testing.T) {
	p := list()
	v := p.v
	space := app.KeyEvent{Rune: ' '}
	if p.press(key(app.KeyDown), space); v.Chosen() != 3 {
		t.Error("Space leaves out a match of a search")
	}
	v.Replacing = true
	p.press(key(app.KeyDown), space)
	if v.Chosen() != 2 || !v.Files()[0].Matches[0].Skip || v.on(row{0, -1}) != 1 {
		t.Errorf("one left out: %d", v.Chosen())
	}
	p.press(key(app.KeyHome), space)
	if v.Chosen() != 3 {
		t.Errorf("all of the file: %d", v.Chosen())
	}
	if p.press(space); v.Chosen() != 1 || v.on(row{0, -1}) != 0 {
		t.Errorf("none of the file: %d", v.Chosen())
	}
}

// TestPointer clicks in a laid out list, which has no window.
func TestPointer(t *testing.T) {
	p := list()
	v := p.v
	v.Replacing = true
	u := ui.New(nil, nil, func() ui.Element { return ui.Div().Col().Grow().CrossFill().Children(v.View()) })
	show := func() { u.Layout(400, 300); u.Layout(400, 300) }
	show()
	h := v.rowH()
	u.Click(200, 1.5*h)
	if fmt.Sprint(p.opened) != "[a/b.go:1]" {
		t.Errorf("opened %v", p.opened)
	}
	show()
	u.Click(side+arrowW+6, 2.5*h) // the box of the second match
	if v.Chosen() != 2 || len(p.opened) != 1 {
		t.Errorf("%d chosen, opened %v", v.Chosen(), p.opened)
	}
	show()
	u.Click(200, 0.5*h)
	if !v.closed[0] {
		t.Error("a click on a file does not fold it")
	}
	show()
	got := u.AccessTree().String()
	for _, want := range []string{`tree "Results"`, `treeitem "a/b.go"`, "collapsed", `treeitem "Line 1: x"`} {
		if !strings.Contains(got, want) {
			t.Errorf("a screen reader lacks %q:\n%s", want, got)
		}
	}
}
