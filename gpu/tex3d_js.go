//go:build js

package gpu

import "syscall/js"

// TextureStorageBinding lets a compute shader write the texture
// (texture_storage_2d / texture_storage_3d).
const TextureStorageBinding TextureUsage = 0x08

// CreateTexture3D allocates a volume texture of width×height×depth texels
// (one mip level).
func (d *Device) CreateTexture3D(width, height, depth int, format TextureFormat, usage TextureUsage) *Texture {
	v := d.v.Call("createTexture", map[string]any{
		"size":      []any{width, height, depth},
		"dimension": "3d",
		"format":    string(format),
		"usage":     int(usage),
	})
	return d.newTexture(v, width, height, depth, 1, 1, format)
}

// CreateView3D returns a texture_3d view of a volume texture.
func (t *Texture) CreateView3D() *TextureView {
	return &TextureView{t.v.Call("createView", map[string]any{"dimension": "3d"})}
}

// WriteTexture3D uploads a whole volume: tightly packed texels, depth
// slices of height rows of width texels, in the texture's own format.
func (q *Queue) WriteTexture3D(t *Texture, width, height, depth int, data []byte) {
	countUpload(len(data))
	if len(data) == 0 {
		return
	}
	noteTextureUpload(len(data))
	u8 := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(u8, data)
	q.v.Call("writeTexture",
		map[string]any{"texture": t.v},
		u8,
		map[string]any{"bytesPerRow": width * max(1, t.bpt), "rowsPerImage": height},
		[]any{width, height, depth})
}
