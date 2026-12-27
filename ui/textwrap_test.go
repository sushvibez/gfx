//go:build !js

package ui

import (
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
)

// slowWrap breaks lines by the rule, measuring every start of every line.
func slowWrap(rs []rune, w float32, m func(string) float32) []TextLine {
	bounds := clusterBounds(rs)
	line := func(a, b int) TextLine {
		ln := TextLine{Start: a, End: b, Xs: make([]float32, b-a+1)}
		for k := a; k <= b; k++ {
			ln.Xs[k-a] = m(string(rs[a:k]))
		}
		return ln
	}
	var out []TextLine
	for start := 0; ; {
		end, space := start, -1
		for end < len(rs) && rs[end] != '\n' && (end == start || m(string(rs[start:end+1])) <= w) {
			if rs[end] == ' ' {
				space = end
			}
			end++
		}
		next := end
		switch {
		case end == len(rs):
		case rs[end] == '\n':
			next = end + 1
		case space >= start:
			end, next = space, space+1
		default:
			b := snapDown(rs, end)
			for _, x := range bounds {
				if b <= start && x > start {
					b = x
				}
			}
			end, next = b, b
		}
		out = append(out, line(start, end))
		if end >= len(rs) {
			return out
		}
		if next >= len(rs) {
			return append(out, line(len(rs), len(rs)))
		}
		start = next
	}
}

func TestWrapAsMeasured(t *testing.T) {
	inst, err := gpu.NewInstance(wgpuLib(t))
	if err != nil {
		t.Fatal(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Fatal(err)
	}
	device, err := adapter.RequestDevice()
	if err != nil {
		t.Fatal(err)
	}
	r, err := render.New2D(device, device.Queue(), gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	font, err := r.NewFont(goregular.TTF, 13)
	if err != nil {
		t.Fatal(err)
	}
	measure := func(s string) float32 { w, _ := r.MeasureText(font, s); return w }
	parts := []string{"a", "word ", " ", "  ", "\n", "\n\n", "Longer words AVAWA. ", "é", "e\u0301", "👩‍💻", "🇮🇳🇮🇳", "unbreakablestringoftext", "\t"}
	rnd := rand.New(rand.NewSource(1))
	for range 400 {
		var b strings.Builder
		for range rnd.Intn(30) {
			b.WriteString(parts[rnd.Intn(len(parts))])
		}
		rs, w := []rune(b.String()), 10+rnd.Float32()*200
		want := slowWrap(rs, w, measure)
		fast := wrapLines(rs, w, func(dst []float32, part []rune, limit float32) []float32 {
			return r.PrefixWidths(dst, font, part, limit)
		})
		if !reflect.DeepEqual(fast, want) {
			t.Fatalf("%q at %v:\n%v\nwant\n%v", b.String(), w, fast, want)
		}
		if got := WrapLines(rs, w, measure); !reflect.DeepEqual(got, want) {
			t.Fatalf("WrapLines %q at %v:\n%v\nwant\n%v", b.String(), w, got, want)
		}
	}
	// A long text takes a moment, not minutes.
	long := []rune(strings.Repeat("A line of notes that is about as long as people write.\n", 20_000))
	begun := time.Now()
	n := len(wrapLines(long, 300, func(dst []float32, part []rune, limit float32) []float32 {
		return r.PrefixWidths(dst, font, part, limit)
	}))
	if d := time.Since(begun); n < 20_000 || d > 5*time.Second {
		t.Errorf("%d lines in %v", n, d)
	}
}

func TestAppendText(t *testing.T) {
	s := NewInput("one two").Multiline()
	s.Select(0, 3)
	if !s.AppendText("\nthree") || s.Text.Get() != "one two\nthree" || s.SelectedText() != "one" {
		t.Errorf("%q, %q selected", s.Text.Get(), s.SelectedText())
	}
	if s.Undo(); s.Text.Get() != "one two" || s.SelectedText() != "one" {
		t.Errorf("undone: %q, %q selected", s.Text.Get(), s.SelectedText())
	}
}

func TestTextAreaPages(t *testing.T) {
	s := NewInput(strings.Repeat("line\n", 50)).Multiline()
	s.lines = WrapLines([]rune(s.Text.Get()), 100, runeWidth)
	s.area.shown = 11
	s.Select(2, 2)
	s.Key(app.KeyEvent{Down: true, Key: app.KeyPageDown})
	if s.Caret() != 52 {
		t.Errorf("page down: %d", s.Caret())
	}
	s.Key(app.KeyEvent{Down: true, Key: app.KeyPageUp, Shift: true})
	if a, b := s.Selection(); a != 2 || b != 52 {
		t.Errorf("shift and page up: %d to %d", a, b)
	}
	SetClipboard(func() string { return "a\r\nb\rc" }, func(string) {})
	defer SetClipboard(nil, nil)
	s.SelectAll()
	if s.Key(app.KeyEvent{Down: true, Ctrl: true, Rune: 'v'}); s.Text.Get() != "a\nb\nc" {
		t.Errorf("pasted %q", s.Text.Get())
	}
}
