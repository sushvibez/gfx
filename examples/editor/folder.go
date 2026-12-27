//go:build linux || windows || js

package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/folder"
	"github.com/sushvibez/gfx/core/search"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
	"github.com/sushvibez/gfx/ui/results"
)

// tree is what the editor does with a folder: a file opened by a few letters
// of its name, and find and replace in all of them.
type tree struct {
	root string
	list *folder.List
	mode mode
	// inList says that the list of results has the keyboard, if no field has.
	inList bool

	name   *ui.InputState // quick open
	best   []folder.Found
	at     int // the chosen one
	recent []string

	query, with, which *ui.InputState
	how                search.Options
	results            *results.View
	panel              *ui.DivEl
	request            search.Request // of what is listed
	stop               context.CancelFunc
	busy               bool // it is replacing
	says               string
}

type mode int

const (
	closed mode = iota
	quick
	finding
	replacing
)

func (e *editor) openFolder(root string) error {
	root, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	c := e.t.Colors
	f := &tree{root: root, name: ui.NewInput(""), query: ui.NewInput(""), with: ui.NewInput(""), which: ui.NewInput(""),
		stop: func() {}}
	f.list = folder.NewList(root, folder.Options{}, func() { e.post(e.rank) })
	f.results = results.New(results.Options{Redraw: e.redraw, Style: results.Style{Family: "monospace", Size: 13,
		Text: c.Text, Muted: c.Muted, Row: c.Row, RowFocus: c.RowFocus, Hover: c.Hover, Found: c.Found,
		Removed: e.t.Diff.RemovedPart, New: e.t.Diff.AddedPart, Bar: c.Press},
		Open: func(path string, m search.Match) { e.goTo(path, m.Line, m.Column) }})
	f.name.OnEdit(func(string) { f.at = 0; e.rank() })
	f.name.OnSubmit(func(string) { e.take() })
	f.name.OnCancel(func() { e.show(closed) })
	for _, s := range []*ui.InputState{f.query, f.with, f.which} {
		s.OnSubmit(func(string) { e.find() })
		s.OnCancel(func() { e.show(closed) })
	}
	e.tree = f
	return nil
}

func (f *tree) close() {
	f.stop()
	f.list.Close()
}

// show changes what is open beside the text, and gives it the keyboard.
func (e *editor) show(m mode) {
	f := e.tree
	f.mode, f.inList = m, false
	switch m {
	case closed:
		f.stop()
		if e.ui != nil {
			e.ui.Focus(nil)
		}
	case quick:
		f.name.SetText("")
		f.at = 0
		e.rank()
		f.name.RequestFocus()
	default:
		f.results.Replacing = m == replacing
		f.query.SelectAll()
		f.query.RequestFocus()
	}
	e.redraw()
}

// typing reports whether a field has the keyboard, or is about to.
func (f *tree) typing() bool {
	switch f.mode {
	case quick:
		return true
	case finding, replacing:
		return f.query.HasFocus() || f.with.HasFocus() || f.which.HasFocus()
	}
	return false
}

// key takes the keys that are for the folder and not for the text.
func (e *editor) key(k app.KeyEvent) bool {
	f := e.tree
	if f == nil || !k.Down {
		return false
	}
	if q := unicode.ToLower(k.Rune); k.Ctrl && !k.Alt && (q == 'p' && !k.Shift || k.Shift && (q == 'f' || q == 'h')) {
		e.show(map[rune]mode{'p': quick, 'f': finding, 'h': replacing}[q])
		return true
	}
	if f.typing() {
		switch {
		case f.mode == quick && (k.Key == app.KeyDown || k.Key == app.KeyUp):
			step := 1
			if k.Key == app.KeyUp {
				step = -1
			}
			f.at = min(max(f.at+step, 0), max(len(f.best)-1, 0))
			e.redraw()
		case f.mode != quick && k.Key == app.KeyDown && e.ui != nil:
			e.ui.Focus(nil)
			f.inList = true
			f.results.HandleKey(k)
		}
		return true // the field gets it from the window
	}
	if k.Key == app.KeyEscape && f.inList {
		e.show(closed)
		return true
	}
	return f.inList && f.results.HandleKey(k)
}

// press says where the keyboard goes after a click.
func (e *editor) press(y float32) {
	if f := e.tree; f != nil && f.mode >= finding && f.panel != nil {
		f.inList = y >= f.panel.Rect().Y
	}
}

// ---- quick open -----------------------------------------------------------------

