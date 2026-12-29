package dock

import (
	"encoding/json"
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var area = Rect{40, 42, 1357, 779}

func sample() *Layout {
	l := New()
	l.AddTool("files", Left, true)
	l.AddTool("model", Left, false)
	l.AddTool("console", Right, true)
	l.AddTool("git", Bottom, false)
	return l
}

// check fails when a layout breaks a rule every operation keeps.
func check(t *testing.T, l *Layout) {
	t.Helper()
	seen := map[string]bool{}
	ids := map[int]bool{}
	groups := l.Groups()
	for _, g := range groups {
		if len(g.Tabs) == 0 && len(groups) > 1 {
			t.Fatalf("empty group %d beside others", g.ID)
		}
		if len(g.Tabs) > 0 && !slices.Contains(g.Tabs, g.Active) {
			t.Fatalf("group %d: active %q is not among %v", g.ID, g.Active, g.Tabs)
		}
		if ids[g.ID] {
			t.Fatalf("group id %d twice", g.ID)
		}
		ids[g.ID] = true
		for _, id := range g.Tabs {
			if seen[id] {
				t.Fatalf("%q is a tab twice", id)
			}
			seen[id] = true
		}
	}
	if l.GroupByID(l.Group) == nil {
		t.Fatalf("current group %d does not exist", l.Group)
	}
	for s, id := range l.Open {
		if seen[id] {
			t.Fatalf("%q is open at %s and a tab", id, s)
		}
		if l.HomeOf(id) != s {
			t.Fatalf("%q is open at %s but belongs at %q", id, s, l.HomeOf(id))
		}
	}
	tools := map[string]bool{}
	for _, x := range l.Tools {
		if tools[x.ID] {
			t.Fatalf("%q is on a rail twice", x.ID)
		}
		tools[x.ID] = true
	}
}

func TestShowHideMove(t *testing.T) {
	l := sample()
	if l.PlaceOf("files") != Left || l.PlaceOf("console") != Right || l.PlaceOf("git") != "" {
		t.Fatalf("first layout: %v", l.Open)
	}
	l.Show("model") // takes the side from files
	if l.PlaceOf("model") != Left || l.PlaceOf("files") != "" {
		t.Fatalf("after Show: %v", l.Open)
	}
	l.MoveTool("console", Bottom, 0)
	if got := l.ToolsAt(Bottom); !slices.Equal(got, []string{"console", "git"}) || l.PlaceOf("console") != Bottom {
		t.Fatalf("moved to the bottom: %v, %v", got, l.Open)
	}
	l.MoveToMain("console", 0, -1)
	if l.PlaceOf("console") != Main || l.HomeOf("console") != Bottom {
		t.Fatal("as a tab the console keeps its place on the rail")
	}
	l.CloseTab("console")
	if l.PlaceOf("console") != "" {
		t.Fatal("closing the tab hides it")
	}
	l.Show("console")
	if l.PlaceOf("console") != Bottom {
		t.Fatal("it opens again at its side")
	}
	check(t, l)
}

func TestRailOrder(t *testing.T) {
	l := New()
	for _, id := range []string{"a", "b", "c"} {
		l.AddTool(id, Left, false)
	}
	l.AddTool("r", Right, false)
	for _, x := range []struct {
		id    string
		index int
		want  string
	}{
		{"a", 3, "bca"}, // dropped after the last icon
		{"a", 0, "abc"},
		{"b", 1, "abc"}, // on itself
		{"b", 2, "abc"}, // just after itself
		{"r", 1, "arbc"},
	} {
		l.MoveTool(x.id, Left, x.index)
		if got := strings.Join(l.ToolsAt(Left), ""); got != x.want {
			t.Fatalf("%s to %d: %s, want %s", x.id, x.index, got, x.want)
		}
	}
}

func TestHideTools(t *testing.T) {
	l := sample()
	l.HideTools()
	if len(l.Open) != 0 {
		t.Fatal("not hidden")
	}
	l.HideTools()
	if l.PlaceOf("files") != Left || l.PlaceOf("console") != Right {
		t.Fatalf("not brought back: %v", l.Open)
	}
}

func TestRename(t *testing.T) {
	l := sample()
	for _, id := range []string{"a", "b", "c", "x"} {
		l.Show(id)
	}
	l.Split("x", 1, EdgeRight)
	l.MoveToMain("b", 1, 1) // it shows
	l.Rename("b", "sub/b")
	if g := l.GroupOf("sub/b"); g == nil || strings.Join(g.Tabs, " ") != "a sub/b c" || g.Active != "sub/b" || l.GroupOf("b") != nil {
		t.Fatalf("%+v", g)
	}
	check(t, l)

	// One of that name leaves, with its group.
	l.Rename("a", "x")
	if len(l.Groups()) != 1 || strings.Join(l.Current().Tabs, " ") != "x sub/b c" {
		t.Fatalf("%+v", l.Current())
	}
	check(t, l)

	// At a side, open and hidden together with the others.
	l.MoveTool("c", Left, 0)
	l.Show("c")
	l.Rename("c", "d")
	if l.Open[Left] != "d" || l.HomeOf("d") != Left || l.HomeOf("c") != "" {
		t.Fatalf("%v %v", l.Open, l.Tools)
	}
	l.HideTools()
	l.Rename("d", "e")
	l.HideTools()
	if l.Open[Left] != "e" {
		t.Fatalf("%v", l.Open)
	}
	check(t, l)
	l.Rename("nobody", "f")
	l.Rename("e", "e")
	check(t, l)
}

func TestTabsAndSplits(t *testing.T) {
	l := New()
	for _, id := range []string{"a", "b", "c"} {
		l.Show(id)
	}
	tabs := func(id string) string { return strings.Join(l.GroupOf(id).Tabs, "") }
	l.MoveToMain("a", 1, 3)
	if tabs("a") != "bca" {
		t.Fatalf("reordered: %s", tabs("a"))
	}
	l.MoveToMain("a", 1, 0)
	if tabs("a") != "abc" {
		t.Fatalf("back: %s", tabs("a"))
	}
	if !l.Split("c", 1, EdgeRight) || len(l.Groups()) != 2 || !l.Main.Row || l.Main.B.Active != "c" {
		t.Fatal("split right")
	}
	check(t, l)
	if l.Split("c", l.GroupOf("c").ID, EdgeLeft) {
		t.Fatal("a group's only tab has nothing to split from")
	}
	l.Split("b", l.GroupOf("c").ID, EdgeTop)
	if l.Main.B.Leaf() || l.Main.B.Row || l.Main.B.A.Active != "b" {
		t.Fatal("split of a split")
	}
	check(t, l)
	l.CloseTab("c")
	l.CloseTab("a")
	if len(l.Groups()) != 1 || tabs("b") != "b" {
		t.Fatal("empty groups close up")
	}
	l.CloseTab("b")
	if len(l.Groups()) != 1 || l.Current() == nil {
		t.Fatal("the last group stays")
	}
	check(t, l)
}

func TestNextTabSkipsUnknown(t *testing.T) {
	l := New()
	for _, id := range []string{"a", "gone", "b"} {
		l.Show(id)
	}
	known := func(id string) bool { return id != "gone" }
	if got := l.NextTab(1, known); got != "a" {
		t.Fatalf("wrapped to %q", got)
	}
	if got := l.NextTab(1, known); got != "b" {
		t.Fatalf("then %q", got)
	}
	if got := l.NextTab(-1, known); got != "a" {
		t.Fatalf("back to %q", got)
	}
}

// inside checks that the boxes tile the area: within it and not over each
// other.
func inside(t *testing.T, a Arrangement) {
	t.Helper()
	var rs []Rect
	for _, p := range a.Panels {
		rs = append(rs, p.Rect)
	}
	for _, g := range a.Groups {
		rs = append(rs, g.Rect)
	}
	const e = 0.01
	for i, r := range rs {
		if r.W < 0 || r.H < 0 || r.X < a.Area.X-e || r.Y < a.Area.Y-e ||
			r.X+r.W > a.Area.X+a.Area.W+e || r.Y+r.H > a.Area.Y+a.Area.H+e {
			t.Fatalf("box %v leaves the area %v", r, a.Area)
		}
		for _, q := range rs[:i] {
			if r.X < q.X+q.W-e && q.X < r.X+r.W-e && r.Y < q.Y+q.H-e && q.Y < r.Y+r.H-e {
				t.Fatalf("boxes %v and %v overlap", r, q)
			}
		}
	}
}

func TestArrange(t *testing.T) {
	l := sample()
	l.Show("doc")
	a := l.Arrange(area, nil, "")
	inside(t, a)
	if len(a.Panels) != 2 || len(a.Groups) != 1 {
		t.Fatalf("%d panels, %d groups", len(a.Panels), len(a.Groups))
	}
	if g := a.Groups[0].Rect; g.X != 40+320+Gap || g.W != 1357-320-440-2*Gap {
		t.Fatalf("main area %v", g)
	}
	// A pane nobody provides takes no room, and keeps its place.
	b := l.Arrange(area, func(id string) bool { return id != "console" && id != "doc" }, "")
	if len(b.Panels) != 1 || len(b.Groups) != 1 || b.Groups[0].Tabs != nil {
		t.Fatalf("with unknown panes: %+v", b)
	}
	if l.PlaceOf("console") != Right || l.PlaceOf("doc") != Main {
		t.Fatal("arranging changed the layout")
	}
}

func TestArrangeSmall(t *testing.T) {
	l := sample()
	l.Show("git")
	for w := float32(1); w < 1500; w += 37 {
		for h := float32(1); h < 900; h += 41 {
			for _, focus := range []string{"", "files", "console", "git"} {
				a := l.Arrange(Rect{40, 42, w, h}, nil, focus)
				inside(t, a)
				if len(a.Panels)+len(a.Groups) == 0 {
					t.Fatalf("%vx%v: nothing to see", w, h)
				}
				shown := focus == ""
				for _, p := range a.Panels {
					shown = shown || p.ID == focus
				}
				if !shown {
					t.Fatalf("%vx%v: the focused %s is not shown", w, h, focus)
				}
			}
		}
	}
}

func TestResize(t *testing.T) {
	l := sample()
	l.Show("git")
	l.Show("a")
	l.Show("b")
	l.Split("b", l.Group, EdgeRight)
	find := func(a Arrangement, k Slot) Splitter {
		for _, s := range a.Splitters {
			if s.Kind == k {
				return s
			}
		}
		t.Fatalf("no splitter %s", k)
		return Splitter{}
	}
	before := l.Arrange(area, nil, "")
	l.Resize(find(before, Left), area, 50, 0)
	l.Resize(find(before, Right), area, 40, 0)
	l.Resize(find(before, Bottom), area, 0, -30)
	l.Resize(find(before, Main), area, 20, 0)
	if l.LeftW != 370 || l.RightW != 400 || l.BottomH != 290 {
		t.Fatalf("sizes %v %v %v", l.LeftW, l.RightW, l.BottomH)
	}
	if l.Main.Ratio <= 0.5 {
		t.Fatalf("ratio %v", l.Main.Ratio)
	}
	l.Resize(find(before, Left), area, -9999, 0)
	if l.LeftW != minSide {
		t.Fatalf("below the minimum: %v", l.LeftW)
	}
	l.Resize(find(before, Left), area, 9999, 0)
	inside(t, l.Arrange(area, nil, ""))
}

func TestDropAt(t *testing.T) {
	l := sample()
	for _, id := range []string{"a", "hidden", "b"} {
		l.Show(id)
	}
	known := func(id string) bool { return id != "hidden" }
	a := l.Arrange(area, known, "")
	g := a.Groups[0].Rect
	rails := []Rail{{Slot: Left, Area: Rect{0, 42, 40, 400}, Icons: []Rect{{5, 46, 30, 30}, {5, 86, 30, 30}}},
		{Slot: Bottom, Area: Rect{0, 442, 40, 400}}}
	tabs := map[int][]Rect{1: {{g.X + 6, g.Y + 7, 100, 27}, {g.X + 110, g.Y + 7, 100, 27}}}
	for _, c := range []struct {
		name string
		x, y float32
		want Target
	}{
		{"above the first icon", 20, 50, Target{Slot: Left, Index: 0}},
		{"between icons", 20, 80, Target{Slot: Left, Index: 1}},
		{"below the icons", 20, 300, Target{Slot: Left, Index: 2}},
		{"empty rail", 20, 700, Target{Slot: Bottom, Index: 0}},
		{"open panel", 100, 300, Target{Slot: Left, Index: -1}},
		{"bottom edge of the window", g.X + g.W/2, area.Y + area.H - 5, Target{Slot: Bottom, Index: -1}},
		{"before the first tab", g.X + 20, g.Y + 20, Target{Slot: Main, Group: 1, Index: 0}},
		{"before the second tab", g.X + 90, g.Y + 20, Target{Slot: Main, Group: 1, Index: 2}}, // "hidden" is between
		{"after the tabs", g.X + 400, g.Y + 20, Target{Slot: Main, Group: 1, Index: -1}},
		{"middle", g.X + g.W/2, g.Y + g.H/2, Target{Slot: Main, Group: 1, Index: -1}},
		{"left part", g.X + 20, g.Y + g.H/2, Target{Slot: Main, Group: 1, Index: -1, Edge: EdgeLeft}},
		{"right part", g.X + g.W - 20, g.Y + g.H/2, Target{Slot: Main, Group: 1, Index: -1, Edge: EdgeRight}},
		{"top part", g.X + g.W/2, g.Y + TabStrip + 20, Target{Slot: Main, Group: 1, Index: -1, Edge: EdgeTop}},
		{"bottom part", g.X + g.W/2, g.Y + g.H - 60, Target{Slot: Main, Group: 1, Index: -1, Edge: EdgeBottom}},
	} {
		got, ok := a.DropAt(c.x, c.y, rails, tabs)
		if !ok || got.Mark.W <= 0 || got.Mark.H <= 0 {
			t.Errorf("%s: %+v, %v", c.name, got, ok)
		}
		got.Mark = Rect{}
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	if _, ok := a.DropAt(700, 10, rails, tabs); ok {
		t.Error("the title bar takes no drop")
	}
}

// Random moves keep the rules, and survive being saved and read.
func TestRandomOperations(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	panes := []string{"files", "model", "console", "git", "a", "b", "c", "d"}
	edges := []Edge{EdgeLeft, EdgeRight, EdgeTop, EdgeBottom}
	l := sample()
	for i := range 4000 {
		id := panes[r.IntN(len(panes))]
		groups := l.Groups()
		g := groups[r.IntN(len(groups))].ID
		switch r.IntN(7) {
		case 0:
			l.Show(id)
		case 1:
			l.Hide(id)
		case 2:
			l.CloseTab(id)
		case 3:
			l.MoveTool(id, Slots[r.IntN(4)], r.IntN(5)-1)
		case 4:
			l.MoveToMain(id, g, r.IntN(6)-1)
		case 5:
			l.Split(id, g, edges[r.IntN(4)])
		case 6:
			l.HideTools()
		}
		if i%5 == 0 && l.GroupOf(id) != nil {
			l.Expand(id)
			if a := l.Arrange(area, nil, id); len(a.Groups) != 1 || len(a.Panels) != 0 || a.Groups[0].Rect != area || a.Groups[0].Active != id {
				t.Fatalf("%s expanded: %+v", id, a)
			}
		} else if i%7 == 0 {
			l.Restore()
		}
		if l.Expanded() && l.GroupByID(l.alone) == nil {
			t.Fatal("the expanded group is gone")
		}
		check(t, l)
		inside(t, l.Arrange(area, nil, id))
		if i%50 == 0 {
			b, err := json.Marshal(l)
			if err != nil {
				t.Fatal(err)
			}
			var back Layout
			if err := json.Unmarshal(b, &back); err != nil {
				t.Fatal(err)
			}
			back.Normalise()
			// Stashed may name panes that moved since; reading drops those.
			back.Stashed = l.Stashed
			b2, _ := json.Marshal(&back)
			if string(b) != string(b2) {
				t.Fatalf("changed by a round trip:\n%s\n%s", b, b2)
			}
		}
	}
}

func TestNormaliseRepairs(t *testing.T) {
	for name, src := range map[string]string{
		"empty":           `{}`,
		"half a split":    `{"main":{"id":3,"a":{"id":4,"tabs":["x"]}}}`,
		"same ids":        `{"main":{"id":1,"ratio":0.5,"a":{"id":1,"tabs":["x"]},"b":{"id":1,"tabs":["y"]}}}`,
		"same tab twice":  `{"main":{"id":1,"ratio":7,"a":{"id":2,"tabs":["x","x"]},"b":{"id":3,"tabs":["x"]}}}`,
		"wrong active":    `{"main":{"id":1,"tabs":["x"],"active":"z"},"group":99}`,
		"tool twice":      `{"tools":[{"id":"f","slot":"left"},{"id":"f","slot":"right"},{"id":"q","slot":"roof"}],"open":{"right":"f","roof":"q","left":"f"}}`,
		"open and a tab":  `{"tools":[{"id":"f","slot":"left"}],"open":{"left":"f"},"main":{"id":1,"tabs":["f"]}}`,
		"impossible size": `{"leftWidth":-5,"rightWidth":1e9,"bottomSplit":3}`,
		"negative id":     `{"main":{"id":-4,"tabs":["x"]}}`,
	} {
		var l Layout
		if err := json.Unmarshal([]byte(src), &l); err != nil {
			t.Fatal(name, err)
		}
		l.Normalise()
		check(t, &l)
		inside(t, l.Arrange(area, nil, ""))
	}
	l := New()
	l.LeftW = float32(math.NaN())
	l.Normalise()
	if l.LeftW != defaultSide {
		t.Fatalf("NaN width became %v", l.LeftW)
	}
	// A tree deeper than any real one is cut, not followed for ever.
	deep := &Node{ID: 1, Tabs: []string{"t"}}
	for i := range 2000 {
		deep = &Node{ID: i + 2, Ratio: 0.5, A: deep, B: &Node{ID: 10000 + i, Tabs: []string{"t" + string(rune('a'+i%26))}}}
	}
	l.Main = deep
	l.Normalise()
	check(t, l)
}

func TestStore(t *testing.T) {
	s := Store{t.TempDir()}
	if l, err := s.Load("/p/one"); l != nil || err != nil {
		t.Fatalf("no file: %v, %v", l, err)
	}
	l := sample()
	l.Show("provider-of-tomorrow")
	l.LeftW = 251
	if err := s.Save("/p/one", l); err != nil {
		t.Fatal(err)
	}
	got, err := s.Load("/p/one")
	if err != nil || got.LeftW != 251 || got.PlaceOf("console") != Right {
		t.Fatalf("%+v, %v", got, err)
	}
	if got.PlaceOf("provider-of-tomorrow") != Main {
		t.Fatal("a pane without a provider lost its place")
	}
	if other, _ := s.Load("/p/two"); other != nil {
		t.Fatal("projects share a layout")
	}
	for name, content := range map[string]string{
		"not JSON": "{\"layout\": {", "empty": "", "no layout": "{}", "wrong types": `{"layout":{"tools":5}}`,
		"newer": `{"layout":{"version":99}}`, "binary": "\x00\x01\x02",
	} {
		path := s.Path("/p/one")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if l, err := s.Load("/p/one"); l != nil || err == nil {
			t.Errorf("%s: %v, %v", name, l, err)
		}
		if b, err := os.ReadFile(path + ".bad"); err != nil || string(b) != content {
			t.Errorf("%s: the bad file was not kept: %q, %v", name, b, err)
		}
		if l, err := s.Load("/p/one"); l != nil || err != nil {
			t.Errorf("%s: the next start should be clean: %v, %v", name, l, err)
		}
	}
	left, _ := filepath.Glob(filepath.Join(s.Dir, "*.tmp"))
	if len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}
