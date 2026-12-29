//go:build linux || windows

package workbench

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
)

// kinds are the marks of a file, such as "new 2-3, gone 5", from line 1.
func (f *filePane) kinds() string {
	var out []string
	for _, c := range f.text.Changes() {
		switch name := [...]string{"new", "made", "gone"}[c.Kind]; {
		case c.Kind == codeview.ChangeGone:
			out = append(out, fmt.Sprintf("%s %d", name, c.From+1))
		default:
			out = append(out, fmt.Sprintf("%s %d-%d", name, c.From+1, c.To))
		}
	}
	return strings.Join(out, ", ")
}

func (w *window) shown(name string) *filePane {
	w.t.Helper()
	w.s.OpenFile(filepath.Join(w.s.project, filepath.FromSlash(name)))
	w.frame()
	return w.document("file:" + name)
}

func wantKinds(t *testing.T, what string, f *filePane, want string) {
	t.Helper()
	if got := f.kinds(); got != want {
		t.Errorf("%s: marks %q, want %q", what, got, want)
	}
}

func manyLines(n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "line %d\n", i+1)
	}
	return b.String()
}

// changesWindow has a.txt of ten lines in its last commit, with all three
// kinds of changes since.
func changesWindow(t *testing.T) (w *window, run func(args ...string) string) {
	t.Helper()
	w, run = gitWindow(t, Options{})
	write(t, w.s.project, map[string]string{"a.txt": manyLines(10)})
	run("add", "a.txt")
	run("commit", "-qm", "Ten lines")
	write(t, w.s.project, map[string]string{"a.txt": "line 1\nnew\nline 2\nline three\nline 4\nline 7\nline 8\nline 9\nline 10\n"})
	w.s.refreshGit()
	w.frame()
	return w, run
}

const allThree = "new 2-2, made 4-4, gone 6"

func TestMarksOfChanges(t *testing.T) {
	w, run := changesWindow(t)
	f := w.shown("a.txt")
	wantKinds(t, "opened", f, allThree)
	if s := f.Status(); !strings.HasSuffix(s, "3 changes") {
		t.Errorf("status %q", s)
	}

	// The keys, and the menu.
	for _, want := range []int{1, 2, 3, 1} {
		w.key(0, app.KeyF7, "")
		if s := f.Status(); !strings.HasSuffix(s, fmt.Sprintf("Change %d of 3", want)) {
			t.Errorf("status %q, want change %d", s, want)
		}
	}
	w.key(0, app.KeyF7, "s")
	if s := f.Status(); !strings.HasSuffix(s, "Change 3 of 3") {
		t.Errorf("backwards: %q", s)
	}
	labels := ""
	for _, it := range w.s.editMenu() {
		labels += it.Label + " " + it.Keys + "\n"
	}
	contains(t, labels, "Next change F7", "Previous change Shift+F7", "Show what was there before Ctrl+F7")

	// The old text, and Escape.
	w.key(0, app.KeyF7, "c")
	if f.marks.open != 3 || f.marks.view.Source().Rows() != 2 || f.marks.view.Source().Row(0).Text != "line 5" {
		t.Fatalf("the old text of change %d", f.marks.open)
	}
	w.key(0, app.KeyF7, "s")
	if f.marks.open != 2 || f.marks.view.Source().Row(0).Text != "line 3" {
		t.Errorf("the one before shows change %d", f.marks.open)
	}
	w.key(0, app.KeyEscape, "")
	if f.marks.open != 0 {
		t.Error("Escape does not close it")
	}

	// Typing.
	f.text.GoTo(1)
	f.text.Insert("typed\n")
	w.frame()
	wantKinds(t, "typed", f, "new 1-1, new 3-3, made 5-5, gone 7")

	// Put back is one step, and is not saved.
	saved, err := os.ReadFile(f.path)
	if err != nil {
		t.Fatal(err)
	}
	f.openOld(3)
	f.putBack(3)
	w.frame()
	wantKinds(t, "put back", f, "new 1-1, new 3-3, made 5-5")
	if !strings.Contains(f.doc.String(), "line 4\nline 5\nline 6\nline 7") || f.marks.open != 0 {
		t.Errorf("%q", f.doc.String())
	}
	if now, _ := os.ReadFile(f.path); string(now) != string(saved) {
		t.Error("it was saved")
	}
	f.text.Undo()
	w.frame()
	wantKinds(t, "undone", f, "new 1-1, new 3-3, made 5-5, gone 7")
	for range 4 {
		f.putBack(0)
		w.frame()
	}
	wantKinds(t, "all put back", f, "")
	if f.doc.String() != manyLines(10) {
		t.Errorf("%q", f.doc.String())
	}
	if c := w.s.commands["change.next"]; c.Enabled() || c.Why() != "Nothing has changed" {
		t.Errorf("with no change left: %q", c.Why())
	}

	// What may only be read stays as it is.
	f.text.GoTo(1)
	f.text.Insert("typed\n")
	w.frame()
	f.locked = "Read only."
	f.putBack(0)
	w.frame()
	wantKinds(t, "read only", f, "new 1-1")
	f.locked = ""

	// Saved, and committed.
	w.key('s', 0, "c")
	w.s.refreshGit()
	w.frame()
	wantKinds(t, "saved", f, "new 1-1")
	run("commit", "-qam", "Typed")
	w.s.refreshGit()
	w.frame()
	wantKinds(t, "committed", f, "")
	f.text.GoTo(1)
	f.text.Insert("more\n")
	w.frame()
	wantKinds(t, "typed after the commit", f, "new 1-1")
	f.text.Undo()

	// Another program writes, and the branch changes.
	write(t, w.s.project, map[string]string{"a.txt": "typed\n" + manyLines(9)})
	f.load()
	w.s.refreshGit()
	w.frame()
	wantKinds(t, "written by another", f, "gone 11")
	run("checkout", "-q", "a.txt")
	run("checkout", "-q", "-b", "older", "HEAD~1")
	f.load()
	w.s.refreshGit()
	w.frame()
	wantKinds(t, "on another branch", f, "")
	f.text.GoTo(11)
	f.text.Insert("end")
	w.frame()
	wantKinds(t, "typed there", f, "made 11-11")
}

