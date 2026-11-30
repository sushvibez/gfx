package fbx

import (
	"fmt"
	"math"
)

// validate checks the parts of a document ToGLTF reads by index, so a
// corrupt file fails as a whole, with an error naming the object, rather
// than converting partly — or indexing out of range (roadmap G3-02).
func (d *Doc) validate(g *graph) error {
	cpCounts := map[int64]int{} // geometry (or 6100 mesh Model) id -> control points
	for _, o := range g.objs {
		n := o.node
		switch n.Name {
		case "Geometry", "Model":
			vn := child(n, "Vertices")
			if vn == nil {
				continue
			}
			verts := arr(vn)
			if n.Name == "Model" && len(verts) == 0 {
				continue
			}
			if len(verts)%3 != 0 {
				return fmt.Errorf("fbx: %s %q: %d vertex coordinates, not whole points", n.Name, o.name, len(verts))
			}
			cp := len(verts) / 3
			cpCounts[o.id] = cp
			polys := arr(child(n, "PolygonVertexIndex"))
			for i, v := range polys {
				idx := int(v)
				if idx < 0 {
					idx = ^idx
				}
				if idx >= cp || !finite(v) {
					return fmt.Errorf("fbx: %s %q: polygon vertex %d names control point %d of %d", n.Name, o.name, i, idx, cp)
				}
			}
			if len(polys) > 0 && polys[len(polys)-1] >= 0 {
				return fmt.Errorf("fbx: %s %q: the last polygon is not closed", n.Name, o.name)
			}
			for _, l := range [][3]string{{"LayerElementNormal", "Normals", "3"}, {"LayerElementUV", "UV", "2"}} {
				if err := validateLayer(n, o.name, l[0], l[1], int(l[2][0]-'0'), cp, len(polys)); err != nil {
					return err
				}
			}
		case "Deformer":
			idx, wts := arr(child(n, "Indexes")), arr(child(n, "Weights"))
			if len(idx) != len(wts) {
				return fmt.Errorf("fbx: cluster %q: %d indexes but %d weights", o.name, len(idx), len(wts))
			}
			for _, m := range []string{"Transform", "TransformLink"} {
				if c := child(n, m); c != nil && len(arr(c)) != 16 {
					return fmt.Errorf("fbx: cluster %q: %s has %d values, want 16", o.name, m, len(arr(c)))
				}
			}
			for _, w := range wts {
				if !finite(w) || w < 0 {
					return fmt.Errorf("fbx: cluster %q: weight %v", o.name, w)
				}
			}
		case "AnimationCurve":
			kt, kv := arr(child(n, "KeyTime")), arr(child(n, "KeyValueFloat"))
			if len(kt) != len(kv) {
				return fmt.Errorf("fbx: curve %q: %d key times but %d values", o.name, len(kt), len(kv))
			}
			for i := range kt {
				if !finite(kv[i]) || i > 0 && kt[i] < kt[i-1] {
					return fmt.Errorf("fbx: curve %q: key %d is out of order or not finite", o.name, i)
				}
			}
		}
	}
	// Cluster indexes against the control points of the geometry their
	// skin deforms.
	for _, o := range g.objs {
		if o.node.Name != "Deformer" || isSkin(o) {
			continue
		}
		skin, ok := g.childOf[o.id]
		if !ok {
			continue
		}
		geo, ok := g.childOf[skin]
		if !ok {
			continue
		}
		cp, ok := cpCounts[geo]
		if !ok {
			continue
		}
		for _, v := range arr(child(o.node, "Indexes")) {
			if int(v) < 0 || int(v) >= cp {
				return fmt.Errorf("fbx: cluster %q: control point %d of %d", o.name, int(v), cp)
			}
		}
	}
	return nil
}

// validateLayer checks a layer's index table and data size against what
// the geometry will look up.
func validateLayer(geo *Node, obj, layer, data string, width, cp, pv int) error {
	ln := child(geo, layer)
	if ln == nil {
		return nil
	}
	raw := arr(child(ln, data))
	if len(raw)%width != 0 {
		return fmt.Errorf("fbx: %q %s: %d values, not whole elements", obj, layer, len(raw))
	}
	n := len(raw) / width
	want := cp
	if mappingByPolyVtx(ln) {
		want = pv
	}
	idx := layerIndex(ln, data)
	if idx == nil {
		if n < want && n > 0 {
			return fmt.Errorf("fbx: %q %s: %d elements for %d lookups", obj, layer, n, want)
		}
		return nil
	}
	if len(idx) < want {
		return fmt.Errorf("fbx: %q %s: %d indexes for %d lookups", obj, layer, len(idx), want)
	}
	for _, i := range idx {
		if i < 0 || i >= n {
			return fmt.Errorf("fbx: %q %s: index %d of %d elements", obj, layer, i, n)
		}
	}
	return nil
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
