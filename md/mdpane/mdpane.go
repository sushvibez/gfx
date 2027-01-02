// Package mdpane shows Markdown files as pages in a workbench:
//
//	workbench.FileTool(mdpane.Viewer())
//
// Pictures come from the project's folder only: opening a file fetches
// nothing from the network and reads nothing elsewhere.
package mdpane

import (
	"errors"
	"net/url"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/md/mdrender"
	"github.com/sushvibez/gfx/md/mdui"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/syntax"
	"github.com/sushvibez/gfx/ui/theme"
	"github.com/sushvibez/gfx/ui/workbench"
)

// maxPage is the longest text that is laid out as one page.
const maxPage = 2 << 20

// textW is the widest a line of text gets.
const textW = 860

// Viewer is what to give to workbench.FileTool.
func Viewer() workbench.Viewer {
	return workbench.Viewer{Name: "page", Exts: []string{".md", ".markdown"}, Beside: true, New: func(d workbench.Document) (workbench.DocumentView, error) {
		p := &page{d: d}
		return p, p.Update(d.Data)
	}}
}

type page struct {
	d      workbench.Document
	view   *mdui.View
	images *mdrender.Images
	theme  theme.Theme // of view
	src    string
	scroll ui.ScrollState

	place
}

// FileMoved has the pictures and links beside the file found from its new
// place: see workbench.FileMover.
func (p *page) FileMoved(path string) {
	p.d.Path = path
	if err := p.Update([]byte(p.src)); err != nil { // what was shown can be
		p.d.Shell.Say(err.Error())
	}
}

// check says why a text can't be a page.
func check(data []byte) error {
	switch {
	case len(data) > maxPage:
		return errors.New("It is too long for a page.")
	case !utf8.Valid(data):
		return errors.New("It is not UTF-8.")
	}
	return nil
}

func (p *page) Update(data []byte) error {
	if err := check(data); err != nil {
		return err
	}
	p.src = strings.TrimPrefix(string(data), "\ufeff")
	if p.images != nil {
		p.images.Release()
	}
	p.images = mdrender.NewImages(filepath.Dir(p.d.Path))
	if p.images.Root = p.d.Project; p.images.Root == "" {
		p.images.Root = p.images.Base
	}
	p.view = nil
	return nil
}

// Look is how a Markdown page looks in a theme, at a size of its text.
func Look(t theme.Theme, size float32) mdui.Options {
	c, o := t.Colors, mdui.Light(size)
	if c.Dark {
		o = mdui.Dark(size)
	}
	o.Style.Text, o.Style.Muted, o.Style.Link, o.Style.Check = c.Text, c.Muted, c.Blue, c.Green
	o.Style.Code, o.Style.CodeBg = t.Kinds[syntax.Plain], t.Diff.Hunk
	o.Style.Rule, o.Style.HeaderBg = c.Outline, t.Diff.Hunk
	return o
}

func (p *page) make() {
	p.theme = p.d.Shell.Theme()
	o := Look(p.theme, 14.5)
	o.Images, o.OnLink = p.images, p.follow
	p.view = mdui.NewView(p.src, o)
	p.view.OnLayout = p.laid
	p.view.OnScroll = func(y float32) { p.scroll.Y = max(y-8, 0); p.d.Redraw() }
}

// follow opens a link: a file of the project here, a web page in the
// browser. Nothing else is started.
func (p *page) follow(dest string) {
	u, err := url.Parse(dest)
	switch {
	case err != nil:
	case u.Scheme == "http" || u.Scheme == "https":
		if err := app.OpenURL(dest); err != nil {
			p.d.Shell.Say("Could not open the browser: " + err.Error())
		}
		return
	case u.Scheme == "" && u.Host == "" && u.Path != "":
		path := filepath.Join(filepath.Dir(p.d.Path), filepath.FromSlash(u.Path))
		if rel, err := filepath.Rel(p.images.Root, path); err == nil && filepath.IsLocal(rel) {
			p.d.Shell.OpenFile(path)
			return
		}
		p.d.Shell.Say("That link leads out of the project: " + dest)
		return
	}
	p.d.Shell.Say("Nothing here opens " + dest)
}

func (p *page) View() ui.Element {
	p.track()
	if p.view == nil || p.theme != p.d.Shell.Theme() {
		p.make()
	}
	w := p.d.Shell.PaneWidth()
	if w <= 0 {
		w = textW
	}
	return ui.Scroll(&p.scroll).Grow().AutoHideBar().Children(
		ui.Div().Col().ItemsCenter().Padding(padTop, 28, padBottom, 28).Children(p.view.Element(max(min(w-56, textW), 80))))
}

// Selection is the selected text.
func (p *page) Selection() string {
	if p.view == nil {
		return ""
	}
	return p.view.Selection()
}

// EditAction: the page is only read, so its text can be selected and copied.
func (p *page) EditAction(a ui.EditAction) func() {
	if p.view == nil || a != ui.EditSelectAll && (a != ui.EditCopy || p.view.Selection() == "") {
		return nil
	}
	return func() { p.HandleKey(a.Key()) }
}

func (p *page) HandleKey(ev app.KeyEvent) bool {
	if !ev.Down || ev.Alt || p.view == nil {
		return false
	}
	h := p.scroll.ViewH()
	switch {
	case ev.Ctrl && (ev.Rune == 'c' || ev.Rune == 'C'):
		if s := p.view.Selection(); s != "" {
			app.SetClipboardText(s)
		}
		return true
	case ev.Ctrl && (ev.Rune == 'a' || ev.Rune == 'A'):
		p.view.SelectAll()
	case ev.Key == app.KeyHome:
		p.scroll.Y = 0
	case ev.Key == app.KeyEnd:
		p.scroll.Y = p.scroll.MaxY()
	case ev.Ctrl:
		return false
	case ev.Key == app.KeyUp:
		p.scroll.Y -= 40
	case ev.Key == app.KeyDown:
		p.scroll.Y += 40
	case ev.Key == app.KeyPageUp:
		p.scroll.Y -= h - 40
	case ev.Key == app.KeyPageDown:
		p.scroll.Y += h - 40
	default:
		return false
	}
	p.scroll.Y = min(max(p.scroll.Y, 0), p.scroll.MaxY())
	p.d.Redraw()
	return true
}

func (p *page) Close() error {
	p.images.Release()
	return nil
}
