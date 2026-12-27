package codeview

import (
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/ui"
)

// editor is a view of a text in which "|" is the cursor, or "[|" and "|]"
// the two ends of a selection with the cursor at the second.
func editor(name, text string) *View {
	clip := ""
	v := New(Options{Copy: func(s string) { clip = s }, Paste: func() string { return clip }})
	v.rect = ui.Rect{X: 100, Y: 50, W: 400, H: 200} // 10 rows of 20, letters of 8
	plain := strings.NewReplacer("[|", "", "|]", "", "|", "").Replace(text)
	v.SetSource(NewDoc(name, plain))
	v.numW = v.numbers()
	if a := strings.Index(text, "[|"); a >= 0 {
		v.Select(a, strings.Index(text, "|]")-2)
	} else if a := strings.Index(text, "|"); a >= 0 {
		v.Select(a, a)
	}
	return v
}

// shows is the text with cursor and selection, as editor takes it.
func (v *View) shows() string {
	s := v.doc.String()
	r := v.ranges()[0]
	from, to := r.Ends()
	if from == to {
		return s[:from] + "|" + s[from:]
	}
	return s[:from] + "[|" + s[from:to] + "|]" + s[to:]
}

var keyNames = map[string]app.Key{"Left": app.KeyLeft, "Right": app.KeyRight, "Up": app.KeyUp, "Down": app.KeyDown, "Home": app.KeyHome, "End": app.KeyEnd,
	"PageUp": app.KeyPageUp, "PageDown": app.KeyPageDown, "Enter": app.KeyEnter, "Tab": app.KeyTab, "Backspace": app.KeyBackspace, "Del": app.KeyDelete,
	"Insert": app.KeyInsert, "Esc": app.KeyEscape, "F3": app.KeyF3}

// keys presses "Ctrl+Shift+Left", "x", and so on, one after another.
func (v *View) keys(t *testing.T, names ...string) {
	t.Helper()
	for _, name := range names {
		ev := app.KeyEvent{Down: true}
		for {
			mod, rest, ok := strings.Cut(name, "+")
			if !ok || rest == "" {
				break
			}
			name = rest
			ev.Ctrl = ev.Ctrl || mod == "Ctrl"
			ev.Shift = ev.Shift || mod == "Shift"
			ev.Alt = ev.Alt || mod == "Alt"
		}
		if ev.Key = keyNames[name]; ev.Key == 0 {
			ev.Rune = []rune(name)[0]
		}
		if !v.HandleKey(ev) {
			t.Errorf("%s is not used", name)
		}
	}
}

func (v *View) write(t *testing.T, s string) {
	t.Helper()
	for _, q := range s {
		v.keys(t, string(q))
	}
}

