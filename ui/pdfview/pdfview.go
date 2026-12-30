// Package pdfview shows PDF files in a workbench:
//
//	workbench.FileTool(pdfview.Viewer())
//
// Pages stand below each other. They are drawn in the background, when they
// come into view, and what could not be shown as it should be is said at the
// page. Nothing in a file is run, and only links that the user clicks are
// followed.
package pdfview

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/sushvibez/gfx/app"
	"github.com/sushvibez/gfx/render"
	"github.com/sushvibez/gfx/render/pdf"
	"github.com/sushvibez/gfx/ui"
	"github.com/sushvibez/gfx/ui/workbench"
)

const (
	inch     = 72         // points
	perPoint = 96.0 / 72  // pixels at 100%
	gap      = 16         // pixels between pages, and beside them
	barRoom  = 12         // for the scrollbars
	noteLine = 20         // the height of a line of a note
	minZoom  = 0.1        //
	maxZoom  = 32         //
	maxFile  = 200 << 20  // bytes
	keepPics = 96 << 20   // bytes of drawn pages, besides those in view
	keepText = 64 << 20   // bytes of text for finding
	keepRead = 40         // pages with their characters' places
	wholePic = 6_000_000  // pixels: a page of up to this many is drawn as a whole
	maxPic   = 28_000_000 // pixels of one picture
	renew    = 40         // pages that one Painter draws
)

// Viewer is what to give to workbench.FileTool.
func Viewer() workbench.Viewer {
	return workbench.Viewer{Name: "PDF", Exts: []string{".pdf"}, Own: true, Limit: maxFile,
		New: func(d workbench.Document) (workbench.DocumentView, error) {
			v := &view{ctx: d.Context, s: d.Shell, path: d.Path, stop: func() {}, num: ui.NewInput("1"), q: ui.NewInput("")}
			v.fields()
			return v, v.Update(d.Data)
		}}
}

func init() {
	for name, body := range map[string]string{
		"pdf-width":    `<path d="M3 4V16M17 4V16M5.500 10H14.500M8 7.500L5.500 10L8 12.500M12 7.500L14.500 10L12 12.500"/>`,
		"pdf-page":     `<path d="M5 2.500H15V17.500H5ZM8 7.500L10 5.500L12 7.500M8 12.500L10 14.500L12 12.500M10 5.500V14.500"/>`,
		"pdf-chapters": `<path d="M3.500 5H12M6.500 8.500H16.500M6.500 12H14M3.500 15.500H11"/>`,
		"pdf-out":      `<path d="M8.500 4.500H4.500V15.500H15.500V11.500M11.500 3.500H16.500V8.500M16.500 3.500L9.500 10.500"/>`,
	} {
		if err := workbench.RegisterIcon(name, body); err != nil {
			panic(err)
		}
	}
}

// book is a file as it was read once. Its document and its painter belong to
// the job that runs; all else in the view is the interface's.
type book struct {
	doc   *pdf.Document
	paint *pdf.Painter
	used  int
}

func (b *book) painter() *pdf.Painter {
	if b.paint == nil || b.used >= renew {
		b.paint, b.used = pdf.NewPainter(b.doc, pdf.Options{Font: pdf.SystemFont}), 0
	}
	b.used++
	return b.paint
}

type page struct {
	w, h float64 // points
	unit float64 // what a point is worth, mostly 1

	notes []pdf.Lack
	lines []string // the notes, broken to the width there is
	top   float64  // of the notes, from the first page's; the page is below them
	fail  string   // why it can't be drawn
	pics  []*pic

	read    bool // its text was looked at, and what follows is set
	failed  bool // that did not work
	blank   bool // it has no text
	unknown bool // some of it can't be told
	unseen  bool // some of it draws nothing, so the page can show something else
	folded  string
	kept    bool // folded is there
	found   int  // of the query, -1 while not known

	has   bool // chars is there
	chars []pdf.Char
	links []pdf.Link // they come and go with chars
	hits  [][2]int   // of the query in chars
	hitOf string
	at    int // the frame that last asked for the characters
}

func (p *page) strip() float64 { return float64(len(p.lines)) * noteLine }

// pic is a part of a page, drawn.
type pic struct {
	scale float64         // screen pixels a point
	part  image.Rectangle // of the page at this scale
	rgba  *image.RGBA     // until it is on the GPU
	img   *render.Image
	at    int // the frame that last used it
}

func (p *pic) bytes() int { return 4 * p.part.Dx() * p.part.Dy() }

type fitting uint8

const (
	fitWidth fitting = iota
	fitPage
	free
)

