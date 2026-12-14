package mdui

import (
	"sync"
	"sync/atomic"
	"weak"

	"github.com/sushvibez/gfx/md"
	"github.com/sushvibez/gfx/md/mdrender"
	"github.com/sushvibez/gfx/render"
)

// The UI tree is rebuilt every frame, so what costs anything is kept
// between frames: the parsed document, its laid-out pages, the fonts.
//
// A document belongs to whoever shows it (a View, or an Element in the
// tree), and the table here only finds it again for the element the next
// frame builds. The table holds it weakly: the frame before's tree is still
// there while the next is built, so a page on screen always finds its
// document, and one that has been edited away goes with the tree that
// showed it rather than staying for the sake of a cache.

// document is one source text, parsed, and the pages made of it.
type document struct {
	src string

	mu    sync.Mutex
	root  *md.Node // nil until it is first wanted
	pages []*laidPage
}

// pageKey is what a page of a document depends on.
type pageKey struct {
	r    *render.Renderer2D
	w    float32
	st   mdrender.Style
	imgs *mdrender.Images
	gen  int // of imgs: a picture that arrives relays the page
}

// laidPage is a page and what it was laid out for. rev is its own: no two
// pages laid out in the life of the program share one.
type laidPage struct {
	key  pageKey
	rev  uint64
	page *mdrender.Page
}

var pageRevs atomic.Uint64

// A document keeps the pages last used: a few whatever their size (shown at
// two widths, and measured at one width but drawn at another), and more
// only while they are small (one word in every row of a list).
const (
	keepPages    = 4
	keepPagesMax = 64
	keepOps      = 1 << 13
)

// node is the parsed document.
func (d *document) node() *md.Node {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.nodeLocked()
}

func (d *document) nodeLocked() *md.Node {
	if d.root == nil {
		d.root = md.Parse(d.src)
	}
	return d.root
}

// layout is the document's page for a key, laid out if it is not one of
// those kept.
func (d *document) layout(k pageKey, uiFont *render.Font) *laidPage {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i, p := range d.pages {
		if p.key == k {
			copy(d.pages[1:i+1], d.pages[:i]) // most recent first
			d.pages[0] = p
			return p
		}
	}
	var imgs mdrender.ImageSource
	if k.imgs != nil {
		imgs = k.imgs
		// The generation before this one will not be asked for again.
		keep := d.pages[:0]
		for _, p := range d.pages {
			if p.key.imgs != k.imgs || p.key.gen == k.gen {
				keep = append(keep, p)
			}
		}
		clear(d.pages[len(keep):])
		d.pages = keep
	}
	fs := fontsFor(k.r, uiFont, k.st.Size)
	p := &laidPage{key: k, rev: pageRevs.Add(1),
		page: mdrender.LayoutImages(d.nodeLocked(), k.w, &k.st, fs.Metrics(), imgs)}
	d.pages = append(d.pages, nil)
	copy(d.pages[1:], d.pages)
	d.pages[0] = p
	ops := 0
	for i, q := range d.pages {
		ops += len(q.page.Ops)
		if i >= keepPages && (ops > keepOps || i >= keepPagesMax) {
			clear(d.pages[i:])
			d.pages = d.pages[:i]
			break
		}
	}
	return p
}

// srcKey finds a document by a glance at its text: hashing all of a long
// one every frame costs more than drawing what shows of it. Texts that
// agree here are told apart by comparing them, which for the same string
// as last frame's is a comparison of pointers.
type srcKey struct {
	n               int
	head, mid, tail [16]byte
}

func keyOf(src string) srcKey {
	k := srcKey{n: len(src)}
	copy(k.head[:], src)
	copy(k.mid[:], src[len(src)/2:])
	copy(k.tail[:], src[max(len(src)-len(k.tail), 0):])
	return k
}

var docs = struct {
	sync.Mutex
	m     map[srcKey][]weak.Pointer[document]
	sweep int // the size at which the dead are next cleared out
}{m: map[srcKey][]weak.Pointer[document]{}}

// documentFor is the document of a source text.
func documentFor(src string) *document {
	k := keyOf(src)
	docs.Lock()
	defer docs.Unlock()
	for _, w := range docs.m[k] {
		if d := w.Value(); d != nil && d.src == src {
			return d
		}
	}
	if len(docs.m) >= docs.sweep {
		for k := range docs.m {
			dropDead(k)
		}
		docs.sweep = 2*len(docs.m) + 16
	}
	dropDead(k)
	d := &document{src: src}
	docs.m[k] = append(docs.m[k], weak.Make(d))
	return d
}

// dropDead forgets the documents under a key that nothing shows any more.
func dropDead(k srcKey) {
	live := docs.m[k][:0]
	for _, w := range docs.m[k] {
		if w.Value() != nil {
			live = append(live, w)
		}
	}
	if len(live) == 0 {
		delete(docs.m, k)
		return
	}
	docs.m[k] = live
}

type fontKey struct {
	r    *render.Renderer2D
	size float32
}

var fonts = struct {
	sync.Mutex
	m map[fontKey]*mdrender.Fonts
}{m: map[fontKey]*mdrender.Fonts{}}

// fontsFor loads the Go fonts once per renderer and size, or falls back to
// the UI's own font for every face if they will not load.
func fontsFor(r *render.Renderer2D, uiFont *render.Font, size float32) *mdrender.Fonts {
	k := fontKey{r, size}
	fonts.Lock()
	defer fonts.Unlock()
	if fs := fonts.m[k]; fs != nil {
		return fs
	}
	fs, err := mdrender.LoadFonts(r, float64(size))
	if err != nil {
		return mdrender.WithFonts(r, uiFont, nil, nil, nil, nil)
	}
	fonts.m[k] = fs
	return fs
}
