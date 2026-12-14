package p2

import (
	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/core"
)

// Character movement (roadmap G2-08): a kinematic box that moves by
// sweeping, so no speed carries it through a wall, however thin, and
// slides along what it hits. Run it at fixed ticks (core.FixedStep).
//
// The rules:
//
//   - MoveAndSlide sweeps the box along the motion against every solid
//     body on Mask, stops a hair (Skin) before the first contact, removes
//     the motion into that surface and goes on with the rest, up to four
//     times a step. Areas are not solid.
//   - A surface whose normal is within MaxSlope of straight up is ground
//     (zero MaxSlope: normal y > 0.7, about 45.6°); mostly sideways is a
//     wall. OnWall says the last step touched a wall; OnGround and Ground
//     say what ground lies within Skin below the box where the step ended
//     (ground touched on the way and walked off does not count).
//   - Motion into ground keeps its horizontal part and follows the
//     surface (slopes.go): standing on a slope does not slide, walking up
//     or down one keeps the horizontal speed. Motion into a steeper
//     surface never gains height from it: a too-steep slope is slid down,
//     not climbed.
//   - With SnapDown set, a character that was on ground and is not moving
//     away from it (a jump) keeps to ground up to SnapDown below it, its
//     velocity turned along that ground: walking down a slope, or over
//     the top of one onto a plateau, stays grounded; a bigger drop, off a
//     ledge, is a fall.
//   - A character that starts a step overlapping a solid is pushed out
//     along the shortest way first.
//   - Step is a platformer on top: run speed, gravity, a jump that leaves
//     only from the ground, and a wall that cancels the run into it.
type Character struct {
	World *World
	Pos   core.Vec2 // the box centre
	Half  core.Vec2 // half extents
	Mask  Layer     // what it collides with (zero: LayerAll)
	Vel   core.Vec2

	Speed, Gravity, JumpVel float32 // Step's tuning (Gravity negative: y is up)

	MaxSlope float32 // the steepest ground, radians (zero: normal y > 0.7)
	SnapDown float32 // how far below it the character keeps to ground (zero: off)

	OnGround, OnWall bool
	WallNormal       float32 // +1 a wall to the left (pushing right), -1 to the right
	Ground           BodyID  // what it stood on after the last move (NilBody: nothing)

	// Carrier is the moving platform the character rides (platforms.go):
	// set when it ends a move standing on one, cleared when it does not.
	Carrier BodyID

	dropping  BodyID    // a one-way platform being dropped through (DropThrough)
	carrierAt core.Vec2 // the carrier's position when last followed
	ignore    BodyID    // a body sweeps skip (the carrier while following it)
	groundN   core.Vec2 // the ground's normal after the last move
}

// AddOneWay inserts a one-way platform: a box a character lands on from
// above and passes through from below or the side (roadmap G2-13).
// Queries and rays still see it as a box.
func (w *World) AddOneWay(halfW, halfH float32, pos core.Vec2, layer Layer) BodyID {
	id := w.Add(Box(halfW, halfH), pos, layer)
	w.bodies[id.index].oneWay = true
	return id
}

// DropThrough lets the character fall through the one-way platform it
// stands on — that one only, until it has fallen clear of it. It reports
// whether there was one.
func (c *Character) DropThrough() bool {
	b := c.World.get(c.Ground)
	if b == nil || !b.oneWay {
		return false
	}
	c.dropping = c.Ground
	return true
}

// Skin is the gap a character keeps from what it touches.
const Skin = 1e-3

func (c *Character) mask() Layer {
	if c.Mask == 0 {
		return LayerAll
	}
	return c.Mask
}

