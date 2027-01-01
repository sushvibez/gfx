package workbench

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/ui"
	uishell "github.com/sushvibez/gfx/ui/shell"
)

// WindowConfig configures a Window.
type WindowConfig struct {
	// New makes the workbench of a project folder ("": no folder is open),
	// with its tools registered: workbench.New with Options.Project. It is
	// called when the project is first shown. Options.ConfigDir is to be
	// the same for all.
	New func(project string) (*Workbench, error)
	// ConfigDir remembers which projects are open. "" remembers nothing.
	ConfigDir string
	// Project is shown first, beside those that were open the last time.
	Project string
	// Attention says that something in a project waits for the user, and
	// what ("Needs input"). It is asked for every open project, shown or
	// not, whenever one of them has posted work. Nil: nothing ever does.
	Attention func(project string) (text string, ok bool)
	// News is the same for what the user has not looked at yet and what does
	// not wait ("Finished"). It counts where Attention says nothing.
	News func(project string) (text string, ok bool)
	// Activity is asked for the order in which the open projects are listed.
	// Those in which nothing runs stand at the end, in a group that can be
	// closed at once. Nil: only what the user does counts.
	Activity func(project string) Activity
	// Leave is asked before projects are closed, or the window (quit): it
	// calls then to go on, now or after a question of its own
	// (Workbench.Choose on Window.Current). Work in the panes is asked
	// about after it, and the user may still cancel there: what cannot be
	// undone belongs into last (or nil), which runs just before the
	// projects close. Nil: nothing else is asked.
	Leave func(projects []string, quit bool, then func(last func()))
	// Rename is run by the command to rename a project, with its folder: it
	// asks for the name, closes the project (CloseProjectThen), renames the
	// folder, tells the window (ProjectMoved) and opens it again. Nil: there
	// is no such command.
	Rename func(project string)
	// Closing is asked when the user closes the window: its own button,
	// Alt+F4, the taskbar, but not the command to exit. True means that the
	// program sees to it, now or a little later: it hides the window
	// (Window.Hide), or ends it. Nil, or false, is Window.Quit.
	Closing func() bool
	// Frame is called after each frame's work, also while the window is
	// hidden, at least four times a second: to compare what little a
	// program wants to know, not to work. Nil: nobody wants to know.
	Frame func()
	// Front is called when the window has opened and whenever it comes to
	// the front again: the time to look at what other programs may have
	// changed, on another goroutine. Nil: nobody wants to know.
	Front func()
	// Stalled is told, on another goroutine, when the window hangs and why:
	// shell.Options.Stalled. Nil: nobody wants to know.
	Stalled func(uishell.Stall)
}

// TitleButton is a button of the program's own in the title bar, for
// something that is there only at times.
type TitleButton struct {
	Label, Icon string
	Tip         string // what the pointer over it says; "" for the label
	Run         func()
}

// Window is one window with several projects open. Each has a Workbench of
// its own: its layout, panes and state stay as they are while another one
// shows. A project that does not show draws nothing and gets no input; what
// its goroutines Post still runs.
//
// It belongs to the UI goroutine.
type Window struct {
	o       WindowConfig
	shared  *shared
	list    []*openProject // in the order of their tabs
	cur     *openProject
	boxes   []projectBox // their tabs, as drawn last
	carried projectDrag
	overTab *openProject // under the pointer
	pressed *openProject // with the middle button
	// back is where a project that was closed for a moment has its tab again.
	back struct {
		path string
		at   int
	}
	app     *uishell.App
	signs   []string // what Attention and News last said, by project
	closing bool     // the window may close without asking
	done    bool
	inFront bool // the window has the keyboard
	away    bool // see Hide
	button  *TitleButton
	note    *TitleNote
	used    time.Time // the last of the projects' times
	saved   time.Time // when they were last written
	putOff  int       // how often Repack has found the graphics card busy, in a row

	jobMu sync.Mutex // guards what follows
	jobs  []func()
	wake  func()
}

// Post runs f on the UI goroutine, soon. It may be called from any goroutine.
// Unlike what is posted to a Workbench, f also runs when the project that
// showed is closed by then.
func (w *Window) Post(f func()) {
	w.jobMu.Lock()
	w.jobs = append(w.jobs, f)
	wake := w.wake
	w.jobMu.Unlock()
	if wake != nil {
		wake()
	}
}

func (w *Window) runPosted() {
	w.jobMu.Lock()
	jobs := w.jobs
	w.jobs = nil
	w.jobMu.Unlock()
	for _, f := range jobs {
		f()
	}
	if len(jobs) > 0 {
		w.cur.wb.Redraw()
	}
}

