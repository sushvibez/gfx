package play

import (
	"errors"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/physics/p3"
	"github.com/sushvibez/gfx/scene"
	"github.com/sushvibez/gfx/scene/scenefile"
)

// Collider is the part a scenefile.Collider becomes: a static body, or a
// trigger, that goes where its node goes. It is on every layer.
type Collider struct {
	Body p3.BodyID // the same for as long as the part lives

	scene *Scene
	node  scene.Node
	c     scenefile.Collider
	at    core.Mat4 // the node's world matrix the body is set to
}

func makeCollider(s *Scene, id content.ID, n scene.Node, c scenefile.Component) (Part, error) {
	col, ok := c.(scenefile.Collider)
	if p, isPtr := c.(*scenefile.Collider); isPtr {
		col, ok = *p, true
	}
	if !ok {
		return nil, errors.New("not a scenefile.Collider")
	}
	p := &Collider{scene: s, node: n, c: col, at: s.Tree.WorldMatrix(n)}
	shape, pos, rot, err := colliderShape(col, p.at)
	if err != nil {
		return nil, err
	}
	if col.Trigger {
		p.Body = s.World.AddTrigger(shape, pos, rot, p3.LayerAll)
	} else {
		p.Body = s.World.AddBody(shape, pos, rot, p3.LayerAll)
	}
	s.owners[p.Body] = id
	return p, nil
}

// Update moves the body to its node, and scales it.
func (p *Collider) Update() error {
	at := p.scene.Tree.WorldMatrix(p.node)
	if at == p.at {
		return nil
	}
	shape, pos, rot, err := colliderShape(p.c, at)
	if err != nil {
		return err
	}
	p.at = at
	p.scene.World.SetPose(p.Body, pos, rot)
	if old, _ := p.scene.World.Shape(p.Body); old != shape {
		p.scene.World.SetShape(p.Body, shape)
	}
	return nil
}

// Destroy removes the body.
func (p *Collider) Destroy() {
	p.scene.World.RemoveBody(p.Body)
	delete(p.scene.owners, p.Body)
}

// colliderShape is a collider's shape and pose under a world matrix, by the
// rules scenefile.Collider states.
func colliderShape(c scenefile.Collider, m core.Mat4) (shape p3.Shape, pos core.Vec3, rot core.Quat, err error) {
	pos, rot, k := m.TRS()
	k = core.V3(math32.Abs(k.X), math32.Abs(k.Y), math32.Abs(k.Z)) // the shapes are their own mirror images
	most := max(k.X, k.Y, k.Z)

	// A matrix with shear is not what its parts make.
	for i, x := range core.Mat4TRS(core.Vec3{}, rot, core.V3(math32.Copysign(k.X, det(m)), k.Y, k.Z)) {
		if i < 12 && math32.Abs(x-m[i]) > 1e-3*most {
			return shape, pos, rot, errors.New("its parents are scaled unevenly and turned, which skews it")
		}
	}
	size := core.V3(c.Size[0]*k.X, c.Size[1]*k.Y, c.Size[2]*k.Z)
	if c.Shape != "box" && most-min(k.X, k.Y, k.Z) > 1e-3*most {
		return shape, pos, rot, errors.New("a " + c.Shape + " cannot be scaled unevenly")
	}
	switch c.Shape {
	case "box":
		if min(size.X, size.Y, size.Z) <= 0 {
			return shape, pos, rot, errors.New("a box needs a width, a height and a depth")
		}
		shape = p3.Box(size.Scale(0.5))
	case "sphere":
		if size.X <= 0 {
			return shape, pos, rot, errors.New("a sphere needs a diameter (size[0])")
		}
		shape = p3.Sphere(size.X / 2)
	case "capsule":
		if size.X <= 0 || size.Y < size.X*(1-1e-3) {
			return shape, pos, rot, errors.New("a capsule needs a diameter (size[0]) and a height (size[1]) no less than it")
		}
		shape = p3.Capsule(size.X/2, max(size.Y-size.X, 0)/2)
	default:
		return shape, pos, rot, errors.New("unknown shape " + c.Shape)
	}
	return shape, pos, rot, nil
}

// det is the determinant of a matrix's upper 3x3, below 0 when it mirrors.
func det(m core.Mat4) float32 {
	x, y, z := core.V3(m[0], m[1], m[2]), core.V3(m[4], m[5], m[6]), core.V3(m[8], m[9], m[10])
	return x.Cross(y).Dot(z)
}
