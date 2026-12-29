//go:build linux || windows

package workbench

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// TestMovePictures draws what one sees of a move, in both themes.
func TestMovePictures(t *testing.T) {
	out := os.Getenv("WORKBENCH_SHOTS")
	if out == "" {
		t.Skip("WORKBENCH_SHOTS is not set")
	}
	dir := t.TempDir()
	write(t, dir, map[string]string{"notes.txt": "a note\n", "plan.md": "# Plan\n", "parts/plan.md": "# Old\n", "parts/bolt.txt": "m3\n", "src/main.go": "package main\n"})
	at := func(name string) string { return filepath.Join(dir, filepath.FromSlash(name)) }
	for _, theme := range []string{"dark", "light"} {
		o := withTools(Options{Project: dir, Theme: theme, Sync: true})
		o.Tools = append(o.Tools, FileTool())
		s := New(o)
		s.OpenFile(at("notes.txt"))
		c, err := NewCapture(s, 1000, 640, 1)
		if err != nil {
			s.Close()
			t.Skip(err)
		}
		save := func(name string) {
			t.Helper()
			if err := c.Frame(); err != nil {
				t.Fatal(err)
			}
			if err := c.Save(filepath.Join(out, "move-"+name+"-"+theme+".png")); err != nil {
				t.Fatal(err)
			}
		}
		if err := c.Frame(); err != nil {
			t.Fatal(err)
		}
		w := &window{t: t, s: s, u: c.UI()}
		f := s.pane(FilesID).pane.(*files)
		mouse := func(kind app.MouseKind, x, y float32, ctrl bool) {
			ev := app.MouseEvent{Kind: kind, X: x, Y: y, Ctrl: ctrl}
			if kind != app.MouseMove {
				ev.Button = 1
			}
			if err := c.Send([]app.MouseEvent{ev}, nil); err != nil {
				t.Fatal(err)
			}
		}
		key := func(k app.KeyEvent) {
			k.Down = true
			if err := c.Send(nil, []app.KeyEvent{k}); err != nil {
				t.Fatal(err)
			}
		}

		s.setFocus(FilesID)
		x, y := w.find("plan.md") // which has no tab
		tx, ty := w.find("parts")
		mouse(app.MouseDown, x, y, false)
		mouse(app.MouseMove, tx, ty, false)
		save("drag")
		mouse(app.MouseMove, tx+1, ty, true)
		save("drag-copy")
		key(app.KeyEvent{Key: app.KeyEscape})
		mouse(app.MouseUp, tx+1, ty, false)

		s.setFocus(FilesID)
		f.show2(at("plan.md"))
		key(app.KeyEvent{Rune: 'x', Ctrl: true})
		save("cut")
		f.show2(at("src"))
		key(app.KeyEvent{Rune: 'v', Ctrl: true})
		save("ask")
		key(app.KeyEvent{Key: app.KeyEscape})
		if s.dialog != nil || s.copying != nil {
			t.Fatal("Esc does not end the question and the move")
		}
		s.MoveFile(at("plan.md"), at("parts/plan.md"))
		save("clash")
		key(app.KeyEvent{Key: app.KeyEscape})
		s.setFocus(FilesID)
		f.show2(at("notes.txt"))
		key(app.KeyEvent{Key: app.KeyF2})
		save("rename")
		key(app.KeyEvent{Key: app.KeyEscape})
		s.OpenSettings(filesPage)
		save("settings")
		c.Close()
		s.Close()
	}
	if !there(at("plan.md")) || !there(at("notes.txt")) {
		t.Error("something was moved")
	}
}