type view struct {
	ctx  workbench.Context
	s    *workbench.Workbench
	path string

	stop    context.CancelFunc // of reading
	turn    int
	loading bool
	err     string
	book    *book
	pages   []page

	chapters []pdf.Chapter // that the file lists

	job     job
	busy    bool
	stopJob context.CancelFunc

	fit    fitting
	zoom   float64 // when free
	x, y   float64 // what is scrolled away
	wide   float64 // the pages with their margins, in pixels
	high   float64
	noted  int // counts changes of the notes
	laid   laid
	w, h   float32 // the space for the pages
	k      float64 // screen pixels a pixel
	r      *render.Renderer2D
	font   *render.Font
	rect   ui.Rect
	frames int
	texts  int // bytes of folded text

	pointer
	linking
	picked
	finding
	num *ui.InputState // the page's number
}

// laid is all that the places of the pages depend on.
type laid struct {
	w, h  float32
	fit   fitting
	zoom  float64
	noted int
	font  *render.Font
	n     int
}

// FileMoved keeps what is seen: see workbench.FileMover.
func (v *view) FileMoved(path string) { v.path = path }

// Update reads the file's new contents. What is seen stays until they are
// there.
func (v *view) Update(data []byte) error {
	v.stop()
	ctx, stop := context.WithCancel(context.Background())
	v.stop, v.loading, v.err = stop, true, ""
	v.turn++
	turn := v.turn
	v.s.Background(func() func() {
		doc, err := pdf.Read(ctx, data)
		var pages []page
		var chapters []pdf.Chapter
		if err == nil {
			chapters, _ = doc.Outline(ctx) // the pages are there without them
			pages = make([]page, doc.PageCount())
			for i := range pages {
				w, h := doc.Page(i).Size()
				pages[i] = page{w: max(float64(w), 1), h: max(float64(h), 1), unit: float64(doc.UserUnit(i)), found: -1}
			}
		}
		return func() {
			if v.turn == turn {
				v.loading = false
				v.show(doc, pages, chapters, err)
			}
			stop()
		}
	})
	return nil
}

func (v *view) cancel() {
	v.turn++
	v.stop()
	v.loading, v.err = false, "It was cancelled."
	v.s.Redraw()
}

// why is an error of the reader in words for the user.
func why(err error) string {
	switch {
	case errors.Is(err, pdf.ErrPassword):
		return "It needs a password. Files with one can't be opened here."
	case errors.Is(err, pdf.ErrEncrypted):
		return "It is encrypted in a way that is not known here."
	case errors.Is(err, pdf.ErrLarge):
		return "It is too large, or asks for too much memory."
	case errors.Is(err, pdf.ErrNot):
		return "It is not a PDF file, or its beginning is damaged."
	}
	return "It is damaged: no pages can be found in it."
}

func (v *view) show(doc *pdf.Document, pages []page, chapters []pdf.Chapter, err error) {
	if err == nil && len(pages) == 0 {
		err = pdf.ErrDamaged
	}
	v.s.Redraw()
	if err != nil {
		v.err = why(err)
		return
	}
	was, seen := 0, 0.0
	if v.last > 0 {
		was = v.pageAt(v.y)
		seen = v.y - v.pages[was].top - v.pages[was].strip()
	}
	v.endJob()
	v.release()
	v.book, v.pages, v.chapters, v.texts = &book{doc: doc}, pages, chapters, 0
	v.picked, v.linking = picked{}, linking{}
	v.laid, v.last = laid{}, 0
	v.lay()
	if v.last > 0 { // the same page, as far as there is one
		v.y = v.pages[min(was, len(pages)-1)].top + seen
		v.clamp()
	}
	v.again()
}

func (v *view) endJob() {
	if v.stopJob != nil {
		v.stopJob()
	}
	v.stopJob, v.busy = nil, false
}

// release gives the pictures back.
func (v *view) release() {
	for i := range v.pages {
		for _, x := range v.pages[i].pics {
			x.release()
		}
		v.pages[i].pics = nil
	}
}

func (p *pic) release() {
	if p.img != nil {
		p.img.Release()
		p.img = nil
	}
	p.rgba = nil
}

func (v *view) Close() error {
	v.turn++
	v.stop()
	v.endJob()
	v.release()
	v.book, v.pages, v.chapters = nil, nil, nil
	return nil
}

// LetGo gives the pictures back; what is in view is drawn again.
func (v *view) LetGo() { v.release() }

func (v *view) MakeAgain() error {
	v.s.Redraw()
	return nil
}

// ---- where the pages are ------------------------------------------------------

