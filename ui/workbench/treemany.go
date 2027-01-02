package workbench

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui/git"
)

// Several files and folders of the tree at once. What they have in common is
// done to all of them after one question; the rest of the menu is for one.

// onlyOne is why the rest is grey.
const onlyOne = "Only for one at a time"

// manyChosen reports whether the tree has the keyboard and more than one
// chosen.
func (s *Workbench) manyChosen() bool {
	f := s.tree()
	return f != nil && f.Rows.isMany()
}

// severalRow: every file and folder, but not the project's own and not the lines
// that only say something.
func (f *files) severalRow(r *Row) bool {
	n := f.nodeOf(r)
	return n != nil && n != f.root
}

// all is what is chosen, as it stands in the tree. What lies in a folder that
// is chosen too goes with that.
func (f *files) all() (out []*fileNode) {
	if f.root == nil {
		return nil
	}
	if !f.Rows.isMany() {
		if n := f.chosen(); n != nil {
			out = append(out, n)
		}
		return out
	}
	f.Rows.rows = f.list()
	for _, i := range f.Rows.all() {
		n := f.nodeOf(&f.Rows.rows[i])
		if n != nil && !slices.ContainsFunc(out, func(o *fileNode) bool { return o.dir && within(o.path, n.path) }) {
			out = append(out, n)
		}
	}
	return out
}

// allWith is all, if the node is one of them, else the node.
func (f *files) allWith(n *fileNode) []*fileNode {
	if f.Rows.isMany() && f.Rows.picks[n.path] {
		return f.all()
	}
	return []*fileNode{n}
}

func pathsOf(l []*fileNode) []string {
	out := make([]string, len(l))
	for i, n := range l {
		out[i] = n.path
	}
	return out
}

// things is what so many files and folders are called; one has its name.
func things(l []*fileNode) string {
	if len(l) == 1 {
		return l[0].name
	}
	dirs := 0
	for _, n := range l {
		if n.dir {
			dirs++
		}
	}
	return counted(len(l)-dirs, dirs)
}

func counted(files, dirs int) string {
	switch {
	case dirs == 0:
		return count(files, "file")
	case files == 0:
		return count(dirs, "folder")
	}
	return count(files, "file") + " and " + count(dirs, "folder")
}

func itThey(n int) string {
	if n == 1 {
		return "It"
	}
	return "They"
}

// pasteTo is the folder that something is pasted into. Of several that are
// chosen it is the one that all of them are in.
func (f *files) pasteTo() (dir, why string) {
	if !f.Rows.isMany() {
		return f.Shell.newIn(), ""
	}
	for _, n := range f.all() {
		in := filepath.Dir(n.path)
		if dir != "" && in != dir {
			return "", "Choose one folder to paste into"
		}
		dir = in
	}
	return dir, ""
}

// forSeveral is the menu of a row while several are chosen.
func (f *files) forSeveral(l []*fileNode, items []MenuItem) []MenuItem {
	for i, it := range items {
		switch {
		case it.Label == "" && it.Run == nil && it.Items == nil: // a line
		case it.Label == "Cut":
			it.Run = func() { f.cutOut(l) }
		case it.Label == "Copy":
			it.Run = func() { f.copyOut(l) }
		case it.Label == "Copy the path":
			it.Label = "Copy the paths"
			it.Run = func() { copyText(strings.Join(pathsOf(l), "\n")) }
		case it.Label == "Delete...":
			it.Run = func() { f.askDeleteAll(l) }
		case it.Label == "Paste", strings.HasPrefix(it.Label, "Undo "):
		default:
			it.Disabled, it.Why, it.Run, it.Items = true, onlyOne, nil, nil
		}
		items[i] = it
	}
	return items
}

// ---- deleting -------------------------------------------------------------------

