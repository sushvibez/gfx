package workbench

import (
	"github.com/sushvibez/gfx/ui"
)

// A picture of buttons shows them where they can't be seen yet, such as in the card of a
// tour (TourStep.Picture). It is drawn from the looks that the real ones are made of, so
// it has their icons, the theme and the scale. It can't be clicked.

// Face is what an icon button shows, and its name.
type Face struct{ Icon, Name string }

// Look is a button in a picture.
type Look struct {
	El   ui.Element
	Name string // below it, for one that does not say it itself
	Pale bool   // it is there only to show what is around the others
}

// FilesButtons are the buttons of the files' tool window in a repository.
var FilesButtons = []Face{{"info", "What the Git marks mean"}, {"collapse", "Collapse all"}, {"refresh", "Refresh"}}

// IconLook is how a pane's icon button looks, on or off, without what it does.
func (s *Workbench) IconLook(icon string, on bool) *ui.DivEl {
	b, color := ui.Div().Size(26, 26).Rounded(5).JustifyCenter().ItemsCenter(), s.colors.Icon
	if on {
		b.Bg(s.colors.RowFocus)
		color = s.colors.Text
	}
	return b.Children(Icon(icon, 18, color))
}

// IconHover gives an icon button the theme's accent under the pointer: the icon,
// and a soft surface behind it. One that is on keeps the surface that says so.
func (s *Workbench) IconHover(b *ui.DivEl, on bool) *ui.DivEl {
	if b.HoverIcon(s.colors.Hot); !on {
		b.HoverBg(s.colors.HotBack)
	}
	return b
}

// hoverOf is IconHover for an icon of a colour that says what it does, which it
// keeps.
func (s *Workbench) hoverOf(b *ui.DivEl, icon ui.RGBA) *ui.DivEl {
	c := s.colors
	switch icon {
	case c.Green:
		return b.HoverIcon(c.HotGreen).HoverBg(c.HotGreenBack)
	case c.Red:
		return b.HoverIcon(c.HotRed).HoverBg(c.HotRedBack)
	}
	return s.IconHover(b, false)
}

// BranchLook is how a branch looks in the title bar.
func (s *Workbench) BranchLook(name string) *ui.DivEl {
	return pillLook().Children(s.branchParts(name)...)
}

func pillLook() *ui.DivEl {
	return ui.Div().Row().H(railBtn).Padding(0, 6, 0, 8).Gap(6).Rounded(6).ItemsCenter()
}

func (s *Workbench) branchParts(name string) []ui.Element {
	return []ui.Element{Icon("git", 16, s.colors.Muted), s.text(name, s.colors.Text), Icon("down", 16, s.colors.Muted)}
}

// Faces are icon buttons for a picture, with their names.
func (s *Workbench) Faces(list ...Face) (out []Look) {
	for _, f := range list {
		out = append(out, Look{El: s.IconLook(f.Icon, false), Name: f.Name})
	}
	return out
}

// ButtonPicture is a row of buttons, or several rows where one has no room. name is all
// that a screen reader says of it.
func (s *Workbench) ButtonPicture(name string, list ...Look) *ui.DivEl {
	const size, widest = 11.5, 92
	c := s.colors
	row := ui.Div().Row().CrossFill().Wrap().Gap(4).PadXY(6, 7).Rounded(6).Bg(c.Panel).Border(1, c.Line).
		Access(ui.Access{Role: ui.RoleImage, Name: name, Whole: true, Checked: -1, Expanded: -1})
	for _, x := range list {
		e := ui.Div().Col().Gap(1).ItemsCenter().Children(x.El)
		if x.Name != "" {
			w := min(s.textWidth(x.Name)*size/fontPx+3, widest)
			e.Children(ui.Wrapped(x.Name, c.Muted, w).SizePx(size).Center())
		}
		if x.Pale {
			e.Opacity(0.4)
		}
		row.Children(e)
	}
	return row
}
