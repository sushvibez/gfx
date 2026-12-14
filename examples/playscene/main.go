//go:build linux || windows

// Playscene saves a scene, loads it again and plays it: scene/play streams its
// models from cooked content, draws them at their nodes and lights them with
// the scene's lights. It needs no window.
//
//	go run ./playscene                  # writes playscene.png
//	go run ./playscene -out dir/x.png
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/chewxy/math32"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/content/stream"
	"github.com/sushvibez/gfx/core"
	"github.com/sushvibez/gfx/examples/internal/shot"
	"github.com/sushvibez/gfx/gpu"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/scene/play"
	"github.com/sushvibez/gfx/scene/scenefile"
)

const width, height = 960, 600

func main() {
	out := flag.String("out", "playscene.png", "the picture to write")
	flag.Parse()
	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "playscene:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	dir, err := os.MkdirTemp("", "playscene")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)

	pack, err := cook(dir)
	if err != nil {
		return err
	}
	file := filepath.Join(dir, "yard.scene.json")
	data, err := yard(pack).Encode()
	if err != nil {
		return err
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		return err
	}

	// From here on, what a game does.
	if data, err = os.ReadFile(file); err != nil {
		return err
	}
	doc, err := scenefile.Decode(data)
	if err != nil {
		return err
	}
	return shot.Render(width, height, 1, out, func(dev *gpu.Device, q *gpu.Queue, format gpu.TextureFormat) (func(*gpu.TextureView), error) {
		r3, err := render.New3D(dev, q, format)
		if err != nil {
			return nil, err
		}
		r3.SetShadowArea(core.V3(0, 0, 0), 8)
		s := play.New(nil)
		models := stream.New(&play.Models{Pack: pack, R3: r3}, stream.Go{}, stream.Limits{})
		d := play.NewDrawing(s, r3, models)
		if err := s.Add(doc, content.ID{}); err != nil {
			return nil, err
		}
		models.Settle(10 * time.Second) // a game would draw meanwhile

		depth := dev.CreateDepthTexture(width, height).CreateView()
		eye := core.V3(4.5, 3.2, 6.5)
		camera := core.Mat4Perspective(0.8, float32(width)/height, 0.1, 100).
			Mul(core.Mat4LookAt(eye, core.V3(0, 0.6, 0), core.V3(0, 1, 0)))
		return func(view *gpu.TextureView) {
			if err := s.Update(); err != nil {
				fmt.Fprintln(os.Stderr, "playscene:", err)
			}
			d.Draw(camera, eye)
			enc := dev.CreateCommandEncoder()
			if err := r3.Render(enc, view, depth, gpu.Color{R: 0.05, G: 0.07, B: 0.12, A: 1}); err != nil {
				fmt.Fprintln(os.Stderr, "playscene:", err)
			}
			q.Submit(enc.Finish())
		}, nil
	})
}

// cook cooks the slice example's meshes into dir.
func cook(dir string) (*content.Pack, error) {
	for _, src := range []string{"slice/content", "examples/slice/content", "../slice/content"} {
		if _, err := os.Stat(filepath.Join(src, "props", "crate.gltf")); err != nil {
			continue
		}
		out := filepath.Join(dir, "cooked")
		if _, err := content.Cook(src, out, content.Options{NoMetaWrite: true}); err != nil {
			return nil, err
		}
		return content.OpenPack(out)
	}
	return nil, fmt.Errorf("slice/content not found; run it from examples")
}

// yard is a heap of crates at dusk, under a lamp and a red spot light.
func yard(pack *content.Pack) *scenefile.Doc {
	mesh := func(source string) scenefile.Mesh {
		for _, e := range pack.Manifest().Entries {
			if e.Source == source {
				return scenefile.Mesh{Asset: e.ID}
			}
		}
		return scenefile.Mesh{Asset: content.PathID(source)} // play says it is missing
	}
	crate, lamp := mesh("props/crate.gltf"), mesh("props/lamp.gltf")
	d := &scenefile.Doc{}
	add := func(name string, parent content.ID, pos core.Vec3, rot core.Quat, scale core.Vec3, cs ...scenefile.Component) content.ID {
		id := content.PathID(name)
		d.Nodes = append(d.Nodes, scenefile.Node{ID: id, Name: name, Parent: parent, Pos: pos, Rot: rot, Scale: scale, Components: cs})
		return id
	}
	// A light shines along its node's -Z: tilt turns that down and yaw round.
	aim := func(yaw, tilt float32) core.Quat {
		return core.QuatAxisAngle(core.V3(0, 1, 0), yaw).Mul(core.QuatAxisAngle(core.V3(1, 0, 0), -tilt))
	}
	one, flat := core.V3(1, 1, 1), core.QuatIdentity()

	add("sun", content.ID{}, core.Vec3{}, aim(0.7, 0.6), one,
		scenefile.Light{Type: "sun", Color: [3]float32{0.5, 0.6, 1}, Intensity: 0.5})
	add("ground", content.ID{}, core.V3(0, -0.1, 0), flat, core.V3(14, 0.2, 14), crate)
	heap := add("heap", content.ID{}, core.Vec3{}, aim(0.3, 0), one)
	for i, p := range []core.Vec3{{X: -0.6, Y: 0.5}, {X: 0.6, Y: 0.5}, {Y: 1.5}} {
		add(fmt.Sprint("crate ", i), heap, p, aim(math32.Pi/16*float32(i), 0), one, crate)
	}
	post := add("lamp", content.ID{}, core.V3(-2.4, 1.2, 1.2), flat, core.V3(0.15, 2.4, 0.15), lamp)
	add("bulb", post, core.V3(0, 0.6, 0), flat, one,
		scenefile.Light{Type: "point", Color: [3]float32{1, 0.75, 0.4}, Intensity: 14, Range: 9})
	add("spot", content.ID{}, core.V3(3, 4, 1), aim(0.9, 1.1), one,
		scenefile.Light{Type: "spot", Color: [3]float32{1, 0.15, 0.1}, Intensity: 40, Range: 12})
	return d
}
