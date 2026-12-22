//go:build !js

package gpu

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"runtime"
	"sync"
	"testing"
	"unsafe"

	"github.com/sushvibez/gfx/ffi"
)

// Reviewer tests for the ticket "a Go callback moves the stack inside a
// native call" (#333), on gpu's side of it. None needs a GPU.

// rvStrlen is the C library's strlen, which reads its argument and calls
// nothing back.
func rvStrlen(t *testing.T) uintptr {
	t.Helper()
	names := []string{"libc.so.6", "libc.so"}
	switch runtime.GOOS {
	case "windows":
		names = []string{"msvcrt.dll"}
	case "darwin":
		names = []string{"/usr/lib/libSystem.B.dylib"}
	}
	lib, err := ffi.Open(names...)
	if err != nil {
		t.Skip(err)
	}
	addr, err := lib.Sym("strlen")
	if err != nil {
		t.Skip(err)
	}
	return addr
}

// rvStub has the shape of a generated stub (zffi_gen.go): a typed pointer
// parameter, converted in ffi.Call's argument list.
func rvStub(fn uintptr, text *[8]byte) uintptr {
	return ffi.Call(fn, uintptr(unsafe.Pointer(text)), 0, 0, 0, 0, 0)
}

type rvOwner struct{ text [8]byte }

var rvLen uintptr

// The rule's second leg is the compiler's: an object whose address is
// converted in ffi.Call's argument list is on the heap. gpu is another
// package than ffi, and its conversions sit in stubs that are inlined
// into their callers, so the directive has to travel with ffi.Call's
// export data and survive the inlining. Seen from here as the one
// allocation a local costs, directly and through a stub, and none for an
// object that is already off the stack.
func TestReviewFFI333CallMakesAnotherPackagesLocalEscape(t *testing.T) {
	strlen := rvStrlen(t)
	direct := testing.AllocsPerRun(100, func() {
		text := [8]byte{'h', 'e', 'l', 'l', 'o'}
		rvLen = ffi.Call(strlen, uintptr(unsafe.Pointer(&text)), 0, 0, 0, 0, 0)
	})
	if rvLen != 5 || direct != 1 {
		t.Errorf("a local passed to ffi.Call from gpu: strlen %d (want 5), %.0f allocs (want 1: the local, moved off the stack)", rvLen, direct)
	}
	stub := testing.AllocsPerRun(100, func() {
		text := [8]byte{'h', 'e', 'l', 'l', 'o', '!'}
		rvLen = rvStub(strlen, &text)
	})
	if rvLen != 6 || stub != 1 {
		t.Errorf("a local passed through a stub: strlen %d (want 6), %.0f allocs (want 1: the local, moved off the stack)", rvLen, stub)
	}
	o := &rvOwner{text: [8]byte{'h', 'i'}}
	held := testing.AllocsPerRun(100, func() {
		rvLen = rvStub(strlen, &o.text)
	})
	if rvLen != 2 || held != 0 {
		t.Errorf("a long-lived object's field through a stub: strlen %d (want 2), %.0f allocs (want 0)", rvLen, held)
	}
}

// rvFree is the slots of a pool that are free right now. Borrowing them
// all and giving them back leaves the pool as it was.
func rvFree[T any](p *ffi.Pool[T]) map[int]bool {
	free := map[int]bool{}
	for {
		_, slot := p.Get()
		if slot < 0 {
			break
		}
		free[slot] = true
	}
	for slot := range free {
		p.Put(slot)
	}
	return free
}

// rvPanics runs f and reports whether it panicked.
func rvPanics(f func()) (panicked bool) {
	defer func() { panicked = recover() != nil }()
	f()
	return false
}

