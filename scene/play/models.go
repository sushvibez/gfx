package play

import (
	"context"
	"fmt"
	"image"
	"strings"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/gltf"
)

// Models is a content/stream.Loader of cooked meshes: what its streamer holds
// are *render.Model. Reading and parsing run on the streamer's workers,
// building the model on the goroutine that pumps it.
type Models struct {
	Pack *content.Pack
	R3   *render.Renderer3D
}

// Read reads a mesh's glTF file. The files it refers to are read by Decode.
func (l *Models) Read(_ context.Context, id content.ID) ([]byte, error) {
	return l.Pack.Read(id, "")
}

// Decode parses a glTF file and what it refers to.
func (l *Models) Decode(_ content.ID, data []byte) (any, int64, error) {
	doc, err := ParseMesh(l.Pack, data)
	if err != nil {
		return nil, 0, err
	}
	return doc, uploadSize(doc), nil
}

// Upload makes the model.
func (l *Models) Upload(_ content.ID, doc any) (any, error) {
	return l.R3.BuildModel(doc.(*gltf.Document))
}

// Free releases the model.
func (l *Models) Free(_ content.ID, model any) { model.(*render.Model).Release() }

// Fallback is nil: a mesh on its way is not there yet.
func (l *Models) Fallback(content.ID) any { return nil }

// ParseMesh parses a cooked glTF file, its content:<id> references read from
// the pack. Any goroutine may call it.
func ParseMesh(p *content.Pack, data []byte) (*gltf.Document, error) {
	return gltf.Parse(data, func(uri string) ([]byte, error) {
		ref, ok := strings.CutPrefix(uri, "content:")
		if !ok {
			return nil, fmt.Errorf("play: %q is not a content reference", uri)
		}
		id, err := content.ParseID(ref)
		if err != nil {
			return nil, err
		}
		return p.Read(id, "")
	})
}

// uploadSize is about how many bytes a document takes on the GPU.
func uploadSize(doc *gltf.Document) int64 {
	var size int64
	for _, m := range doc.Meshes {
		for _, p := range m.Primitives {
			size += int64(len(p.Positions))*48 + int64(len(p.Indices))*4
		}
	}
	seen := map[*image.RGBA]bool{nil: true} // materials share images
	for _, m := range doc.Materials {
		for _, im := range []*image.RGBA{m.Image, m.NormalImage, m.MetallicRoughnessImage, m.OcclusionImage, m.EmissiveImage} {
			if !seen[im] {
				seen[im] = true
				size += int64(len(im.Pix)) * 4 / 3 // with its smaller levels
			}
		}
	}
	return size
}
