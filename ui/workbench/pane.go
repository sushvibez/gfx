// Package workbench is the window of a desktop tool that is worked in all
// day, after today's code editors: a title bar with the project, rails of
// icons, tool windows docked at the left, the right and the bottom, tabs
// that split, a status bar, menus, a command palette with rebindable
// shortcuts, a dark and a light theme. The user moves the panes, and each
// project folder keeps its layout.
//
// The program supplies panes: a Tool names one, says where it starts and
// makes it when it is first shown. Files, Projects, Problems and Git are
// ready-made tools to add.
//
//	w := workbench.New(workbench.Options{
//		Name:      "sketchbook",
//		ConfigDir: workbench.ConfigDir("sketchbook"),
//		Tools: []workbench.Tool{
//			workbench.FilesTool(),
//			{ID: "page", Title: "Page", Icon: "image", Open: true, New: newPage},
//		},
//	})
//	err := w.Run()
//
// The layout itself is plain data in ui/dock, and who gets a key press is
// decided in ui/keys. examples/workbench is a small program.
//
// On the web there are no folders and no git: the Files window opens
// nothing and Git says so. The rest works as on the desktop.
package workbench

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/ui"
	uishell "github.com/sushvibez/gfx/ui/shell"

	"github.com/sushvibez/gfx/ui/dock"
)

// Pane is the content of a tool window or a tab.
type Pane interface {
	ID() string                  // stable, used to save the layout
	Title() string               //
	View() ui.Element            // built every frame, on the UI goroutine
	SetFocused(bool)             //
	HandleKey(app.KeyEvent) bool // true when used
	Close() error                // releases processes and GPU objects
}

// What a pane may do besides; the workbench looks for these methods.
type (
	// FrameHandler gets the window's raw pointer input each frame, before
	// the interface does: cameras and other direct input. It is called
	// only while the pane shows, and not while a popup is open. When that
	// begins, and when the pane is hidden, it gets one last call with a
	// MouseCancel for each button, since it will not see their release.
	FrameHandler interface {
		Frame(dt float32, mouse []app.MouseEvent)
	}
	// Renderer3D records offscreen 3D work (a render.View3D) each frame,
	// after layout and before the interface is painted. Its tool must be
	// registered with Scene3D.
	Renderer3D interface {
		Encode3D(enc *gpu.CommandEncoder) error
	}
	// Animator reports whether the pane needs frames without input.
	Animator interface{ Animating() bool }
	// Actioner puts buttons in the pane's header.
	Actioner interface{ Actions() []Action }
	// Optioner puts entries of its own at the top of the pane's options menu.
	Optioner interface{ Options() []MenuItem }
	// Header puts something of the pane's own, such as its tabs, beside the
	// title in the header of a docked tool window, in at most that width; nil
	// for nothing. It is asked just before View, and not at all where the
	// pane has no header: among the tabs of the main area.
	Header interface {
		Header(width float32) ui.Element
	}
	// Editor is a pane that the Edit menu works on: it gives what one of the
	// menu's actions does there now, or nil while it can't be done. Text
	// fields that have the keyboard need nothing for it. A pane with other
	// keys than the usual ones, such as a terminal, says so with
	// EditKey(ui.EditAction) string.
	Editor interface {
		EditAction(ui.EditAction) func()
	}
	// Menuer has menus of its own in the main menu, between Edit and Window,
	// while it is the tab in front. Where the window is too narrow for all the
	// titles they are together in one menu, called group.
	Menuer interface {
		Menus() (group string, menus []Menu)
	}
	// Commander has commands for the command search, while it is the tab in
	// front. What is in a Menuer's menus is found there anyhow, except for
	// disabled items: this is for the rest.
	Commander interface{ Commands() []MenuItem }
	// Busier names work that closing the pane would stop ("an export is
	// running"), or "". The workbench asks before it closes such a pane, or the
	// window.
	Busier interface{ Busy() string }
	// Filer shows a file. When that is deleted, by whomever, and does not
	// come back, the workbench closes the pane, unless its tool's Keeper has
	// unsaved work. FileTool's panes have this already.
	Filer interface {
		// File is the whole path of the file that shows now, "" for none.
		File() string
		// FileGone is called before the pane closes: a pane whose content
		// outlives it drops what came from the file.
		FileGone()
	}
	// FileFollower is a Filer that wants to know when the file it shows may be
	// another one on disk. FileChanged is called on the UI goroutine, also
	// while the pane is behind another tab, after a notice about the file and
	// each time the window looks again at what other programs did: often for
	// nothing, and after the pane's own saving too. FileTool's panes have this
	// already.
	FileFollower interface{ FileChanged() }
	// TabCloser has content that outlives the pane. It is told, after Close,
	// that the user has closed the tab, so that nobody waits to see that
	// content again; not when the project or the window closes.
	TabCloser interface{ TabClosed() }
)

