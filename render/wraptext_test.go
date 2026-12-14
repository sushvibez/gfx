//go:build !js

package render

import (
	"math/rand"
	"slices"
	"strings"
	"testing"

	"golang.org/x/image/font/gofont/goregular"

	"github.com/sushvibez/gfx/gpu"
)

// wrapByWords is the wrap rule written the plain way: words a space apart,
// a line as long as its whole text fits.
func wrapByWords(r *Renderer2D, f *Font, s string, maxWidth float32) []string {
	measure := func(s string) float32 { w, _ := r.MeasureText(f, s); return w }
	var lines []string
	for _, para := range strings.Split(s, "\n") {
		line, lineW := "", float32(0)
		for _, word := range strings.FieldsFunc(para, func(c rune) bool { return c == ' ' || c == '\t' }) {
			ww := measure(word)
			if line == "" {
				line, lineW = word, ww
				continue
			}
			space := measure(" ")
			if lineW+space+ww > maxWidth {
				cw := measure(line + " " + word)
				if cw > maxWidth {
					lines = append(lines, line)
					line, lineW = word, ww
					continue
				}
				lineW = cw - space - ww
			}
			line += " " + word
			lineW += space + ww
		}
		lines = append(lines, line)
	}
	return lines
}

func wrapFont(t testing.TB) (*Renderer2D, *Font) {
	device, queue := headlessDevice(t)
	r, err := New2D(device, queue, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.Release)
	f, err := r.NewFont(goregular.TTF, 14)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.Release)
	return r, f
}

// TestWrapTextBreaksWhereItShould checks WrapText against the plain rule
// over random text: odd spacing, tabs, blank lines, accents, no long words.
func TestWrapTextBreaksWhereItShould(t *testing.T) {
	r, f := wrapFont(t)
	rnd := rand.New(rand.NewSource(1))
	words := []string{"a", "to", "the", "wrap", "é", "naïve", "AVATAR", "cafe\u0301", "fi", "quick,", "–", "Ω"}
	gaps := []string{" ", " ", " ", " ", " ", "  ", "\t", "\n", "\n\n", " \n "}
	for i := 0; i < 3000; i++ {
		var b strings.Builder
		for n := rnd.Intn(30); n >= 0; n-- {
			if rnd.Intn(10) > 0 {
				b.WriteString(words[rnd.Intn(len(words))])
			}
			b.WriteString(gaps[rnd.Intn(len(gaps))])
		}
		s, w := b.String(), 60+rnd.Float32()*200
		if got, want := r.WrapText(f, s, w), wrapByWords(r, f, s, w); !slices.Equal(got, want) {
			t.Fatalf("%q at %v:\n got %q\nwant %q", s, w, got, want)
		}
	}
	// A box exactly as wide as its text holds it on one line.
	s := "a label sized to its own text"
	if w, _ := r.MeasureText(f, s); len(r.WrapText(f, s, w)) != 1 {
		t.Error("text wrapped in a box of its own width")
	}
}

// TestWrapTextLongWords: a word wider than the line is broken as often as it
// takes, each line as full as it can be, and nothing is lost.
func TestWrapTextLongWords(t *testing.T) {
	r, f := wrapFont(t)
	for _, word := range []string{strings.Repeat("w", 100), strings.Repeat("iW", 80), strings.Repeat("éΩ", 60), "ab", strings.Repeat("漢字", 40)} {
		for _, width := range []float32{1, 15, 40, 120, 333} {
			lines := r.WrapText(f, word, width)
			if got := strings.Join(lines, ""); got != word {
				t.Fatalf("at %v the word came back as %q", width, got)
			}
			for i, ln := range lines {
				rs := []rune(ln)
				if len(rs) == 0 {
					t.Errorf("at %v line %d is empty", width, i)
				}
				if w, _ := r.MeasureText(f, ln); w > width && len(rs) > 1 {
					t.Errorf("at %v line %q is %v wide", width, ln, w)
				}
				if i+1 < len(lines) {
					more := ln + string([]rune(lines[i+1])[:1])
					if w, _ := r.MeasureText(f, more); w <= width {
						t.Errorf("at %v line %q has room for one more", width, ln)
					}
				}
			}
		}
	}
	lines := r.WrapText(f, "on "+strings.Repeat("w", 30)+" off", 120)
	if lines[0] != "on" || !strings.HasSuffix(lines[len(lines)-1], " off") {
		t.Errorf("a long word among others: %q", lines)
	}
}

func TestWrapTextAllocs(t *testing.T) {
	r, f := wrapFont(t)
	s := strings.TrimSpace(strings.Repeat("words that wrap over lines ", 80))
	n := len(r.WrapText(f, s, 300))
	if got := testing.AllocsPerRun(20, func() { r.WrapText(f, s, 300) }); got > 10 {
		t.Errorf("%v allocations for %d lines, want only the slice's growth", got, n)
	}
}
