package theme

import (
	"fmt"
	"math"
	"sort"
	"testing"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/syntax"
)

func over(top, under ui.RGBA) ui.RGBA { return Mix(under, top, top.A) }

// pair is a colour on a ground as the window draws them, and what it needs:
// 4.5 for text to be read, 3 for icons, lines, hints and coloured text.
type pair struct {
	name     string
	fg, bg   ui.RGBA
	min, own float64 // own: for our own themes
}

func pairs(t Theme) []pair {
	var out []pair
	add := func(name string, fg, bg ui.RGBA, min, own float64) { out = append(out, pair{name, fg, bg, min, own}) }
	c := t.Colors
	surfaces := map[string]ui.RGBA{"back": c.Back, "panel": c.Panel, "popup": c.Popup, "row": c.Row, "focused row": c.RowFocus, "popup row": c.PopupRow,
		"idle tab": c.TabIdle, "hovered popup": over(c.Hover, c.Popup), "hovered panel": over(c.Hover, c.Panel), "hovered back": over(c.Hover, c.Back)}
	for where, bg := range surfaces {
		add("text on "+where, c.Text, bg, 4.5, 7)
		add("muted on "+where, c.Muted, bg, 3, 4.5)
		add("icon on "+where, c.Icon, bg, 3, 3)
		add("faint on "+where, c.Faint, bg, 3, 3)
	}
	for where, bg := range map[string]ui.RGBA{"back": c.Back, "panel": c.Panel, "popup": c.Popup, "row": c.Row} {
		for name, fg := range map[string]ui.RGBA{"red": c.Red, "yellow": c.Yellow, "green": c.Green, "blue": c.Blue} {
			add(name+" on "+where, fg, bg, 3, 4.5)
		}
	}
	for where, bg := range map[string]ui.RGBA{"panel": c.Panel, "popup": c.Popup, "row": c.Row, "focused row": c.RowFocus, "idle tab": c.TabIdle,
		"hovered panel": over(c.Hover, c.Panel)} {
		for name, fg := range map[string]ui.RGBA{"new": c.New, "changed": c.Changed, "conflict": c.Conflict} {
			add(name+" on "+where, fg, bg, 3, 4.5)
		}
	}
	for where, bg := range map[string]ui.RGBA{"back": c.Back, "panel": c.Panel, "popup": c.Popup, "row": c.Row} {
		add("hot on "+where, c.Hot, over(c.HotBack, bg), 3, 3)
		add("hot red on "+where, c.HotRed, over(c.HotRedBack, bg), 3, 3)
		add("hot green on "+where, c.HotGreen, over(c.HotGreenBack, bg), 3, 3)
	}
	for where, bg := range map[string]ui.RGBA{"focused row": c.RowFocus, "open tool": c.RailOpen} {
		add("hot on "+where, c.Hot, bg, 3, 3)
	}
	add("text on the accent", c.OnAccent, c.Accent, 3, 4.5)
	add("the accent on a panel", c.Accent, c.Panel, 3, 3)
	add("chip", c.ChipText, c.Chip, 4.5, 4.5)
	add("tip", c.TipText, c.Tip, 4.5, 4.5)
	code := map[string]ui.RGBA{"panel": c.Panel, "added": t.Diff.Added, "removed": t.Diff.Removed, "hunk": t.Diff.Hunk}
	for where, bg := range code {
		for k := range t.Kinds {
			min := 3.0
			if k == int(syntax.Plain) {
				min = 4.5
			}
			add(fmt.Sprintf("code %d on %s", k, where), t.Kinds[k], bg, min, 4.5)
		}
	}
	for where, bg := range map[string]ui.RGBA{"selected": c.Select, "found": c.Found, "found now": c.FoundNow,
		"added part": t.Diff.AddedPart, "removed part": t.Diff.RemovedPart} {
		add("code text on "+where, t.Kinds[syntax.Plain], bg, 4.5, 4.5)
	}
	for i, l := range t.Lanes {
		add(fmt.Sprintf("lane %d", i), ui.RGB(l), c.Panel, 3, 3)
	}
	back := ui.RGB(t.Term.Back)
	add("terminal text", ui.RGB(t.Term.Text), back, 4.5, 7)
	add("terminal text selected", ui.RGB(t.Term.Text), ui.RGB(t.Term.Select), 3, 4.5)
	for i, x := range t.Term.Ansi {
		if i == 0 && t.Dark || (i == 7 || i == 15) && !t.Dark {
			continue // black on dark, white on light: no program expects to see it
		}
		add(fmt.Sprintf("terminal %d", i), ui.RGB(x), back, 3, 4.5)
	}
	return out
}