// TestMarksSince: by the commit that was named, until the user takes the last
// one or closes the tab.
func TestMarksSince(t *testing.T) {
	w, run := changesWindow(t)
	first := run("rev-parse", "HEAD")
	path := filepath.Join(w.s.project, "a.txt")
	run("commit", "-qam", "All three")
	write(t, w.s.project, map[string]string{"a.txt": "line 1\nnew\nline 2\nline three\nline 4\nline 7\nline 8\nline 9\nline ten\n"})
	w.s.refreshGit()
	w.s.OpenSince(path, first)
	w.frame()
	w.frame()
	f := w.document("file:a.txt")
	wantKinds(t, "since the first", f, allThree+", made 9-9")
	if line, _ := f.text.Caret(); line != 2 || w.s.Since(path) != first {
		t.Errorf("at line %d, since %q", line, w.s.Since(path))
	}
	w.press("Since the last commit")
	w.frame()
	wantKinds(t, "since the last", f, "made 9-9")

	w.s.OpenSince(path, first)
	w.frame()
	w.s.ClosePane("file:a.txt")
	w.frame()
	if w.s.Since(path) != "" {
		t.Error("it outlives the tab")
	}
	wantKinds(t, "opened again", w.shown("a.txt"), "made 9-9")

	// Without a commit: against the last one, at the first change.
	w.s.OpenSince(path, "")
	w.frame()
	w.frame()
	if line, _ := w.document("file:a.txt").text.Caret(); line != 9 {
		t.Errorf("at line %d", line)
	}
	// Not there then, and no such commit.
	write(t, w.s.project, map[string]string{"b.txt": "b\n"})
	w.s.refreshGit()
	w.s.OpenSince(filepath.Join(w.s.project, "b.txt"), first)
	w.frame()
	w.frame()
	b := w.document("file:b.txt")
	if wantKinds(t, "not there then", b, ""); !b.marks.fresh || !strings.HasSuffix(b.Status(), "New file") {
		t.Errorf("status %q", b.Status())
	}
	w.s.OpenSince(path, "0123456789")
	w.frame()
	w.frame()
	f = w.document("file:a.txt")
	if wantKinds(t, "no such commit", f, ""); !strings.Contains(f.marks.why, "there is no commit 0123456789") {
		t.Errorf("why %q", f.marks.why)
	}
}

