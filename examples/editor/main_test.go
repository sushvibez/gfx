//go:build linux || windows

package main

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
	"github.com/sushvibez/gfx/ui/shell"
	"github.com/sushvibez/gfx/ui/syntax"
)

func press(e *editor, keys ...app.KeyEvent) {
	for i := range keys {
		keys[i].Down = true
	}
	e.frame(keys)
}

func write(e *editor, s string) {
	for _, q := range s {
		press(e, app.KeyEvent{Rune: q})
	}
}

// until runs frames until something is so: the disk is on other goroutines.
func until(t *testing.T, e *editor, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if e.frame(nil); time.Now().After(end) {
			t.Fatalf("waited for: %s (%s)", what, e.message)
		}
	}
}

// TestFile goes through a file's life: typed, saved, changed elsewhere.
func TestFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a.go")
	e, err := newEditor(path, "dark") // not there yet
	if err != nil {
		t.Fatal(err)
	}
	save := app.KeyEvent{Rune: 's', Ctrl: true}
	write(e, "one")
	press(e, save)
	until(t, e, "saved", func() bool { return !e.doc.Dirty() && e.saving == 0 })
	if b, _ := os.ReadFile(path); string(b) != "one" {
		t.Errorf("the file holds %q", b)
	}
	if !e.mayClose() {
		t.Error("it asks with everything saved")
	}

	write(e, " two")
	if e.mayClose() || !e.leaving || e.question() == nil {
		t.Error("it closes over unsaved work")
	}
	e.leaving = false
	if err := os.WriteFile(path, []byte("theirs"), 0o644); err != nil {
		t.Fatal(err)
	}
	press(e, save)
	until(t, e, "a question", func() bool { return e.question() != nil })
	if b, _ := os.ReadFile(path); string(b) != "theirs" {
		t.Errorf("another's work is lost: %q", b)
	}
	e.doc.Keep()
	press(e, save)
	until(t, e, "saved", func() bool { return !e.doc.Dirty() && e.saving == 0 })
	if b, _ := os.ReadFile(path); string(b) != "one two" {
		t.Errorf("the file holds %q", b)
	}
	if err := os.WriteFile(path, []byte("one two three"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.check()
	until(t, e, "the new text", func() bool { return e.doc.String() == "one two three" })
	if e.question() != nil {
		t.Error("it asks without own work")
	}
}

// TestPicture types into the editor and looks at two frames (GPU; skips
// without wgpu-native). GFX_ARTIFACTS keeps them.
func TestPicture(t *testing.T) {
	dir := t.TempDir()
	if keep := os.Getenv("GFX_ARTIFACTS"); keep != "" {
		dir = filepath.Join(keep, "editor")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e, err := newEditor("", "dark")
	if err != nil {
		t.Fatal(err)
	}
	names := []string{filepath.Join(dir, "typed.png"), filepath.Join(dir, "replace.png")}
	err = shell.ScreenshotScript(e.options(), e.hooks(), func(i int, _ *ui.UI) (string, bool) {
		switch i {
		case 0:
			at := strings.Index(sample, "\"rope\"")
			e.view.Select(at, at)
			write(e, "`new`, ")
		case 1:
			press(e, app.KeyEvent{Rune: 'h', Ctrl: true})
			write(e, "words")
			until(t, e, "the places", func() bool { _, n := e.view.Found(); return n == 2 })
			press(e, app.KeyEvent{Key: app.KeyTab})
			write(e, "names")
			e.redraw()
		}
		return names[i], i < 1
	})
	if err != nil {
		if s := err.Error(); strings.Contains(s, "wgpu") || strings.Contains(s, "adapter") || strings.Contains(s, "load") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	c := e.t
	typed, replace := load(t, names[0]), load(t, names[1])
	// What was typed is a string and has its colour, as the others have.
	if n := count(typed, c.Kinds[syntax.String], 30); n < 60 {
		t.Errorf("%d points in the colour of strings", n)
	}
	if n := count(typed, c.Kinds[syntax.Comment], 30); n < 100 {
		t.Errorf("%d points in the colour of comments", n)
	}
	back := ui.RGB(c.Back)
	if a, b := count(typed, back, 2), count(replace, back, 2); b < a+20_000 {
		t.Errorf("no search bar: %d points of its colour, %d before", b, a)
	}
	if _, ok := e.view.Source().(*codeview.Doc); !ok || !strings.Contains(e.doc.String(), "{`new`, \"rope\"") {
		t.Errorf("%s", e.doc.String())
	}
}

func load(t *testing.T, path string) image.Image {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	return img
}

// count is how many points have nearly this colour. Thin letters hardly have
// a point of their full colour.
func count(img image.Image, c ui.RGBA, within int) (n int) {
	near := func(a uint32, b float32) bool { d := int(a>>8) - int(b*255+0.5); return d >= -within && d <= within }
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if r, g, bl, _ := img.At(x, y).RGBA(); near(r, c.R) && near(g, c.G) && near(bl, c.B) {
				n++
			}
		}
	}
	return n
}
