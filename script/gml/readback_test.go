package gml

import (
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// TestListViewContentReadback (roadmap UI-33): a ListView's id reads its
// own scroll state like a Flickable's — contentY, contentHeight, atYEnd —
// and a binding on them follows the list as it scrolls.
func TestListViewContentReadback(t *testing.T) {
	src := `
import QtQuick
Rectangle {
    width: 300; height: 300
    ListView {
        id: list
        width: 200; height: 150
        model: 100
        delegate: Rectangle { width: 200; height: 30; color: "#333" }
    }
    Text {
        objectName: "summary"
        y: 200
        text: "top=" + Math.floor(list.contentY / 30) + " h=" + list.contentHeight + " end=" + list.atYEnd
    }
}`
	d, err := LoadString(src, NewEnv())
	if err != nil {
		t.Fatal(err)
	}
	u := ui.New(nil, nil, d.View())
	summary := func() string {
		u.Layout(300, 300)
		u.Layout(300, 300) // geometry read back settles a frame later
		for _, o := range u.Objects() {
			if o.Name == "summary" {
				return o.Text
			}
		}
		return "(none)"
	}
	if got := summary(); got != "top=0 h=3000 end=false" {
		t.Fatalf("initial summary %q", got)
	}
	st := d.doc.lists["list"]
	if st == nil {
		t.Fatal("no list state for the id")
	}
	st.SetOffset(210)
	if got := summary(); got != "top=7 h=3000 end=false" {
		t.Errorf("after scrolling 210 px: %q", got)
	}
	st.SetOffset(st.MaxY())
	if got := summary(); got != "top=95 h=3000 end=true" {
		t.Errorf("at the end: %q", got)
	}
}

// TestTextAreaLineCount: a TextArea's lineCount counts its lines, wrapped
// ones included, and follows edits.
func TestTextAreaLineCount(t *testing.T) {
	src := `
import QtQuick
import QtQuick.Controls
Rectangle {
    width: 300; height: 300
    TextArea { id: area; width: 200; height: 100 }
    Text { objectName: "summary"; y: 200; text: "lines=" + area.lineCount }
}`
	d, err := LoadString(src, NewEnv())
	if err != nil {
		t.Fatal(err)
	}
	u := ui.New(nil, nil, d.View())
	summary := func() string {
		u.Layout(300, 300)
		u.Layout(300, 300)
		for _, o := range u.Objects() {
			if o.Name == "summary" {
				return o.Text
			}
		}
		return "(none)"
	}
	if got := summary(); got != "lines=1" {
		t.Fatalf("empty: %q", got)
	}
	in := d.doc.inputs["area"]
	if in == nil {
		t.Fatal("no input state for the id")
	}
	in.SetText("one\ntwo\nthree")
	if got := summary(); got != "lines=3" {
		t.Errorf("three lines: %q", got)
	}
}
