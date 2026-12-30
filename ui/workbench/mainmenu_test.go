//go:build linux || windows

package workbench

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/dock"
)

// drawing is a pane that can be exported and has something to say.
type drawing struct {
	why     string // it can't
	file    string
	err     error
	note    string
	written []string
	more    func([]Property)
}

func (d *drawing) ID() string                  { return "drawing" }
func (d *drawing) Title() string               { return "Drawing" }
func (d *drawing) View() ui.Element            { return ui.Div().Grow() }
func (d *drawing) SetFocused(bool)             {}
func (d *drawing) HandleKey(app.KeyEvent) bool { return false }
func (d *drawing) Close() error                { return nil }
func (d *drawing) File() string                { return d.file }
func (d *drawing) FileGone()                   {}
func (d *drawing) Kind() string                { return "Drawing" }
func (d *drawing) Properties(show func([]Property)) {
	d.more = show
	show([]Property{{"Layers", "2"}})
}

func (d *drawing) Exports() ([]Export, string) {
	if d.why != "" {
		return nil, d.why
	}
	run := func(path string, done func(string, error)) {
		d.written = append(d.written, path)
		done(d.note, d.err)
	}
	return []Export{{"Page: as it is printed", ".pdf", "", run}, {"Positions", ".csv", "-positions", run}, {"Plates", "", "-plates", run}}, ""
}

func withDrawing(t *testing.T, o Options) (*window, *drawing) {
	d := &drawing{}
	w := open(t, o)
	w.register(Tool{ID: "drawing", Title: "Drawing", New: func(Context) (Pane, error) { return d, nil }})
	return w, d
}

func (w *window) items() (labels []string) {
	w.t.Helper()
	if w.s.menu == nil {
		w.t.Fatal("no menu is open")
	}
	for _, it := range w.s.menu.last().items {
		labels = append(labels, it.Label)
	}
	return labels
}

func (w *window) item(label string) MenuItem {
	w.t.Helper()
	for _, m := range w.s.topMenus() {
		for _, it := range m.Items() {
			for _, x := range append([]MenuItem{it}, it.Items...) {
				if x.Label == label {
					return x
				}
			}
		}
	}
	w.t.Fatalf("no %q in the menu", label)
	return MenuItem{}
}

func (w *window) altTap() {
	w.send(nil, app.KeyEvent{Key: app.KeyMenu, Down: true}, app.KeyEvent{Key: app.KeyMenu})
	w.frame()
}

// Alt opens the bar, the keys walk through it and Esc goes back a step.
func TestMenuByKeys(t *testing.T) {
	w := open(t, Options{})
	w.altTap()
	if w.s.bar == nil || w.s.menu != nil {
		t.Fatal("Alt shows the titles alone")
	}
	w.find("File")
	w.key(0, app.KeyRight, "")
	w.key(0, app.KeyLeft, "")
	w.key(0, app.KeyLeft, "")
	if w.s.bar.at != 4 {
		t.Fatalf("round to %d", w.s.bar.at)
	}
	w.altTap()
	if w.s.bar != nil {
		t.Fatal("Alt again closes it")
	}
	w.altTap()
	w.key('f', 0, "")
	if got := w.items(); got[0] != "New" || w.s.menu.hl != 0 {
		t.Fatalf("F: %q, at %d", got, w.s.menu.hl)
	}
	w.key(0, app.KeyRight, "")
	if got := w.items(); !slices.Equal(got, []string{"File...", "Folder...", "Project..."}) {
		t.Fatalf("the submenu %q", got)
	}
	w.key(0, app.KeyEscape, "")
	if w.s.menu == nil || w.s.menu.sub != nil {
		t.Fatal("Esc closes the submenu alone")
	}
	w.key(0, app.KeyDown, "") // Open
	w.key(0, app.KeyEnter, "")
	if w.s.menu.last() == w.s.menu {
		t.Fatal("Enter opens a submenu")
	}
	w.key(0, app.KeyLeft, "")
	w.key(0, app.KeyRight, "")
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyEnter, "") // Open, Project
	if w.s.menu != nil || w.s.bar != nil || w.s.dialog == nil || w.s.dialog.folder == nil {
		t.Fatal("Open, Project... does not ask for a folder")
	}
	w.key(0, app.KeyEscape, "")
	w.altTap()
	w.key(0, app.KeyEscape, "")
	if w.s.popup() {
		t.Error("Esc closes the titles")
	}
	// A question has the keyboard: Alt is not for the menu then.
	w.s.Ask("Sure?", "", "Yes", func() {})
	w.altTap()
	if w.s.bar != nil {
		t.Error("the menu opened over a question")
	}
}

