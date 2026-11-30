package content

import (
	"bytes"
	"image"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixture writes a small content tree: one glTF mesh referencing one PNG
// texture and one buffer, plus an unrelated image and a file no cooker
// takes.
func fixture(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for i := range img.Pix {
		img.Pix[i] = byte(i * 7)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	write(t, root, "textures/brick.png", b.Bytes())
	write(t, root, "textures/unused.png", b.Bytes()) // same bytes, another asset
	write(t, root, "meshes/box.bin", []byte{1, 2, 3, 4})
	write(t, root, "meshes/box.gltf", []byte(`{"asset":{"version":"2.0"},"buffers":[{"byteLength":4,"uri":"box.bin"}],`+
		`"images":[{"uri":"../textures/brick.png"},{"uri":"data:image/png;base64,AA=="}],"scene":0}`))
	write(t, root, "README.txt", []byte("not an asset"))
	return root
}

func write(t *testing.T, root, rel string, b []byte) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// tree reads every file under dir into rel → bytes.
func tree(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	out := map[string][]byte{}
	filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		b, _ := os.ReadFile(p)
		out[filepath.ToSlash(rel)] = b
		return nil
	})
	return out
}

func entry(t *testing.T, m *Manifest, src string) *Entry {
	t.Helper()
	for i := range m.Entries {
		if m.Entries[i].Source == src {
			return &m.Entries[i]
		}
	}
	t.Fatalf("no entry for %s", src)
	return nil
}

