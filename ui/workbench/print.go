package workbench

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"golang.org/x/image/font/gofont/gomono"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/core/textbuf"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/pdfout"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/codeview"
	"github.com/sushvibez/gfx/ui/syntax"
	"github.com/sushvibez/gfx/ui/theme"
)

// Print makes a PDF of what a pane shows and opens it in the system's program
// for that, which has the printers.

// Printer is a Pane whose content can be printed. The workbench's own files
// are: text and pictures.
type Printer interface {
	// Prints is how, or nil with the reason in a few words ("Needs the
	// converter"), "" for the usual one.
	Prints() (p *Print, why string)
}

// Print makes a PDF.
type Print struct {
	// Ask is what the user is to know before, "" for nothing: then nothing is
	// asked.
	Ask string
	// Run writes the PDF. It may go on in the background; done, on the UI
	// goroutine, says how it ended, as with Export.
	Run func(path string, done func(note string, err error))
}

// SetPrinter says how files with an extension (".kind") are printed, for panes
// that show one (Filer).
func (s *Workbench) SetPrinter(ext string, prints func(path string) (p *Print, why string)) {
	s.printers[ext] = prints
}

// prints is that of the pane with the keyboard, or else of the tab in front.
func (s *Workbench) prints() (id string, p *Print, why string) {
	for _, id := range []string{s.focus, s.frontTab()} {
		h := s.panes[id]
		if h == nil || h.pane == nil {
			continue
		}
		var w string
		if f := s.printers[strings.ToLower(filepath.Ext(s.fileOf(id)))]; f != nil {
			p, w = f(s.fileOf(id))
		} else if x, ok := h.pane.(Printer); ok {
			p, w = x.Prints()
		}
		if p != nil {
			return id, p, ""
		}
		if why == "" {
			why = w
		}
	}
	if why == "" {
		why = "Nothing here to print"
	}
	return "", nil, why
}

func (s *Workbench) print() {
	id, p, _ := s.prints()
	if p == nil {
		return
	}
	name := s.title(id)
	if file := s.fileOf(id); file != "" {
		if name = filepath.Base(file); strings.EqualFold(filepath.Ext(name), ".pdf") {
			s.OpenOutside(file) // it is one
			return
		}
	}
	run := func() {
		dir, err := s.printDir()
		if err != nil {
			s.tell(name+" is not printed", "There is no place for the PDF: "+err.Error())
			return
		}
		path := filepath.Join(dir, fileName(name)+".pdf")
		s.Say("Making a PDF of " + name + "...")
		p.Run(path, func(note string, err error) {
			if err != nil {
				s.tell(name+" is not printed", err.Error())
				return
			}
			s.Say(name + " is open as a PDF. Print it there.")
			s.OpenOutside(path)
			if note != "" {
				s.tell("The PDF of "+name, note)
			}
		})
	}
	if p.Ask == "" {
		run()
		return
	}
	s.Ask("Print "+name, p.Ask, "Make the PDF", run)
}

// fileName makes a name for a file of a tab's title.
func fileName(title string) string {
	title = strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, title)
	if title = strings.Trim(title, " ."); title == "" {
		return "Print"
	}
	return title
}

// printsStay is how long a PDF is kept: its viewer reads it when it likes.
const printsStay = 7 * 24 * time.Hour

// printDir is a new folder for a PDF, in the user's own settings, where others
// can't look. Old ones go.
func (s *Workbench) printDir() (string, error) {
	root := ""
	if s.cfg.dir != "" {
		root = filepath.Join(s.cfg.dir, "print")
		if err := os.MkdirAll(root, 0o700); err != nil {
			return "", err
		}
		list, _ := os.ReadDir(root)
		for _, d := range list {
			if st, err := d.Info(); err == nil && d.IsDir() && strings.HasPrefix(d.Name(), "print-") && time.Since(st.ModTime()) > printsStay {
				_ = os.RemoveAll(filepath.Join(root, d.Name())) // one that is open stays
			}
		}
	}
	return os.MkdirTemp(root, "print-*")
}