// The pointer opens a menu at a click, and the next ones as it moves.
func TestMenuByPointer(t *testing.T) {
	w := open(t, Options{})
	w.press("Main menu")
	w.frame()
	w.items()
	x, y := w.find("Window")
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
	w.frame()
	if got := w.items(); got[0] != "Tool windows" {
		t.Fatalf("over Window: %q", got)
	}
	x, y = w.find("Tool windows")
	w.send([]app.MouseEvent{{Kind: app.MouseMove, X: x, Y: y}})
	w.frame()
	if w.s.menu.sub == nil {
		t.Fatal("no submenu under the pointer")
	}
	// It rests there while the keys go on.
	w.key(0, app.KeyEscape, "")
	w.key(0, app.KeyDown, "")
	w.frame()
	if w.s.menu.sub != nil || w.s.menu.hl != 1 {
		t.Errorf("the resting pointer took it back: %d", w.s.menu.hl)
	}
	w.press("Window")
	w.frame()
	if w.s.menu != nil || w.s.bar != nil {
		t.Error("a click on the open title closes the menu")
	}
	w.press("Main menu")
	w.frame()
	w.click(900, 700)
	w.frame()
	if w.s.popup() {
		t.Error("a click beside the menu closes it")
	}
}

// The Window menu goes to any tab, and closes those beside the one in front.
func TestWindowMenuTabs(t *testing.T) {
	w := open(t, Options{Project: t.TempDir()})
	if it := w.item("Open tabs"); !it.Disabled || it.Why != "None is open" {
		t.Errorf("without a tab: %+v", it)
	}
	for _, id := range []string{"one", "two", "three"} {
		addDemo(t, w.s, Tool{ID: id, Title: strings.ToUpper(id)})
		w.s.Open(id)
	}
	w.frame()
	it := w.item("Open tabs")
	if len(it.Items) != 3 || it.Items[0].Label != "ONE" || it.Items[0].Checked || !it.Items[2].Checked {
		t.Fatalf("the open tabs: %+v", it.Items)
	}
	it.Items[1].Run()
	w.frame()
	if w.s.focus != "two" {
		t.Errorf("the keyboard is with %q", w.s.focus)
	}
	w.item("Close other tabs").Run()
	w.frame()
	if got := w.tabs(); !slices.Equal(got, []string{"two"}) {
		t.Errorf("left are %q", got)
	}
	if it := w.item("Close other tabs"); !it.Disabled || it.Why != "There are no others" {
		t.Errorf("with one tab: %+v", it)
	}
}

// Every command of the menu can be had, or says why not.
func TestMenuReasons(t *testing.T) {
	for _, project := range []bool{false, true} {
		w := open(t, Options{NoExport: "Only drawings"})
		if !project {
			w.s.OpenProject("")
			w.s.recent = nil
			w.frame()
		}
		for _, m := range w.s.topMenus() {
			for _, it := range m.Items() {
				for _, x := range append([]MenuItem{it}, it.Items...) {
					if x.Disabled && x.Why == "" {
						t.Errorf("%s, %s: no reason", m.Title, x.Label)
					}
					if x.Label != "" && !x.Disabled && x.Run == nil && len(x.Items) == 0 && m.Title == "File" {
						t.Errorf("%s does nothing", x.Label)
					}
				}
			}
		}
		if got := w.item("Export...").Why; got != "Only drawings" {
			t.Errorf("export: %q", got)
		}
		if got := w.item("Close project"); got.Disabled == project {
			t.Errorf("close: %+v", got)
		}
	}
}

