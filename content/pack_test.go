package content

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cookIsolated cooks the fixture and copies only the output into a fresh
// directory, the way a package ships it, with no source tree around.
func cookIsolated(t *testing.T) (string, *Manifest) {
	t.Helper()
	root, out := fixture(t), t.TempDir()
	m, err := Cook(root, out, Options{Profile: "desktop"})
	if err != nil {
		t.Fatal(err)
	}
	pkg := t.TempDir()
	for p, b := range tree(t, out) {
		dst := filepath.Join(pkg, filepath.FromSlash(p))
		os.MkdirAll(filepath.Dir(dst), 0o755)
		os.WriteFile(dst, b, 0o644)
	}
	return pkg, m
}

// Roadmap G-09: a packaged fixture loads from an isolated directory by
// content ID, the mesh's references resolving to its texture and buffer.
func TestPackLoadsIsolated(t *testing.T) {
	pkg, m := cookIsolated(t)
	p, err := OpenPack(pkg)
	if err != nil {
		t.Fatal(err)
	}
	mesh := entry(t, m, "meshes/box.gltf").ID
	if err := p.Require(mesh); err != nil {
		t.Fatal(err)
	}
	h, err := p.Acquire(mesh, "mesh.gltf")
	if err != nil {
		t.Fatal(err)
	}
	// Follow the cooked mesh's content: references to its dependencies.
	refs := 0
	for _, part := range strings.Split(string(h.Data), "content:")[1:] {
		id, err := ParseID(part[:32])
		if err != nil {
			t.Fatal(err)
		}
		dh, err := p.Acquire(id, "")
		if err != nil || len(dh.Data) == 0 {
			t.Fatalf("dependency %s: %v", id, err)
		}
		dh.Release()
		refs++
	}
	if refs != 2 {
		t.Fatalf("the mesh referenced %d assets, want its texture and buffer", refs)
	}
	// Ownership: one copy per output while held, gone when released.
	h2, _ := p.Acquire(mesh, "mesh.gltf")
	if live := p.Live(); len(live) != 1 || live[mesh.String()+"/mesh.gltf"] != 2 {
		t.Fatalf("live %v, want the mesh held twice", live)
	}
	if &h.Data[0] != &h2.Data[0] {
		t.Fatal("a second Acquire read the output again instead of sharing it")
	}
	h.Release()
	h.Release() // twice is a no-op
	h2.Release()
	if live := p.Live(); len(live) != 0 {
		t.Fatalf("still held after every release: %v", live)
	}
}

// A missing required dependency fails with its ID and what needs it;
// missing optional data falls back.
func TestPackMissingData(t *testing.T) {
	pkg, m := cookIsolated(t)
	tex := entry(t, m, "textures/brick.png")
	os.Remove(filepath.Join(pkg, filepath.FromSlash(tex.Outputs[0].Path)))
	p, err := OpenPack(pkg)
	if err != nil {
		t.Fatal(err)
	}
	mesh := entry(t, m, "meshes/box.gltf")
	err = p.Require(mesh.ID)
	if !errors.Is(err, ErrMissing) || !strings.Contains(err.Error(), tex.ID.String()) || !strings.Contains(err.Error(), "needed by "+mesh.ID.String()) {
		t.Fatalf("Require: %v", err)
	}
	if _, err := p.Acquire(tex.ID, ""); !errors.Is(err, ErrMissing) || !strings.Contains(err.Error(), tex.ID.String()) {
		t.Fatalf("Acquire of the missing texture: %v", err)
	}
	fallback := []byte("checkerboard")
	if b, ok := p.LoadOptional(tex.ID, "", fallback); ok || string(b) != "checkerboard" {
		t.Fatalf("optional texture: %q %v", b, ok)
	}
	if b, ok := p.LoadOptional(PathID("nowhere"), "x", fallback); ok || string(b) != "checkerboard" {
		t.Fatal("an unknown optional asset did not fall back")
	}
	// A damaged output is refused, not used.
	unused := entry(t, m, "textures/unused.png")
	os.WriteFile(filepath.Join(pkg, filepath.FromSlash(unused.Outputs[0].Path)), []byte("tampered"), 0o644)
	if _, err := p.Acquire(unused.ID, ""); !errors.Is(err, ErrMissing) || !strings.Contains(err.Error(), "does not match the manifest") {
		t.Fatalf("damaged output: %v", err)
	}
	// An asset not in the pack, and a pack with no manifest.
	if err := p.Require(PathID("nowhere")); !errors.Is(err, ErrMissing) {
		t.Fatalf("unknown asset: %v", err)
	}
	if _, err := OpenPack(t.TempDir()); !errors.Is(err, ErrMissing) {
		t.Fatalf("no manifest: %v", err)
	}
}