// Keeper knows what a tool has changed and not written to disk. The
// workbench asks whether to save it before it closes the tool's pane, the
// project or the window, whether or not the tool has been shown. A tool has
// one (Tool.Keeper), or each of its panes is one, for what it shows itself;
// its tab then has a mark while there is something to save. The mark is asked
// for whenever the tabs are drawn: see Marker.
type Keeper interface {
	// Unsaved says what would be lost ("plan.txt has changes that are not
	// saved."), "" for nothing.
	Unsaved() string
	// Save writes it. After an error nothing is closed.
	Save() error
	// Discard drops it, back to what is on disk.
	Discard()
}

// Marker is for a tool's Keeper whose Unsaved takes long, such as one that
// compares the whole document: HasUnsaved is what the mark on the tab goes by,
// and has to be cheap. It may be behind for a moment; Unsaved still decides
// what is asked before something closes.
type Marker interface{ HasUnsaved() bool }

// Drafter is a tool's Keeper (Tool.Keeper) whose unsaved work gets a copy in
// Options.Drafts, as unsaved text does, and is offered again after a crash. It
// calls DraftChanged after each change.
type Drafter interface {
	Keeper
	Marker
	// Draft is the work as it is now, on the UI goroutine. With ok false it
	// can't be told at the moment: an older copy stays until DraftChanged is
	// called again.
	Draft() (d Draft, ok bool)
	// Restore shows the work of a copy, not saved, and calls done once
	// DraftChanged can have a new copy made of it, or with the reason why it
	// can't be shown. Without a call the copy stays, and is offered again.
	Restore(d Draft, done func(error))
}

// Draft is unsaved work in a form that a tool can go on with.
type Draft struct {
	// Path is the file that it belongs to, or that it would be saved as. Was
	// says that there was one, with this size and time.
	Path string
	Was  bool
	Size int64
	Mod  time.Time

	// Data is the work. Base, which may be nil, is what it goes with and does
	// not change while the user works: it is written once. Sum names it
	// (drafts.SumOf).
	Data string
	Base []byte
	Sum  string
	// Err says why there can be no copy.
	Err error
}

// Action is a button with an icon.
type Action struct {
	Icon, Tip string
	Run       func()
	On        bool // one of several ways, and the one that is chosen
}

// Menu is a menu of the main menu. Items is asked each time it opens.
type Menu struct {
	Title string
	Items func() []MenuItem
}

// Context is what a pane is made with.
type Context struct {
	// ID is the pane's id: the tool's, or "tool:arg" for one of several.
	// Pane.ID must return it.
	ID, Arg string
	// Project is the open folder, "" when none is.
	Project string
	Shell   *Workbench // the window it is in
	// App has the window, GPU device, renderer and fonts. In a test with
	// no renderer it is nil.
	App *uishell.App
	// Post runs f on the UI goroutine soon, from any goroutine, and
	// redraws. Everything else here is for the UI goroutine only.
	Post func(f func())
	// Redraw asks for a frame after a change of state that is not a
	// core.Property.
	Redraw func()
}

