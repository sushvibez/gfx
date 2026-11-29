package content

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	_ "image/jpeg" // ImageCooker decodes what it cooks
	_ "image/png"
	"path"
	"strings"
)

// ImageCooker cooks PNG and JPEG images as they are (a later version can
// transcode, mip and compress per profile).
type ImageCooker struct{}

func (ImageCooker) Kind() string { return "image" }
func (ImageCooker) Name() string { return "image" }
func (ImageCooker) Version() int { return 1 }
func (ImageCooker) Match(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".png", ".jpg", ".jpeg":
		return true
	}
	return false
}
func (ImageCooker) Deps(Asset) ([]string, error) { return nil, nil }
func (ImageCooker) Cook(a Asset) (map[string][]byte, error) {
	// Decode it fully: a truncated or corrupt image fails here, at cook
	// time, not when a game loads it.
	if _, _, err := image.Decode(bytes.NewReader(a.Data)); err != nil {
		return nil, fmt.Errorf("not a decodable image: %w", err)
	}
	return map[string][]byte{"image" + strings.ToLower(path.Ext(a.Source)): a.Data}, nil
}

// BlobCooker cooks glTF .bin buffers as they are.
type BlobCooker struct{}

func (BlobCooker) Kind() string                 { return "blob" }
func (BlobCooker) Name() string                 { return "blob" }
func (BlobCooker) Version() int                 { return 1 }
func (BlobCooker) Match(rel string) bool        { return strings.EqualFold(path.Ext(rel), ".bin") }
func (BlobCooker) Deps(Asset) ([]string, error) { return nil, nil }
func (BlobCooker) Cook(a Asset) (map[string][]byte, error) {
	return map[string][]byte{"data.bin": a.Data}, nil
}

// GLTFCooker cooks a .gltf mesh: its external images and buffers are
// dependencies, and the cooked file refers to them by content ID
// ("content:<id>") instead of by path, so it survives renames of either.
// Embedded data: URIs stay as they are.
type GLTFCooker struct{}

func (GLTFCooker) Kind() string          { return "mesh" }
func (GLTFCooker) Name() string          { return "gltf" }
func (GLTFCooker) Version() int          { return 1 }
func (GLTFCooker) Match(rel string) bool { return strings.EqualFold(path.Ext(rel), ".gltf") }

func gltfRefs(doc map[string]any, fn func(entry map[string]any, uri string)) {
	for _, list := range []string{"images", "buffers"} {
		items, _ := doc[list].([]any)
		for _, it := range items {
			e, ok := it.(map[string]any)
			if !ok {
				continue
			}
			uri, _ := e["uri"].(string)
			if uri == "" || strings.HasPrefix(uri, "data:") {
				continue
			}
			fn(e, uri)
		}
	}
}

func decodeGLTF(b []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber() // numbers pass through unchanged
	var doc map[string]any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("not a glTF JSON document: %w", err)
	}
	return doc, nil
}

func (GLTFCooker) Deps(a Asset) ([]string, error) {
	doc, err := decodeGLTF(a.Data)
	if err != nil {
		return nil, err
	}
	var deps []string
	var bad error
	gltfRefs(doc, func(_ map[string]any, uri string) {
		if strings.Contains(uri, "://") || strings.HasPrefix(uri, "/") {
			bad = fmt.Errorf("uri %q is not relative", uri)
			return
		}
		p := path.Join(path.Dir(a.Source), uri)
		if strings.HasPrefix(p, "../") || p == ".." {
			bad = fmt.Errorf("uri %q leaves the content root", uri)
			return
		}
		deps = append(deps, p)
	})
	return deps, bad
}

func (GLTFCooker) Cook(a Asset) (map[string][]byte, error) {
	doc, err := decodeGLTF(a.Data)
	if err != nil {
		return nil, err
	}
	gltfRefs(doc, func(e map[string]any, uri string) {
		e["uri"] = "content:" + a.IDOf(path.Join(path.Dir(a.Source), uri)).String()
	})
	out, err := json.Marshal(doc) // map keys sorted: deterministic
	if err != nil {
		return nil, err
	}
	return map[string][]byte{"mesh.gltf": out}, nil
}

// DataCooker cooks game data files (.json, .csv, .tsv) as they are:
// levels, replays, tables. The output keeps the extension ("data.json").
// Plain .txt is left alone (READMEs and notes are not content).
type DataCooker struct{}

func (DataCooker) Kind() string { return "data" }
func (DataCooker) Name() string { return "data" }
func (DataCooker) Version() int { return 1 }
func (DataCooker) Match(rel string) bool {
	switch strings.ToLower(path.Ext(rel)) {
	case ".json", ".csv", ".tsv":
		return true
	}
	return false
}
func (DataCooker) Deps(Asset) ([]string, error) { return nil, nil }
func (DataCooker) Cook(a Asset) (map[string][]byte, error) {
	return map[string][]byte{"data" + strings.ToLower(path.Ext(a.Source)): a.Data}, nil
}
