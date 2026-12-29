package workbench

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/folder"
	"github.com/sushvibez/gfx/core/search"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
	"github.com/sushvibez/gfx/ui/results"
)

// SearchID is the tool that finds a text in the project's files, and puts
// another in its place.
const SearchID = "search"

// SearchTool finds and replaces in all files of the project that Git isn't
// told to ignore, with commands for both (Ctrl+Shift+F, Ctrl+Shift+H). It
// works on what is unsaved in the tabs too.
func SearchTool() Tool {
	return Tool{ID: SearchID, Title: "Find in files", Icon: "search", Slot: dock.Bottom, New: newFinder, commands: (*Workbench).searchCommands}
}

func (s *Workbench) searchCommands() []Command {
	begin := func(replacing bool) func() {
		return func() { s.findInFiles(replacing) }
	}
	in := func() bool { return s.project != "" }
	why := func() string { return "Open a folder first" }
	return []Command{ // not reserved: a terminal finds in itself with these keys
		{ID: "search.find", Title: "Find in files...", Icon: "search", Keys: "Ctrl+Shift+F", Enabled: in, Why: why, Run: begin(false)},
		{ID: "search.replace", Title: "Replace in files...", Icon: "search", Keys: "Ctrl+Shift+H", Enabled: in, Why: why, Run: begin(true)},
	}
}

// findInFiles shows the tool with the selected text in its field.
func (s *Workbench) findInFiles(replacing bool) {
	_, text := s.selected()
	s.Open(SearchID)
	f, ok := s.pane(SearchID).pane.(*finder)
	if !ok {
		return
	}
	if text != "" && len(text) < 200 && !strings.ContainsAny(text, "\r\n") && !f.how.Regexp {
		f.query.SetText(text)
	}
	f.setReplacing(replacing)
	f.query.SelectAll()
	f.query.RequestFocus()
	s.Redraw()
}

type finder struct {
	c Context
	s *Workbench

	query, with, which *ui.InputState
	how                search.Options
	replacing          bool

	results *results.View
	request search.Request // of what is listed
	done    string         // what was searched, as asked
	stop    context.CancelFunc
	going   bool // it searches
	writing bool // it replaces
	says    string
}

func newFinder(c Context) (Pane, error) {
	f := &finder{c: c, s: c.Shell, query: ui.NewInput(""), with: ui.NewInput(""), which: ui.NewInput(""), stop: func() {}}
	f.results = results.New(results.Options{Redraw: c.Redraw, Style: f.style(), Open: func(path string, m search.Match) {
		f.s.OpenAt(f.path(path), m.Line, m.Column)
	}})
	for _, in := range []*ui.InputState{f.query, f.with, f.which} {
		in.OnSubmit(func(string) { f.enter() })
		in.OnCancel(func() { f.leaveFields() })
	}
	return f, nil
}

func (f *finder) ID() string      { return SearchID }
func (f *finder) Title() string   { return "Find in files" }
func (f *finder) SetFocused(bool) {}

func (f *finder) Close() error {
	f.stop()
	return nil
}

func (f *finder) Busy() string {
	if f.writing {
		return "Files are being changed."
	}
	return ""
}

func (f *finder) path(rel string) string {
	return filepath.Join(f.request.Root, filepath.FromSlash(rel))
}

func (f *finder) style() results.Style {
	c, d := f.s.colors, f.s.theme.Diff
	return results.Style{Family: FamilyCode, Size: 13, Text: c.Text, Muted: c.Muted, Row: c.Row, RowFocus: c.RowFocus, Hover: c.Hover,
		Found: c.Found, Removed: d.RemovedPart, New: d.AddedPart, Bar: barColor}
}

func (f *finder) setReplacing(on bool) {
	if f.replacing != on {
		f.replacing = on
		f.results.Replacing = on
		if f.done != "" { // the list has to say what comes in its place
			f.find()
		}
	}
}

func (f *finder) leaveFields() {
	if u := f.s.app; u != nil && u.UI != nil {
		u.UI.Focus(nil)
	}
	f.s.Redraw()
}

// asked is all that a search depends on.
func (f *finder) asked() string {
	return fmt.Sprintf("%q %q %q %v %v", f.query.Text.Get(), f.with.Text.Get(), f.which.Text.Get(), f.how, f.replacing)
}

// enter is the Enter key in a field: it searches, or if that is done goes to
// the list.
func (f *finder) enter() {
	if f.done == f.asked() {
		if n, _ := f.results.Count(); n > 0 {
			f.leaveFields()
			if _, _, ok := f.results.Selected(); !ok {
				f.results.HandleKey(app.KeyEvent{Down: true, Key: app.KeyDown})
			}
			return
		}
	}
	f.find()
}

