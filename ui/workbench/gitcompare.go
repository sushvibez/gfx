package workbench

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/git"
)

// gitCompare is the part of the Git window that compares the folder, with
// what is not committed yet, with another branch or with an earlier moment.
type gitCompare struct {
	with string    // a ref's name; "" with no moment is the main branch
	at   GitMoment // else: since then

	name           string // what it was compared with
	c              git.Comparison
	refs           git.Refs
	err            string
	have           bool
	reading, again bool
	rows           RowList
}

// read compares anew. What shows stays until then.
func (x *gitCompare) read(p *gitPane) {
	if p.repo.Dir == "" {
		return // none of several is chosen
	}
	if x.reading {
		x.again = true
		return
	}
	x.reading = true
	repo, with, at, turn := p.repo, x.with, x.at, p.turn
	p.Shell.background(func() func() {
		refs, err := repo.Refs()
		name, hash, why := "", "", ""
		if err == nil {
			name, hash, why = compareWith(repo, refs, with, at)
		}
		var c git.Comparison
		if err == nil && why == "" {
			c, err = repo.Compare(hash)
		}
		if err != nil {
			why = gitTrouble(err)
		}
		return func() {
			if p.turn != turn {
				return
			}
			x.reading = false
			if x.again {
				x.again = false
				x.read(p)
				return
			}
			x.name, x.c, x.refs, x.err, x.have = name, c, refs, why, true
		}
	})
	p.Shell.Redraw()
}

// compareWith finds the commit to compare with, or says why there is none.
func compareWith(repo git.Repo, refs git.Refs, with string, at GitMoment) (name, hash, why string) {
	if !at.At.IsZero() {
		if hash = repo.Before(at.At); hash == "" {
			return "", "", "Git does not know which commit was here at that time."
		}
		return hash[:min(8, len(hash))], hash, ""
	}
	find := func(name string) (git.Ref, bool) {
		i := slices.IndexFunc(refs.List, func(r git.Ref) bool { return r.Name == name && r.Kind != git.Tag })
		if i < 0 {
			return git.Ref{}, false
		}
		return refs.List[i], true
	}
	if with == "" {
		with = repo.Main(refs.List)
		if r, ok := find(with); ok && r.Head { // on it: with what the remote has
			if up, ok := find(r.Upstream); ok {
				return up.Name, up.Hash, ""
			}
		}
	}
	r, ok := find(with)
	switch {
	case with == "":
		return "", "", "Choose a branch to compare with."
	case !ok:
		return "", "", "There is no branch " + with + " any more."
	}
	return r.Name, r.Hash, ""
}

// CompareSince shows what has changed in the folder since a moment.
func (s *Workbench) CompareSince(m GitMoment) {
	if p := s.openGit(); p != nil {
		p.cmp.with, p.cmp.at, p.cmp.have = "", m, false
		p.show(tabCompare)
	}
}

func (p *gitPane) compareView() ui.Element {
	s, c, x := p.Shell, p.Shell.colors, &p.cmp
	if !x.have && !x.reading {
		x.read(p)
	}
	set := func(with string, at GitMoment) func() {
		return func() {
			x.with, x.at, x.have = with, at, false
			x.rows.Selected = nil
			x.read(p)
		}
	}
	label := x.name
	switch {
	case !x.at.At.IsZero():
		label = "since " + x.at.Label
	case x.with != "":
		label = x.with
	case label == "":
		label = "main branch"
	}
	drop := p.dropDown("With: "+label, "Compare with", 320, c.Blue, func() []MenuItem {
		usual := x.with == "" && x.at.At.IsZero()
		out := []MenuItem{{Label: "Main branch", Detail: "or what it has at the remote", Checked: usual, Run: set("", GitMoment{})}}
		if s.opts.GitSince != nil {
			if list := s.opts.GitSince(s); len(list) > 0 {
				out = append(out, MenuItem{})
				now := time.Now()
				for _, m := range list {
					out = append(out, MenuItem{Label: "Since " + m.Label, Detail: ago(m.At, now), Checked: x.at.At.Equal(m.At) && x.at.Label == m.Label, Run: set("", m)})
				}
			}
		}
		out = append(out, MenuItem{})
		for _, r := range x.refs.List {
			if r.Kind != git.Tag && len(out) < 50 {
				out = append(out, MenuItem{Label: r.Name, Checked: x.with == r.Name, Run: set(r.Name, GitMoment{})})
			}
		}
		return out
	})
	bar := ui.Div().Row().CrossFill().H(34).PadXY(8, 0).Gap(8).ItemsCenter().Children(drop)
	var body ui.Element
	switch {
	case !x.have:
		body = s.Empty("Comparing...", "", "", nil)
	case x.err != "":
		body = s.Empty(x.err, "", "", nil)
	case x.c.Unknown:
		body = s.Empty("The two have no commit in common.", "", "", nil)
	default:
		bar.Children(s.text(x.summary(), c.Muted).Grow().Truncate())
		body = x.rows.View(true)
	}
	return ui.Div().Col().Grow().CrossFill().Shrink().Children(bar, body)
}

