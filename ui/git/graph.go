package git

import "slices"

// Graph lays out the lines beside a log, a commit at a time from the top.
// Each commit is in a column; a line that is open below it leads to a
// parent further down. The zero value is ready.
type Graph struct {
	lanes []lane
	next  int // the next line's colour
}

type lane struct {
	hash  string // the commit it leads to
	color int
}

// Node is a commit's place in the graph.
type Node struct {
	Col, Color int
	// Down are the lines from this row to the next one.
	Down []Seg
}

// Seg is a piece of a line, from a column of one row to one of the next.
type Seg struct{ From, To, Color int }

// Add places the next commit.
func (g *Graph) Add(c Commit) Node {
	at := func(hash string) int { return slices.IndexFunc(g.lanes, func(l lane) bool { return l.hash == hash }) }
	col := at(c.Hash)
	if col < 0 { // nothing above leads here
		col = len(g.lanes)
		g.lanes = append(g.lanes, lane{c.Hash, g.color()})
	}
	n := Node{Col: col, Color: g.lanes[col].color}
	before := slices.Clone(g.lanes)

	// The first parent goes on in this column, the others in new ones
	// beside it, but for those that a line leads to already.
	var add []lane
	for i, p := range c.Parents {
		if at(p) >= 0 || slices.ContainsFunc(add, func(l lane) bool { return l.hash == p }) {
			continue
		}
		color := n.Color
		if i > 0 {
			color = g.color()
		}
		add = append(add, lane{p, color})
	}
	g.lanes = slices.Replace(g.lanes, col, col+1, add...)

	for i, l := range before {
		if i != col {
			n.Down = append(n.Down, Seg{i, at(l.hash), l.color})
		}
	}
	for i, p := range c.Parents {
		if slices.Index(c.Parents, p) < i {
			continue
		}
		to := at(p)
		color := g.lanes[to].color
		if i == 0 {
			color = n.Color
		}
		n.Down = append(n.Down, Seg{col, to, color})
	}
	return n
}

func (g *Graph) color() int { g.next++; return g.next - 1 }

// Width is how many columns a row needs.
func (n Node) Width() int {
	w := n.Col + 1
	for _, s := range n.Down {
		w = max(w, s.From+1, s.To+1)
	}
	return w
}