// gitSaysAll is gitSays for several files and folders.
func gitSaysAll(project string, l []doomed) string {
	in := map[string][]string{}
	var repos []string
	clouds := cloudRoots()
	for _, d := range l {
		if d.link || cloudSynced(d.path, clouds) {
			continue
		}
		r := repoAbove(project, d.path)
		rel, err := filepath.Rel(r, d.path)
		if err != nil {
			continue
		}
		if in[r] == nil {
			repos = append(repos, r)
		}
		in[r] = append(in[r], filepath.ToSlash(rel))
	}
	changed, unknown, unasked := 0, 0, false
	for _, r := range repos {
		for some := range slices.Chunk(in[r], 100) { // a command has a longest length
			args := append([]string{"--literal-pathspecs", "status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignore-submodules=dirty", "--"}, some...)
			out, err := git.Repo{Dir: r}.Run("", args...)
			if x := new(git.ProgramsError); errors.As(err, &x) {
				unasked = true
			}
			if err != nil {
				break
			}
			for _, f := range parseStatus(out).files {
				if f.index == '?' {
					unknown++
				} else {
					changed++
				}
			}
		}
	}
	var lines []string
	if changed > 0 {
		lines = append(lines, count(changed, "file")+" "+hasHave(changed)+" changes that are not committed.")
	}
	if unknown > 0 {
		lines = append(lines, count(unknown, "file")+" "+isAre(unknown)+" not in Git.")
	}
	if unasked {
		lines = append(lines, "Git was not asked about all of them: Git is not used in this folder.")
	}
	return strings.Join(lines, "\n")
}

// questionAll is the text of the one question about several.
func questionAll(l []doomed, gitSays string, open int, unsaved string) string {
	names := make([]string, len(l))
	files, folders, dirs := 0, 0, 0
	var links, repos, binless []string
	for i, d := range l {
		name := filepath.Base(d.path)
		names[i] = name
		if d.dir {
			dirs++
			files, folders = files+d.files, folders+d.folders
		}
		if d.repo {
			repos = append(repos, name)
		}
		if d.link {
			links = append(links, name)
		} else if !d.bin {
			binless = append(binless, name)
		}
	}
	text := strings.TrimPrefix(listNames(names), "\n")
	say := func(s string) {
		if s != "" {
			text += "\n" + s
		}
	}
	if dirs > 0 {
		holds := "nothing"
		if files >= mostCounted {
			holds = fmt.Sprintf("%d files or more", mostCounted)
		} else if files+folders > 0 {
			holds = counted(files, folders)
		}
		what := "The folder holds "
		if dirs > 1 {
			what = "The folders hold "
		}
		say(what + holds + ".")
	}
	switch {
	case open == 1:
		say("1 file is open. Its tab will be closed.")
	case open > 1:
		say(fmt.Sprintf("%d files are open. Their tabs will be closed.", open))
	}
	if unsaved != "" {
		say(unsaved + " What is not saved stays open.")
	}
	say(gitSays)
	for _, r := range repos {
		say(r + " is a Git repository of its own, or has one in it: its history goes too.")
	}
	if n := len(links); n > 0 {
		say(inWords(links) + " " + map[bool]string{true: "is a link. Only the link is deleted, for good. What it points to stays.",
			false: "are links. Only the links are deleted, for good. What they point to stays."}[n == 1])
	}
	switch {
	case len(binless) == 0 && len(links) < len(l):
		if len(links) > 0 {
			say("The others go to the " + binName() + ".")
		} else {
			say("They go to the " + binName() + ".")
		}
	case len(binless) > 0 && len(binless)+len(links) == len(l):
		say("There is no " + binName() + " for this place. They will be deleted for good.")
	case len(binless) > 0:
		say("There is no " + binName() + " for " + inWords(binless) + ": deleted for good. The others go to it.")
	}
	return text
}

// inWords is a few names in a sentence.
func inWords(l []string) string {
	if len(l) > 4 {
		return fmt.Sprintf("%s and %d more", strings.Join(l[:3], ", "), len(l)-3)
	}
	if len(l) == 1 {
		return l[0]
	}
	return strings.Join(l[:len(l)-1], ", ") + " and " + l[len(l)-1]
}