func TestEditKeys(t *testing.T) {
	for _, c := range []struct{ name, text, keys, want string }{
		// Moving.
		{"a", "ab|c\nde", "Down", "abc\nde|"},
		{"a", "abcdef|\nx\nabcdef", "Down Down", "abcdef\nx\nabcdef|"}, // it keeps its column
		{"a", "one|\ntwo", "Right", "one\n|two"},
		{"a", "one\r\n|two", "Left", "one|\r\ntwo"},
		{"a", "|one two", "Ctrl+Right Ctrl+Right", "one two|"},
		{"a", "foo.bar_1(|", "Ctrl+Left Ctrl+Left", "foo.|bar_1("},
		{"a", "x|\n  y", "Ctrl+Right Ctrl+Right", "x\n  y|"},
		{"a", "  in|dent", "Home", "  |indent"},
		{"a", "  in|dent", "Home Home", "|  indent"},
		{"a", "  in|dent\nx", "End", "  indent|\nx"},
		{"a", "a\nb|\nc", "Ctrl+Home", "|a\nb\nc"},
		{"a", "a\nb|\nc", "Ctrl+End", "a\nb\nc|"},
		{"a", "a|bc", "Shift+Right Shift+Right", "a[|bc|]"},
		{"a", "a[|bc|]d", "Left", "a|bcd"},
		{"a", "a[|bc|]d", "Right", "abc|d"},
		{"a", "a[|bc|]d", "Esc", "abc|d"},
		{"a", "|👩‍💻e\u0301x", "Right Right", "👩‍💻e\u0301|x"},
		{"a", "\xff\xfe|x", "Left", "\xff|\xfex"},
		// Deleting.
		{"a", "e\u0301|x", "Backspace", "|x"},
		{"a", "|👍🏽x", "Del", "|x"},
		{"a", "a\r\n|b", "Backspace", "a|b"},
		{"a", "a|\r\nb", "Del", "a|b"},
		{"a", "one two|", "Ctrl+Backspace", "one |"},
		{"a", "|one two", "Ctrl+Del", "| two"},
		{"a", "a[|bc|]d", "Backspace", "a|d"},
		{"a.py", "if x:\n    a\n        |y", "Backspace", "if x:\n    a\n    |y"},
		{"a", "|", "Backspace", "|"},
		{"a", "|", "Del", "|"},
		// Typing and lines.
		{"a", "a[|bc|]d", "x y", "axy|d"},
		{"a", "a|", "Ctrl+Alt+@", "a@|"}, // AltGr
		{"a.go", "\tx := f(|)", "Enter", "\tx := f(\n\t\t|\n\t)"},
		{"a.go", "\tif x {|", "Enter y Enter }", "\tif x {\n\t\ty\n\t}|"},
		{"a.py", "def f():|", "Enter", "def f():\n    |"},
		{"a", "  a|b", "Enter", "  a\n  |b"},
		{"a", " | ab", "Enter", " \n | ab"},
		{"a", "a|\r\nb", "Enter", "a\r\n|\r\nb"},
		{"a", "a|\nb\r\n", "Enter", "a\n|\nb\r\n"},
		{"a.go", "a|b", "Tab", "a\t|b"},
		{"a.py", "a|b", "Tab", "a   |b"},
		{"a.go", "[|a\n\nb|]", "Tab", "[|\ta\n\n\tb|]"},
		{"a.go", "[|a\n|]b", "Tab", "[|\ta\n|]b"},
		{"a.go", "\ta|b\nc", "Shift+Tab", "a|b\nc"},
		{"a.py", "  a|b", "Ctrl+[", "a|b"},
		{"a.py", "a|b", "Ctrl+]", "    a|b"},
		// Whole lines.
		{"a", "a|b\nc", "Ctrl+d", "ab\na|b\nc"},
		{"a", "a\nb|", "Ctrl+d", "a\nb\nb|"},
		{"a", "[|ab|]c", "Ctrl+d", "ab[|ab|]c"},
		{"a", "a\nb|\nc", "Alt+Shift+Up", "a\nb|\nb\nc"},
		{"a", "a\r\nb|", "Alt+Up", "b|\r\na"},
		{"a", "a|\r\nb", "Alt+Down", "b\r\na|"},
		{"a", "[|a\nb|]\nc\nd", "Alt+Down", "c\n[|a\nb|]\nd"},
		{"a", "a|\nb", "Alt+Up", "a|\nb"},
		{"a", "a\nb|", "Alt+Down", "a\nb|"},
		// Comments.
		{"a.go", "[|\ta\n\n\t\tb|]", "Ctrl+/", "[|\t// a\n\n\t// \tb|]"},
		{"a.go", "[|\t// a\n\n\t//b|]", "Ctrl+/", "[|\ta\n\n\tb|]"},
		{"a.go", "// a\nb|", "Ctrl+/", "// a\n// b|"},
		{"a.css", "a|b", "Ctrl+/", "/* a|b */"},
		{"a.css", "/* a|b */", "Ctrl+/", "a|b"},
		{"a.txt", "a|b", "Ctrl+/", "a|b"},
		// The clipboard.
		{"a", "a[|bc|]d", "Ctrl+c End Ctrl+v", "abcdbc|"},
		{"a", "a[|bc|]d", "Ctrl+x Ctrl+v Ctrl+v", "abcbc|d"},
		{"a", "a|b\ncd", "Ctrl+x Ctrl+v", "ab\n|cd"},
		{"a", "a|b\ncd", "Ctrl+c Down Home Ctrl+v", "ab\nab\n|cd"},
		{"a", "[|a\nb|]\r\nc", "Shift+Del Ctrl+End Shift+Insert", "\r\nca\r\nb|"}, // the line ends of where it goes
		// Brackets.
		{"a.go", "|(a(b)\")\")", "Ctrl+Shift+|", "(a(b)\")\"|)"},
		{"a.go", "(a[b])|", "Ctrl+Shift+\\", "(|a[b])"},
		// Undo.
		{"a", "|", "a b Ctrl+z", "|"},
		{"a", "a[|bc|]d", "x Ctrl+z", "a[|bc|]d"},
		{"a", "a[|bc|]d", "x Ctrl+z Ctrl+y", "ax|d"},
		{"a", "a[|bc|]d", "x Ctrl+z Ctrl+Shift+z", "ax|d"},
		{"a", "|ab", "x Right y Ctrl+z", "xa|b"},
	} {
		v := editor(c.name, c.text)
		v.keys(t, strings.Fields(c.keys)...)
		if got := v.shows(); got != c.want {
			t.Errorf("%q, %s: %q, want %q", c.text, c.keys, got, c.want)
		}
	}
}