// usual is the size to fit: that of the largest page, unless it is far larger
// than most.
func (v *view) usual() (w, h float64) {
	ws, hs := make([]float64, len(v.pages)), make([]float64, len(v.pages))
	for i := range v.pages {
		ws[i], hs[i] = v.pages[i].w, v.pages[i].h
	}
	largest := func(l []float64) float64 {
		slices.Sort(l)
		most := l[len(l)/2] * 1.5
		for i := len(l) - 1; ; i-- {
			if l[i] <= most {
				return l[i]
			}
		}
	}
	return largest(ws), largest(hs)
}

// scale is how many pixels a point is long.
func (v *view) scale() float64 {
	if v.fit == free {
		return v.zoom * perPoint
	}
	w, h := v.usual()
	z := (float64(v.w) - 2*gap - barRoom) / w
	if v.fit == fitPage {
		z = min(z, (float64(v.h)-2*gap)/h)
	}
	return min(max(z, minZoom*perPoint), maxZoom*perPoint)
}

// spot is a place in the document: a page and points from its upper left
// corner. At the head of a page, which is above its notes, y is -1.
type spot struct {
	page int
	x, y float64
}

func (v *view) spotAt(sx, sy float64) spot {
	s := v.laidScale()
	i := v.pageAt(v.y + sy)
	p := &v.pages[i]
	return spot{i, (v.x + sx - v.left(i, s)) / s, (v.y + sy - p.top - p.strip()) / s}
}

func (v *view) laidScale() float64 {
	if v.last > 0 {
		return v.last
	}
	return v.scale()
}

// pageAt is the page at a height, or the one before the gap there.
func (v *view) pageAt(y float64) int {
	i, _ := slices.BinarySearchFunc(v.pages, y, func(p page, y float64) int { return cmp.Compare(p.top, y) })
	if i < len(v.pages) && v.pages[i].top == y {
		return i
	}
	return max(i-1, 0)
}

// left is where a page begins.
func (v *view) left(i int, s float64) float64 {
	return max((v.wide-v.pages[i].w*s)/2, gap)
}

// lay gives the pages their places. What is at the top of the view stays
// there, or what is at another height if it is given.
func (v *view) lay(at ...float64) {
	now := laid{v.w, v.h, v.fit, v.zoom, v.noted, v.font, len(v.pages)}
	if now == v.laid || len(v.pages) == 0 || v.w < 1 || v.h < 1 {
		return
	}
	sx, sy := float64(v.w)/2, 0.0
	if len(at) == 2 {
		sx, sy = at[0], at[1]
	}
	first := v.laid.n == 0 || v.last == 0
	var keep spot
	head, over := false, 0.0
	if !first {
		keep = v.spotAt(sx, sy)
		keep.page = min(keep.page, len(v.pages)-1)
		if len(at) == 0 && keep.y <= 2 { // its notes are to stay in view
			head, over = true, v.pages[v.pageAt(v.y)].top-v.y
		}
	}
	v.laid = now
	s := v.scale()
	v.last = s
	y, wide := float64(gap), 0.0
	for i := range v.pages {
		p := &v.pages[i]
		p.top = y
		p.lines = v.broken(p.notes)
		y += p.strip() + p.h*s + gap
		wide = max(wide, p.w*s+2*gap)
	}
	v.wide, v.high = max(wide, float64(v.w)-barRoom), y
	if !first {
		p := &v.pages[keep.page]
		v.x = v.left(keep.page, s) + keep.x*s - sx
		if head {
			v.y = p.top - over
		} else {
			v.y = p.top + p.strip() + keep.y*s - sy
		}
	}
	v.clamp()
}

func (v *view) clamp() {
	v.y = min(max(v.y, 0), max(v.high-float64(v.h), 0))
	v.x = min(max(v.x, 0), max(v.wide-(float64(v.w)-barRoom), 0))
}

// broken are notes in lines as wide as the view.
func (v *view) broken(notes []pdf.Lack) (out []string) {
	for _, n := range notes {
		line := ""
		for _, word := range strings.Fields(string(n)) {
			if next := strings.TrimSpace(line + " " + word); line == "" || v.r == nil || v.font == nil || v.width(next) < v.w-2*gap-barRoom-24 {
				line = next
				continue
			}
			out, line = append(out, line), word
		}
		out = append(out, line)
	}
	return out
}

func (v *view) width(s string) float32 {
	w, _ := v.r.MeasureTextSize(v.font, s, 13)
	return w
}