// InFront reports whether the user works with the window: it is there and
// has the keyboard.
func (w *Window) InFront() bool { return w.inFront && !w.away }

// Hidden reports whether Hide has taken the window from the screen.
func (w *Window) Hidden() bool { return w.away }

// Hide takes the window from the screen and from the taskbar. Everything in
// it goes on as in a project that does not show, and nothing is drawn. The
// program has to have another way back to Show, such as an icon in the
// system tray.
func (w *Window) Hide() {
	if w.away {
		return
	}
	w.away = true
	w.cur.wb.leave()
	if w.app != nil && w.app.Win != nil {
		w.app.Win.Hide()
	}
}

// Show brings the window to the front, hidden, minimised or only behind
// others.
func (w *Window) Show() {
	if w.away {
		w.away = false
		w.cur.wb.enter()
	}
	if w.app != nil && w.app.Win != nil {
		w.app.Win.Raise()
	}
}

// SetTitleButton shows a button in the title bar, whichever project shows,
// until it is called with nil.
func (w *Window) SetTitleButton(b *TitleButton) {
	w.button = b
	w.cur.wb.Redraw()
}

// openProject is a project of the window's list. One that has not been
// shown yet has no workbench.
type openProject struct {
	path string
	wb   *Workbench
	used time.Time // when the user last did something there
}

// shared is what the workbenches of a window have in common.
type shared struct {
	recent []string
	win    *Window // nil for a workbench by itself
	tour   *touring
	// clip is what was copied in a file tree; see ownClip.
	clip struct {
		paths []string
		cut   bool
		count uint32 // rises with each copy
	}
}

// openFile remembers the open projects.
const openFile = "open.json"

type openState struct {
	Projects []string `json:"projects"`
	Current  string   `json:"current"`
	// Used is when something last happened in each, in milliseconds since 1970.
	Used map[string]int64 `json:"used,omitempty"`
}

// NewWindow makes a window with the projects that were open the last time,
// and Project. Only the one that shows is loaded.
func NewWindow(o WindowConfig) (*Window, error) {
	w := &Window{o: o, shared: &shared{}}
	w.shared.win = w
	var was openState
	readErr := config{dir: o.ConfigDir}.read(openFile, &was)
	for _, p := range was.Projects {
		if p != "" && w.find(p) == nil {
			x := &openProject{path: p}
			if at := was.Used[p]; at > 0 {
				x.used = time.UnixMilli(at)
			}
			w.list = append(w.list, x)
		}
	}
	first := was.Current
	if o.Project != "" {
		first = o.Project
		if abs, err := filepath.Abs(first); err == nil {
			first = abs
		}
	}
	var openErr error
	if first != "" {
		openErr = w.open(first)
	}
	if w.cur == nil {
		if err := w.showEmpty(); err != nil {
			return nil, err
		}
	}
	if err := errors.Join(openErr, readErr); err != nil {
		w.cur.wb.Say(err.Error())
	}
	return w, nil
}

// Current is the workbench that shows.
func (w *Window) Current() *Workbench { return w.cur.wb }

// Workbenches are those of the projects that have been shown.
func (w *Window) Workbenches() []*Workbench {
	var out []*Workbench
	for _, p := range w.list {
		if p.wb != nil {
			out = append(out, p.wb)
		}
	}
	return out
}

// Projects are the folders of the open projects, as opened.
func (w *Window) Projects() []string {
	var out []string
	for _, p := range w.list {
		if p.path != "" {
			out = append(out, p.path)
		}
	}
	return out
}

func (w *Window) find(path string) *openProject {
	for _, p := range w.list {
		if p.path == path || p.path != "" && path != "" && SamePath(p.path, path) {
			return p
		}
	}
	return nil
}

// OpenProject shows a project, opening it if it is not. The others stay
// open.
func (w *Window) OpenProject(path string) {
	if err := w.open(path); err != nil {
		w.cur.wb.Say(err.Error())
	}
}

func (w *Window) open(path string) error {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	p := w.find(path)
	if p == nil || p.wb == nil {
		if st, err := os.Stat(path); err != nil || !st.IsDir() {
			return fmt.Errorf("could not open %s: it is not a folder that can be read", path)
		}
	}
	if p == nil {
		p = &openProject{path: path}
	}
	return w.show(p)
}

// showEmpty shows the window with no folder.
func (w *Window) showEmpty() error {
	p := w.find("")
	if p == nil {
		p = &openProject{}
	}
	return w.show(p)
}

