package workbench

import (
	"fmt"
	"image"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	uishell "github.com/sushvibez/gfx/ui/shell"

	"github.com/sushvibez/gfx/ui/dock"
	"github.com/sushvibez/gfx/ui/git"
	"github.com/sushvibez/gfx/ui/keys"
	"github.com/sushvibez/gfx/ui/theme"
)

// Options configures a workbench. The zero value is a window with no tools
// that remembers nothing.
type Options struct {
	// Name is the program's, for the window's title.
	Name string
	// Logo is drawn at the left end of the title bar, 20x20, and is the
	// window's icon. Nil: none.
	Logo *render.SVG
	// Mark is a logo that is a picture, in place of Logo: it draws it px
	// pixels wide and high, and is asked for the sizes that are shown.
	Mark func(px int) image.Image
	// Width and Height are the window's first size, 1280x800 if zero.
	Width, Height int

	// Tools and Commands are registered before the project is opened, the
	// tools in the order of their icons. Register and AddCommand add
	// others later. New panics when two of these, or one and a command of
	// the workbench, want the same keys: that is a mistake in the program.
	Tools    []Tool
	Commands []Command
	// Welcome are ids of commands to offer, by their titles, where no tab
	// is open. They follow the workbench's own: open a folder, open each
	// tool that is a tab, search commands, show files.
	Welcome []string
	// Menu are ids of commands to add to the main menu, under Help. "" is a
	// line between them.
	Menu []string
	// WindowMenu are ids of commands to add to the Window menu.
	WindowMenu []string
	// Version and About, lines of text, are what Help says about the
	// program.
	Version, About string
	// NewFile makes new files of a kind, by the extension (".note"), where
	// an empty file is not one. The path is free when it is called.
	NewFile map[string]func(path string) error
	// NewProjects is what "New project" offers beside a name and a folder;
	// nil: nothing.
	NewProjects *NewProjects
	// NoExport is what the menu says beside Export while nothing in front
	// can be exported ("Only drawings").
	NoExport string
	// FileIcon names the icon of a file in the Files window by its name,
	// "" for the usual one.
	FileIcon func(name string) string
	// FileKind is the word for a file by its name ("Drawing"), which names
	// its properties; "" for "File".
	FileKind func(name string) string
	// NoViewer are the endings (".stl") of files that only another program
	// shows, even where they are written as text: their content is not read,
	// nor offered as text. A Viewer or an opener for one of them wins.
	NoViewer []string
	// GitInUse says who else is at work in the project's folder, in a
	// sentence, before its branch or its files are changed; "" for nobody.
	GitInUse func(*Workbench) string
	// GitSince are moments that the folder can be compared with, such as
	// the start of each thing that works in it.
	GitSince func(*Workbench) []GitMoment
	// Moving is asked before a file or folder of the project is moved or
	// renamed. never says why it can't be now, warn what the user has to know
	// first, such as who else is at work in it; sentences, "" for nothing. A
	// warning is always shown before anything is moved.
	Moving func(s *Workbench, path string) (never, warn string)
	// Log writes down what the user may have to find again: how a deleted
	// branch's commits can be had back. If it fails, nothing is deleted. nil:
	// there is no log.
	Log func(line string) error

	// ConfigDir keeps settings, recent projects, the user's shortcuts and
	// layouts. "" keeps nothing (see ConfigDir).
	ConfigDir string
	// Drafts is a folder only for copies of text that is not saved, so that
	// it can be restored after a crash (see DraftsID). It is to be the same
	// for all windows, and nobody else's. "" keeps none.
	Drafts string
	// LayoutRevision counts the changes of where Tools first are. A layout
	// that was saved under a lower one is given to UpgradeLayout, once.
	LayoutRevision int
	UpgradeLayout  func(*dock.Layout)
	// Project is the folder to open; "" opens none.
	Project string
	// Theme is the ID of a theme ("dark", "light", "nord", …) or System; "" is
	// the saved one, "dark" at first.
	Theme string
	// Themes are the program's own, beside the built-in ones.
	Themes []theme.Palette
	// ThemeSwitches are what else the chooser of themes offers.
	ThemeSwitches []ThemeSwitch
	// PickFolder replaces the workbench's own folder picker.
	PickFolder func() (string, bool)
	// EmbedsWindows is for panes that hold a window of another program
	// (Windows; see app.Options).
	EmbedsWindows bool
	// Sync runs background work at once, for tests and captures.
	Sync bool
}

// Command is something the user can run: from the command palette, a
// menu, a key or the title bar.
type Command struct {
	ID    string // "layout.reset"
	Title string // "Reset layout"
	Icon  string
	Keys  string // its shortcut, "" for none
	// Reserved shortcuts work while a terminal or a 3D view has focus.
	Reserved bool
	// Enabled is asked before it is offered; nil means always.
	Enabled func() bool
	// Why says in a few words why it is not, for a menu, which shows it
	// all the same. Nil says nothing.
	Why func() string
	Run func()
	// Items are a menu that it opens in the main menu, in place of Run. Nil: none.
	Items func() []MenuItem
	// Runner offers it in the title bar's run list.
	Runner bool

	title func() string // in place of Title, where it depends on what is in front
}

func (c *Command) name() string {
	if c.title != nil {
		return c.title()
	}
	return c.Title
}

