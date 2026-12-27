//go:build linux || windows || js

// Editor is a small text editor: one file in a ui/codeview, with what a
// program has to add around it: saving on another goroutine, a mark for
// unsaved work, a question where another program has changed the file, and
// one before the window closes.
//
//	go run ./editor [file]
//	go run ./editor -theme light -screenshot out.png [file]   # headless
//
// Ctrl+S saves, Ctrl+F finds, Ctrl+H replaces, Ctrl+G goes to a line. Without
// a file it shows a text of its own, which is not saved anywhere.
//
// With -folder, Ctrl+P opens a file of the folder by a few letters of its
// name, and Ctrl+Shift+F and Ctrl+Shift+H find and replace in all its files.
package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
	"unicode"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/core/watch"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
	"github.com/sushvibez/gfx/ui/shell"
	"github.com/sushvibez/gfx/ui/theme"
)

const sample = `package main

import "fmt"

/* Type anywhere. Tab, Enter and the brackets
   keep the indentation. */
func main() {
	words := []string{"rope", "piece", "gap"}
	for i, w := range words {
		fmt.Println(i, w) // Ctrl+/ makes a comment
	}
}
`

// largest is the largest file that is opened.
const largest = 64 << 20

type editor struct {
	path string
	doc  *codeview.Doc
	view *codeview.View
	t    theme.Theme
	rev  core.Property[int] // read by screen, so that a change draws again
	win  *app.Window        // nil without a window
	gone bool               // the file is not there any more

	saving  int
	message string
	leaving bool // asks whether to close

	tree    *tree  // nil without a folder (folder.go)
	ui      *ui.UI // nil without a window
	opening int    // counts the files that were asked for
	watched bool   // files are watched while they are open
	unwatch func() // this one no more

	mu   sync.Mutex
	jobs []func()
}

func newEditor(path, themeID string) (*editor, error) {
	p, ok := theme.Find(theme.All(), themeID)
	if !ok {
		return nil, fmt.Errorf("no theme %q", themeID)
	}
	if path != "" {
		var err error
		if path, err = filepath.Abs(path); err != nil {
			return nil, err
		}
	}
	e := &editor{path: path, t: p.Theme(), unwatch: func() {}}
	if path == "" {
		e.doc = codeview.NewDoc("sample.go", sample)
	} else {
		d, err := codeview.OpenDoc(path, largest)
		if errors.Is(err, os.ErrNotExist) { // Save makes it
			d, err = codeview.NewDoc(path, ""), nil
			d.SetPath(path)
		}
		if err != nil {
			return nil, err
		}
		e.doc = d
	}
	c := e.t.Colors
	st := codeview.Style{Family: "monospace", Size: 14, Back: c.Panel, Text: c.Text, Number: c.Faint, Muted: c.Muted,
		Select: c.Select, Found: c.Found, FoundNow: c.FoundNow, Field: c.Back, FieldLine: c.Line, Bar: c.Press,
		Line: c.Hover, Match: c.Found, Kinds: e.t.Kinds}
	e.view = codeview.New(codeview.Options{Style: st, Redraw: e.redraw, Post: e.post})
	e.view.SetSource(e.doc)
	return e, nil
}

func (e *editor) redraw() { e.rev.Set(e.rev.Get() + 1) }

// post runs f on the UI goroutine soon. Any goroutine may call it.
func (e *editor) post(f func()) {
	e.mu.Lock()
	e.jobs = append(e.jobs, f)
	e.mu.Unlock()
	if e.win != nil {
		e.win.Wake()
	}
}

// frame does what was posted and hands the keys to the view before the
// window's own use of them: Tab would move the focus.
func (e *editor) frame(keys []app.KeyEvent) {
	e.mu.Lock()
	jobs := e.jobs
	e.jobs = nil
	e.mu.Unlock()
	for _, f := range jobs {
		f()
		e.redraw()
	}
	for _, k := range keys {
		if k.Down && k.Ctrl && !k.Alt && !k.Shift && unicode.ToLower(k.Rune) == 's' {
			e.save(nil)
		} else if !e.key(k) && e.view.HandleKey(k) {
			e.message = ""
			e.redraw()
		}
	}
}

// ---- the file -----------------------------------------------------------------

// save writes the file on another goroutine and then calls then, if that
// went well.
func (e *editor) save(then func()) {
	if e.path == "" {
		e.message = "This text has no file."
		e.redraw()
		return
	}
	write := e.doc.StartSave()
	e.saving++
	e.redraw()
	go func() {
		done := write()
		e.post(func() {
			e.saving--
			var letter *textbuf.LetterError
			switch err := done(); {
			case err == nil:
				e.gone, e.message = false, "Saved"
				if then != nil {
					then()
				}
			case errors.Is(err, textbuf.ErrChanged):
				e.check() // which asks
			case errors.As(err, &letter):
				e.message = fmt.Sprintf("%v. It will be saved as UTF-8 next time.", err)
				e.doc.SetFormat(textbuf.Format{})
			default:
				e.message = err.Error()
			}
		})
	}()
}

// check looks whether another program has changed the file.
func (e *editor) check() {
	look := e.doc.StartCheck()
	go func() {
		done := look()
		e.post(func() {
			was := e.gone
			disk, err := done()
			e.gone = disk == codeview.DiskGone
			switch {
			case err != nil:
				e.message = err.Error()
			case e.gone && !was:
				e.message = "The file was deleted. Saving makes it again."
			case disk == codeview.DiskReloaded:
				e.message = "Read again: another program has changed it."
			}
		})
	}()
}

