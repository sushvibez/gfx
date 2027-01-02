package workbench

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui/git"
)

// The system's bin; tests put their own here.
var (
	moveToBin = app.Trash
	hasBin    = app.HasTrash
	heldOpen  = app.InUse
)

// mostCounted is how many files of a folder are counted before it is asked
// about.
const mostCounted = 100_000

// doomed is what there is to say about a file or folder before it goes.
type doomed struct {
	path           string
	dir, link      bool
	files, folders int
	repo           bool // it has a repository of its own
	git            string
	bin            bool
	err            error
}

func lookAt(project, path string) doomed {
	d := weigh(path)
	if d.err == nil && !d.link && !cloudSynced(path, cloudRoots()) { // git would read the files
		d.git = gitSays(project, path, d.dir)
	}
	return d
}

// weigh is all of it but for what Git says.
func weigh(path string) (d doomed) {
	d.path = path
	st, err := os.Lstat(path)
	if err != nil {
		d.err = err
		return d
	}
	if d.link = app.IsLink(path, st); d.link {
		return d
	}
	d.dir, d.bin = st.IsDir(), hasBin(path)
	if d.dir {
		// Links in it are counted and not followed.
		filepath.WalkDir(path, func(p string, e fs.DirEntry, err error) error {
			switch {
			case err != nil || p == path:
			case strings.EqualFold(e.Name(), ".git"):
				d.repo = true
				if e.IsDir() {
					return fs.SkipDir
				}
			case e.IsDir():
				d.folders++
			default:
				if d.files++; d.files >= mostCounted {
					return fs.SkipAll
				}
			}
			return nil
		})
	}
	return d
}

// gitSays is what would be lost of a path that Git does not have.
func gitSays(project, path string, dir bool) string {
	in := repoAbove(project, path)
	rel, err := filepath.Rel(in, path)
	if err != nil {
		return ""
	}
	out, err := git.Repo{Dir: in}.Run("", "--literal-pathspecs", "status", "--porcelain=v2", "-z", "--untracked-files=all", "--ignore-submodules=dirty", "--", filepath.ToSlash(rel))
	if x := new(git.ProgramsError); errors.As(err, &x) {
		return "Git was not asked about it: Git is not used in this folder."
	}
	if err != nil {
		return "" // no repository, or no git
	}
	changed, unknown := 0, 0
	for _, f := range parseStatus(out).files {
		if f.index == '?' {
			unknown++
		} else {
			changed++
		}
	}
	switch {
	case !dir && unknown > 0:
		return "It is not in Git."
	case !dir && changed > 0:
		return "It has changes that are not committed."
	}
	var lines []string
	if changed > 0 {
		lines = append(lines, count(changed, "file")+" in it "+hasHave(changed)+" changes that are not committed.")
	}
	if unknown > 0 {
		lines = append(lines, count(unknown, "file")+" in it "+isAre(unknown)+" not in Git.")
	}
	return strings.Join(lines, "\n")
}

// repoAbove is the folder of the repository that a file or folder lies in,
// if that is one inside the project, else the project.
func repoAbove(project, path string) string {
	for up := filepath.Dir(path); within(project, up) && !SamePath(project, up); up = filepath.Dir(up) {
		if repoAt(up) {
			return up
		}
	}
	return project
}

func hasHave(n int) string {
	if n == 1 {
		return "has"
	}
	return "have"
}

func isAre(n int) string {
	if n == 1 {
		return "is"
	}
	return "are"
}

func binName() string {
	if runtime.GOOS == "windows" {
		return "recycle bin"
	}
	return "trash"
}

// question is the text of the question, with what is open of it.
func (d *doomed) question(open int, unsaved string) string {
	var lines []string
	say := func(text string) {
		if text != "" {
			lines = append(lines, text)
		}
	}
	if d.dir {
		files := count(d.files, "file")
		if d.files >= mostCounted {
			files = fmt.Sprintf("%d files or more", mostCounted)
		}
		if d.folders > 0 {
			files += " and " + count(d.folders, "folder")
		}
		if d.files == 0 && d.folders == 0 {
			files = "nothing"
		}
		say("It holds " + files + ".")
	}
	switch {
	case d.link:
	case open == 1 && !d.dir:
		say("It is open. Its tab will be closed.")
	case open == 1:
		say("1 of them is open. Its tab will be closed.")
	case open > 1:
		say(fmt.Sprintf("%d of them are open. Their tabs will be closed.", open))
	}
	if unsaved != "" {
		say(unsaved + " That tab stays open.")
	}
	say(d.git)
	if d.repo {
		say("It is a Git repository of its own, or has one in it: its history goes too.")
	}
	switch {
	case d.link:
		say("It is a link. Only the link is deleted, for good. What it points to stays.")
	case d.bin:
		say("It goes to the " + binName() + ".")
	default:
		say("There is no " + binName() + " for this place. It will be deleted for good.")
	}
	return strings.Join(lines, "\n")
}

