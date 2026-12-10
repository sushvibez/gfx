package render

import (
	"math"
	"unsafe"

	"github.com/sushvibez/gfx/gpu"
)

// shadowIndices is indices with every index replaced by the first vertex
// that the depth-only vertex stages cannot tell from it: the same position
// to the bit, and for a skinned mesh (joints and weights as long as verts)
// the same joints and weights. Vertices split for a hard normal or a UV
// seam fall together again, so a depth pass transforms each position once.
// unique is the number of different vertices the result names, before the
// number indices names.
func shadowIndices(verts []Vertex3D, indices []uint32, joints [][4]uint16, weights [][4]float32) (out []uint32, before, unique int) {
	skinned := len(joints) == len(verts) && len(weights) == len(verts)
	same := func(a, b uint32) bool {
		pa, pb := verts[a].Pos, verts[b].Pos
		if math.Float32bits(pa.X) != math.Float32bits(pb.X) || math.Float32bits(pa.Y) != math.Float32bits(pb.Y) ||
			math.Float32bits(pa.Z) != math.Float32bits(pb.Z) {
			return false
		}
		if !skinned {
			return true
		}
		if joints[a] != joints[b] {
			return false
		}
		for k := 0; k < 4; k++ {
			if math.Float32bits(weights[a][k]) != math.Float32bits(weights[b][k]) {
				return false
			}
		}
		return true
	}
	hash := func(v uint32) uint32 {
		p := verts[v].Pos
		h := math.Float32bits(p.X)*0x9E3779B1 ^ bitsRot(math.Float32bits(p.Y)*0x85EBCA77, 13) ^ bitsRot(math.Float32bits(p.Z)*0xC2B2AE3D, 23)
		if skinned {
			for k := 0; k < 4; k++ {
				h = (h^uint32(joints[v][k]))*0x01000193 ^ math.Float32bits(weights[v][k])*0x27D4EB2F
			}
		}
		h ^= h >> 15
		h *= 0x2C1B3C6D
		return h ^ h>>12
	}

	// An open table of vertex numbers (+1; 0 is empty), at most half full.
	size := 16
	for size < 2*len(verts) {
		size *= 2
	}
	table := make([]uint32, size)
	// first[v]: the vertex that stands for v (+1; 0: not looked up yet):
	// of each group, the one an index names first.
	first := make([]uint32, len(verts))
	out = make([]uint32, len(indices))
	for i, v := range indices {
		if int(v) >= len(verts) {
			out[i] = v
			continue
		}
		if first[v] == 0 {
			before++
			slot := hash(v) & uint32(size-1)
			for {
				u := table[slot]
				if u == 0 {
					table[slot] = v + 1
					first[v] = v + 1
					unique++
					break
				}
				if same(u-1, v) {
					first[v] = u
					break
				}
				slot = (slot + 1) & uint32(size-1)
			}
		}
		out[i] = first[v] - 1
	}
	return out, before, unique
}

func bitsRot(x uint32, k uint) uint32 { return x<<k | x>>(32-k) }

// newShadowIndexBuffer uploads a mesh's shadow indices, or returns nil when
// they name as many vertices as its own indices do (nothing is split: a
// smooth mesh without seams), where a second buffer would buy nothing. It
// costs four bytes per index of GPU memory; nothing is kept on the CPU.
func (r *Renderer3D) newShadowIndexBuffer(verts []Vertex3D, indices []uint32, joints [][4]uint16, weights [][4]float32) *gpu.Buffer {
	if len(indices) < 3 {
		return nil
	}
	idx, before, unique := shadowIndices(verts, indices, joints, weights)
	if unique >= before {
		return nil
	}
	b := r.device.CreateBuffer(gpu.BufferIndex|gpu.BufferCopyDst, len(idx)*4)
	r.queue.WriteBuffer(b, 0, unsafe.Slice((*byte)(unsafe.Pointer(&idx[0])), len(idx)*4))
	return b
}
