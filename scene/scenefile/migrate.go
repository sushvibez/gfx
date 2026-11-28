package scenefile

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
)

// Version 1 (the first editor's format) stored "objects": a parent by
// NAME, a position, a yaw in degrees, a uniform scale and at most one
// mesh asset. Version 2 names parents by ID, stores a quaternion and a
// per-axis scale, and holds components in a typed list.
type v1Doc struct {
	Version int        `json:"version"`
	Objects []v1Object `json:"objects"`
}

type v1Object struct {
	ID       content.ID  `json:"id"`
	Name     string      `json:"name"`
	Parent   string      `json:"parent,omitempty"` // a name
	Position [3]float32  `json:"position"`
	Yaw      float32     `json:"yaw"` // degrees about +Y
	Scale    float32     `json:"scale"`
	Mesh     *content.ID `json:"mesh,omitempty"`
}

// migrateV1 rewrites a version-1 document as version 2.
func migrateV1(b []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var v v1Doc
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("scenefile: version 1: %w", err)
	}
	byName := map[string]content.ID{}
	for _, o := range v.Objects {
		if _, dup := byName[o.Name]; dup && o.Name != "" {
			return nil, fmt.Errorf("%w: version 1 parents are names, and %q names two objects", ErrInvalid, o.Name)
		}
		byName[o.Name] = o.ID
	}
	w := wireDoc{Version: Version}
	for _, o := range v.Objects {
		s := o.Scale
		if s == 0 {
			s = 1 // version 1 omitted a scale of 1
		}
		q := core.QuatAxisAngle(core.V3(0, 1, 0), o.Yaw*math32.Pi/180)
		n := wireNode{ID: o.ID, Name: o.Name, Pos: o.Position,
			Rot: [4]float32{q.X, q.Y, q.Z, q.W}, Scale: [3]float32{s, s, s}}
		if o.Parent != "" {
			p, ok := byName[o.Parent]
			if !ok {
				return nil, fmt.Errorf("%w: version 1 object %q has a parent %q that does not exist", ErrInvalid, o.Name, o.Parent)
			}
			n.Parent = &p
		}
		if o.Mesh != nil {
			data, _ := json.Marshal(Mesh{Asset: *o.Mesh})
			n.Components = append(n.Components, wireComponent{Type: "mesh", Data: data})
		}
		w.Nodes = append(w.Nodes, n)
	}
	return json.Marshal(w)
}