// Tool registers a kind of pane.
type Tool struct {
	ID    string
	Title string
	Icon  string // see HasIcon and RegisterIcon
	// Slot is where it is first docked. Main (or "") makes it a tab.
	Slot dock.Slot
	// Open shows it in a project's first layout.
	Open bool
	// Share is how much of the window's height it opens with at the bottom,
	// while the user has not sized that panel. 0: the usual height.
	Share float32
	// Scene3D says its panes implement Renderer3D.
	Scene3D bool
	// Keys opens it or closes it. Reserved keys also work while a terminal
	// or a 3D view has focus: keep them few.
	Keys     string
	Reserved bool
	// New makes a pane, the first time it is shown. Nil, with a Notice,
	// holds the place of a pane whose provider is not there yet.
	New func(Context) (Pane, error)
	// Notice is the text shown while New is nil.
	Notice string
	// Keeper is asked about unsaved work; nil when there never is any.
	Keeper Keeper
	// Hidden keeps it off the menus until it is opened with an argument:
	// for documents ("text:path").
	Hidden bool
	// Badge puts a dot on the icon while ok: something in the tool wants
	// attention. The colour is the severity's; Info is a ring, as News is.
	// It is asked every frame.
	Badge func(*Workbench) (s Severity, ok bool)
	// Tab, with a side as Slot, puts the icon on that side's rail and
	// opens the tool as a tab. Where the user moves it, it opens from then.
	Tab bool
	// Fixed keeps it: its tab has no x, stands first in its group and stays
	// in view while others scroll, and no command closes it. The user can move
	// it to another place, and hide it at a side, where its icon stays. A
	// layout without it gets it back.
	Fixed bool

	notes    *NotesOptions
	commands func(*Workbench) []Command // that come with it
	exts     []string                   // FileTool's: those of its viewers
	own      []string                   // and those that only a viewer shows
}

// kindOf splits a pane id into its tool and argument.
func kindOf(id string) (tool, arg string) {
	tool, arg, _ = strings.Cut(id, ":")
	return tool, arg
}

// Register adds a tool, or replaces the one with the same id: a provider
// registers the real pane over a placeholder. Call it before
// Run, or later on the UI goroutine.
func (s *Workbench) Register(t Tool) error {
	if t.ID == "" || strings.Contains(t.ID, ":") {
		return fmt.Errorf("workbench: %q is not a tool id", t.ID)
	}
	if t.New == nil && t.Notice == "" {
		return fmt.Errorf("workbench: tool %q has neither New nor Notice", t.ID)
	}
	if t.Slot == "" {
		t.Slot = dock.Main
	}
	old, replaced := s.tools[t.ID]
	if replaced {
		if err := s.closePanesOf(t.ID); err != nil {
			s.Say(err.Error())
		}
		s.keymap.Unbind("tool." + old.ID)
	} else {
		s.toolOrder = append(s.toolOrder, t.ID)
	}
	s.tools[t.ID] = &t
	s.placeTool(&t)
	var err error
	if !t.Hidden {
		id := t.ID
		err = s.AddCommand(Command{ID: "tool." + id, Title: t.Title, Icon: t.Icon, Keys: t.Keys, Reserved: t.Reserved,
			Run: func() { s.ToggleTool(id) }})
	}
	if t.notes != nil {
		err = errors.Join(err, s.AddCommand(s.notesCommand()))
	}
	if t.commands != nil {
		for _, c := range t.commands(s) {
			err = errors.Join(err, s.AddCommand(c))
		}
	}
	s.Redraw()
	return err
}

// placeTool gives a tool its first place in the layout.
func (s *Workbench) placeTool(t *Tool) {
	if t.Slot != dock.Main && t.Tab {
		if s.layout.AddTabTool(t.ID, t.Slot) && t.Open && s.freshLayout {
			s.layout.AddTab(t.ID)
		}
	} else if t.Slot != dock.Main {
		s.layout.AddTool(t.ID, t.Slot, t.Open && s.freshLayout)
	} else if t.Open && s.freshLayout && s.layout.GroupOf(t.ID) == nil {
		s.layout.MoveToMain(t.ID, 0, -1)
	}
	if t.Fixed {
		if s.layout.GroupOf(t.ID) == nil && s.layout.HomeOf(t.ID) == "" {
			s.layout.AddTab(t.ID)
		}
		s.fixedFirst()
	}
}

