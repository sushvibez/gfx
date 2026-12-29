package workbench

import (
	"fmt"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/theme"
)

// Tag is a short word in a colour of its own, such as a label that somebody has
// put on a thing. The colour can be any: the tag is drawn so that its word can
// be read in every theme.
type Tag struct {
	Name  string
	Color ui.RGBA // zero: grey
}

const (
	tagH    = 15
	tagPad  = 6
	tagPx   = 11
	tagGap  = 4
	tagMost = 160 // the widest
)

// Tag draws one.
func (s *Workbench) Tag(t Tag) *ui.DivEl {
	back, line, text := tagColors(s.colors, t.Color)
	return ui.Div().Row().H(tagH).Shrink().PadXY(tagPad, 0).Rounded(tagH/2).ItemsCenter().
		Bg(back).Border(1, line).Role(ui.RoleStaticText, t.Name).
		Children(ui.Text(s.elide(t.Name, tagMost*fontPx/tagPx), text).SizePx(tagPx))
}

// tagColors keeps the tag's hue. The word can be read on it, and its edge be
// seen on the panel, however pale or dark the colour is.
func tagColors(c Colors, col ui.RGBA) (back, line, text ui.RGBA) {
	if col.A == 0 {
		col = c.Muted
	}
	ink := ui.RGB(0x000000) // some themes' own text would be too pale
	if c.Dark {
		ink = ui.RGB(0xffffff)
	}
	back = theme.Mix(c.Panel, col, 0.2)
	return back, theme.Readable(theme.Mix(c.Panel, col, 0.45), ink, 1.6, c.Panel), theme.Readable(col, ink, tagContrast, back)
}

// tagContrast is a little more than the 4.5 of the guidelines: the letters are
// small.
const tagContrast = 5.5

func (s *Workbench) tagWidth(name string) float32 {
	return min(s.textWidth(name)*tagPx/fontPx, tagMost) + 2*tagPad
}

// tagLine is a dim text with tags after it. Tags without room are counted; the
// text gives way until a third of the line is left to it.
func (s *Workbench) tagLine(text string, tags []Tag, room float32) ui.Element {
	const more = 24 // of "+2"
	textW := s.textWidth(text) * 12 / fontPx
	left := room - min(textW, room/3) - tagGap
	n, used := 0, float32(0)
	for i, t := range tags {
		w := s.tagWidth(t.Name) + tagGap
		if i < len(tags)-1 {
			w += more
		}
		if used+w > left {
			break
		}
		if i < len(tags)-1 {
			w -= more
		}
		n, used = i+1, used+w
	}
	row := ui.Div().Row().CrossFill().H(moreH).Gap(tagGap).ItemsCenter()
	if n < len(tags) {
		used += more
	}
	if text != "" {
		row.Children(ui.Text(s.elide(text, (room-used-tagGap)*fontPx/12), s.colors.Muted).SizePx(12))
	}
	for _, t := range tags[:n] {
		row.Children(s.Tag(t))
	}
	if n < len(tags) {
		row.Children(ui.Text(fmt.Sprintf("+%d", len(tags)-n), s.colors.Muted).SizePx(tagPx))
	}
	return row
}
