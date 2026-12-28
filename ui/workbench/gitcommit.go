package workbench

import (
	"context"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/git"
)

// commitForm is the content of the question for a commit.
type commitForm struct {
	work    git.Work
	message *ui.InputState
	staged  bool // it is of what is staged, not of the ticked files
	ticked  map[string]bool
	list    ui.ListState
}

// gitCommit reads what there is to commit, and asks for the message.
func (s *Workbench) gitCommit() { s.commitAgain(nil, "") }

// commitAgain is gitCommit with the choices of before, after a commit that
// failed for the reason why.
func (s *Workbench) commitAgain(was *commitForm, why string) {
	s.gitRun(gitWork{title: "Commit", doing: "Looking at the changes", do: func(_ context.Context, repo git.Repo) (func(), error) {
		// Whether its hooks may run is asked before the user writes a message.
		if err := repo.MayChange(); err != nil {
			return nil, err
		}
		w, err := repo.Work()
		return func() { s.askCommit(w, was, why) }, err
	}})
}

func (s *Workbench) askCommit(w git.Work, was *commitForm, wrong string) {
	const title = "Commit"
	why := whyNotNow(w.At)
	switch {
	case len(w.Conflicts) > 0:
		why = "These files are in conflict. Somebody has to decide first what they become:" + someLines(w.Conflicts)
	case why != "":
	case w.Branch == "":
		why = "No branch is checked out, and the commit would be in none. Make a branch first."
	case len(w.Staged)+len(w.Files) == 0:
		why = "There are no changes."
	}
	if why != "" {
		s.tell(title, why)
		return
	}
	if s.commitText == nil {
		s.commitText = ui.NewInput("").Multiline()
	}
	f := &commitForm{work: w, message: s.commitText, staged: len(w.Staged) > 0, ticked: map[string]bool{}}
	for _, x := range w.Files {
		f.ticked[x.Path] = x.Status != '?' // a new file may be there by mistake
		if was != nil {
			f.ticked[x.Path] = was.ticked[x.Path]
		}
	}
	if was != nil {
		f.staged = f.staged && was.staged
	}
	s.Ask("Commit to "+w.Branch, "", "Commit", nil)
	d := s.dialog
	d.both, d.typing, d.wrong = true, true, wrong
	d.view = func(width float32) ui.Element { return s.commitView(f, width) }
	d.check = func() string {
		if strings.TrimSpace(f.message.Text.Get()) == "" {
			return "Write what the commit is about."
		}
		if !f.staged && len(f.files()) == 0 {
			return "Tick a file."
		}
		return ""
	}
	d.run = func() { s.commit(f) }
}

// files are the ticked ones.
func (f *commitForm) files() []string {
	out := []string{}
	for _, x := range f.work.Files {
		if f.ticked[x.Path] {
			out = append(out, x.Path)
		}
	}
	return out
}

func (s *Workbench) commit(f *commitForm) {
	message := strings.TrimSpace(f.message.Text.Get())
	files := f.files()
	if f.staged {
		files = nil
	}
	subject, _, _ := strings.Cut(message, "\n")
	s.gitRun(gitWork{title: "Commit", doing: "Committing to " + f.work.Branch, changes: true,
		failed: func(why string) { s.commitAgain(f, why) },
		do: func(_ context.Context, repo git.Repo) (func(), error) {
			return func() {
				if strings.TrimSpace(f.message.Text.Get()) == message {
					f.message.SetText("")
				}
				s.Say("Committed to " + f.work.Branch + ": " + oneLine(subject, 90))
			}, repo.Commit(f.work, message, files)
		}})
}

