package gltf

import (
	"bytes"
	"fmt"
	"image/color"
	"testing"
)

// sharedImageGLB is a GLB with two images embedded as buffer views and four
// textures: 0 and 1 both read image 0, 2 and 3 both read image 1. Materials
// "a" and "b" share texture 0 as base colour, "c" reads the same image
// through texture 1, and "orm" uses image 1 for both metallic-roughness and
// occlusion (through two textures, as exporters write it).
func sharedImageGLB() []byte {
	var bin bytes.Buffer
	albedo := pngOf(color.RGBA{200, 100, 50, 255})
	orm := pngOf(color.RGBA{128, 64, 32, 255})
	bin.Write(albedo)
	bin.Write(orm)
	doc := fmt.Sprintf(`{
"asset":{"version":"2.0"},
"buffers":[{"byteLength":%d}],
"bufferViews":[
 {"buffer":0,"byteOffset":0,"byteLength":%d},
 {"buffer":0,"byteOffset":%d,"byteLength":%d}],
"images":[{"bufferView":0,"mimeType":"image/png"},{"bufferView":1,"mimeType":"image/png"}],
"textures":[{"source":0},{"source":0},{"source":1},{"source":1}],
"materials":[
 {"name":"a","pbrMetallicRoughness":{"baseColorTexture":{"index":0}}},
 {"name":"b","pbrMetallicRoughness":{"baseColorTexture":{"index":0}}},
 {"name":"c","pbrMetallicRoughness":{"baseColorTexture":{"index":1}}},
 {"name":"orm","pbrMetallicRoughness":{"metallicRoughnessTexture":{"index":2}},"occlusionTexture":{"index":3}}]
}`, bin.Len(), len(albedo), len(albedo), len(orm))
	return packGLB(doc, bin.Bytes())
}

// An image is decoded once however many textures, materials and slots read
// it: every reference gets the same *image.RGBA. The renderer relies on the
// identity twice, to upload a shared image once and to recognise an ORM map
// (metallic-roughness and occlusion in one image) without repacking it.
func TestSharedImageDecodedOnce(t *testing.T) {
	doc, err := Parse(sharedImageGLB(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(doc.Materials) != 4 {
		t.Fatalf("materials = %d, want 4", len(doc.Materials))
	}
	a, b, c, orm := doc.Materials[0], doc.Materials[1], doc.Materials[2], doc.Materials[3]
	if a.Image == nil || orm.MetallicRoughnessImage == nil || orm.OcclusionImage == nil {
		t.Fatal("an image did not decode")
	}
	if a.Image != b.Image {
		t.Error("two materials on one texture got separate decodes")
	}
	if a.Image != c.Image {
		t.Error("two textures on one image got separate decodes")
	}
	if orm.MetallicRoughnessImage != orm.OcclusionImage {
		t.Error("metallic-roughness and occlusion on one image got separate decodes")
	}
	if a.Image == orm.MetallicRoughnessImage {
		t.Error("different images share a decode")
	}
	if got := a.Image.RGBAAt(0, 0); got != (color.RGBA{200, 100, 50, 255}) {
		t.Errorf("albedo texel = %v", got)
	}
	if got := orm.OcclusionImage.RGBAAt(0, 0); got != (color.RGBA{128, 64, 32, 255}) {
		t.Errorf("orm texel = %v", got)
	}
}
