//go:build !js

package ui

import (
	"fmt"
	"strings"
	"testing"
)

// pathRows is a list of n rows with 200-character paths in a narrow column.
func pathRows(n int) []string {
	rows := make([]string, n)
	for i := range rows {
		p := fmt.Sprintf("/home/user/projects/%03d/", i)
		rows[i] = (p + strings.Repeat("assets/textures/stone/", 10))[:196] + ".png"
	}
	return rows
}

// TestTruncateShapesFewRuns: cutting a label to its column must not shape
// every prefix of it, nor do it again every frame.
func TestTruncateShapesFewRuns(t *testing.T) {
	r, font := textRenderer(t)
	rows := pathRows(50)
	u := New(r, font, func() Element {
		col := Div().Col()
		for _, p := range rows {
			col.Children(Text(p, RGB(0)).W(180).Truncate())
		}
		return col
	})
	frame := func() { r.Begin(400, 1200); u.Frame(400, 1200) }
	first, _ := frameAllocs(1, frame)
	runs := shapedRuns(r)
	a, b := frameAllocs(20, frame)
	t.Logf("50 rows: %d runs shaped and %d allocations in the first frame, then %d allocations and %d bytes a frame", runs, first, a, b)
	// The full path, the text drawn and the probes for the cut.
	if max := 50 * 12; runs > max {
		t.Errorf("the first frame shaped %d runs, want at most %d", runs, max)
	}
	if got := shapedRuns(r); got != runs {
		t.Errorf("later frames shaped %d more runs, want none", got-runs)
	}
	if a > 50*6 {
		t.Errorf("%d allocations a frame, want at most 6 a row", a)
	}
}

// cutCorpus is text the cut must agree with the old one on, and text where
// it may differ by dropping part of a character.
var cutCorpus = []string{
	"", "a", "AVAVAV Tomato, Yo. WAVE To We AWAY",
	"/home/user/projects/012/assets/textures/stone/wall_diffuse_4096.png",
	"the quick  brown fox\tjumps   over the lazy dog",
	"crème brûlée à la façon de l'Élysée", "naïve",
	"ééé café à́̂ ẓ",
	"日本語のテキストと中文字符和한국어", "👩‍👩‍👧‍👦 family 👍🏽 ok 🇫🇷🇩🇪🇯🇵 flags", "Привет, мир — Ελλάδα",
	// © and ® joined: one character of two glyphs the test font has.
	"ab©\u200d®cd™\u200d©\u200d®ef",
	"iiiiiiiiiiiiiiiiiiiiWWWWWWWWWWWWWWWWWWWW", "WWWWWWWWWWWWWWWWWWWWiiiiiiiiiiiiiiiiiiii",
	"bad \xff\xfe bytes \xc3", "tab\tand‍zwj‌", "trailing spaces      ",
}

// TestTruncateMatchesOneByOne: the cut is the one that trying every prefix
// from the longest down gives, moved back to a character boundary when that
// one splits a character.
func TestTruncateMatchesOneByOne(t *testing.T) {
	r, font := textRenderer(t)
	ctx := &Context{R: r, Font: font}
	width := func(s string) float32 { w, _ := r.MeasureText(font, s); return w }
	cuts, split := 0, 0
	for _, s := range cutCorpus {
		runes := []rune(s)
		for w := float32(0); w < width(s)+10; w += 1.7 {
			for _, ell := range []string{"…", ""} {
				n := len(runes)
				for n > 0 && width(string(runes[:n])) > w-width(ell) {
					n--
				}
				if snapDown(runes, n) != n {
					split++
				}
				want := string(runes[:snapDown(runes, n)]) + ell
				cuts++
				// Through runes: invalid bytes are drawn as U+FFFD either way.
				if got := ctx.truncateLabel(font, s, w, ell == ""); string([]rune(got)) != want {
					t.Errorf("label %q at %v: %q, want %q", s, w, got, want)
				}
			}
			want := s
			for n := len(runes); n >= 0; n-- {
				if width(string(runes[:n]))+width("…") <= w {
					want = string(runes[:snapDown(runes, n)]) + "…"
					break
				}
			}
			if got := ctx.truncateLine(font, s, w); string([]rune(got)) != string([]rune(want)) {
				t.Errorf("line %q at %v: %q, want %q", s, w, got, want)
			}
		}
	}
	t.Logf("%d cuts, %d of them moved off the middle of a character", cuts, split)
	if split == 0 {
		t.Error("no cut fell inside a character: the corpus does not cover that")
	}
}

// TestLongestFit: every answer, from every guess.
func TestLongestFit(t *testing.T) {
	for n := 0; n <= 20; n++ {
		for want := 0; want <= n; want++ {
			for guess := -3; guess <= n+3; guess++ {
				got := longestFit(n, guess, func(k int) bool {
					if k < 1 || k > n {
						t.Fatalf("asked about %d of %d", k, n)
					}
					return k <= want
				})
				if got != want {
					t.Fatalf("longestFit(%d, guess %d) = %d, want %d", n, guess, got, want)
				}
			}
		}
	}
}

// TestFitCacheBounded: a column dragged through ever new widths does not
// grow the cache without end, and what is drawn every frame stays in it.
func TestFitCacheBounded(t *testing.T) {
	var c fitCache
	for i := 0; i < 10*fitCacheSize; i++ {
		c.get(fitKey{w: float32(i)}, func() string { return "x" })
		c.get(fitKey{s: "kept"}, func() string {
			if i > 0 {
				t.Fatalf("a cut asked for every time was dropped at %d", i)
			}
			return "y"
		})
	}
	if n := len(c.young) + len(c.old); n > 2*fitCacheSize {
		t.Fatalf("%d cuts remembered, want at most %d", n, 2*fitCacheSize)
	}
}
