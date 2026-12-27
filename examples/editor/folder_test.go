//go:build linux || windows

package main

import (
	"image"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/shell"
)

// withFolder is an editor with a folder that has a few files.
func withFolder(t *testing.T) (*editor, string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		".gitignore":          "build/\n",
		"build/out.go":        "var colour int\n",
		"readme.md":           "The colour of a thing is a word.\r\n\r\nSee Colour in paint.go.\r\n",
		"paint/paint.go":      "package paint\n\n// Colour is what a thing is painted in.\ntype Colour uint32\n\nfunc (c Colour) Red() uint8 { return uint8(c >> 16) }\n",
		"paint/paint_test.go": "package paint\n\nfunc TestRed(t *testing.T) {\n\tif Colour(0xff0000).Red() != 0xff {\n\t\tt.Error(\"red\")\n\t}\n}\n",
		"paint/brush.go":      "package paint\n\ntype Brush struct {\n\tWidth float32\n\tcolour Colour\n}\n",
	} {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	e, err := newEditor("", "dark")
	if err != nil {
		t.Fatal(err)
	}
	if err := e.openFolder(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(e.tree.close)
	until(t, e, "the names", func() bool { n, _, _ := e.tree.list.Files(); return n != nil && len(n.Paths()) == 5 })
	return e, dir
}

// TestFolder opens a file by its name, finds in all and replaces, with one
// of them open and not saved. It has a UI without a window.
func TestFolder(t *testing.T) {
	e, dir := withFolder(t)
	u := ui.New(nil, nil, e.screen)
	e.ui = u
	show := func() { u.Layout(900, 600); u.Layout(900, 600) }
	keys := func(list ...app.KeyEvent) {
		for _, k := range list {
			k.Down = true
			e.frame([]app.KeyEvent{k})
			u.Key(k)
			show()
		}
	}
	typed := func(s string) {
		for _, q := range s {
			keys(app.KeyEvent{Rune: q})
		}
	}
	enter := app.KeyEvent{Key: app.KeyEnter}
	show()

	keys(app.KeyEvent{Rune: 'p', Ctrl: true})
	typed("brush:4:2")
	if f := e.tree; len(f.best) != 1 || f.best[0].Path != "paint/brush.go" {
		t.Fatalf("quick open finds %v", f.best)
	}
	keys(enter)
	until(t, e, "the file", func() bool { return e.path != "" })
	if line, column := e.view.Caret(); line != 4 || column != 2 || e.tree.mode != closed {
		t.Errorf("at %d:%d", line, column)
	}
	show()
	typed("colour ")
	if !strings.Contains(e.doc.String(), "\tcolour Width") {
		t.Fatalf("the text has not got the keyboard: %q", e.doc.String())
	}

	keys(app.KeyEvent{Rune: 'h', Ctrl: true, Shift: true})
	typed("colour")
	keys(app.KeyEvent{Key: app.KeyTab})
	typed("Tint")
	keys(enter)
	until(t, e, "the end", func() bool { return strings.Contains(e.tree.says, "found") })
	if e.tree.says != "9 found in 4 of 5 files" {
		t.Errorf("%s", e.tree.says)
	}
	// The first file is brush.go, whose first match is left out.
	keys(app.KeyEvent{Key: app.KeyDown}, app.KeyEvent{Key: app.KeyDown}, app.KeyEvent{Rune: ' '})
	n := e.tree.results.Chosen()
	if all, _ := e.tree.results.Count(); n != all-1 {
		t.Errorf("%d of %d chosen", n, all)
	}
	e.replace()
	until(t, e, "replaced", func() bool { return strings.Contains(e.tree.says, "replaced") })
	if strings.Contains(e.tree.says, "not written") {
		t.Error(e.tree.says)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "readme.md"))
	if string(b) != "The Tint of a thing is a word.\r\n\r\nSee Tint in paint.go.\r\n" {
		t.Errorf("readme.md: %q", b)
	}
	if s := e.doc.String(); strings.Count(s, "Tint") != 2 || !strings.Contains(s, "\tcolour Width") || !e.doc.Dirty() {
		t.Errorf("the open file: %q", s)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "paint", "brush.go"))
	if strings.Contains(string(b), "Tint") {
		t.Error("an unsaved file was written")
	}
	if e.view.Undo(); strings.Contains(e.doc.String(), "Tint") {
		t.Error("undo does not take it back in one step")
	}

	// Unsaved work stays.
	e.goTo("readme.md", 1, 1)
	if filepath.Base(e.path) != "brush.go" || e.message == "" {
		t.Errorf("%s is open", e.path)
	}
}

// TestFolderPicture looks at the results and at quick open (GPU; skips
// without wgpu-native). GFX_ARTIFACTS keeps them.
func TestFolderPicture(t *testing.T) {
	dir := t.TempDir()
	if keep := os.Getenv("GFX_ARTIFACTS"); keep != "" {
		dir = filepath.Join(keep, "editor")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e, _ := withFolder(t)
	names := []string{filepath.Join(dir, "found.png"), filepath.Join(dir, "plan.png"), filepath.Join(dir, "quick.png")}
	search := func(m mode) {
		e.show(m)
		e.tree.query.SetText("colour")
		e.tree.with.SetText("tint")
		e.find()
		until(t, e, "the end", func() bool { return strings.Contains(e.tree.says, "found") })
		e.tree.inList = true
	}
	err := shell.ScreenshotScript(e.options(), e.hooks(), func(i int, _ *ui.UI) (string, bool) {
		switch i {
		case 0:
			search(finding)
			e.tree.results.Next(1)
			until(t, e, "the file", func() bool { return e.path != "" })
		case 1:
			search(replacing)
			for range 3 {
				e.tree.results.HandleKey(app.KeyEvent{Down: true, Key: app.KeyDown})
			}
			e.tree.results.HandleKey(app.KeyEvent{Down: true, Rune: ' '})
		case 2:
			e.show(quick)
			e.tree.name.SetText("pt")
			e.rank()
		}
		e.redraw()
		return names[i], i < 2
	})
	if err != nil {
		if s := err.Error(); strings.Contains(s, "wgpu") || strings.Contains(s, "adapter") || strings.Contains(s, "load") {
			t.Skip(err)
		}
		t.Fatal(err)
	}
	found, plan, open := load(t, names[0]), load(t, names[1]), load(t, names[2])
	c, diff := e.t.Colors, e.t.Diff
	if n := count(found, c.Found, 2); n < 1000 {
		t.Errorf("%d points of marks", n)
	}
	if a, r := count(plan, diff.AddedPart, 2), count(plan, diff.RemovedPart, 2); a < 500 || r < 500 {
		t.Errorf("%d points of new text, %d of old", a, r)
	}
	// The boxes are left of the numbers, seven of them filled.
	boxes := plan.(interface {
		SubImage(image.Rectangle) image.Image
	}).SubImage(image.Rect(0, 375, 60, 570))
	if n := count(boxes, c.Muted, 2); n < 400 {
		t.Errorf("%d points of boxes", n)
	}
	if n := count(open, c.RowFocus, 2); n < 5000 {
		t.Errorf("%d points of the chosen file", n)
	}
}