func TestSaveFromTheMenu(t *testing.T) {
	w := open(t, Options{})
	d, other := &draft{}, &draft{unsaved: true}
	addDemo(t, w.s, Tool{ID: canvasID, Title: "Canvas", Keeper: d})
	addDemo(t, w.s, Tool{ID: boardID, Title: "Board", Keeper: other})
	w.s.Open(boardID)
	w.s.Open(canvasID)
	w.frame()
	if it := w.item("Save"); !it.Disabled {
		t.Error("nothing in front is unsaved")
	}
	d.unsaved = true
	w.key('s', 0, "c") // the demo pane takes every key, as a terminal does
	if d.saved != 0 {
		t.Error("the pane's own key was taken")
	}
	w.item("Save").Run()
	if d.saved != 1 || other.saved != 0 {
		t.Errorf("save: %d, %d", d.saved, other.saved)
	}
	other.err = errors.New("the disk is full")
	w.item("Save all").Run()
	if !strings.Contains(w.s.message, "the disk is full") {
		t.Errorf("it says %q", w.s.message)
	}
	other.err = nil
	w.item("Save all").Run()
	if other.saved != 1 || !w.item("Save all").Disabled {
		t.Error("not all is saved")
	}
}

func TestNewFile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"sub/a.txt": "a"})
	w := open(t, Options{Project: dir, NewFile: map[string]func(string) error{".note": func(p string) error { return os.WriteFile(p, []byte("a note"), 0o600) }}})
	w.register(FileTool())
	w.selectFile(filepath.Join(dir, "sub", "a.txt"))
	w.s.setFocus(FilesID)
	w.key('n', 0, "c")
	w.frame()
	w.typed("a.txt")
	w.key(0, app.KeyEnter, "")
	if w.s.dialog == nil || !strings.Contains(w.s.dialog.wrong, "already") {
		t.Fatal("a file that is there")
	}
	for _, bad := range []string{"", "x/y", ".."} {
		w.s.dialog.line.SetText(bad)
		w.key(0, app.KeyEnter, "")
		if w.s.dialog == nil {
			t.Fatalf("%q is taken", bad)
		}
	}
	w.s.dialog.line.SetText("b.note")
	w.key(0, app.KeyEnter, "")
	w.frame()
	if text, err := os.ReadFile(filepath.Join(dir, "sub", "b.note")); err != nil || string(text) != "a note" {
		t.Fatalf("%q, %v", text, err)
	}
	if got := w.tabs(); len(got) != 1 || !strings.Contains(got[0], "b.note") {
		t.Errorf("tabs %q", got)
	}
	if text, _ := os.ReadFile(filepath.Join(dir, "sub", "a.txt")); string(text) != "a" {
		t.Error("the other file was touched")
	}
}

func TestNewProject(t *testing.T) {
	in := t.TempDir()
	if err := os.Mkdir(filepath.Join(in, "old"), 0o755); err != nil {
		t.Fatal(err)
	}
	w := open(t, Options{Project: filepath.Join(in, "old")})
	w.s.RunCommand("project.new")
	w.frame()
	w.typed("old")
	w.key(0, app.KeyEnter, "")
	if w.s.dialog == nil || w.s.dialog.wrong == "" {
		t.Fatal("a folder that is there")
	}
	w.s.dialog.line.SetText("fresh")
	w.key(0, app.KeyEnter, "")
	if !SamePath(w.s.Project(), filepath.Join(in, "fresh")) {
		t.Errorf("%s is open", w.s.Project())
	}
}

func TestOpenFileFromTheMenu(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "a"})
	was := pickFile
	t.Cleanup(func() { pickFile = was })
	pickFile = func(_ *app.Window, o app.FileDialogOptions) (string, bool, error) {
		if !SamePath(o.Dir, dir) {
			t.Errorf("it begins in %q", o.Dir)
		}
		return filepath.Join(dir, "a.txt"), true, nil
	}
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	w.key('o', 0, "c")
	if got := w.tabs(); !slices.Equal(got, []string{"file:a.txt"}) {
		t.Fatalf("tabs %q", got)
	}
	w.s.ClosePane("file:a.txt")
	pickFile = func(*app.Window, app.FileDialogOptions) (string, bool, error) { return "", false, app.ErrNoFileDialog }
	w.s.RunCommand("file.open")
	w.frame()
	w.typed("a.txt")
	w.key(0, app.KeyEnter, "")
	if got := w.tabs(); len(got) != 1 {
		t.Errorf("typed: %q", got)
	}
}

