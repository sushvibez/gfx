package gml

import (
	"testing"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/ui"
)

// TestComboBoxFollowsItsRow: a box whose index comes from its row's data
// shows the data it has now, when the rows move or change under it.
func TestComboBoxFollowsItsRow(t *testing.T) {
	src := `
import QtQuick 2.15
import QtQuick.Controls 2.15
Column {
    width: 400; height: 300
    Repeater { model: rows
        Item { width: 300; height: 34
            property var row: modelData
            ComboBox { id: box; model: row.labels; currentIndex: row.at
                onActivated: { picked(index); if (refuse) box.currentIndex = row.at } }
            Switch { x: 200; checked: row.at === 2 } } }
}`
	row := func(at int) any {
		return map[string]any{"labels": []any{"red", "green", "blue"}, "at": at}
	}
	env := NewEnv()
	picks := 0
	env.Set("picked", func(i float64) { picks++ })
	env.Set("refuse", false)
	env.Set("rows", []any{row(0), row(2)})
	d, err := LoadString(src, env)
	if err != nil {
		t.Fatal(err)
	}
	u := ui.New(nil, nil, d.View())
	shown := func() (out []string) {
		u.Layout(400, 300)
		u.Layout(400, 300)
		var walk func(n *ui.AccessNode)
		walk = func(n *ui.AccessNode) {
			if n.Role == ui.RoleComboBox {
				out = append(out, n.Value)
			}
			if n.Role == ui.RoleSwitch && n.Checked == 1 {
				out = append(out, "on")
			}
			for _, c := range n.Children {
				walk(c)
			}
		}
		walk(u.AccessTree())
		return
	}
	check := func(want ...string) {
		t.Helper()
		got := shown()
		if len(got) != len(want) {
			t.Fatalf("shown %q, want %q", got, want)
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("shown %q, want %q", got, want)
			}
		}
	}
	check("red", "blue", "on")
	env.Set("rows", []any{row(1), row(0), row(2)})
	check("green", "red", "blue", "on")
	env.Set("rows", []any{row(-1), row(1)})
	check("", "green")

	// What the user picks stays, until the data says something else; a handler
	// that refuses the pick puts it back.
	pick := func(y float32) {
		for _, at := range []float32{y + 16, y + 36 + 2 + 14} { // open, the first item
			u.Mouse([]app.MouseEvent{{Kind: app.MouseMove, X: 40, Y: at}, {Kind: app.MouseDown, X: 40, Y: at, Button: 1},
				{Kind: app.MouseUp, X: 40, Y: at, Button: 1}})
			u.Layout(400, 300)
		}
	}
	pick(34)
	check("", "red")
	env.Set("rows", []any{row(-1), row(1)})
	check("", "red")
	env.Set("rows", []any{row(-1), row(2)})
	check("", "blue", "on")
	env.Set("refuse", true)
	pick(34)
	check("", "blue", "on")
	if picks != 2 {
		t.Errorf("%d picks, want 2", picks)
	}
}
