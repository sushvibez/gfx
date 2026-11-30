package ui

import (
	"bufio"
	"os"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// TestGraphemeConformance (roadmap UI-24): every case of the pinned
// Unicode 15.0.0 GraphemeBreakTest passes.
func TestGraphemeConformance(t *testing.T) {
	f, err := os.Open("testdata/GraphemeBreakTest-15.0.0.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	n, failed := 0, 0
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		var runes []rune
		want := []int{0}
		for _, fld := range fields[1:] { // after the leading ÷
			switch fld {
			case "÷":
				want = append(want, len(runes))
			case "×":
			default:
				v, err := strconv.ParseUint(fld, 16, 32)
				if err != nil {
					t.Fatalf("bad code point %q in %q", fld, line)
				}
				runes = append(runes, rune(v))
			}
		}
		n++
		if got := graphemeBounds(runes); !reflect.DeepEqual(got, want) {
			failed++
			if failed <= 10 {
				t.Errorf("%s: boundaries %v, want %v", strings.TrimSpace(line), got, want)
			}
		}
	}
	if n != 602 {
		t.Errorf("%d cases read, want the 602 of the pinned file", n)
	}
	if failed > 0 {
		t.Errorf("%d of %d conformance cases failed", failed, n)
	}
}

// graphemeFixtures are the editing fixture: composed accents and emoji
// sequences, as Unicode 15.0.0 clusters them.
var graphemeFixtures = []struct {
	name  string
	chars []string
}{
	{"stacked accents (NFD)", []string{"ẹ́", "x", "ö"}},
	{"keycap", []string{"1️⃣", "#"}},
	{"family zwj", []string{"👨‍👩‍👧‍👦", "!"}},
	{"skin tone zwj", []string{"👩🏽‍🚀", "a"}},
	{"rainbow flag", []string{"🏳️‍🌈", "b"}},
	{"subdivision flag", []string{"🏴\U000E0067\U000E0062\U000E0065\U000E006E\U000E0067\U000E007F", "c"}},
	{"three regional indicators", []string{"🇯🇵", "🇫"}},
	{"hangul jamo", []string{"각", "각"}},
	{"crlf", []string{"a", "\r\n", "b"}},
	{"prepend", []string{"؀" + "1", "2"}},
	{"devanagari (no GB9c in 15.0)", []string{"क्", "षि"}},
}

// TestGraphemeEditing: Right and Left visit exactly the boundaries;
// Backspace and Delete remove whole clusters; a shift-selection stops on
// boundaries and deleting it leaves whole clusters.
func TestGraphemeEditing(t *testing.T) {
	for _, f := range graphemeFixtures {
		text := strings.Join(f.chars, "")
		if got := len(graphemeBounds([]rune(text))) - 1; got != len(f.chars) {
			t.Errorf("%s: %d clusters, want %d", f.name, got, len(f.chars))
			continue
		}
		s := NewInput(text)
		key(s, app.KeyEvent{Key: app.KeyHome})
		var stops []int
		for range f.chars {
			key(s, app.KeyEvent{Key: app.KeyRight})
			stops = append(stops, s.Caret())
		}
		want := graphemeBounds([]rune(text))[1:]
		if !reflect.DeepEqual(stops, want) {
			t.Errorf("%s: Right stopped at %v, want %v", f.name, stops, want)
		}
		for i := len(want) - 2; i >= 0; i-- {
			key(s, app.KeyEvent{Key: app.KeyLeft})
			if s.Caret() != want[i] {
				t.Errorf("%s: Left to %d, want %d", f.name, s.Caret(), want[i])
			}
		}
		// Delete from the start, Backspace from the end: whole clusters.
		s.SetText(text)
		key(s, app.KeyEvent{Key: app.KeyHome})
		key(s, app.KeyEvent{Key: app.KeyDelete})
		if got := s.Text.Get(); got != strings.Join(f.chars[1:], "") {
			t.Errorf("%s: Delete left %q", f.name, got)
		}
		s.SetText(text)
		key(s, app.KeyEvent{Key: app.KeyEnd})
		key(s, app.KeyEvent{Key: app.KeyBackspace})
		if got := s.Text.Get(); got != strings.Join(f.chars[:len(f.chars)-1], "") {
			t.Errorf("%s: Backspace left %q", f.name, got)
		}
		// Shift+Right selects the first cluster exactly.
		s.SetText(text)
		key(s, app.KeyEvent{Key: app.KeyHome})
		key(s, app.KeyEvent{Key: app.KeyRight, Shift: true})
		if got := s.SelectedText(); got != f.chars[0] {
			t.Errorf("%s: Shift+Right selected %q, want %q", f.name, got, f.chars[0])
		}
	}
}

// TestGraphemeHitRoundTrip: the x each boundary is drawn at hits that
// boundary, and every x in between hits a boundary (never inside a
// cluster), for a single line and for text-area lines wrapped mid-word.
func TestGraphemeHitRoundTrip(t *testing.T) {
	// Widths: 10 px a cluster, as a shaper draws a cluster as one glyph
	// (marks, joiners and modifiers add nothing).
	width := func(rs []rune) float32 {
		if len(rs) == 0 {
			return 0
		}
		return 10 * float32(len(graphemeBounds(rs))-1)
	}
	for _, f := range graphemeFixtures {
		rs := []rune(strings.Join(f.chars, ""))
		bs := graphemeBounds(rs)
		legal := map[int]bool{}
		for _, b := range bs {
			legal[b] = true
		}
		x := func(i int) float32 { return width(rs[:i]) }
		for _, b := range bs {
			if got := hitBoundary(bs, 0, len(rs), x, x(b)); got != b {
				t.Errorf("%s: boundary %d drawn at %v hits %d", f.name, b, x(b), got)
			}
		}
		for px := float32(-5); px <= width(rs)+5; px += 0.5 {
			if got := hitBoundary(bs, 0, len(rs), x, px); !legal[got] {
				t.Fatalf("%s: x %v hit %d, inside a cluster", f.name, px, got)
			}
		}
	}
	// Wrapped mid-word at 25 px (two clusters a line): every line starts
	// and ends on a boundary, and hits on each line round-trip.
	rs := []rune(strings.Repeat("👨‍👩‍👧é", 3))
	bs := graphemeBounds(rs)
	legal := map[int]bool{}
	for _, b := range bs {
		legal[b] = true
	}
	lines := WrapLines(rs, 25, func(s string) float32 { return width([]rune(s)) })
	for _, ln := range lines {
		if !legal[ln.Start] || !legal[ln.End] {
			t.Fatalf("line [%d, %d) splits a cluster", ln.Start, ln.End)
		}
		x := func(i int) float32 { return ln.Xs[i-ln.Start] }
		for _, b := range bs {
			if b < ln.Start || b > ln.End {
				continue
			}
			if got := hitBoundary(bs, ln.Start, ln.End, x, x(b)); got != b && x(got) != x(b) {
				t.Errorf("line [%d, %d): boundary %d hits %d", ln.Start, ln.End, b, got)
			}
		}
	}
	if len(lines) != 3 {
		t.Errorf("%d lines, want 3 of two clusters", len(lines))
	}
}