func (s *Workbench) commitView(f *commitForm, w float32) ui.Element {
	c := s.colors
	col := ui.Div().Col().W(w).Gap(10)
	col.Children(ui.TextArea(f.message, w, 92).SizePx(fontPx).Border(1, c.Outline).Bg(c.Panel).
		Placeholder("What the commit is about", c.Faint).Focus())

	if len(f.work.Staged) > 0 {
		row := ui.Div().Row().Gap(6)
		way := func(label string, staged bool) {
			b := ui.Div().Row().H(28).PadXY(11, 0).Rounded(5).ItemsCenter().Focusable().
				OnClick(func() { f.staged, f.list = staged, ui.ListState{}; s.Redraw() }).Children(s.text(label, c.Text))
			on := int8(0)
			if f.staged == staged {
				on = 1
				b.Bg(c.PopupRow).Border(1, c.Accent)
			} else {
				b.HoverBg(c.Hover).Border(1, c.Outline)
			}
			row.Children(b.Access(ui.Access{Role: ui.RoleRadio, Name: label, Checked: on, Expanded: -1}))
		}
		way("What is staged", true)
		way("Files chosen here", false)
		col.Children(row)
	}

	list := f.work.Files
	head := strconv.Itoa(len(f.files())) + " of " + count(len(list), "file") + ", as in the folder now"
	if f.staged {
		list = f.work.Staged
		head = count(len(list), "file") + ", as when staged"
	}
	line := ui.Div().Row().W(w).Gap(8).ItemsCenter().Children(s.text(head, c.Muted), ui.Div().Grow())
	if !f.staged {
		all := !slices.ContainsFunc(list, func(x git.Change) bool { return !f.ticked[x.Path] })
		label := "Tick all"
		if all {
			label = "Tick none"
		}
		line.Children(ui.Div().Row().H(22).PadXY(6, 0).Rounded(5).ItemsCenter().HoverBg(c.Hover).Role(ui.RoleButton, label).OnClick(func() {
			for _, x := range list {
				f.ticked[x.Path] = !all
			}
			s.Redraw()
		}).Children(s.text(label, c.Blue)))
	}
	const rowH = 24
	h := min(float32(len(list))*rowH, 9*rowH, max(s.h-420, 3*rowH))
	col.Children(ui.Div().Col().W(w).Gap(4).Children(line, ui.List(&f.list, rowH, len(list), func(i int) ui.Element {
		return s.commitRow(f, list[i], w)
	}).W(w).H(h).AutoHideBar()))

	note := func(t string) { col.Children(ui.Wrapped(t, c.Muted, w).SizePx(12)) }
	if _, unsaved := s.keepers(""); unsaved != "" {
		note(strings.ReplaceAll(unsaved, "\n", " ") + " The commit takes what is saved.")
	}
	if t := strings.TrimSpace(s.inUse()); t != "" {
		note(t)
	}
	note("The commit stays in this repository until it is pushed.")
	return col
}

func (s *Workbench) commitRow(f *commitForm, x git.Change, w float32) ui.Element {
	c := s.colors
	row := ui.Div().Row().W(w).H(24).PadXY(6, 0).Gap(8).Rounded(4).ItemsCenter()
	access := ui.Access{Role: ui.RoleListItem, Name: x.Path, Checked: -1, Expanded: -1}
	if !f.staged {
		on := f.ticked[x.Path]
		access.Role, access.Checked = ui.RoleCheckBox, 0
		box := ui.Div().Size(15, 15).Rounded(3).JustifyCenter().ItemsCenter()
		if on {
			access.Checked = 1
			box.Bg(c.Accent).Children(Icon("check", 13, c.OnAccent))
		} else {
			box.Border(1, c.Muted)
		}
		row.Children(box).HoverBg(c.Hover).OnClick(func() { f.ticked[x.Path] = !on; s.Redraw() })
	}
	word := gitWord(x.Status)
	if x.Status == '?' {
		word = "new to Git"
	}
	name, dir := path.Base(x.Path), path.Dir(x.Path)
	if dir == "." {
		dir = ""
	}
	room := w - 70 - s.textWidth(word)
	name = s.elide(name, room)
	row.Children(s.text(name, s.statusColor(x.Status)))
	if left := room - s.textWidth(name) - 8; dir != "" && left > 40 {
		row.Children(s.text(s.elide(dir, left), c.Faint))
	}
	return row.Children(ui.Div().Grow(), s.text(word, c.Faint)).Access(access)
}