// A tool asks for a file, and gets its path; no tab opens.
func TestChooseFile(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "a"})
	was := pickFile
	t.Cleanup(func() { pickFile = was })
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	var got []string
	ask := func(path string, ok bool, err error) {
		pickFile = func(*app.Window, app.FileDialogOptions) (string, bool, error) { return path, ok, err }
		w.s.ChooseFile(app.FileDialogOptions{Title: "Choose a drawing"}, func(p string) { got = append(got, p) })
		w.frame()
	}
	a := filepath.Join(dir, "a.txt")
	ask(a, true, nil)
	ask("", false, nil) // the user changed their mind
	ask("", false, app.ErrNoFileDialog)
	w.typed("a.txt")
	w.key(0, app.KeyEnter, "")
	if len(got) != 2 || !SamePath(got[0], a) || !SamePath(got[1], a) || len(w.tabs()) != 0 {
		t.Errorf("chosen %q, tabs %q", got, w.tabs())
	}
}

// The system's dialog can take long to come, and as long as the user likes to
// be answered: the window goes on meanwhile, and asks for no second one.
func TestFileDialogBesideTheWindow(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "a"})
	was := pickFile
	t.Cleanup(func() { pickFile = was })
	asked, answer := make(chan bool, 5), make(chan string)
	pickFile = func(*app.Window, app.FileDialogOptions) (string, bool, error) {
		asked <- true
		return <-answer, true, nil
	}
	w := open(t, Options{Project: dir})
	w.register(FileTool())
	w.s.opts.Sync = false
	w.key('o', 0, "c")
	<-asked
	w.key('o', 0, "c")
	w.key('o', 0, "c")
	w.s.opts.Sync = true
	if len(asked) != 0 || len(w.tabs()) != 0 {
		t.Fatalf("%d more dialogs, tabs %q", len(asked), w.tabs())
	}
	answer <- filepath.Join(dir, "a.txt")
	for end := time.Now().Add(5 * time.Second); len(w.tabs()) == 0 && time.Now().Before(end); time.Sleep(time.Millisecond) {
		w.send(nil)
	}
	if got := w.tabs(); !slices.Equal(got, []string{"file:a.txt"}) || w.s.choosing {
		t.Fatalf("tabs %q, choosing %v", got, w.s.choosing)
	}
}

func (w *window) rows(p *properties) string {
	var b strings.Builder
	for _, x := range append(slices.Clone(p.file), p.more...) {
		b.WriteString(x.Name + "=" + x.Value + "\n")
	}
	return b.String()
}

