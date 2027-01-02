package workbench

import (
	"fmt"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/git"
)

const (
	logPage  = 300 // commits read at a time
	logRowH  = 24
	laneW    = 14
	maxLanes = 14 // columns drawn; what is further right is cut
	branches = "branches"
	logList  = "log"
	fileList = "files"
)

type gitTab uint8

const (
	tabLog gitTab = iota
	tabChanges
	tabCompare
	tabWorktrees
)

// gitPane is the Git window.
type gitPane struct {
	ListPane // the changed files
	tab      gitTab
	part     string // which list of the log has the keys

	repo git.Repo // the one that Git works with (gitrepo.go)
	turn int      // counts them: what was asked of another one is dropped
	top  string   // the repository's folder
	read git.Refs // as git lists them
	refs git.Refs
	have bool // refs were read
	work []git.Worktree

	query       git.Query // without Tips
	branch      string    // the log is of this ref's name only, "" for all
	commits     []git.Commit
	nodes       []git.Node
	graph       git.Graph
	labels      map[string][]git.Ref // by hash
	more        bool                 // there are older ones
	reading     bool
	again       bool
	err         string
	load        int // the log that is being read; an older answer is dropped
	list        ui.ListState
	picked      string // the commit shown in detail
	picking     bool   // one is being read
	detail      git.Detail
	detailErr   string
	text, names *ui.InputState
	side, files RowList
	message     ui.ScrollState
	trees       RowList
	cmp         gitCompare
	leftW       float32
	rightW      float32
	dragged     float32
}

func newGit(c Context) (Pane, error) {
	dir, _ := c.Shell.gitHere()
	p := &gitPane{ListPane: NewListPane(c, 24), repo: git.Repo{Dir: dir}, part: logList, leftW: 220, rightW: 340,
		text: ui.NewInput(""), names: ui.NewInput("")}
	p.Rows.Build = p.changes
	p.trees = RowList{Build: p.treeRows, s: c.Shell, pane: c.ID, h: 24}
	p.cmp.rows = RowList{Build: p.compareRows, s: c.Shell, pane: c.ID, h: 24}
	p.side = RowList{Build: p.branchRows, s: c.Shell, pane: c.ID, h: 24, keys: &p.part, part: branches}
	p.files = RowList{Build: p.fileRows, s: c.Shell, pane: c.ID, h: 24, keys: &p.part, part: fileList}
	p.text.OnSubmit(func(s string) { p.query.Text = strings.TrimSpace(s); p.reload() })
	p.names.OnEdit(func(string) { p.Shell.Redraw() })
	if !cloudSynced(c.Project, cloudRoots()) { // git reads the files it compares
		c.Shell.refreshGit()
		c.Shell.innerAll()
		if !c.Shell.inner.looked {
			c.Shell.findRepos()
		}
	}
	return p, nil
}

// follow turns to the repository that Git works with now. What is chosen here
// is of the one before.
func (p *gitPane) follow() {
	dir, _ := p.Shell.gitHere()
	if p.repo.Dir == dir {
		return
	}
	p.repo, p.top = git.Repo{Dir: dir}, ""
	p.turn++
	p.load++
	p.read, p.refs, p.have, p.work, p.labels = git.Refs{}, git.Refs{}, false, nil, nil
	p.query, p.branch, p.commits, p.nodes, p.graph, p.more, p.err = git.Query{}, "", nil, nil, git.Graph{}, false, ""
	p.reading, p.again, p.picked, p.picking, p.detail, p.detailErr = false, false, "", false, git.Detail{}, ""
	p.list, p.message = ui.ListState{}, ui.ScrollState{}
	p.text.SetText("")
	p.names.SetText("")
	p.Rows.Selected, p.side.Selected, p.files.Selected, p.trees.Selected = nil, nil, nil, nil
	p.cmp = gitCompare{rows: p.cmp.rows}
	p.cmp.rows.Selected = nil
	if dir != "" && p.tab == tabCompare {
		p.cmp.read(p)
	}
}

// refresh looks whether branches have moved, and reads the log again if so.
// It follows the status.
func (p *gitPane) refresh() {
	if p.repo.Dir == "" {
		return // none of several is chosen
	}
	if p.reading {
		p.again = true
		return
	}
	failed := p.err != ""
	p.reading, p.err = true, ""
	repo, turn := p.repo, p.turn
	p.Shell.background(func() func() {
		refs, err := repo.Refs()
		var work []git.Worktree
		top := ""
		if err == nil {
			work, err = repo.Worktrees()
		}
		if err == nil {
			top, _ = repo.Top()
		}
		return func() {
			if p.turn != turn {
				return
			}
			p.reading = false
			if err != nil {
				p.err = err.Error()
				return
			}
			p.work, p.top = work, top
			if !p.have || failed || !reflect.DeepEqual(refs, p.read) {
				p.read = refs
				refs.List = slices.Clone(refs.List)
				slices.SortStableFunc(refs.List, func(a, b git.Ref) int { // what is checked out comes first
					switch {
					case a.Head == b.Head:
						return 0
					case a.Head:
						return -1
					}
					return 1
				})
				p.refs, p.have = refs, true
				p.labels = map[string][]git.Ref{}
				for _, r := range refs.List {
					p.labels[r.Hash] = append(p.labels[r.Hash], r)
				}
				p.readLog(max(len(p.commits), logPage))
			}
			if p.again {
				p.again = false
				p.refresh()
			}
		}
	})
}