// Workbench is the window's state. It belongs to the UI goroutine, except
// Post.
type Workbench struct {
	*shared
	hidden  bool     // another project of the window shows
	entered int      // how often it has come to the front
	onClose []func() // see OnClose
	onShow  []func(bool)

	beside   beside          // how files with a page and a text show
	switches map[string]bool // what the user has turned on or off (Switch)

	opts    Options
	cfg     config
	app     *uishell.App
	set     settings
	theme   theme.Theme
	colors  Colors // theme.Colors
	sysDark bool   // what the system said last
	sysSeen uint32 // app.SystemSettings then
	rev     core.Property[int]
	w, h    float32    // window size, logical
	at      [2]float32 // the pointer
	ctrl    bool       // held at a press or release of a mouse button in this frame
	shift   bool       // the same

	tools     map[string]*Tool
	toolOrder []string
	panes     map[string]*held
	focus     string   // the pane with the keyboard
	focusWas  []string // those that had it before, the last one last

	project     string
	layout      *dock.Layout
	freshLayout bool // no saved layout: tools open where they ask to

	commands map[string]*Command
	cmdOrder []string
	keymap   keys.Map
	userKeys map[string][]string
	router   keys.Router
	runner   string   // the title bar's chosen command
	runs     *runBook // nil without SetRuns
	runPill  *ui.DivEl
	gitPill  *ui.DivEl // the branch, nil when it isn't in the title bar

	problems Problems
	git      gitState
	branches gitBranches
	here     gitChoice                // the repository that Git works with
	gitAsk   *gitQuestion             // is to be asked, nil for nothing
	gitAsked map[string][]git.Program // by pathKey: were asked about since the project was opened
	gitJob   *gitJob                  // what Git is doing for the user, nil for nothing
	// commitTexts are the messages of commits that were not made yet, by the
	// pathKey of the repository, and commitText the one that was written last.
	commitTexts map[string]*ui.InputState
	commitText  *ui.InputState

	inner    innerRepos
	marksNew int               // counts the changes of git's and inner's marks
	since    map[string]string // by pathKey: see OpenSince
	gone     goneFiles
	lent     map[string]string // by tool window (Lend): the one whose place it has
	watch    fileWatch
	names    fileNames
	openers  map[string]func(path string)
	// by extension, see SetExporter and SetDescriber
	printers   map[string]func(path string) (*Print, string)
	exporters  map[string]func(path string) ([]Export, string)
	describers map[string]func(path string, show func([]Property))

	asked   map[string]bool // the documents the user has opened since the start
	inFront bool            // the window has the keyboard
	diffTab string          // the tab that the next difference takes over
	// differs are the tools for differences by extension, see SetDiffer.
	differs    map[string]string
	differPace pace
	// onProject are told of a change of project.
	onProject []func(path string)
	// framed are the panes that got the last frame's pointer input.
	framed []string

	// Drawn last, for hit tests.
	arr      dock.Arrangement
	rails    []dock.Rail
	tabRects map[int][]dock.Rect
	strips   map[int]*tabStrip
	titleL   *ui.DivEl
	titleR   *ui.DivEl

	mark *render.Image // Options.Mark in the title bar

	menu      *menu
	bar       *menuBar       // the main menu, while it is open
	pressedIn *ui.InputState // the text field that had the keyboard at the last press
	palette   *palette
	dialog    *dialog
	callout   *Callout
	spots     map[string][]*ui.DivEl              // what Place finds by name, as drawn last
	spotsWere map[string]dock.Rect                // where these were before
	places    map[string]func() (dock.Rect, bool) // the program's own
	copying   *copying                            // files into the project, from the paste to its report
	writing   *copying                            // it, while there may be something half copied
	pasted    *pasted
	lastMove  *lastMove // in place of pasted, when that came last
	cut       *cutFile
	came      map[string]origin // by pathKey: moved files that are in Git elsewhere
	movers    []Mover
	later     []func() // for when no question is open; see whenFree
	// pointing: the pointer has moved in this frame.
	pointing bool
	pages    []SettingsPage
	drag     paneDrag
	resize   dock.Splitter // as it was when its drag began
	// resizing: that drag is going on.
	resizing bool
	tips     map[tipKey]*tipState
	build    uint64  // counts View calls
	part     string  // the part of the window View is at, for tip
	partW    float32 // its width, 0 outside panels, for empty
	partH    float32 // the height of the pane's content
	notes    *pad    // nil until they are asked for
	naming   *nameEdit
	drafts   draftKeep

	choosing  bool   // the system's file dialog is open, or on its way
	message   string // the status bar's transient text
	messageAt time.Time
	closing   bool // the window may close without asking

	jobMu sync.Mutex
	jobs  []func()
	wake  func() // ends the window's wait for input
}