// except are the places where a published theme is hard to read and has nothing
// better among its own colours, with the contrast there: it must not get worse.
// Nothing in the window is told by such a colour alone; there is a word, a sign
// or a letter with it.
var except = map[string]map[string]float64{
	"catppuccin-mocha": {
		"terminal 8": 2.46,
	},
	"catppuccin-latte": {
		"code 1 on removed":  2.96,
		"code 10 on added":   2.97,
		"code 10 on removed": 2.81,
		"code 3 on added":    2.97,
		"code 3 on removed":  2.81,
		"code 4 on removed":  2.95,
		"code 5 on removed":  2.95,
		"green on row":       2.83,
		"terminal 10":        2.48,
		"terminal 11":        1.91,
		"terminal 13":        1.94,
		"terminal 14":        2.80,
		"terminal 2":         2.96,
		"terminal 3":         2.31,
		"terminal 5":         2.34,
		"yellow on row":      2.97,
	},
	"gruvbox-dark": {
		"terminal 1": 2.69,
	},
	"gruvbox-light": {
		"terminal 0": 1.00,
		"terminal 2": 2.73,
		"terminal 3": 2.19,
		"terminal 6": 2.80,
	},
	"solarized-dark": {
		"code 1 on added":         2.97,
		"code 11 on added":        2.86,
		"code 11 on hunk":         2.94,
		"code 4 on added":         2.91,
		"code 4 on hunk":          2.99,
		"code 9 on added":         2.87,
		"code 9 on hunk":          2.95,
		"code text on added part": 4.02,
		"code text on found now":  4.37,
		"red on back":             2.81,
		"red on popup":            2.81,
		"red on row":              2.81,
		"terminal 10":             2.79,
		"terminal 8":              1.00,
	},
	"solarized-light": {
		"code 10 on added":   2.70,
		"code 10 on hunk":    2.77,
		"code 10 on panel":   2.97,
		"code 10 on removed": 2.58,
		"code 3 on added":    2.66,
		"code 3 on hunk":     2.73,
		"code 3 on panel":    2.93,
		"code 3 on removed":  2.54,
		"code 6 on removed":  2.96,
		"code 8 on removed":  2.96,
		"green on back":      2.62,
		"green on panel":     2.97,
		"green on popup":     2.97,
		"green on row":       2.62,
		"lane 1":             2.97,
		"lane 3":             2.93,
		"terminal 12":        2.93,
		"terminal 14":        2.48,
		"terminal 2":         2.97,
		"terminal 3":         2.98,
		"terminal 6":         2.93,
	},
	"nord": {
		"terminal 8": 1.69,
	},
	"rose-pine-dawn": {
		"code 5 on added":   2.73,
		"code 5 on hunk":    2.95,
		"code 5 on removed": 2.80,
		"code 8 on added":   2.73,
		"code 8 on hunk":    2.95,
		"code 8 on removed": 2.80,
		"terminal 0":        1.10,
		"terminal 11":       2.05,
		"terminal 14":       2.60,
		"terminal 3":        2.05,
		"terminal 6":        2.60,
		"terminal 8":        2.73,
	},
	"dracula": {
		"code 1 on added":   2.37,
		"code 1 on hunk":    2.69,
		"code 1 on removed": 2.62,
	},
	"alucard": {
		"terminal 0": 1.00,
	},
	"tokyo-night": {
		"terminal 8": 1.91,
	},
	"tokyo-night-day": {
		"chip":                      3.99,
		"code 0 on added":           4.03,
		"code 0 on hunk":            4.30,
		"code 0 on removed":         3.99,
		"code text on added part":   3.41,
		"code text on found":        3.99,
		"code text on found now":    3.52,
		"code text on removed part": 3.33,
		"code text on selected":     3.28,
		"faint on hovered back":     2.88,
		"icon on hovered back":      2.77,
		"muted on hovered back":     2.77,
		"terminal 0":                1.58,
		"terminal 12":               2.61,
		"terminal 13":               2.80,
		"terminal 8":                1.85,
		"terminal 9":                2.53,
		"text on back":              3.99,
		"text on focused row":       3.99,
		"text on hovered back":      3.51,
		"text on hovered panel":     3.97,
		"text on hovered popup":     3.97,
		"text on idle tab":          4.25,
		"text on row":               3.99,
	},
}

