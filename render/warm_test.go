//go:build !js

package render

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render/gltf"
)

// splitGLB turns the G3-02 chain.glb into a .gltf with an external
// .bin — the form the content cooker takes.
func splitGLB(t *testing.T, glb []byte) (js, bin []byte) {
	t.Helper()
	le := binary.LittleEndian
	jl := le.Uint32(glb[12:])
	js = glb[20 : 20+jl]
	bl := le.Uint32(glb[20+jl:])
	bin = glb[28+jl : 28+jl+bl]
	var doc map[string]any
	if err := json.Unmarshal(bytes.TrimRight(js, " "), &doc); err != nil {
		t.Fatal(err)
	}
	doc["buffers"].([]any)[0].(map[string]any)["uri"] = "chain.bin"
	js, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return js, bin
}

// cookedChain cooks the chain fixture as content and returns the
// manifest and a reader of the cooked outputs.
func cookedChain(t *testing.T) (*content.Manifest, func(string) ([]byte, error)) {
	glb, err := os.ReadFile("fbx/testdata/chain.glb")
	if err != nil {
		t.Fatal(err)
	}
	js, bin := splitGLB(t, glb)
	root, out := t.TempDir(), t.TempDir()
	for name, b := range map[string][]byte{"chars/chain.gltf": js, "chars/chain.bin": bin} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m, err := content.Cook(root, out, content.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return m, func(p string) ([]byte, error) { return os.ReadFile(filepath.Join(out, filepath.FromSlash(p))) }
}

// TestWarmFromManifest (roadmap G3-06): warming from the cooked manifest
// builds the skinned pipeline the character needs before play, and its
// first draw then builds nothing on the render path. A variant nothing
// declared (the same character made double-sided) is built on the render
// path once, and says so in a way that names what to declare.
func TestWarmFromManifest(t *testing.T) {
	if !GPUSkinning {
		t.Skip("GPU skinning is off")
	}
	dev, q := headlessDevice(t)
	r, err := New3D(dev, q, gpu.FormatRGBA8Unorm)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Release()
	var events []PipelineEvent
	r.OnPipeline = func(e PipelineEvent) { events = append(events, e) }

	m, read := cookedChain(t)
	vs, err := r.WarmFromManifest(m, read)
	if err != nil {
		t.Fatal(err)
	}
	want := MaterialVariant{Skinned: true}
	if len(vs) != 1 || vs[0] != want {
		t.Fatalf("declared variants %v, want [%v]", vs, want)
	}
	if warm, onPath := r.PipelineCounts(); warm != 2 || onPath != 0 { // material + base skinned
		t.Fatalf("after warming: %d warm, %d on the render path", warm, onPath)
	}

	// The cooked mesh, drawn: nothing built on the render path.
	e := m.Entries[0]
	for _, x := range m.Entries {
		if x.Kind == "mesh" {
			e = x
		}
	}
	data, err := read(e.Outputs[0].Path)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Parse(data, func(uri string) ([]byte, error) {
		id, err := content.ParseID(strings.TrimPrefix(uri, "content:"))
		if err != nil {
			return nil, err
		}
		return read(m.Find(id).Outputs[0].Path)
	})
	if err != nil {
		t.Fatal(err)
	}
	frame := func(doc *gltf.Document) {
		model, err := r.BuildModel(doc)
		if err != nil {
			t.Fatal(err)
		}
		target := dev.CreateRenderTexture(32, 32, gpu.FormatRGBA8Unorm)
		defer target.Release()
		view := target.CreateView()
		defer view.Release()
		depth := dev.CreateDepthTexture(32, 32)
		defer depth.Release()
		dview := depth.CreateView()
		defer dview.Release()
		eye := core.V3(0, 1.5, 5)
		r.Begin(core.Mat4Perspective(1, 1, 0.1, 50).Mul(core.Mat4LookAt(eye, core.V3(0, 1.5, 0), core.V3(0, 1, 0))), core.V3(0, -1, 0), eye)
		model.Draw(r, core.Mat4Identity())
		enc := dev.CreateCommandEncoder()
		if err := r.Render(enc, view, dview, gpu.Color{A: 1}); err != nil {
			t.Fatal(err)
		}
		q.Submit(enc.Finish())
	}
	frame(doc)
	if _, onPath := r.PipelineCounts(); onPath != 0 {
		t.Errorf("the declared character's first draw built %d pipelines on the render path: %v", onPath, events)
	}

	// Undeclared: the same character double-sided, with a normal map (so
	// it draws through the material pipelines).
	doc.Materials[0].DoubleSided = true
	doc.Materials[0].NormalImage = doc.Materials[0].Image
	frame(doc)
	frame(doc) // built once
	if _, onPath := r.PipelineCounts(); onPath != 1 {
		t.Fatalf("an undeclared variant built %d pipelines on the render path, want 1", onPath)
	}
	last := events[len(events)-1]
	if last.Warm || last.Pass != "material" || last.Variant != (MaterialVariant{DoubleSided: true, Skinned: true}) ||
		!strings.Contains(last.String(), "not declared") || !strings.Contains(last.String(), "double-sided skinned") {
		t.Errorf("event %+v: %q", last, last)
	}
}
