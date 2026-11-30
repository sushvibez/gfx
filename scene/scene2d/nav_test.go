package scene2d

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// navMap builds a map from rows drawn top to bottom ('#' wall, '.' floor,
// ' ' no tile, letters floor marking cells); y is up, so the last row is
// y 0. It returns the cells the letters mark.
func navMap(t *testing.T, rows ...string) (*Tilemap, map[rune]Cell) {
	t.Helper()
	set := &Tileset{Name: "nav", Tiles: []TileDef{{Name: "floor"}, {Name: "wall", Solid: true}}}
	m := NewTilemap(set)
	marks := map[rune]Cell{}
	for r, row := range rows {
		y := len(rows) - 1 - r
		for x, ch := range row {
			switch ch {
			case ' ':
				continue
			case '#':
				m.Set(x, y, 2)
			default:
				m.Set(x, y, 1)
				if ch != '.' {
					marks[ch] = Cell{x, y}
				}
			}
		}
	}
	return m, marks
}

// bfs is an independent shortest-path length (4-neighbour steps), -1 if
// unreachable.
func bfs(g *NavGrid, from, to Cell) int {
	dist := map[Cell]int{from: 0}
	q := []Cell{from}
	for len(q) > 0 {
		c := q[0]
		q = q[1:]
		if c == to {
			return dist[c]
		}
		for _, d := range []Cell{{1, 0}, {0, 1}, {-1, 0}, {0, -1}} {
			n := Cell{c.X + d.X, c.Y + d.Y}
			if _, seen := dist[n]; !seen && g.CanWalk(n) {
				dist[n] = dist[c] + 1
				q = append(q, n)
			}
		}
	}
	return -1
}

// checkPath: consecutive cells are neighbours, all walkable, from start to
// goal, and the cost adds up.
func checkPath(t *testing.T, g *NavGrid, p []Cell, cost int, from, to Cell) {
	t.Helper()
	if len(p) == 0 || p[0] != from || p[len(p)-1] != to {
		t.Fatalf("path %v does not run %v → %v", p, from, to)
	}
	sum := 0
	for i, c := range p {
		if !g.CanWalk(c) {
			t.Fatalf("path crosses blocked cell %v", c)
		}
		if i == 0 {
			continue
		}
		dx, dy := abs(c.X-p[i-1].X), abs(c.Y-p[i-1].Y)
		switch {
		case dx+dy == 1:
			sum += 10
		case g.Diagonal && dx == 1 && dy == 1:
			sum += 14
		default:
			t.Fatalf("step %v → %v is not a move", p[i-1], c)
		}
	}
	if sum != cost {
		t.Fatalf("cost %d, steps add to %d", cost, sum)
	}
}

var navFixture = []string{
	"###########",
	"#S..#.....#",
	"#.#.#.###.#",
	"#.#...#G..#",
	"#.#####.#.#",
	"#.........#",
	"###########",
}

// TestNavShortestAvoidsBlocked: the fixture's path is a shortest one (an
// independent BFS agrees on its length), crosses no wall, and is the
// pinned path the tie rules choose.
func TestNavShortestAvoidsBlocked(t *testing.T) {
	m, at := navMap(t, navFixture...)
	g := NewNavGrid(m)
	p, cost, err := g.Path(at['S'], at['G'])
	if err != nil {
		t.Fatal(err)
	}
	checkPath(t, g, p, cost, at['S'], at['G'])
	if want := bfs(g, at['S'], at['G']); cost != 10*want {
		t.Errorf("cost %d, BFS shortest %d steps", cost, want)
	}
	// S (1,5) → G (7,3): down the left column and along the bottom, 12
	// steps; the way over the top through the gap at (5,3) takes 16.
	want := "[{1 5} {1 4} {1 3} {1 2} {1 1} {2 1} {3 1} {4 1} {5 1} {6 1} {7 1} {7 2} {7 3}]"
	if got := fmt.Sprint(p); got != want {
		t.Errorf("path\n got %s\nwant %s", got, want)
	}
	// Repeated queries, and a fresh grid, give the same path.
	for i := 0; i < 3; i++ {
		q, _, _ := NewNavGrid(m).Path(at['S'], at['G'])
		if !reflect.DeepEqual(p, q) {
			t.Fatalf("query %d differs: %v", i, q)
		}
	}
}

