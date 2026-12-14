//go:build !js

package ui

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// prose is n bytes of paragraphs of 40 to 600 characters.
func prose(n int) string {
	words := strings.Fields("the quick brown fox jumps over a lazy dog while Tomato, AVATAR and WAVE wait for extraordinarily long afternoons to end")
	var b strings.Builder
	rnd := rand.New(rand.NewPCG(1, 2))
	for i, col := 0, 0; b.Len() < n; i++ {
		w := words[rnd.IntN(len(words))]
		b.WriteString(w)
		if col += len(w) + 1; col > 40+(i*37)%560 {
			b.WriteByte('\n')
			col = 0
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()[:n]
}

// wrapCorpus is text whose wrapping is worth comparing.
var wrapCorpus = append([]string{
	"\n", "\n\n", "a\n", "\na", "one\n\n\ntwo\n", "line one\r\nline two\r\n", " ", "   \n   ", " leading and trailing ",
	"anextremelylongunbrokenwordthatdoesnotfitonanylineatall and then some words",
	"e\u0301\n", "©\u200d®\u200d©\n©\u200d®", "a \u0301b \u0301c",
	"WAVE AVATAR To. Ty, AV\nAVAVAVAVAVAVAVAVAVAVAVAVAVAVAVAV\tTab",
	prose(700),
}, cutCorpus...)

// TestAreaWrapMatchesWrapLines: the cached wrapping and WrapLines both give
// what WrapLines gave when it measured every prefix twice, breaks and Xs,
// at every width from nothing to the whole text on one line; and the cached
// one gives it after edits too.
func TestAreaWrapMatchesWrapLines(t *testing.T) {
	r, font := textRenderer(t)
	m := func(s string) float32 { w, _ := r.MeasureText(font, s); return w }
	check := func(st *InputState, text string, w float32, how string) {
		t.Helper()
		rs := []rune(text)
		want := wrapLinesRef(rs, w, m)
		if got := WrapLines(rs, w, m); !reflect.DeepEqual(got, want) {
			t.Fatalf("WrapLines(%q, %v)\n got %v\nwant %v", text, w, got, want)
		}
		st.lines = st.wrap.layout(r, font, w, text)
		if len(st.lines) != len(want) {
			t.Fatalf("%s: %q at %v wraps to %d lines, want %d", how, text, w, len(st.lines), len(want))
		}
		for i, ln := range want {
			if s := st.wrap.line(i); string([]rune(s)) != string(rs[ln.Start:ln.End]) {
				t.Fatalf("%s: line %d of %q at %v is %q, want %q", how, i, text, w, s, string(rs[ln.Start:ln.End]))
			}
			for k, x := range ln.Xs {
				if got := st.wrap.x(i, k); got != x {
					t.Fatalf("%s: line %d of %q at %v: x(%d) = %v, want %v", how, i, text, w, k, got, x)
				}
			}
			st.lineXs(i)
			if !reflect.DeepEqual(st.lines[i], ln) {
				t.Fatalf("%s: line %d of %q at %v: %v, want %v", how, i, text, w, st.lines[i], ln)
			}
		}
	}
	for _, s := range wrapCorpus {
		for _, w := range []float32{0, 1, 5, 9, 14, 22, 37, 60, 61.5, 100, 180, 333, 1000, m(s)} {
			check(&InputState{}, s, w, "fresh")
		}
	}
	// Edits: pieces of the corpus put in and taken out at random places,
	// one state carried through them all.
	rnd := rand.New(rand.NewPCG(3, 4))
	for _, w := range []float32{3, 30, 120, 400} {
		st := &InputState{}
		rs := []rune(strings.Join(wrapCorpus, "\n"))[:900]
		check(st, string(rs), w, "start")
		for i := 0; i < 150; i++ {
			a := rnd.IntN(len(rs) + 1)
			b := min(len(rs), a+rnd.IntN(30))
			piece := []rune(wrapCorpus[rnd.IntN(len(wrapCorpus))])
			piece = piece[:min(len(piece), rnd.IntN(40))]
			switch rnd.IntN(4) {
			case 0:
				b = a // insert only
			case 1:
				piece = nil // delete only
			case 2:
				piece, b = []rune{'\n'}, a
			}
			rs = append(append(append([]rune{}, rs[:a]...), piece...), rs[b:]...)
			check(st, string(rs), w, fmt.Sprintf("edit %d", i))
		}
		for len(rs) > 0 { // down to nothing
			rs = rs[:max(0, len(rs)-97)]
			check(st, string(rs), w, "cut")
		}
	}
}

// TestTextAreaPaintCost: repainting a focused text area neither shapes nor
// allocates by the size of its text; a keystroke costs its paragraph.
func TestTextAreaPaintCost(t *testing.T) {
	for _, n := range []int{10_000, 100_000} {
		r, font := textRenderer(t)
		st := NewInput(prose(n))
		u := New(r, font, func() Element { return Div().P(10).Children(TextArea(st, 500, 300)) })
		st.RequestFocus()
		frame := func() { r.Begin(600, 400); u.Frame(600, 400) }
		var h0, h1 runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&h0)
		frame()
		runs, lines := shapedRuns(r), len(st.lines)
		if u.ctx.focus != st {
			t.Fatal("the area has no focus: no caret to draw")
		}
		allocs, bytes := frameAllocs(9, frame)
		runtime.GC()
		runtime.ReadMemStats(&h1)
		t.Logf("%d bytes, %d lines: %d runs shaped by the first frame, %d after ten, %d KB more heap; %d allocations and %d bytes a frame",
			n, lines, runs, shapedRuns(r), (int64(h1.HeapAlloc)-int64(h0.HeapAlloc))/1024, allocs, bytes)
		if got := shapedRuns(r); got != runs {
			t.Errorf("repainting shaped %d more runs", got-runs)
		}
		if max := 5*lines + 200; runs > max {
			t.Errorf("the first frame shaped %d runs for %d lines, want at most %d", runs, lines, max)
		}
		if allocs > 60 || bytes > 16<<10 {
			t.Errorf("a repaint makes %d allocations, %d bytes", allocs, bytes)
		}
		// Typing in the middle: the runs of a paragraph, not of the text.
		st.caret = n / 2
		runs = shapedRuns(r)
		for i := 0; i < 5; i++ {
			rs := []rune(st.Text.Get())
			st.commit(string(rs[:st.caret])+"x"+string(rs[st.caret:]), st.caret+1)
			frame()
		}
		if got := (shapedRuns(r) - runs) / 5; got > 60 {
			t.Errorf("a keystroke shaped %d runs, want a paragraph's", got)
		}
	}
}

// TestTextAreaMovesByLazyXs: Up and Down keep the column on lines no one
// has measured yet, several presses between two paints included.
func TestTextAreaMovesByLazyXs(t *testing.T) {
	r, font := textRenderer(t)
	st := NewInput(prose(2000))
	u := New(r, font, func() Element { return Div().P(10).Children(TextArea(st, 300, 200)) })
	st.RequestFocus()
	r.Begin(600, 400)
	u.Frame(600, 400)
	want := wrapLinesRef([]rune(st.Text.Get()), 300-2*inputPadX, func(s string) float32 { w, _ := r.MeasureText(font, s); return w })
	st.caret = 12
	caret := 12
	for i, dir := range []int{1, 1, 1, 1, -1, 1, 1, -1, -1} {
		key := app.KeyDown
		if dir < 0 {
			key = app.KeyUp
		}
		u.Key(app.KeyEvent{Down: true, Key: key})
		caret = MoveLine(want, caret, dir)
		if st.caret != caret {
			t.Fatalf("press %d: caret at %d, want %d", i, st.caret, caret)
		}
	}
}

// wrapLinesRef is WrapLines as it first was, the reference for both ways
// of wrapping there are now.
func wrapLinesRef(rs []rune, w float32, m func(string) float32) []TextLine {
	bounds := clusterBounds(rs)
	line := func(a, b int) TextLine {
		ln := TextLine{Start: a, End: b, Xs: make([]float32, b-a+1)}
		for k := a; k <= b; k++ {
			ln.Xs[k-a] = m(string(rs[a:k]))
		}
		return ln
	}
	var out []TextLine
	start := 0
	for {
		end, lastSpace := start, -1
		for end < len(rs) && rs[end] != '\n' {
			if end > start && m(string(rs[start:end+1])) > w {
				break
			}
			if rs[end] == ' ' {
				lastSpace = end
			}
			end++
		}
		next := end
		if end < len(rs) {
			switch {
			case rs[end] == '\n':
				next = end + 1
			case lastSpace >= start:
				end, next = lastSpace, lastSpace+1
			default:
				// Mid-word: at a character boundary, never inside a
				// grapheme cluster (at least one character a line).
				b := snapDown(rs, end)
				if b <= start {
					b = nextBoundaryRef(bounds, start)
				}
				end, next = b, b
			}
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

// nextBoundaryRef is the first boundary after i in bounds.
func nextBoundaryRef(bounds []int, i int) int {
	for _, b := range bounds {
		if b > i {
			return b
		}
	}
	return bounds[len(bounds)-1]
}