// show brings a project to the front. When that fails nothing changes.
func (w *Window) show(p *openProject) error {
	if w.away {
		w.Show()
	}
	if p == w.cur {
		return nil
	}
	if p.wb == nil {
		if err := w.load(p); err != nil {
			return err
		}
	}
	if !slices.Contains(w.list, p) {
		at := len(w.list)
		if w.back.path != "" && SamePath(w.back.path, p.path) {
			at = min(w.back.at, at)
			w.back.path = ""
		}
		w.list = slices.Insert(w.list, at, p)
	}
	old := w.cur
	if old != nil {
		old.wb.leave()
	}
	w.cur = p
	w.use(p)
	p.wb.enter()
	if p.path != "" {
		w.shared.recent = addRecent(w.shared.recent, p.path)
		p.wb.saveRecent()
	}
	// The window without a folder was only a start, unless there is work in it.
	if old != nil && old.path == "" && old.wb.busy("") == "" {
		if keep, _ := old.wb.keepers(""); len(keep) == 0 {
			w.drop(old)
		}
	}
	w.changed()
	return nil
}

// Load makes the workbench of an open project that has not been shown yet,
// for something in it that is to work already. What shows does not change.
// A project that is not open stays so.
func (w *Window) Load(path string) error {
	p := w.find(path)
	if p == nil || p.wb != nil {
		return nil
	}
	return w.load(p)
}

func (w *Window) load(p *openProject) error {
	wb, err := w.o.New(p.path)
	if err != nil {
		return fmt.Errorf("could not open %s: %w", nameOf(p.path), err)
	}
	w.adopt(wb)
	p.wb = wb
	return nil
}

// adopt makes a new workbench one of the window's.
func (w *Window) adopt(wb *Workbench) {
	if w.cur == nil {
		w.shared.recent = wb.recent
	}
	wb.shared = w.shared
	wb.hidden = true
	if w.o.Rename != nil {
		err := wb.AddCommand(Command{ID: "project.rename", Title: "Rename project...", Enabled: func() bool { return wb.project != "" },
			Why: func() string { return "No project is open" }, Run: func() { w.o.Rename(wb.project) }})
		if err != nil {
			wb.Say(err.Error())
		}
	}
	if w.cur != nil && wb.theme != w.cur.wb.theme {
		wb.set, wb.sysDark = w.cur.wb.set, w.cur.wb.sysDark
		wb.applyTheme()
	}
	if w.app != nil {
		wb.join(w.app)
	}
}

// drop closes a workbench and takes it off the list.
func (w *Window) drop(p *openProject) {
	w.list = slices.DeleteFunc(w.list, func(x *openProject) bool { return x == p })
	if p.wb != nil {
		if err := p.wb.Close(); err != nil && w.cur != nil && w.cur != p {
			w.cur.wb.Say(err.Error())
		}
	}
}

// changed follows a change of the list or of what shows.
func (w *Window) changed() {
	if w.app != nil && w.app.Win != nil {
		w.app.Win.SetTitle(w.cur.wb.windowTitle())
	}
	if err := w.save(); err != nil {
		w.cur.wb.Say("Could not save which projects are open: " + err.Error())
	}
	w.look()
	w.cur.wb.Redraw()
}

// save writes which projects are open.
func (w *Window) save() error {
	w.saved = time.Now()
	st := openState{Projects: w.Projects(), Current: w.cur.path, Used: map[string]int64{}}
	for _, p := range w.list {
		if at := w.lastUse(p); p.path != "" && !at.IsZero() {
			st.Used[p.path] = at.UnixMilli()
		}
	}
	return config{dir: w.o.ConfigDir}.write(openFile, st)
}

// CloseProject closes an open project, asking first if that would stop or
// lose work. The one that was used last shows next.
func (w *Window) CloseProject(path string) {
	if p := w.find(path); p != nil && path != "" {
		w.close([]*openProject{p}, nil)
	}
}

// close closes projects, asking first about work, and calls then (or nil)
// when it has.
func (w *Window) close(list []*openProject, then func()) {
	what := "Close them"
	if len(list) == 1 {
		what = "Close " + nameOf(list[0].path)
	}
	w.asked(list, what, func() {
		if w.remove(list) && then != nil {
			then()
		}
	})
}