// TestNavTieBreaking: in an open room every monotone path is shortest; the
// documented order picks one, the same in a map built in another order.
func TestNavTieBreaking(t *testing.T) {
	room := []string{
		"....G",
		".....",
		".....",
		"S....",
	}
	m1, at := navMap(t, room...)
	// The same room set cell by cell in reverse order.
	m2 := NewTilemap(m1.Tileset)
	for y := 3; y >= 0; y-- {
		for x := 4; x >= 0; x-- {
			m2.Set(x, y, m1.Get(x, y))
		}
	}
	p1, c1, err := NewNavGrid(m1).Path(at['S'], at['G'])
	if err != nil {
		t.Fatal(err)
	}
	p2, c2, _ := NewNavGrid(m2).Path(at['S'], at['G'])
	if !reflect.DeepEqual(p1, p2) || c1 != c2 || c1 != 70 {
		t.Fatalf("paths %v (%d) and %v (%d)", p1, c1, p2, c2)
	}
	// Lowest heuristic first: along y 0 to the goal's column, then up.
	if got := fmt.Sprint(p1); got != "[{0 0} {1 0} {2 0} {3 0} {4 0} {4 1} {4 2} {4 3}]" {
		t.Errorf("open room: %s", got)
	}
	// Diagonal moves: the straight diagonal then along, cost 3·14 + 1·10.
	g := NewNavGrid(m1)
	g.Diagonal = true
	p, cost, _ := g.Path(at['S'], at['G'])
	checkPath(t, g, p, cost, at['S'], at['G'])
	if cost != 52 {
		t.Errorf("diagonal cost %d, want 52: %v", cost, p)
	}
}

// TestNavNoCornerCutting: a diagonal between two walls is not taken.
func TestNavNoCornerCutting(t *testing.T) {
	m, at := navMap(t,
		"#G.",
		"S#.",
		"...",
	)
	g := NewNavGrid(m)
	g.Diagonal = true
	p, cost, err := g.Path(at['S'], at['G'])
	if err != nil {
		t.Fatal(err)
	}
	checkPath(t, g, p, cost, at['S'], at['G'])
	if len(p) == 2 {
		t.Fatalf("cut the corner: %v", p)
	}
}

// TestNavFollowsEdits: blocking the path's corridor reroutes the next
// query, sealing every way reports unreachable, and reopening restores it.
func TestNavFollowsEdits(t *testing.T) {
	m, at := navMap(t, navFixture...)
	g := NewNavGrid(m)
	before, c0, _ := g.Path(at['S'], at['G'])
	// Wall the left column the shortest path runs down.
	m.Set(1, 2, 2)
	after, c1, err := g.Path(at['S'], at['G'])
	if err != nil {
		t.Fatal(err)
	}
	checkPath(t, g, after, c1, at['S'], at['G'])
	if c1 <= c0 || c1 != 10*bfs(g, at['S'], at['G']) {
		t.Errorf("after the edit: cost %d (was %d), BFS %d", c1, c0, bfs(g, at['S'], at['G']))
	}
	for _, c := range after {
		if c == (Cell{1, 2}) {
			t.Fatal("rerouted path crosses the new wall")
		}
	}
	// Seal the gap over the top too: unreachable, with how much was
	// searched.
	m.Set(5, 3, 2)
	_, _, err = g.Path(at['S'], at['G'])
	if !errors.Is(err, ErrUnreachable) || g.Visited == 0 {
		t.Fatalf("sealed: %v (visited %d)", err, g.Visited)
	}
	if !strings.Contains(err.Error(), fmt.Sprint(at['G'])) {
		t.Errorf("the error does not name the goal: %v", err)
	}
	m.Set(5, 3, 1)
	m.Set(1, 2, 1)
	if p, c, err := g.Path(at['S'], at['G']); err != nil || c != c0 || !reflect.DeepEqual(p, before) {
		t.Errorf("reopened: %v %d %v, want the first path back", p, c, err)
	}
}

// TestNavErrors: blocked or empty ends, and the search limit.
func TestNavErrors(t *testing.T) {
	m, at := navMap(t, navFixture...)
	g := NewNavGrid(m)
	if _, _, err := g.Path(Cell{0, 0}, at['G']); !errors.Is(err, ErrBlocked) {
		t.Errorf("start in a wall: %v", err)
	}
	if _, _, err := g.Path(at['S'], Cell{50, 50}); !errors.Is(err, ErrBlocked) {
		t.Errorf("goal off the map: %v", err)
	}
	g.MaxVisit = 3
	if _, _, err := g.Path(at['S'], at['G']); !errors.Is(err, ErrSearchLimit) {
		t.Errorf("limit: %v", err)
	}
	if w := WorldPath([]Cell{{1, 2}}, 2); w[0] != [2]float32{3, 5} {
		t.Errorf("WorldPath %v", w)
	}
}
