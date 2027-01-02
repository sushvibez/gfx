//go:build linux || windows

package workbench

import (
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// TestBadge: a badge is an icon by its name, and a chosen line of a menu keeps it.
func TestBadge(t *testing.T) {
	if RegisterBadge("test-badge", "", ui.RGB(0)) == nil || RegisterBadge("test-badge", "Four", ui.RGB(0)) == nil || HasIcon("test-badge") {
		t.Error("a badge without letters, or with too many")
	}
	if err := RegisterBadge("test-badge", "Ab", ui.RGB(0x6a4fb0)); err != nil || !HasIcon("test-badge") {
		t.Fatal(err)
	}
	defer delete(badges, "test-badge")
	w := open(t, Options{Project: t.TempDir()})
	ran := false
	w.s.OpenMenu(300, 300, []MenuItem{{Label: "One", Icon: "test-badge", Checked: true, Run: func() { ran = true }}, {Label: "Two", Icon: "file", Run: func() {}}})
	w.frame()
	if !w.named("Ab") && !(&w.s.menu.items[0]).keepsIcon() {
		t.Error("the chosen one lost its badge")
	}
	w.press("One")
	if !ran {
		t.Error("the line does nothing")
	}
}