// DEFECT (minor). The four places gpu borrows from an ffi.Pool give the
// loan back on the ordinary way out only. A panic between Get and Put
// that somebody recovers (a nil view or buffer here; anything a callback
// or a later line raises in general) leaves the slot lent for good, and
// once 16 are gone that path allocates on every call for the rest of the
// process, which is what the pool was there to avoid. Nothing wrong is
// read or written; the loss is silent.
func TestReviewFFI333PoolLoanReturnedWhenTheCallPanics(t *testing.T) {
	passesBefore, submitsBefore := rvFree(&passBlockPool), rvFree(&submitBatches)
	// Whatever this test leaves lent, give back, so later tests see the
	// pools as they were.
	defer func() {
		for slot := range passesBefore {
			passBlockPool.Put(slot)
		}
		for slot := range submitsBefore {
			submitBatches.Put(slot)
		}
	}()
	const n = 3
	for i := 0; i < n; i++ {
		var e CommandEncoder
		if !rvPanics(func() { e.BeginRenderPassTargets([]PassColor{{}}, nil) }) { // a nil view
			t.Fatal("BeginRenderPassTargets with a nil view did not panic; the test needs another way in")
		}
		var q Queue
		if !rvPanics(func() { q.Submit(nil) }) { // a nil command buffer
			t.Fatal("Submit of a nil buffer did not panic; the test needs another way in")
		}
	}
	if lost := len(passesBefore) - len(rvFree(&passBlockPool)); lost != 0 {
		t.Errorf("%d pass-block loans were not given back after %d begin calls panicked", lost, n)
	}
	if lost := len(submitsBefore) - len(rvFree(&submitBatches)); lost != 0 {
		t.Errorf("%d submit-batch loans were not given back after %d Submit calls panicked", lost, n)
	}
}

// DEFECT (minor). TestNativePointersGoThroughFFI says it sees "a
// conversion of an expression spelled unsafe.Pointer(...), or of a name
// declared unsafe.Pointer in the same function". A name declared with :=,
// which is how Go code declares most of its names, is not seen: the two
// lines below turn the address of a stack object into a word wgpu would
// read, outside any ffi call, and the guard's own helpers call the
// conversion harmless. The first case is the control: the one-line
// spelling is seen.
func TestReviewFFI333GuardSeesPointerDeclaredWithShortVarDecl(t *testing.T) {
	cases := []struct {
		name, body string
	}{
		{"one expression", `var desc struct{ next uintptr }; var x int
			desc.next = uintptr(unsafe.Pointer(&x))`},
		{"var with a type", `var desc struct{ next uintptr }; var x int
			var p unsafe.Pointer = unsafe.Pointer(&x)
			desc.next = uintptr(p)`},
		{"short variable declaration", `var desc struct{ next uintptr }; var x int
			p := unsafe.Pointer(&x)
			desc.next = uintptr(p)`},
	}
	for _, c := range cases {
		src := "package gpu\nimport \"unsafe\"\nfunc f() {\n" + c.body + "\n}\n"
		f, err := parser.ParseFile(token.NewFileSet(), "case.go", src, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		fn := f.Decls[len(f.Decls)-1].(*ast.FuncDecl)
		names := unsafePointerNames(fn)
		seen := 0
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) != 1 {
				return true
			}
			if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "uintptr" && isUnsafePointer(call.Args[0], names) {
				seen++
			}
			return true
		})
		if seen != 1 {
			t.Errorf("%s: the guard sees %d pointer-to-uintptr conversions, want 1", c.name, seen)
		}
	}
}

// ---- round 2 (commit 0280084) ----

// rvDevice is a device and its queue for one test, or a skip where there
// is no wgpu to load.
func rvDevice(t *testing.T) (*Device, *Queue) {
	t.Helper()
	if err := Load(libPath(t)); err != nil {
		t.Skip(err)
	}
	inst, err := NewInstance()
	if err != nil {
		t.Skip(err)
	}
	adapter, err := inst.RequestAdapter(nil)
	if err != nil {
		t.Skip(err)
	}
	dev, err := adapter.RequestDevice()
	if err != nil {
		t.Skip(err)
	}
	q := dev.Queue()
	t.Cleanup(func() { q.Release(); dev.Release(); adapter.Release(); inst.Release() })
	return dev, q
}

// rvHoldAll borrows every value a pool has left and returns the slots.
func rvHoldAll[T any](p *ffi.Pool[T]) []int {
	var slots []int
	for {
		_, slot := p.Get()
		if slot < 0 {
			return slots
		}
		slots = append(slots, slot)
	}
}

// rvFirstDiff is the first index at which two byte slices differ, or -1.
func rvFirstDiff(a, b []byte) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i
		}
	}
	if len(a) != len(b) {
		return min(len(a), len(b))
	}
	return -1
}

