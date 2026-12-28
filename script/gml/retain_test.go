package gml

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// TestBuildsAreNotKept: what a page was built of before is let go when it is
// built again. A component's instance is made anew each time, and a list of
// all instances once grew by 80 a frame, with everything in them.
func TestBuildsAreNotKept(t *testing.T) {
	dir := t.TempDir()
	chip := `
import QtQuick
Rectangle {
    property string label: ""
    property color tint: "red"
    width: 80; height: 20
    Text { text: label; color: tint }
    Rectangle { // its handler holds the chip, which has properties
        width: parent.width / 2; height: 10
        MouseArea { hoverEnabled: true; anchors.fill: parent; onEntered: parent.parent.label = "in"; onClicked: parent.width = 5 }
    }
    MouseArea { hoverEnabled: true; anchors.fill: parent; onEntered: parent.label = "in" }
    HoverHandler { onHoveredChanged: parent.label = "over" }
}`
	page := "Column {\n    width: 200; height: 400\n" + strings.Repeat("    Chip { label: \"n \" + count; width: 40 + count % 40 }\n", 20) + "}"
	for name, text := range map[string]string{"Chip.gml": chip, "page.gml": page} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	env := NewEnv()
	env.Set("count", 0.0)
	d, err := Load(filepath.Join(dir, "page.gml"), env)
	if err != nil {
		t.Fatal(err)
	}
	u := ui.New(nil, nil, d.View())
	n := 0
	builds := func(k int) uint64 {
		for range k {
			n++
			env.Set("count", float64(n))
			u.Layout(200, 400)
		}
		runtime.GC()
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return m.HeapAlloc
	}
	first := builds(200)
	last := builds(1000)
	runtime.KeepAlive(u)
	grown := int64(last) - int64(first)
	t.Logf("%d KB after 200 builds, %+d KB after 1000 more", first>>10, grown>>10)
	if grown > 1<<20 {
		t.Errorf("1000 builds left %d KB", grown>>10)
	}
}