func (f *finder) HandleKey(ev app.KeyEvent) bool { return f.results.HandleKey(ev) }

// ---- searching ----------------------------------------------------------------

// unsaved gives a search the text in the tabs where that is not saved. It is
// called on other goroutines, so it has texts of its own.
func (f *finder) unsaved() func(string) (string, bool) {
	texts := map[string]textbuf.Text{}
	for path, p := range f.s.edited() {
		texts[path] = p.doc.Buffer().Text()
	}
	return func(path string) (string, bool) {
		t, ok := texts[pathKey(path)]
		if !ok {
			return "", false
		}
		return t.String(), true
	}
}

// edited are the panes with unsaved text, by their files (pathKey).
func (s *Workbench) edited() map[string]*filePane {
	out := map[string]*filePane{}
	for _, h := range s.panes {
		if p, ok := h.pane.(*filePane); ok && p.doc != nil && p.doc.Dirty() {
			out[pathKey(p.path)] = p
		}
	}
	return out
}

// withText is the beginning of a filter that leaves out the files which only
// another program shows (see Options.NoViewer) or a viewer of its Own, though
// many are text.
func (s *Workbench) withText() string {
	out := ""
	exts := slices.Clone(s.opts.NoViewer)
	if t := s.tools[FileID]; t != nil {
		exts = append(exts, t.own...)
	}
	slices.Sort(exts)
	for _, ext := range slices.Compact(exts) {
		if s.textless(ext) {
			out += "!*" + ext + " "
		}
	}
	return out
}

func (f *finder) find() {
	if f.writing {
		return
	}
	f.stop()
	f.results.Clear()
	f.done, f.says, f.going = "", "", false
	defer f.s.Redraw()
	if f.query.Text.Get() == "" {
		return
	}
	pattern, err := search.Compile(f.query.Text.Get(), f.how)
	if err != nil {
		f.says = err.Error()
		return
	}
	filter, err := folder.ParseFilter(f.s.withText() + f.which.Text.Get())
	if err != nil {
		f.says = err.Error()
		return
	}
	f.request = search.Request{Root: f.c.Project, Pattern: pattern, Files: folder.Options{Filter: filter}, Current: f.unsaved()}
	if f.replacing {
		with := f.with.Text.Get()
		f.request.Replace = &with
	}
	ctx, stop := context.WithCancel(context.Background())
	f.stop, f.going, f.done = stop, true, f.asked()
	request := f.request
	go func() {
		sum, err := search.Run(ctx, request, func(file search.File) {
			f.c.Post(func() {
				if ctx.Err() == nil { // not of a search before
					f.results.Add(file)
				}
			})
		})
		f.c.Post(func() {
			if ctx.Err() == nil {
				f.going, f.says = false, said(sum, err)
			}
		})
	}()
}

// said is the end of a search in words, with what is missing.
func said(s search.Summary, err error) string {
	if err != nil {
		return reason(err)
	}
	out := "Nothing found in " + count(s.Searched, "file")
	if s.Matches > 0 {
		out = fmt.Sprintf("%d found in %s", s.Matches, count(s.Files, "file"))
	}
	if s.Limited || s.Walk.Limited {
		out += ", and there is more"
	}
	add := func(n int, text string) {
		if n > 0 {
			out += fmt.Sprintf(". %s %s", count(n, "file"), text)
		}
	}
	add(s.Large, "too large to search")
	add(s.Walk.Online, "not on this PC")
	add(s.Failed+s.Walk.Failed, "could not be read")
	return out
}

// ---- replacing ----------------------------------------------------------------

func (f *finder) askReplace() {
	n := f.results.Chosen()
	if !f.canReplace() || n == 0 {
		return
	}
	// What the question is about is what changes: the list as it is now.
	request, list := f.request, slices.Clone(f.results.Files())
	for i := range list {
		list[i].Matches = slices.Clone(list[i].Matches)
	}
	files := 0
	for _, x := range list {
		if slices.ContainsFunc(x.Matches, func(m search.Match) bool { return !m.Skip }) {
			files++
		}
	}
	places := count(n, "place")
	f.s.AskCareful("Replace in "+count(files, "file")+"?", fmt.Sprintf("%s will change. The files are saved at once; tabs with unsaved changes stay unsaved.", places),
		"Replace", func() { f.replace(request, list) })
}

// canReplace reports whether the search that is listed was for replacing, has
// ended, and is still what the fields say.
func (f *finder) canReplace() bool {
	return f.request.Replace != nil && !f.writing && !f.going && f.done == f.asked()
}

