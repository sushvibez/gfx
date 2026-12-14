package gml

import (
	"fmt"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/ui"
)

// setIdleRows makes a document keep n scrolled-out rows for this test.
func setIdleRows(t testing.TB, n int) {
	old := idleRows
	idleRows = n
	t.Cleanup(func() { idleRows = old })
}

type listPage struct {
	d *Document
	u *ui.UI
	s *ui.ListState
}

func loadListPage(t testing.TB, src string) listPage {
	t.Helper()
	d, err := LoadString(src, NewEnv())
	if err != nil {
		t.Fatal(err)
	}
	p := listPage{d: d, u: ui.New(nil, nil, d.View())}
	p.frames(3)
	for k, s := range d.doc.lists {
		if strings.Contains(k, "list") {
			p.s = s
		}
	}
	if p.s == nil {
		t.Fatal("no list")
	}
	return p
}

func (p listPage) frames(n int) {
	for i := 0; i < n; i++ {
		p.u.Layout(400, 500)
	}
}

// scroll goes to row in steps of a screen, as a wheel would.
func (p listPage) scroll(to int) {
	at := int(p.s.Offset() / 20)
	for at != to {
		at += max(min(to-at, 15), -15)
		p.s.SetOffset(float32(at * 20))
		p.frames(1)
	}
	p.frames(3)
}

// kept counts what the document holds for rows.
func (p listPage) kept() map[string]int {
	doc := p.d.doc
	n := map[string]int{
		"keys": len(doc.keyIDs), "refs": len(doc.synthRefs), "declarations": len(doc.rowDecls),
		"tokens": len(doc.propTok), "focus": len(doc.focusRefs), "prefixes": len(doc.hereIDs),
		"pointers": len(doc.pointerSeen),
	}
	for _, pg := range doc.keyStrs.pages {
		if pg != nil {
			n["pages"]++
		}
	}
	for _, e := range doc.subtrees.all() {
		if e != nil {
			n["subtrees"]++
		}
	}
	return n
}

const longList = `
Item {
    width: 400; height: 500
    ListView {
        id: list
        width: 300; height: 400; model: %d
        delegate: Rectangle {
            id: row
            property bool open: false
            property string label: "row " + index + (open ? " open" : "")
            width: 300; height: 20
            color: mouse.containsMouse ? "red" : "blue"
            Text { text: row.label; width: row.width - 20 }
            MouseArea { id: mouse; anchors.fill: parent; onClicked: row.open = !row.open }
        }
    }
}`

// TestScrolledRowsAreDropped: a list holds as much after a long way as after
// a short one, and a row that was changed is as it was left.
func TestScrolledRowsAreDropped(t *testing.T) {
	setIdleRows(t, 32)
	p := loadListPage(t, fmt.Sprintf(longList, 20000))
	if !p.u.Click(50, 5*20+10) {
		t.Fatal("the click on row 5 hit nothing")
	}
	p.frames(2)
	if !hasLabel(p.d, "row 5 open") {
		t.Fatal("the click did not open row 5")
	}
	p.scroll(500)
	early := p.kept()
	p.scroll(6000)
	late := p.kept()
	for k, n := range late {
		if n > early[k]*3/2+20 {
			t.Errorf("%s: %d after 500 rows, %d after 6000", k, early[k], n)
		}
	}
	if !hasLabel(p.d, "row 6003") {
		t.Error("row 6003 is not shown where it should be")
	}
	p.scroll(0)
	if !hasLabel(p.d, "row 5 open") {
		t.Error("row 5 forgot it was opened")
	}
	if !hasLabel(p.d, "row 6") || hasLabel(p.d, "row 6 open") {
		t.Error("row 6 is not as it was")
	}
	// The returned rows are live: they take clicks and follow them.
	p.u.Click(50, 6*20+10)
	p.u.Click(50, 5*20+10)
	p.frames(2)
	if !hasLabel(p.d, "row 6 open") || hasLabel(p.d, "row 5 open") {
		t.Error("the rows that came back do not answer a click")
	}
}

// hasLabel: a row whose label property is s is being shown.
func hasLabel(d *Document, s string) bool {
	for prefix, r := range d.doc.lazyRows {
		if r.last < d.doc.frameNo-1 {
			continue
		}
		if ref := d.doc.synthRefs[prefix+"p:label"]; ref != nil && str(ref.get()) == s {
			return true
		}
	}
	return false
}

// TestRemovedRowsAreDropped: a model that takes rows in at one end and
// loses them at the other holds no more after many than after a few.
func TestRemovedRowsAreDropped(t *testing.T) {
	setIdleRows(t, 32)
	p := loadListPage(t, `
Item {
    width: 400; height: 500
    property int next: 10
    ListModel { id: m }
    function turn() { m.append({ name: "n" + next }); next = next + 1; if (m.count > 10) m.remove(0) }
    MouseArea { x: 320; y: 0; width: 50; height: 50; onClicked: turn() }
    ListView {
        id: list
        width: 300; height: 400; model: m
        delegate: Rectangle {
            id: row
            property string label: name
            width: 300; height: 20
            TextField { id: field; text: row.label; width: 200 }
            MouseArea { id: mouse; anchors.fill: parent }
        }
    }
}`)
	turn := func(n int) {
		for i := 0; i < n; i++ {
			if !p.u.Click(330, 20) {
				t.Fatal("the click hit nothing")
			}
			p.frames(1)
		}
	}
	turn(200)
	early, inputs := p.kept(), len(p.d.doc.inputs)
	turn(1500)
	for k, n := range p.kept() {
		if n > early[k]*3/2+20 {
			t.Errorf("%s: %d after 200 rows, %d after 1700", k, early[k], n)
		}
	}
	if n := len(p.d.doc.inputs); n > inputs*3/2+20 {
		t.Errorf("text fields: %d after 200 rows, %d after 1700", inputs, n)
	}
	if !hasLabel(p.d, "n1709") || hasLabel(p.d, "n1699") {
		t.Error("the rows shown are not the model's last ten")
	}
}

// TestDroppedKeyIsNotReused: an id whose key is dropped names nothing from
// then on, and its page goes once every key on it has.
func TestDroppedKeyIsNotReused(t *testing.T) {
	doc := newDocState()
	old := doc.intern("v#1/a")
	doc.elemObjs.set(old, &elemObject{})
	for i := 0; i < 600; i++ {
		doc.intern(fmt.Sprintf("v#1/x%d", i))
	}
	kept := doc.intern("w")
	doc.dropKeys(map[string]bool{"v#1/": true})
	if doc.keyStr(old) != "" || doc.elemObjs.get(old) != nil {
		t.Error("the dropped key still names something")
	}
	if doc.keyStr(kept) != "w" || doc.intern("w") != kept {
		t.Error("a key outside the rows went too")
	}
	if again := doc.intern("v#1/a"); again <= kept {
		t.Errorf("the key came back as id %d, an old one", again)
	}
	if doc.keyStrs.pages[0] != nil {
		t.Error("a page with no key left on it was kept")
	}
}

func BenchmarkListScroll(b *testing.B) {
	p := loadListPage(b, fmt.Sprintf(longList, 100000))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		p.s.SetOffset(float32(i * 15 * 20 % 1990000))
		p.frames(1)
	}
}
