//go:build linux || windows

package drafts

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, s *Session, key string, turn uint64, text string) {
	t.Helper()
	if err := s.Put(key, turn, Copy{Path: key + ".txt", Time: time.Now(), Text: text}); err != nil {
		t.Fatal(err)
	}
}

func find(t *testing.T, dir, owner string, want ...string) []*Found {
	t.Helper()
	l, err := Left(dir, owner)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range l {
		got = append(got, f.Text)
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("it found %q, want %q", got, want)
	}
	return l
}

// all lists what is below a folder.
func all(t *testing.T, dir string) (out []string) {
	t.Helper()
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if p != dir {
			out = append(out, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCopies(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, "one")
	if len(all(t, dir)) != 0 {
		t.Error("a session with nothing to keep has made something")
	}
	put(t, s, "a", 1, "first")
	put(t, s, "a", 3, "second\r\nwith \xff and a last line")
	put(t, s, "a", 2, "too late")
	put(t, s, "b", 1, "gone soon")
	if err := s.Drop("b", 2); err != nil {
		t.Fatal(err)
	}
	put(t, s, "b", 1, "too late")
	find(t, dir, "one") // the session is there
	find(t, dir, "two")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	put(t, s, "a", 9, "after its end")

	l := find(t, dir, "one", "second\r\nwith \xff and a last line")
	if l[0].Path != "a.txt" || l[0].Err != nil {
		t.Errorf("found %+v", l[0])
	}
	find(t, dir, "one") // another window has it
	l[0].Release()
	l = find(t, dir, "one", "second\r\nwith \xff and a last line")
	if err := l[0].Drop(); err != nil {
		t.Fatal(err)
	}
	l[0].Release()
	if left := all(t, dir); len(left) != 0 {
		t.Errorf("there is still %q", left)
	}
}

// TestSessionsBeside: two windows with the same project.
func TestSessionsBeside(t *testing.T) {
	dir := t.TempDir()
	a, b := Open(dir, "p"), Open(dir, "p")
	put(t, a, "1", 1, "of a")
	put(t, b, "1", 1, "of b")
	a.Close()
	l := find(t, dir, "p", "of a")
	l[0].Drop()
	put(t, b, "1", 2, "of b again")
	b.Close()
	find(t, dir, "p", "of b again")[0].Drop()
}

func TestPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the settings folder's own rights count there")
	}
	dir := filepath.Join(t.TempDir(), "drafts")
	s := Open(dir, "p")
	put(t, s, "1", 1, "secret")
	defer s.Close()
	for _, p := range append(all(t, dir), dir) {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm()&0o077 != 0 {
			t.Errorf("%s: %v %v", p, st.Mode(), err)
		}
	}
}

func TestDamaged(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir, "p")
	put(t, s, "1", 1, "one and two")
	put(t, s, "2", 1, "whole")
	put(t, s, "3", 1, "nothing left of it")
	path := func(k string) string { return filepath.Join(s.dir, k+ending) }
	b, err := os.ReadFile(path("1"))
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range map[string][]byte{path("1"): b[:len(b)-3], path("3"): nil, filepath.Join(s.dir, "2"+half): []byte("ha")} {
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	l := find(t, dir, "p", "", "whole", "")
	if !errors.Is(l[0].Err, ErrDamaged) || l[0].Path != "1.txt" || l[1].Err != nil || !errors.Is(l[2].Err, ErrDamaged) {
		t.Errorf("%v %q, %v, %v", l[0].Err, l[0].Path, l[1].Err, l[2].Err)
	}
	for _, f := range l {
		if err := f.Drop(); err != nil {
			t.Error(err)
		}
	}
	if left := all(t, dir); len(left) != 0 {
		t.Errorf("there is still %q", left)
	}
}

// TestKilled ends a program of its own in the middle of writing.
func TestKilled(t *testing.T) {
	if dir := os.Getenv("DRAFTS_TEST_CHILD"); dir != "" {
		s := Open(dir, "p")
		text := strings.Repeat("a line of the text\n", 20000)
		put(t, s, "1", 1, text)
		os.Stdout.WriteString("written\n")
		for i := uint64(2); ; i++ {
			put(t, s, "1", i, text)
		}
	}
	dir := t.TempDir()
	c := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestKilled$", "-test.timeout=60s")
	c.Env = append(os.Environ(), "DRAFTS_TEST_CHILD="+dir)
	out, err := c.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	line, _ := bufio.NewReader(out).ReadString('\n')
	alive, _ := Left(dir, "p")
	time.Sleep(30 * time.Millisecond)
	c.Process.Kill()
	c.Wait()
	if line != "written\n" || len(alive) != 0 {
		t.Fatalf("it said %q, and %d copies were found while it ran", line, len(alive))
	}
	l, err := Left(dir, "p")
	if err != nil || len(l) != 1 || l[0].Err != nil || len(l[0].Text) != 19*20000 {
		t.Fatalf("%d copies are left, %v", len(l), err)
	}
	l[0].Drop()
	if left := all(t, dir); len(left) != 0 {
		t.Errorf("there is still %q", left)
	}
}