// TestMarksOfOthers: files that have no old text here, or another one.
func TestMarksOfOthers(t *testing.T) {
	w, run := changesWindow(t)
	dir := w.s.project
	write(t, dir, map[string]string{".gitignore": "*.log\n", ".gitattributes": "*.big filter=big\n", "x.big": "1\n", "sub/old.txt": manyLines(20),
		"crlf.txt": manyLines(5), "long.txt": manyLines(20000)})
	run("add", ".")
	run("commit", "-qm", "More")
	run("mv", "sub/old.txt", "moved.txt")
	inner := filepath.Join(dir, "inner")
	newRepo(t, inner, map[string]string{"in.txt": "one\ntwo\n", "deep/In.txt": "one\n"})
	write(t, dir, map[string]string{"new.txt": "n\n", "x.log": "n\n", "moved.txt": "first\n" + manyLines(20), "x.big": "2\n",
		"crlf.txt": strings.ReplaceAll(manyLines(4), "\n", "\r\n") + "line five\r\n", "long.txt": manyLines(19999) + "end\n",
		"inner/in.txt": "one\n2\n", "inner/deep/In.txt": "one\ntwo\n", "too long.txt": "x\n"})
	w.s.refreshGit()
	w.s.foundRepos(dir, map[string][]string{inner: {filepath.Join(inner, ".git")}})
	w.frame()
	for name, want := range map[string]string{"new.txt": "", "x.log": "", "moved.txt": "new 1-1", "crlf.txt": "made 5-5", "long.txt": "made 20000-20000",
		"inner/in.txt": "made 2-2", "inner/deep/In.txt": "new 2-2", "x.big": "made 1-1"} {
		f := w.shown(name)
		w.frame()
		wantKinds(t, name, f, want)
		if f.marks.fresh != (name == "new.txt") {
			t.Errorf("%s: new is %v", name, f.marks.fresh)
		}
	}
	// Text that a filter would make.
	run("config", "filter.big.smudge", "exit 1")
	run("commit", "-q", "--allow-empty", "-m", "Empty")
	w.s.refreshGit()
	w.frame()
	f := w.shown("x.big")
	wantKinds(t, "a filter that nobody has allowed", f, "")
	run("config", "--unset", "filter.big.smudge")
	config := filepath.Join(t.TempDir(), "config") // the user's own filter
	write(t, filepath.Dir(config), map[string]string{"config": "[filter \"big\"]\n\tsmudge = exit 1\n"})
	t.Setenv("GIT_CONFIG_GLOBAL", config)
	w.s.refreshGit()
	w.frame()
	w.frame()
	if wantKinds(t, "a filter", f, ""); !strings.Contains(f.marks.why, "(big)") {
		t.Errorf("why %q", f.marks.why)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)

	// Too long.
	f = w.shown("long.txt")
	f.text.GoTo(1)
	f.text.Insert(strings.Repeat("a long line of text to make it so\n", 130_000))
	w.frame()
	if wantKinds(t, "too long", f, ""); f.marks.why != tooLong {
		t.Errorf("why %q", f.marks.why)
	}
	f.text.Undo()
	w.frame()
	if wantKinds(t, "not any more", f, "made 20000-20000"); f.marks.why != "" {
		t.Errorf("why %q", f.marks.why)
	}

	// No commit yet, and no Git.
	for _, git := range []bool{true, false} {
		dir := t.TempDir()
		write(t, dir, map[string]string{"a.txt": "a\n"})
		if git {
			mustGit(t, dir, "init", "-q")
			mustGit(t, dir, "add", ".")
		}
		w := open(t, Options{Project: dir})
		w.register(FileTool())
		f := w.shown("a.txt")
		f.text.Insert("b")
		w.frame()
		if f.kinds() != "" || f.marks.why != "" {
			t.Errorf("git %v: marks %q, %q", git, f.kinds(), f.marks.why)
		}
	}
}