func TestMacKeys(t *testing.T) {
	for _, c := range []struct{ text, keys, want string }{
		{"  one t|wo", "Ctrl+Left", "  |one two"},
		{"o|ne two\nx", "Ctrl+Right", "one two|\nx"},
		{"one t|wo", "Alt+Left", "one |two"},
		{"a\nb|", "Ctrl+Shift+Up", "[|a\nb|]"},
		{"one two|", "Alt+Backspace", "one |"},
		{"one two|", "Ctrl+Backspace", "|"},
		{"a\nb|", "Alt+Up", "b|\na"},
	} {
		v := editor("a", c.text)
		v.o.Mac = true
		v.keys(t, c.keys)
		if got := v.shows(); got != c.want {
			t.Errorf("%q, %s: %q, want %q", c.text, c.keys, got, c.want)
		}
	}
}

func TestReadOnly(t *testing.T) {
	v := editor("a.go", "a|b\nc")
	v.ReadOnly = true
	v.keys(t, "x", "Backspace", "Enter", "Tab", "Ctrl+d", "Alt+Down", "Ctrl+/", "Ctrl+x", "Ctrl+v", "Right")
	if got := v.shows(); got != "ab|\nc" || v.doc.Dirty() {
		t.Errorf("%q", got)
	}
}

func TestMouseSelects(t *testing.T) {
	v := editor("a", "one two three\nfour five\nsix")
	x := func(col float32) float32 { return v.rect.X + v.numW + col*v.cw }
	press := func(n int, col float32, y float32) {
		v.clickAt = v.clickAt.Add(-doubleClick)
		for range n {
			v.pointer(x(col), y, ui.DragStart)
			if n > 1 {
				v.pointer(x(col), y, ui.DragEnd)
			}
		}
	}
	press(1, 5, 60)
	v.pointer(x(2), 80, ui.DragMove)
	if got := v.shows(); got != "one t[|wo three\nfo|]ur five\nsix" {
		t.Errorf("dragged: %q", got)
	}
	v.pointer(x(2), 80, ui.DragEnd)
	press(1, 5, 60)
	v.pointer(x(5), 60, ui.DragEnd)
	v.clickAt = v.clickAt.Add(-doubleClick)
	v.pointer(x(5), 60, ui.DragStart)
	v.pointer(x(5), 60, ui.DragEnd)
	v.pointer(x(5), 60, ui.DragStart) // the second goes on as a drag
	v.pointer(x(9), 60, ui.DragMove)
	if got := v.Selected(); got != "two three" {
		t.Errorf("by words: %q", got)
	}
	v.pointer(x(1), 60, ui.DragMove)
	if got := v.Selected(); got != "one two" || v.caret.Byte != 0 {
		t.Errorf("by words, back: %q", got)
	}
	v.pointer(x(1), 60, ui.DragEnd)

	// Held below the text it goes on scrolling with each frame.
	v = editor("a", strings.Repeat("line\n", 100))
	v.pointer(v.rect.X+v.numW+8, 60, ui.DragStart)
	v.pointer(v.rect.X+v.numW+8, v.rect.Y+v.rect.H+30, ui.DragMove)
	before := v.caret.Row
	v.dragOn()
	v.dragOn()
	if v.caret.Row <= before {
		t.Errorf("it stopped at row %d", before)
	}
	v.pointer(0, 0, ui.DragEnd)
	before = v.caret.Row
	if v.dragOn(); v.caret.Row != before {
		t.Error("it scrolls after the end")
	}
}