func (f *finder) replace(request search.Request, list []search.File) {
	f.writing = true
	request.Current = f.unsaved()
	go func() {
		out := search.Apply(context.Background(), request, list)
		f.c.Post(func() { f.replaced(out) })
	}()
	f.s.Redraw()
}

func (f *finder) replaced(out search.Outcome) {
	places, files := 0, len(out.Written)
	for _, w := range out.Written {
		places += w.Places
	}
	open := f.s.edited()
	for _, x := range out.Open {
		p := open[pathKey(f.path(x.Path))]
		if p == nil || p.locked != "" || !x.Fits(p.doc.String()) {
			out.Failed = append(out.Failed, search.Failure{Path: x.Path, Err: search.ErrStale})
			continue
		}
		p.doc.Buffer().Edit(textbuf.Other, nil, nil, x.Edits...)
		places += len(x.Edits)
		files++
	}
	f.writing, f.done = false, ""
	f.request.Replace = nil // it is done; another needs another search
	f.results.Clear()
	f.says = fmt.Sprintf("%d replaced in %s", places, count(files, "file"))
	if n := len(out.Failed); n > 0 {
		why := reason(out.Failed[0].Err)
		if errors.Is(out.Failed[0].Err, search.ErrStale) {
			why = "it has changed since the search"
		}
		f.says += fmt.Sprintf(". %s left as it was: %s, %s", count(n, "file"), out.Failed[0].Path, why)
	}
	f.s.refreshDocuments()
	f.s.Redraw()
}

// ---- the pane -------------------------------------------------------------------

func (f *finder) toggle(label, name string, on *bool) ui.Element {
	c := f.s.colors
	b := ui.Div().Row().H(26).PadXY(7, 0).ItemsCenter().Rounded(5).HoverBg(c.Hover)
	checked := int8(0)
	if *on {
		b.Bg(c.Select)
		checked = 1
	}
	b.Access(ui.Access{Role: ui.RoleCheckBox, Name: name, Checked: checked, Expanded: -1}).
		OnClick(func() { *on = !*on; f.find() }).Children(f.s.text(label, c.Text))
	return f.s.tip(b, name)
}

func (f *finder) View() ui.Element {
	s, c := f.s, f.s.colors
	if s.project == "" {
		return s.offerFolder("No folder is open.", "Open one to search its files.")
	}
	w := max(s.partW, 160)
	field := func(in *ui.InputState, hint string, w float32) ui.Element {
		return ui.Input(in, w).SizePx(fontPx).Border(1, c.Outline).Bg(c.Back).TextColor(c.Text).Accent(c.Accent).Placeholder(hint, c.Faint)
	}
	row := func() *ui.DivEl { return ui.Div().Row().W(w).H(36).PadXY(10, 0).Gap(6).ItemsCenter() }
	switches := []ui.Element{f.toggle("Aa", "Match case", &f.how.Case), f.toggle("W", "Whole words", &f.how.Words),
		f.toggle(".*", "Regular expression", &f.how.Regexp)}
	wide := w > 760
	fw := min(max(w-20-140, 80), 360)
	if wide {
		fw = min((w-20-140-150)/3, 320)
	}
	col := ui.Div().Col().Grow().CrossFill().Shrink()
	bar := row().Children(field(f.query, "Find", fw)).Children(switches...)
	next := func() {
		if !wide {
			col.Children(bar)
			bar = row()
		}
	}
	if f.replacing {
		next()
		bar.Children(field(f.with, "Replace with", fw))
		if n := f.results.Chosen(); n > 0 && f.canReplace() {
			bar.Children(s.outlineButton("", fmt.Sprintf("Replace %d", n), f.askReplace))
		}
	}
	next()
	bar.Children(s.tip(ui.Div().Children(field(f.which, "Files: *.go !*_test.go", fw)), "Which files, by their names; ! leaves some out"))
	col.Children(bar)

	says := f.says
	switch {
	case f.writing:
		says = "Replacing..."
	case f.going:
		n, _ := f.results.Count()
		says = "Searching..."
		if n > 0 {
			says = fmt.Sprintf("Searching... %d found", n)
		}
	case f.done != "" && f.done != f.asked():
		says = "Press Enter to search again."
	case says == "" && f.query.Text.Get() != "":
		says = "Press Enter to search."
	}
	if says != "" {
		col.Children(ui.Div().Row().W(w).H(22).PadXY(12, 0).ItemsCenter().Children(s.text(s.elide(says, w-24), c.Muted)))
	}
	f.results.SetStyle(f.style())
	f.results.SetFocused(s.focus == SearchID && !(s.app != nil && s.app.UI != nil && s.app.UI.TextFocused()))
	return col.Children(f.results.View())
}