// WriteBlock writes exactly the bytes it is given, where it is told to,
// at every size around its limit: nothing, a few bytes, the last size
// that fits a borrowed block, the limit itself, the first size that does
// not fit and one several blocks long, each at an offset of its own with
// a gap after it that must stay as it was (a block handed to wgpu whole,
// not cut to the length copied, would write over the gap). The caller's
// bytes are left alone, a write made while every block is lent still
// arrives (the allocated spare), and no block stays lent.
func TestReviewFFI333R2WriteBlockAtEverySizeAroundItsLimit(t *testing.T) {
	dev, q := rvDevice(t)
	const size = 16 << 10
	buf := dev.CreateBuffer(BufferStorage|BufferCopyDst|BufferCopySrc, size)
	defer buf.Release()
	want := bytes.Repeat([]byte{0xEE}, size)
	q.WriteBuffer(buf, 0, want)
	free := len(rvFree(&writeBlocks))
	errs := ErrorCount()

	off := 4
	write := func(i, n int) {
		src := make([]byte, n)
		for j := range src {
			src[j] = byte(i*31 + j*7 + 1)
		}
		keep := append([]byte(nil), src...)
		q.WriteBlock(buf, off, src)
		if d := rvFirstDiff(src, keep); d >= 0 {
			t.Errorf("WriteBlock of %d bytes changed its caller's byte %d", n, d)
		}
		copy(want[off:], keep)
		off += n + 8
	}
	sizes := []int{0, 4, 60, WriteBlockMax - 4, WriteBlockMax, WriteBlockMax + 4, 3 * WriteBlockMax}
	for i, n := range sizes {
		write(i, n)
	}
	held := rvHoldAll(&writeBlocks)
	write(len(sizes), 64) // every block lent: the spare
	for _, slot := range held {
		writeBlocks.Put(slot)
	}

	got, err := dev.ReadBuffer(q, buf, size)
	if err != nil {
		t.Fatal(err)
	}
	if d := rvFirstDiff(got, want); d >= 0 {
		t.Errorf("the buffer differs from what was written at byte %d (%#x, want %#x) of %d", d, got[d], want[d], size)
	}
	if n := ErrorCount() - errs; n != 0 {
		t.Errorf("%d device errors", n)
	}
	if now := len(rvFree(&writeBlocks)); now != free {
		t.Errorf("%d of WriteBlock's blocks are still lent", free-now)
	}

	// A local of the limit's size stays a local; one past it costs the
	// copy WriteBlock's comment names, and is still not moved itself.
	q.WriteBlock(buf, 0, want[:WriteBlockMax]) // warm
	atLimit := testing.AllocsPerRun(50, func() {
		var u [WriteBlockMax]byte
		u[0], u[WriteBlockMax-1] = 1, 2
		q.WriteBlock(buf, 0, u[:])
	})
	if atLimit != 0 {
		t.Errorf("WriteBlock of a local of WriteBlockMax bytes: %.0f allocs, want 0", atLimit)
	}
	past := testing.AllocsPerRun(50, func() {
		var u [WriteBlockMax + 4]byte
		u[0], u[WriteBlockMax+3] = 1, 2
		q.WriteBlock(buf, 0, u[:])
	})
	if past != 1 {
		t.Errorf("WriteBlock of a local of WriteBlockMax+4 bytes: %.0f allocs, want 1 (its copy)", past)
	}
}

// WriteBlock from many goroutines at once: every write has a place of
// its own in the buffer and bytes that name the goroutine and the round,
// so a block lent to two writers at once, or returned while wgpu still
// reads it, shows as a write that arrived with another's bytes. Twelve
// of the sixteen blocks are held for the length of the test, so most
// writers are on the allocated spare and the rest contend for four.
func TestReviewFFI333R2WriteBlockFromManyGoroutines(t *testing.T) {
	dev, q := rvDevice(t)
	const (
		workers = 48
		rounds  = 120
		region  = 64
	)
	buf := dev.CreateBuffer(BufferStorage|BufferCopyDst|BufferCopySrc, workers*rounds*region)
	defer buf.Release()
	free := len(rvFree(&writeBlocks))
	errs := ErrorCount()
	held := rvHoldAll(&writeBlocks)
	for len(held) > 12 {
		writeBlocks.Put(held[len(held)-1])
		held = held[:len(held)-1]
	}
	fill := func(u *[region]byte, g, r int) {
		u[0], u[1], u[2] = byte(g), byte(r), byte(r>>8)
		for i := 3; i < region; i++ {
			u[i] = byte(i + g*3 + r*5)
		}
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	for g := 0; g < workers; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			<-start
			for r := 0; r < rounds; r++ {
				var u [region]byte
				fill(&u, g, r)
				q.WriteBlock(buf, (g*rounds+r)*region, u[:])
			}
		}(g)
	}
	close(start)
	wg.Wait()
	for _, slot := range held {
		writeBlocks.Put(slot)
	}
	got, err := dev.ReadBuffer(q, buf, workers*rounds*region)
	if err != nil {
		t.Fatal(err)
	}
	wrong := 0
	for g := 0; g < workers; g++ {
		for r := 0; r < rounds; r++ {
			var u [region]byte
			fill(&u, g, r)
			at := (g*rounds + r) * region
			if !bytes.Equal(got[at:at+region], u[:]) {
				if wrong++; wrong == 1 {
					t.Errorf("goroutine %d, round %d: its write arrived as bytes of goroutine %d, round %d", g, r, got[at], int(got[at+1])|int(got[at+2])<<8)
				}
			}
		}
	}
	if wrong != 0 {
		t.Errorf("%d of %d concurrent writes did not arrive as they were made", wrong, workers*rounds)
	}
	if n := ErrorCount() - errs; n != 0 {
		t.Errorf("%d device errors", n)
	}
	if now := len(rvFree(&writeBlocks)); now != free {
		t.Errorf("%d of WriteBlock's blocks are still lent", free-now)
	}
}

