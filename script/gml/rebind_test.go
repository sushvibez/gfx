package gml

import (
	"testing"

	"github.com/sushvibez/gfx/ui"
)

const rebindPage = `
Item {
    id: root
    width: 400; height: 300
    property real side: 100
    property bool wide: false
    function again() { wide = Qt.binding(function() { return side > 250 }) }
    Item {
        id: outer
        width: root.side; height: 50
        property real half: width / 2
        Item {
            width: 30; height: 20
            property real mine: width + height
            Item {
                property real doubled: outer.half * 2
            }
        }
    }
    MouseArea { x: 300; width: 50; height: 50; onClicked: root.wide = true }
    MouseArea { x: 350; width: 50; height: 50; onClicked: root.again() }
}`

// TestIdleViewVisitsOnlyBindings: handing back the tree of a page nothing
// changed on allocates nothing, however many items it has.
func TestIdleViewVisitsOnlyBindings(t *testing.T) {
	if raceBuild {
		t.Skip("the race detector adds allocations of its own")
	}
	d, err := LoadString(rebindPage, NewEnv())
	if err != nil {
		t.Fatal(err)
	}
	view := d.View()
	u := ui.New(nil, nil, view)
	for i := 0; i < 5; i++ {
		u.Layout(400, 300)
	}
	builds := d.doc.builds
	got := testing.AllocsPerRun(100, func() { view() })
	if d.doc.builds != builds {
		t.Fatal("the page was built again")
	}
	if got > 2 {
		t.Errorf("%v allocations to hand back an unchanged tree", got)
	}
}

// TestBindingsFollow: bindings on items at any depth follow what they read:
// their own item's size, another binding, a Qt.binding put in place of an
// assignment.
func TestBindingsFollow(t *testing.T) {
	d, err := LoadString(rebindPage, NewEnv())
	if err != nil {
		t.Fatal(err)
	}
	u := ui.New(nil, nil, d.View())
	check := func(side, mine float64, wide bool) {
		t.Helper()
		for i := 0; i < 6; i++ {
			u.Layout(400, 300)
		}
		for name, want := range map[string]any{"half": side / 2, "doubled": side, "mine": mine, "wide": wide} {
			if got := d.Property(name); !sameValue(got, want) {
				t.Errorf("%s = %v, want %v", name, got, want)
			}
		}
	}
	check(100, 50, false)
	d.SetProperty("side", 200.0)
	check(200, 50, false)
	u.Click(310, 10)
	check(200, 50, true)
	u.Click(360, 10)
	check(200, 50, false)
	d.SetProperty("side", 260.0)
	check(260, 50, true)
}