// watch looks at the file when something happens to it. Where the system
// does not tell, Save still notices.
func (e *editor) watch() {
	if e.path == "" || !e.watched {
		return
	}
	w, err := watch.New(200*time.Millisecond, func(watch.Change) { e.post(e.check) })
	if err != nil {
		return
	}
	if err := w.Set([]watch.Folder{{Path: filepath.Dir(e.path)}}); err != nil {
		e.message = err.Error()
	}
	e.unwatch = func() { w.Close(); e.unwatch = func() {} }
}

// mayClose is asked before the window closes.
func (e *editor) mayClose() bool {
	if e.path == "" || !e.doc.Dirty() && e.saving == 0 {
		return true
	}
	e.leaving = true
	e.redraw()
	return false
}

// ---- the window -----------------------------------------------------------------

func (e *editor) button(label string, run func()) ui.Element {
	c := e.t.Colors
	return ui.Div().Row().H(24).PadXY(10, 0).ItemsCenter().Rounded(4).Border(1, c.Outline).HoverBg(c.Hover).
		Access(ui.Access{Role: ui.RoleButton, Name: label, Checked: -1, Expanded: -1}).
		OnClick(func() { run(); e.redraw() }).Children(ui.Text(label, c.Text).SizePx(13))
}

// question is what has to be decided now, nil for nothing.
func (e *editor) question() ui.Element {
	c := e.t.Colors
	ask := func(text string, answers ...ui.Element) ui.Element {
		return ui.Div().Row().CrossFill().H(38).PadXY(12, 0).Gap(8).ItemsCenter().Bg(c.Popup).BorderBottom(1, c.Line).
			Children(ui.Text(text, c.Text).SizePx(13), ui.Div().Grow()).Children(answers...)
	}
	switch {
	case e.doc.Changed():
		return ask("Another program has changed this file, and you have too.",
			e.button("Take theirs", e.doc.Reload), e.button("Keep mine", e.doc.Keep))
	case e.leaving:
		return ask("There are unsaved changes.",
			e.button("Save", func() { e.leaving = false; e.save(e.win.Close) }),
			e.button("Don't save", func() { e.win.Close() }), e.button("Cancel", func() { e.leaving = false }))
	}
	return nil
}

func (e *editor) screen() ui.Element {
	e.rev.Get()
	c := e.t.Colors
	small := func(s string) ui.Element { return ui.Text(s, c.Muted).SizePx(12) }
	name := "sample.go"
	if e.path != "" {
		name = filepath.Base(e.path)
	}
	if e.doc.Dirty() {
		name += " •"
	}
	line, column := e.view.Caret()
	ends := "LF"
	if lf, crlf := e.doc.Buffer().Text().Breaks(); crlf > lf {
		ends = "CRLF"
	}
	lang := "Text"
	if l := e.doc.Lang(); l != nil {
		lang = l.Name
	}
	root := ui.Div().Col().CrossFill().Grow().Bg(c.Panel)
	if q := e.question(); q != nil {
		root.Children(q)
	}
	inText := true
	if f := e.tree; f != nil && f.mode != closed {
		inText = !f.inList && !f.typing()
		if f.mode == quick {
			root.Children(e.quickOpen())
		}
	}
	e.view.SetFocused(inText)
	root.Children(e.view.View())
	if f := e.tree; f != nil && f.mode >= finding {
		root.Children(e.findPanel())
	}
	return root.Children(
		ui.Div().Row().CrossFill().H(26).PadXY(12, 0).Gap(16).ItemsCenter().Bg(c.Back).BorderTop(1, c.Line).Children(
			ui.Text(name, c.Text).SizePx(12), small(e.message), ui.Div().Grow(),
			small(fmt.Sprintf("Line %d, column %d", line, column)), small(e.doc.Format().Encoding.String()), small(ends), small(lang)))
}

func (e *editor) hooks() shell.Hooks {
	return shell.Hooks{
		Init: func(a *shell.App) (func() ui.Element, error) {
			e.ui = a.UI
			if e.win = a.Win; a.Win != nil {
				a.Win.OnCloseRequest = e.mayClose
			}
			return e.screen, nil
		},
		FrameStart: func(_ *shell.App, _ float32, mouse []app.MouseEvent, keys []app.KeyEvent) {
			for _, m := range mouse {
				if m.Kind == app.MouseDown {
					e.press(m.Y)
				}
			}
			e.frame(keys)
		},
	}
}

func (e *editor) options() shell.Options {
	return shell.Options{Title: "Editor", Width: 900, Height: 600, FontSize: 14, ClearHex: e.t.Panel, EventDriven: true}
}

func main() {
	themeID := flag.String("theme", "dark", "the colours: "+themes())
	shot := flag.String("screenshot", "", "render headless to this PNG and exit")
	frames := flag.Int("frames", 0, "exit after N frames")
	dir := flag.String("folder", "", "a folder to open files from and to search")
	flag.Parse()
	if err := run(*themeID, *shot, *frames, *dir, flag.Arg(0)); err != nil {
		fmt.Fprintln(os.Stderr, "editor:", err)
		os.Exit(1)
	}
}

func themes() string {
	s := ""
	for i, p := range theme.All() {
		if i > 0 {
			s += ", "
		}
		s += p.ID
	}
	return s
}

func run(themeID, shot string, frames int, dir, path string) error {
	e, err := newEditor(path, themeID)
	if err != nil {
		return err
	}
	if dir != "" {
		if err := e.openFolder(dir); err != nil {
			return err
		}
		defer e.tree.close()
	}
	o := e.options()
	if shot != "" {
		return shell.Screenshot(o, e.hooks(), shot)
	}
	e.watched = true
	e.watch()
	defer func() { e.unwatch() }()
	if e.tree != nil {
		if err := e.tree.list.Watch(); err != nil {
			e.message = err.Error()
		}
	}
	o.MaxFrames = frames
	return shell.Run(o, e.hooks())
}