// askDeleteAll looks at files and folders and asks once whether to delete
// them.
func (f *files) askDeleteAll(l []*fileNode) {
	l = slices.DeleteFunc(slices.Clone(l), func(n *fileNode) bool { return n == f.root || strings.EqualFold(n.name, ".git") })
	if len(l) < 2 {
		if len(l) == 1 {
			f.askDelete(l[0])
		}
		return
	}
	s := f.Shell
	if f.asking {
		return
	}
	f.asking = true
	project, paths := s.project, pathsOf(l)
	s.background(func() func() {
		var ds []doomed
		var gone []string
		for _, p := range paths {
			s.allowGit(repoAbove(project, p))
			if d := weigh(p); d.err != nil {
				gone = append(gone, filepath.Base(p)+": "+reason(d.err))
			} else {
				ds = append(ds, d)
			}
		}
		says := gitSaysAll(project, ds)
		return func() {
			f.asking = false
			switch {
			case len(gone) > 0: // the tree is behind: nothing is asked about what is not there
				s.Say("Nothing was deleted. " + gone[0])
				s.Refresh()
				return
			case s.hidden || s.dialog != nil:
				return
			}
			open, unsaved := 0, []string{}
			for _, p := range paths {
				n, text := s.openBelow(p)
				if open += n; text != "" && !slices.Contains(unsaved, text) {
					unsaved = append(unsaved, text)
				}
			}
			s.AskCareful("Delete "+things(l)+"?", questionAll(ds, says, open, strings.Join(unsaved, "\n")), "Delete", func() { f.deleteAll(ds, true) })
		}
	})
}

// deleteAll does it, after the question; bin false: for good, also what the
// bin was asked to take.
func (f *files) deleteAll(l []doomed, bin bool) {
	s := f.Shell
	s.background(func() func() {
		var gone, refused []doomed
		var stay []string
		for _, d := range l {
			name := filepath.Base(d.path)
			held, err := remove(d, bin && d.bin)
			switch {
			case held != "" && held != d.path:
				stay = append(stay, name+": "+filepath.Base(held)+" in it is in use by a program.")
			case held != "":
				stay = append(stay, name+": It is in use by a program.")
			case errors.Is(err, app.ErrNoTrash):
				refused = append(refused, d)
			case err != nil:
				stay = append(stay, name+": "+whyNot(err))
			default:
				gone = append(gone, d)
			}
		}
		return func() { f.deletedAll(gone, refused, stay) }
	})
}

func (f *files) deletedAll(gone, refused []doomed, stay []string) {
	s := f.Shell
	ids := map[string]bool{}
	dirs := 0
	for _, d := range gone {
		if d.dir {
			dirs++
		}
		if n := f.node(d.path); n != nil {
			f.removed(n)
		}
		for id, p := range s.openFiles() {
			if !d.link && within(d.path, p) {
				ids[id] = true
			}
		}
	}
	if len(gone) > 0 {
		f.Rows.one(f.Rows.Selected)
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	closed, kept := s.closeGone(list)
	text := "Nothing was deleted"
	if len(gone) > 0 {
		text = "Deleted " + counted(len(gone)-dirs, dirs)
		if len(closed) > 0 {
			text += " and closed " + count(len(closed), "tab")
		}
	}
	text = strings.TrimSpace(text + ". " + goneText(nil, kept))
	s.Refresh()
	after := func() {
		if len(refused) == 0 {
			return
		}
		names := make([]string, len(refused))
		for i, d := range refused {
			names[i] = filepath.Base(d.path)
		}
		s.whenFree(func() {
			s.AskCareful("Delete "+inWords(names)+" for good?", "The "+binName()+" does not take "+map[bool]string{true: "it", false: "them"}[len(refused) == 1]+".",
				"Delete for good", func() { f.deleteAll(refused, false) })
		})
	}
	if len(stay) == 0 {
		s.Say(text)
		after()
		return
	}
	s.whenFree(func() {
		s.Ask("Not everything was deleted", text+listNames(stay), "Close", after)
		s.dialog.single = true
	})
}