// New makes a workbench with the project opened. Register what else it
// shows, then Run.
func New(o Options) *Workbench {
	s := &Workbench{shared: &shared{}, opts: o, cfg: config{dir: o.ConfigDir}, tools: map[string]*Tool{}, panes: map[string]*held{},
		commands: map[string]*Command{}, layout: dock.New(), freshLayout: true, w: 1280, h: 800,
		tips: map[tipKey]*tipState{}, openers: map[string]func(string){}, tabRects: map[int][]dock.Rect{}, strips: map[int]*tabStrip{},
		printers: map[string]func(string) (*Print, string){}, exporters: map[string]func(string) ([]Export, string){}, describers: map[string]func(string, func([]Property)){}}
	s.router.Map = &s.keymap
	s.problems.s = s

	var set settings
	var notes []string
	note := func(what string, err error) {
		if err != nil {
			notes = append(notes, fmt.Sprintf("Could not read %s: %v", what, err))
		}
	}
	note("settings.json", s.cfg.read("settings.json", &set))
	note(besideFile, s.cfg.read(besideFile, &s.beside))
	note(switchesFile, s.cfg.read(switchesFile, &s.switches))
	note("projects.json", s.cfg.read("projects.json", &s.recent))
	user := map[string][]string{}
	note("keymap.json", s.cfg.read("keymap.json", &user))
	if o.Theme != "" {
		set.Theme = o.Theme
	}
	s.set, s.sysDark = set, true
	s.applyTheme()
	s.askSystem(true)

	s.addBuiltinCommands()
	for _, t := range o.Tools {
		if err := s.Register(t); err != nil {
			panic(err)
		}
	}
	if o.Drafts != "" && !web {
		if err := s.Register(draftsTool()); err != nil {
			panic(err)
		}
	}
	if s.tools[FilesID] != nil && !web {
		s.AddSettings(s.filesSettings())
	}
	for _, c := range o.Commands {
		if err := s.AddCommand(c); err != nil {
			panic(err)
		}
	}
	s.userKeys = user // from here on: these commands have theirs
	notes = append(notes, s.keymap.Override(user)...)
	s.openProject(o.Project)
	var list []Problem
	for _, n := range notes {
		list = append(list, Problem{Severity: Warning, Text: n})
	}
	s.problems.Set("Settings", list)
	if len(notes) > 0 && s.tools[ProblemsID] == nil {
		s.Say(notes[0])
	}
	return s
}

// Colors is the palette in use.
func (s *Workbench) Colors() Colors { return s.colors }

// Redraw asks for a frame, unless another project shows. UI goroutine only;
// elsewhere use Post.
func (s *Workbench) Redraw() {
	if !s.hidden {
		s.rev.Set(s.rev.Get() + 1)
	}
}

// Say shows a line in the status bar for a while.
func (s *Workbench) Say(text string) {
	s.message, s.messageAt = text, time.Now()
	s.Redraw()
}

// messageFor is how long a status message stays.
const messageFor = 8 * time.Second

// ---- work from other goroutines -----------------------------------------

// Post runs f on the UI goroutine soon and redraws. Any goroutine may call
// it.
func (s *Workbench) Post(f func()) {
	s.jobMu.Lock()
	s.jobs = append(s.jobs, f)
	wake := s.wake
	s.jobMu.Unlock()
	if wake != nil {
		wake()
	}
}

// Background runs work on a goroutine of its own, and then what it returns on
// the UI goroutine, with a redraw. With Options.Sync all of it is done before
// Background returns.
func (s *Workbench) Background(work func() func()) { s.background(work) }

func (s *Workbench) background(work func() func()) {
	if s.opts.Sync {
		if f := work(); f != nil {
			f()
		}
		s.Redraw()
		return
	}
	go func() {
		f := work()
		s.Post(func() {
			if f != nil {
				f()
			}
		})
	}()
}

// runPosted runs what Post queued.
func (s *Workbench) runPosted() {
	s.jobMu.Lock()
	jobs := s.jobs
	s.jobs = nil
	s.jobMu.Unlock()
	for _, f := range jobs {
		f()
	}
	if len(jobs) > 0 {
		s.Redraw()
	}
	s.askGitNow()
}

// ---- projects -----------------------------------------------------------

// Project is the open folder, "" when none is.
func (s *Workbench) Project() string { return s.project }

// OpenProject switches to a folder, asking first if that would stop work;
// "" closes the one that is open. In a Window the others stay open.
func (s *Workbench) OpenProject(path string) {
	if s.win != nil {
		if path == "" {
			s.win.CloseProject(s.project)
		} else {
			s.win.OpenProject(path)
		}
		return
	}
	if path != "" && s.project != "" && SamePath(path, s.project) {
		return
	}
	s.whenIdle("", "Switch project", func() { s.openProject(path) })
}

func (s *Workbench) openProject(path string) {
	if path != "" {
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}
		if st, err := os.Stat(path); err != nil || !st.IsDir() {
			s.Say("Could not open " + path + ": it is not a folder that can be read")
			path = ""
			if s.project != "" {
				return
			}
		}
	}
	s.drafts.ending = true
	if err := s.closePanesOf(""); err != nil {
		s.Say(err.Error())
	}
	s.drafts.ending = false
	s.closeDrafts()
	s.gone.stop()
	s.unwatch()
	s.dropInner()
	s.saveCommits()
	s.project, s.focus, s.git, s.names = path, "", gitState{}, fileNames{} // unwatch has ended the old list
	s.gitAsk, s.gitAsked, s.lent, s.commitTexts, s.commitText, s.since = nil, nil, nil, nil, nil, nil
	s.here = gitChoice{dir: path}
	if path != "" {
		s.here.last = s.cfg.gitPlace(path)
	}
	s.lastMove, s.cut, s.came = nil, nil, nil
	s.firstLayout()
	if s.cfg.dir != "" {
		l, err := s.cfg.layouts().Load(path)
		if err != nil {
			s.Say(err.Error())
		}
		if l != nil {
			s.layout, s.freshLayout = l, false
			if l.Revision < s.opts.LayoutRevision {
				if s.opts.UpgradeLayout != nil {
					s.opts.UpgradeLayout(l)
				}
				l.Revision = s.opts.LayoutRevision // saved with the user's next change
			}
			s.dropGone()
		}
	}
	for _, id := range s.toolOrder {
		s.placeTool(s.tools[id])
	}
	if path != "" {
		s.recent = addRecent(s.recent, path)
		s.saveRecent()
	}
	if s.app != nil && s.app.Win != nil {
		s.app.Win.SetTitle(s.windowTitle())
	}
	for _, f := range s.onProject {
		f(path)
	}
	s.focusShown()
	s.Redraw()
	s.watchFiles()
	s.openDrafts()
}

