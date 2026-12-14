package p2

import (
	"cmp"
	"slices"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// The broad phase of Step. A step needs the touching pairs nine times (once
// to solve velocities, then in every positional correction pass), with the
// bodies in slightly different places each time. Instead of testing every
// pair each time, findPairs lists the pairs that could touch while each
// dynamic body stays within its reach of where it was, and touching tests
// only those. Before each later use, followPairs checks that no body has
// left its reach; if one has (thrown by a hit, pushed out of a deep
// overlap), the list is made again. So the contacts are exactly those of
// testing every pair, in the same order: by lower body index, then by the
// higher.

// pair is two bodies by index, a < b.
type pair struct{ a, b int32 }

// mover is a dynamic body when the pairs were listed.
type mover struct {
	at    core.Vec2
	half  core.Vec2 // its bounds with its reach
	reach float32   // how far it may move on each axis before the list is stale
	index int32
	solid bool
}

// stepScratch is Step's working memory, kept between steps for its capacity
// only: every step fills it anew.
type stepScratch struct {
	movers   []mover
	pairs    []pair
	contacts []contact

	// Counts since the world was made, for tests.
	finds    int // pair lists made
	collides int // shape pairs tested
}

// bounds is a body's half extents, grown by a little more than float32
// rounding can move its edges.
func (b *body) bounds() core.Vec2 {
	h := core.V2(b.shape.Half.X+b.shape.R, b.shape.Half.Y+b.shape.R) // a box has no R, a circle no Half
	slack := 1e-6 * (math32.Abs(b.pos.X) + math32.Abs(b.pos.Y) + h.X + h.Y)
	return core.V2(h.X+slack, h.Y+slack)
}

// findMovers lists the dynamic bodies. A body's reach is a twentieth of its
// size plus what its velocity covers in dt.
func (w *World) findMovers(dt float32) {
	s := &w.step
	s.movers = s.movers[:0]
	for i := range w.bodies {
		if b := &w.bodies[i]; b.live && b.dynamic {
			h := b.bounds()
			m := mover{index: int32(i), solid: b.solid()}
			m.place(b, 0.05*(h.X+h.Y)+contactSlop+b.vel.Length()*dt)
			s.movers = append(s.movers, m)
		}
	}
}

// place records where the mover's body is and how far it may go from there.
func (m *mover) place(b *body, reach float32) {
	h := b.bounds()
	m.at, m.reach, m.half = b.pos, reach, core.V2(h.X+reach, h.Y+reach)
}

// findPairs lists the pairs that may collide and come within reach of each
// other: at least one dynamic, neither an area or a one-way platform, each
// on a layer the other collides with.
func (w *World) findPairs() {
	s := &w.step
	s.finds++
	s.pairs = s.pairs[:0]
	// Every body against the movers; two movers meet once, when the body is
	// the lower. This is the part a grid would replace. The comparisons are
	// written so that a NaN position rules nothing out.
	next := 0 // the first mover after body i
	for i := range w.bodies {
		b := &w.bodies[i]
		movers, h := s.movers, core.Vec2{}
		if b.live && b.dynamic {
			h = s.movers[next].half
			next++
			movers = s.movers[next:]
		} else if b.live {
			h = b.bounds()
		}
		if !b.solid() {
			continue
		}
		for k := range movers {
			m := &movers[k]
			if math32.Abs(m.at.X-b.pos.X) > m.half.X+h.X || math32.Abs(m.at.Y-b.pos.Y) > m.half.Y+h.Y {
				continue
			}
			c := &w.bodies[m.index]
			if !m.solid || b.collideMask()&c.layer == 0 || c.collideMask()&b.layer == 0 {
				continue
			}
			s.pairs = append(s.pairs, pair{min(int32(i), m.index), max(int32(i), m.index)})
		}
	}
	slices.SortFunc(s.pairs, func(p, q pair) int {
		return cmp.Or(cmp.Compare(p.a, q.a), cmp.Compare(p.b, q.b))
	})
}

// solid reports whether dynamic bodies collide with b at all.
func (b *body) solid() bool { return b.live && !b.area && !b.oneWay }

// followPairs lists the pairs again if a body has left its reach. That body
// gets twice the reach it needed, so one that every pass throws about (wedged
// between two others) does not cost a list each time.
func (w *World) followPairs() {
	stale := false
	for i := range w.step.movers {
		m := &w.step.movers[i]
		d := w.bodies[m.index].pos.Sub(m.at)
		if far := math32.Max(math32.Abs(d.X), math32.Abs(d.Y)); !(far <= m.reach) {
			m.reach, stale = 2*far, true
		}
	}
	if !stale {
		return
	}
	for i := range w.step.movers {
		m := &w.step.movers[i]
		m.place(&w.bodies[m.index], m.reach)
	}
	w.findPairs()
}

// touching is the contacts of the listed pairs as the bodies are now. The
// slice is valid until the next call.
func (w *World) touching() []contact {
	s := &w.step
	s.contacts = s.contacts[:0]
	s.collides += len(s.pairs)
	for _, p := range s.pairs {
		a, b := &w.bodies[p.a], &w.bodies[p.b]
		n, depth, ok := collide(a, b)
		if !ok {
			continue
		}
		s.contacts = append(s.contacts, contact{a: a, b: b, n: n, depth: depth, invMassSum: a.invMass + b.invMass,
			friction:    math32.Sqrt(a.mat.Friction * b.mat.Friction),
			restitution: math32.Max(a.mat.Restitution, b.mat.Restitution)})
	}
	return s.contacts
}