// remove closes projects without a question. They stay when nothing else can
// be shown.
func (w *Window) remove(list []*openProject) bool {
	goes := func(p *openProject) bool { return slices.Contains(list, p) }
	if goes(w.cur) {
		next := slices.DeleteFunc(slices.Clone(w.list), goes)
		slices.SortStableFunc(next, func(a, b *openProject) int { return w.lastUse(b).Compare(w.lastUse(a)) })
		var err error
		for _, q := range next {
			if err = w.show(q); err == nil {
				break
			}
		}
		if goes(w.cur) {
			err = w.showEmpty()
		}
		if goes(w.cur) {
			w.cur.wb.Say(err.Error())
			return false
		}
	}
	for _, p := range list {
		if slices.Contains(w.list, p) {
			w.drop(p)
		}
	}
	w.changed()
	return true
}

// asked runs then once everything that closing projects would stop or lose
// has been asked about.
func (w *Window) asked(list []*openProject, what string, then func()) {
	rest := func(last func()) {
		w.settle(list, what, func() {
			if last != nil {
				last()
			}
			then()
		})
	}
	if w.o.Leave != nil {
		var paths []string
		for _, p := range list {
			paths = append(paths, p.path)
		}
		w.o.Leave(paths, false, rest)
		return
	}
	rest(nil)
}

// Asking reports whether a question waits for the user's answer. After
// QuitThen, none and a window that is still open mean that the user has
// cancelled it, or that something could not be saved.
func (w *Window) Asking() bool { return w.cur.wb.dialog != nil }

// settle runs then once the work in the panes of these projects has been
// asked about.
func (w *Window) settle(list []*openProject, what string, then func()) {
	var busy, unsaved []string
	var keep []Keeper
	for _, p := range list {
		if p.wb == nil {
			continue
		}
		prefix := ""
		if len(list) > 1 {
			prefix = nameOf(p.path) + ": "
		}
		add := func(to *[]string, text string) {
			for _, line := range strings.Split(text, "\n") {
				if line != "" {
					*to = append(*to, prefix+line)
				}
			}
		}
		add(&busy, p.wb.busy(""))
		k, text := p.wb.keepers("")
		keep = append(keep, k...)
		add(&unsaved, text)
	}
	if w.away && len(busy)+len(unsaved) > 0 {
		w.Show() // for the question
	}
	s := w.cur.wb
	s.askBusy(strings.Join(busy, "\n"), what, func() { s.askKeepers(keep, strings.Join(unsaved, "\n"), what, then) })
}

// Busy reports whether closing the window would stop or lose work in a pane
// of any project: whether QuitThen would ask.
func (w *Window) Busy() bool {
	for _, wb := range w.Workbenches() {
		if keep, _ := wb.keepers(""); len(keep) > 0 || wb.busy("") != "" {
			return true
		}
	}
	return false
}

// Quit closes the window, asking first if that would stop or lose work.
func (w *Window) Quit() {
	if w.o.Leave == nil {
		w.QuitThen("Exit", nil)
		return
	}
	w.o.Leave(w.ByActivity(), true, func(last func()) { w.QuitThen("Exit", last) })
}

// QuitThen is Quit by a program that has its own reason, such as a restart,
// and has settled already what WindowConfig.Leave would ask. what names it
// on the button of a question about work that would stop or be lost. then
// runs when nothing speaks against closing any more, just before.
func (w *Window) QuitThen(what string, then func()) {
	w.settle(w.ordered(w.list), what, func() {
		if then != nil {
			then()
		}
		w.closing = true
		if w.app != nil && w.app.Win != nil {
			w.app.Win.Close()
		}
	})
}

// mayClose answers a request to close the window that did not come from
// the workbench: Alt+F4, the taskbar.
func (w *Window) mayClose() bool {
	if !w.closing {
		w.userCloses() // closes the window by itself when there is nothing to ask
	}
	return w.closing
}

func (w *Window) userCloses() {
	if w.o.Closing == nil || !w.o.Closing() {
		w.Quit()
	}
}

// step shows the next open project (1) or the one before (-1).
func (w *Window) step(d int) {
	i := slices.Index(w.list, w.cur)
	if n := len(w.list); n > 1 {
		if err := w.show(w.list[(i+d+n)%n]); err != nil {
			w.cur.wb.Say(err.Error())
		}
	}
}

// ---- who waits ------------------------------------------------------------

// attention is what a project waits for the user with.
func (w *Window) attention(path string) (string, bool) {
	if w.o.Attention == nil || path == "" {
		return "", false
	}
	return w.o.Attention(path)
}

// look draws the window again when there is something else to say about a
// project.
func (w *Window) look() {
	now := make([]string, len(w.list))
	for i, p := range w.list {
		if text, x := w.projectSign(p); x == Waits || x == News {
			now[i] = p.path + "\x00" + string(rune('0'+x)) + text
		} else if x == Works {
			now[i] = p.path + "\x00works"
		}
		if w.o.Activity != nil && w.group(p) == nothingRuns { // the list of projects has these apart
			now[i] += "\x00"
		}
	}
	if !slices.Equal(now, w.signs) {
		w.signs = now
		w.cur.wb.Redraw()
	}
}