// MoveAndSlide moves by vel*dt, sliding, and returns the velocity left
// after the surfaces it hit took their part.
func (c *Character) MoveAndSlide(vel core.Vec2, dt float32) core.Vec2 {
	wasGround, lastN := c.OnGround, c.groundN
	c.OnGround, c.OnWall, c.WallNormal, c.Ground = false, false, 0, NilBody
	if b := c.World.get(c.dropping); b == nil || !c.overlapsBox(b) && c.Pos.Y < b.pos.Y {
		c.dropping = NilBody // fallen clear (below it) or the platform is gone
	}
	c.follow()
	c.depenetrate()
	motion := vel.Scale(dt)
	for iter := 0; iter < 4 && motion.Dot(motion) > 1e-12; iter++ {
		t, n, id, hit := c.sweep(motion)
		if !hit {
			c.Pos = c.Pos.Add(motion)
			break
		}
		// Advance to just before the contact, along the motion.
		l := motion.Length()
		back := Skin / l
		if t-back > 0 {
			c.Pos = c.Pos.Add(motion.Scale(t - back))
		}
		c.touch(n)
		if c.floor(n) {
			c.Ground = id
		}
		// The rest of the motion, minus its part into the surface; the
		// velocity loses that part too.
		motion = c.slide(motion.Scale(1-t), n)
		vel = c.slide(vel, n)
	}
	// Ground is what is under the character where the move ended (a floor
	// touched on the way, then walked off, is not).
	c.OnGround, c.Ground, c.groundN = false, NilBody, core.Vec2{}
	if _, n, id, hit := c.sweep(core.V2(0, -2*Skin)); hit && c.floor(n) {
		c.OnGround, c.Ground, c.groundN = true, id, n
	}
	// Snap: not when moving away from the last ground (a jump).
	if !c.OnGround && wasGround && c.SnapDown > 0 && vel.Dot(lastN) <= 1e-3 {
		down := core.V2(0, -c.SnapDown)
		if t, n, id, hit := c.sweep(down); hit && c.floor(n) {
			if s := t - Skin/c.SnapDown; s > 0 {
				c.Pos = c.Pos.Add(down.Scale(s))
			}
			c.OnGround, c.Ground, c.groundN = true, id, n
			vel = core.V2(vel.X, -vel.X*n.X/n.Y) // along the new ground
		}
	}
	c.attach()
	return vel
}

// floor reports whether a surface of normal n is ground.
func (c *Character) floor(n core.Vec2) bool {
	if c.MaxSlope <= 0 {
		return n.Y > 0.7
	}
	return n.Y >= math32.Cos(c.MaxSlope)-1e-5
}

// slide removes v's part into the surface of normal n. Into ground, the
// horizontal part stays and the motion follows the surface; into a steep
// surface facing up it may not gain height (it is treated as a wall).
func (c *Character) slide(v, n core.Vec2) core.Vec2 {
	d := v.Dot(n)
	if d >= 0 {
		return v
	}
	if c.floor(n) {
		return core.V2(v.X, -v.X*n.X/n.Y)
	}
	out := v.Sub(n.Scale(d))
	if n.Y > 0 && out.Y > math32.Max(v.Y, 0) {
		out = core.V2(0, v.Y) // a wall: the horizontal part stops
	}
	return out
}

func (c *Character) touch(n core.Vec2) {
	switch {
	case n.Y > 0.7:
		c.OnGround = true
	case math32.Abs(n.X) > 0.7:
		c.OnWall = true
		c.WallNormal = math32.Copysign(1, n.X)
	}
}

