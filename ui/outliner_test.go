package ui

import (
	"reflect"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/app"
)

// scene: camera, a "props" group (crate, barrel) expanded, a light, the
// light selected.
func outlineScene() *Outline {
	return &Outline{
		Roots: []*OutlineItem{
			{ID: "camera", Label: "Camera"},
			{ID: "props", Label: "Props", Children: []*OutlineItem{{ID: "crate", Label: "Crate"}, {ID: "barrel", Label: "Barrel"}}},
			{ID: "light", Label: "Light"},
		},
		Selected: "light",
		Expanded: map[string]bool{"props": true},
	}
}

// rowY is the centre of an item's row in the last layout.
func rowY(t *testing.T, u *UI, label string) float32 {
	t.Helper()
	for _, ob := range u.Objects() {
		if ob.Name == "outline-row" && (ob.Text == label || strings.HasSuffix(ob.Text, " "+label)) {
			return ob.Bounds.Y + ob.Bounds.H/2
		}
	}
	t.Fatalf("no row %q", label)
	return 0
}

func drag(u *UI, x, y0, y1 float32, cancel bool) {
	ev := func(k app.MouseKind, y float32) {
		u.Mouse([]app.MouseEvent{{Kind: k, X: x, Y: y, Button: 1}})
		u.Layout(300, 400)
	}
	ev(app.MouseDown, y0)
	ev(app.MouseMove, y0+10)
	ev(app.MouseMove, y1)
	if cancel {
		u.Mouse([]app.MouseEvent{{Kind: app.MouseCancel, Button: 1}})
		u.Layout(300, 400)
	}
	ev(app.MouseUp, y1)
}

// Dragging the light onto the props group moves it before the group;
// the selection and the group's expansion are kept.
func TestOutlinerDragKeepsSelectionAndExpansion(t *testing.T) {
	o := outlineScene()
	u := New(nil, nil, func() Element { return Outliner(o) })
	u.Layout(300, 400)
	drag(u, 60, rowY(t, u, "Light"), rowY(t, u, "Props"), false)
	want := []string{"camera", "light", "props", "props/crate", "props/barrel"}
	if got := o.Order(); !reflect.DeepEqual(got, want) {
		t.Fatalf("after the drag: %v, want %v", got, want)
	}
	if o.Selected != "light" || !o.Expanded["props"] {
		t.Fatalf("selection %q, props expanded %v", o.Selected, o.Expanded["props"])
	}
	// The rows show it: the light's row is selected and above the group,
	// whose children are still listed.
	if !(rowY(t, u, "Light") < rowY(t, u, "Props") && rowY(t, u, "Props") < rowY(t, u, "Crate")) {
		t.Fatal("the rows do not show the new order")
	}
	// Into a group: the camera dropped on the barrel joins the group.
	drag(u, 60, rowY(t, u, "Camera"), rowY(t, u, "Barrel"), false)
	want = []string{"light", "props", "props/crate", "props/camera", "props/barrel"}
	if got := o.Order(); !reflect.DeepEqual(got, want) {
		t.Fatalf("into the group: %v, want %v", got, want)
	}
	// A group dropped on its own child is refused.
	before := o.Order()
	drag(u, 60, rowY(t, u, "Props"), rowY(t, u, "Crate"), false)
	if got := o.Order(); !reflect.DeepEqual(got, before) {
		t.Fatalf("a group dropped into itself moved: %v", got)
	}
	// A plain click still selects.
	u.Mouse([]app.MouseEvent{{Kind: app.MouseDown, X: 60, Y: rowY(t, u, "Crate"), Button: 1}, {Kind: app.MouseUp, X: 60, Y: rowY(t, u, "Crate"), Button: 1}})
	u.Layout(300, 400)
	if o.Selected != "crate" {
		t.Fatalf("click selected %q", o.Selected)
	}
}

// A cancelled drag, or one released away from every row, changes
// nothing.
func TestOutlinerCancelledDragHasNoEffect(t *testing.T) {
	o := outlineScene()
	moves := 0
	o.OnMove = func(string, string, int) { moves++ }
	u := New(nil, nil, func() Element { return Outliner(o) })
	u.Layout(300, 400)
	before := o.Order()
	drag(u, 60, rowY(t, u, "Light"), rowY(t, u, "Camera"), true)
	drag(u, 60, rowY(t, u, "Light"), 390, false) // below the rows
	if got := o.Order(); !reflect.DeepEqual(got, before) || moves != 0 || o.Selected != "light" {
		t.Fatalf("cancelled drags: %v (moves %d, selected %q), want %v", got, moves, o.Selected, before)
	}
}

// The keyboard reaches the same model order as the drag: Alt+Up twice
// on the light equals dropping it on the camera.
func TestOutlinerKeyboardMoveMatchesDrag(t *testing.T) {
	byDrag := outlineScene()
	u := New(nil, nil, func() Element { return Outliner(byDrag) })
	u.Layout(300, 400)
	drag(u, 60, rowY(t, u, "Light"), rowY(t, u, "Camera"), false)

	byKey := outlineScene()
	k := New(nil, nil, func() Element { return Outliner(byKey) })
	k.Layout(300, 400)
	k.Key(app.KeyEvent{Down: true, Key: app.KeyTab})
	k.Layout(300, 400)
	for i := 0; i < 2; i++ {
		k.Key(app.KeyEvent{Down: true, Alt: true, Key: app.KeyUp})
		k.Layout(300, 400)
	}
	if !reflect.DeepEqual(byKey.Order(), byDrag.Order()) {
		t.Fatalf("keyboard %v, drag %v", byKey.Order(), byDrag.Order())
	}
	if byKey.Selected != "light" || !byKey.Expanded["props"] {
		t.Fatal("the keyboard move lost the selection or the expansion")
	}
	// At the top it stays; Alt+Down walks back.
	k.Key(app.KeyEvent{Down: true, Alt: true, Key: app.KeyUp})
	k.Key(app.KeyEvent{Down: true, Alt: true, Key: app.KeyDown})
	k.Key(app.KeyEvent{Down: true, Alt: true, Key: app.KeyDown})
	if got := byKey.Order(); !reflect.DeepEqual(got, outlineScene().Order()) {
		t.Fatalf("back down: %v", got)
	}
	// Up/Down select by visible row; Left collapses, which keeps the
	// children in the model.
	k.Key(app.KeyEvent{Down: true, Key: app.KeyUp})
	k.Key(app.KeyEvent{Down: true, Key: app.KeyUp})
	k.Key(app.KeyEvent{Down: true, Key: app.KeyUp})
	if byKey.Selected != "props" {
		t.Fatalf("Up x3 from the light selects %q, want props", byKey.Selected)
	}
	k.Key(app.KeyEvent{Down: true, Key: app.KeyLeft})
	if byKey.Expanded["props"] || len(byKey.Order()) != 5 {
		t.Fatal("Left did not collapse, or lost children")
	}
	if err := byKey.Move("props", "crate", 0); err == nil {
		t.Fatal("an item moved under its own child")
	}
}