// tips are where the log begins.
func (p *gitPane) tips() []string {
	if p.branch == "" {
		return p.refs.Tips()
	}
	for _, r := range p.refs.List {
		if r.Name == p.branch {
			return []string{r.Hash}
		}
	}
	return nil // the branch is gone
}

// reload reads the log from its start, for another query.
func (p *gitPane) reload() {
	p.list = ui.ListState{}
	p.readLog(logPage)
	p.Shell.Redraw()
}

// readLog reads the first n commits. What is shown stays until then.
func (p *gitPane) readLog(n int) {
	p.load++
	id, repo, q := p.load, p.repo, p.query
	q.Tips = p.tips()
	p.Shell.background(func() func() {
		list, err := repo.Log(q, 0, n)
		return func() {
			if p.load != id {
				return
			}
			p.commits, p.nodes, p.graph, p.more, p.err = nil, nil, git.Graph{}, len(list) == n, ""
			if err != nil {
				p.err = err.Error()
			}
			p.add(list)
			if p.picked == "" && len(p.commits) > 0 && !q.Filtered() {
				first := p.commits[0].Hash
				if p.refs.Head != "" && p.branch == "" {
					first = p.refs.Head
				}
				p.pick(first)
			}
		}
	})
}

// loadMore reads the next page.
func (p *gitPane) loadMore() {
	if !p.more {
		return
	}
	p.more = false
	id, repo, q, n := p.load, p.repo, p.query, len(p.commits)
	q.Tips = p.tips()
	p.Shell.background(func() func() {
		list, err := repo.Log(q, n, logPage)
		return func() {
			if p.load != id {
				return
			}
			if err != nil {
				p.Shell.Say("Could not read the rest of the log: " + err.Error())
				return
			}
			p.more = len(list) == logPage
			p.add(list)
		}
	})
}

func (p *gitPane) add(list []git.Commit) {
	for _, c := range list {
		p.commits = append(p.commits, c)
		if !p.query.Filtered() {
			p.nodes = append(p.nodes, p.graph.Add(c))
		}
	}
}

// pick shows a commit in detail.
func (p *gitPane) pick(hash string) {
	p.picked = hash
	p.Shell.Redraw()
	if p.picking { // held arrow keys pass many; the last one is read then
		return
	}
	p.picking = true
	repo, turn := p.repo, p.turn
	p.Shell.background(func() func() {
		d, err := repo.Detail(hash)
		return func() {
			if p.turn != turn {
				return
			}
			p.picking = false
			if p.picked != hash {
				p.pick(p.picked)
				return
			}
			p.detail, p.detailErr, p.files.Selected, p.message = d, "", nil, ui.ScrollState{}
			if err != nil {
				p.detailErr = err.Error()
			}
		}
	})
}

// ShowHistory shows the log of a file or a folder in the Git window.
func (s *Workbench) ShowHistory(file string) {
	if s.tools[GitID] == nil {
		return
	}
	dir := s.repoDir(file)
	if dir != "" {
		s.useRepo(dir)
	}
	p := s.openGit()
	if p == nil {
		return
	}
	if dir == "" && (!s.ownRepo() || p.repo.Dir == "") {
		s.Say(filepath.Base(file) + " is in no Git repository")
		return
	}
	repo, turn := p.repo, p.turn
	s.background(func() func() {
		top, err := repo.Top()
		return func() {
			if p.turn != turn {
				return
			}
			rel, err2 := filepath.Rel(resolved(top), resolved(file))
			if err != nil || err2 != nil || !filepath.IsLocal(rel) {
				s.Say(filepath.Base(file) + " is in no Git repository")
				return
			}
			if rel == "." { // the whole repository
				rel = ""
			}
			p.tab, p.part, p.query = tabLog, logList, git.Query{Path: filepath.ToSlash(rel)}
			p.text.SetText("")
			p.reload()
		}
	})
}

