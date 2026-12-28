//go:build linux || windows

package workbench

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render/pdf"
)

func TestPrint(t *testing.T) {
	dir, config := t.TempDir(), t.TempDir()
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewNRGBA(image.Rect(0, 0, 40, 20))); err != nil {
		t.Fatal(err)
	}
	long := "package a\n\n// " + strings.Repeat("a long comment ", 20) + "\nfunc f() {\n\treturn\n}\n" + strings.Repeat("// more\n", 150)
	write(t, dir, map[string]string{"a.go": long, "b.txt": "日本 and ä", "c.png": img.String(), "d.pdf": "%PDF-1.4", "e.bin": "a\x00b",
		"f.svg": `<svg viewBox="0 0 10 10"><rect width="10" height="10" fill="red"/></svg>`, "g.kind": "x"})
	var opened []string
	openOutside = func(path string) error { opened = append(opened, path); return nil }
	defer func() { openOutside = app.OpenFile }()

	w := open(t, Options{Project: dir, ConfigDir: config})
	w.register(FileTool())
	ask := ""
	w.s.SetPrinter(".kind", func(path string) (*Print, string) {
		if ask == "" {
			return nil, "Needs the converter"
		}
		return &Print{Ask: ask, Run: func(to string, done func(string, error)) { done("A remark.", os.WriteFile(to, []byte("x"), 0o600)) }}, ""
	})
	if why := w.s.WhyNot("print"); why != "Nothing here to print" {
		t.Errorf("with nothing open: %q", why)
	}
	old := filepath.Join(config, "print", "print-old")
	if err := os.MkdirAll(old, 0o700); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-30 * 24 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		file  string
		pages int
	}{{"a.go", 3}, {"b.txt", 1}, {"c.png", 1}, {"f.svg", 1}} {
		opened = nil
		w.s.OpenFile(filepath.Join(dir, x.file))
		w.frame()
		w.s.RunCommand("print")
		w.frame()
		if len(opened) != 1 || filepath.Base(opened[0]) != x.file+".pdf" {
			t.Errorf("%s: opened %q, %s", x.file, opened, w.s.message)
			continue
		}
		d, err := pdf.Open(opened[0])
		if err != nil || d.PageCount() != x.pages {
			t.Errorf("%s: %v, %d pages", x.file, err, d.PageCount())
		}
		if shots := os.Getenv("WORKBENCH_SHOTS"); shots != "" {
			b, _ := os.ReadFile(opened[0])
			_ = os.WriteFile(filepath.Join(shots, "print-"+x.file+".pdf"), b, 0o600)
		}
		if odd := w.s.dialog != nil; odd != (x.file == "b.txt") {
			t.Errorf("%s: a remark: %v", x.file, odd)
		} else if odd {
			if !strings.Contains(w.s.dialog.text, "日") {
				t.Errorf("the remark: %q", w.s.dialog.text)
			}
			w.key(0, app.KeyEscape, "")
		}
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("an old one is kept")
	}

	// What is typed and not saved is printed too, and the menu's Save saves
	// the tab that shows, also with the keyboard in the file tree.
	w.s.OpenFile(filepath.Join(dir, "a.go"))
	w.frame()
	for range 80 {
		w.key(0, app.KeyEnter, "")
	}
	opened = nil
	if w.s.RunCommand("print"); len(opened) != 1 {
		t.Fatalf("opened %q", opened)
	}
	if d, err := pdf.Open(opened[0]); err != nil || d.PageCount() != 4 {
		t.Errorf("with 80 more lines: %v, %d pages", err, d.PageCount())
	}
	onDisk(t, filepath.Join(dir, "a.go"), long)
	w.s.setFocus(FilesID)
	if !w.s.RunCommand("file.save") {
		t.Error("Save is grey: ", w.s.WhyNot("file.save"))
	}
	onDisk(t, filepath.Join(dir, "a.go"), strings.Repeat("\n", 80)+long)
	if w.s.WhyNot("file.save") != "Nothing to save" || w.s.WhyNot("file.saveAll") != "Nothing to save" {
		t.Error("it is saved, and Save is offered")
	}

	opened = nil
	w.s.OpenFile(filepath.Join(dir, "d.pdf"))
	w.frame()
	if w.s.RunCommand("print"); len(opened) != 1 || !SamePath(opened[0], filepath.Join(dir, "d.pdf")) {
		t.Errorf("a PDF is not made again: %q", opened)
	}
	w.s.OpenFile(filepath.Join(dir, "e.bin"))
	w.frame()
	if why := w.s.WhyNot("print"); why != "Nothing here to print" {
		t.Errorf("no text: %q", why)
	}
	w.s.OpenFile(filepath.Join(dir, "g.kind"))
	w.frame()
	if why := w.s.WhyNot("print"); why != "Needs the converter" {
		t.Errorf("a program's own kind: %q", why)
	}
	ask, opened = "It is a drawing.", nil
	w.s.RunCommand("print")
	w.frame()
	if w.s.dialog == nil || w.s.dialog.text != ask || len(opened) > 0 {
		t.Fatal("not asked")
	}
	w.press("Make the PDF")
	if len(opened) != 1 || w.s.dialog == nil || w.s.dialog.text != "A remark." {
		t.Errorf("opened %q", opened)
	}
}