func (e *editor) rank() {
	f := e.tree
	names, _, _ := f.list.Files()
	if names == nil || f.mode != quick {
		return
	}
	text, _, _ := folder.ParseQuery(f.name.Text.Get())
	f.best, _ = names.Find(text, f.recent, 12)
	f.at = min(f.at, max(len(f.best)-1, 0))
	e.redraw()
}

func (e *editor) take() {
	f := e.tree
	_, line, column := folder.ParseQuery(f.name.Text.Get())
	if len(f.best) > 0 {
		e.goTo(f.best[f.at].Path, line, column)
	}
	e.show(closed)
}

// goTo opens a file of the folder at a line, or stays where it was with 0.
func (e *editor) goTo(rel string, line, column int) {
	path := filepath.Join(e.tree.root, filepath.FromSlash(rel))
	place := func() {
		if line > 0 {
			t := e.doc.Buffer().Text()
			i := min(line, t.Lines()) - 1
			at := t.LineStart(i)
			s := t.Line(i)
			for ; column > 1 && s != ""; column-- {
				_, n := utf8.DecodeRuneInString(s)
				at, s = at+n, s[n:]
			}
			e.view.Select(at, at)
		}
		e.redraw()
	}
	if path == e.path {
		place()
		return
	}
	if e.path != "" && (e.doc.Dirty() || e.saving > 0) {
		e.message = "Save this file first."
		e.redraw()
		return
	}
	e.opening++
	turn := e.opening
	go func() {
		d, err := codeview.OpenDoc(path, largest)
		e.post(func() {
			switch {
			case turn != e.opening: // another one was chosen meanwhile
			case err != nil:
				e.message = err.Error()
			case e.path != "" && (e.doc.Dirty() || e.saving > 0): // typed meanwhile
				e.message = "Save this file first."
			default:
				e.unwatch()
				e.path, e.doc, e.gone, e.message = path, d, false, ""
				e.view.SetSource(d)
				e.watch()
				f := e.tree
				f.recent = slices.DeleteFunc(f.recent, func(p string) bool { return p == rel })
				f.recent = append([]string{rel}, f.recent[:min(len(f.recent), 20)]...)
				place()
			}
		})
	}()
}

// ---- find and replace -----------------------------------------------------------

// unsaved gives the search the text on the screen where that is not saved.
// It is called on other goroutines, so it has a text of its own.
func (e *editor) unsaved() func(string) (string, bool) {
	path, text, dirty := e.path, e.doc.Buffer().Text(), e.doc.Dirty()
	return func(p string) (string, bool) {
		if !dirty || p != path {
			return "", false
		}
		return text.String(), true
	}
}

func (e *editor) find() {
	f := e.tree
	if f.busy {
		return
	}
	f.stop()
	f.results.Clear()
	f.says = ""
	defer e.redraw()
	pattern, err := search.Compile(f.query.Text.Get(), f.how)
	if err != nil {
		f.says = err.Error()
		return
	}
	filter, err := folder.ParseFilter(f.which.Text.Get())
	if err != nil {
		f.says = err.Error()
		return
	}
	f.request = search.Request{Root: f.root, Pattern: pattern, Files: folder.Options{Filter: filter}, Current: e.unsaved()}
	if f.mode == replacing {
		with := f.with.Text.Get()
		f.request.Replace = &with
	}
	ctx, stop := context.WithCancel(context.Background())
	f.stop = stop
	f.says = "Searching…"
	request := f.request
	go func() {
		sum, err := search.Run(ctx, request, func(file search.File) {
			e.post(func() {
				if ctx.Err() == nil { // not of a search before
					f.results.Add(file)
				}
			})
		})
		e.post(func() {
			if ctx.Err() == nil {
				f.says = said(sum, err)
			}
		})
	}()
}

// said is the end of a search in words, with what is missing.
func said(s search.Summary, err error) string {
	out := fmt.Sprintf("%d found in %d of %d files", s.Matches, s.Files, s.Searched)
	if s.Limited || s.Walk.Limited {
		out += ", there are more"
	}
	if n := s.Large + s.Failed + s.Walk.Failed + s.Walk.Online; n > 0 {
		out += fmt.Sprintf("; %d not read", n)
	}
	if err != nil {
		out += ": " + err.Error()
	}
	return out
}

func (e *editor) replace() {
	f := e.tree
	if f.busy || f.request.Replace == nil || f.results.Chosen() == 0 {
		return
	}
	f.stop() // the search, if it goes on
	f.busy, f.says = true, "Replacing…"
	request, list := f.request, slices.Clone(f.results.Files())
	for i := range list { // the boxes stay in use
		list[i].Matches = slices.Clone(list[i].Matches)
	}
	request.Current = e.unsaved()
	go func() {
		out := search.Apply(context.Background(), request, list)
		e.post(func() { e.replaced(out) })
	}()
}