// WritePDF writes a document to a new file.
func WritePDF(d *pdfout.Document, path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = d.WriteTo(f)
	return errors.Join(err, f.Close())
}

// PrintPicture puts a picture on a page of its own, as large as fits and no
// larger than on a screen, with lines of text below it.
func PrintPicture(d *pdfout.Document, pic *pdfout.Picture, name string, below []string) error {
	font, err := printFont()
	if err != nil {
		return err
	}
	w, h := pdfout.A4W, pdfout.A4H
	if pic.W > pic.H {
		w, h = h, w
	}
	const edge, size, lead = 40.0, 8.0, 11.0
	var lines []string
	for _, l := range below {
		lines = append(lines, cut(l, int((w-2*edge)/font.Width(size, "0")))...)
	}
	if most := int((h - 2*edge) / 3 / lead); len(lines) > most {
		lines = append(lines[:most-1], "…")
	}
	room := h - 2*edge - 20 - float64(len(lines))*lead
	k := min(0.75, (w-2*edge)/float64(pic.W), room/float64(pic.H))
	pw, ph := k*float64(pic.W), k*float64(pic.H)
	p := d.AddPage(w, h)
	p.Draw(pic, (w-pw)/2, edge+(room-ph)/2, pw, ph)
	ink := color.RGBA{0x40, 0x40, 0x40, 0xff}
	for i, l := range lines {
		p.Text(font, size, edge, edge+room+12+float64(i)*lead, ink, l)
	}
	p.Text(font, size, edge, h-edge+8, ink, name)
	return nil
}

func cut(s string, columns int) (out []string) {
	for _, l := range strings.Split(s, "\n") {
		r := []rune(l)
		for len(r) > columns {
			n := columns
			if i := strings.LastIndexByte(string(r[:columns]), ' '); i > 0 {
				n = len([]rune(string(r[:columns])[:i+1]))
			}
			out, r = append(out, string(r[:n])), r[n:]
		}
		out = append(out, string(r))
	}
	return out
}

// printFont is the font for code, or Go's own.
func printFont() (*pdfout.Font, error) {
	if b, err := app.MapFile(findFont("JetBrainsMono-Regular.ttf")); err == nil {
		if f, err := pdfout.ParseFont(b); err == nil {
			return f, nil
		}
	}
	return pdfout.ParseFont(gomono.TTF)
}

// maxPages is where printing a text stops making sense.
const maxPages = 1000

// Prints implements Printer.
func (f *filePane) Prints() (*Print, string) {
	if !f.read || f.err != "" {
		return nil, ""
	}
	if strings.EqualFold(filepath.Ext(f.path), ".pdf") {
		return &Print{}, "" // see print
	}
	place := f.Place()
	if p, ok := f.page.(*picture); ok && f.mode == asPage {
		if p.err != "" || f.pageE != "" {
			return nil, ""
		}
		data, svg := f.contents(), p.svg
		return f.s.printing(func(path string) (string, error) { return "", printImage(path, place, data, svg) }), ""
	}
	if f.binary || f.text == nil {
		return nil, ""
	}
	src := f.text.Source()
	short := f.doc == nil && f.info.size > maxText
	var typed *textbuf.Text // as it is here now, saved or not; it does not change
	if f.doc != nil {
		t := f.doc.Buffer().Text()
		typed = &t
	}
	name := f.path
	return f.s.printing(func(path string) (string, error) {
		if typed != nil {
			src = codeview.NewText(name, []byte(typed.String()))
		}
		note, err := printText(path, place, src)
		if short && err == nil {
			note = strings.TrimSpace(note + "\nThe file is larger than what is read of it here: its end is missing.")
		}
		return note, err
	}), ""
}

// printing is a Print that works beside the window.
func (s *Workbench) printing(write func(path string) (note string, err error)) *Print {
	return &Print{Run: func(path string, done func(string, error)) {
		s.background(func() func() {
			note, err := write(path)
			return func() { done(note, err) }
		})
	}}
}

