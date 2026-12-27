//go:build windows || linux

package watch

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// roleEnv makes the test program the other one, which changes files.
const roleEnv = "WATCH_TEST_ROLE"

func TestMain(m *testing.M) {
	if os.Getenv(roleEnv) != "" {
		if err := act(os.Args[1:]); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// act does one thing to files.
func act(args []string) error {
	switch args[0] {
	case "write":
		return os.WriteFile(args[1], []byte(args[2]), 0o600)
	case "mkdir":
		return os.MkdirAll(args[1], 0o700)
	case "rename":
		return os.Rename(args[1], args[2])
	case "remove":
		return os.RemoveAll(args[1])
	case "many":
		for i := range 10_000 {
			if err := os.WriteFile(filepath.Join(args[1], fmt.Sprintf("f%05d.txt", i)), []byte("x"), 0o600); err != nil {
				return err
			}
		}
		return nil
	}
	return fmt.Errorf("%q is nothing to do", args)
}

// other has another process do it.
func other(t *testing.T, args ...string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	c := exec.Command(self, args...)
	c.Env = append(os.Environ(), roleEnv+"=1")
	if out, err := c.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
}

// ear hears the changes.
type ear struct {
	t    *testing.T
	mu   sync.Mutex
	list []Change
}

func listen(t *testing.T, folders ...Folder) (*Watcher, *ear) {
	t.Helper()
	e := &ear{t: t}
	w, err := New(50*time.Millisecond, func(c Change) {
		e.mu.Lock()
		e.list = append(e.list, c)
		e.mu.Unlock()
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(w.Close)
	if err := w.Set(folders); err != nil {
		t.Fatal(err)
	}
	return w, e
}

func (e *ear) take() []Change {
	e.mu.Lock()
	defer e.mu.Unlock()
	l := e.list
	e.list = nil
	return l
}

// until waits for a change that is as wanted, and drops all until then.
func (e *ear) until(what string, ok func(Change) bool) {
	e.t.Helper()
	var all []Change
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		for _, c := range e.take() {
			all = append(all, c)
			if ok(c) {
				time.Sleep(150 * time.Millisecond) // what belongs to it
				e.take()
				return
			}
		}
	}
	e.t.Fatalf("no notice of %s, but %+v", what, all)
}

func entry(path string) func(Change) bool {
	return func(c Change) bool {
		return slices.Contains(c.Paths, path) && slices.Contains(c.Names, filepath.Dir(path))
	}
}

func all(c Change) bool { return c.All }

// TestNotices: what another process does to files and folders.
func TestNotices(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "sub")
	if err := os.MkdirAll(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	_, e := listen(t, Folder{Path: root, Deep: true})
	a, b := filepath.Join(sub, "a.txt"), filepath.Join(sub, "b.txt")
	other(t, "write", a, "one")
	e.until("a new file", entry(a))
	other(t, "write", a, "one two")
	e.until("what was written", func(c Change) bool { return slices.Contains(c.Paths, a) })
	other(t, "write", b, "three")
	e.until("another file", entry(b))
	other(t, "rename", b, a)
	e.until("a file replaced by a rename", func(c Change) bool { return entry(a)(c) && slices.Contains(c.Paths, b) })
	other(t, "rename", a, b)
	e.until("a rename", func(c Change) bool { return entry(a)(c) && entry(b)(c) })
	other(t, "remove", b)
	e.until("a deleted file", entry(b))
	deep := filepath.Join(root, "x", "y", "z")
	other(t, "mkdir", deep)
	e.until("new folders", entry(filepath.Join(root, "x")))
	other(t, "write", filepath.Join(deep, "c.txt"), "c")
	e.until("a file in them", entry(filepath.Join(deep, "c.txt")))
	other(t, "rename", filepath.Join(root, "x"), filepath.Join(root, "w"))
	e.until("a renamed folder", entry(filepath.Join(root, "w")))
	other(t, "remove", filepath.Join(root, "w"))
	e.until("a deleted folder", entry(filepath.Join(root, "w")))
	if _, err := os.Stat(filepath.Join(root, "w")); !os.IsNotExist(err) {
		t.Error("the folder is still there: ", err)
	}
}

// TestShallow: without Deep only the folder itself counts, and Set changes
// which ones do.
func TestShallow(t *testing.T) {
	root := t.TempDir()
	one, two := filepath.Join(root, "one"), filepath.Join(root, "two")
	for _, d := range []string{filepath.Join(one, "in"), two} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w, e := listen(t, Folder{Path: one})
	other(t, "write", filepath.Join(one, "in", "a"), "a")
	other(t, "write", filepath.Join(two, "a"), "a")
	other(t, "write", filepath.Join(one, "a"), "a")
	e.until("the file in one", func(c Change) bool {
		for _, p := range c.Paths {
			if filepath.Base(p) == "a" && filepath.Dir(p) != one {
				t.Errorf("a notice of %s", p)
			}
		}
		return entry(filepath.Join(one, "a"))(c)
	})
	if err := w.Set([]Folder{{Path: two}, {Path: filepath.Join(root, "none")}}); err == nil {
		t.Error("a folder that is not there can be watched")
	}
	other(t, "write", filepath.Join(one, "b"), "b")
	other(t, "write", filepath.Join(two, "b"), "b")
	e.until("the file in two", func(c Change) bool {
		if slices.Contains(c.Paths, filepath.Join(one, "b")) {
			t.Error("one is still watched")
		}
		return entry(filepath.Join(two, "b"))(c)
	})
}

// TestItself: the watched folder can be renamed and deleted, and that is
// told.
func TestItself(t *testing.T) {
	up := t.TempDir()
	root, away := filepath.Join(up, "project"), filepath.Join(up, "renamed")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	folders := []Folder{{Path: root, Deep: true, Self: true}}
	w, e := listen(t, folders...)
	again := func() {
		t.Helper()
		if runtime.GOOS != "windows" { // see Folder.Self
			if err := w.Set(folders); err != nil {
				t.Fatal(err)
			}
		}
	}
	other(t, "rename", root, away)
	e.until("its new name", all)
	other(t, "write", filepath.Join(away, "a"), "a")
	time.Sleep(200 * time.Millisecond)
	if l := e.take(); len(l) > 0 {
		t.Errorf("notices of the folder that has gone: %+v", l)
	}
	other(t, "rename", away, root)
	if runtime.GOOS == "windows" {
		e.until("its return", all)
	}
	again()
	other(t, "write", filepath.Join(root, "b"), "b")
	e.until("a file after its return", entry(filepath.Join(root, "b")))

	other(t, "remove", root)
	if _, err := os.Stat(root); !os.IsNotExist(err) {
		t.Error("it is not deleted: ", err)
	}
	e.until("its end", all)
	other(t, "mkdir", root)
	if runtime.GOOS == "windows" {
		e.until("its return", all)
	}
	again()
	other(t, "write", filepath.Join(root, "c"), "c")
	e.until("a file in the new one", entry(filepath.Join(root, "c")))
}

// TestFolderAbove says whether the folder above can be renamed: Windows
// allows that for no folder in which something is open, however it is shared.
func TestFolderAbove(t *testing.T) {
	top := filepath.Join(t.TempDir(), "top")
	root := filepath.Join(top, "middle", "project")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	listen(t, Folder{Path: root, Deep: true, Self: true})
	err := os.Rename(top, top+"2")
	t.Log("renaming a folder far above: ", err)
	if err != nil && runtime.GOOS != "windows" {
		t.Error(err)
	}
}

// TestMany: ten thousand files are a few changes.
func TestMany(t *testing.T) {
	root := t.TempDir()
	_, e := listen(t, Folder{Path: root, Deep: true})
	began := time.Now()
	other(t, "many", root)
	took := time.Since(began)
	time.Sleep(300 * time.Millisecond)
	l := e.take()
	full := 0
	seen := map[string]bool{}
	for _, c := range l {
		if c.All {
			full++
		}
		for _, p := range c.Paths {
			seen[p] = true
		}
		if len(c.Paths) > most || len(c.Names) > 2 {
			t.Errorf("a change of %d paths in %d folders", len(c.Paths), len(c.Names))
		}
	}
	t.Logf("%d changes in %v, %d of them full", len(l), took.Round(time.Millisecond), full)
	if len(l) == 0 || len(l) > int(took/(50*time.Millisecond))+3 {
		t.Errorf("%d changes in %v", len(l), took)
	}
	if n := len(seen); full == 0 && n != 10_000 {
		t.Errorf("%d files were seen, and nothing said that others were missed", n)
	}
}

// TestQuiet: nothing is told while nothing changes, also when files are only
// read.
func TestQuiet(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	if err := os.WriteFile(a, []byte(strings.Repeat("a", 1000)), 0o600); err != nil {
		t.Fatal(err)
	}
	w, e := listen(t, Folder{Path: root, Deep: true, Self: true})
	time.Sleep(200 * time.Millisecond)
	e.take() // the file may be told of late
	for range 5 {
		if _, err := os.ReadFile(a); err != nil {
			t.Fatal(err)
		}
		if _, err := os.ReadDir(root); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(300 * time.Millisecond)
	if l := e.take(); len(l) > 0 {
		t.Errorf("%+v", l)
	}
	w.Close()
	w.Close()
	other(t, "write", a, "b")
	time.Sleep(200 * time.Millisecond)
	if l := e.take(); len(l) > 0 {
		t.Errorf("after the end: %+v", l)
	}
	if err := w.Set([]Folder{{Path: root}}); err == nil {
		t.Error("a closed one can be used")
	}
}
