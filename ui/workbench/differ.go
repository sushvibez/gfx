package workbench

import (
	"errors"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/sushvibez/gfx/ui/git"
)

// Differ is a pane that shows a difference in its own way (SetDiffer). It
// reads the two states with git.Repo.Sides.
type Differ interface {
	Pane
	// DiffChanged says that the repository may have changed: its commits or
	// its index. It is called on the UI goroutine, also while the pane is
	// hidden. The pane follows files in the folder by itself.
	DiffChanged()
}

// SetDiffer names the tool that shows what changed in a kind of file, by its
// extension (".svg"), wherever lines would be compared for others. The tool is
// registered as Hidden; each of its panes is for one difference, which OpenDiff
// tells. DiffTool stays for the text of such files.
func (s *Workbench) SetDiffer(ext, tool string) {
	if s.differs == nil {
		s.differs = map[string]string{}
	}
	s.differs[strings.ToLower(ext)] = tool
}

// differ is the tool for a file, "" where lines are compared.
func (s *Workbench) differ(file string) string {
	if t := s.differs[strings.ToLower(path.Ext(file))]; t != "" && s.tools[t] != nil {
		return t
	}
	return ""
}

// OpenDiff says which difference a pane is for that is made with c. ask is
// true if reading it could download files from a cloud drive and the user has
// not asked for it: the pane was only open the last time.
func (s *Workbench) OpenDiff(c Context) (spec git.Spec, ask bool, err error) {
	v, err := url.ParseQuery(c.Arg)
	if err != nil {
		return spec, false, err
	}
	spec = git.Spec{Hash: v.Get("h"), Path: v.Get("p"), From: v.Get("f")}
	if rel := filepath.FromSlash(v.Get("r")); rel != "" {
		if !filepath.IsLocal(rel) {
			return spec, false, errors.New("the repository is not in this folder")
		}
		spec.Dir = filepath.Join(c.Project, rel)
		s.allowGit(spec.Dir)
	}
	switch v.Get("w") {
	case "staged":
		spec.Which = git.Staged
	case "changed":
		spec.Which = git.Changed
	case "since":
		spec.Which = git.Since
	}
	return spec, spec.Which != git.OfCommit && s.diffTab != c.ID && (synced(c.Project) || synced(spec.Dir)), nil
}

// DiffTitle is a tab's title for a difference: "page.svg (since the last
// commit)".
func DiffTitle(x git.Spec) string {
	what := x.Hash[:min(8, len(x.Hash))]
	switch x.Which {
	case git.Staged:
		what = "staged"
	case git.Changed:
		what = "changed"
	case git.Since:
		if what = "since " + what; x.Hash == "HEAD" {
			what = "since the last commit"
		}
	}
	return path.Base(x.Path) + " (" + what + ")"
}

// diffsChanged tells the panes that SetDiffer is about.
func (s *Workbench) diffsChanged() {
	s.soon(&s.differPace, func() {
		s.differPace.rest(gitRest)
		for _, h := range s.panes {
			if d, ok := h.pane.(Differ); ok {
				d.DiffChanged()
			}
		}
	})
}
