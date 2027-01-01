// Package mesh shows mesh files in the tabs of ui/workbench, on the canvas of
// ui/model: glTF (.glb, .gltf), PLY, STL and 3MF.
package mesh

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"

	"github.com/sushvibez/gfx/render/gltf"
	"github.com/sushvibez/gfx/render/ply"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/model"
	"github.com/sushvibez/gfx/ui/workbench"
)

// maxFile is how large a file may be, and all files that a .gltf names
// together.
const maxFile = 128 << 20

// Viewer is for workbench.FileTool.
func Viewer() workbench.Viewer {
	return model.Viewer(model.Options{Name: "model", Exts: []string{".glb", ".gltf", ".ply", ".stl", ".3mf"}, Limit: maxFile, Read: read})
}

// sentence is an error that the user can read as it is.
type sentence string

func (s sentence) Error() string { return string(s) }

func read(ctx context.Context, path string, data []byte, _ func(string)) (*model.Model, error) {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".ply":
		return readPLY(ctx, path, data)
	case ".stl":
		return readSTL(ctx, path, data)
	case ".3mf":
		return read3MF(ctx, path, data)
	}
	return readGLTF(ctx, path, data)
}

// ---- glTF -------------------------------------------------------------------

// faint is the least that is left of what is seen through: nobody could click what can't
// be seen.
const faint = 13

func readGLTF(ctx context.Context, path string, data []byte) (*model.Model, error) {
	f := &folder{dir: filepath.Dir(path), left: maxFile, had: map[string][]byte{}}
	defer f.close()
	s, err := gltf.ReadShape(ctx, data, f.read, model.Triangles)
	var why sentence
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.As(err, &why):
		return nil, why
	case errors.Is(err, gltf.ErrLarge):
		return nil, model.ErrMany
	case errors.Is(err, gltf.ErrCompressed):
		return nil, sentence("Its meshes are compressed (Draco or meshopt), which can't be read yet. Export it again without compression.")
	case err != nil:
		return nil, sentence("This is no glTF file, or it is damaged: " + plain(strings.TrimPrefix(err.Error(), "gltf: "), 200) + ".")
	}

	const mm = 1000 // glTF is in metres
	m := &model.Model{Unit: "mm", YUp: true, Facts: []model.Fact{{Name: "Unit", Value: "Metres in the file"}},
		Origin: model.Point{X: s.Origin[0] * mm, Y: s.Origin[1] * mm, Z: s.Origin[2] * mm}}
	for i := range s.Bodies {
		b := &s.Bodies[i]
		for j := range b.Points {
			for c := range 3 {
				b.Points[j][c] *= mm
			}
		}
		for j := range b.Alpha {
			b.Alpha[j] = max(b.Alpha[j], faint)
		}
		p := model.Part{Name: plain(b.Name, 80), Points: b.Points, Normals: b.Normals, Colors: b.Colors, Alpha: b.Alpha, Triangles: b.Triangles}
		if c := b.Color; c != nil {
			p.Color = ui.RGB(uint32(c[0])<<16 | uint32(c[1])<<8 | uint32(c[2]))
		}
		m.Parts = append(m.Parts, p)
	}
	for _, x := range s.Broken {
		m.Missing = append(m.Missing, "A mesh is left out. "+plain(x, 200))
	}
	if n := s.Left - len(s.Broken); n > 0 {
		m.Missing = append(m.Missing, "and "+strconv.Itoa(n)+" more meshes")
	}
	if len(m.Parts) == 0 {
		switch {
		case len(m.Missing) > 0:
			return nil, sentence("None of its meshes can be shown. " + plain(s.Broken[0], 200) + ".")
		case s.Lines > 0:
			return nil, sentence("This file has only lines or points, no surfaces to show.")
		}
		return nil, sentence("This file has no surfaces to show.")
	}
	if s.Textures {
		m.Missing = append(m.Missing, "Pictures on the surfaces (textures)")
	}
	if s.Moves {
		m.Missing = append(m.Missing, "Movements: the model shows at rest")
	}
	if s.Lines > 0 {
		m.Missing = append(m.Missing, count(s.Lines, "group of lines or points", "groups of lines or points"))
	}
	if s.Instances > 0 {
		m.Missing = append(m.Missing, count(s.Instances, "part that the file repeats shows only once", "parts that the file repeats show only once"))
	}
	for _, name := range s.Unknown {
		m.Missing = append(m.Missing, "What the extension "+plain(name, 60)+" adds")
	}
	return m, nil
}