// TestMarksClicked clicks on a mark and in what opens; with WORKBENCH_SHOTS
// set it writes what it looks like.
func TestMarksClicked(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	out := os.Getenv("WORKBENCH_SHOTS")
	dir, run := repository(t)
	const area = "// Area is what the circle covers.\nfunc (c Circle) Area() float64 {\n\treturn 3.14 * c.R * c.R\n}\n\n"
	const grow = "// Grow makes it larger.\nfunc (c *Circle) Grow(by float64) {\n\tc.R += by\n}\n\n"
	const rest = "// Around is the length of its edge.\nfunc (c Circle) Around() float64 {\n\treturn 2 * math.Pi * c.R\n}\n"
	head := "package round\n\nimport \"math\"\n\n// Circle is round.\ntype Circle struct {\n\tR float64\n"
	tail := rest + strings.Repeat("\n// More of the same.\n", 30)
	write(t, dir, map[string]string{"changes.go": head + "}\n\n" + area + grow + tail})
	run("add", "changes.go")
	run("commit", "-qm", "Marks beside the lines")
	hash := run("rev-parse", "HEAD")
	write(t, dir, map[string]string{"changes.go": head + "\t// Where its middle is.\n\tX, Y float64\n}\n\n" + strings.Replace(area, "3.14", "math.Pi", 1) + tail})

	for _, theme := range []string{"dark", "light"} {
		s := New(withTools(Options{Project: dir, Theme: theme, Sync: true}))
		if err := s.Register(FileTool()); err != nil {
			t.Fatal(err)
		}
		s.layout.Hide(chatID)
		c, err := NewCapture(s, 1200, 800, 1)
		if err != nil {
			t.Skip("no GPU to draw with: ", err)
		}
		frame := func(mouse ...app.MouseEvent) {
			t.Helper()
			if err := c.Send(mouse, nil); err != nil {
				t.Fatal(err)
			}
			if err := c.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		press := func(x, y float32) {
			t.Helper()
			frame(app.MouseEvent{Kind: app.MouseMove, X: x, Y: y}, app.MouseEvent{Kind: app.MouseDown, Button: 1, X: x, Y: y})
			frame(app.MouseEvent{Kind: app.MouseUp, Button: 1, X: x, Y: y})
		}
		save := func(name string) {
			t.Helper()
			frame()
			if out != "" {
				if err := c.Save(filepath.Join(out, name+"-"+theme+".png")); err != nil {
					t.Fatal(err)
				}
			}
		}
		s.OpenSince(filepath.Join(dir, "changes.go"), hash)
		frame()
		frame()
		f := s.panes["file:changes.go"].pane.(*filePane)
		if len(f.marks.blocks) != 3 {
			t.Fatalf("marks %q, %v\n%q\n%q", f.kinds(), f.marks.blocks, f.marks.lines, f.doc.String())
		}
		save("marks")
		mark := func(i int) (x, y float32) {
			top, bottom := f.text.ChangeBox(i)
			if top == bottom {
				bottom = top + 1
			}
			b := f.text.Box()
			return b.X + f.text.TextX() - 10, b.Y + (top+bottom)/2
		}
		press(mark(1))
		if f.marks.open != 2 {
			t.Fatalf("a click on the second mark opens %d", f.marks.open)
		}
		save("marks-made")

		// A press in the old text moves nothing in the text behind it.
		caret, _ := f.text.Caret()
		var old ui.Rect = f.marks.view.Box()
		press(old.X+80, old.Y+30)
		if line, _ := f.text.Caret(); line != caret || f.marks.open != 2 {
			t.Errorf("a press in the old text: line %d, then %d", caret, line)
		}
		press(mark(1))
		if f.marks.open != 0 {
			t.Error("a second click does not close it")
		}
		press(mark(2))
		save("marks-gone")
		if f.marks.open != 3 {
			t.Errorf("a click on the third mark opens %d", f.marks.open)
		}
		f.openOld(0)
		save("marks-new")
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