func printImage(path, place string, data []byte, svg *render.SVG) error {
	d := pdfout.New(filepath.Base(place))
	var pic *pdfout.Picture
	if svg != nil {
		pic = d.AddImage(svg.Picture(2000))
	} else if p, ok := d.AddJPEG(data); ok {
		pic = p
	} else {
		img, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			return fmt.Errorf("it can't be read: %w", err)
		}
		pic = d.AddImage(img)
	}
	if err := PrintPicture(d, pic, place, nil); err != nil {
		return err
	}
	return WritePDF(d, path)
}

// printText sets a text on pages, with its line numbers and in the colours of
// the light theme.
func printText(path, place string, src codeview.Source) (note string, err error) {
	font, err := printFont()
	if err != nil {
		return "", err
	}
	light, _ := theme.Find(theme.All(), "light")
	look := light.Theme()
	rgb := func(c ui.RGBA) color.RGBA {
		return color.RGBA{uint8(c.R*255 + 0.5), uint8(c.G*255 + 0.5), uint8(c.B*255 + 0.5), 0xff}
	}
	const left, right, top, bottom, size, lead, tab = 44.0, 32.0, 52.0, 44.0, 8.0, 10.8, 4
	unit := font.Width(size, "0")
	digits := len(fmt.Sprint(src.Rows()))
	x0 := left + float64(digits+2)*unit
	columns := int((pdfout.A4W - right - x0) / unit)
	d := pdfout.New(filepath.Base(place))
	var pages []*pdfout.Page
	var p *pdfout.Page
	y, missing := 0.0, map[rune]bool{}
	line := func() error {
		if y += lead; p == nil || y > pdfout.A4H-bottom {
			if len(pages) == maxPages {
				return fmt.Errorf("it would take more than %d pages", maxPages)
			}
			p = d.AddPage(pdfout.A4W, pdfout.A4H)
			pages = append(pages, p)
			y = top + lead
		}
		return nil
	}
	for i := range src.Rows() {
		row := src.Row(i)
		if err := line(); err != nil {
			return "", err
		}
		if n := row.Num[0]; n > 0 {
			p.Text(font, size, left, y, rgb(look.Colors.Faint), fmt.Sprintf("%*d", digits, n))
		}
		col, at := 0, 0
		piece := func(to int, k syntax.Kind) error {
			var b strings.Builder
			from := col
			put := func() {
				p.Text(font, size, x0+float64(from)*unit, y, rgb(look.Kinds[k]), b.String())
				b.Reset()
			}
			for _, r := range row.Text[at:to] {
				n := 1
				if r == '\t' {
					n = tab - col%tab
				}
				if col+n > columns {
					put()
					if err := line(); err != nil {
						return err
					}
					col, from = 0, 0
				}
				if r != '\t' {
					if !font.Has(r) {
						missing[r] = true
					}
					b.WriteRune(r)
				} else {
					b.WriteString(strings.Repeat(" ", n))
				}
				col += n
			}
			put()
			at = to
			return nil
		}
		for _, sp := range append(slices.Clip(row.Spans), syntax.Span{From: len(row.Text), To: len(row.Text)}) {
			if err := errors.Join(piece(sp.From, syntax.Plain), piece(sp.To, sp.Kind)); err != nil {
				return "", err
			}
		}
	}
	grey := rgb(look.Colors.Muted)
	for i, p := range pages {
		of := fmt.Sprintf("%d of %d", i+1, len(pages))
		r := []rune(place)
		if most := int((pdfout.A4W-left-right)/unit) - len(of) - 2; len(r) > most {
			r = append([]rune("…"), r[len(r)-most+1:]...)
		}
		p.Text(font, size, left, 34, grey, string(r))
		p.Text(font, size, pdfout.A4W-right-font.Width(size, of), 34, grey, of)
		p.Rect(left, 40, pdfout.A4W-left-right, 0.5, rgb(look.Colors.Outline))
	}
	if len(missing) > 0 {
		var l []string
		for r := range missing {
			l = append(l, string(r))
		}
		slices.Sort(l)
		if n := len(l); n > 20 {
			l = append(l[:20], fmt.Sprintf("and %d more", n-20))
		}
		note = "The font for printing does not have these letters, and a box stands in their place: " + strings.Join(l, " ")
	}
	return note, WritePDF(d, path)
}
