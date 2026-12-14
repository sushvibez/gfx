package gml

import (
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/sushvibez/gfx/ui"
)

// repeaterPage is a page with n rows, each a delegate instance with state.
func repeaterPage(t testing.TB, n int) (*Document, *ui.UI, *listModel) {
	t.Helper()
	d, err := LoadString(fmt.Sprintf(`
Item {
    width: 400; height: 500
    ListModel { id: m }
    Component.onCompleted: { for (var i = 0; i < %d; i++) m.append({ name: "n" + i }) }
    Column {
        Repeater {
            model: m
            delegate: Rectangle {
                id: row
                property bool open: false
                width: 300; height: 20
                Text { text: name }
            }
        }
    }
}`, n), NewEnv())
	if err != nil {
		t.Fatal(err)
	}
	u := ui.New(nil, nil, d.View())
	for i := 0; i < 4; i++ {
		u.Layout(400, 500)
	}
	m, _ := d.env.vars["m"].(*listModel)
	if m == nil || len(m.rows) != n {
		t.Fatal("the model is not filled")
	}
	return d, u, m
}

// TestClearIsOnePass: emptying a model costs in proportion to its rows, not
// to their square.
func TestClearIsOnePass(t *testing.T) {
	if testing.Short() || raceBuild {
		t.Skip("times a few thousand rows")
	}
	clearTime := func(n int) time.Duration {
		best := time.Hour
		for i := 0; i < 3; i++ {
			d, u, m := repeaterPage(t, n)
			if _, err := m.invoke("clear", nil, 0); err != nil {
				t.Fatal(err)
			}
			t0 := time.Now()
			u.Layout(400, 500)
			best = min(best, time.Since(t0))
			if d.doc.retiredRows != n {
				t.Fatalf("%d rows retired, want %d", d.doc.retiredRows, n)
			}
			for k := range d.doc.synthRefs {
				if _, rest, ok := cutRow(k); ok {
					t.Fatalf("%q of a removed row is still there", rest)
				}
			}
		}
		return best
	}
	few, many := clearTime(500), clearTime(4000)
	t.Logf("500 rows: %v, 4000 rows: %v", few, many)
	if many > 24*few+5*time.Millisecond {
		t.Errorf("clearing 4000 rows took %v, 500 took %v", many, few)
	}
}

func cutRow(key string) (row, rest string, ok bool) {
	for i := 0; i+1 < len(key); i++ {
		if key[i] == '#' && key[i+1] == 'u' {
			return key[:i], key[i:], true
		}
	}
	return "", "", false
}

// TestRowHitAllocs: entering a row whose declaration is cached and whose
// values are unchanged costs a few allocations, whatever roles it has.
func TestRowHitAllocs(t *testing.T) {
	if raceBuild {
		t.Skip("the race detector adds allocations of its own")
	}
	doc, env := newDocState(), NewEnv()
	n := mustParse(t, `Rectangle { id: row; property bool open: false; property real r: x * 2; Text { id: label; text: name } }`)
	for _, row := range []map[string]any{
		{"name": "a", "x": 1.5},
		{"name": "a", "x": 1.5, "b": 2.25, "c": 3.0, "d": "dd", "e": true, "f": 6.0, "o": map[string]any{"p": 1.0, "q": 2.0}},
	} {
		view := fmt.Sprintf("view%d", len(row))
		enter := func() { enterRowKeyed(view, n, env, doc, row, 3, 7)() }
		enter()
		if got := testing.AllocsPerRun(100, enter); got > 9 {
			t.Errorf("%d roles: %v allocations to enter the row again", len(row), got)
		}
	}
}