// inView are the first page that shows and the one after the last.
func (v *view) inView() (from, to int) {
	if len(v.pages) == 0 || v.last == 0 {
		return 0, 0
	}
	from = v.pageAt(v.y)
	for to = from; to < len(v.pages) && v.pages[to].top < v.y+float64(v.h); to++ {
	}
	return from, max(to, from+1)
}

// current is the page that counts as the one looked at.
func (v *view) current() int { return v.pageAt(v.y + float64(v.h)/3) }

func (v *view) goTo(i int) {
	if len(v.pages) == 0 {
		return
	}
	i = min(max(i, 0), len(v.pages)-1)
	v.y = v.pages[i].top - gap/2
	v.clamp()
	v.s.Redraw()
}

func (v *view) setFit(f fitting) {
	v.fit = f
	v.lay()
	v.s.Redraw()
}

// zoomTo sets the size and keeps what is at a place of the view there.
func (v *view) zoomTo(z, sx, sy float64) {
	v.fit, v.zoom = free, min(max(z, minZoom), maxZoom)
	v.lay(sx, sy)
	v.s.Redraw()
}

func (v *view) zoomBy(k float64) {
	v.zoomTo(v.laidScale()/perPoint*k, float64(v.w)/2, float64(v.h)/2)
}

// ---- work in the background -----------------------------------------------------

type job struct {
	page  int
	text  bool // it reads the characters, and doesn't draw
	scale float64
	part  image.Rectangle
}

// needs is the part of a page to draw for what shows of it, empty if that is
// there.
func (v *view) needs(i int) (scale float64, part image.Rectangle) {
	p := &v.pages[i]
	scale = v.last * v.k
	full := image.Rect(0, 0, int(math.Ceil(p.w*scale)), int(math.Ceil(p.h*scale)))
	x, y := (v.left(i, v.last)-v.x)*v.k, (p.top+p.strip()-v.y)*v.k
	seen := image.Rect(int(math.Floor(-x)), int(math.Floor(-y)), int(math.Ceil(float64(v.w)*v.k-x)), int(math.Ceil(float64(v.h)*v.k-y))).Intersect(full)
	if seen.Empty() || p.fail != "" {
		return scale, image.Rectangle{}
	}
	for _, c := range p.pics {
		if c.scale == scale && seen.In(c.part) {
			c.at = v.frames
			return scale, image.Rectangle{}
		}
	}
	if full.Dx()*full.Dy() <= wholePic && max(full.Dx(), full.Dy()) <= 8000 {
		return scale, full
	}
	// A little more than what shows, so that scrolling does not draw it anew
	// each time.
	for m := 4; m <= 32; m *= 2 {
		part = image.Rect(seen.Min.X-seen.Dx()/m, seen.Min.Y-seen.Dy()/m, seen.Max.X+seen.Dx()/m, seen.Max.Y+seen.Dy()/m).Intersect(full)
		if part.Dx()*part.Dy() <= maxPic && max(part.Dx(), part.Dy()) <= 8000 {
			return scale, part
		}
	}
	return scale, seen
}

// next is what is to be done now: first the pages in view, then their text,
// and then what is copied or looked for.
func (v *view) next() (job, bool) {
	from, to := v.inView()
	for i := from; i < to; i++ {
		if scale, part := v.needs(i); !part.Empty() {
			return job{page: i, scale: scale, part: part}, true
		}
	}
	for i := from; i < to; i++ {
		if v.lacksText(i) {
			return job{page: i, text: true}, true
		}
	}
	if i := v.copyOn(); i >= 0 {
		return job{page: i, text: true}, true
	}
	if i := v.findOn(); i >= 0 {
		return job{page: i, text: true}, true
	}
	return job{}, false
}

