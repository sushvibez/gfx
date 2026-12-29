//go:build linux || windows

package workbench

import (
	"math"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/theme"
)

// TestRowTags: a row's tags follow its last line; those without room are
// counted, and a screen reader hears all of them.
func TestRowTags(t *testing.T) {
	w := open(t, Options{Project: t.TempDir()})
	w.frame()
	l := &w.s.panes[FilesID].pane.(*files).Rows
	long := strings.Repeat("words ", 40)
	rows := []Row{
		{Key: "a", Label: "first", More: []string{"few"}, Tags: []Tag{{Name: "red", Color: ui.RGB(0xd73a4a)}, {Name: "plain"}}},
		{Key: "b", Label: "second", More: []string{long}, Tags: []Tag{{Name: "one"}, {Name: "two"}, {Name: strings.Repeat("a very long tag ", 9)}, {Name: "four"}, {Name: "five"}}},
	}
	l.Fit, l.Build = true, func() []Row { return rows }
	w.frame()
	w.frame()
	if !w.node("red") || !w.node("plain") {
		t.Error("tags with room do not show")
	}
	if !w.node("one") || w.node("five") {
		t.Error("the long row shows the wrong tags")
	}
	if sc := l.list.Scroll(); sc.MaxX() != 0 {
		t.Errorf("it scrolls %v sideways", sc.MaxX())
	}
	if d := rows[1].describe(); !strings.HasSuffix(d, "four, five") {
		t.Errorf("it says %q", d)
	}
}

func contrastOf(a, b ui.RGBA) float64 {
	lum := func(c ui.RGBA) float64 {
		f := func(v float32) float64 {
			if v <= 0.04045 {
				return float64(v) / 12.92
			}
			return math.Pow((float64(v)+0.055)/1.055, 2.4)
		}
		return 0.2126*f(c.R) + 0.7152*f(c.G) + 0.0722*f(c.B)
	}
	x, y := lum(a), lum(b)
	return (max(x, y) + 0.05) / (min(x, y) + 0.05)
}

// TestTagColors: a word on a tag of any colour can be read in every theme.
func TestTagColors(t *testing.T) {
	for _, p := range theme.All() {
		c := p.Theme().Colors
		for _, hex := range []uint32{0xa2eeef, 0xfbca04, 0xffffff, 0x000000, 0xd73a4a, 0x0075ca, 0x5319e7, 0xcfd3d7, 0xe4e669, 0x0e8a16, 0xfef2c0, 0x1a1a1a} {
			back, line, text := tagColors(c, ui.RGB(hex))
			if got := contrastOf(text, back); got < tagContrast-0.01 {
				t.Errorf("%s, %06x: the word has %.1f", p.ID, hex, got)
			}
			if got := contrastOf(line, c.Panel); got < 1.59 {
				t.Errorf("%s, %06x: the edge has %.2f", p.ID, hex, got)
			}
		}
	}
}
