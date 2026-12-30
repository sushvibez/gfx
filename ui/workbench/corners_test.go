//go:build linux || windows

package workbench

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/git"

	"github.com/sushvibez/gfx/ui/dock"
)

// floodPane paints all it has, in one of the ways that panes do.
type floodPane struct {
	*demoPane
	how string
	img *render.Image
	sc  ui.ScrollState
}

func (p *floodPane) View() ui.Element {
	white := ui.RGB(0xffffff)
	cv := func(draw func(r *render.Renderer2D, b ui.Rect)) ui.Element {
		return ui.NewCanvas(p.s.PaneWidth(), p.s.PaneHeight(), draw)
	}
	switch p.how {
	case "image":
		return cv(func(r *render.Renderer2D, b ui.Rect) {
			if p.img == nil {
				p.img = r.NewImage(1, 1, []byte{255, 255, 255, 255})
			}
			r.DrawImagePremul(p.img, b.X, b.Y, b.W, b.H, white)
		})
	case "scroll":
		return ui.Scroll(&p.sc).Grow().Children(ui.Div().Size(4000, 4000).Bg(white))
	}
	return cv(func(r *render.Renderer2D, b ui.Rect) { r.FillRect(b.X, b.Y, b.W, b.H, white) })
}

// cornersCut fails where a pane has drawn over a bottom corner of the box
// that shows it.
func cornersCut(t *testing.T, s *Workbench, img *image.RGBA, id string, scale float32, full bool) {
	t.Helper()
	var box dock.Rect
	for _, p := range s.arr.Panels {
		if p.ID == id {
			box = p.Rect
		}
	}
	for _, g := range s.arr.Groups {
		if g.Active == id {
			box = g.Rect
		}
	}
	if box.W == 0 {
		t.Fatalf("%s does not show", id)
	}
	x0, y1 := int(math.Round(float64(box.X*scale))), int((box.Y+box.H)*scale)-1
	x1 := int((box.X+box.W)*scale) - 1
	at := func(x, y int) ui.RGBA {
		c := img.RGBAAt(x, y)
		return ui.RGBA{R: float32(c.R) / 255, G: float32(c.G) / 255, B: float32(c.B) / 255, A: 1}
	}
	far := func(a, b ui.RGBA) float32 { return max(abs32(a.R-b.R), abs32(a.G-b.G), abs32(a.B-b.B)) }
	back := s.Colors().Back
	for _, p := range [][2]int{{x0, y1}, {x0 + 1, y1}, {x0, y1 - 1}, {x1, y1}, {x1 - 1, y1}, {x1, y1 - 1}} {
		if got := at(p[0], p[1]); far(got, back) > 0.02 {
			t.Errorf("%s at %v: %v at a corner of %+v, want %v", id, p, got, box, back)
			return
		}
	}
	white := ui.RGB(0xffffff)
	if in := int(radius*scale) + 2; full && (far(at(x0+in, y1), white) > 0.02 || far(at(x1-in, y1), white) > 0.02) {
		t.Errorf("%s: the edge between the corners is not drawn: %v", id, at(x0+in, y1))
	}
}

func abs32(v float32) float32 { return max(v, -v) }

// TestCorners: no pane draws over the round bottom corners of its panel or
// tab group. WORKBENCH_SHOTS keeps a picture of each look.
func TestCorners(t *testing.T) {
	dir, run := repository(t)
	content := map[string]string{"long.txt": strings.Repeat(strings.Repeat("a long line ", 40)+"\n", 200),
		"big.svg": `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 900 900"><rect width="900" height="900" fill="#fff"/></svg>`}
	for i := range 60 {
		content[fmt.Sprintf("a file with a rather long name %02d.txt", i)] = "x\n"
	}
	pic := image.NewRGBA(image.Rect(0, 0, 900, 900))
	for i := range pic.Pix {
		pic.Pix[i] = 255
	}
	var b bytes.Buffer
	if err := png.Encode(&b, pic); err != nil {
		t.Fatal(err)
	}
	content["big.png"] = b.String()
	write(t, dir, content)
	run("add", "long.txt")
	run("commit", "-q", "-m", "long")
	write(t, dir, map[string]string{"long.txt": strings.Repeat("another long line, which is new here\n", 200)})

	for _, look := range []struct {
		theme string
		scale float32
	}{{"dark", 1}, {"light", 1}, {"dark", 1.5}, {"light", 1.5}} {
		t.Run(fmt.Sprint(look.theme, look.scale), func(t *testing.T) {
			flood := func(how string) Tool {
				return Tool{ID: how, Title: how, New: func(c Context) (Pane, error) {
					return &floodPane{demoPane: &demoPane{id: c.ID, title: how, s: c.Shell}, how: how}, nil
				}}
			}
			s := New(Options{Project: dir, Theme: look.theme, Sync: true, Tools: []Tool{FilesTool(), FileTool(), GitTool(), DiffTool(),
				NotesTool(NotesOptions{}), flood("fill"), flood("image"), flood("scroll")}})
			defer s.Close()
			c, err := NewCapture(s, 1200, 800, look.scale)
			if err != nil {
				t.Skip("no GPU to draw with: ", err)
			}
			defer c.Close()
			shot := func() *image.RGBA {
				t.Helper()
				if err := c.Frame(); err != nil {
					t.Fatal(err)
				}
				img, err := c.Image()
				if err != nil {
					t.Fatal(err)
				}
				return img
			}
			code := s.fileID(filepath.Join(dir, "long.txt"))
			s.OpenFile(filepath.Join(dir, "long.txt"))
			s.pane(code).pane.(*filePane).text.SelectAll()
			s.AddToNotes("long.txt:1", strings.Repeat("a note\n", 100))
			tree := s.pane(FilesID).pane.(*files)
			diff := s.diffID(DiffID, git.Spec{Which: git.Changed, Path: "long.txt"})
			ids := []string{code, s.fileID(filepath.Join(dir, "big.png")), s.fileID(filepath.Join(dir, "big.svg")), diff, GitID,
				ToolNotes, FilesID, "fill", "image", "scroll"}
			for _, id := range ids {
				for _, slot := range []dock.Slot{dock.Main, dock.Bottom, dock.BottomRight, dock.Left} {
					s.MovePane(id, slot)
					s.Open(id)
					img := shot()
					if id == FilesID { // the row in the corner is selected
						rows := tree.list()
						at := int(tree.Rows.list.Scroll().ViewH() / tree.Rows.h)
						tree.Rows.Selected = rows[min(at, len(rows)-1)].Key
						s.Redraw()
						img = shot()
					}
					cornersCut(t, s, img, id, look.scale, id == "fill" || id == "image")
					if out := os.Getenv("WORKBENCH_SHOTS"); out != "" && id == code && slot == dock.Bottom {
						if err := c.Save(filepath.Join(out, fmt.Sprintf("corners-%s-%v.png", look.theme, look.scale))); err != nil {
							t.Fatal(err)
						}
					}
				}
				s.MovePane(id, dock.Main)
			}
		})
	}
}
