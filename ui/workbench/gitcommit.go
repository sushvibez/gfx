package workbench

import (
	"context"
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/git"
)

// commitForm is the content of the question for a commit.
type commitForm struct {
	dir     string // the repository
	work    git.Work
	message *ui.InputState
	staged  bool // it is of what is staged, not of the ticked files
	ticked  map[string]bool
	list    ui.ListState
}

// commitsFile has the messages whose commits were not made yet.
const commitsFile = "commits.json"

// messageOf is the message that is being written for a repository, begun with
// what was left of it when the window was closed.
func (s *Workbench) messageOf(dir string) *ui.InputState {
	key := pathKey(dir)
	if s.commitTexts[key] == nil {
		if s.commitTexts == nil {
			s.commitTexts = map[string]*ui.InputState{}
		}
		var kept map[string]string
		_ = s.cfg.read(commitsFile, &kept) // else it begins empty
		s.commitTexts[key] = ui.NewInput(kept[key]).Multiline()
		s.draftCommit(dir, s.commitTexts[key])
	}
	return s.commitTexts[key]
}

// saveCommits keeps the messages for the next window, those that were sent
// not any more. false: they are not kept.
func (s *Workbench) saveCommits() bool {
	if len(s.commitTexts) == 0 || s.cfg.dir == "" {
		return len(s.commitTexts) == 0
	}
	kept := map[string]string{}
	_ = s.cfg.read(commitsFile, &kept) // of other projects
	was := maps.Clone(kept)
	for key, in := range s.commitTexts {
		if text := in.Text.Get(); strings.TrimSpace(text) != "" {
			if kept == nil {
				kept = map[string]string{}
			}
			kept[key] = text
		} else {
			delete(kept, key)
		}
	}
	if maps.Equal(kept, was) {
		return true
	}
	if err := s.cfg.write(commitsFile, kept); err != nil {
		s.Say("The message of the commit is not kept for the next start: " + reason(err))
		return false
	}
	return true
}

// saveTyped keeps what was typed and has no file of the user's.
func (s *Workbench) saveTyped() {
	s.saveNotes()
	s.saveCommits()
}

// gitCommit reads what there is to commit, and asks for the message.
func (s *Workbench) gitCommit() {
	dir, _ := s.gitHere()
	s.commitAgain(dir, nil, "")
}

// commitAgain is gitCommit with the choices of before, after a commit that
// failed for the reason why.
func (s *Workbench) commitAgain(dir string, was *commitForm, why string) {
	s.gitRun(gitWork{dir: dir, title: "Commit" + s.inRepoName(dir), doing: "Looking at the changes", do: func(_ context.Context, repo git.Repo) (func(), error) {
		// Whether its hooks may run is asked before the user writes a message.
		if err := repo.MayChange(); err != nil {
			return nil, err
		}
		w, err := repo.Work()
		return func() { s.askCommit(dir, w, was, why) }, err
	}})
}

func (s *Workbench) askCommit(dir string, w git.Work, was *commitForm, wrong string) {
	title := "Commit" + s.inRepoName(dir)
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
	s.commitText = s.messageOf(dir)
	f := &commitForm{dir: dir, work: w, message: s.commitText, staged: len(w.Staged) > 0, ticked: map[string]bool{}}
	for _, x := range w.Files {
		f.ticked[x.Path] = x.Status != '?' // a new file may be there by mistake
		if was != nil {
			f.ticked[x.Path] = was.ticked[x.Path]
		}
	}
	if was != nil {
		f.staged = f.staged && was.staged
	}
	s.Ask("Commit to "+w.Branch+s.inRepoName(dir), "", "Commit", nil)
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
	d.run, d.undo = func() { s.commit(f) }, func() { s.saveCommits() }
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
	in := s.inRepoName(f.dir)
	s.gitRun(gitWork{dir: f.dir, title: "Commit" + in, doing: "Committing to " + f.work.Branch + in, changes: true,
		failed: func(why string) { s.commitAgain(f.dir, f, why) },
		do: func(_ context.Context, repo git.Repo) (func(), error) {
			return func() {
				if strings.TrimSpace(f.message.Text.Get()) == message {
					f.message.SetText("")
				}
				if d := s.drafts.commits[pathKey(f.dir)]; d != nil {
					d.keep(nil) // which deletes it
				}
				s.saveCommits()
				s.Say("Committed to " + f.work.Branch + in + ": " + oneLine(subject, 90))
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
