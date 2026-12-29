package mesh

import (
	"context"
	"errors"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sushvibez/gfx/render/stl"
	"github.com/sushvibez/gfx/render/threemf"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/model"
)

// Files for 3D printing: STL and 3MF.

func title(path string) string {
	name := filepath.Base(path)
	return strings.TrimSuffix(name, filepath.Ext(name))
}

func rgb(c *[3]uint8) (out ui.RGBA) {
	if c != nil {
		out = ui.RGB(uint32(c[0])<<16 | uint32(c[1])<<8 | uint32(c[2]))
	}
	return out
}

func readSTL(ctx context.Context, path string, data []byte) (*model.Model, error) {
	x, err := stl.Read(ctx, data, model.Triangles)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, stl.ErrNot):
		return nil, sentence("This is no STL file.")
	case errors.Is(err, stl.ErrCut):
		return nil, sentence("This file is damaged: its end is missing.")
	case errors.Is(err, stl.ErrLarge):
		return nil, model.ErrMany
	case errors.Is(err, stl.ErrEmpty):
		return nil, sentence("This file is empty: it has no triangles.")
	case err != nil:
		return nil, sentence("This file is damaged: " + plain(strings.TrimPrefix(err.Error(), "stl: "), 200) + ".")
	}
	m := &model.Model{Units: []string{"mm", "cm", "m", "in"}, Origin: model.Point{X: x.Origin[0], Y: x.Origin[1], Z: x.Origin[2]}}
	for i := range x.Parts {
		p := &x.Parts[i]
		name := plain(p.Name, 80)
		if name == "" && len(x.Parts) == 1 {
			name = title(path)
		}
		m.Parts = append(m.Parts, model.Part{Name: name, Points: p.Points, Color: rgb(p.Color), Colors: p.Colors, Triangles: p.Triangles})
	}
	if err := surfaces(ctx, m); err != nil {
		return nil, err
	}
	if x.Skipped > 0 {
		m.Missing = append(m.Missing, count(x.Skipped, "triangle with a corner that is nowhere", "triangles with a corner that is nowhere"))
	}
	if x.Against > 0 {
		m.Missing = append(m.Missing, count(x.Against, "triangle has", "triangles have")+" a normal that looks the other way than the corners say. The corners count")
	}
	if x.Miscounted {
		m.Missing = append(m.Missing, "The file does not say how many triangles it has. All that are there show")
	}
	if x.Trailing > 0 {
		m.Missing = append(m.Missing, count(x.Trailing, "byte", "bytes")+" after the last triangle that the file counts")
	}
	if x.Spare {
		m.Missing = append(m.Missing, "Spare bytes of the triangles, which may be colours: the file does not say so")
	}
	return m, nil
}

var hidden = map[threemf.Kind]string{threemf.Support: "Support for printing, not shown", threemf.Other: "An object that is no part, not shown"}

// roles say what a part may be instead of one.
var roles = map[threemf.Kind]string{
	threemf.Support: "Seems to be a support for printing", threemf.Modifier: "Seems to be only a region with settings",
	threemf.Negative: "Seems to be cut away from the others", threemf.Unclear: "It may be no part: the file uses an unknown word for it",
}

const maxRoles = 20 // that are listed

