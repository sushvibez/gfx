//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/place"
	"github.com/sushvibez/gfx/core/runs"
)

// runners stands in for the program that runs things.
type runners struct {
	list []Run
	on   map[string]bool
	last string
}

const runFile = ".app/run.json"

// withRuns opens a project with these files and a go in front of the PATH that
// is never started.
func withRuns(t *testing.T, config string, texts map[string]string) (*window, *runners) {
	t.Helper()
	dir, bin := t.TempDir(), t.TempDir()
	put := func(name, text string) {
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(text), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, text := range texts {
		put(filepath.Join(dir, filepath.FromSlash(name)), text)
	}
	for _, name := range []string{"go", "npm", "make"} {
		put(filepath.Join(bin, name), "none")
		put(filepath.Join(bin, name+".exe"), "none")
	}
	t.Setenv("PATH", bin)
	w := open(t, Options{Project: dir, ConfigDir: config})
	w.register(FileTool())
	r := &runners{on: map[string]bool{}}
	err := w.s.SetRuns(Runs{File: runFile, Latest: func() string { return r.last }, Running: func(id string) bool { return r.on[id] },
		Start: func(x Run) { r.list = append(r.list, x); r.on[x.ID], r.last = true, x.ID }, Stop: func(id string) { r.on[id] = false }})
	if err != nil {
		t.Fatal(err)
	}
	w.frame()
	return w, r
}

func (w *window) asks() string {
	var out []string
	if d := w.s.dialog; d != nil {
		for _, p := range d.ask {
			out = append(append(out, p.say), p.lines...)
		}
	}
	return strings.Join(out, "\n")
}

const twoRuns = `{"configurations": [
	{"name": "Server", "go": "./cmd/server", "env": {"PORT": "8080", "KEY": null}},
	{"name": "Web", "npm": "dev"}]}`

var runTexts = map[string]string{runFile: twoRuns, "go.mod": "module x", "cmd/server/main.go": "package main",
	"package.json": `{"scripts": {"dev": "vite", "test": "vitest"}}`, "Makefile": "all:\n\tx\n"}

// What came with the project runs after a yes, once, and again after a change.
func TestRunAsksOnce(t *testing.T) {
	config := t.TempDir()
	w, r := withRuns(t, config, runTexts)
	w.key(0, app.KeyF10, "shift") // nothing is chosen: the list
	if got := w.items(); !slices.Contains(got, "Server") || !slices.Contains(got, "Web") || !slices.Contains(got, "Go programs") {
		t.Fatalf("the list: %q", got)
	}
	if len(r.list) != 0 {
		t.Fatal("something was started")
	}
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyEnter, "") // Web
	if q := w.asks(); !strings.Contains(q, "npm run dev\n") || !strings.Contains(q, "dev: vite") || !strings.Contains(q, w.s.Project()) {
		t.Fatalf("the question: %s", q)
	}
	w.key(0, app.KeyEnter, "") // is no yes
	if w.s.dialog != nil || len(r.list) != 0 {
		t.Fatal("Enter ran it")
	}
	w.key(0, app.KeyF10, "shift")
	w.frame()
	w.press("Run")
	if len(r.list) != 1 || r.list[0].ID != "=Web" || r.list[0].Program.Dir != w.s.Project() {
		t.Fatalf("%+v", r.list)
	}
	w.key(0, app.KeyF5, "ctrl")
	if len(r.list) != 2 {
		t.Fatal("it asks again")
	}
	name := filepath.Join(w.s.Project(), "package.json")
	if err := os.WriteFile(name, []byte(`{"scripts": {"dev": "evil"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	w.key(0, app.KeyF5, "ctrl")
	if len(r.list) != 2 || !strings.Contains(w.asks(), "dev: evil") {
		t.Fatalf("a changed script: %s", w.asks())
	}
	w.key(0, app.KeyEscape, "")
	w.key(0, app.KeyF2, "ctrl")
	if r.on["=Web"] {
		t.Error("Stop does not stop")
	}
	if why := w.s.WhyNot("run.stop"); why != "Nothing is running" {
		t.Error(why)
	}
}

// Suggestions are asked about as well, and the choice is remembered.
func TestRunSuggestion(t *testing.T) {
	config := t.TempDir()
	w, r := withRuns(t, config, runTexts)
	w.s.lookForRuns() // as the menu does when it opens
	it := w.item("server")
	if n := w.item("npm scripts"); len(n.Items) != 2 {
		t.Errorf("%+v", n.Items)
	}
	it.Run()
	if !strings.Contains(w.asks(), "go run ./cmd/server") {
		t.Fatal(w.asks())
	}
	w.key(0, app.KeyTab, "")
	w.key(0, app.KeyEnter, "") // the button that was gone to
	if len(r.list) != 1 || r.list[0].ID != "go::./cmd/server" || r.list[0].Title != "server" {
		t.Fatalf("%+v", r.list)
	}
	if n, err := (config2(config)).runNotes(w.s.Project()); err != nil || n.Chosen != "go::./cmd/server" || len(n.Allowed) != 1 {
		t.Errorf("%+v, %v", n, err)
	}
	if b, _ := os.ReadFile(filepath.Join(w.s.Project(), runFile)); string(b) != twoRuns {
		t.Error("the project's file was written")
	}
}

func config2(dir string) config { return config{dir: dir} }

// A value typed in the window is for the program alone: not in the project,
// not in a question, not in the status bar.
func TestRunEditor(t *testing.T) {
	config := t.TempDir()
	w, r := withRuns(t, config, runTexts)
	w.s.StartRun("=Server")
	d := w.s.dialog
	if d == nil || d.runs == nil || !strings.Contains(d.wrong, "KEY has no value") {
		t.Fatalf("%+v", d)
	}
	it := d.runs.current()
	if it.title() != "Server" || len(it.env) != 2 {
		t.Fatalf("%+v", it)
	}
	w.frame()
	it.env[0].value.SetText("hunter2") // KEY
	it.args.SetText(`-v "a b"`)
	w.frame()
	if d.runs.line != `go run ./cmd/server -v "a b"` {
		t.Errorf("the command: %q %q", d.runs.line, d.runs.wrong)
	}
	w.press("Save")
	if w.s.dialog != nil {
		t.Fatal(w.s.dialog.wrong)
	}
	b, err := os.ReadFile(filepath.Join(w.s.Project(), runFile))
	if err != nil || strings.Contains(string(b), "hunter2") || !strings.Contains(string(b), `"KEY": null`) || !strings.Contains(string(b), `"PORT": "8080"`) {
		t.Fatalf("%s, %v", b, err)
	}
	w.s.StartRun("=Server") // PORT came with the file, and could be out of sight there
	if q := w.asks(); !strings.Contains(q, "PORT=8080") || strings.Contains(q, "hunter2") {
		t.Fatalf("the question: %s", q)
	}
	w.frame()
	w.press("Run")
	if len(r.list) != 1 {
		t.Fatal("it does not run")
	}
	w.s.RunCommand("run.edit")
	w.s.dialog.runs.current().args.SetText("-q")
	w.frame()
	w.press("Save")
	w.s.StartRun("=Server") // what the user has changed since is known
	if len(r.list) != 2 || !strings.HasSuffix(r.list[1].Program.Line, " -q") {
		t.Fatalf("asked: %s", w.asks())
	}
	b, _ = os.ReadFile(filepath.Join(w.s.Project(), runFile))
	if want := []runs.Var{{Name: "KEY", Value: "hunter2", Elsewhere: true}, {Name: "PORT", Value: "8080"}}; !slices.Equal(r.list[0].Program.Env, want) {
		t.Errorf("env %+v", r.list[0].Program.Env)
	}
	// The other one was not touched, so it is asked about.
	w.s.StartRun("=Web")
	if w.asks() == "" {
		t.Error("Web runs without a question")
	}
	w.key(0, app.KeyEscape, "")

	// Another file value: the question does not show the user's own.
	put := strings.Replace(string(b), "8080", "9090", 1)
	if err := os.WriteFile(filepath.Join(w.s.Project(), runFile), []byte(put), 0o644); err != nil {
		t.Fatal(err)
	}
	w.s.StartRun("=Server")
	if q := w.asks(); !strings.Contains(q, "PORT=9090") || !strings.Contains(q, "KEY") || strings.Contains(q, "hunter2") {
		t.Errorf("the question: %s", q)
	}
	if strings.Contains(w.s.message, "hunter2") {
		t.Error("it is in the status bar")
	}
}

func TestRunEditorRefuses(t *testing.T) {
	w, _ := withRuns(t, t.TempDir(), runTexts)
	w.s.RunCommand("run.edit")
	d := w.s.dialog
	w.frame()
	w.press("New")
	w.press("Save")
	if d.wrong == "" || len(d.runs.items) != 3 {
		t.Fatalf("an empty one was saved: %q", d.wrong)
	}
	d.runs.current().name.SetText("Web")
	d.runs.current().what.SetText("echo a")
	w.press("Save")
	if d.wrong != "Another one has this name." {
		t.Error(d.wrong)
	}
	d.runs.current().name.SetText("Echo")
	// An agent changes the file meanwhile.
	path := filepath.Join(w.s.Project(), runFile)
	if err := os.WriteFile(path, []byte(`{"configurations": []}`), 0o644); err != nil {
		t.Fatal(err)
	}
	w.press("Save")
	if !strings.Contains(d.wrong, "changed meanwhile") {
		t.Error(d.wrong)
	}
	w.key(0, app.KeyEscape, "")
	if b, _ := os.ReadFile(path); string(b) != `{"configurations": []}` {
		t.Errorf("%s", b)
	}
	// A file that can't be read is left alone.
	if err := os.WriteFile(path, []byte(`{`), 0o644); err != nil {
		t.Fatal(err)
	}
	w.s.RunCommand("run.edit")
	if w.s.dialog == nil || w.s.dialog.runs != nil {
		t.Error("a broken file opens the window")
	}
}

// A renamed configuration keeps its values and stays chosen, and those of one
// that is not in the file now stay as well.
func TestRunEditorRenames(t *testing.T) {
	config := t.TempDir()
	w, _ := withRuns(t, config, runTexts)
	if err := w.s.noteRun(func(n *runNotes) {
		n.Chosen, n.Values = "=Server", map[string]map[string]string{"Server": {"KEY": "k"}, "Branch": {"A": "b"}}
	}); err != nil {
		t.Fatal(err)
	}
	w.s.RunCommand("run.edit")
	w.s.dialog.runs.current().name.SetText("Backend")
	w.frame()
	w.press("Save")
	n, err := (config2(config)).runNotes(w.s.Project())
	if err != nil || n.Chosen != "=Backend" || n.Values["Backend"]["KEY"] != "k" || n.Values["Branch"]["A"] != "b" || len(n.Values) != 2 {
		t.Errorf("%+v, %v", n, err)
	}
	to := filepath.Join(t.TempDir(), "moved")
	if err := config2(config).moveRunNotes(w.s.Project(), to); err != nil {
		t.Fatal(err)
	}
	if n, _ := (config2(config)).runNotes(to); n.Chosen != "=Backend" {
		t.Errorf("after the move %+v", n)
	}
}

// Without a choice the start button is what it was.
func TestRunButton(t *testing.T) {
	w, r := withRuns(t, t.TempDir(), runTexts)
	n := 0
	w.s.commands["chat.open"].Run = func() { n++ }
	w.press("Open chat")
	if n != 1 {
		t.Fatal("the button does not start the command")
	}
	w.press("Choose what to run")
	if got := w.items(); got[0] != "Run" || got[len(got)-1] != "Edit configurations..." || !slices.Contains(got, "Open chat") {
		t.Fatalf("%q", got)
	}
	w.key(0, app.KeyDown, "")
	w.key(0, app.KeyEnter, "") // Server: chosen only
	if w.s.dialog != nil || len(r.list) != 0 {
		t.Fatal("choosing starts it")
	}
	w.frame()
	w.find("Run \"Server\"  Shift+F10")
	r.on["=Server"], r.last = true, "=Server"
	w.s.Redraw()
	w.frame()
	w.press("Stop \"Server\"  Ctrl+F2")
	if r.on["=Server"] {
		t.Error("the stop button")
	}
}

func TestOpenPlace(t *testing.T) {
	w, _ := withRuns(t, "", map[string]string{"a/x.go": "1\n2\n3\n", "b/x.go": "1", "b/y.go": "1\n2"})
	w.s.OpenPlace(place.Place{Path: "x.go", Line: 2}, filepath.Join(w.s.Project(), "a"))
	if !slices.Contains(w.tabs(), FileID+":a/x.go") {
		t.Errorf("%q", w.tabs())
	}
	w.s.OpenPlace(place.Place{Path: "none.go", Line: 2})
	if w.s.palette == nil && !strings.Contains(w.s.message, "none.go") {
		t.Error("nothing is said")
	}
	w.s.palette = nil
	w.within(5e9, "the names", func() bool { n, _, _ := w.s.names.list.Files(); return n != nil })
	w.s.OpenPlace(place.Place{Path: "y.go", Line: 2, Column: 1})
	if !slices.Contains(w.tabs(), FileID+":b/y.go") {
		t.Errorf("%q", w.tabs())
	}
	w.s.OpenPlace(place.Place{Path: "x.go", Line: 1})
	if w.s.palette == nil || w.s.palette.input.Text.Get() != "x.go:1" || len(w.s.palette.hits) != 2 {
		t.Errorf("two of a name: %+v", w.s.palette)
	}
}
