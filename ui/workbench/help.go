package workbench

import (
	"path/filepath"
	"strings"

	"github.com/sushvibez/gfx/ui"
)

// showKeys lists the commands that have keys.
func (s *Workbench) showKeys() {
	var scroll ui.ScrollState
	s.Ask("Keys", "", "Close", func() {})
	s.dialog.view = func(w float32) ui.Element {
		c := s.colors
		page := ui.Div().Col().W(w - 12)
		for _, id := range s.cmdOrder {
			keys := s.keymap.Text(id)
			if keys == "" {
				continue
			}
			title := strings.TrimSuffix(s.commands[id].Title, "...")
			page.Children(ui.Div().Row().Size(w-12, 26).ItemsCenter().Role(ui.RoleListItem, title+": "+keys).Children(
				s.text(s.elide(title, w-12-s.textWidth(keys)-24), c.Text), ui.Div().Grow(), s.text(keys, c.Muted)))
		}
		col := ui.Div().Col().W(w).Gap(10)
		if s.cfg.dir != "" {
			col.Children(ui.Wrapped("To change some, write them into this file, as in {\"file.save\": [\"Ctrl+S\"]}. They hold from the next start.", c.Muted, w).SizePx(12),
				ui.Wrapped(s.fold(filepath.Join(s.cfg.dir, "keymap.json"), w-4), c.Muted, w).SizePx(12))
		}
		return col.Children(ui.Scroll(&scroll).W(w).FitWindow(150).BarColor(barColor).Children(page))
	}
}

func (s *Workbench) showAbout() {
	text := "Version " + s.opts.Version
	if s.opts.Version == "" {
		text = "This one has no version."
	}
	if s.opts.About != "" {
		text += "\n" + s.opts.About
	}
	s.Ask("About "+s.opts.Name, text, "Close", func() {})
	s.dialog.single = true
}