func read3MF(ctx context.Context, path string, data []byte) (*model.Model, error) {
	x, err := threemf.Read(ctx, data, model.Triangles)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case errors.Is(err, threemf.ErrNot):
		return nil, sentence("This is no 3MF file.")
	case errors.Is(err, threemf.ErrCut):
		return nil, sentence("This file is damaged: its end is missing.")
	case errors.Is(err, threemf.ErrLarge):
		return nil, sentence("It has more than 4 million triangles, or more parts or text than can be shown.")
	case errors.Is(err, threemf.ErrLocked):
		return nil, sentence("This file is encrypted.")
	case errors.Is(err, threemf.ErrEmpty):
		return nil, sentence("This file has nothing on its build plate.")
	case err != nil:
		return nil, sentence("This file is damaged: " + plain(strings.TrimPrefix(err.Error(), "threemf: "), 200) + ".")
	}
	m := &model.Model{Unit: "mm", Origin: model.Point{X: x.Origin[0], Y: x.Origin[1], Z: x.Origin[2]}}
	if x.Unit != "millimeter" {
		m.Facts = append(m.Facts, model.Fact{Name: "Unit", Value: x.Unit + " in the file"})
	}
	unsure := 0
	for i := range x.Parts {
		p := &x.Parts[i]
		out := model.Part{Name: plain(p.Name, 80), Points: p.Points, Color: rgb(p.Color), Colors: p.Colors, Triangles: p.Triangles}
		if out.Name == "" && len(x.Parts) == 1 {
			out.Name = title(path)
		}
		if s := roles[p.Role]; s != "" {
			out.Facts = append(out.Facts, model.Fact{Name: "Role", Value: s})
			if unsure++; unsure <= maxRoles {
				name := out.Name
				if name == "" {
					name = "Part " + strconv.Itoa(i+1)
				}
				m.Missing = append(m.Missing, name+": "+strings.ToLower(s[:1])+s[1:]+". It shows, for that is not certain")
			}
		}
		if s := plain(p.Number, 80); s != "" {
			out.Facts = append(out.Facts, model.Fact{Name: "Part number", Value: s})
		}
		if len(p.In) > 0 {
			out.Facts = append(out.Facts, model.Fact{Name: "In", Value: plain(strings.Join(p.In[:min(len(p.In), 8)], " / "), 200)})
		}
		if p.Surface {
			out.Facts = append(out.Facts, bare)
		}
		m.Parts = append(m.Parts, out)
	}
	if unsure > maxRoles {
		m.Missing = append(m.Missing, "and "+strconv.Itoa(unsure-maxRoles)+" more parts that may be none: click one to see")
	}
	for _, s := range x.Broken {
		m.Missing = append(m.Missing, "Left out: "+plain(s, 200))
	}
	if n := x.Left - len(x.Broken); n > 0 {
		m.Missing = append(m.Missing, "and "+strconv.Itoa(n)+" more objects")
	}
	for _, h := range x.Hidden {
		s := hidden[h.Kind]
		if name := plain(h.Name, 80); name != "" {
			s = name + ": " + strings.ToLower(s[:1]) + s[1:]
		}
		m.Missing = append(m.Missing, s)
	}
	if n := x.Helps - len(x.Hidden); n > 0 {
		m.Missing = append(m.Missing, "and "+strconv.Itoa(n)+" more objects that are no parts")
	}
	if len(m.Parts) == 0 {
		switch {
		case len(x.Broken) > 0:
			return nil, sentence("None of its objects can be shown. " + plain(x.Broken[0], 200) + ".")
		case x.Helps > 0:
			return nil, sentence("This file has only supports and settings, no parts.")
		}
		return nil, sentence("This file has no surfaces to show.")
	}
	if err := surfaces(ctx, m); err != nil {
		return nil, err
	}
	if x.Skipped > 0 {
		m.Missing = append(m.Missing, count(x.Skipped, "triangle with a corner that is not in the file", "triangles with a corner that is not in the file"))
	}
	if x.Unplaced > 0 {
		m.Missing = append(m.Missing, count(x.Unplaced, "object that is not on the build plate", "objects that are not on the build plate"))
	}
	if x.Off > 0 {
		m.Missing = append(m.Missing, count(x.Off, "object", "objects")+" marked as not to be printed. Such ones show")
	}
	for _, s := range []struct {
		on   bool
		says string
	}{
		{x.Lost, "Some colours: the file refers to ones that are not there, or there twice"},
		{x.Textures, "Pictures on the surfaces (textures)"}, {x.Mixed, "Colours mixed from several materials"}, {x.Transparent, "Transparency: such parts show as solid"},
		{x.Beams, "Lattices of beams"}, {x.Slices, "Layers for the printer: the meshes beside them show"},
	} {
		if s.on {
			m.Missing = append(m.Missing, s.says)
		}
	}
	for _, name := range x.Required {
		m.Missing = append(m.Missing, "What the extension "+plain(name, 100)+" adds")
	}
	for _, name := range x.Recommended {
		m.Missing = append(m.Missing, "What the recommended extension "+plain(name, 100)+" adds")
	}
	switch {
	case x.StandIns:
		m.Note = "The file calls its meshes coarse or altered, or has others in their place. The true shape may be another one."
	case x.Slices:
		m.Note = "The true shape is in layers, which are not read. What shows is the mesh beside them, which may be no more than a box."
	case len(x.Required) > 0:
		m.Note = "This file needs an extension that is not read here. The model may lack something, or look other than it is meant to."
	}
	return m, nil
}
