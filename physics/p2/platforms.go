package p2

import "github.com/sushvibez/gfx/core"

// Moving platforms (roadmap G2-20): kinematic bodies the game moves
// (SetPos), which carry the characters standing on them.
//
// The rules:
//
//   - Ownership is explicit and one-way: a Character records the platform
//     it rides in Carrier, with the platform's position when it last
//     followed it. The platform knows nothing of its riders, so any number
//     ride one, and removing either side needs no clean-up on the other.
//   - Each MoveAndSlide first follows the carrier: the character moves by
//     how far the platform moved since, swept against every other solid
//     (a wall stops it; the platform itself is skipped, so one rising into
//     the feet lifts them). Then its own motion runs as usual.
//   - A character that ends a move standing on a platform rides it from
//     then on; one that does not (it jumped, walked off, or the platform
//     left) is detached at once. A jump therefore detaches on the tick it
//     leaves.
//   - A carrier that was removed is a stale handle: the character simply
//     detaches and falls, even if the slot was reused by another body.

// AddPlatform inserts a moving platform: a solid box that carries the
// characters standing on it when it is moved with SetPos.
func (w *World) AddPlatform(halfW, halfH float32, pos core.Vec2, layer Layer) BodyID {
	id := w.Add(Box(halfW, halfH), pos, layer)
	w.bodies[id.index].carrier = true
	return id
}

// IsPlatform reports whether the body is a moving platform.
func (w *World) IsPlatform(id BodyID) bool {
	b := w.get(id)
	return b != nil && b.carrier
}

// follow moves the character with its carrier since the last move.
func (c *Character) follow() {
	b := c.World.get(c.Carrier)
	if b == nil {
		c.Carrier = NilBody
		return
	}
	delta := b.pos.Sub(c.carrierAt)
	c.carrierAt = b.pos
	if delta.Dot(delta) == 0 {
		return
	}
	c.ignore = c.Carrier
	defer func() { c.ignore = NilBody }()
	for iter := 0; iter < 4 && delta.Dot(delta) > 1e-12; iter++ {
		t, n, _, hit := c.sweep(delta)
		if !hit {
			c.Pos = c.Pos.Add(delta)
			return
		}
		if s := t - Skin/delta.Length(); s > 0 {
			c.Pos = c.Pos.Add(delta.Scale(s))
		}
		rest := delta.Scale(1 - t)
		if d := rest.Dot(n); d < 0 {
			rest = rest.Sub(n.Scale(d))
		}
		delta = rest
	}
}

// attach sets the carrier from what the move ended standing on.
func (c *Character) attach() {
	if c.OnGround && c.World.IsPlatform(c.Ground) {
		if c.Carrier != c.Ground {
			c.Carrier = c.Ground
		}
		c.carrierAt = c.World.bodies[c.Ground.index].pos
		return
	}
	c.Carrier = NilBody
}
