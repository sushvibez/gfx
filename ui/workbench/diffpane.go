package workbench

import (
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
	"github.com/sushvibez/gfx/ui/git"
)

// DiffID is the tool that shows what changed in a file, in a tab.
const DiffID = "diff"

// DiffTool shows the differences that the Git window opens.
func DiffTool() Tool {
	return Tool{ID: DiffID, Title: "Changes", Icon: "diff", Hidden: true, New: newDiff}
}

// ShowDiff shows a difference in a tab, which the next one takes over.
func (s *Workbench) ShowDiff(spec git.Spec) {
	id := diffID(spec)
	if !s.known(id) {
		s.Say("Nothing here shows changes")
		return
	}
	old := s.diffTab
	s.diffTab = id
	s.Open(id)
	if old != "" && old != id && s.layout.GroupOf(old) != nil {
		s.layout.CloseTab(old)
		_ = s.closePane(old)
		s.layoutChanged()
	}
}

func diffID(x git.Spec) string {
	v := url.Values{"p": {x.Path}}
	switch x.Which {
	case git.Staged:
		v.Set("w", "staged")
	case git.Changed:
		v.Set("w", "changed")
	case git.Since:
		v.Set("w", "since")
		v.Set("h", x.Hash)
	default:
		v.Set("h", x.Hash)
	}
	if x.From != "" {
		v.Set("f", x.From)
	}
	return DiffID + ":" + v.Encode()
}

type diffPane struct {
	c    Context
	s    *Workbench
	spec git.Spec

	view           *codeview.View
	text           *git.Text
	raw            string
	err            string
	reading, again bool
	build          uint64
	pace           pace
}

func newDiff(c Context) (Pane, error) {
	v, err := url.ParseQuery(c.Arg)
	if err != nil {
		return nil, err
	}
	d := &diffPane{c: c, s: c.Shell, view: c.Shell.NewCodeView(), spec: git.Spec{Hash: v.Get("h"), Path: v.Get("p"), From: v.Get("f")}}
	switch v.Get("w") {
	case "staged":
		d.spec.Which = git.Staged
	case "changed":
		d.spec.Which = git.Changed
	case "since":
		d.spec.Which = git.Since
	}
	if d.spec.Which == git.OfCommit || d.s.diffTab == c.ID || !cloudSynced(c.Project, cloudRoots()) {
		d.load()
	}
	return d, nil
}

func (d *diffPane) ID() string      { return d.c.ID }
func (d *diffPane) SetFocused(bool) {}
func (d *diffPane) Close() error    { return nil }

// Selection: the file, the lines, and which change it is.
func (d *diffPane) Selection() (where, text string) {
	if d.text == nil {
		return "", ""
	}
	_, what, _ := strings.Cut(d.Title(), " (")
	return d.spec.Path + linesOf(d.view) + " (" + what, d.view.Selected()
}

func (d *diffPane) Title() string {
	what := d.spec.Hash[:min(8, len(d.spec.Hash))]
	switch d.spec.Which {
	case git.Staged:
		what = "staged"
	case git.Changed:
		what = "changed"
	case git.Since:
		if what = "since " + what; d.spec.Hash == "HEAD" {
			what = "since the last commit"
		}
	}
	return path.Base(d.spec.Path) + " (" + what + ")"
}

func (d *diffPane) Status() string {
	if d.text == nil {
		return d.spec.Path
	}
	return fmt.Sprintf("%s   %d added, %d removed", d.spec.Path, d.text.Added, d.text.Removed)
}

func (d *diffPane) load() {
	if d.reading {
		d.again = true
		return
	}
	d.reading = true
	repo, spec, old := git.Repo{Dir: d.c.Project}, d.spec, d.raw
	d.s.background(func() func() {
		began := time.Now()
		raw, err := repo.Diff(spec)
		took := time.Since(began)
		var text *git.Text
		if err == nil && (raw != old || old == "") {
			text = git.ParseDiff(spec.Path, raw)
		}
		return func() {
			d.reading = false
			d.pace.rest(max(4*took, gitRest))
			switch {
			case err != nil:
				d.err = err.Error()
			case text != nil:
				first := d.text == nil
				d.err, d.raw, d.text = "", raw, text
				if first {
					d.view.SetSource(text)
				} else {
					d.view.Replace(text)
				}
			default:
				d.err = ""
			}
			if d.again {
				d.again = false
				d.load()
			}
		}
	})
	d.s.Redraw()
}