// OnProject calls f after the project has changed, before its panes are
// made: with the folder, "" when it was closed. The project that is open
// already is not told. In a Window a workbench never changes its project.
func (s *Workbench) OnProject(f func(path string)) { s.onProject = append(s.onProject, f) }

func (s *Workbench) windowTitle() string {
	switch name := s.opts.Name; {
	case s.project == "":
		return name
	case name == "":
		return filepath.Base(s.project)
	default:
		return filepath.Base(s.project) + " - " + name
	}
}

func (s *Workbench) saveRecent() {
	if err := s.cfg.write("projects.json", s.recent); err != nil {
		s.Say("Could not save the recent projects: " + err.Error())
	}
}

// layoutChanged saves the layout and redraws. Every change of the layout
// ends here.
func (s *Workbench) layoutChanged() {
	s.freshLayout = false
	s.fixedFirst()
	if s.cfg.dir != "" {
		if err := s.cfg.layouts().Save(s.project, s.layout); err != nil {
			s.Say("Could not save the layout: " + err.Error())
		}
	}
	s.watchFiles() // other files may be open
	s.Redraw()
}

// firstLayout begins a layout in which no tool has a place yet.
func (s *Workbench) firstLayout() {
	s.layout, s.freshLayout = dock.New(), true
	s.layout.Revision = s.opts.LayoutRevision
}

// ResetLayout puts every tool window back where it started.
func (s *Workbench) ResetLayout() {
	var tabs []string
	for _, g := range s.layout.Groups() {
		tabs = append(tabs, g.Tabs...)
	}
	s.firstLayout()
	for _, id := range s.toolOrder {
		s.placeTool(s.tools[id])
	}
	for _, id := range tabs { // open documents stay open
		if s.layout.HomeOf(id) == "" && s.layout.GroupOf(id) == nil {
			s.layout.MoveToMain(id, 0, -1)
		}
	}
	s.layoutChanged()
	s.focusShown()
}

// ---- panes --------------------------------------------------------------

// Open shows a pane and gives it the keyboard. id is a tool's id, or
// "tool:arg" for one of several.
func (s *Workbench) Open(id string) {
	if !s.known(id) {
		s.Say("Nothing can show " + id)
		return
	}
	delete(s.lent, id) // it was asked for: it stays
	s.layout.Show(id)
	if g := s.layout.GroupOf(id); g != nil && s.strips[g.ID] != nil {
		s.strips[g.ID].active = "" // bring its tab into view
	}
	if t := s.tools[id]; t != nil && t.Share > 0 {
		if place := s.layout.PlaceOf(id); place == dock.Bottom || place == dock.BottomRight {
			s.layout.GrowBottom(t.Share * s.h)
		}
	}
	s.layoutChanged()
	s.setFocus(id)
}

// TabIDs are the ids of the panes in the main area, group by group.
func (s *Workbench) TabIDs() []string {
	var out []string
	for _, g := range s.layout.Groups() {
		out = append(out, g.Tabs...)
	}
	return out
}

// Offer adds a pane's tab without bringing it to the front or giving it the
// keyboard: for something that the user has not asked for just now. One that
// has a place already is left as it is.
func (s *Workbench) Offer(id string) {
	if s.known(id) && s.layout.AddTab(id) {
		s.layoutChanged()
	}
}

// Show opens a pane as Open does, but leaves the keyboard where it is: for a
// tool window that goes with what the user does in another pane.
func (s *Workbench) Show(id string) {
	if !s.known(id) || s.Showing(id) {
		return
	}
	s.layout.Show(id)
	s.layoutChanged()
	s.focusShown() // it may have taken the place of the pane with the keyboard
}

// ShowBeside is Show for a pane that goes with what the user does in another
// one, of, and must not cover it: it comes to the other part of the main area,
// which is split if there is none. One that stands beside of already stays
// where it is.
func (s *Workbench) ShowBeside(id, of string) {
	if !s.known(id) || s.Showing(id) {
		return
	}
	at := s.layout.GroupOf(of)
	own := s.layout.GroupOf(id)
	if at == nil || own != nil && own.ID != at.ID || own == nil && s.layout.HomeOf(id) != "" && !s.tabTool(id) {
		s.Show(id)
		if at != nil {
			s.layout.Group = at.ID
		}
		return
	}
	group := at.ID
	other := slices.IndexFunc(s.layout.Groups(), func(g *dock.Node) bool { return g.ID != group })
	if other >= 0 {
		s.layout.MoveToMain(id, s.layout.Groups()[other].ID, -1)
	} else {
		s.layout.Split(id, group, dock.EdgeRight)
	}
	s.layout.Group = group // what is opened next goes where the user is
	s.layoutChanged()
	s.focusShown()
}

// tabTool reports whether a tool opens as a tab, though its icon is at a side.
func (s *Workbench) tabTool(id string) bool {
	i := slices.IndexFunc(s.layout.Tools, func(t dock.Tool) bool { return t.ID == id })
	return i >= 0 && s.layout.Tools[i].Tab
}

// Lend is Show for a while: GiveBack brings back the tool window whose place
// it took. It is for one that has the fields of what the user is doing.
func (s *Workbench) Lend(id string) {
	side := s.layout.HomeOf(id)
	was := s.layout.Open[side]
	if side == "" || s.Showing(id) {
		return
	}
	s.Show(id)
	if delete(s.lent, id); was != "" && s.layout.Open[side] == id {
		if s.lent == nil {
			s.lent = map[string]string{}
		}
		s.lent[id] = was
	}
}