func (e *editor) replaced(out search.Outcome) {
	f := e.tree
	places, files := 0, len(out.Written)
	for _, w := range out.Written {
		places += w.Places
	}
	for _, c := range out.Open {
		if filepath.Join(f.root, filepath.FromSlash(c.Path)) != e.path || !c.Fits(e.doc.String()) {
			out.Failed = append(out.Failed, search.Failure{Path: c.Path, Err: search.ErrStale})
			continue
		}
		e.doc.Buffer().Edit(textbuf.Other, nil, nil, c.Edits...)
		places += len(c.Edits)
		files++
	}
	f.busy = false
	f.request.Replace = nil // it is done; another needs another search
	f.results.Clear()
	f.says = fmt.Sprintf("%d replaced in %d files", places, files)
	if n := len(out.Failed); n > 0 {
		err := out.Failed[0].Err
		if errors.Is(err, search.ErrStale) {
			err = search.ErrStale
		}
		f.says += fmt.Sprintf("; %d not written: %s: %v", n, out.Failed[0].Path, err)
	}
	if e.path != "" {
		e.check() // the open file may be one of them
	}
}

// ---- the window -------------------------------------------------------------------

func (e *editor) field(s *ui.InputState, hint string, w float32) ui.Element {
	c := e.t.Colors
	return ui.Input(s, w).SizePx(13).Bg(c.Back).Border(1, c.Line).TextColor(c.Text).Placeholder(hint, c.Muted).Rounded(4)
}

func (e *editor) toggle(label, name string, on *bool) ui.Element {
	c := e.t.Colors
	b := ui.Div().Row().H(24).PadXY(7, 0).ItemsCenter().Rounded(4).HoverBg(c.Hover)
	checked := int8(0)
	if *on {
		b.Bg(c.Select)
		checked = 1
	}
	return b.Access(ui.Access{Role: ui.RoleCheckBox, Name: name, Checked: checked, Expanded: -1}).
		OnClick(func() { *on = !*on; e.find() }).Children(ui.Text(label, c.Text).SizePx(12))
}

// quickOpen is the field and the files under it.
func (e *editor) quickOpen() ui.Element {
	c, f := e.t.Colors, e.tree
	box := ui.Div().Col().CrossFill().PadXY(12, 8).Gap(1).Bg(c.Popup).BorderBottom(1, c.Line).
		Children(e.field(f.name, "A file: parts of its name, or name:line", 500))
	for i, b := range f.best {
		row := ui.Div().Key(b.Path).Row().H(22).PadXY(8, 0).ItemsCenter().Rounded(4).HoverBg(c.Hover).
			Access(ui.Access{Role: ui.RoleListItem, Name: b.Path, Selected: i == f.at, Checked: -1, Expanded: -1}).
			OnClick(func() { f.at = i; e.take() })
		if i == f.at {
			row.Bg(c.RowFocus)
		}
		last := 0
		for _, m := range b.Marks {
			row.Children(ui.Text(b.Path[last:m[0]], c.Muted).SizePx(13), ui.Text(b.Path[m[0]:m[1]], c.Text).SizePx(13))
			last = m[1]
		}
		box.Children(row.Children(ui.Text(b.Path[last:], c.Muted).SizePx(13)))
	}
	return box
}

// findPanel is the search with its results.
func (e *editor) findPanel() ui.Element {
	c, f := e.t.Colors, e.tree
	bar := ui.Div().Row().CrossFill().H(38).PadXY(12, 0).Gap(6).ItemsCenter().
		Children(e.field(f.query, "Find in files", 220))
	if f.mode == replacing {
		bar.Children(e.field(f.with, "Replace with", 160))
	}
	bar.Children(e.field(f.which, "Files: *.go, !*_test.go", 170),
		e.toggle("Aa", "Match case", &f.how.Case), e.toggle("W", "Whole words", &f.how.Words),
		e.toggle(".*", "Regular expression", &f.how.Regexp), ui.Div().Grow())
	if f.mode == replacing && f.request.Replace != nil {
		bar.Children(e.button(fmt.Sprintf("Replace %d", f.results.Chosen()), e.replace))
	}
	f.results.SetFocused(f.inList)
	f.panel = ui.Div().Col().CrossFill().H(260).Bg(c.Panel).BorderTop(1, c.Line).Children(bar,
		ui.Div().Row().H(20).PadXY(12, 0).Children(ui.Text(f.says, c.Muted).SizePx(12)), f.results.View())
	return f.panel
}