// fixed: the pane is one that stays.
func (s *Workbench) fixed(id string) bool {
	t := s.tools[id]
	return t != nil && t.Fixed
}

// fixedFirst puts the fixed tabs at the head of their groups.
func (s *Workbench) fixedFirst() {
	for _, g := range s.layout.Groups() {
		slices.SortStableFunc(g.Tabs, func(a, b string) int {
			switch x, y := s.fixed(a), s.fixed(b); {
			case x && !y:
				return -1
			case y && !x:
				return 1
			}
			return 0
		})
	}
}

// known reports whether a pane can be shown: its tool is registered.
func (s *Workbench) known(id string) bool {
	kind, arg := kindOf(id)
	t := s.tools[kind]
	return t != nil && (!t.Hidden || arg != "")
}

// title and iconOf describe a pane, made or not.
func (s *Workbench) title(id string) string {
	if p := s.panes[id]; p != nil && p.pane != nil {
		if t := p.pane.Title(); t != "" {
			return t
		}
	}
	kind, arg := kindOf(id)
	if kind == FileID && arg != "" {
		return path.Base(filepath.ToSlash(arg)) // a tab that has not been shown yet
	}
	if t := s.tools[kind]; t != nil {
		return t.Title
	}
	return id
}

func (s *Workbench) iconOf(id string) string {
	kind, _ := kindOf(id)
	if t := s.tools[kind]; t != nil && t.Icon != "" {
		return t.Icon
	}
	return "file"
}

// held is a pane the workbench has made, or why it could not.
type held struct {
	pane Pane
	err  error
}

// pane returns the pane with that id, making it on first use.
func (s *Workbench) pane(id string) *held {
	if h := s.panes[id]; h != nil {
		return h
	}
	kind, arg := kindOf(id)
	t := s.tools[kind]
	if t == nil {
		return &held{err: fmt.Errorf("nothing shows %q", id)}
	}
	h := &held{}
	if t.New != nil {
		h.pane, h.err = t.New(Context{ID: id, Arg: arg, Project: s.project, Shell: s, App: s.app, Post: s.Post, Redraw: s.Redraw})
		if h.err == nil && h.pane == nil {
			h.err = fmt.Errorf("%s has nothing to show", t.Title)
		}
	}
	s.panes[id] = h
	if h.pane != nil {
		h.pane.SetFocused(s.focus == id)
	}
	return h
}

func (s *Workbench) closePane(id string) error {
	h := s.panes[id]
	delete(s.panes, id)
	if h == nil || h.pane == nil {
		return nil
	}
	if err := h.pane.Close(); err != nil {
		return fmt.Errorf("closing %s: %w", id, err)
	}
	return nil
}

// closePanesOf closes the panes of a tool ("": all panes).
func (s *Workbench) closePanesOf(tool string) error {
	var first error
	for id := range s.panes {
		if kind, _ := kindOf(id); tool != "" && kind != tool {
			continue
		}
		if err := s.closePane(id); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// keepers are the tools and panes with unsaved work that closing the pane id
// would lose ("": all of them), and what they say.
func (s *Workbench) keepers(id string) (list []Keeper, text string) {
	kind, _ := kindOf(id)
	var lines []string
	var all []Keeper
	for _, tid := range s.toolOrder {
		if k := s.tools[tid].Keeper; k != nil && (id == "" || tid == kind) {
			all = append(all, k)
		}
	}
	for _, k := range append(all, s.ownKeepers(id)...) {
		if what := k.Unsaved(); what != "" {
			list, lines = append(list, k), append(lines, what)
		}
	}
	return list, strings.Join(lines, "\n")
}

// busy lists what closing the panes would stop (id "": all of them).
func (s *Workbench) busy(id string) string {
	var out []string
	if id == "" && s.gitJob != nil {
		out = append(out, "Git is at work: "+s.gitJob.doing+".")
	}
	for pid, h := range s.panes {
		if id != "" && id != pid || h.pane == nil {
			continue
		}
		if b, ok := h.pane.(Busier); ok {
			if why := b.Busy(); why != "" {
				out = append(out, why)
			}
		}
	}
	return strings.Join(out, "\n")
}