// GiveBack ends Lend. It does nothing when the user has asked for the tool
// window meanwhile, has closed it, or has put something else there.
func (s *Workbench) GiveBack(id string) {
	was, side := s.lent[id], s.layout.HomeOf(id)
	delete(s.lent, id)
	if was == "" || s.layout.Open[side] != id || s.layout.HomeOf(was) != side || s.layout.PlaceOf(was) != "" || !s.known(was) {
		return
	}
	s.layout.Open[side] = was
	s.layoutChanged()
	s.focusShown()
}

// Showing reports whether a pane has its place in the window now: a tool
// window that is open, or the tab in front of its group.
func (s *Workbench) Showing(id string) bool { return slices.Contains(s.shownNow(), id) }

// ToggleTool opens a tool window and focuses it, or hides it when it has
// focus already.
func (s *Workbench) ToggleTool(id string) {
	switch place := s.layout.PlaceOf(id); {
	case place == "" || place == dock.Main || s.focus != id:
		s.Open(id)
	default:
		s.hide(id)
	}
}

// clickTool is a click on a tool's icon: it hides a tool window that is in
// sight, whatever has the keyboard, and shows any other.
func (s *Workbench) clickTool(id string) {
	if s.layout.PlaceOf(id) != dock.Main && s.Showing(id) {
		s.hide(id)
		return
	}
	s.Open(id)
}

// hide takes a tool window off the screen. If it had the keyboard, that goes
// back to where it was before.
func (s *Workbench) hide(id string) {
	s.layout.Hide(id)
	s.layoutChanged()
	if on := s.shownNow(); !slices.Contains(on, s.focus) {
		for _, was := range slices.Backward(s.focusWas) {
			if slices.Contains(on, was) {
				s.setFocus(was)
				return
			}
		}
	}
	s.focusShown()
}

// ClosePane closes a tab, asking first if that would stop work. A tool
// window goes back to its rail, and a fixed tab stays.
func (s *Workbench) ClosePane(id string) { s.closeThen(id, func() {}) }

// closeTabs closes tabs one after the other, but for the fixed ones. Cancel
// at one that asks leaves it and those after it.
func (s *Workbench) closeTabs(ids []string) {
	if len(ids) > 0 {
		s.closeThen(ids[0], func() { s.closeTabs(ids[1:]) })
	}
}

// closeThen closes a pane and then goes on.
func (s *Workbench) closeThen(id string, then func()) {
	if s.fixed(id) {
		if s.layout.PlaceOf(id) != dock.Main {
			s.hide(id)
		}
		then()
		return
	}
	s.whenIdle(id, "Close "+s.title(id), func() {
		s.layout.CloseTab(id)
		s.layout.Hide(id)
		h := s.panes[id]
		if err := s.closePane(id); err != nil {
			s.Say(err.Error())
		}
		if h != nil {
			if p, ok := h.pane.(TabCloser); ok {
				p.TabClosed()
			}
		}
		s.layoutChanged()
		s.focusShown()
		then()
	})
}

// whenIdle runs f, after a question when it would stop work in a pane
// (id "": in any), and another when it would lose some.
func (s *Workbench) whenIdle(id, what string, f func()) {
	s.askBusy(s.busy(id), what, func() { s.WhenSaved(id, what, f) })
}

// askBusy runs f, after a question when why names work that it stops.
func (s *Workbench) askBusy(why, what string, f func()) {
	if why == "" {
		f()
		return
	}
	s.Ask(what+"?", why+"\nThis will stop it.", what, f)
}

// WhenSaved runs f, which ends what the pane id shows (what names it:
// "Open another file"). With unsaved work in it (Tool.Keeper; id "": in any
// tool) it asks first whether to save, and f does not run on Cancel or when
// saving fails.
func (s *Workbench) WhenSaved(id, what string, f func()) {
	keep, text := s.keepers(id)
	s.askKeepers(keep, text, what, f)
}

func (s *Workbench) askKeepers(keep []Keeper, text, what string, f func()) {
	if len(keep) == 0 {
		f()
		return
	}
	s.Choose(what+"?", text,
		Choice{"Save", func() {
			for _, k := range keep {
				if err := k.Save(); err != nil {
					s.Say("Not saved: " + err.Error())
					return
				}
			}
			f()
		}},
		Choice{"Don't save", func() {
			for _, k := range keep {
				k.Discard()
			}
			f()
		}})
}

// shownNow lists the panes on screen.
func (s *Workbench) shownNow() []string {
	a := s.arrange()
	var out []string
	for _, p := range a.Panels {
		out = append(out, p.ID)
	}
	for _, g := range a.Groups {
		if g.Active != "" {
			out = append(out, g.Active)
		}
	}
	return out
}

// focusShown moves the keyboard off a pane that is no longer on screen, to
// the current tab.
func (s *Workbench) focusShown() {
	on := s.shownNow()
	if slices.Contains(on, s.focus) {
		return
	}
	next := ""
	if g := s.layout.Current(); slices.Contains(on, g.Active) {
		next = g.Active
	} else if len(on) > 0 {
		next = on[len(on)-1]
	}
	s.setFocus(next)
}

// Focused is the id of the pane with the keyboard.
func (s *Workbench) Focused() string { return s.focus }