// The two upload paths give their loans back when the write panics
// (round 1's finding 2 named four pools; the pass and submit pools are in
// TestReviewFFI333PoolLoanReturnedWhenTheCallPanics). A nil texture or
// buffer is the way in: both are first touched after the loan is taken.
func TestReviewFFI333R2UploadLoansReturnedWhenTheWritePanics(t *testing.T) {
	texBefore, blkBefore := rvFree(&textureWrites), rvFree(&writeBlocks)
	defer func() {
		for slot := range texBefore {
			textureWrites.Put(slot)
		}
		for slot := range blkBefore {
			writeBlocks.Put(slot)
		}
	}()
	const n = 3
	for i := 0; i < n; i++ {
		var q Queue
		if !rvPanics(func() { q.writeTextureBands(nil, 0, 0, 0, 0, 1, 1, 4, writeChunk, []byte{1, 2, 3, 4}) }) {
			t.Fatal("a texture write to a nil texture did not panic; the test needs another way in")
		}
		if !rvPanics(func() { q.WriteBlock(nil, 0, []byte{1, 2, 3, 4}) }) {
			t.Fatal("WriteBlock to a nil buffer did not panic; the test needs another way in")
		}
	}
	if lost := len(texBefore) - len(rvFree(&textureWrites)); lost != 0 {
		t.Errorf("%d texture-write loans were not given back after %d writes panicked", lost, n)
	}
	if lost := len(blkBefore) - len(rvFree(&writeBlocks)); lost != 0 {
		t.Errorf("%d write-block loans were not given back after %d writes panicked", lost, n)
	}
}

// rvTarget is a colour target of a test and its view.
type rvTarget struct {
	tex  *Texture
	view *TextureView
}

func rvNewTarget(t *testing.T, dev *Device, w, h int) rvTarget {
	tex := dev.CreateRenderTexture(w, h, FormatRGBA8Unorm)
	view := tex.CreateView()
	t.Cleanup(func() { view.Release(); tex.Release() })
	return rvTarget{tex, view}
}

// rvAllPixels reports whether every RGBA8 texel of a target is want.
func rvAllPixels(t *testing.T, dev *Device, q *Queue, tg rvTarget, w, h int, want [4]byte) bool {
	t.Helper()
	pix, err := dev.ReadTexture(q, tg.tex, w, h)
	if err != nil {
		t.Fatal(err)
	}
	if len(pix) != w*h*4 {
		t.Fatalf("read back %d bytes, want %d", len(pix), w*h*4)
	}
	for i := 0; i < len(pix); i += 4 {
		if [4]byte(pix[i:i+4]) != want {
			t.Logf("texel %d is %v, want %v", i/4, pix[i:i+4], want)
			return false
		}
	}
	return true
}

