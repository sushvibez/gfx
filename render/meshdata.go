package render

import (
	"unsafe"

	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
)

// MeshData is a mesh that is ready to be uploaded: all that can be worked out
// without the GPU has been, on whatever goroutine that was. It can be uploaded
// more than once, also after the mesh of it has been released. A mesh keeps
// the same vertices and indices, which nobody may change any more.
type MeshData struct {
	verts      []Vertex3D
	idx        []uint32
	shadow     []uint32 // nil: they would save nothing
	joints     [][4]uint16
	weights    [][4]float32
	bmin, bmax core.Vec3
	lines      bool
}

// PrepareMesh is the part of NewMesh that needs no renderer. It may run on any
// goroutine. Verts and indices are the result's from then on; without any
// triangle it is nil.
func PrepareMesh(verts []Vertex3D, indices []uint32) *MeshData {
	if len(verts) == 0 || len(indices) == 0 {
		return nil
	}
	return prepareMesh(verts, indices, nil, nil)
}

func prepareMesh(verts []Vertex3D, indices []uint32, joints [][4]uint16, weights [][4]float32) *MeshData {
	// Normal mapping needs a tangent frame; derive one from the UVs unless
	// the mesh source already supplied it.
	if !hasTangents(verts) {
		generateTangents(verts, indices)
	}
	d := &MeshData{verts: verts, idx: indices}
	// The depth passes get indices of their own unless those name as many
	// vertices (nothing is split: a smooth mesh without seams).
	if len(indices) >= 3 {
		if idx, before, unique := shadowIndices(verts, indices, joints, weights); unique < before {
			d.shadow = idx
		}
	}
	if len(joints) == len(verts) && len(weights) == len(verts) {
		d.joints, d.weights = joints, weights // a pick poses the vertices with them
	}
	d.bound()
	return d
}

// PrepareSegments is PrepareMesh for NewSegments: a flat list of segment
// endpoints (pairs).
func PrepareSegments(pts []core.Vec3) *MeshData {
	verts := make([]Vertex3D, len(pts))
	idx := make([]uint32, len(pts)&^1)
	for i, p := range pts {
		verts[i] = Vertex3D{Pos: p, Normal: core.V3(0, 1, 0)}
	}
	for i := range idx {
		idx[i] = uint32(i)
	}
	return prepareLines(verts, idx)
}

func prepareLines(verts []Vertex3D, indices []uint32) *MeshData {
	if len(verts) == 0 || len(indices) < 2 {
		return nil
	}
	d := &MeshData{verts: verts, idx: indices, lines: true}
	d.bound()
	return d
}

func (d *MeshData) bound() {
	d.bmin, d.bmax = d.verts[0].Pos, d.verts[0].Pos
	for _, v := range d.verts[1:] {
		d.bmin = core.V3(min(d.bmin.X, v.Pos.X), min(d.bmin.Y, v.Pos.Y), min(d.bmin.Z, v.Pos.Z))
		d.bmax = core.V3(max(d.bmax.X, v.Pos.X), max(d.bmax.Y, v.Pos.Y), max(d.bmax.Z, v.Pos.Z))
	}
}

// Bytes is how much is uploaded, for who spreads that over several frames.
func (d *MeshData) Bytes() int {
	if d == nil {
		return 0
	}
	return len(d.verts)*int(unsafe.Sizeof(Vertex3D{})) + 4*(len(d.idx)+len(d.shadow))
}

// Upload makes the mesh, nil of nil.
func (r *Renderer3D) Upload(d *MeshData) *Mesh {
	if d == nil {
		return nil
	}
	vb := r.device.CreateBuffer(gpu.BufferVertex|gpu.BufferCopyDst, len(d.verts)*int(unsafe.Sizeof(Vertex3D{})))
	r.queue.WriteBuffer(vb, 0, unsafe.Slice((*byte)(unsafe.Pointer(&d.verts[0])), len(d.verts)*int(unsafe.Sizeof(Vertex3D{}))))
	m := &Mesh{vbuf: vb, ibuf: r.indexBuffer(d.idx), indices: len(d.idx), verts: d.verts, idx: d.idx,
		joints: d.joints, weights: d.weights, bmin: d.bmin, bmax: d.bmax, lines: d.lines}
	if d.lines {
		m.indices &^= 1
	}
	if d.shadow != nil {
		m.sbuf = r.indexBuffer(d.shadow)
	}
	return m
}

func (r *Renderer3D) indexBuffer(idx []uint32) *gpu.Buffer {
	b := r.device.CreateBuffer(gpu.BufferIndex|gpu.BufferCopyDst, len(idx)*4)
	r.queue.WriteBuffer(b, 0, unsafe.Slice((*byte)(unsafe.Pointer(&idx[0])), len(idx)*4))
	return b
}