func (s *Workbench) setFocus(id string) {
	if g := s.layout.GroupOf(id); g != nil && s.layout.Group != g.ID {
		s.layout.Group = g.ID
	}
	if id == s.focus {
		return
	}
	if h := s.panes[s.focus]; h != nil && h.pane != nil && !s.hidden {
		h.pane.SetFocused(false)
	}
	if was := s.focus; was != "" {
		s.focusWas = append(slices.DeleteFunc(s.focusWas, func(x string) bool { return x == was }), was)
		if n := len(s.focusWas); n > 16 {
			s.focusWas = slices.Delete(s.focusWas, 0, n-16)
		}
	}
	s.focus = id
	if s.app != nil && s.app.UI != nil && s.app.UI.TextFocused() {
		if s.naming != nil {
			s.naming.end(true)
		}
		s.app.UI.Focus(nil) // a field of the pane that was left; a press gives it to another after this
	}
	if h := s.panes[id]; h != nil && h.pane != nil && !s.hidden { // else enter tells it
		h.pane.SetFocused(true)
	}
	s.Redraw()
}

// SetOpener tells the Files window what opens a kind of file, by its
// extension (".txt"). "" is for every other file.
func (s *Workbench) SetOpener(ext string, open func(path string)) { s.openers[ext] = open }

// Refresh looks again at what other programs may have changed: the expanded
// folders, the files that show, the state of the repository. The workbench
// does so when its window or a project comes to the front; a program calls
// it when it knows of a change. Nothing is read twice at a time.
func (s *Workbench) Refresh() {
	if s.hidden || s.project == "" {
		return // enter will
	}
	watched := s.watch.w != nil
	if s.watchFiles(); watched && s.watch.w != nil {
		s.setWatch(false) // a drive that was away may be there again
	}
	s.FilesChanged()
	s.refreshDocuments()
	s.checkGone()
	if s.git.read {
		s.refreshGit()
		s.innerAll()
		if s.inner.stop == nil {
			s.findRepos()
		}
	}
}

// ---- input --------------------------------------------------------------

// frame takes a frame's input before the toolkit does. Keys the window or
// a pane used are blanked in place: the runner hands the same slice on.
func (s *Workbench) frame(dt float32, mouse []app.MouseEvent, ks []app.KeyEvent) {
	s.runPosted()
	s.tourFrame()
	if len(s.later) > 0 && s.dialog == nil && !s.hidden {
		f := s.later[0]
		s.later = s.later[1:]
		f()
	}
	if s.app != nil && s.app.Win != nil {
		if on := s.app.Win.Focused(); on != s.inFront {
			if s.inFront = on; on {
				s.Refresh() // other programs had their turn
				s.askSystem(false)
			} else {
				s.saveTyped()
			}
		}
	}
	if s.sysSeen != app.SystemSettings() {
		s.askSystem(true)
	}
	if s.message != "" && time.Since(s.messageAt) > messageFor {
		s.message = ""
		s.Redraw()
	}
	s.pointing, s.ctrl, s.shift = false, false, false
	for _, m := range mouse {
		if m.Kind != app.MouseCancel {
			s.at = [2]float32{m.X, m.Y}
		}
		if m.Kind == app.MouseDown || m.Kind == app.MouseUp {
			s.ctrl, s.shift = m.Ctrl, m.Shift
		}
		if m.Button == 2 && s.win != nil && !s.popup() && (m.Kind == app.MouseDown || m.Kind == app.MouseUp) {
			s.win.middle(m)
		}
		switch m.Kind {
		case app.MouseMove:
			s.pointing = true
		case app.MouseDown:
			if !s.popup() {
				s.pressedIn = s.typingIn(false)
				if id := s.arr.At(m.X, m.Y); id != "" && !s.overCallout(m.X, m.Y) && !s.overTour(m.X, m.Y) {
					s.setFocus(id)
				}
			}
		case app.MouseCancel:
			s.cancelDrag()
		}
	}
	var framed []string
	if !s.popup() && !s.drag.on {
		framed = s.shownNow()
	}
	for _, id := range s.framed {
		if !slices.Contains(framed, id) {
			s.framePane(id, dt, cancelled())
		}
	}
	s.framed = framed
	mouse = s.calloutMouse(s.tourMouse(mouse))
	for _, id := range framed {
		s.framePane(id, dt, mouse)
	}
	for i := range ks {
		if s.Key(ks[i]) {
			ks[i] = app.KeyEvent{}
		}
	}
	core.SetExternalAnimation(s, !s.hidden && s.animating()) // a key may have shown another project
}

// cancelled is what a pane's raw pointer input ends with.
func cancelled() []app.MouseEvent {
	return []app.MouseEvent{{Kind: app.MouseCancel, Button: 1}, {Kind: app.MouseCancel, Button: 2}, {Kind: app.MouseCancel, Button: 3}}
}

// framePane gives a pane its pointer input, if it is one that takes it.
func (s *Workbench) framePane(id string, dt float32, mouse []app.MouseEvent) {
	if h := s.panes[id]; h != nil {
		if f, ok := h.pane.(FrameHandler); ok {
			f.Frame(dt, mouse)
		}
	}
}

func (s *Workbench) popup() bool {
	return s.menu != nil || s.bar != nil || s.palette != nil || s.dialog != nil
}

func (s *Workbench) animating() bool {
	for _, id := range s.shownNow() {
		if h := s.panes[id]; h != nil {
			if a, ok := h.pane.(Animator); ok && a.Animating() {
				return true
			}
		}
	}
	return false
}