// beginPass copies its caller's attachments into a borrowed block, and a
// block comes back as its last borrower left it. Here every block of the
// pool is left the way a pass with four colour targets and a depth
// target of another size leaves it (all of them alive, so nothing here
// can crash), and then passes of each shape are begun: four colour
// targets and no depth, one with depth, depth alone, one alone. Each
// target must hold its own clear colour (no attachment dropped, none
// given another's), wgpu must report nothing (an attachment left over
// from the last borrower is of another size, which it refuses), and the
// last borrower's targets must be as they were, never cleared.
func TestReviewFFI333R2BeginPassGivesWgpuOnlyWhatItWasGiven(t *testing.T) {
	dev, q := rvDevice(t)
	const stale, w, h = 32, 8, 4
	var old [MaxPassColors]rvTarget
	for i := range old {
		old[i] = rvNewTarget(t, dev, stale, stale)
	}
	oldDepth := dev.CreateDepthTexture(stale, stale)
	oldDepthView := oldDepth.CreateView()
	defer oldDepth.Release()
	defer oldDepthView.Release()
	var slots []int
	for {
		pb, slot := passBlockPool.Get()
		if slot < 0 {
			break
		}
		slots = append(slots, slot)
		for i := range pb.color {
			pb.color[i] = renderPassColorAttachment{view: old[i].view.h, depthSlice: depthSliceUndefined,
				loadOp: loadOpClear, storeOp: storeOpStore, clearValue: wgpuColor{1, 1, 1, 1}}
		}
		pb.depth = renderPassDepthStencilAttachment{view: oldDepthView.h, depthLoadOp: loadOpClear, depthStoreOp: storeOpStore, depthClearValue: 1}
		pb.desc = renderPassDescriptor{colorAttachmentCount: MaxPassColors,
			colorAttachments:       ffi.Ptr(unsafe.Pointer(&pb.color[0])),
			depthStencilAttachment: ffi.Ptr(unsafe.Pointer(&pb.depth))}
	}
	for _, slot := range slots {
		passBlockPool.Put(slot)
	}
	if len(slots) == 0 {
		t.Fatal("no pass block was free to prepare")
	}
	errs := ErrorCount()

	var four [MaxPassColors]rvTarget
	clears := [MaxPassColors]Color{{R: 1, A: 1}, {G: 1, A: 1}, {B: 1, A: 1}, {R: 1, G: 1, B: 1}}
	wants := [MaxPassColors][4]byte{{255, 0, 0, 255}, {0, 255, 0, 255}, {0, 0, 255, 255}, {255, 255, 255, 0}}
	var colors []PassColor
	for i := range four {
		four[i] = rvNewTarget(t, dev, w, h)
		colors = append(colors, PassColor{View: four[i].view, Clear: clears[i]})
	}
	withDepth, alone := rvNewTarget(t, dev, w, h), rvNewTarget(t, dev, w, h)
	depth := dev.CreateDepthTexture(w, h)
	depthView := depth.CreateView()
	defer depth.Release()
	defer depthView.Release()
	shadow := dev.CreateShadowMap(16)
	shadowView := shadow.CreateView()
	defer shadow.Release()
	defer shadowView.Release()

	enc := dev.CreateCommandEncoder()
	enc.BeginRenderPassTargets(colors, nil).End()
	enc.BeginRenderPassDepth(withDepth.view, depthView, Color{R: 1, B: 1, A: 1}).End()
	enc.BeginShadowPass(shadowView).End()
	enc.BeginRenderPass(alone.view, Color{G: 1, B: 1, A: 1}).End()
	q.Submit(enc.Finish())
	dev.WaitIdle()

	for i := range four {
		if !rvAllPixels(t, dev, q, four[i], w, h, wants[i]) {
			t.Errorf("target %d of a pass with %d colour targets does not hold its clear colour", i, MaxPassColors)
		}
	}
	if !rvAllPixels(t, dev, q, withDepth, w, h, [4]byte{255, 0, 255, 255}) {
		t.Error("the colour target of a pass with a depth target does not hold its clear colour")
	}
	if !rvAllPixels(t, dev, q, alone, w, h, [4]byte{0, 255, 255, 255}) {
		t.Error("the target of a single-target pass does not hold its clear colour")
	}
	for i := range old {
		if !rvAllPixels(t, dev, q, old[i], stale, stale, [4]byte{}) {
			t.Errorf("target %d of the block's last borrower was drawn to by a pass that was not given it", i)
		}
	}
	if n := ErrorCount() - errs; n != 0 {
		t.Errorf("%d device errors from passes begun on blocks another pass had used", n)
	}
	if now := len(rvFree(&passBlockPool)); now != len(slots) {
		t.Errorf("%d pass blocks are still lent", len(slots)-now)
	}
}

