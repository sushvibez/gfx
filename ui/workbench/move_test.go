//go:build linux || windows

package workbench

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestMoved(t *testing.T) {
	from, to := filepath.FromSlash("/w/one"), filepath.FromSlash("/w/two")
	for _, c := range []struct {
		path, want string
		ok         bool
	}{
		{"/w/one", "/w/two", true},
		{"/w/one/a/b", "/w/two/a/b", true},
		{"/w/one-more", "/w/one-more", false},
		{"/w", "/w", false},
		{"/x/w/one", "/x/w/one", false},
	} {
		got, ok := Moved(filepath.FromSlash(c.path), from, to)
		if got != filepath.FromSlash(c.want) || ok != c.ok {
			t.Errorf("%s: %s, %v", c.path, got, ok)
		}
	}
}

// TestTitleBeforeShown: a file's tab has its name before it is first shown.
func TestTitleBeforeShown(t *testing.T) {
	w := open(t, Options{})
	w.register(FileTool())
	if s := w.s.title("file:docs/a.md"); s != "a.md" {
		t.Errorf("%q", s)
	}
}

// TestRenameProject: the command, and the layout, the notes and the lists of a
// project whose folder is renamed.
func TestRenameProject(t *testing.T) {
	root := t.TempDir()
	one, two, other := filepath.Join(root, "one"), filepath.Join(root, "two"), filepath.Join(root, "other")
	for _, d := range []string{one, other, filepath.Join(one, "sub")} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write(t, one, map[string]string{"a.txt": "a"})
	write(t, other, map[string]string{"b.txt": "b"})
	x := newSite(t, other)
	x.win.OpenProject(one)
	x.frame()
	if x.win.Current().commands["project.rename"] != nil {
		t.Error("a program that cannot rename has the command")
	}
	if err := x.win.Close(); err != nil {
		t.Fatal(err)
	}
	asked := ""
	x.config.Rename, x.config.Project = func(p string) { asked = p }, one
	x.config.New = func(project string) (*Workbench, error) {
		return New(Options{ConfigDir: x.cfg, Project: project, Sync: true, Tools: []Tool{FilesTool(), FileTool(), NotesTool(NotesOptions{})}}), nil
	}
	x.start(t)
	s := x.win.Current()
	x.press("Main menu")
	x.frame()
	x.press("Rename project...")
	if asked != one {
		t.Fatalf("asked for %q", asked)
	}

	s.OpenFile(filepath.Join(one, "a.txt"))
	x.frame()
	notes := s.cfg.notes(one)
	if err := os.MkdirAll(filepath.Dir(notes.pad), 0o755); err != nil {
		t.Fatal(err)
	}
	for path, text := range map[string]string{notes.pad: "mine", s.cfg.notes(two).pad: "of an older folder", s.cfg.notes(filepath.Join(one, "sub")).pad: "of sub", notes.links: `[{"name":"#3"}]`} {
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.recent = append(s.recent, filepath.Join(one, "sub"))

	ran, posted := false, 0
	x.win.Post(func() { posted++ })
	x.win.CloseProjectThen(one, "Rename", func() { ran = true })
	x.send(nil)
	if x.send(nil); posted != 1 {
		t.Errorf("what was posted ran %d times", posted)
	}
	if !ran || slices.Contains(x.win.Projects(), one) {
		t.Fatal("not closed")
	}
	if err := os.Rename(one, two); err != nil {
		t.Fatal(err)
	}
	for range 2 { // a second time changes nothing
		if err := x.win.ProjectMoved(one, two); err != nil {
			t.Fatal(err)
		}
	}
	x.win.OpenProject(two)
	x.frame()
	s = x.win.Current()
	if !slices.Contains(s.TabIDs(), "file:a.txt") {
		t.Errorf("the tabs did not come along: %q", s.TabIDs())
	}
	if len(s.recent) < 3 || !SamePath(s.recent[0], two) || !slices.Contains(s.recent, filepath.Join(two, "sub")) || slices.Contains(s.recent, one) {
		t.Errorf("recent: %q", s.recent)
	}
	for p, want := range map[string]string{two: "mine", filepath.Join(two, "sub"): "of sub"} {
		if b, _ := os.ReadFile(s.cfg.notes(p).pad); string(b) != want {
			t.Errorf("the notes of %s: %q", p, b)
		}
	}
	if l, _ := s.cfg.notes(two).readLinks(); len(l) != 1 || l[0].Name != "#3" {
		t.Errorf("the links of the notes: %v", l)
	}
	if b, _ := os.ReadFile(s.cfg.notes(two).pad + ".old1"); string(b) != "of an older folder" {
		t.Errorf("other notes are lost: %q", b)
	}
}

// TestMoveKeepsOrder: the times by which open projects are listed go along,
// for a project in the renamed folder too.
func TestMoveKeepsOrder(t *testing.T) {
	root, dir := t.TempDir(), t.TempDir()
	one, two, other := filepath.Join(root, "one"), filepath.Join(root, "two"), filepath.Join(root, "other")
	c := config{dir: dir}
	if err := c.write(openFile, openState{Projects: []string{other, one, filepath.Join(one, "sub")}, Current: other,
		Used: map[string]int64{other: 5, one: 7, filepath.Join(one, "sub"): 3}}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := MoveProject(dir, one, two); err != nil {
			t.Fatal(err)
		}
	}
	var st openState
	if err := c.read(openFile, &st); err != nil {
		t.Fatal(err)
	}
	if want := map[string]int64{other: 5, two: 7, filepath.Join(two, "sub"): 3}; !maps.Equal(st.Used, want) || st.Current != other {
		t.Errorf("%+v", st)
	}
}

// TestMovedIDs: a tab of a file outside the project has a whole path.
func TestMovedIDs(t *testing.T) {
	root := t.TempDir()
	from, to := filepath.Join(root, "a"), filepath.Join(root, "b")
	got := movedIDs([]any{"file:x.txt", "file:" + filepath.Join(from, "x.txt"), "file:" + filepath.ToSlash(from) + "/x.txt", 3.0, "console"}, from, to).([]any)
	want := []any{"file:x.txt", "file:" + filepath.Join(to, "x.txt"), "file:" + filepath.ToSlash(to) + "/x.txt", 3.0, "console"}
	if !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}
