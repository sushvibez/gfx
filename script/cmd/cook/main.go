// Cook turns a directory of source assets into cooked outputs and a
// manifest (roadmap G-08; the format is package content's):
//
//	go run github.com/sushvibez/gfx/script/cmd/cook -src assets -out build/cooked [-profile desktop] [-full] [-v]
//
// It is incremental: an asset whose dependency hash and outputs are
// unchanged since the last cook into -out is reused. Every source is
// validated as it is cooked — images are decoded, glTF meshes parsed by
// the renderer's own loader with their buffers, particle emitters
// (*.emitter.json) read by the renderer's own decoder — and a cook is all or
// nothing: on any error it names the source, exits 1, and leaves -out as
// the last good cook wrote it.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"

	"github.com/sushvibez/gfx/content"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/gltf"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("cook", flag.ContinueOnError)
	fs.SetOutput(stderr)
	src := fs.String("src", "", "the source asset directory")
	out := fs.String("out", "", "the output directory")
	profile := fs.String("profile", "desktop", "the cook profile (part of every dependency hash)")
	full := fs.Bool("full", false, "cook everything, reusing nothing")
	verbose := fs.Bool("v", false, "list every asset cooked and reused")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *src == "" || *out == "" {
		fmt.Fprintln(stderr, "usage: cook -src dir -out dir [-profile name] [-full] [-v]")
		return 2
	}
	cookers := []content.Cooker{content.ImageCooker{}, validatedGLTF{root: *src}, content.BlobCooker{}, render.EmitterCooker{}}
	m, rep, err := content.CookReport(*src, *out, content.Options{Profile: *profile, Cookers: cookers, Full: *full})
	if err != nil {
		fmt.Fprintln(stderr, "cook:", err)
		fmt.Fprintln(stderr, "cook: nothing written;", *out, "is as the last good cook left it")
		return 1
	}
	if *verbose {
		for _, s := range rep.Cooked {
			fmt.Fprintln(stdout, "cooked", s)
		}
		for _, s := range rep.Reused {
			fmt.Fprintln(stdout, "reused", s)
		}
	}
	fmt.Fprintf(stdout, "cook: %d assets (%d cooked, %d reused), profile %s -> %s\n",
		len(m.Entries), len(rep.Cooked), len(rep.Reused), *profile, filepath.Join(*out, "manifest.json"))
	return 0
}

// validatedGLTF is content's glTF cooker that also parses the document
// with render/gltf, resolving its buffers and images from the source
// tree, so a mesh that would fail to load fails the cook instead.
type validatedGLTF struct {
	content.GLTFCooker
	root string
}

func (v validatedGLTF) Cook(a content.Asset) (map[string][]byte, error) {
	resolve := func(uri string) ([]byte, error) {
		return os.ReadFile(filepath.Join(v.root, filepath.FromSlash(path.Join(path.Dir(a.Source), uri))))
	}
	if _, err := gltf.Parse(a.Data, resolve); err != nil {
		return nil, fmt.Errorf("glTF does not load: %w", err)
	}
	return v.GLTFCooker.Cook(a)
}
