package gpu

import (
	"cmp"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// memAccount is a device's record of its live buffers and textures: their
// number of bytes, and what each is and who made it. The total is atomic and
// the list locked because a loading goroutine creates resources while the
// frame loop reads.
type memAccount struct {
	n    atomic.Int64
	mu   sync.Mutex
	live map[*memEntry]struct{}
}

// memEntry is one live buffer or texture. The call stack is kept as program
// counters, which is cheap, and made into names only when somebody asks.
type memEntry struct {
	acct  *memAccount
	bytes int64
	// Of a texture: its size and format. A buffer has no width.
	w, h, layers, mips, samples int
	format                      TextureFormat
	pcs                         [8]uintptr
}

// add counts e against the account (nil-safe) and returns it to keep on the
// resource, so its Release can give the bytes back.
func (a *memAccount) add(e memEntry) *memEntry {
	if a == nil || e.bytes <= 0 {
		return nil
	}
	p := new(memEntry)
	*p = e
	p.acct = a
	runtime.Callers(3, p.pcs[:]) // from the caller of buffer or texture
	a.n.Add(p.bytes)
	a.mu.Lock()
	if a.live == nil {
		a.live = map[*memEntry]struct{}{}
	}
	a.live[p] = struct{}{}
	a.mu.Unlock()
	return p
}

// buffer counts a buffer of n bytes.
func (a *memAccount) buffer(n int) *memEntry { return a.add(memEntry{bytes: int64(n)}) }

// texture counts a texture.
func (a *memAccount) texture(w, h, layers, mips, samples int, f TextureFormat) *memEntry {
	return a.add(memEntry{bytes: textureBytes(w, h, layers, mips, samples, f),
		w: w, h: h, layers: layers, mips: mips, samples: samples, format: f})
}

// release gives an entry's bytes back (nil-safe).
func (e *memEntry) release() {
	if e == nil {
		return
	}
	e.acct.n.Add(-e.bytes)
	e.acct.mu.Lock()
	delete(e.acct.live, e)
	e.acct.mu.Unlock()
}

// AllocatedBytes is how much memory the device's live buffers and
// textures take, as this package created them: each buffer's size, and
// each texture's texels over all its mip levels, layers and samples. It is
// the application's own count, not the driver's: alignment, padding and
// the swapchain's images are not in it, and a buffer the device refused
// counts until it is released. Cheap enough to read every frame (a
// performance overlay's VRAM line).
func (d *Device) AllocatedBytes() int64 {
	if d == nil || d.mem == nil {
		return 0
	}
	return d.mem.n.Load()
}

// Allocation is one kind of buffer or texture that a device holds.
type Allocation struct {
	// What is "buffer", or a texture's size and format, such as
	// "texture 2880x1800 bgra8unorm 4 samples".
	What string
	// By says where it was made: the calling functions outside this package,
	// innermost first.
	By    string
	Count int
	Bytes int64 // of all Count together
}

// Allocations lists what AllocatedBytes counts, the largest first. Equal
// textures made at the same place are one line, and so are all the buffers
// that one place made. It is for finding out where the memory goes, not for
// every frame.
func (d *Device) Allocations() []Allocation {
	if d == nil || d.mem == nil {
		return nil
	}
	d.mem.mu.Lock()
	live := make([]*memEntry, 0, len(d.mem.live))
	for e := range d.mem.live {
		live = append(live, e)
	}
	d.mem.mu.Unlock()
	at := map[[2]string]int{}
	var l []Allocation
	for _, e := range live { // an entry does not change after add
		k := [2]string{e.what(), e.by()}
		i, ok := at[k]
		if !ok {
			i = len(l)
			at[k] = i
			l = append(l, Allocation{What: k[0], By: k[1]})
		}
		l[i].Count++
		l[i].Bytes += e.bytes
	}
	slices.SortFunc(l, func(a, b Allocation) int {
		return cmp.Or(cmp.Compare(b.Bytes, a.Bytes), strings.Compare(a.What, b.What), strings.Compare(a.By, b.By))
	})
	return l
}

func (e *memEntry) what() string {
	if e.w == 0 {
		return "buffer"
	}
	s := fmt.Sprintf("texture %dx%d", e.w, e.h)
	if e.layers > 1 {
		s += fmt.Sprintf("x%d", e.layers)
	}
	s += " " + FormatName(e.format)
	if e.samples > 1 {
		s += fmt.Sprintf(" %d samples", e.samples)
	}
	if e.mips > 1 {
		s += " with mips"
	}
	return s
}

// byDepth is how many callers a line names.
const byDepth = 3

func (e *memEntry) by() string {
	n := 0
	for n < len(e.pcs) && e.pcs[n] != 0 {
		n++
	}
	if n == 0 {
		return ""
	}
	var names []string
	frames := runtime.CallersFrames(e.pcs[:n])
	for len(names) < byDepth {
		f, more := frames.Next()
		name := f.Function[strings.LastIndexByte(f.Function, '/')+1:]
		if name != "" && !strings.HasPrefix(name, "gpu.(*Device).") {
			names = append(names, fmt.Sprintf("%s:%d", name, f.Line))
		}
		if !more {
			break
		}
	}
	return strings.Join(names, " < ")
}

// textureBytes is the memory a texture of these dimensions holds: every
// mip level of every layer, times its samples.
func textureBytes(width, height, layers, mips, samples int, format TextureFormat) int64 {
	layers, mips, samples = max(layers, 1), max(mips, 1), max(samples, 1)
	var texels int64
	w, h := max(width, 1), max(height, 1)
	for range mips {
		texels += int64(w) * int64(h)
		w, h = max(w/2, 1), max(h/2, 1)
	}
	return texels * int64(layers) * int64(samples) * int64(BytesPerTexel(format))
}
