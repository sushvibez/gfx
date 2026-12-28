package workbench

import "github.com/sushvibez/gfx/ui"

// Sign is a small mark beside a name. The kinds differ in shape as well as in
// colour. Say in words beside it, or in a tip, what it stands for.
type Sign uint8

const (
	NoSign Sign = iota
	// Waits, a filled dot: something needs the user.
	Waits
	// News, a ring: something is there that the user has not looked at yet.
	News
)

const signSize = 8

// Sign draws one, 8 by 8.
func (s *Workbench) Sign(x Sign) ui.Element {
	d := ui.Div().Size(signSize, signSize)
	switch x {
	case Waits:
		d.Rounded(signSize / 2).Bg(s.colors.Yellow)
	case News:
		d.Rounded(signSize/2).Border(2, s.colors.Blue)
	}
	return d
}

// sign is what there is to say about a project in the window.
func (w *Window) sign(path string) (string, Sign) {
	if text, ok := w.attention(path); ok {
		return text, Waits
	}
	if w.o.News != nil && path != "" {
		if text, ok := w.o.News(path); ok {
			return text, News
		}
	}
	return "", NoSign
}

// others is the most pressing sign of the projects that do not show.
func (w *Window) others() Sign {
	out := NoSign
	for _, p := range w.list {
		if p == w.cur {
			continue
		}
		switch _, x := w.sign(p.path); x {
		case Waits:
			return x
		case News:
			out = x
		}
	}
	return out
}
