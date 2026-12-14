package ui

import (
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
)

func TestWordAt(t *testing.T) {
	for _, c := range []struct {
		text string
		pos  int
		want string
	}{
		{"hello big world", 0, "hello"},
		{"hello big world", 3, "hello"},
		{"hello big world", 5, "hello"}, // the far half of the last letter
		{"hello big world", 6, "big"},
		{"hello big world", 15, "world"},
		{"a  b", 2, "  "},
		{"foo_bar2.baz()", 4, "foo_bar2"},
		{"foo_bar2.baz()", 9, "baz"},
		{"foo_bar2.baz()", 14, "()"},
		{"café noir", 2, "café"}, // a combining accent stays with its word
		{"नमस्ते जी", 2, "नमस्ते"},
		{"one\ntwo", 3, "one"},
		{"one\ntwo", 4, "two"},
		{"one\n\ntwo", 4, ""}, // an empty line
		{"", 0, ""},
	} {
		rs := []rune(c.text)
		lo, hi := wordAt(rs, c.pos)
		if got := string(rs[lo:hi]); got != c.want {
			t.Errorf("%q at %d: %q, want %q", c.text, c.pos, got, c.want)
		}
	}
}

// TestSelectDrag: press, double and triple press, and drags from each.
func TestSelectDrag(t *testing.T) {
	now := time.Unix(1000, 0)
	old := nowFn
	nowFn = func() time.Time { return now }
	defer func() { nowFn = old }()
	s := NewInput("hello big world\nsecond line")
	sel := func() string { return s.SelectedText() }
	var d selectDrag
	press := func(after time.Duration, pos int, x float32) { now = now.Add(after); d.press(s, pos, x, 10) }

	press(0, 7, 50)
	if sel() != "" || s.Cursor() != 7 {
		t.Fatalf("one press: %q, caret %d", sel(), s.Cursor())
	}
	d.drag(s, 9)
	if sel() != "g " && sel() != "ig" {
		t.Errorf("drag by character: %q", sel())
	}
	press(time.Second, 7, 50)
	press(100*time.Millisecond, 7, 52)
	if sel() != "big" {
		t.Fatalf("double press: %q", sel())
	}
	d.drag(s, 7) // the hand wobbles
	if sel() != "big" {
		t.Errorf("after a wobble: %q", sel())
	}
	d.drag(s, 12)
	if sel() != "big world" {
		t.Errorf("dragged right by words: %q", sel())
	}
	d.drag(s, 2)
	if sel() != "hello big" {
		t.Errorf("dragged left by words: %q", sel())
	}
	press(100*time.Millisecond, 7, 50)
	if sel() != "hello big world" {
		t.Errorf("triple press: %q", sel())
	}
	d.drag(s, 18)
	if sel() != "hello big world\nsecond line" {
		t.Errorf("dragged by lines: %q", sel())
	}
	press(100*time.Millisecond, 7, 50) // a fourth starts over
	if sel() != "" {
		t.Errorf("fourth press: %q", sel())
	}
	press(time.Second, 7, 50)
	press(doubleClickInterval+time.Millisecond, 7, 50)
	if sel() != "" {
		t.Errorf("two slow presses: %q", sel())
	}
	press(time.Second, 7, 50)
	press(100*time.Millisecond, 7, 80)
	if sel() != "" {
		t.Errorf("two presses apart: %q", sel())
	}

	s.secret = true
	press(time.Second, 7, 50)
	press(100*time.Millisecond, 7, 50)
	if lo, hi := s.Selection(); lo != 0 || hi != len([]rune(s.Text.Get())) {
		t.Errorf("masked field selected %d..%d, want all of it", lo, hi)
	}
}

// TestDoubleClickThroughUI: two presses on a field reach the selection,
// and releasing leaves it.
func TestDoubleClickThroughUI(t *testing.T) {
	s := NewInput("hello")
	u := New(nil, nil, func() Element { return Div().Children(Input(s, 200)) })
	u.Layout(300, 100)
	for i := 0; i < 2; i++ {
		u.Mouse([]app.MouseEvent{{Kind: app.MouseDown, Button: 1, X: 20, Y: 10}})
		u.Mouse([]app.MouseEvent{{Kind: app.MouseMove, X: 21, Y: 10}})
		u.Mouse([]app.MouseEvent{{Kind: app.MouseUp, Button: 1, X: 21, Y: 10}})
		u.Layout(300, 100)
	}
	if got := s.SelectedText(); got != "hello" {
		t.Errorf("double click selected %q, want hello", got)
	}
}
