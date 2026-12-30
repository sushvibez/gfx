//go:build linux || windows

package pdfview

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// chaptered is a file of 40 pages with chapters: "Part 1" at page 1, and below it
// every second page, and "Part 2" in the middle of page 31, last.
func chaptered() []byte {
	list := ""
	for p := 30; p > 0; p -= 2 {
		list = fmt.Sprintf("<< /Title (Section %d) /Dest [%d 0 R /Fit] /Next %s >>", p/2, 3+2*(p-1), or(list))
	}
	list = fmt.Sprintf("<< /First << /Title (Part 1) /Dest [3 0 R /Fit] /First %s /Next << /Title (Part 2) /Dest [63 0 R /XYZ 0 200 0] >> >> >>", list)
	return bytes.Replace(sheets(numbered(40)...), []byte("/Type /Catalog"), []byte("/Type /Catalog /Outlines "+list), 1)
}

func or(s string) string {
	if s == "" {
		return "null"
	}
	return s
}

func (w *window) lacks(name string) {
	w.t.Helper()
	if w.node(name) != nil {
		w.t.Errorf("%q shows", name)
	}
}

func TestChapters(t *testing.T) {
	for _, theme := range []string{"dark", "light"} {
		w := open(t, theme, chaptered())
		v := w.v
		if len(v.chapters) != 17 {
			t.Fatalf("%d chapters", len(v.chapters))
		}
		w.press("Chapters")
		w.settle()
		w.shows("Part 1")
		w.shows("Section 5")
		w.lacks("Part 2")
		w.save("chapters_" + theme)
		w.press("Section 5")
		w.save("chapters_there_" + theme)
		if v.current() != 9 {
			t.Errorf("Section 5 is at page %d", v.current()+1)
		}
		w.press("Back to page 1")
		if v.current() != 0 || len(v.back) != 0 {
			t.Errorf("back at page %d", v.current()+1)
		}

		// With the keys: a part of the title, and the list opens at the chapter
		// that is seen.
		w.key(app.KeyEvent{Rune: 'c'})
		w.write("tion 14")
		w.save("chapters_typed_" + theme)
		w.key(app.KeyEvent{Key: app.KeyEnter})
		if v.current() != 27 {
			t.Errorf("Section 14 is at page %d", v.current()+1)
		}
		v.leap(30, 200)
		w.settle()
		if p := &v.pages[30]; abs(v.y-(p.top+p.strip()+200*v.last-gap/2)) > 1 {
			t.Errorf("Part 2 at %v", v.y)
		}
		if now := v.chapterNow(); v.chapters[now].Title != "Part 2" {
			t.Errorf("at Part 2 the list opens at %q", v.chapters[now].Title)
		}
		w.press("Chapters")
		w.settle()
		w.shows("Part 2") // out of sight in a list that opens at its top
		w.save("chapters_end_" + theme)
		w.key(app.KeyEvent{Key: app.KeyUp})
		w.key(app.KeyEvent{Key: app.KeyEnter})
		w.settle()
		if v.current() != 29 { // Section 15
			t.Errorf("the row above is at page %d", v.current()+1)
		}
	}
	// A file that lists none has no button, and C does nothing.
	w := open(t, "dark", sheets(numbered(3)...))
	w.lacks("Chapters")
	w.key(app.KeyEvent{Rune: 'c'})
	w.lacks("Go to a chapter")
}