// folder reads the files that a .gltf names. They have to be in its own
// folder or below: a file from outside must not reach any others.
type folder struct {
	dir  string
	root *os.Root
	left int64
	had  map[string][]byte
}

func (f *folder) close() {
	if f.root != nil {
		f.root.Close()
	}
}

func (f *folder) read(uri string) ([]byte, error) {
	if b, ok := f.had[uri]; ok {
		return b, nil
	}
	name, err := url.PathUnescape(uri)
	shown := plain(name, 100)
	if err != nil || strings.ContainsAny(name, ":\\\x00") || !filepath.IsLocal(filepath.FromSlash(name)) {
		return nil, sentence("Its shapes are in " + shown + ", which is not in the file's own folder. It is not opened.")
	}
	if f.root == nil {
		if f.root, err = os.OpenRoot(f.dir); err != nil {
			return nil, sentence("The file's folder can't be read.")
		}
	}
	// Looked at first: opening a pipe would wait for its other end.
	name = filepath.FromSlash(name)
	info, err := f.root.Stat(name)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil, sentence("Its shapes are in " + shown + ", which is missing.")
	case err != nil || !info.Mode().IsRegular():
		return nil, sentence("Its shapes are in " + shown + ", which can't be read.")
	case info.Size() > f.left:
		return nil, sentence("Its shapes are in " + shown + ", which is too large to be shown.")
	}
	file, err := f.root.Open(name)
	if err != nil {
		return nil, sentence("Its shapes are in " + shown + ", which can't be read.")
	}
	defer file.Close()
	b, err := io.ReadAll(io.LimitReader(file, f.left))
	if err != nil {
		return nil, sentence("Its shapes are in " + shown + ", which can't be read.")
	}
	f.left -= int64(len(b))
	f.had[uri] = b
	return b, nil
}

// ---- PLY --------------------------------------------------------------------

func readPLY(ctx context.Context, path string, data []byte) (*model.Model, error) {
	x, err := ply.Read(ctx, data, model.Triangles)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, ply.ErrNot):
		return nil, sentence("This is no PLY file.")
	case errors.Is(err, ply.ErrCut):
		return nil, sentence("This file is damaged: its end is missing.")
	case errors.Is(err, ply.ErrLarge):
		return nil, model.ErrMany
	case errors.Is(err, ply.ErrPoints):
		return nil, sentence("This file has only points and no surface. Point clouds can't be shown yet.")
	case errors.Is(err, ply.ErrEmpty):
		return nil, sentence("This file is empty: it has no points.")
	case err != nil:
		return nil, sentence("This file is damaged: " + plain(strings.TrimPrefix(err.Error(), "ply: "), 200) + ".")
	}
	name := filepath.Base(path)
	m := &model.Model{Units: []string{"mm", "m", "in"}, Origin: model.Point{X: x.Origin[0], Y: x.Origin[1], Z: x.Origin[2]},
		Parts: []model.Part{{Name: strings.TrimSuffix(name, filepath.Ext(name)), Points: x.Points, Normals: x.Normals, Colors: x.Colors, Triangles: x.Triangles}}}
	if x.Skipped > 0 {
		m.Missing = append(m.Missing, count(x.Skipped, "face with a corner that is not in the file", "faces with a corner that is not in the file"))
	}
	if x.FaceColors && x.Colors == nil {
		m.Missing = append(m.Missing, "Colours of the faces")
	}
	if x.Pictures {
		m.Missing = append(m.Missing, "Pictures on the surface (textures)")
	}
	return m, nil
}

// ---- words ------------------------------------------------------------------

func count(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprint(n, " ", many)
}

// plain is a text from a file, short and without what does not print.
func plain(s string, most int) string {
	r := []rune(strings.TrimSpace(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, s[:min(len(s), 4*most)])))
	if len(r) > most {
		r = append(r[:most], '…')
	}
	return string(r)
}
