package codeview

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

func TestText(t *testing.T) {
	long := strings.Repeat("é", MaxRow+1) // two bytes each
	x := NewText("a.txt", []byte("one\r\n\n"+long+"\nfour\n"))
	if x.Lines() != 5 || x.Rows() != 7 {
		t.Fatalf("%d lines, %d rows", x.Lines(), x.Rows())
	}
	joined := ""
	for i, want := range []int{1, 2, 3, 0, 0, 4, 5} {
		r := x.Row(i)
		if want == 0 != r.Cont || r.Num[0] != want {
			t.Errorf("row %d has number %d, continues %v", i, r.Num[0], r.Cont)
		}
		if !utf8.ValidString(r.Text) || len(r.Text) > MaxRow {
			t.Errorf("row %d is cut within a letter or too long", i)
		}
		if i >= 2 && i <= 4 {
			joined += r.Text
		}
	}
	if joined != long || x.Row(0).Text != "one" {
		t.Error("text is lost")
	}
	for line, row := range map[int]int{1: 0, 3: 2, 4: 5, 5: 6, 99: 6, -1: 0} {
		if got := x.RowOf(line); got != row {
			t.Errorf("line %d is row %d, want %d", line, got, row)
		}
	}
	for in, want := range map[string]string{
		"\xef\xbb\xbfa": "a", "\xff\xfea\x00\xe9\x00": "aé", "\xfe\xff\x00a": "a", "caf\xe9 \x80": "café €", "": "",
	} {
		if got := NewText("a", []byte(in)).String(); got != want {
			t.Errorf("%q is read as %q, want %q", in, got, want)
		}
	}
	if !Binary([]byte("MZ\x00\x01")) || Binary([]byte("text")) || Binary([]byte("\xff\xfea\x00")) {
		t.Error("binary files are told wrong")
	}
	// Colours start in the state that the lines above left.
	g := NewText("a.go", []byte("/* a\nb */ func\n"))
	if s := g.Row(1).Spans; len(s) != 2 || s[0].To != 4 {
		t.Errorf("spans %v", s)
	}
}

func view(text string) (*View, *string) {
	copied := new(string)
	v := New(Options{Copy: func(s string) { *copied = s }})
	v.rect = ui.Rect{X: 100, Y: 50, W: 400, H: 200} // 10 rows of 20, letters of 8
	v.SetSource(NewText("a.txt", []byte(text)))
	v.numW = v.numbers()
	return v, copied
}

func (v *View) press(r rune, k app.Key, ctrl, shift bool) bool {
	return v.HandleKey(app.KeyEvent{Down: true, Rune: r, Key: k, Ctrl: ctrl, Shift: shift})
}

func TestSelectAndCopy(t *testing.T) {
	v, copied := view("alpha beta\n\tgamma\nlast")
	x := func(col float32) float32 { return v.rect.X + v.numW + col*v.cw }
	v.pointer(x(6), 60, ui.DragStart)
	v.pointer(x(6), 80, ui.DragMove) // a tab is four columns
	v.pointer(x(6), 80, ui.DragEnd)
	if got := v.Selected(); got != "beta\n\tga" {
		t.Errorf("selected %q", got)
	}
	if !v.press('c', 0, true, false) || *copied != "beta\n\tga" {
		t.Errorf("copied %q", *copied)
	}
	v.clickAt = v.clickAt.Add(-doubleClick)
	for range 2 {
		v.pointer(x(7), 60, ui.DragStart)
		v.pointer(x(7), 60, ui.DragEnd)
	}
	if got := v.Selected(); got != "beta" {
		t.Errorf("a double click selects %q", got)
	}
	v.pointer(x(7), 60, ui.DragStart)
	if got := v.Selected(); got != "alpha beta\n" {
		t.Errorf("a third click selects %q", got)
	}
	v.press('a', 0, true, false)
	if got := v.Selected(); got != "alpha beta\n\tgamma\nlast" {
		t.Errorf("all is %q", got)
	}
}

func TestFind(t *testing.T) {
	v, _ := view(strings.Repeat("nothing\n", 5000) + "Größe one\nGRÖSSE größe\n" + strings.Repeat("x\n", 100))
	v.press('f', 0, true, false)
	for _, r := range "größe" {
		v.press(r, 0, false, false)
	}
	if len(v.found) != 2 || v.at != 0 || v.posOf(v.found[0].from) != (Pos{5000, 0}) {
		t.Fatalf("found %v at %d", v.found, v.at)
	}
	if v.Top() > 5000 || v.Top()+9 < 5000 {
		t.Errorf("it is not in sight: top %d", v.Top())
	}
	v.press(0, app.KeyEnter, false, false)
	if got := v.Selected(); got != "größe" || v.caret.Row != 5001 {
		t.Errorf("next is %q in %v", got, v.caret)
	}
	v.press(0, app.KeyF3, false, false)
	if v.caret.Row != 5000 {
		t.Error("it does not begin again")
	}
	v.press(0, app.KeyEscape, false, false)
	if v.box != 0 || len(v.found) != 0 {
		t.Error("Escape leaves the search open")
	}
	v.press('g', 0, true, false)
	for _, r := range "12x3" {
		v.press(r, 0, false, false)
	}
	v.press(0, app.KeyEnter, false, false)
	if from, _ := v.selection(); from.Row != 122 {
		t.Errorf("went to row %v", from)
	}
	if v.Find("zzz"); len(v.found) != 0 || v.at != -1 {
		t.Error("found what is not there")
	}
}

// TestFarDown: the last of three million lines is where it should be, and
// can be clicked.
func TestFarDown(t *testing.T) {
	v, _ := view(strings.Repeat("a\n", 3_000_000) + "end")
	v.press(0, app.KeyEnd, true, false)
	y := v.rect.Y + v.rect.H - 1.5*v.rowH
	if p := v.posAt(v.rect.X+v.numW+100, y); p != (Pos{3_000_000, 3}) {
		t.Errorf("%v", p)
	}
	down, _ := v.bars()
	v.pointer(down.X, down.Y+2, ui.DragStart)
	v.pointer(down.X, down.Y-1000, ui.DragMove)
	v.pointer(down.X, down.Y-1000, ui.DragEnd)
	if v.y != 0 {
		t.Errorf("the bar went to %v", v.y)
	}
}