// work does one thing at a time, and drops it when it is no longer of use.
func (v *view) work() {
	if v.book == nil || v.w < 1 || v.k == 0 || len(v.pages) == 0 {
		return
	}
	j, ok := v.next()
	if v.busy {
		// A page that is read for its text may be finished, unless one that
		// shows is to be drawn. A page in the same size is of use while it
		// shows.
		same := ok && j.page == v.job.page && j.text == v.job.text && j.scale == v.job.scale
		from, to := v.inView()
		still := !v.job.text && v.job.page >= from && v.job.page < to && v.job.scale == v.last*v.k && !(ok && j.page == v.job.page)
		if !same && !still && (!v.job.text || ok && !j.text) && v.stopJob != nil {
			v.stopJob()
			v.stopJob = nil
		}
		return
	}
	if !ok {
		return
	}
	ctx, stop := context.WithCancel(context.Background())
	b := v.book
	v.job, v.busy, v.stopJob = j, true, stop
	v.s.Background(func() func() {
		var img *image.RGBA
		var lacks []pdf.Lack
		var chars []pdf.Char
		var links []pdf.Link
		var err error
		if j.text {
			if chars, err = b.painter().Text(ctx, j.page); err == nil {
				links, _ = b.doc.Links(ctx, j.page) // without them the page is what it is on paper
			}
		} else {
			img, lacks, err = b.painter().Paint(ctx, j.page, j.scale, j.part)
		}
		gone := ctx.Err() != nil
		stop()
		return func() {
			if v.book != b {
				return // of a file that is closed or was read anew
			}
			v.busy, v.stopJob = false, nil
			switch {
			case gone && err != nil:
			case j.text:
				v.gotText(j.page, chars, err)
				v.pages[j.page].links = links
			case err != nil:
				v.pages[j.page].fail = "This page can't be shown."
				if errors.Is(err, pdf.ErrLarge) {
					v.pages[j.page].fail = "This page is too large to be shown."
				}
			default:
				v.gotPic(j, img, lacks)
			}
			v.s.Redraw()
		}
	})
}

func (v *view) gotPic(j job, img *image.RGBA, lacks []pdf.Lack) {
	p := &v.pages[j.page]
	// Of what was drawn before, only the whole page is of use, behind parts.
	p.pics = slices.DeleteFunc(p.pics, func(c *pic) bool {
		whole := c.part.Min == (image.Point{}) && c.part.Dx() >= int(p.w*c.scale) && c.part.Dy() >= int(p.h*c.scale)
		if whole && j.part.Dx() < int(p.w*j.scale) || c.scale == j.scale && !c.part.In(j.part) && c.at >= v.frames-1 {
			return false
		}
		c.release()
		return true
	})
	p.pics = append(p.pics, &pic{scale: j.scale, part: j.part, rgba: img, at: v.frames})
	n := len(p.notes)
	for _, l := range lacks { // another part may have shown less
		if !slices.Contains(p.notes, l) {
			p.notes = append(p.notes, l)
		}
	}
	if slices.Contains(p.notes, pdf.LackScan) {
		p.notes = slices.DeleteFunc(p.notes, func(l pdf.Lack) bool { return l == pdf.LackCodec })
	}
	if len(p.notes) != n {
		v.noted++
	}
}

// trim keeps the pictures within their bounds: the oldest go first.
func (v *view) trim() {
	type held struct{ page, i int }
	var old []held
	sum := 0
	for i := range v.pages {
		for n, c := range v.pages[i].pics {
			sum += c.bytes()
			if c.at < v.frames {
				old = append(old, held{i, n})
			}
		}
	}
	if sum <= keepPics {
		return
	}
	slices.SortFunc(old, func(a, b held) int { return cmp.Compare(v.pages[a.page].pics[a.i].at, v.pages[b.page].pics[b.i].at) })
	for _, o := range old {
		if sum <= keepPics {
			break
		}
		c := v.pages[o.page].pics[o.i]
		sum -= c.bytes()
		c.release()
	}
	for _, o := range old {
		p := &v.pages[o.page]
		p.pics = slices.DeleteFunc(p.pics, func(c *pic) bool { return c.img == nil && c.rgba == nil })
	}
}

// ---- text --------------------------------------------------------------------

func (v *view) lacksText(i int) bool {
	p := &v.pages[i]
	p.at = v.frames
	return !p.has && !p.failed
}

func (v *view) gotText(i int, chars []pdf.Char, err error) {
	p := &v.pages[i]
	p.read = true
	if err != nil {
		p.failed, p.found, p.has = true, 0, false
		return
	}
	p.has, p.chars, p.hitOf, p.hits, p.at = true, chars, "", nil, v.frames
	folded, _ := pdf.Folded(chars)
	p.blank = strings.TrimSpace(folded) == ""
	p.unknown = strings.Contains(folded, pdf.Unknown)
	p.unseen = slices.ContainsFunc(chars, func(c pdf.Char) bool { return c.Hidden })
	if !p.kept && v.texts+len(folded) <= keepText {
		p.folded, p.kept = folded, true
		v.texts += len(folded)
	}
	p.found = count(folded, v.query)

	// Only some pages keep the places of their characters.
	var all []int
	for n := range v.pages {
		if v.pages[n].has {
			all = append(all, n)
		}
	}
	if len(all) > keepRead {
		slices.SortFunc(all, func(a, b int) int { return cmp.Compare(v.pages[a].at, v.pages[b].at) })
		from, to := v.inView()
		for _, n := range all[:len(all)-keepRead] {
			if n != i && (n < from || n >= to) {
				o := &v.pages[n]
				o.has, o.chars, o.links, o.hits, o.hitOf = false, nil, nil, nil, ""
			}
		}
	}
}

