//go:build linux || windows || js

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/scene/play"
	"github.com/sushvibez/gfx/scene/scenefile"
)

// The built-in scene's meshes: the slice example's, which carry no .meta
// files, so a cook names them by their paths.
var (
	crateMesh = scenefile.Mesh{Asset: content.PathID("props/crate.gltf")}
	lampMesh  = scenefile.Mesh{Asset: content.PathID("props/lamp.gltf")}
)

// openContent cooks a content folder into a temporary one and opens the
// pack; src "" looks for the slice example's. done removes the cooked copy.
func openContent(src string) (pack *content.Pack, done func(), err error) {
	if src == "" {
		for _, dir := range []string{"slice/content", "examples/slice/content", "../slice/content"} {
			if _, err := os.Stat(filepath.Join(dir, "props", "crate.gltf")); err == nil {
				src = dir
				break
			}
		}
		if src == "" {
			return nil, func() {}, errors.New("slice/content not found; run from examples or give -content")
		}
	}
	tmp, err := os.MkdirTemp("", "sceneeditor")
	if err != nil {
		return nil, func() {}, err
	}
	done = func() { os.RemoveAll(tmp) }
	out := filepath.Join(tmp, "cooked")
	if _, err := content.Cook(src, out, content.Options{NoMetaWrite: true}); err != nil {
		done()
		return nil, func() {}, fmt.Errorf("cooking %s: %w", src, err)
	}
	if pack, err = content.OpenPack(out); err != nil {
		done()
		return nil, func() {}, err
	}
	return pack, done, nil
}

// noContent loads no models: without a pack every mesh is missing, and the
// scene draws a marker for each.
type noContent struct{ play.Models }

func (noContent) Read(context.Context, content.ID) ([]byte, error) {
	return nil, errors.New("no content pack")
}