// summary says how the two stand to each other.
func (x *gitCompare) summary() string {
	there := "in " + x.name
	if !x.at.At.IsZero() {
		there = "at that time"
	}
	files := count(len(x.c.Files), "file") + " " + strings.Replace(changesWord(len(x.c.Files)), "change", "differ", 1)
	switch {
	case x.c.NHere == 0 && x.c.NThere == 0 && len(x.c.Files) == 0:
		return "Nothing differs"
	case x.c.NHere == 0 && x.c.NThere == 0:
		return "The same commits, " + files
	case x.c.NThere == 0:
		return count(x.c.NHere, "commit") + " only here, " + files
	}
	// The files are against the last commit that both have.
	return count(x.c.NHere, "commit") + " only here, " + strconv.Itoa(x.c.NThere) + " only " + there + ". " + files + " from where they parted"
}

func (p *gitPane) compareRows() []Row {
	x := &p.cmp
	var out []Row
	if len(x.c.Files) > 0 {
		out = append(out, Row{Heading: true, Label: "Files  " + strconv.Itoa(len(x.c.Files))})
	}
	for _, f := range x.c.Files {
		name := strings.TrimSuffix(f.Path, "/") // an untracked folder ends in one
		r := p.changedRow([2]string{"file", f.Path}, name, f.From, f.Status, git.Spec{Which: git.Since, Hash: x.c.Fork})
		if word := gitWord(f.Status); word != "" {
			r.Detail = strings.TrimSpace(word + "  " + r.Detail)
		}
		if name != f.Path {
			r.Icon, r.Open, r.Menu = "files", nil, nil
		} else if f.Status == '?' { // git has nothing to compare it with
			r.Open = func() { p.Shell.OpenFile(filepath.Join(p.top, filepath.FromSlash(name))) }
			r.Menu = nil
		}
		out = append(out, r)
	}
	now := time.Now()
	commits := func(title, key string, list []git.Commit, all int) {
		if all == 0 {
			return
		}
		out = append(out, Row{Heading: true, Label: title + "  " + strconv.Itoa(all)})
		for _, k := range list {
			out = append(out, Row{Key: [2]string{key, k.Hash}, Icon: "git", Label: k.Subject, Detail: k.Hash[:min(8, len(k.Hash))] + "  " + k.Author + ", " + ago(k.Time, now),
				Open: func() { p.showCommit(k.Hash) }, Menu: func() []MenuItem {
					return append([]MenuItem{{Label: "Show it in the log", Run: func() { p.showCommit(k.Hash) }}, {}}, p.commitMenu(k)...)
				}})
		}
		if n := all - len(list); n > 0 {
			out = append(out, Row{Heading: true, Label: "and " + strconv.Itoa(n) + " more"})
		}
	}
	commits("Commits only here", "here", x.c.Here, x.c.NHere)
	where := x.name
	if !x.at.At.IsZero() {
		where = "at that time"
	} else {
		where = "in " + where
	}
	commits("Commits only "+where, "there", x.c.There, x.c.NThere)
	return out
}

// showCommit shows a commit in the log, which is of everything then.
func (p *gitPane) showCommit(hash string) {
	p.tab, p.part = tabLog, logList
	if p.query.Filtered() || p.branch != "" {
		p.query, p.branch = git.Query{}, ""
		p.text.SetText("")
		p.reload()
	}
	p.pick(hash)
	if i := slices.IndexFunc(p.commits, func(k git.Commit) bool { return k.Hash == hash }); i >= 0 {
		p.list.ScrollToRow(i)
	}
}