// TestDocAgainstNew: after any edits rows and colours are those of a new
// document with the same text.
func TestDocAgainstNew(t *testing.T) {
	bits := []string{"a", "func ", "\n", "\r\n", "/*", "*/", "`", "\"", "// x", "\t", "é👩‍💻", strings.Repeat("y", 3000), strings.Repeat("日", 1500), "\n\n\n"}
	for seed := range uint64(8) {
		r := rand.New(rand.NewPCG(seed, 5))
		var b strings.Builder
		for range 60 {
			b.WriteString(bits[r.IntN(len(bits))])
		}
		d := NewDoc("a.go", b.String())
		for range 60 {
			n := d.text.Len()
			switch r.IntN(8) {
			case 0:
				d.buf.Undo()
			case 1:
				d.buf.Redo()
			default:
				from := r.IntN(n + 1)
				to := min(n, from+r.IntN(4)*r.IntN(1500))
				far := to + r.IntN(n-to+1)
				d.buf.Edit(textbuf.Other, nil, nil, textbuf.Edit{From: from, To: to, Text: bits[r.IntN(len(bits))]}, textbuf.Edit{From: far, To: far, Text: bits[r.IntN(len(bits))]})
			}
			if r.IntN(3) > 0 {
				d.colour(r.IntN(d.Rows()+1), r.IntN(20000)) // a part of it, as a window does
				continue
			}
			for !d.colour(d.Rows(), 1<<20) {
			}
			want := NewDoc("a.go", d.String())
			if !reflect.DeepEqual(append([]long{}, d.longs...), append([]long{}, want.longs...)) {
				t.Fatalf("long lines %v, want %v", d.longs, want.longs)
			}
			if !slices.Equal(d.states, want.states) {
				t.Fatalf("colours %v, want %v", d.states, want.states)
			}
			joined, last := 0, -1
			for i := range d.Rows() {
				from, to := d.span(i)
				if len(d.row(i)) > MaxRow || from <= last || to < from {
					t.Fatalf("row %d is %d..%d", i, from, to)
				}
				for _, at := range []int{from, (from + to) / 2, max(to-1, from)} {
					if p := d.pos(at); p.Row != i || d.offset(p) != at {
						t.Fatalf("%d is at %v, want row %d (%d..%d)", at, p, i, from, to)
					}
				}
				last = from
				joined += to - from
			}
			if lf, crlf := d.text.Breaks(); joined+lf+2*crlf != d.text.Len() {
				t.Fatal("the rows are not the text")
			}
		}
	}
}

// TestColourOnlyWhatIsNeeded: a key in a long text goes through the rows it
// changes, and an opened comment only through those in sight.
func TestColourOnlyWhatIsNeeded(t *testing.T) {
	v := editor("a.go", "|"+strings.Repeat("x := 1 // y\n", 100_000))
	d := v.doc
	v.keys(t, "a")
	if !d.colour(10, 500) || d.stale >= 0 {
		t.Errorf("a letter leaves row %d to do", d.stale)
	}
	v.keys(t, "/", "*")
	if !d.colour(12, 5000) || d.stale != 12 {
		t.Errorf("a comment is done up to row %d", d.stale)
	}
	if s := d.Row(9).Spans; len(s) != 1 || s[0].To != 11 {
		t.Errorf("row 9 has %v", s)
	}
	v.keys(t, "Backspace")
	if !d.colour(12, 5000) || d.stale >= 0 && d.stale < 12 {
		t.Errorf("it is not taken back: row %d", d.stale)
	}
	if s := d.Row(9).Spans; len(s) != 2 {
		t.Errorf("row 9 has %v", s)
	}
}

