package main

import (
	"bytes"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// tri writes a one-triangle glTF mesh with its .bin buffer.
func tri(t *testing.T, root, accessorCount string) {
	t.Helper()
	var b bytes.Buffer
	for _, v := range []float32{0, 0, 0, 1, 0, 0, 0, 1, 0} {
		binary.Write(&b, binary.LittleEndian, math.Float32bits(v))
	}
	os.MkdirAll(filepath.Join(root, "m"), 0o755)
	os.WriteFile(filepath.Join(root, "m", "tri.bin"), b.Bytes(), 0o644)
	doc := `{"asset":{"version":"2.0"},"buffers":[{"byteLength":36,"uri":"tri.bin"}],
"bufferViews":[{"buffer":0,"byteLength":36}],
"accessors":[{"bufferView":0,"componentType":5126,"count":` + accessorCount + `,"type":"VEC3","min":[0,0,0],"max":[1,1,0]}],
"meshes":[{"primitives":[{"attributes":{"POSITION":0}}]}],"nodes":[{"mesh":0}],"scenes":[{"nodes":[0]}],"scene":0}`
	os.WriteFile(filepath.Join(root, "m", "tri.gltf"), []byte(doc), 0o644)
}

func TestCookCLI(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	tri(t, root, "3")
	var o, e bytes.Buffer
	if code := run([]string{"-src", root, "-out", out, "-v"}, &o, &e); code != 0 {
		t.Fatalf("exit %d: %s", code, e.String())
	}
	if !strings.Contains(o.String(), "cooked m/tri.gltf") || !strings.Contains(o.String(), "2 assets (2 cooked, 0 reused)") {
		t.Fatalf("first cook output: %s", o.String())
	}
	manifest, _ := os.ReadFile(filepath.Join(out, "manifest.json"))

	o.Reset()
	if code := run([]string{"-src", root, "-out", out}, &o, &e); code != 0 || !strings.Contains(o.String(), "(0 cooked, 2 reused)") {
		t.Fatalf("second cook: %d %s", code, o.String())
	}

	// A mesh whose accessor reads past its buffer does not load: the cook
	// fails naming it, and the output stays as it was.
	tri(t, root, "4")
	o.Reset()
	e.Reset()
	if code := run([]string{"-src", root, "-out", out}, &o, &e); code != 1 {
		t.Fatalf("a broken mesh cooked (exit %d): %s", code, o.String())
	}
	if !strings.Contains(e.String(), "m/tri.gltf") || !strings.Contains(e.String(), "nothing written") {
		t.Fatalf("error output: %s", e.String())
	}
	if now, _ := os.ReadFile(filepath.Join(out, "manifest.json")); !bytes.Equal(now, manifest) {
		t.Fatal("a failed cook changed the manifest")
	}
	if code := run([]string{"-src", root}, &o, &e); code != 2 {
		t.Fatalf("missing -out: exit %d", code)
	}
}

// A particle emitter source (roadmap G3-30) is cooked by the tool as an
// emitter, and one that would not load fails the cook by name.
func TestCookCLIEmitter(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	os.MkdirAll(filepath.Join(root, "fx"), 0o755)
	src := filepath.Join(root, "fx", "sparks.emitter.json")
	os.WriteFile(src, []byte(`{"version": 1, "rate": 900, "kind": "glow", "boundsLo": [-1, 0, -1], "boundsHi": [1, 2, 1]}`), 0o644)
	var o, e bytes.Buffer
	if code := run([]string{"-src", root, "-out", out, "-v"}, &o, &e); code != 0 {
		t.Fatalf("exit %d: %s", code, e.String())
	}
	manifest, _ := os.ReadFile(filepath.Join(out, "manifest.json"))
	if !strings.Contains(o.String(), "cooked fx/sparks.emitter.json") || !strings.Contains(string(manifest), `"kind": "emitter"`) ||
		!strings.Contains(string(manifest), `/emitter.json"`) {
		t.Fatalf("the cook: %s\n%s", o.String(), manifest)
	}
	os.WriteFile(src, []byte(`{"version": 1, "rate": 900, "boundsLo": [1, 0, 0], "boundsHi": [-1, 2, 1]}`), 0o644)
	o.Reset()
	if code := run([]string{"-src", root, "-out", out}, &o, &e); code != 1 ||
		!strings.Contains(e.String(), "fx/sparks.emitter.json") || !strings.Contains(e.String(), "the bounds are inverted") {
		t.Fatalf("inverted bounds: exit %d: %s", code, e.String())
	}
	if after, _ := os.ReadFile(filepath.Join(out, "manifest.json")); !bytes.Equal(after, manifest) {
		t.Fatal("the failed cook changed the manifest")
	}
}
