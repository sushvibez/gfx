//go:build !js

package codeview

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/core/textbuf"
)

func TestDocFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	put := func(s string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	holds := func(want string) {
		t.Helper()
		if b, _ := os.ReadFile(path); string(b) != want {
			t.Errorf("the file holds %q, want %q", b, want)
		}
	}
	body := strings.Repeat("line\r\n", 100)
	put(body + "end")
	d, err := OpenDoc(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	v := editor("a", "")
	v.SetSource(d)
	check := func(want Disk) {
		t.Helper()
		if got, err := d.Check(); got != want || err != nil {
			t.Errorf("the check says %v, %v; want %v", got, err, want)
		}
	}

	v.Select(d.text.Len(), d.text.Len())
	v.write(t, "ing")
	if !d.Dirty() {
		t.Error("an edit is saved already")
	}
	// Typing goes on while it is written.
	write := d.StartSave()
	v.write(t, "s")
	if err := write()(); err != nil {
		t.Fatal(err)
	}
	holds(body + "ending")
	if !d.Dirty() {
		t.Error("what was typed meanwhile counts as saved")
	}
	v.Undo()
	if d.Dirty() {
		t.Error("back to what was saved, and it is not")
	}
	check(DiskSame)

	// Of two writes the one asked for last stays, whichever comes first.
	first := d.StartSave()
	v.write(t, "!")
	second := d.StartSave()
	done := second()
	if err := errors.Join(first()(), done()); err != nil {
		t.Fatal(err)
	}
	holds(body + "ending!")
	if d.Dirty() {
		t.Error("not saved")
	}

	// Another program puts a line at the start: the cursor stays in its text.
	at, top := d.offset(v.caret), v.Top()
	put("new\r\n" + body + "ending!")
	check(DiskReloaded)
	if d.offset(v.caret) != at+5 || v.Top() != top+1 || d.Dirty() || d.String() != "new\r\n"+body+"ending!" {
		t.Errorf("the cursor went from %d to %d, the top from %d to %d", at, d.offset(v.caret), top, v.Top())
	}

	// And again, but now there is work here.
	v.write(t, "mine")
	put("theirs")
	check(DiskChanged)
	if !d.Changed() || d.Save() != textbuf.ErrChanged {
		t.Error("it saves over another's work")
	}
	holds("theirs")
	mine := d.String()
	d.Reload()
	if d.String() != "theirs" || d.Dirty() || d.Changed() {
		t.Error("not reloaded")
	}
	v.Undo()
	if d.String() != mine || !d.Dirty() {
		t.Error("one's own work is lost")
	}
	put("theirs 2")
	check(DiskChanged)
	d.Keep()
	if !d.Dirty() {
		t.Error("kept, but nothing to save")
	}
	put("theirs 3") // after the decision
	if err := d.Save(); err != textbuf.ErrChanged {
		t.Errorf("it saves over what nobody has seen: %v", err)
	}
	check(DiskChanged)
	d.Keep()
	if err := d.Save(); err != nil {
		t.Fatal(err)
	}
	holds(mine)
	v.write(t, "x")
	put(d.String()) // the same change made elsewhere
	check(DiskReloaded)
	if d.Dirty() || d.Changed() {
		t.Error("both are the same, and it asks")
	}

	// A look that was begun before a save says nothing afterwards.
	put("4")
	look := d.StartCheck()
	late := look()
	d.theirs = nil
	put(d.String())
	v.write(t, "y")
	if err := d.Save(); err != nil {
		t.Fatal(err)
	}
	if got, err := late(); got != DiskSame || err != nil || d.Changed() {
		t.Errorf("a late look says %v, %v", got, err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	check(DiskGone)
	if err := d.Save(); err != nil {
		t.Error(err)
	}
	holds(d.String())
}

// TestDocMoved: the file gets another name while its document is open.
func TestDocMoved(t *testing.T) {
	dir := t.TempDir()
	old, now := filepath.Join(dir, "a.txt"), filepath.Join(dir, "b.go")
	if err := os.WriteFile(old, []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := OpenDoc(old, 0)
	if err != nil {
		t.Fatal(err)
	}
	v := editor("a", "")
	v.SetSource(d)
	v.Select(9, 9)
	v.write(t, "b")
	move := func(from, to string) {
		t.Helper()
		release, ok := d.HoldFile()
		if !ok {
			t.Fatal("it is held")
		}
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
		release(to)
	}
	look := d.StartCheck()() // has looked at the old place
	save := d.StartSave()    // writes after the move
	move(old, now)
	if got, err := look(); got != DiskSame || err != nil {
		t.Errorf("an old look says %v, %v", got, err)
	}
	if !d.Dirty() || d.Lang() == nil || d.Lang().Name != "Go" || !d.Buffer().CanUndo() {
		t.Error("something was lost")
	}
	if err := save()(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(now); string(b) != "package ab\n" || d.Dirty() {
		t.Errorf("saved %q", b)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("the old file is back")
	}
	if v.Undo(); d.buf.Text().String() != "package a\n" || !d.Dirty() {
		t.Error("undone")
	}

	// What another program has written, and is not decided about, goes along.
	if err := os.WriteFile(now, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := d.Check(); got != DiskChanged {
		t.Fatal(got)
	}
	move(now, old)
	d.Keep()
	if err := d.Save(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(old); string(b) != "package a\n" {
		t.Errorf("saved %q", b)
	}
	if _, err := os.Stat(now); err == nil || d.Lang() != nil {
		t.Error("the first name")
	}

	// While it is written it can't be held.
	d.disk.Lock()
	if _, ok := d.HoldFile(); ok {
		t.Error("held while the disk is at work")
	}
	d.disk.Unlock()
}

func TestDocFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(path, []byte("caf\xe9"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := OpenDoc(path, 0)
	if err != nil {
		t.Fatal(err)
	}
	v := editor("a", "")
	v.SetSource(d)
	v.keys(t, "日")
	var le *textbuf.LetterError
	if err := d.Save(); !errors.As(err, &le) || le.Letter != '日' {
		t.Fatalf("%v", err)
	}
	d.SetFormat(textbuf.Format{})
	if err := d.Save(); err != nil || d.Dirty() {
		t.Error(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "日café" {
		t.Errorf("%q", b)
	}
	if _, err := OpenDoc(path, 3); err != textbuf.ErrTooLarge {
		t.Errorf("a large file: %v", err)
	}
	n := NewDoc("new.go", "")
	if n.Save() == nil {
		t.Error("saved without a file")
	}
	n.SetPath(filepath.Join(t.TempDir(), "new.go"))
	if err := n.Save(); err != nil {
		t.Error(err)
	}
}