// sweep finds the first time in [0,1] at which the box moving by motion
// touches a solid, and the surface normal there (facing the box).
func (c *Character) sweep(motion core.Vec2) (t float32, n core.Vec2, hitID BodyID, hit bool) {
	t = 2
	feet := c.Pos.Y - c.Half.Y
	c.World.each(c.mask(), c.Pos, c.Pos.Add(motion), c.Half, func(id BodyID, b *body) {
		if id == c.ignore {
			return
		}
		if b.oneWay {
			// Solid only to a box moving down whose feet start at or above
			// its top, and not the platform being dropped through.
			top := b.pos.Y + b.shape.Half.Y
			if id == c.dropping || motion.Y >= 0 || feet < top-Skin {
				return
			}
			// Feet already within Skin below the top (and over the
			// platform): a contact at once, not an entry the outside-in
			// sweep below would miss from there.
			if feet < top && math32.Abs(c.Pos.X-b.pos.X) < b.shape.Half.X+c.Half.X {
				if t > 0 {
					t, n, hitID, hit = 0, core.V2(0, 1), id, true
				}
				return
			}
		}
		var bt float32
		var bn core.Vec2
		var ok bool
		switch b.shape.Kind {
		case KindBox:
			bt, bn, ok = rayBox(c.Pos, motion, b.pos.Sub(b.shape.Half.Add(c.Half)), b.pos.Add(b.shape.Half.Add(c.Half)))
		case KindCircle:
			bt, bn, ok = rayRoundedBox(c.Pos, motion, b.pos, c.Half, b.shape.R)
		case KindSlope:
			bt, bn, ok = rayPoly(c.Pos, motion, growBox(b.poly(), c.Half), 1, false)
		}
		if ok && bt < t && (!b.oneWay || c.floor(bn)) {
			t, n, hitID, hit = bt, bn, id, true
		}
	})
	return t, n, hitID, hit
}

func (c *Character) overlapsBox(b *body) bool {
	lo, hi := b.pos.Sub(b.shape.Half), b.pos.Add(b.shape.Half)
	return c.Pos.X+c.Half.X > lo.X && c.Pos.X-c.Half.X < hi.X && c.Pos.Y+c.Half.Y > lo.Y && c.Pos.Y-c.Half.Y < hi.Y
}

// rayBox intersects o + s*d (s in [0,1]) with the box [lo, hi] from
// outside, returning the entry fraction and face normal. A ray starting
// on the face moving outward or along it does not hit.
func rayBox(o, d, lo, hi core.Vec2) (float32, core.Vec2, bool) {
	tmin, tmax := float32(0), float32(1)
	var n core.Vec2
	entered := false
	for axis := 0; axis < 2; axis++ {
		oi, di, l, h := o.X, d.X, lo.X, hi.X
		if axis == 1 {
			oi, di, l, h = o.Y, d.Y, lo.Y, hi.Y
		}
		if di == 0 {
			if oi <= l || oi >= h { // outside or exactly on a face, moving along it
				return 0, n, false
			}
			continue
		}
		t1, t2 := (l-oi)/di, (h-oi)/di
		s := float32(-1)
		if t1 > t2 {
			t1, t2, s = t2, t1, 1
		}
		if t1 >= tmin {
			tmin, entered = t1, true
			if axis == 0 {
				n = core.V2(s, 0)
			} else {
				n = core.V2(0, s)
			}
		}
		tmax = math32.Min(tmax, t2)
		if tmin >= tmax {
			return 0, n, false
		}
	}
	return tmin, n, entered
}

// rayRoundedBox intersects the centre's path with the box of half h grown
// by a circle of radius r at c (the Minkowski sum of the character box
// and a circle): flat faces, then the corner arcs.
func rayRoundedBox(o, d, c, h core.Vec2, r float32) (float32, core.Vec2, bool) {
	// The flat parts: the box grown by r on one axis at a time.
	best, bn, hit := float32(2), core.Vec2{}, false
	for _, g := range []core.Vec2{core.V2(h.X+r, h.Y), core.V2(h.X, h.Y+r)} {
		if t, n, ok := rayBox(o, d, c.Sub(g), c.Add(g)); ok && t < best {
			best, bn, hit = t, n, true
		}
	}
	// The corners: circles of radius r at the box's corners.
	for _, k := range []core.Vec2{{X: h.X, Y: h.Y}, {X: -h.X, Y: h.Y}, {X: h.X, Y: -h.Y}, {X: -h.X, Y: -h.Y}} {
		cc := c.Add(k)
		m := o.Sub(cc)
		a := d.Dot(d)
		bq := m.Dot(d)
		if a == 0 || bq >= 0 {
			continue
		}
		// a·(r² - |h|²), h the corner's offset from the path's closest
		// approach: stable far from the origin, unlike bq² - a(m·m - r²)
		// (see rayBody).
		h := m.Sub(d.Scale(bq / a))
		disc := a * (r*r - h.Dot(h))
		if disc < 0 {
			continue
		}
		t := (-bq - math32.Sqrt(disc)) / a
		if t < 0 || t > 1 || t >= best {
			continue
		}
		p := o.Add(d.Scale(t)).Sub(cc)
		if l := p.Length(); l > 0 {
			best, bn, hit = t, p.Scale(1/l), true
		}
	}
	return best, bn, hit
}