// Key routes one key, reporting whether the window or a pane used it.
func (s *Workbench) Key(ev app.KeyEvent) bool {
	if s.drag.on || s.win != nil && s.win.carried.on || s.carrying() != nil {
		if ev.Down && ev.Key == app.KeyEscape {
			s.cancelDrag()
		}
		return true
	}
	if ev.Key == app.KeyMenu {
		if ev.Down {
			s.menuButton() // whatever has the keyboard
		}
		return true
	}
	if s.calloutKey(ev) || s.tourKey(ev) {
		return true
	}
	f := keys.Focus{Do: s.RunCommand}
	switch {
	case s.dialog != nil:
		f.Popup = s.dialogKey
	case s.menu != nil || s.bar != nil:
		f.Popup = s.menuKey
	case s.palette != nil:
		f.Popup = s.paletteKey
	}
	if s.app != nil && s.app.UI != nil {
		f.TextField = s.app.UI.TextFocused()
	}
	if h := s.panes[s.focus]; h != nil && h.pane != nil {
		f.Pane = h.pane.HandleKey
	}
	if s.router.Route(ev, f) {
		return true
	}
	if ev.Down && ev.Key == app.KeyEscape && s.tour != nil && f.Popup == nil && !f.TextField {
		s.endTour(false)
		return true
	}
	if ev.Down && ev.Key == app.KeyEscape && s.layout.Expanded() && f.Popup == nil && !f.TextField {
		s.restore() // nothing else wants it
		return true
	}
	return false
}

// ---- commands -----------------------------------------------------------

// AddCommand registers a command, replacing one with the same id. A
// shortcut another command has is an error; the command itself is added.
func (s *Workbench) AddCommand(c Command) error {
	if s.commands[c.ID] == nil {
		s.cmdOrder = append(s.cmdOrder, c.ID)
	}
	s.keymap.Unbind(c.ID)
	s.commands[c.ID] = &c
	if c.Runner && s.runner == "" {
		s.runner = c.ID
	}
	seqs := []string{c.Keys}
	if u, ok := s.userKeys[c.ID]; ok {
		seqs = u
	}
	for _, seq := range seqs {
		if seq == "" {
			continue
		}
		if err := s.keymap.Bind(c.ID, seq, c.Reserved); err != nil {
			return fmt.Errorf("workbench: command %q: %w", c.ID, err)
		}
	}
	return nil
}

// Commands lists the ids of the registered commands, sorted.
func (s *Workbench) Commands() []string { return slices.Sorted(maps.Keys(s.commands)) }

// RunCommand runs a command, reporting false when there is none or it is
// not to be had now.
func (s *Workbench) RunCommand(id string) bool {
	c := s.commands[id]
	if c == nil || c.Enabled != nil && !c.Enabled() {
		return false
	}
	c.Run()
	return true
}

// WhyNot is the reason that a command cannot run now, as its menu shows it,
// "" for one that can or gives none.
func (s *Workbench) WhyNot(id string) string {
	c := s.commands[id]
	if c == nil || c.Why == nil || c.Enabled == nil || c.Enabled() {
		return ""
	}
	return c.Why()
}