func TestProperties(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.txt": "one\ntwo\n", "sub/b.bin": strings.Repeat("x", 3000)})
	w, d := withDrawing(t, Options{Project: dir})
	w.register(FileTool())
	want := func(p *properties, lines ...string) {
		t.Helper()
		for _, l := range lines {
			if got := w.rows(p); !strings.Contains(got, l) {
				t.Errorf("no %q in\n%s", l, got)
			}
		}
	}
	// The entry in the menu, the command in the palette and the window have
	// one name.
	named := func(id, name string) {
		t.Helper()
		if it := w.item(name + "..."); it.Disabled {
			t.Errorf("%q can't be chosen: %s", it.Label, it.Why)
		}
		if !slices.ContainsFunc(w.s.paletteItems(), func(p paletteItem) bool { return p.title == name+"..." }) {
			t.Errorf("no %q in the palette", name)
		}
		w.s.RunCommand(id)
		w.frame()
		if w.s.dialog == nil || w.s.dialog.title != name {
			t.Fatalf("not the window %q: %+v", name, w.s.dialog)
		}
		w.key(0, app.KeyEscape, "")
		w.frame()
	}
	if it := w.item("File properties..."); !it.Disabled || it.Why != "Nothing is selected" {
		t.Errorf("without anything: %+v", it)
	}
	named("project.properties", "Project properties")
	want(w.s.showProperties("Project", "it", dir, nil), "Name=it", "Content=2 files in 1 folder", "Size=2.9 KB (3 008 bytes)")
	w.key(0, app.KeyEscape, "")

	w.s.OpenFile(filepath.Join(dir, "a.txt"))
	w.frame()
	named("properties", "File properties")
	f := w.document("file:a.txt")
	want(w.s.showProperties("File", "a.txt", f.File(), f), "Name=a.txt", "Size=8 bytes", "Encoding=UTF-8", "Lines=")
	w.find("Close")
	w.key(0, app.KeyEnter, "")
	if w.s.dialog != nil {
		t.Error("Enter closes it")
	}
	w.selectFile(filepath.Join(dir, "sub"))
	w.s.setFocus(FilesID)
	named("properties", "Folder properties")
	// The same from a right click, for what was clicked and not for what is
	// selected or in front.
	tree := w.s.panes[FilesID].pane.(*files)
	for path, name := range map[string]string{dir: "Project properties", filepath.Join(dir, "sub"): "Folder properties", filepath.Join(dir, "a.txt"): "File properties"} {
		rows := tree.list()
		i := slices.IndexFunc(rows, func(r Row) bool { return r.Key == path })
		if i < 0 || rows[i].Menu == nil {
			t.Fatalf("no menu for %s", path)
		}
		items := rows[i].Menu()
		if it := items[len(items)-1]; it.Label != name+"..." || it.Disabled {
			t.Fatalf("the last entry for %s is %+v", path, it)
		}
		items[len(items)-1].Run()
		w.frame()
		if w.s.dialog == nil || w.s.dialog.title != name {
			t.Fatalf("%s shows %+v", path, w.s.dialog)
		}
		w.find("Name: " + filepath.Base(path))
		w.key(0, app.KeyEscape, "")
		w.frame()
	}
	w.s.Open("drawing")
	w.frame()
	named("properties", "Drawing properties")
	w.key(0, app.KeyEnter, "a")
	w.frame()
	w.find("Layers: 2")
	d.more([]Property{{"Layers", "2"}, {"Area", "12 mm²"}}) // later
	w.frame()
	w.find("Area: 12 mm²")
}

func TestExport(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"plan.csv": "source", "plan.pdf": "old"})
	w, d := withDrawing(t, Options{Project: dir})
	w.s.Open("drawing")
	w.frame()
	d.why = "Needs the converter"
	if it := w.item("Export..."); it.Why != "Needs the converter" {
		t.Errorf("%+v", it)
	}
	d.why, d.file = "", filepath.Join(dir, "plan.csv")
	begin := func() *dialog {
		t.Helper()
		w.key('e', 0, "c")
		w.frame()
		if w.s.dialog == nil {
			t.Fatal("nothing asks")
		}
		return w.s.dialog
	}
	begin()
	w.key(0, app.KeyEnter, "")
	if len(d.written) != 1 || filepath.Base(d.written[0]) != "plan.pdf" || !strings.Contains(w.s.message, "plan.pdf is exported") {
		t.Fatalf("%q, %q", d.written, w.s.message)
	}
	begin()
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyEnter, "")
	begin()
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyEnter, "")
	if len(d.written) != 3 || filepath.Base(d.written[1]) != "plan-positions.csv" || filepath.Base(d.written[2]) != "plan-plates" {
		t.Fatalf("%q", d.written)
	}
	// Its own file and a folder that is not there are refused, and a path of
	// the user's own keeps its end.
	x := begin()
	path := filepath.Join(dir, "none", "a.out")
	for _, bad := range []string{d.file, path, dir, ""} {
		for range 200 { // the field is typed in
			w.key(0, app.KeyBackspace, "")
		}
		w.typed(bad)
		w.key(0, app.KeyEnter, "")
		if w.s.dialog != x || x.wrong == "" {
			t.Fatalf("%q was taken", bad)
		}
	}
	w.key(0, app.KeyEscape, "")

	// How it ended: an error and a remark have to be read.
	d.err = errors.New("the disk is full")
	begin()
	w.key(0, app.KeyEnter, "")
	if q := w.s.dialog; q == nil || !strings.Contains(q.title, "not exported") || q.text != "the disk is full" {
		t.Errorf("%+v", q)
	}
	w.key(0, app.KeyEnter, "")
	d.err, d.note = nil, "Two steps are missing in it."
	begin()
	w.key(0, app.KeyEnter, "")
	if q := w.s.dialog; q == nil || q.text != d.note {
		t.Errorf("%+v", q)
	}
}