// TestPopupRow: the row under the pointer shows in every theme.
func TestPopupRow(t *testing.T) {
	for _, p := range All() {
		if c := p.Theme().Colors; apart(c.PopupRow, c.Popup) < seen {
			t.Errorf("%s: a menu's row under the pointer looks like the menu, %.3f apart", p.ID, apart(c.PopupRow, c.Popup))
		}
	}
}

// TestHot: an icon under the pointer has another colour than before, and what
// stops or removes another one than the rest, in every theme.
func TestHot(t *testing.T) {
	for _, p := range All() {
		c := p.Theme().Colors
		for name, x := range map[string][2]ui.RGBA{"icon": {c.Hot, c.Icon}, "red": {c.Hot, c.HotRed}, "green and red": {c.HotGreen, c.HotRed}} {
			if d := apart(x[0], x[1]); d < 0.08 {
				t.Errorf("%s: %s is %.3f apart", p.ID, name, d)
			}
		}
	}
}

// TestMarks: new, changed and in conflict are told apart, and from plain
// names, in every theme.
func TestMarks(t *testing.T) {
	for _, p := range All() {
		c := p.Theme().Colors
		list := map[string]ui.RGBA{"new": c.New, "changed": c.Changed, "conflict": c.Conflict, "text": c.Text}
		for a, x := range list {
			for b, y := range list {
				if a < b && apart(x, y) < 0.08 {
					t.Errorf("%s: %s and %s are %.3f apart", p.ID, a, b, apart(x, y))
				}
			}
		}
	}
}

// TestContrast holds every theme against what is needed to read it.
func TestContrast(t *testing.T) {
	for _, p := range All() {
		th := p.Theme()
		low, lowest := math.Inf(1), ""
		list := pairs(th)
		sort.Slice(list, func(i, j int) bool { return list[i].name < list[j].name })
		for _, x := range list {
			got := contrast(x.fg, x.bg)
			if got < low {
				low, lowest = got, x.name
			}
			want := x.min
			if p.From == "" {
				want = x.own
			}
			if e, ok := except[p.ID][x.name]; ok {
				if got >= want {
					t.Errorf("%s: %s is no exception, %.2f", p.ID, x.name, got)
				}
				want = e - 0.005
			}
			if got < want {
				t.Errorf("%s: %q: %.2f, want %.2f", p.ID, x.name, got, want)
			}
		}
		t.Logf("%-18s lowest %.2f, %s", p.ID, low, lowest)
	}
}

func TestThemes(t *testing.T) {
	names, ids := map[string]bool{}, map[string]bool{}
	for _, p := range All() {
		if p.ID == "" || p.Name == "" || ids[p.ID] || names[p.Name] {
			t.Errorf("%q %q", p.ID, p.Name)
		}
		ids[p.ID], names[p.Name] = true, true
		if back := ui.RGB(p.Panel); contrast(back, ui.RGB(0xffffff)) > contrast(back, ui.RGB(0)) != p.Dark {
			t.Errorf("%s: dark is %v", p.ID, p.Dark)
		}
		if p.From == "" {
			for _, x := range []uint32{p.Back, p.Panel, p.Popup, p.Line, p.Outline, p.Row, p.Text, p.Muted, p.Faint, p.Term.Back} {
				if x>>16 != x>>8&255 || x>>16 != x&255 {
					t.Errorf("%s: %06x is not neutral", p.ID, x)
				}
			}
		}
	}
	for _, dark := range []bool{true, false} {
		if p, ok := Find(All(), Default(dark)); !ok || p.Dark != dark {
			t.Error("no theme to begin with")
		}
	}
}