func count(folded, query string) int {
	if query == "" {
		return 0
	}
	return strings.Count(folded, query)
}

// ---- drawing -------------------------------------------------------------------

var (
	paper   = ui.RGBA{R: 1, G: 1, B: 1, A: 1}
	onPaper = ui.RGBA{R: 0.35, G: 0.35, B: 0.35, A: 1}
	// These lie on white paper whatever the theme.
	selected = ui.RGBA{R: 0.16, G: 0.45, B: 0.95, A: 0.32}
	marked   = ui.RGBA{R: 1, G: 0.8, B: 0, A: 0.42}
	markNow  = ui.RGBA{R: 1, G: 0.45, B: 0, A: 0.6}
)

func (v *view) draw(r *render.Renderer2D, f *render.Font, rect ui.Rect) {
	if len(v.pages) == 0 {
		return
	}
	v.frames++
	was := v.laid
	v.rect, v.r, v.font = rect, r, f
	v.w, v.h, v.k = rect.W, rect.H, float64(r.Scale())
	v.lay()
	v.toHit()
	c := v.s.Colors()
	r.PushClip(rect.X, rect.Y, rect.W, rect.H)
	r.FillRect(rect.X, rect.Y, rect.W, rect.H, c.Back)
	from, to := v.inView()
	for i := from; i < to; i++ {
		v.drawPage(r, f, i, c)
	}
	v.drawBars(r, c)
	r.PopClip()
	v.trim()
	if _, more := v.next(); more && !v.busy || v.laid != was {
		v.s.Redraw() // the work, and the words around the pages
	}
}