// Two clean cooks of the same sources (each a fresh checkout without
// .meta files) are byte-for-byte equal, outputs and manifest.
func TestTwoCleanCooksMatch(t *testing.T) {
	a, b := fixture(t), fixture(t)
	outA, outB := t.TempDir(), t.TempDir()
	ma, err := Cook(a, outA, Options{Profile: "desktop"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Cook(b, outB, Options{Profile: "desktop"}); err != nil {
		t.Fatal(err)
	}
	ta, tb := tree(t, outA), tree(t, outB)
	if len(ta) != len(tb) || len(ta) != 1+4 {
		t.Fatalf("cooked %d and %d files, want 5 (manifest + 4 assets)", len(ta), len(tb))
	}
	for p, x := range ta {
		if !bytes.Equal(x, tb[p]) {
			t.Fatalf("%s differs between two clean cooks", p)
		}
	}
	// The order is by source path, whatever the filesystem says.
	var srcs []string
	for _, e := range ma.Entries {
		srcs = append(srcs, e.Source)
	}
	if got := strings.Join(srcs, " "); got != "meshes/box.bin meshes/box.gltf textures/brick.png textures/unused.png" {
		t.Fatalf("manifest order: %s", got)
	}
	// The mesh depends on its buffer and texture and refers to them by ID.
	mesh, tex, buf := entry(t, ma, "meshes/box.gltf"), entry(t, ma, "textures/brick.png"), entry(t, ma, "meshes/box.bin")
	if len(mesh.Deps) != 2 || !(mesh.Deps[0] == tex.ID || mesh.Deps[1] == tex.ID) || !(mesh.Deps[0] == buf.ID || mesh.Deps[1] == buf.ID) {
		t.Fatalf("mesh deps %v, want the texture %s and the buffer %s", mesh.Deps, tex.ID, buf.ID)
	}
	cooked := string(ta[mesh.Outputs[0].Path])
	for _, want := range []string{"content:" + tex.ID.String(), "content:" + buf.ID.String(), "data:image/png;base64,AA=="} {
		if !strings.Contains(cooked, want) {
			t.Errorf("cooked mesh lacks %s: %s", want, cooked)
		}
	}
	// A manifest reads back.
	m2, err := ReadManifest(bytes.NewReader(ta["manifest.json"]))
	if err != nil || !bytes.Equal(m2.Encode(), ta["manifest.json"]) {
		t.Fatalf("manifest round trip: %v", err)
	}
	// The .meta files were written, with the path IDs.
	if b, err := os.ReadFile(MetaPath(filepath.Join(a, "textures", "brick.png"))); err != nil || !strings.Contains(string(b), PathID("textures/brick.png").String()) {
		t.Fatalf("meta: %s %v", b, err)
	}
}

// Renaming a source with its .meta keeps its ID, outputs and the hashes
// that depend on it; editing it keeps the ID and changes its source hash,
// its dependency hash and every dependent's, but no one else's.
func TestRenameAndEditRules(t *testing.T) {
	root := fixture(t)
	m0, err := Cook(root, t.TempDir(), Options{Profile: "desktop"})
	if err != nil {
		t.Fatal(err)
	}
	tex0, mesh0, unused0 := *entry(t, m0, "textures/brick.png"), *entry(t, m0, "meshes/box.gltf"), *entry(t, m0, "textures/unused.png")

	// Rename the texture with its .meta, and fix the mesh's reference.
	mv := func(from, to string) {
		if err := os.Rename(filepath.Join(root, from), filepath.Join(root, to)); err != nil {
			t.Fatal(err)
		}
	}
	mv("textures/brick.png", "textures/wall.png")
	mv("textures/brick.png.meta", "textures/wall.png.meta")
	gltf, _ := os.ReadFile(filepath.Join(root, "meshes", "box.gltf"))
	write(t, root, "meshes/box.gltf", bytes.ReplaceAll(gltf, []byte("brick.png"), []byte("wall.png")))
	m1, err := Cook(root, t.TempDir(), Options{Profile: "desktop"})
	if err != nil {
		t.Fatal(err)
	}
	tex1, mesh1 := entry(t, m1, "textures/wall.png"), entry(t, m1, "meshes/box.gltf")
	if tex1.ID != tex0.ID || tex1.DepsHash != tex0.DepsHash || tex1.Outputs[0] != tex0.Outputs[0] {
		t.Fatalf("rename changed the texture: %+v → %+v", tex0, *tex1)
	}
	if mesh1.ID != mesh0.ID {
		t.Fatal("the mesh's ID changed")
	}
	// The mesh source changed (its uri), so its source hash did, but its
	// cooked file refers to IDs and is the same.
	if mesh1.Outputs[0].Hash != mesh0.Outputs[0].Hash {
		t.Fatal("renaming a dependency changed the cooked mesh")
	}

	// Edit the texture: same ID, new source and dependency hash, and the
	// mesh's dependency hash follows; the unrelated image does not.
	b, _ := os.ReadFile(filepath.Join(root, "textures", "wall.png"))
	b = append(b[:len(b):len(b)], 0) // trailing byte after IEND: different file
	write(t, root, "textures/wall.png", b)
	m2, err := Cook(root, t.TempDir(), Options{Profile: "desktop"})
	if err != nil {
		t.Fatal(err)
	}
	tex2, mesh2, unused2 := entry(t, m2, "textures/wall.png"), entry(t, m2, "meshes/box.gltf"), entry(t, m2, "textures/unused.png")
	if tex2.ID != tex0.ID || tex2.SourceHash == tex1.SourceHash || tex2.DepsHash == tex1.DepsHash {
		t.Fatalf("edit: %+v", *tex2)
	}
	if mesh2.DepsHash == mesh1.DepsHash {
		t.Fatal("editing a dependency did not invalidate the mesh")
	}
	if unused2.DepsHash != unused0.DepsHash {
		t.Fatal("editing one image invalidated an unrelated one")
	}
	// The profile is part of every dependency hash.
	m3, err := Cook(root, t.TempDir(), Options{Profile: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if entry(t, m3, "textures/unused.png").DepsHash == unused2.DepsHash {
		t.Fatal("the profile is not in the dependency hash")
	}
}

func TestCookErrors(t *testing.T) {
	t.Run("copied meta", func(t *testing.T) {
		root := fixture(t)
		if _, err := Cook(root, t.TempDir(), Options{}); err != nil {
			t.Fatal(err)
		}
		m, _ := os.ReadFile(MetaPath(filepath.Join(root, "textures", "brick.png")))
		write(t, root, "textures/unused.png.meta", m)
		_, err := Cook(root, t.TempDir(), Options{})
		if err == nil || !strings.Contains(err.Error(), "textures/brick.png and textures/unused.png have the same content ID") {
			t.Fatalf("duplicate ID: %v", err)
		}
	})
	t.Run("missing dependency", func(t *testing.T) {
		root := fixture(t)
		os.Remove(filepath.Join(root, "meshes", "box.bin"))
		_, err := Cook(root, t.TempDir(), Options{})
		if err == nil || !strings.Contains(err.Error(), "meshes/box.gltf depends on meshes/box.bin") {
			t.Fatalf("missing dependency: %v", err)
		}
	})
	t.Run("uri leaves the root", func(t *testing.T) {
		root := fixture(t)
		write(t, root, "meshes/box.gltf", []byte(`{"images":[{"uri":"../../secret.png"}]}`))
		_, err := Cook(root, t.TempDir(), Options{})
		if err == nil || !strings.Contains(err.Error(), "leaves the content root") {
			t.Fatalf("escaping uri: %v", err)
		}
	})
	t.Run("bad meta", func(t *testing.T) {
		root := fixture(t)
		write(t, root, "textures/brick.png.meta", []byte(`{"version":1,"id":"xyz"}`))
		_, err := Cook(root, t.TempDir(), Options{})
		if err == nil || !strings.Contains(err.Error(), "brick.png.meta") {
			t.Fatalf("bad meta: %v", err)
		}
	})
	t.Run("no meta write", func(t *testing.T) {
		root := fixture(t)
		if _, err := Cook(root, t.TempDir(), Options{NoMetaWrite: true}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(MetaPath(filepath.Join(root, "textures", "brick.png"))); err == nil {
			t.Fatal("NoMetaWrite wrote a .meta")
		}
	})
	t.Run("manifest version", func(t *testing.T) {
		if _, err := ReadManifest(strings.NewReader(`{"version":2,"profile":"","entries":[]}`)); err == nil || !strings.Contains(err.Error(), "version 2") {
			t.Fatalf("future manifest: %v", err)
		}
	})
}

func TestIDsAndPaths(t *testing.T) {
	if PathID(`textures\brick.png`) != PathID("textures/brick.png") || PathID("./a/../textures/brick.png") != PathID("textures/brick.png") {
		t.Fatal("path IDs depend on the spelling of the path")
	}
	id := PathID("x")
	back, err := ParseID(id.String())
	if err != nil || back != id {
		t.Fatalf("ParseID: %v", err)
	}
	for _, bad := range []string{"", "zz", strings.Repeat("0", 32), strings.Repeat("a", 31)} {
		if _, err := ParseID(bad); err == nil {
			t.Errorf("ParseID(%q) accepted", bad)
		}
	}
}

// An asset's own ID is part of its dependency digest: the same bytes under
// a new identity are not the same cooked asset (review G-07 r1).
func TestCookDigestCoversOwnID(t *testing.T) {
	root := t.TempDir()
	write(t, root, "data/a.bin", []byte{9, 9})
	before, err := Cook(root, t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "data/a.bin.meta", []byte(`{"version":1,"id":"`+PathID("elsewhere/a.bin").String()+`"}`))
	after, err := Cook(root, t.TempDir(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if b, a := entry(t, before, "data/a.bin"), entry(t, after, "data/a.bin"); b.ID == a.ID || b.DepsHash == a.DepsHash {
		t.Errorf("a new ID kept the digest: before %v %v, after %v %v", b.ID, b.DepsHash, a.ID, a.DepsHash)
	}
}
