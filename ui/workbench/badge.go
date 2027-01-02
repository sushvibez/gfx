package workbench

import (
	"errors"

	"github.com/sushvibez/gfx/ui"
)

// badge is an icon of a few letters on a rounded ground of its own colour: for
// things that a name or a drawing would not tell apart at a glance.
type badge struct {
	letters string
	ground  ui.RGBA
}

var badges = map[string]badge{}

// RegisterBadge adds an icon of up to three letters, white on a colour, for every
// workbench of the program. It is used like other icons, by its name, and keeps
// its colour everywhere. A colour of a luminance of 0.13 to 0.18 is readable and
// can be seen in every theme.
func RegisterBadge(name, letters string, ground ui.RGBA) error {
	if n := len([]rune(letters)); name == "" || n == 0 || n > 3 {
		return errors.New("workbench: a badge has a name and one to three letters")
	}
	badges[name] = badge{letters, ground}
	return nil
}

// view draws it size high. It is a little wider than that, which the icons around
// it do not see: names below each other stay in line.
func (b badge) view(size, alpha float32) ui.Element {
	ink, ground := ui.RGB(0xffffff), b.ground
	ink.A, ground.A = alpha, ground.A*alpha
	w := size * 1.25
	if len([]rune(b.letters)) > 2 {
		w = size * 1.35
	}
	return ui.Div().AnchorMode().Size(size, size).Children(at(
		ui.Div().Size(w, size).Rounded(size*0.28).Bg(ground).JustifyCenter().ItemsCenter().
			Children(ui.Text(b.letters, ink).SizePx(float64(size)*0.62).FontFamily(familySemibold)),
		(size-w)/2, 0))
}