func (v *view) drawPage(r *render.Renderer2D, f *render.Font, i int, c workbench.Colors) {
	p, s := &v.pages[i], v.last
	for n, line := range p.lines {
		y := v.rect.Y + float32(p.top-v.y) + float32(n)*noteLine
		r.FillRect(v.rect.X+gap, y+2, 3, noteLine-4, c.Yellow)
		if f != nil {
			r.DrawTextSize(f, v.rect.X+gap+10, y+2, line, c.Text, 13)
		}
	}
	// The picture's pixels fall on the screen's.
	k := float32(v.k)
	x := float32(math.Round((float64(v.rect.X)+v.left(i, s)-v.x)*v.k)) / k
	y := float32(math.Round((float64(v.rect.Y)+p.top+p.strip()-v.y)*v.k)) / k
	w, h := float32(math.Ceil(p.w*s*v.k))/k, float32(math.Ceil(p.h*s*v.k))/k
	r.FillRect(x, y, w, h, paper)
	exact := false
	now := s * v.k
	pics := slices.Clone(p.pics)
	slices.SortStableFunc(pics, func(a, b *pic) int { return cmp.Compare(boolInt(a.scale == now), boolInt(b.scale == now)) })
	for _, c := range pics {
		if c.img == nil && c.rgba != nil {
			c.img = r.NewImage(c.part.Dx(), c.part.Dy(), c.rgba.Pix)
			c.rgba = nil
		}
		if c.img == nil {
			continue
		}
		q := float32(now/c.scale) / k
		r.DrawImage(c.img, x+float32(c.part.Min.X)*q, y+float32(c.part.Min.Y)*q, float32(c.part.Dx())*q, float32(c.part.Dy())*q, render.White)
		c.at = v.frames
		exact = true
	}
	v.drawMarks(r, i, x, y)
	r.Quad(x-1, y-1, w+2, h+2, ui.RGBA{}, 0, 1, c.Line)
	if f == nil {
		return
	}
	switch {
	case p.fail != "":
		v.say(r, f, x, y, w, h, p.fail, 18, onPaper)
	case !exact:
		v.say(r, f, x, y, w, h, "Drawing...", 14, onPaper)
	case slices.Contains(p.notes, pdf.LackScan):
		v.say(r, f, x, y, w, h, strings.TrimSuffix(string(pdf.LackScan), "."), 22, ui.RGBA{R: 0.1, G: 0.1, B: 0.1, A: 1})
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// say writes something large in the middle of what shows of a page.
func (v *view) say(r *render.Renderer2D, f *render.Font, x, y, w, h float32, text string, px float32, c ui.RGBA) {
	x0, x1 := max(x, v.rect.X), min(x+w, v.rect.X+v.w)
	y0, y1 := max(y, v.rect.Y), min(y+h, v.rect.Y+v.h)
	tw, th := r.MeasureTextSize(f, text, px)
	if room := x1 - x0 - 48; tw > room && room > 0 { // smaller rather than cut off
		px = max(px*room/tw, 7)
		tw, th = r.MeasureTextSize(f, text, px)
	}
	tx, ty := (x0+x1-tw)/2, (y0+y1-th)/2
	if y1-y0 < th+20 {
		return // only the edge of the page shows
	}
	r.Quad(tx-14, ty-10, tw+28, th+20, paper, 6, 1, ui.RGBA{R: 0.7, G: 0.7, B: 0.7, A: 1})
	r.DrawTextSize(f, tx, ty, text, c, px)
}

// drawMarks lays colours over what was found and what is selected.
func (v *view) drawMarks(r *render.Renderer2D, i int, x, y float32) {
	p := &v.pages[i]
	if !p.has {
		return
	}
	s := float32(v.last)
	if v.open && v.query != "" {
		for n, h := range v.hitsOf(i) {
			color := marked
			if v.isNow(i, n) {
				color = markNow
			}
			drawRun(r, p.chars[h[0]:h[1]], x, y, s, color)
		}
	}
	if a, b := v.selIn(i); b > a {
		drawRun(r, p.chars[a:b], x, y, s, selected)
	}
}

// drawRun colours the boxes of characters. Those that follow each other on a
// line are one box.
func drawRun(r *render.Renderer2D, chars []pdf.Char, x, y, s float32, c ui.RGBA) {
	for from := 0; from < len(chars); {
		to := from + 1
		for to < len(chars) && chars[to].Break != '\n' && alike(&chars[from], &chars[to]) {
			to++
		}
		a, b := chars[from].Corners(), chars[to-1].Corners()
		var path render.Path
		for n, q := range [4][2]float32{a[0], b[1], b[2], a[3]} {
			if px, py := x+q[0]*s, y+q[1]*s; n == 0 {
				path.MoveTo(px, py)
			} else {
				path.LineTo(px, py)
			}
		}
		path.Close()
		if chars[from].UX == 0 && chars[from].DY == 0 {
			x0, x1 := min(a[0][0], b[1][0]), max(a[0][0], b[1][0])
			y0, y1 := min(a[0][1], a[3][1]), max(a[0][1], a[3][1])
			r.FillRect(x+x0*s, y+y0*s, (x1-x0)*s, (y1-y0)*s, c)
		} else {
			r.FillPath(&path, c)
		}
		from = to
	}
}

// alike: they stand on the same line in the same size.
func alike(a, b *pdf.Char) bool {
	size := math.Hypot(float64(a.UX), float64(a.UY))
	off := math.Abs(float64((b.X-a.X)*a.UX+(b.Y-a.Y)*a.UY)) / max(size, 1e-6)
	return a.UX == b.UX && a.UY == b.UY && off < 0.05*size
}

// ---- the pane --------------------------------------------------------------------

func (v *view) small(s string, c ui.RGBA) *ui.TextEl { return ui.Text(s, c).SizePx(12) }

func (v *view) outside() { v.s.OpenOutside(v.path) }

func (v *view) View() ui.Element {
	c := v.s.Colors()
	switch {
	case v.book == nil && v.loading:
		return v.s.Empty("Reading "+filepath.Base(v.path)+"...", "", "Cancel", v.cancel)
	case v.book == nil:
		return v.s.Choices("The PDF can't be shown.", v.err,
			workbench.MenuItem{Label: "Open in another program", Run: v.outside},
			workbench.MenuItem{Label: "Show in its folder", Run: func() { v.s.ShowOutside(v.path) }})
	}
	v.work()
	now := v.current()
	p := &v.pages[now]
	name := fmt.Sprintf("Page %d of %d", now+1, len(v.pages))
	for _, n := range p.notes {
		name += ". " + strings.TrimSuffix(string(n), ".")
	}
	box := ui.Div().Col().Grow().CrossFill().Shrink().Clip().Access(ui.Access{Role: ui.RoleImage, Name: name, Checked: -1, Expanded: -1}).
		OnDoubleClick(v.pickWord).Children(ui.NewCanvasFont(0, 0, v.draw).Grow().CrossFill())
	if v.over != nil {
		box.Cursor(app.CursorPointer)
	} else if v.onText {
		box.Cursor(textCursor)
	}
	col := ui.Div().Col().Grow().CrossFill().Shrink().Children(v.bar(c))
	if v.open {
		col.Children(v.findBar(c))
	}
	return col.Children(box, v.foot(c, now))
}

func (v *view) foot(c workbench.Colors, now int) ui.Element {
	p := &v.pages[now]
	mm := func(pt float64) string { return fmt.Sprintf("%.0f", pt*p.unit*25.4/inch) }
	foot := ui.Div().Row().CrossFill().H(24).PadXY(10, 0).Gap(12).ItemsCenter().BorderTop(1, c.Line).Children(
		v.small(fmt.Sprintf("Page %d of %d", now+1, len(v.pages)), c.Muted), v.small(mm(p.w)+" x "+mm(p.h)+" mm", c.Muted))
	switch {
	case v.loading:
		foot.Children(v.small("Reading it again...", c.Muted))
	case v.err != "":
		foot.Children(v.small("Not read again: "+v.err, c.Red).Truncate())
	case v.copying != nil:
		foot.Children(v.small(fmt.Sprintf("Copying, page %d...", v.copying.next+1), c.Muted), v.link("Cancel", func() { v.copying = nil; v.s.Redraw() }))
	}
	if n := len(v.back); n > 0 {
		foot.Children(v.s.Tip(v.link(fmt.Sprintf("Back to page %d", v.back[n-1].page+1), v.goBack), "Where you were", "Alt+Left"))
	}
	if v.over != nil {
		foot.Children(v.small(leads(v.over), c.Text).Truncate())
	}
	foot.Children(ui.Div().Grow())
	if len(p.notes) > 0 {
		foot.Children(workbench.Icon("warning", 14, c.Yellow), v.small("See the notes above this page", c.Text).Truncate())
	}
	return foot
}

func (v *view) link(label string, run func()) *ui.DivEl {
	c := v.s.Colors()
	return ui.Div().Row().H(20).PadXY(8, 0).Rounded(5).ItemsCenter().Border(1, c.Outline).HoverBg(c.Hover).PressBg(c.Press).
		OnClick(run).Role(ui.RoleButton, label).Children(v.small(label, c.Text))
}

func (v *view) button(icon, name, more string, on bool, run func()) ui.Element {
	c := v.s.Colors()
	color := c.Icon
	b := ui.Div().Size(26, 26).Rounded(5).JustifyCenter().ItemsCenter().HoverBg(c.Hover).PressBg(c.Press).OnClick(run).Role(ui.RoleButton, name)
	if on {
		b.Bg(c.RowFocus)
		color = c.Text
	}
	return v.s.Tip(b.Children(workbench.Icon(icon, 18, color)), name, more)
}

func (v *view) bar(c workbench.Colors) ui.Element {
	if !v.num.HasFocus() {
		if n := fmt.Sprint(v.current() + 1); v.num.Text.Get() != n {
			v.num.SetText(n)
		}
	}
	w := v.s.PaneWidth()
	wide := w == 0 || w >= 620
	row := ui.Div().Row().CrossFill().H(36).PadXY(6, 0).Gap(3).ItemsCenter().BorderBottom(1, c.Line).Children(
		v.button("prev", "Page before", "", false, func() { v.goTo(v.current() - 1) }),
		v.button("down", "Next page", "", false, func() { v.goTo(v.current() + 1) }),
		ui.Input(v.num, 46).SizePx(13).Border(1, c.Outline).Bg(c.Panel).TextColor(c.Text).Center())
	if wide {
		row.Children(v.small(fmt.Sprintf("of %d", len(v.pages)), c.Muted), ui.Div().Size(8, 1))
	}
	if len(v.chapters) > 0 {
		row.Children(v.button("pdf-chapters", "Chapters", "C", false, v.openChapters))
	}
	row.Children(v.button("hide", "Smaller", "-", false, func() { v.zoomBy(0.8) }))
	if wide {
		row.Children(ui.Div().Row().W(44).JustifyCenter().Children(v.small(fmt.Sprintf("%.0f%%", v.laidScale()/perPoint*100), c.Muted)))
	}
	row.Children(v.button("plus", "Larger", "+", false, func() { v.zoomBy(1.25) }),
		v.button("pdf-width", "Fit the width", "0", v.fit == fitWidth, func() { v.setFit(fitWidth) }),
		v.button("pdf-page", "Fit the page", "F", v.fit == fitPage, func() { v.setFit(fitPage) }),
		v.button("search", "Find", "Ctrl+F", v.open, v.openFind), ui.Div().Grow())
	if wide {
		return row.Children(v.link("Open in another program", v.outside))
	}
	return row.Children(v.button("pdf-out", "Open in another program", "", false, v.outside))
}