// ---- running ----------------------------------------------------------------

// Run opens the window and returns when it is closed.
func (w *Window) Run() error {
	o := w.cur.wb.WindowOptions()
	o.Stalled = w.o.Stalled
	return uishell.Run(o, w.Hooks())
}

// View builds the project that shows.
func (w *Window) View() ui.Element { return w.cur.wb.View() }

func (w *Window) frame(dt float32, mouse []app.MouseEvent, ks []app.KeyEvent) {
	w.runPosted()
	for _, p := range slices.Clone(w.list) {
		if (p != w.cur || w.away) && p.wb != nil {
			p.wb.runPosted()
		}
	}
	if w.app != nil && w.app.Win != nil {
		if on := w.app.Win.Focused(); on != w.inFront {
			if w.inFront = on; on && w.o.Front != nil {
				w.o.Front()
			}
		}
	}
	if !w.away {
		w.input(mouse, ks)
		w.cur.wb.frame(dt, mouse, ks)
	}
	w.look()
	if w.o.Frame != nil {
		w.o.Frame()
	}
}

func (w *Window) attach(a *uishell.App) {
	w.app = a
	setFonts(a.R2)
	for _, wb := range w.Workbenches() {
		wb.join(a)
	}
	if a.Win != nil {
		w.jobMu.Lock()
		w.wake = a.Win.Wake
		w.jobMu.Unlock()
		a.Win.OnCloseRequest = w.mayClose
		w.cur.wb.setIcon(a.Win)
	}
}

func (w *Window) detach() {
	w.app = nil
	w.jobMu.Lock()
	w.wake = nil
	w.jobMu.Unlock()
	for _, wb := range w.Workbenches() {
		wb.app = nil
	}
}

// Close closes every project. The list of open ones stays for the next
// start.
func (w *Window) Close() error {
	if w.done {
		return nil
	}
	w.done = true
	errs := []error{w.save()}
	for _, wb := range w.Workbenches() {
		errs = append(errs, wb.Close())
	}
	return errors.Join(errs...)
}

func nameOf(path string) string {
	if path == "" {
		return "No folder"
	}
	return filepath.Base(path)
}

// ---- a workbench in a window --------------------------------------------------

// Window is the window with several projects that this workbench is in, nil
// when it is a window by itself.
func (s *Workbench) Window() *Window { return s.shared.win }

// Shown reports whether the workbench is the one its window shows.
func (s *Workbench) Shown() bool { return !s.hidden }

// OnClose calls f when the workbench has closed its panes for good: to
// free what belongs to its project. The last one added is called first.
func (s *Workbench) OnClose(f func()) { s.onClose = append(s.onClose, f) }

// OnShow calls f when the window goes to another project and when it comes
// back to this one: for a pane that holds much only while it is looked at.
func (s *Workbench) OnShow(f func(shown bool)) { s.onShow = append(s.onShow, f) }

// join gives the workbench the window's renderer.
func (s *Workbench) join(a *uishell.App) {
	s.app = a
	if a.Win != nil {
		s.jobMu.Lock()
		s.wake = a.Win.Wake
		s.jobMu.Unlock()
	}
}

// leave stops drawing and input. Everything else goes on.
func (s *Workbench) leave() {
	s.menu, s.bar, s.palette = nil, nil, nil
	s.cancelDrag()
	s.resizing = false
	for _, id := range s.framed {
		s.framePane(id, 0, cancelled())
	}
	s.framed = nil
	if h := s.panes[s.focus]; h != nil && h.pane != nil {
		h.pane.SetFocused(false)
	}
	s.build++
	s.dropTips()
	core.SetExternalAnimation(s, false)
	if s.app != nil && s.app.UI != nil {
		s.app.UI.Focus(nil)
	}
	s.saveTyped()
	s.hidden = true
	s.unwatch() // enter looks at everything again
	for _, f := range s.onShow {
		f(false)
	}
}

func (s *Workbench) enter() {
	s.hidden = false
	s.entered++
	for _, f := range s.onShow {
		f(true)
	}
	if s.message != "" { // said while nobody could read it
		s.messageAt = time.Now()
	}
	if h := s.panes[s.focus]; h != nil && h.pane != nil {
		h.pane.SetFocused(true)
	}
	s.Refresh()
	s.Redraw()
}