// A program can say how the files of a kind are exported and described.
func TestByExtension(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.plan": "a", "b.txt": "b"})
	w := open(t, Options{Project: dir, FileKind: func(name string) string {
		if filepath.Ext(name) == ".plan" {
			return "Plan"
		}
		return ""
	}})
	w.register(FileTool())
	var out []string
	w.s.SetExporter(".plan", func(path string) ([]Export, string) {
		return []Export{{Label: "Text", Ext: ".txt", Run: func(p string, done func(string, error)) { out = append(out, path, p); done("", nil) }}}, ""
	})
	w.s.SetDescriber(".plan", func(path string, show func([]Property)) { show([]Property{{"Rooms", "3"}}) })
	w.s.OpenFile(filepath.Join(dir, "b.txt"))
	w.frame()
	if !w.item("Export...").Disabled {
		t.Error("a text can be exported")
	}
	w.s.OpenFile(filepath.Join(dir, "a.plan"))
	w.frame()
	w.selectFile(filepath.Join(dir, "a.plan"))
	w.s.setFocus(FilesID) // the tab in front counts all the same
	w.s.RunCommand("export")
	w.frame()
	w.key(0, app.KeyEnter, "")
	if len(out) != 2 || !SamePath(out[0], filepath.Join(dir, "a.plan")) || !SamePath(out[1], filepath.Join(dir, "a.txt")) {
		t.Errorf("%q", out)
	}
	w.s.RunCommand("properties")
	w.frame()
	w.find("Rooms: 3")
	if s := w.s.dialog.title; s != "Plan properties" {
		t.Error(s)
	}
}

func TestSettings(t *testing.T) {
	w := open(t, Options{})
	on, folder, tried := false, "first", 0
	page := SettingsPage{"Notices", []Setting{
		{Title: "Show them", Why: "w", On: func() bool { return on }, Set: func(v bool) { on = v }},
		{Title: "Where", Why: "w", Pick: "Pick it", Folder: func() string { return folder }, SetFolder: func(p string) { folder = p }},
		{Title: "Try", Text: func() string { return "a\nb" }, Button: "Try it", Run: func() { tried++ }}}}
	n := len(w.s.pages)
	w.s.AddSettings(page)
	w.s.AddSettings(page)
	if len(w.s.pages) != n+1 {
		t.Fatal("a page of the same title replaces it")
	}
	w.press("Settings")
	w.frame()
	w.press("Notices")
	w.frame()
	w.press("Show them")
	if !on {
		t.Fatal("the switch does nothing")
	}
	w.frame()
	if w.press("Try it"); tried != 1 || w.s.dialog == nil {
		t.Fatalf("the button ran %d times, and the settings are there: %v", tried, w.s.dialog != nil)
	}
	w.frame()
	w.press("Choose a folder...")
	w.frame()
	if w.s.dialog.folder == nil {
		t.Fatal("no chooser")
	}
	w.key(0, app.KeyEscape, "")
	w.frame()
	if w.s.dialog == nil || w.s.dialog.settings == nil {
		t.Fatal("Esc in the chooser goes back to the settings")
	}
	w.press("Choose a folder...")
	w.frame()
	other := t.TempDir()
	w.s.goFolder(w.s.dialog.folder, other)
	w.key(0, app.KeyEnter, "")
	if folder != other || w.s.dialog == nil || w.s.dialog.settings == nil {
		t.Fatalf("%q, then %+v", folder, w.s.dialog)
	}
	w.key(0, app.KeyEscape, "")
	if on || folder != "first" || w.s.dialog != nil {
		t.Errorf("Esc takes it back: %v, %q", on, folder)
	}
	w.key('s', 0, "ca")
	w.frame()
	w.press("Done")
	if w.s.dialog != nil {
		t.Error("Done closes it")
	}
}

func TestAboutAndKeys(t *testing.T) {
	w := open(t, Options{Version: "1.2.3"})
	w.s.RunCommand("help.about")
	if d := w.s.dialog; d == nil || d.title != "About tests" || d.text != "Version 1.2.3" {
		t.Fatalf("%+v", d)
	}
	w.key(0, app.KeyEscape, "")
	w.s.RunCommand("help.keys")
	w.frame()
	w.find("Save: Ctrl+S")
	w.key(0, app.KeyEscape, "")
	w.s.MovePane(FilesID, dock.Left)
}