func (s *Workbench) addBuiltinCommands() {
	inProject := func() bool { return s.project != "" }
	several := func() bool { return s.win != nil && len(s.win.list) > 1 }
	tabFocused := func() bool { return s.layout.PlaceOf(s.focus) == dock.Main }
	split := func(e dock.Edge) func() {
		return func() {
			if s.layout.Split(s.focus, s.layout.Current().ID, e) {
				s.layoutChanged()
			}
		}
	}
	closable := func(id string) bool { return !s.fixed(id) }
	canSplit := func() bool { return tabFocused() && len(s.layout.Current().Tabs) > 1 }
	say := func(why string) func() string { return func() string { return why } }
	firstClick := func(why string) func() string {
		return func() string {
			if !tabFocused() {
				return "Click a tab first"
			}
			return why
		}
	}
	noFolder := func() string {
		if web {
			return "Needs the desktop program"
		}
		return "Open a folder first"
	}
	for _, c := range append([]Command{
		{ID: "palette", Title: "Search commands", Icon: "search", Keys: "Ctrl+Shift+P", Reserved: true, Run: s.openPalette},
		{ID: "file.new", Title: "New file...", Icon: "plus", Keys: "Ctrl+N", Enabled: func() bool { return inProject() && !web }, Why: noFolder, Run: s.newFile},
		{ID: "file.newFolder", Title: "New folder...", Icon: "files", Enabled: func() bool { return inProject() && !web }, Why: noFolder, Run: s.newFolder},
		{ID: "file.open", Title: "Open file...", Icon: "file", Keys: "Ctrl+O", Enabled: func() bool { return inProject() && !web }, Why: noFolder, Run: s.chooseFile},
		{ID: "file.goto", Title: "Go to file...", Icon: "file", Keys: "Ctrl+P", Enabled: inProject, Why: noFolder, Run: s.openGoToFile},
		{ID: "file.save", Title: "Save", Icon: "save", Keys: "Ctrl+S", Enabled: func() bool { return s.toSave() != nil }, Why: say("Nothing to save"), Run: func() {
			if save := s.toSave(); save != nil {
				save()
			}
		}},
		{ID: "file.saveAll", Title: "Save all", Icon: "save", Keys: "Ctrl+Shift+S", Enabled: func() bool { return len(s.allKeepers()) > 0 }, Why: say("Nothing to save"),
			Run: func() { s.saveKeepers(s.allKeepers()) }},
		{ID: "settings", Title: "Settings...", Icon: "settings", Keys: "Ctrl+Alt+S", Run: func() { s.OpenSettings("") }},
		{ID: "properties", Title: "File properties...", title: func() string { return s.propertiesTitle() + "..." }, Icon: "info", Keys: "Alt+Enter",
			Enabled: func() bool { what, _ := s.subject(); return what != "" && !s.manyChosen() }, Run: s.showSelected,
			Why: func() string {
				if s.manyChosen() {
					return onlyOne
				}
				return "Nothing is selected"
			}},
		{ID: "export", Title: "Export...", Icon: "up", Keys: "Ctrl+E", Enabled: func() bool { _, list, _ := s.exports(); return len(list) > 0 },
			Why: func() string { _, _, why := s.exports(); return why }, Run: s.export},
		{ID: "print", Title: "Print...", Enabled: func() bool { _, p, _ := s.prints(); return p != nil && !web },
			Why: func() string { _, _, why := s.prints(); return why }, Run: s.print},
		{ID: "project.new", Title: "New project...", Icon: "plus", Enabled: func() bool { return !web }, Why: noFolder, Run: s.newProject},
		{ID: "project.open", Title: "Open project...", Icon: "files", Keys: "Ctrl+Shift+O", Enabled: s.canPickFolder, Why: noFolder, Run: s.pickFolder},
		{ID: "project.close", Title: "Close project", Icon: "close", Enabled: inProject, Why: say("No project is open"), Run: func() { s.OpenProject("") }},
		{ID: "project.properties", Title: "Project properties...", Icon: "projects", Enabled: inProject, Why: say("No project is open"), Run: s.projectProperties},
		{ID: "project.next", Title: "Next project", Icon: "right", Keys: "Ctrl+Alt+PgDown", Reserved: true, Enabled: several, Why: say("No other is open"), Run: func() { s.win.step(1) }},
		{ID: "project.previous", Title: "Previous project", Icon: "right", Keys: "Ctrl+Alt+PgUp", Reserved: true, Enabled: several, Why: say("No other is open"), Run: func() { s.win.step(-1) }},
		{ID: "tab.next", Title: "Next tab", Icon: "right", Keys: "Ctrl+Tab", Reserved: true, Run: func() { s.stepTab(1) }},
		{ID: "tab.previous", Title: "Previous tab", Icon: "right", Keys: "Ctrl+Shift+Tab", Reserved: true, Run: func() { s.stepTab(-1) }},
		{ID: "tab.close", Title: "Close tab", Icon: "close", Keys: "Ctrl+W", Enabled: func() bool { return tabFocused() && !s.fixed(s.focus) }, Why: firstClick("This tab stays"), Run: func() { s.ClosePane(s.focus) }},
		{ID: "tab.closeAll", Title: "Close all tabs", Icon: "close", Enabled: func() bool { return slices.ContainsFunc(s.TabIDs(), closable) }, Why: say("None is open"),
			Run: func() { s.closeTabs(s.TabIDs()) }},
		{ID: "tab.closeOthers", Title: "Close other tabs", Icon: "close", Enabled: func() bool { return len(s.othersThan(s.focus)) > 0 }, Why: firstClick("There are no others"),
			Run: func() { s.closeTabs(s.othersThan(s.focus)) }},
		{ID: "tab.splitRight", Title: "Split right", Icon: "splitR", Enabled: canSplit, Why: firstClick("Needs two tabs"), Run: split(dock.EdgeRight)},
		{ID: "tab.splitDown", Title: "Split down", Icon: "splitD", Enabled: canSplit, Why: firstClick("Needs two tabs"), Run: split(dock.EdgeBottom)},
		{ID: "tab.expand", Title: "Expand the tab, or bring the rest back", Icon: "max", Keys: "Shift+F12", Reserved: true, Why: firstClick(""),
			Enabled: func() bool { return tabFocused() || s.layout.Expanded() }, Run: func() { s.expand(s.focus) }},
		{ID: "layout.hideTools", Title: "Hide or show all tool windows", Icon: "max", Keys: "Ctrl+Shift+F12", Reserved: true, Run: func() {
			s.layout.HideTools()
			s.layoutChanged()
			s.focusShown()
		}},
		{ID: "git.marks", Title: "What the Git marks mean", Icon: "info", Enabled: inProject, Why: noFolder, Run: s.openLegend},
		{ID: "layout.reset", Title: "Reset layout", Icon: "refresh", Run: s.ResetLayout},
		{ID: "themes", Title: "Themes...", Icon: "settings", Run: s.openThemes},
		{ID: "help.keys", Title: "Keys...", Run: s.showKeys},
		{ID: "help.about", Title: strings.TrimSpace("About " + s.opts.Name), Icon: "info", Run: s.showAbout},
		{ID: "app.quit", Title: "Exit", Icon: "close", Keys: "Ctrl+Q", Run: s.quit},
	}, slices.Concat(s.pageCommands(), s.gitCommands(), s.changeCommands())...) {
		if err := s.AddCommand(c); err != nil {
			panic(err) // two built-in shortcuts clash
		}
	}
}

func (s *Workbench) stepTab(step int) {
	if id := s.layout.NextTab(step, s.known); id != "" {
		s.layoutChanged()
		s.setFocus(id)
	}
}

func (s *Workbench) quit() {
	if s.win != nil {
		s.win.Quit()
		return
	}
	s.whenIdle("", "Exit", func() {
		s.closing = true
		if s.app != nil && s.app.Win != nil {
			s.app.Win.Close()
		}
	})
}
