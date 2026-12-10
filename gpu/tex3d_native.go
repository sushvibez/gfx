//go:build !js

package gpu

import (
	"runtime"
	"unsafe"
)

// TextureStorageBinding lets a compute shader write the texture
// (texture_storage_2d / texture_storage_3d).
const TextureStorageBinding TextureUsage = 0x08

const (
	dimension3D     = 0x3 // WGPUTextureDimension_3D
	viewDimension3D = 0x6 // WGPUTextureViewDimension_3D
)

// CreateTexture3D allocates a volume texture of width×height×depth texels
// (one mip level): a noise volume a shader samples with three
// coordinates, a lookup table over three parameters.
func (d *Device) CreateTexture3D(width, height, depth int, format TextureFormat, usage TextureUsage) *Texture {
	desc := textureDescriptor{
		usage:         uint64(usage),
		dimension:     dimension3D,
		size:          extent3D{uint32(width), uint32(height), uint32(depth)},
		format:        uint32(format),
		mipLevelCount: 1,
		sampleCount:   1,
	}
	return d.newTexture(&desc, format)
}

// CreateView3D returns a texture_3d view of a volume texture.
func (t *Texture) CreateView3D() *TextureView {
	desc := textureViewDescriptor{
		dimension:       viewDimension3D,
		mipLevelCount:   1,
		arrayLayerCount: 1,
		aspect:          aspectAll,
	}
	return &TextureView{wgpuTextureCreateView(t.h, unsafe.Pointer(&desc))}
}

// WriteTexture3D uploads a whole volume: tightly packed texels, depth
// slices of height rows of width texels, in the texture's own format.
func (q *Queue) WriteTexture3D(t *Texture, width, height, depth int, data []byte) {
	countUpload(len(data))
	if len(data) == 0 {
		return
	}
	noteTextureUpload(len(data))
	// In bands of at most writeChunk bytes, as WriteTextureRows does (a
	// larger staging write takes wgpu-native's slow dedicated path).
	rowBytes := width * max(1, t.bpt)
	rowsPer := max(1, writeChunk/max(1, rowBytes))
	for z := 0; z < depth; z++ {
		slice := data[z*height*rowBytes:]
		for r := 0; r < height; r += rowsPer {
			n := min(rowsPer, height-r)
			dst := imageCopyTexture{texture: t.h, aspect: aspectAll, origin: origin3D{0, uint32(r), uint32(z)}}
			layout := textureDataLayout{bytesPerRow: uint32(rowBytes), rowsPerImage: uint32(n)}
			ext := extent3D{uint32(width), uint32(n), 1}
			wgpuQueueWriteTexture(q.h, &dst, unsafe.Pointer(&slice[r*rowBytes]), uintptr(n*rowBytes), &layout, &ext)
			q.noteStaging(n * rowBytes)
		}
	}
	runtime.KeepAlive(data)
}