// resolved is a path without links, as git gives the repository's folder.
func resolved(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

func (p *gitPane) Actions() []Action {
	if p.Shell.project == "" {
		return nil
	}
	return []Action{{Icon: "refresh", Tip: "Refresh", Run: func() { p.Shell.refreshHere(); p.Shell.findRepos() }}}
}

func (p *gitPane) HandleKey(ev app.KeyEvent) bool {
	switch {
	case p.tab == tabChanges:
		return p.Rows.HandleKey(ev)
	case p.tab == tabWorktrees:
		return p.trees.HandleKey(ev)
	case p.tab == tabCompare:
		return p.cmp.rows.HandleKey(ev)
	case p.part == branches:
		return p.side.HandleKey(ev)
	case p.part == fileList:
		return p.files.HandleKey(ev)
	}
	if !ev.Down || ev.Ctrl || ev.Alt || len(p.commits) == 0 {
		return false
	}
	i := slices.IndexFunc(p.commits, func(c git.Commit) bool { return c.Hash == p.picked })
	switch ev.Key {
	case app.KeyUp:
		i--
	case app.KeyDown:
		i++
	case app.KeyPageUp:
		i -= 15
	case app.KeyPageDown:
		i += 15
	case app.KeyHome:
		i = 0
	case app.KeyEnd:
		i = len(p.commits) - 1
	default:
		return false
	}
	i = min(max(i, 0), len(p.commits)-1)
	p.list.ScrollToRow(i)
	if p.commits[i].Hash != p.picked {
		p.pick(p.commits[i].Hash)
	}
	return true
}

// ---- the window -----------------------------------------------------------

func (p *gitPane) show(t gitTab) {
	p.tab = t
	if t == tabCompare { // it is not kept up while another tab shows
		p.cmp.read(p)
	}
	p.Shell.Redraw()
}

// chooser opens the list of repositories, nil when there is only one.
func (p *gitPane) chooser() ui.Element {
	s := p.Shell
	if !s.manyRepos() {
		return nil
	}
	name := s.repoName(p.repo.Dir)
	return p.dropDown(name, "Repository "+name, 160, s.colors.Text, func() []MenuItem {
		s.readBranchesOfAll()
		return s.repoItems()[1:]
	})
}

func (p *gitPane) View() ui.Element {
	p.follow()
	s := p.Shell
	dir, g := s.gitHere()
	if dir == "" && s.project != "" {
		return s.Empty("This folder has "+strconv.Itoa(len(s.repoDirs()))+" repositories.", "Choose the one to work with.", "Choose...", s.pickRepo)
	}
	if els := p.instead(dir, g); els != nil {
		if c := p.chooser(); c != nil { // the others may well be read
			return ui.Div().Col().Grow().CrossFill().Shrink().Children(ui.Div().Row().CrossFill().H(30).PadXY(8, 0).ItemsCenter().BorderBottom(1, s.colors.Line).Children(c), els)
		}
		return els
	}
	return p.main(g)
}

// instead is what shows while there is nothing of the repository to show, nil
// when there is.
func (p *gitPane) instead(dir string, g *gitState) ui.Element {
	s := p.Shell
	inside := !SamePath(dir, s.project)
	switch {
	case s.project == "":
		return s.offerFolder("No folder is open.", "Open a folder to see its changes.")
	case !g.read && (g.reading || inside && !synced(dir)):
		return s.Empty("Reading the status...", "", "", nil)
	case !g.read:
		return s.Empty("This folder is synced to a cloud drive.", "Reading its status can download files.", "Read status", s.refreshHere)
	case g.none:
		return s.Empty("This folder is not in a Git repository.", "", "", nil)
	case g.programs != nil:
		return s.Empty("Git is not used in "+s.thisFolder(dir)+".", "Its own Git settings start programs, and that was not allowed.", "Show them...", func() { s.askGit(dir, g.programs, true) })
	case g.err != "":
		return s.Empty("Git could not read the status.", g.err, "Try again", s.refreshHere)
	}
	return nil
}

func (p *gitPane) main(g *gitState) ui.Element {
	s, c := p.Shell, p.Shell.colors
	tabs := ui.Div().Row().CrossFill().H(30).PadXY(8, 0).Gap(2).ItemsCenter().BorderBottom(1, c.Line)
	if x := p.chooser(); x != nil {
		tabs.Children(x, ui.Div().Size(6, 1))
	}
	tab := func(t gitTab, label string) {
		b := ui.Div().Row().H(24).PadXY(10, 0).Rounded(5).ItemsCenter().
			Access(ui.Access{Role: ui.RoleTab, Name: label, Selected: p.tab == t, Checked: -1, Expanded: -1}).
			OnClick(func() { p.show(t) })
		fg := c.Muted
		if p.tab == t {
			b.Bg(c.TabIdle)
			fg = c.Text
		} else {
			b.HoverBg(c.Hover)
		}
		tabs.Children(b.Children(s.text(label, fg)))
	}
	tab(tabLog, "Log")
	n := "Changes"
	if len(g.files) > 0 {
		n += "  " + strconv.Itoa(len(g.files))
	}
	tab(tabChanges, n)
	tab(tabCompare, "Compare")
	tab(tabWorktrees, "Worktrees")
	body := ui.Element(nil)
	switch p.tab {
	case tabChanges:
		body = p.Rows.View(true)
	case tabWorktrees:
		body = p.trees.View(true)
	case tabCompare:
		body = p.compareView()
	default:
		body = p.logView()
	}
	return ui.Div().Col().Grow().CrossFill().Shrink().Children(tabs, body)
}

// splitter moves the edge between two parts; dir is 1 when the part whose
// width it changes is at the left.
func (p *gitPane) splitter(w *float32, dir float32) ui.Element {
	return ui.Div().W(5).CrossFill().Cursor(app.CursorEW).BorderLeft(1, p.Shell.colors.Line).
		OnDrag(func(dx, _ float32, ph ui.DragPhase) {
			if ph == ui.DragStart {
				p.dragged = *w
			}
			*w = min(max(p.dragged+dir*dx, 120), 700)
			p.Shell.Redraw()
		})
}

func (p *gitPane) logView() ui.Element {
	s, c := p.Shell, p.Shell.colors
	if !p.have {
		if p.err == "" && !p.reading {
			p.refresh() // the status was there before this window
		}
		if p.err != "" {
			return s.Empty("Git could not read the log.", p.err, "Try again", s.refreshHere)
		}
		return s.Empty("Reading the log...", "", "", nil)
	}
	w := s.partW
	if w == 0 {
		w = 1000
	}
	row := ui.Div().Row().Grow().CrossFill().Shrink()
	part := func(name string, w float32, els ...ui.Element) *ui.DivEl {
		d := ui.Div().Col().CrossFill().Shrink().Clip()
		if w > 0 {
			d.W(w)
		} else {
			d.Grow()
		}
		return d.Children(els...)
	}
	left, right := min(p.leftW, w*0.3), min(p.rightW, w*0.45)
	mid := w
	if w >= 760 {
		mid -= left + 5
		row.Children(part(branches, left,
			ui.Div().CrossFill().Padding(5, 6, 5, 8).Children(ui.Input(p.names, left-14).SizePx(fontPx).Placeholder("Branch or tag", c.Faint).Border(1, c.Outline).Bg(c.Panel)),
			p.side.View(false)), p.splitter(&p.leftW, 1))
	}
	if w >= 520 {
		mid -= right + 5
	}
	row.Children(part(logList, 0, p.filters(mid), p.logRows(mid)))
	if w >= 520 {
		row.Children(p.splitter(&p.rightW, -1), part(fileList, right, p.detailView(right)))
	}
	return row
}

// dropDown is a button with a menu under it.
func (p *gitPane) dropDown(label, name string, w float32, fg ui.RGBA, items func() []MenuItem) ui.Element {
	s, c := p.Shell, p.Shell.colors
	b := ui.Div().Row().H(24).Padding(0, 3, 0, 7).Gap(2).Rounded(5).ItemsCenter().HoverBg(c.Hover).HoverIcon(c.Hot).Role(ui.RoleButton, name)
	b.OnClick(func() { r := b.Rect(); s.OpenMenu(r.X, r.Y+r.H+4, items()) })
	return b.Children(s.text(s.elide(label, w), fg), Icon("down", 14, c.Muted))
}

// filters is the bar above the log.
func (p *gitPane) filters(w float32) ui.Element {
	s, c := p.Shell, p.Shell.colors
	bar := ui.Div().Row().CrossFill().H(34).PadXY(8, 0).Gap(4).ItemsCenter()
	bar.Children(ui.Input(p.text, min(max(w-330, 110), 260)).SizePx(fontPx).Placeholder("Text or hash, then Enter", c.Faint).Border(1, c.Outline).Bg(c.Panel))
	drop := func(label, value string, items func() []MenuItem) {
		fg := c.Muted
		if value != "" {
			label, fg = value, c.Blue
		}
		bar.Children(p.dropDown(label, "Filter: "+label, 110, fg, items))
	}
	set := func(change func()) func() { return func() { change(); p.reload() } }
	drop("Branch", p.branch, func() []MenuItem {
		out := []MenuItem{{Label: "All branches", Checked: p.branch == "", Run: set(func() { p.branch = "" })}}
		for _, r := range p.refs.List {
			if r.Kind != git.Tag && len(out) < 40 {
				out = append(out, MenuItem{Label: r.Name, Checked: p.branch == r.Name, Run: set(func() { p.branch = r.Name })})
			}
		}
		return out
	})
	drop("User", p.query.Author, func() []MenuItem {
		out := []MenuItem{{Label: "Everybody", Checked: p.query.Author == "", Run: set(func() { p.query.Author = "" })}}
		seen := map[string]bool{}
		for _, c := range p.commits {
			if !seen[c.Author] && len(out) < 30 {
				seen[c.Author] = true
				out = append(out, MenuItem{Label: c.Author, Checked: p.query.Author == c.Author, Run: set(func() { p.query.Author = c.Author })})
			}
		}
		return out
	})
	since := ""
	if !p.query.Since.IsZero() {
		since = "Since " + p.query.Since.Format("2 Jan")
	}
	drop("Date", since, func() []MenuItem {
		out := []MenuItem{{Label: "Any time", Checked: since == "", Run: set(func() { p.query.Since = time.Time{} })}}
		for _, x := range []struct {
			label string
			days  int
		}{{"Last 24 hours", 1}, {"Last 7 days", 7}, {"Last 30 days", 30}, {"Last year", 365}} {
			out = append(out, MenuItem{Label: x.label, Run: set(func() { p.query.Since = time.Now().AddDate(0, 0, -x.days) })})
		}
		return out
	})
	where := ""
	if p.query.Path != "" {
		where = path.Base(p.query.Path)
	}
	drop("Path", where, func() []MenuItem {
		return []MenuItem{{Label: "All files", Checked: p.query.Path == "", Run: set(func() { p.query.Path = "" })},
			{Label: "Choose a path...", Run: func() {
				s.Prompt("Show the commits that changed", "A file or a folder, from the repository's folder.", p.query.Path, "Show", func(v string) {
					p.query.Path = strings.Trim(filepath.ToSlash(strings.TrimSpace(v)), "/")
					p.reload()
				})
			}}}
	})
	if p.query.Filtered() || p.branch != "" {
		bar.Children(s.button("close", "Show everything", 22, c.Muted, set(func() { p.query, p.branch = git.Query{}, ""; p.text.SetText("") })))
	}
	return bar
}

// lane is the colour of a line of the graph.
func (p *gitPane) lane(i int) ui.RGBA { l := &p.Shell.theme.Lanes; return ui.RGB(l[i%len(l)]) }

func (p *gitPane) logRows(w float32) ui.Element {
	s, c := p.Shell, p.Shell.colors
	switch {
	case p.err != "":
		return s.Empty("Git could not read the log.", p.err, "Try again", p.reload)
	case len(p.commits) == 0 && p.refs.Head == "":
		return s.Empty("There is no commit yet.", "", "", nil)
	case len(p.commits) == 0:
		return s.Empty("No commit matches.", "", "", nil)
	}
	now := time.Now()
	focused := s.focus == p.id && p.part == logList
	return ui.Div().Col().Grow().Padding(0, 0, 4, 4).Children(ui.List(&p.list, logRowH, len(p.commits), func(i int) ui.Element {
		if i >= len(p.commits)-logPage/4 && p.more {
			s.Post(p.loadMore)
		}
		k := p.commits[i]
		box := ui.Div().Key(k.Hash).Row().H(logRowH).Padding(0, 10, 0, 0).Gap(8).ItemsCenter().Clip().
			Access(ui.Access{Role: ui.RoleListItem, Name: k.Subject, Selected: k.Hash == p.picked, Checked: -1, Expanded: -1})
		switch {
		case k.Hash == p.picked && focused:
			box.Bg(c.RowFocus)
		case k.Hash == p.picked:
			box.Bg(c.Row)
		default:
			box.HoverBg(c.Hover)
		}
		box.OnClick(func() { p.part = logList; p.pick(k.Hash) })
		box.OnSecondaryClick(func() {
			p.part = logList
			p.pick(k.Hash)
			b := box.Rect()
			s.OpenMenu(b.X+40, b.Y+b.H, p.commitMenu(k))
		})
		if p.nodes != nil {
			lanes := min(p.nodes[i].Width(), maxLanes)
			if i > 0 {
				lanes = max(lanes, min(p.nodes[i-1].Width(), maxLanes))
			}
			box.Children(ui.NewCanvas(float32(lanes)*laneW+4, logRowH, func(r *render.Renderer2D, rect ui.Rect) { p.drawGraph(r, rect, i, k.Hash == p.refs.Head) }))
		} else {
			box.Children(ui.Div().W(4))
		}
		fg := c.Text
		if len(k.Parents) > 1 {
			fg = c.Faint
		}
		box.Children(s.text(k.Subject, fg).Grow().Truncate())
		labels := p.labels[k.Hash]
		// They leave room for the subject, the author and the date.
		most := 2
		if w < 560 {
			most = 1
		}
		wide := min(130, max(40, (w-360)/float32(most)-17))
		for n, l := range labels {
			if n == most {
				box.Children(s.text("+"+strconv.Itoa(len(labels)-n), c.Muted))
				break
			}
			col := c.Green
			switch {
			case l.Head:
				col = c.Yellow
			case l.Kind == git.Remote:
				col = c.Blue
			case l.Kind == git.Tag:
				col = c.Muted
			}
			box.Children(ui.Div().Row().Gap(3).ItemsCenter().Children(Icon("tag", 14, col), s.text(s.elide(l.Name, wide), c.Muted)))
		}
		if w >= 420 {
			box.Children(ui.Div().Row().W(76).ItemsCenter().Children(s.text(k.Author, dim(fg, c)).Grow().Truncate()))
		}
		return box.Children(ui.Div().Row().W(112).ItemsCenter().Children(s.text(ago(k.Time, now), dim(fg, c)).Grow().Truncate()))
	}).Grow().AutoHideBar())
}

func (p *gitPane) commitMenu(k git.Commit) []MenuItem {
	about := "the commit " + k.Hash[:min(8, len(k.Hash))] + ", \"" + oneLine(k.Subject, 80) + "\""
	return []MenuItem{{Label: "Copy the hash", Run: func() { app.SetClipboardText(k.Hash) }},
		{Label: "Copy the subject", Run: func() { app.SetClipboardText(k.Subject) }}, {},
		p.Shell.gitLine("newBranch", "New branch here...", func() { p.Shell.gitNewBranch(p.repo.Dir, k.Hash, about) })}
}

func dim(fg ui.RGBA, c Colors) ui.RGBA {
	if fg == c.Text {
		return c.Muted
	}
	return fg
}

// drawGraph draws one row's part of the graph: the lines from the middle of
// the row above, and those to the middle of the row below.
func (p *gitPane) drawGraph(r *render.Renderer2D, rect ui.Rect, i int, head bool) {
	if i >= len(p.nodes) {
		return
	}
	x := func(col int) float32 { return rect.X + 10 + float32(col)*laneW }
	mid := rect.Y + rect.H/2
	r.PushClip(rect.X, rect.Y, rect.W, rect.H)
	defer r.PopClip()
	lines := func(segs []git.Seg, top float32) {
		for _, g := range segs {
			var l render.Path
			l.MoveTo(x(g.From), top)
			l.LineTo(x(g.To), top+rect.H)
			r.StrokePathAA(&l, 1.6, p.lane(g.Color))
		}
	}
	if i > 0 {
		lines(p.nodes[i-1].Down, mid-rect.H)
	}
	n := p.nodes[i]
	lines(n.Down, mid)
	const dot = 4
	cx := x(n.Col)
	if head {
		r.FillRoundRect(cx-dot-2, mid-dot-2, 2*dot+4, 2*dot+4, dot+2, p.lane(n.Color))
		r.FillRoundRect(cx-dot-0.5, mid-dot-0.5, 2*dot+1, 2*dot+1, dot+0.5, p.Shell.colors.Panel)
		r.FillRoundRect(cx-dot+1, mid-dot+1, 2*dot-2, 2*dot-2, dot-1, p.lane(n.Color))
		return
	}
	r.FillRoundRect(cx-dot, mid-dot, 2*dot, 2*dot, dot, p.lane(n.Color))
}

// ago is a time as one speaks of it.
func ago(t, now time.Time) string {
	d := now.Sub(t)
	day := func(t time.Time) time.Time { y, m, d := t.Date(); return time.Date(y, m, d, 0, 0, 0, 0, t.Location()) }
	t = t.In(now.Location())
	switch days := int(day(now).Sub(day(t)).Hours()/24 + 0.5); {
	case d < 0:
		return t.Format("2 Jan 2006")
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return count(int(d.Minutes()), "minute") + " ago"
	case days == 0:
		return "today " + t.Format("15:04")
	case days == 1:
		return "yesterday " + t.Format("15:04")
	case t.Year() == now.Year():
		return t.Format("2 Jan 15:04")
	}
	return t.Format("2 Jan 2006")
}

// ---- the lists -------------------------------------------------------------

func (p *gitPane) branchRows() []Row {
	c := p.Shell.colors
	show := func(name string) func() {
		return func() { p.branch = name; p.reload() }
	}
	out := []Row{{Key: "all", Icon: "git", Label: "All branches", Open: show("")}}
	if p.refs.Detached && p.refs.Head != "" {
		out = append(out, Row{Heading: true, Label: "At " + p.refs.Head[:min(8, len(p.refs.Head))] + ", on no branch"})
	}
	filter := strings.ToLower(strings.TrimSpace(p.names.Text.Get()))
	for _, k := range []struct {
		kind  git.RefKind
		title string
	}{{git.Local, "Local"}, {git.Remote, "Remote"}, {git.Tag, "Tags"}} {
		var rows []Row
		for _, r := range p.refs.List {
			if r.Kind != k.kind || !strings.Contains(strings.ToLower(r.Name), filter) {
				continue
			}
			x := Row{Key: [2]string{k.title, r.Name}, Icon: "git", Label: r.Name, Open: show(r.Name)}
			if k.kind == git.Tag {
				x.Icon = "tag"
			}
			if r.Head {
				x.Icon, x.IconColor = "tag", c.Yellow
			}
			if r.Ahead > 0 {
				x.Detail = fmt.Sprintf("+%d ", r.Ahead)
			}
			if r.Behind > 0 {
				x.Detail += fmt.Sprintf("-%d", r.Behind)
			}
			if r.Gone {
				x.Detail = "its remote is gone"
			}
			x.Menu = func() []MenuItem {
				m := []MenuItem{{Label: "Show its log", Run: x.Open}, {Label: "Copy the name", Run: func() { app.SetClipboardText(r.Name) }}}
				if r.Worktree != "" && !SamePath(r.Worktree, p.top) {
					m = append(m, MenuItem{Label: "Open its worktree", Icon: "projects", Run: func() { p.Shell.OpenProject(filepath.FromSlash(r.Worktree)) }})
				}
				return append(m, p.refMenu(r)...)
			}
			rows = append(rows, x)
		}
		if len(rows) > 0 {
			out = append(append(out, Row{Heading: true, Label: k.title}), rows...)
		}
	}
	return out
}

// refMenu is what can be done with a branch or a tag.
func (p *gitPane) refMenu(r git.Ref) []MenuItem {
	s, dir := p.Shell, p.repo.Dir
	branch := s.gitLine("newBranch", "New branch here...", func() { s.gitNewBranch(dir, r.Hash, r.Name) })
	switch {
	case r.Kind == git.Tag:
		return []MenuItem{{}, branch}
	case r.Head:
		return []MenuItem{{}, s.gitItem("push"), s.gitItem("pull"), branch}
	}
	_, g := s.gitHere()
	out := []MenuItem{{Label: "Compare this folder with it", Run: func() {
		p.cmp.with, p.cmp.at, p.cmp.have = r.Name, GitMoment{}, false
		p.show(tabCompare)
	}}, {},
		s.gitLine("switch", "Switch to it...", func() { s.gitSwitch(dir, r) }),
		s.gitLine("merge", "Merge it into "+g.branch+"...", func() { s.gitMerge(dir, r) }), branch}
	if r.Kind == git.Local {
		out = append(out, s.gitLine("delete", "Delete it...", func() { s.gitDelete(dir, r) }))
	}
	return out
}

func (p *gitPane) treeRows() []Row {
	c := p.Shell.colors
	var out []Row
	for _, w := range p.work {
		dir := filepath.FromSlash(w.Path)
		r := Row{Key: w.Path, Icon: "files", Label: filepath.Base(dir), Detail: w.Branch + "   " + dir}
		switch {
		case w.Bare:
			r.Detail = "bare   " + dir
		case w.Branch == "":
			r.Detail = "at " + w.Hash[:min(8, len(w.Hash))] + "   " + dir
		}
		switch {
		case p.top != "" && SamePath(w.Path, p.top):
			r.Chip = "This one"
		case w.Prunable:
			r.Chip, r.LabelColor = "Its folder is gone", c.Faint
		case !w.Bare:
			r.Open = func() { p.Shell.OpenProject(dir) }
			r.Menu = func() []MenuItem {
				return []MenuItem{{Label: "Open as project", Icon: "projects", Run: r.Open}, {Label: "Copy the path", Run: func() { app.SetClipboardText(dir) }}}
			}
		}
		if w.Locked {
			r.Detail += "   locked"
		}
		out = append(out, r)
	}
	return out
}

// statusColor tells the kinds of change apart.
func (s *Workbench) statusColor(b byte) ui.RGBA {
	c := s.colors
	switch b {
	case 'A', 'C', '?': // as in the file tree
		return c.New
	case 'D':
		return c.Muted
	case 'U':
		return c.Conflict
	}
	return c.Changed
}

// changedRow is a file in a list of changes.
func (p *gitPane) changedRow(key any, name, from string, b byte, spec git.Spec) Row {
	dir := path.Dir(name)
	if dir == "." {
		dir = ""
	}
	detail := dir
	if from != "" {
		detail += " (was " + from + ")"
	}
	r := Row{Key: key, Icon: "file", Label: path.Base(name), LabelColor: p.Shell.statusColor(b), Detail: strings.TrimSpace(detail)}
	spec.Path, spec.From = name, from
	spec = p.Shell.specIn(p.repo.Dir, spec)
	r.Open = func() { p.Shell.ShowDiff(spec) }
	r.Menu = func() []MenuItem {
		at := filepath.Join(p.top, filepath.FromSlash(name))
		return []MenuItem{{Label: "Show the changes", Run: r.Open},
			{Label: "Open the file", Icon: "file", Disabled: p.top == "", Run: func() { p.Shell.OpenFile(at) }},
			{Label: "Show its history", Icon: "git", Run: func() {
				p.tab, p.query = tabLog, git.Query{Path: name}
				p.text.SetText("")
				p.reload()
			}}}
	}
	return r
}

// fileRows are the commit's files under their folders.
func (p *gitPane) fileRows() []Row {
	var out []Row
	list := slices.Clone(p.detail.Files)
	slices.SortStableFunc(list, func(a, b git.Change) int { return strings.Compare(path.Dir(a.Path), path.Dir(b.Path)) })
	last := "."
	for _, f := range list {
		dir := path.Dir(f.Path)
		if dir != last {
			out = append(out, Row{Key: [2]string{"folder", dir}, Icon: "files", Label: dir})
			last = dir
		}
		r := p.changedRow(f.Path, f.Path, f.From, f.Status, git.Spec{Hash: p.detail.Hash})
		r.Detail = strings.TrimSpace(strings.TrimPrefix(r.Detail, dir))
		if dir != "." {
			r.Depth = 1
		}
		out = append(out, r)
	}
	return out
}

func (p *gitPane) detailView(w float32) ui.Element {
	s, c, d := p.Shell, p.Shell.colors, &p.detail
	switch {
	case p.picked == "":
		return s.Empty("Choose a commit to see its changes.", "", "", nil)
	case p.detailErr != "":
		return s.Empty("The commit cannot be read.", p.detailErr, "", nil)
	case d.Hash == "":
		return s.Empty("Reading the commit...", "", "", nil)
	}
	head := count(len(d.Files), "file")
	if len(d.Parents) > 1 {
		head += ", against the first parent"
	}
	files := ui.Div().Col().GrowBy(1).CrossFill().Shrink().Children(
		ui.Div().Row().H(30).PadXY(12, 0).ItemsCenter().Children(s.text(head, c.Muted)), p.files.View(true))
	subject, body, _ := strings.Cut(d.Message, "\n")
	in := w - 28
	text := ui.Div().Col().Padding(10, 14, 14, 14).Gap(8).Children(ui.Wrapped(subject, c.Text, in).SizePx(fontPx).FontFamily(familySemibold))
	if body = strings.Trim(body, "\n"); body != "" {
		text.Children(ui.Wrapped(body, c.Text, in).SizePx(fontPx))
	}
	who := d.Author + " <" + d.Email + ">, " + d.Time.Format("2 Jan 2006 15:04")
	if d.Committer != d.Author {
		who += "\ncommitted by " + d.Committer + ", " + d.Committed.Format("2 Jan 2006 15:04")
	}
	text.Children(ui.Wrapped(d.Hash[:min(10, len(d.Hash))]+"  "+who, c.Muted, in).SizePx(fontPx))
	message := ui.Scroll(&p.message).GrowBy(1).AutoHideBar().Children(text)
	return ui.Div().Col().Grow().CrossFill().Shrink().Children(files, ui.Div().CrossFill().H(1).Bg(c.Line), message)
}

// changes are the changed files of the folder.
func (p *gitPane) changes() []Row {
	s := p.Shell
	_, g := s.gitHere()
	head := Row{Key: "branch", Icon: "git", Label: g.branch, Menu: func() []MenuItem {
		return []MenuItem{s.gitItem("commit"), s.gitItem("push"), s.gitItem("pull"), {}, s.gitItem("switch"), s.gitItem("newBranch")}
	}}
	switch {
	case g.upstream == "":
		head.Detail = "no upstream"
	case g.ahead == 0 && g.behind == 0:
		head.Detail = "up to date with " + g.upstream
	default:
		head.Detail = strconv.Itoa(g.ahead) + " ahead, " + strconv.Itoa(g.behind) + " behind " + g.upstream
	}
	out := []Row{head}
	section := func(title string, which git.Which, state func(gitFile) byte) {
		var rows []Row
		for _, f := range g.files {
			b := state(f)
			if b == 0 || b == '.' {
				continue
			}
			from := ""
			if b == 'R' || b == 'C' {
				from = f.from
			}
			name := strings.TrimSuffix(f.path, "/") // an untracked folder ends in one
			r := p.changedRow([2]string{title, f.path}, name, from, b, git.Spec{Which: which})
			if word := gitWord(b); word != "" {
				r.Detail = strings.TrimSpace(word + "  " + r.Detail)
			}
			if name != f.path {
				r.Icon, r.Open, r.Menu = "files", nil, nil
			} else if b == '?' { // git has nothing to compare it with
				r.Open = func() { p.Shell.OpenFile(filepath.Join(p.top, filepath.FromSlash(name))) }
				r.Menu = nil
			}
			rows = append(rows, r)
		}
		if len(rows) > 0 {
			out = append(append(out, Row{Heading: true, Label: title + "  " + strconv.Itoa(len(rows))}), rows...)
		}
	}
	only := func(b, want byte) byte {
		if b == want {
			return b
		}
		return 0
	}
	change := func(b byte) byte {
		if b == '?' || b == 'U' {
			return 0
		}
		return b
	}
	section("Conflicts", git.Changed, func(f gitFile) byte { return only(f.index, 'U') })
	section("Staged", git.Staged, func(f gitFile) byte { return change(f.index) })
	section("Changed", git.Changed, func(f gitFile) byte { return change(f.worktree) })
	section("Untracked", git.Changed, func(f gitFile) byte { return only(f.index, '?') })
	if len(g.files) == 0 {
		out = append(out, Row{Heading: true, Label: "No changes"})
	}
	return out
}