// TestTwoViews: an edit in one view leaves the other where it is in the
// text.
func TestTwoViews(t *testing.T) {
	v := editor("a", strings.Repeat("line\n", 100)+"|end")
	w := editor("a", "")
	w.SetSource(v.doc)
	w.Select(502, 502) // in "end"
	top := w.Top()
	v.keys(t, "Ctrl+Home", "x", "Enter", "Enter")
	if got := w.doc.offset(w.caret); got != 505 || w.Top() != top+2 {
		t.Errorf("the cursor is at %d, the top at %d, before %d", got, w.Top(), top)
	}
	w.SetSource(nil)
	if len(v.doc.views) != 1 {
		t.Error("the document keeps a view that has gone")
	}
}

func TestIndentFound(t *testing.T) {
	for text, want := range map[string]string{
		"a\n  b\n    c\n  d\n": "  ", "a\n\tb\n": "\t", "a\n    b\n        c\n": "    ", "a\nb\n": "    ", "": "    ",
	} {
		if got := NewDoc("a.txt", text).Indent(); got != want {
			t.Errorf("%q is indented with %q, want %q", text, got, want)
		}
	}
	if NewDoc("a.go", "").Indent() != "\t" {
		t.Error("Go is indented with tabs")
	}
}

func TestCaretPlace(t *testing.T) {
	v := editor("a", "one\ne\u0301👩‍💻|x")
	if l, c := v.Caret(); l != 2 || c != 3 {
		t.Errorf("line %d, column %d", l, c)
	}
	v.Select(3, 3)
	if l, c := v.Caret(); l != 1 || c != 4 {
		t.Errorf("line %d, column %d", l, c)
	}
	if a := v.access(); a.Role != ui.RoleTextField || a.Value != "one" || a.Description != "Line 1 of 2" {
		t.Errorf("a screen reader gets %+v", a)
	}
}

// TestLongLine: a line of a megabyte is walked and edited like any other.
func TestLongLine(t *testing.T) {
	v := editor("a.js", "x\n"+strings.Repeat("some words, ", 90_000)+"\ny")
	d := v.doc
	at := 2 + 12*45_000
	v.Select(at, at)
	v.keys(t, "a", "Ctrl+Right", "Down", "Up", "End", "Right", "Home", "Backspace")
	if d.Lines() != 3 || d.text.Len() != 2+12*90_000+2+1-1 {
		t.Errorf("%d lines, %d bytes", d.Lines(), d.text.Len())
	}
	v.keys(t, "Ctrl+End", "Up")
	if line, _ := d.line(v.caret.Row); line != 1 {
		t.Errorf("up from the last line is line %d", line)
	}
}

func BenchmarkKey(b *testing.B) {
	for name, text := range map[string]string{
		"lines=100k":  strings.Repeat("x := call(1) // y\n", 50_000) + "|" + strings.Repeat("x := call(1) // y\n", 50_000),
		"oneline=1MB": strings.Repeat("some words, ", 45_000) + "|" + strings.Repeat("some words, ", 45_000),
	} {
		b.Run(name, func(b *testing.B) {
			v := editor("a.go", text)
			for b.Loop() {
				v.HandleKey(app.KeyEvent{Down: true, Rune: 'a'})
				v.doc.colour(v.Top()+60, 256<<10)
				v.pairAt()
				for i := range 60 {
					if i += v.Top(); i < v.doc.Rows() {
						v.doc.Row(i)
					}
				}
				v.doc.Dirty()
			}
		})
	}
}