// depenetrate pushes the box out of any solid it overlaps, along the
// shortest way out of each.
func (c *Character) depenetrate() {
	for iter := 0; iter < 4; iter++ {
		moved := false
		for last := int32(-1); c.pushOut(&last); {
			moved = true
		}
		if !moved {
			return
		}
	}
}

// pushOut pushes the box out of the first solid after body last that it
// overlaps, and says whether there was one. The push may bring it up to
// others, so the next is looked for from where it ends.
func (c *Character) pushOut(last *int32) (pushed bool) {
	c.World.each(c.mask(), c.Pos, c.Pos, c.Half, func(id BodyID, b *body) {
		if pushed || id.index <= *last {
			return
		}
		if b.oneWay {
			return // never pushes out: a jump through it ends inside it
		}
		var push core.Vec2
		switch b.shape.Kind {
		case KindSlope:
			d, n := polyDepth(growBox(b.poly(), c.Half), c.Pos)
			if d <= 0 {
				return
			}
			push = n.Scale(d + Skin)
		case KindBox:
			g := b.shape.Half.Add(c.Half)
			d := c.Pos.Sub(b.pos)
			px, py := g.X-math32.Abs(d.X), g.Y-math32.Abs(d.Y)
			if px <= 0 || py <= 0 {
				return
			}
			if px < py {
				push = core.V2(math32.Copysign(px+Skin, d.X), 0)
			} else {
				push = core.V2(0, math32.Copysign(py+Skin, d.Y))
			}
		case KindCircle:
			q := core.V2(clamp(b.pos.X, c.Pos.X-c.Half.X, c.Pos.X+c.Half.X), clamp(b.pos.Y, c.Pos.Y-c.Half.Y, c.Pos.Y+c.Half.Y))
			d := q.Sub(b.pos)
			l := d.Length()
			if l >= b.shape.R {
				return
			}
			if l == 0 {
				// The circle's centre is inside the box: move the box
				// clear of the whole circle the shortest way, past the
				// circle's extent plus the box's half-size on that axis
				// (ties: up, down, right, left).
				off := c.Pos.Sub(b.pos)
				r := b.shape.R + Skin
				best := core.V2(0, r+c.Half.Y-off.Y)
				for _, cand := range []core.Vec2{
					core.V2(0, -(r + c.Half.Y + off.Y)),
					core.V2(r+c.Half.X-off.X, 0),
					core.V2(-(r + c.Half.X + off.X), 0),
				} {
					if cand.Length() < best.Length() {
						best = cand
					}
				}
				push = best
			} else {
				push = d.Scale((b.shape.R - l + Skin) / l)
			}
		}
		c.Pos = c.Pos.Add(push)
		*last, pushed = id.index, true
	})
	return pushed
}

// Move is one tick of platformer input.
type Move struct {
	X    float32 // -1 left .. 1 right
	Jump bool    // pressed this tick
}

// Step runs one fixed tick of the platformer: horizontal velocity from
// the input, gravity, a jump from the ground, then MoveAndSlide.
func (c *Character) Step(in Move, dt float32) {
	c.Vel.X = clamp(in.X, -1, 1) * c.Speed
	if c.OnGround {
		c.Vel.Y = math32.Min(c.Vel.Y, 0)
		if in.Jump {
			c.Vel.Y = c.JumpVel
		}
	}
	c.Vel.Y += c.Gravity * dt
	c.Vel = c.MoveAndSlide(c.Vel, dt)
}