func mustParse(t *testing.T, src string) *node {
	t.Helper()
	n, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// TestRowHash: rows that differ hash differently, also where the same bits
// sit under other names or in another order, and the order a map is walked
// in does not matter.
func TestRowHash(t *testing.T) {
	type m = map[string]any
	rows := []m{
		nil, {}, {"a": 1.0}, {"a": 2.0}, {"b": 1.0}, {"a": 1}, {"a": "1"}, {"a": colorVal("1")}, {"a": true}, {"a": false}, {"a": nil},
		{"a": 1.0, "b": 2.0}, {"a": 2.0, "b": 1.0}, {"a": 1.0, "b": 1.0}, {"a": 2.0, "b": 2.0},
		{"a": []any{1.0, 2.0}}, {"a": []any{2.0, 1.0}}, {"a": []any{1.0}}, {"a": []any{}}, {"a": m{}},
		{"a": m{"a": 1.0, "b": 2.0}}, {"a": m{"a": 2.0, "b": 1.0}}, {"a": m{"a": m{"b": 1.0}}}, {"a": m{"b": m{"a": 1.0}}},
	}
	for x := 0.0; x < 40; x++ {
		for y := 0.0; y < 40; y++ {
			rows = append(rows, m{"x": x, "y": y, "w": 10.0}, m{"x": x, "y": y, "z": []any{x, y}})
		}
	}
	seen := map[uint64]string{}
	for _, r := range rows {
		for i := 0; i < 3; i++ {
			h, ok := rowHash(r, i)
			if !ok {
				t.Fatalf("%v cannot be hashed", r)
			}
			s := fmt.Sprintf("%d %#v", i, r)
			if old, dup := seen[h]; dup {
				t.Fatalf("%s and %s hash the same", old, s)
			}
			seen[h] = s
			for j := 0; j < 5; j++ {
				cp := m{}
				for k, v := range r {
					cp[k] = v
				}
				if r == nil {
					cp = nil
				}
				if h2, _ := rowHash(cp, i); h2 != h {
					t.Fatalf("%s: a copy hashes differently", s)
				}
			}
		}
	}
}

// TestSectionsHold: the kept plan is used exactly when planning again would
// give the same one.
func TestSectionsHold(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	random := func() modelRows {
		rows := make([]map[string]any, r.IntN(6))
		for i := range rows {
			rows[i] = map[string]any{"g": []any{"", "a", "b"}[r.IntN(3)]}
		}
		return modelRows{rows: rows}
	}
	same := 0
	for i := 0; i < 20000; i++ {
		a, b := random(), random()
		pa, pb := planSections(a, "g", 10, 20), planSections(b, "g", 10, 20)
		want := reflect.DeepEqual(pa, pb)
		if want {
			same++
		}
		if got := pa.holds(b, "g", 10, 20); got != want {
			t.Fatalf("rows %v after %v: holds = %v, want %v", b.rows, a.rows, got, want)
		}
	}
	if same == 0 {
		t.Fatal("no two were the same")
	}
	p := planSections(modelRows{rows: []map[string]any{{"g": "a"}}}, "g", 10, 20)
	if p.holds(modelRows{rows: []map[string]any{{"g": "a"}}}, "g", 11, 20) {
		t.Error("a new section height must plan again")
	}
}

// rowTexts are the row texts shown, top to bottom.
func rowTexts(d *Document) []string {
	var out []string
	type at struct {
		y float32
		s string
	}
	var all []at
	for p, r := range d.doc.lazyRows {
		if r.last < d.doc.frameNo-1 {
			continue
		}
		if ref := d.doc.synthRefs[p+"p:label"]; ref != nil {
			all = append(all, at{float32(r.idx), str(ref.get())})
		}
	}
	slices.SortFunc(all, func(a, b at) int { return int(a.y - b.y) })
	for _, a := range all {
		out = append(out, a.s)
	}
	return out
}

// TestArrayModelFollowsItsArray: rows made from a JS array only when shown
// are the array's of the last build — changed items, new ones, primitives.
func TestArrayModelFollowsItsArray(t *testing.T) {
	d, err := LoadString(`
Item {
    width: 400; height: 500
    property var arr: [{ name: "a", x: 1 }, { name: "b", x: 2 }]
    ListView {
        width: 300; height: 400; model: arr
        delegate: Rectangle {
            property string label: index + ":" + (typeof modelData === "object" ? name + "/" + model.x : modelData)
            width: 300; height: 20
        }
    }
}`, NewEnv())
	if err != nil {
		t.Fatal(err)
	}
	u := ui.New(nil, nil, d.View())
	check := func(want ...string) {
		t.Helper()
		for i := 0; i < 3; i++ {
			u.Layout(400, 500)
		}
		if got := rowTexts(d); !slices.Equal(got, want) {
			t.Errorf("rows %q, want %q", got, want)
		}
	}
	obj := func(name string, x float64) any { return map[string]any{"name": name, "x": x} }
	check("0:a/1", "1:b/2")
	d.SetProperty("arr", []any{obj("a", 2), obj("b", 1)})
	check("0:a/2", "1:b/1")
	d.SetProperty("arr", []any{obj("b", 1)})
	check("0:b/1")
	d.SetProperty("arr", []any{obj("b", 1), "plain", 7.0})
	check("0:b/1", "1:plain", "2:7")
}

// BenchmarkArrayModel rebuilds a list over a long JS array.
func BenchmarkArrayModel(b *testing.B) {
	d, err := LoadString(`
Item {
    width: 400; height: 500
    property real gap: 0
    property var arr: []
    Component.onCompleted: { var a = []; for (var i = 0; i < 10000; i++) a.push({ name: "n" + i, x: i, y: 2 * i }); arr = a }
    ListView {
        width: 300; height: 400; spacing: gap; model: arr
        delegate: Rectangle { width: 300; height: 20; Text { text: name } }
    }
}`, NewEnv())
	if err != nil {
		b.Fatal(err)
	}
	u := ui.New(nil, nil, d.View())
	for i := 0; i < 4; i++ {
		u.Layout(400, 500)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		d.SetProperty("gap", float64(i%10))
		u.Layout(400, 500)
	}
}