// find returns the tree's node with a path, and the folder it is in.
func (f *files) find(path any) (n, in *fileNode) {
	var visit func(in *fileNode) bool
	visit = func(p *fileNode) bool {
		for _, k := range p.kids {
			if k.path == path {
				n, in = k, p
				return true
			}
			if k.dir && visit(k) {
				return true
			}
		}
		return false
	}
	if f.root != nil {
		visit(f.root)
	}
	return n, in
}

func (f *files) deleteItem(n *fileNode) MenuItem {
	return MenuItem{Label: "Delete...", Keys: "Del", Run: func() { f.askDelete(n) }}
}

// askDelete looks at a file or folder and asks whether to delete it.
func (f *files) askDelete(n *fileNode) {
	s := f.Shell
	if f.asking || n == f.root || strings.EqualFold(n.name, ".git") {
		return
	}
	f.asking = true
	project := s.project
	s.background(func() func() {
		s.allowGit(repoAbove(project, n.path))
		d := lookAt(project, n.path)
		return func() {
			f.asking = false
			switch {
			case d.err != nil:
				s.Say("Could not delete " + n.name + ": " + reason(d.err))
				s.Refresh()
				return
			case s.hidden || s.dialog != nil:
				return // the user is at something else
			}
			open, unsaved := s.openBelow(n.path)
			s.AskCareful("Delete "+n.name+"?", d.question(open, unsaved), "Delete", func() { f.delete(n, d, d.bin) })
		}
	})
}

// openBelow counts the tabs with a file at or below a path that will close,
// and says what is unsaved in the others.
func (s *Workbench) openBelow(path string) (closing int, unsaved string) {
	var texts []string
	for id, p := range s.openFiles() {
		if !within(path, p) {
			continue
		}
		if _, text := s.keepers(id); text != "" {
			if !slices.Contains(texts, text) {
				texts = append(texts, text)
			}
			continue
		}
		closing++
	}
	slices.Sort(texts)
	return closing, strings.Join(texts, "\n")
}

// delete does it, after the question; bin false is for good.
func (f *files) delete(n *fileNode, d doomed, bin bool) {
	s := f.Shell
	s.background(func() func() {
		held, err := remove(d, bin)
		return func() {
			switch {
			case held != "":
				what := filepath.Base(held)
				if rel, err := filepath.Rel(s.project, held); err == nil {
					what = filepath.ToSlash(rel)
				}
				s.Say("Nothing was deleted: " + what + " is in use by a program.")
				return
			case errors.Is(err, app.ErrNoTrash):
				if !s.hidden && s.dialog == nil {
					s.AskCareful("Delete "+n.name+" for good?", "The "+binName()+" does not take it. Nothing has been deleted yet.", "Delete for good",
						func() { f.delete(n, d, false) })
				}
				return
			case err != nil:
				s.Say("Could not delete " + n.name + ": " + reason(err))
				s.Refresh() // some of it may be gone
				return
			}
			f.removed(n)
			var ids []string
			for id, p := range s.openFiles() {
				if !d.link && within(n.path, p) {
					ids = append(ids, id)
				}
			}
			closed, stay := s.closeGone(ids)
			text := "Deleted " + n.name
			switch {
			case len(closed) == 1 && !d.dir:
				text += " and closed its tab"
			case len(closed) > 0:
				text += " and closed " + count(len(closed), "tab")
			}
			s.Say(strings.TrimSpace(text + ". " + goneText(nil, stay)))
			s.Refresh()
		}
	})
}

// remove deletes, and names the first file that a program holds open so that
// nothing could be.
func remove(d doomed, bin bool) (held string, err error) {
	st, err := os.Lstat(d.path)
	if err != nil {
		return "", err
	}
	if link := app.IsLink(d.path, st); link != d.link || st.IsDir() != d.dir && !link {
		return "", errors.New("It has changed since the question.")
	}
	if d.link {
		return "", os.Remove(d.path)
	}
	if held := heldOpen(d.path); held != "" {
		return held, nil
	}
	if bin {
		return "", moveToBin(d.path)
	}
	return "", os.RemoveAll(d.path) // takes links in it away and does not follow them
}

// removed takes a node out of the tree and selects its neighbour.
func (f *files) removed(n *fileNode) {
	at, in := f.find(n.path)
	if at == nil {
		return
	}
	i := slices.Index(in.kids, at)
	in.kids = slices.Delete(slices.Clone(in.kids), i, i+1)
	if sel, ok := f.Rows.Selected.(string); ok && within(n.path, sel) {
		switch {
		case i < len(in.kids):
			f.Rows.Selected = in.kids[i].path
		case i > 0:
			f.Rows.Selected = in.kids[i-1].path
		default:
			f.Rows.Selected = in.path
		}
	}
	f.Shell.Redraw()
}