// The source guard after its extension, on cases of the reviewer's own.
// right is what the rule needs (the number of conversions that leave a
// stack object's address in a word the compiler does not see); now is
// what the guard reports at 0280084 where that differs. The test holds
// the guard to now, so a change that closes a gap, or opens one, shows
// here; the rows where the two differ are the review's findings.
func TestReviewFFI333R2GuardCases(t *testing.T) {
	const same = -1
	cases := []struct {
		name, src  string
		right, now int
	}{
		// Violations it must report, and does.
		{"arithmetic on the conversion in an ffi call's arguments (the directive covers the bare conversion only)",
			`func f() { var x [2]int; ffi.Call(fn, uintptr(unsafe.Pointer(&x))+8, 0, 0, 0, 0, 0) }`, 1, same},
		{"in the slice given to CallStack",
			`func f() { var x int; ffi.CallStack(fn, 0, 0, 0, 0, 0, 0, []uintptr{uintptr(unsafe.Pointer(&x))}) }`, 1, same},
		{"an argument of another call inside an ffi call's arguments",
			`func f() { var x int; ffi.Call(fn, id(uintptr(unsafe.Pointer(&x))), 0, 0, 0, 0, 0) }`, 1, same},
		{"ffi.Call through a variable (the directive does not follow one)",
			`func f() { var x int; call := ffi.Call; call(fn, uintptr(unsafe.Pointer(&x)), 0, 0, 0, 0, 0) }`, 1, same},
		{"for a uintptr parameter of a stub",
			`func f() { var x int; stub(fn, uintptr(unsafe.Pointer(&x))) }`, 1, same},
		{"a pointer that came through a typed pointer",
			`func f() { var x [8]byte; b := &x[0]; d.next = uintptr(unsafe.Pointer(b)) }`, 1, same},
		{"a name declared in a for statement",
			`func f() { var x [4]int; for p := unsafe.Pointer(&x); ; { d.next = uintptr(p); break } }`, 1, same},
		{"two names in one declaration",
			`func f() { var x, y int; p, q := unsafe.Pointer(&x), unsafe.Pointer(&y); d.next = uintptr(p) + uintptr(q) }`, 2, same},
		// Valid code it must leave alone, and does.
		{"a pointer parameter of a stub",
			`func f() { var x int; stub2(fn, unsafe.Pointer(&x)) }`, 0, same},
		{"a named pointer in an ffi call's arguments",
			`func f(p unsafe.Pointer) { ffi.Call(fn, uintptr(p), 0, 0, 0, 0, 0) }`, 0, same},
		{"in CallStack's and CallF's word arguments",
			`func f() { var x, y int; ffi.CallStack(fn, uintptr(unsafe.Pointer(&x)), 0, 0, 0, 0, 0, nil); ffi.CallF(fn, uintptr(unsafe.Pointer(&y)), 0, 0, 0, 0, 0, nil) }`, 0, same},
		{"an integer converted, a pointer nowhere",
			`func f() { n := len(s); d.next = uintptr(n) + uintptr(unsafe.Sizeof(n)) }`, 0, same},
		// Where it is wrong (nits: see the review).
		{"MISSED: the conversion's type in parentheses, which gofmt keeps",
			`func f() { var x int; d.next = (uintptr)(unsafe.Pointer(&x)) }`, 1, 0},
		{"MISSED: unsafe.Pointer in parentheses",
			`func f() { var x int; d.next = uintptr((unsafe.Pointer)(&x)) }`, 1, 0},
		{"MISSED: a word type of the package's own",
			`type word uintptr; func f() { var x int; d.next = uintptr(word(unsafe.Pointer(&x))) }`, 1, 0},
		{"REJECTED though valid: an integer that shares its name with a pointer of another scope",
			`func f(p unsafe.Pointer) { ffi.Call(fn, uintptr(p), 0, 0, 0, 0, 0); for _, v := range s { p := len(v); d.next += uintptr(p) } }`, 0, 1},
	}
	for _, c := range cases {
		src := "package gpu\nimport (\"unsafe\"; \"github.com/sushvibez/gfx/ffi\")\nvar d struct{ next uintptr }\nvar s []string\n" + c.src + "\n"
		f, err := parser.ParseFile(token.NewFileSet(), "case.go", src, 0)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		got := 0
		for _, decl := range f.Decls[3:] { // after the import and the two vars
			got += len(strayConversions(decl))
		}
		now := c.now
		if now == same {
			now = c.right
		}
		if got != now {
			t.Errorf("%s: the guard reports %d conversions; it reported %d at 0280084, and the rule needs %d", c.name, got, now, c.right)
		}
	}
}