// jump goes to the next block of changes, or with -1 to the one before.
func (d *diffPane) jump(step int) {
	if d.text == nil {
		return
	}
	all, at := d.text.Changes(), d.view.Mark()
	if step > 0 {
		for _, r := range all {
			if r > at {
				d.view.SetMark(r)
				return
			}
		}
		return
	}
	for i := len(all) - 1; i >= 0; i-- {
		if all[i] < at {
			d.view.SetMark(all[i])
			return
		}
	}
}

func (d *diffPane) EditAction(a ui.EditAction) func() {
	if d.text == nil {
		return nil
	}
	return d.view.EditAction(a)
}

func (d *diffPane) HandleKey(ev app.KeyEvent) bool {
	if ev.Down && ev.Key == app.KeyF7 && !ev.Ctrl && !ev.Alt {
		if ev.Shift {
			d.jump(-1)
		} else {
			d.jump(1)
		}
		return true
	}
	return d.text != nil && d.view.HandleKey(ev)
}

func (d *diffPane) View() ui.Element {
	s, c := d.s, d.s.colors
	if d.build != 0 && d.build+1 < s.build && d.spec.Which != git.OfCommit && d.text != nil {
		d.load() // it was out of sight
	}
	d.build = s.build
	switch {
	case d.err != "":
		return s.Empty("Git could not read the changes.", d.err, "Try again", d.load)
	case d.text == nil && !d.reading:
		return s.Empty("This folder is synced to a cloud drive.", "Reading the changes can download files.", "Read them", d.load)
	case d.text == nil:
		return s.Empty("Reading the changes...", "", "", nil)
	}
	bar := ui.Div().Row().CrossFill().H(32).PadXY(8, 0).Gap(6).ItemsCenter().BorderBottom(1, c.Line)
	bar.Children(s.button("down", "Next change (F7)", 24, c.Icon, func() { d.jump(1) }),
		s.button("prev", "Previous change (Shift+F7)", 24, c.Icon, func() { d.jump(-1) }),
		s.text(fmt.Sprintf("+%d", d.text.Added), c.Green), s.text(fmt.Sprintf("-%d", d.text.Removed), c.Red),
		s.text(d.text.Note, c.Muted).Grow().Truncate())
	toggle := func(label string, on *bool) {
		fg := c.Muted
		b := ui.Div().Row().H(24).PadXY(8, 0).Rounded(5).ItemsCenter().HoverBg(c.Hover).Role(ui.RoleButton, label).
			OnClick(func() { *on = !*on; d.raw = ""; d.load() })
		if *on {
			b.Bg(c.Row)
			fg = c.Text
		}
		bar.Children(b.Children(s.text(label, fg)))
	}
	toggle("Whole file", &d.spec.Whole)
	toggle("Ignore white space", &d.spec.NoSpaces)
	bar.Children(s.button("file", "Open the file", 24, c.Icon, d.open))
	col := ui.Div().Col().Grow().CrossFill().Shrink().Children(bar)
	if d.text.Rows() == 0 {
		note := d.text.Note
		if note == "" && d.spec.Which == git.Since {
			note = "A new file shows here once it is added to Git."
		}
		return col.Children(s.Empty("There are no changed lines.", note, "", nil))
	}
	d.view.SetStyle(s.CodeStyle())
	return col.Children(d.view.View())
}

func (d *diffPane) open() {
	repo, name := git.Repo{Dir: d.c.Project}, filepath.FromSlash(d.spec.Path)
	d.s.background(func() func() {
		top, err := repo.Top()
		return func() {
			if err == nil {
				d.s.OpenFile(filepath.Join(filepath.FromSlash(top), name))
			}
		}
	})
}
