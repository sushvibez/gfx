# GPU, FFI, ECS and memory

This page covers the four packages under the renderers: `gpu` (the WebGPU
mirror), `ffi` (how native libraries are called without cgo), `ecs` (the
component store whose columns the GPU reads) and `mem` (the arena module,
which is still a stub). DESIGN.md §4–§7 are the design documents; the
*Status* notes there record where the implementation differs, and this
page describes what exists today.

## The gpu package

`gpu` is a thin, faithful Go mirror of WebGPU. Descriptors are structs,
failures are errors, and every resource has an explicit `Release`. There
is no layer underneath it (WebGPU already is the hardware abstraction) and
no convenience on top of it — materials, meshes and the render graph live
in `render`. WGSL is the only shader language.

Two backends share one API:

| Backend | Build | How |
|---------|-------|-----|
| Native (Windows, Linux, Android) | `!js` | wgpu-native loaded through `ffi`; bindings hand-mirrored from `webgpu.h`, pinned to the wgpu-native **v29.0.0.0** ABI (`scripts/fetch-wgpu.sh`) |
| Web | `js` | the browser's `navigator.gpu` through `syscall/js`; each encoder call is one JS call today |

What the web backend does not have: `Load`, `Probe`, `DefaultLibNames`,
`ReadBuffer` (readback is native-only; `ReadTexture` exists on js and
returns an error, so a screenshot path builds for the browser), dual-source blending (`Device.DualSourceBlending`
reports false) and MSAA textures. The design's WGSL-reflection codegen for
bind-group layouts is not built; pipelines use auto-derived layouts
(`Pipeline.BindGroupLayout(i)`).

### Loading the library

Native code first opens wgpu-native. `gpu.NewInstance` does it on demand;
`gpu.Load` is the explicit form. Both take the library paths to try, in
order, and fall back to `gpu.DefaultLibNames()` (`wgpu_native.dll`,
`libwgpu_native.so`, `libwgpu_native.dylib`). The first `Load` wins and
later calls return its result.

`gpu/plat` holds the per-platform glue applications use instead of calling
the surface constructors directly:

```go
inst, err := gpu.NewInstance(plat.LibPaths()...)   // $GFX_WGPU_LIB, beside the exe, build/wgpu/, system path
surface, err := plat.NewSurface(inst, win)          // app.Window -> gpu.Surface (X11, Win32, Android, canvas)
```

`plat.LibPaths()` prefers `GFX_WGPU_LIB`, then the library beside the
executable (or in `wgpu/` next to it), then `build/wgpu/` searched upward
from the working directory, then the system search path. On the web it
returns nil.

Environment knobs read by the native backend:

| Variable | Effect |
|----------|--------|
| `GFX_WGPU_LIB` | path of the wgpu-native library |
| `GFX_WGPU_LOG=error,warn,info,debug,trace` | route wgpu-native's log at that level to stderr |
| `GFX_WGPU_BACKEND=vulkan,dx12,gl,metal,all` | backend mask (Windows defaults to DX12, everything else to all) |
| `GFX_WGPU_PRESENT=immediate,mailbox,fifo` | present mode (default FIFO; `SetPresentOverride` wins over it) |
| `GFX_WGPU_POWER=low,high` | adapter power preference (default high-performance, so hybrid laptops do not land on the software adapter) |
| `GFX_WGPU_DX12_SWAPCHAIN=hwnd,visual` | DX12 swapchain kind (default: DirectComposition visual) |
| `GFX_UPLOAD_TRACE=1`, `GFX_UPLOAD_TIMING=1`, `GFX_CALLS=1` | upload and call-count diagnostics (see Statistics) |

Each variable takes one of the listed values.

### Probe

`gpu.Probe` is the smallest proof that the no-cgo path works on a machine:
it loads the library, acquires an adapter, device and queue with no window
and no surface, releases them and reports what it found.

```go
info, err := gpu.Probe(paths...)   // *gpu.ProbeInfo
fmt.Println(info)                  // "wgpu 29.0.0.0: <adapter> (discrete-gpu, vulkan, <vendor>, vendor=0x.... device=0x...., driver ...)"
```

`ProbeInfo` carries `WGPUVersion`, `Adapter`, `Vendor`, `Driver`, `Backend`,
`AdapterType`, `VendorID` and `DeviceID`. `examples/probe` is exactly this
call with the library-path search in front of it:

```sh
scripts/fetch-wgpu.sh
cd examples && go run ./probe
```

### Instance, adapter, device

```go
inst, err := gpu.NewInstance(plat.LibPaths()...)
surface, err := plat.NewSurface(inst, win)
adapter, err := inst.RequestAdapter(surface)   // nil surface for headless work
device, err := adapter.RequestDevice()
queue := device.Queue()
```

`RequestAdapter` takes the surface the adapter must be compatible with, or
nil. `RequestDevice` asks for the adapter's own `maxBufferSize` and
`maxStorageBufferBindingSize` (so a large asset can use the memory the GPU
has instead of WebGPU's 256 MB / 128 MB defaults), requests
`DualSourceBlending` where the adapter offers it, and routes uncaptured
device errors to stderr. `device.Limits()` reports the buffer limits the
device was created with; the package constants `gpu.MaxBufferSize` and
`gpu.MaxStorageBindingSize` are the WebGPU minimums a device falls back
to. `CreateBuffer` prints a stack trace when a request exceeds the limit,
because wgpu itself only logs a validation error and hands back an invalid
handle that aborts at the next draw.

`gpu.ErrorCount()` counts uncaptured device errors. Code that builds an
optional pipeline from shaders it did not write reads the count around the
calls and treats a change as failure, since wgpu still returns a non-nil
object after a validation error.

### Surfaces and frames

```go
format := surface.PreferredFormat(adapter)
w, h := win.Size()
surface.Configure(device, w, h, format)

win.EachFrame(func() bool {
    tex, ok := surface.CurrentTexture()
    if !ok {
        surface.Configure(device, w, h, format) // outdated swap chain
        return true
    }
    view := tex.CreateView()
    enc := device.CreateCommandEncoder()
    pass := enc.BeginRenderPass(view, gpu.Color{R: 0.05, G: 0.05, B: 0.08, A: 1})
    pass.SetPipeline(pipeline)
    pass.Draw(3, 1, 0, 0)
    pass.End()
    queue.Submit(enc.Finish())
    surface.Present()
    view.Release()
    tex.Release()
    return true
})
```

Present before releasing the swapchain texture: releasing first drops the
reference presentation needs. `Surface.SetTransparent(adapter)` (call
before `Configure`) picks a compositor alpha mode that honours the
framebuffer alpha where the surface supports one.

### Resources

Every resource is a handle with `Release`. `Queue.Submit` releases the
command buffers it submits. The catalogue:

| Resource | Create | Notes |
|----------|--------|-------|
| `ShaderModule` | `CreateShaderModuleWGSL(label, src)`, `CreateShaderModuleSPIRV(label, code)` | SPIR-V is for shaders that ship compiled; WGSL is the language |
| `Buffer` | `CreateBuffer(usage, size)` | usage flags `BufferMapRead`, `BufferCopySrc`, `BufferCopyDst`, `BufferIndex`, `BufferVertex`, `BufferUniform`, `BufferStorage`; `Size()` |
| `Texture` | `CreateTexture2D(w, h, format, usage)`, `CreateTexture2DMips(…, mips)`, `CreateTexture2DArray(w, h, layers, …)`, `CreateRenderTexture(w, h, format)`, `CreateMSAATexture(…, samples)`, `CreateDepthTexture(w, h)`, `CreateShadowMap(size)` | usage flags `TextureCopySrc`, `TextureCopyDst`, `TextureBinding`, `TextureRenderAttachment`; `CreateView()`, `CreateViewArray(format, layers)` |
| `Sampler` | `CreateSampler(linear)`, `CreateSamplerRepeat(linear)`, `CreateSamplerMip(repeat, maxAnisotropy)`, `CreateComparisonSampler()` | the comparison sampler is less-equal with hardware 2x2 PCF, for shadow maps |
| `RenderPipeline` | `CreateRenderPipeline(*RenderPipelineDesc)` | `BindGroupLayout(i)` returns the auto-derived layout |
| `ComputePipeline` | `CreateComputePipeline(module, entry)` | `BindGroupLayout(i)` |
| `BindGroup` | `CreateBindGroup(layout, entries...)` | each `BindGroupEntry{Binding, Sampler/TextureView/Buffer}` sets exactly one resource |

Texture formats are named constants: `FormatRGBA8Unorm` (offscreen and
readback), `FormatBGRA8Unorm` (what most native surfaces prefer; a readback
of it is blue-first), `FormatR8Unorm` (coverage masks), `FormatRGBA16Float`
(HDR targets, not readable with `ReadTexture`) and `FormatDepth32Float`.
`TextureFormat` is a `uint32` natively and a `string` on the web, so code
must use the constants, never literals. `BytesPerTexel(format)` gives the
upload row stride; `MipLevels(w, h)` the length of a full mip chain.

Uploads go through the queue: `WriteBuffer(buf, offset, data)`,
`WriteTexture(tex, w, h, data)`, `WriteTextureRows(tex, w, y, h, data)`,
`WriteTextureMip(tex, mip, w, h, data)`, `WriteTextureLayer` and
`WriteTextureRegion` for arrays. The bytes of an upload are handed to
wgpu where they are, so natively they are never on a goroutine's stack:
a block built in a local and given to `WriteBuffer` is allocated on each
write. `WriteBlock(buf, offset, data)` is for those (a uniform struct, a
few parameters, up to `WriteBlockMax` = 1024 bytes): it copies the block
into memory of `gpu`'s own first, the local stays a local, and a
per-frame write allocates nothing. `WriteBuffer` splits writes into 1 MiB
chunks (wgpu-native serves those from its staging belt; larger writes get
a dedicated allocation and cost 25–200 ms) and the queue flushes itself
with an empty submit once 16 MiB have been staged since the last one.
`Queue.Flush()` does that on demand; `Device.Tick()` polls the device so
wgpu can reclaim staging memory between submits and `Device.WaitIdle()`
blocks until every submitted command buffer has finished.

### Render pipelines

`RenderPipelineDesc` is the pipeline shape the renderers need rather than
the whole WebGPU descriptor:

| Field | Meaning |
|-------|---------|
| `Shader`, `VertexEntry`, `FragmentEntry` | one WGSL module with both stages |
| `FragmentShader` | a separate module for the fragment stage (SPIR-V shipped per stage) |
| `Format` | the colour target format |
| `VertexLayouts` | `[]VertexLayout{Stride, Attrs, StepMode}`; `VertexAttr{Format, Offset, Location}`; formats `VertexFloat32x2/3/4`, `VertexUint16x4`; `StepVertex` (default) or `StepInstance` |
| `AlphaBlend` | standard source-over blending |
| `Blend` | an explicit `BlendDesc{Color, Alpha BlendComponent{Op, Src, Dst}}`, wins over `AlphaBlend` (multiply, screen, darken, lighten are just equations) |
| `DualSrcBlend` | dual-source blending for subpixel text; `CreateRenderPipeline` returns an error when the device lacks the feature so callers can fall back |
| `DepthTest` | Depth32Float attachment, less-compare, write |
| `CullBack`, `Samples`, `Lines`, `NoColorTarget` | back-face culling; MSAA sample count (must match the pass target); line-list topology; a depth-only pass whose fragment stage only discards |

Passes come from the command encoder: `BeginRenderPass(view, clear)`,
`BeginRenderPassLoad(view)` (keeps the contents — how the 2D UI draws over a
3D frame), `BeginRenderPassResolve`/`BeginRenderPassResolveLoad` (MSAA
into a resolve target), `BeginRenderPassDepth(view, depth, clear)`,
`BeginRenderPassDepthKeep(view, depth)` (clears depth, keeps colour — split
screens), `BeginShadowPass(depth)` (depth only, cleared to 1) and
`BeginComputePass()`. A `RenderPass` has `SetPipeline`, `SetBindGroup`,
`SetVertexBuffer(slot, buf)`, `SetIndexBuffer(buf)` (32-bit indices),
`Draw(vertexCount, instanceCount, firstVertex, firstInstance)`,
`DrawIndexed(indexCount, instanceCount)`,
`DrawIndexedInstanced(indexCount, instanceCount, firstInstance)`,
`DrawIndexedBase(indexCount, instanceCount, firstIndex, baseVertex, firstInstance)`
(meshes packed into shared vertex and index buffers),
`SetScissor`, `SetViewport` and `End`.

`examples/triangle` is the whole stack in one file: window, instance,
surface, adapter, device, a WGSL module with a vertex array baked into the
shader, one pipeline, one draw per frame. It builds for native, web and
Android; only the entry point differs.

### Compute

```go
module, err := device.CreateShaderModuleWGSL("double", `
@group(0) @binding(0) var<storage, read_write> values : array<f32>;
@compute @workgroup_size(64)
fn main(@builtin(global_invocation_id) id : vec3u) {
    if (id.x < arrayLength(&values)) { values[id.x] = values[id.x] * 2.0; }
}`)
pipeline, err := device.CreateComputePipeline(module, "main")
bind := device.CreateBindGroup(pipeline.BindGroupLayout(0), gpu.BindGroupEntry{Binding: 0, Buffer: buf})

enc := device.CreateCommandEncoder()
pass := enc.BeginComputePass()
pass.SetPipeline(pipeline)
pass.SetBindGroup(0, bind)
pass.Dispatch((n+63)/64, 1, 1)
pass.End()
queue.Submit(enc.Finish())

out, err := device.ReadBuffer(queue, buf, len(data)) // buf needs BufferCopySrc
```

That is `gpu/compute_test.go`, which runs headlessly against the fetched
library (`GFX_WGPU_LIB` or `build/wgpu/`; the test skips when neither is
present). Dispatch is capped at 65535 workgroups per dimension, so a large
one-dimensional problem is laid out as a 2D grid — `examples/particles`
does this with an `xstride` parameter.

### Headless rendering and readback

Rendering without a window is the same code with a render texture in place
of the surface, and is how CI and the examples' `-screenshot` flags work:

```go
adapter, _ := inst.RequestAdapter(nil)
device, _ := adapter.RequestDevice()
target := device.CreateRenderTexture(W, H, gpu.FormatRGBA8Unorm)
view := target.CreateView()
// ... record and submit a frame into view ...
pix, err := device.ReadTexture(queue, target, W, H) // tightly packed RGBA, W*H*4 bytes
```

`ReadTexture` and `ReadBuffer` block until the GPU is done; they are for
tests, screenshots and tools, not per-frame use. `app.Headless` is the
matching display-less host for stepping frames and injecting input.

### GPU pass timing

Where the adapter has WebGPU's `timestamp-query` feature, `RequestDevice`
asks for it (it is never required) and `Device.HasTimestamps()` says
whether the device got it. `Device.NewTimestampRing(passes, frames)`
(nil without the feature; every method of a nil ring is a no-op) then
times the passes of a frame without the frame waiting for anything:

```go
ring.Begin(enc, frame)       // passes begun on enc are timed from here
enc.PassLabel("shadow")      // ...under the label current when they begin
// ... render and compute passes ...
ring.End(enc)                // one resolve and one buffer copy, no draw, upload or submit
queue.Submit(enc.Finish())
ring.Poll(func(frame uint64, label string, ns int64) { ... }) // earlier frames' results
```

Each pass's begin and end timestamps go to a `QuerySet` through the pass
descriptor's `timestampWrites`; `End` resolves them and copies them into
one of a small ring of mappable buffers, and `Poll` asks for the map
(`Buffer.MapReadAsync`, `MapState`, `ReadMapped`, `Unmap`) and collects it
some frames later. Nothing blocks: natively the map callback fires inside
the non-blocking `Device.Tick`, in a browser the promise only sets a
state that `Poll` reads, so it is safe in a `js.FuncOf` frame callback
(`Drain`, for the end of a run, does wait and is not). A frame begun
while every buffer of the ring is still in flight is not timed
(`Stats().DroppedFrames`). The times are nanoseconds: wgpu-native's
resolve writes ticks, multiplied by `Device.TimestampPeriod()` (52.08 ns
on D3D12 here); a browser writes nanoseconds and may round them to 100
microseconds (`TimestampQuantum`). `GFX_GPU_TIMESTAMPS=off` or
`gpu.SetTimestampsEnabled(false)` leaves the feature out of new devices.
`render.PassTimer` is the labelled layer over it that `Renderer3D` and
`Post` feed, and `render/frametrace` records its results per frame.

### Statistics

The package counts what a frame hands to the driver, two atomic adds per
call: `UploadStats()` returns buffer and texture upload calls and bytes,
`CallStats()` the draws, bind-group sets, pipeline sets, scissors,
vertex-buffer sets, encoders and passes since `ResetUploadStats()`.
`UploadNanos()` times the uploads when `GFX_UPLOAD_TIMING=1` is set,
`GFX_UPLOAD_TRACE=1` logs individual slow writes, and `GFX_CALLS=1` prints
per-submit averages once a second for frame loops that have no overlay of
their own.

## The ffi package

`ffi` is the cgo replacement: it loads shared libraries and resolves
symbols without a C toolchain, so cross-compilation stays `GOOS=… go
build`. Per platform:

| Platform | Mechanism |
|----------|-----------|
| Linux, Android, macOS, FreeBSD | `ebitengine/purego` `Dlopen`/`Dlsym` |
| Windows | `syscall.LoadLibrary`/`GetProcAddress` from the standard library |
| js/wasm | a stub whose every call returns an "unsupported" error; GPU and platform access go through `syscall/js` |

```go
lib, err := ffi.Open("libwgpu_native.so", "wgpu_native.dll") // first name that opens
addr, err := lib.Sym("wgpuGetVersion")                         // or lib.MustSym
var getVersion func() uint32
lib.Bind(&getVersion, "wgpuGetVersion")                        // reflection-based, any signature
cb := ffi.Callback(func(status, handle, a, b, _, _ uintptr) uintptr { return 0 })
```

`Lib.Bind` is `purego.RegisterFunc`: it accepts integer, float, pointer
and string signatures, panics on a missing symbol (a binding error is a
programming error), and goes through `reflect.MakeFunc` — roughly 700 ns
and several allocations per call. `Callback` wraps a Go function as a C
function pointer; callbacks are never freed, so create them once.

### The fast path: Call, CallStack, CallF

`ffi.Call` is a 20-line assembly trampoline per ABI, entered through
`runtime.cgocall`. The block the trampoline reads its arguments from and
writes the result into is borrowed from package memory for the call, so
a call allocates nothing and its block is not on the Go stack (why it
may not be is the next section):

```go
func Call(fn, a1, a2, a3, a4, a5, a6 uintptr) uintptr
func CallStack(fn, a1, a2, a3, a4, a5, a6 uintptr, stack []uintptr) uintptr   // up to 8 more words
func CallF(fn, a1, a2, a3, a4, a5, a6 uintptr, floats []uint64) uintptr       // up to 8 floats in XMM0-7 / D0-7
```

`Call` takes up to six integer-sized arguments (the register set on every
64-bit ABI targeted) and returns one integer. `CallStack` adds the seventh
argument onwards — on the stack on amd64, X6/X7 then the stack on arm64 —
which is also how SysV passes a by-value struct larger than two words.
`CallF` puts floating-point arguments in the vector registers, given as
`ffi.F32(v)` / `ffi.F64(v)` words in the order the signature lists them.

| Platform | `Call`/`CallStack` | `CallF` |
|----------|--------------------|---------|
| linux, android, darwin, freebsd on amd64 / arm64 | assembly trampoline, 0 allocs | yes |
| windows | `syscall.SyscallN` (already allocation-free) | no; floats stay on `Bind` (`SetViewport` is the one case in `gpu`) |
| other | `purego.SyscallN`, one allocation per call | no |

Measured (DESIGN.md §6.1): 39 ns and 0 allocations for libc `labs` through
`Call` against 620–900 ns and 4–13 allocations through `RegisterFunc`; a
real wgpu call cost about 54 ns, of which roughly 40 ns is the Go runtime's
own stack switch and scheduler hand-off. Those figures are from before
the block left the stack (2026-12-22), which added about 20 ns to a call
on the SysV platforms and nothing on Windows; the next section has the
measurement. `ffi/call_test.go` has `BenchmarkCall` with the three
variants side by side, `ffi/call_bench_test.go` `BenchmarkCallCost` for
every platform, and `gpu/ffi_bench_test.go` times a real wgpu pair.

A pointer passed through `Call` needs nothing from its caller: `Call`,
`CallStack` and `CallF` are `go:uintptrescapes` on every platform, so
the object whose address is converted among the six word arguments is
kept alive for the call and is not on the caller's stack. The directive
does not reach the elements of `CallStack`'s `stack` and `CallF`'s
`floats`: an address put in one of those slices is a word already, and
needs `ffi.Ptr` and a `runtime.KeepAlive` (nothing in `gpu` puts one
there).

```go
strlen, _ := lib.Sym("strlen")
s := []byte("hello\x00")
n := ffi.Call(strlen, uintptr(unsafe.Pointer(&s[0])), 0, 0, 0, 0, 0) // 5
```

Struct-by-value arguments differ per architecture: amd64 copies the struct
onto the stack as `CallStack` words, arm64 passes a pointer to it in the
next integer register, Win64 passes any struct larger than 8 bytes by
pointer. `gpu` handles the three wgpu request functions that take a
40-byte callback-info struct per arch (`gpu/wgpu_abi_*.go`).

### Stacks, callbacks and what a call may be given

Go moves goroutine stacks: it copies one to a larger block when it runs
out and to a smaller one when most of it is unused. Native code knows
nothing of that, so an address into a goroutine's stack that native code
still holds after the stack has moved points into memory the runtime
has freed and may already have given to another goroutine. This section
is what was established about when that can happen during a call made
through `ffi` (read in the Go 1.27.4 runtime source and in wgpu-native
v29.0.0.0 over wgpu-core 29.0.1; the experiments ran on Go 1.27.4 on
Windows and 1.27.3 on Linux), and the rule `ffi` and `gpu` follow
because of it.

**When a stack moves, seen from a native call.** A stack moves in the
prologue of a Go function: `newstack` (`stack.go`) runs there when the
function needs more than is left, and copies the stack to a larger one;
it also runs there when a preemption was requested, and then takes up a
shrink a collection left pending (`gp.preemptShrink`). A collection
shrinks a goroutine it scans while that goroutine is parked or stopped
at such a point and less than a quarter of its stack is in use
(`scanstack`, `mgcmark.go`, to `shrinkstack`, which halves it). A word
that was made from a stack address (a `uintptr`) is not corrected by
either; the runtime says so of its own code (`shrinkstack`: pointers
into the stack disguised as uintptrs, on code paths that should all be
`nosplit`). For a call made through `ffi` that gives three intervals:

1. *From making the word to entering the native code: it can move.*
   `Call` is an ordinary Go function with a prologue (the directive that
   makes its arguments escape also forbids inlining it), and on the
   platforms with a trampoline `borrowBlock` under it is another. If the
   stack runs out there, or a preemption with a shrink pending is taken
   there, whatever was converted in the caller's frame before the call
   has moved and the word has not. No callback is involved. (Calling
   `syscall.SyscallN` or `runtime.cgocall` directly with the conversion
   in the argument list has no such prologue: both are `nosplit`. That
   is what `Call` was while it could be inlined, and why this interval
   only became real when it could not.)
2. *While the goroutine is in the native code itself: it cannot.* `Call`
   enters through `runtime.cgocall` (`cgocall.go`), which calls
   `entersyscall`; from then on `gp.syscallsp` is set. `copystack`
   (`stack.go`) throws "stack growth not allowed in system call" on such
   a goroutine, and `isShrinkStackSafe` (`stack.go`) returns false for
   it ("we can't copy the stack if we're in a syscall"), so a collection
   that scans it does not shrink it; it sets `gp.preemptShrink` instead.
   The same holds on Windows, where `syscall.SyscallN` reaches `cgocall`
   through `syscall_syscalln` (`syscall_windows.go`).
3. *While a Go callback runs inside the call: as freely as anywhere
   else.* The native side calls a function made by `ffi.Callback`; the
   runtime enters `cgocallbackg` (`cgocall.go`) on the goroutine that
   made the call, which calls `exitsyscall` (`proc.go`: `gp.syscallsp =
   0`, `gp.throwsplit = false`) and then `cgocallbackg1`, the callback
   and everything it calls, as ordinary Go code on that goroutine's
   stack. Until `reentersyscall` on the way back every prologue is a
   place the stack can grow or take a pending shrink; `cgocallbackg1`
   is not `nosplit`, so its own prologue can be the first, before any
   of the callback's code has run.

Then:

- Room left on the stack before the call is no protection, and
  growing the stack in advance makes a shrink more likely, not less.
  Nothing short of the process-wide `GODEBUG=gcshrinkstackoff=1` stops
  a shrink from user code.
- Being sure the native function has finished with some memory before
  it can call back is no protection either, because of the first
  interval: the word can be stale before the function starts.
- Real cgo has the same exposure and answers it in two ways the
  generated code shows: a Go pointer passed to C is made to escape
  (`if _Cgo_always_false { _Cgo_use(p) }`; `runtime.cgoUse`, `cgo.go`),
  and the C wrapper finds its argument frame again after the call from
  the top of the stack (`_cgo_topofstack`, `asm_amd64.s` and
  `asm_arm64.s`: `copystack` keeps every frame at the same distance
  from `stack.hi`). The Windows runtime keeps its own call block in the
  thread's structure for the same reason (`syscall_syscalln`: "stored
  in m instead of in the stack because the stack can move during fn if
  it calls back into Go"). purego's own `SyscallN` takes its block from
  a `sync.Pool` and is `go:uintptrescapes`.

*Experiments* (kept as tests in `ffi/callback_stack_test.go` and
`ffi/escape_test.go`; libc `bsearch`, `msvcrt.dll`'s on Windows, with a
comparator through `ffi.Callback`, each call on a new goroutine). With
the block on the stack, as it was until 2026-12-22, linux/amd64 lost the
result (`Call` returned 0) with an empty comparator, with one that
recurses 4000 frames, with one that calls `runtime.GC()` on a stack
grown beforehand (the shrink: the stack was seen to move), and in 516 of
1200 calls with a collector running alongside. On Windows the result
always arrived, the stack moved as often (451 of 1200), and an array the
caller had as a local came back from `bsearch` as an address in the old
stack. Both pass now on both platforms. The first interval was shown by
a review of the first version of this fix, which had left upload bytes
where the caller had them on the grounds that wgpu copies them before
anything calls back: `memcpy`, which calls nothing back, given a word
made from a local at each of 4096 depths of a small recursion on a new
goroutine, read the stack the goroutine had left in 17 of them on
Windows and 68 on Linux. That exception is gone, and the experiment is
kept with the plain conversion in `Call`'s argument list (`ffi`'s
`TestCallArgumentIsReadWhereTheCallerHasItAtEveryDepth`).

*Not established.* arm64 (Android, macOS) was built and vetted, not run:
the trampoline is unchanged and the Go file is shared with amd64, but
nothing here was observed on it. Asynchronous preemption inside a
callback was not exercised separately; by the source it does not shrink
a stack by itself (`isShrinkStackSafe` refuses a goroutine stopped at an
asynchronous safe point). Whether a driver calls wgpu's callbacks from a
thread of its own was not seen and does not matter to the rule below (a
callback on a foreign thread runs on a goroutine of that thread, and
moves no caller's stack).

**What wgpu-native can run back into Go, and what it touches afterwards.**
Read from wgpu-native's `lib.rs` and `logging.rs` and wgpu-core's
`device`, `queue` and `resource` sources. "Reads the descriptor again"
means the caller's own struct, after the callback has returned.

| Go callback | fires inside | what the native side still reads or writes after it |
|---|---|---|
| request adapter, request device (`requestCallback`) | `wgpuInstanceRequestAdapter`, `wgpuAdapterRequestDevice`, at the end | nothing of the caller's; a future id is returned (the result) |
| buffer map (`mapCallback`, `asyncMapCB`, `bufferMapCallback`) | `wgpuDevicePoll`, `wgpuInstanceProcessEvents`, `wgpuQueueSubmit`; `wgpuSurfaceConfigure`; `wgpuBufferUnmap` and, through it, `wgpuBufferDestroy` and the last `wgpuBufferRelease` (a pending map is aborted); `wgpuBufferMapAsync` when it fails at once; the queue's drop (`wgpuQueueRelease`, `wgpuDeviceRelease`) | the result of the call; **`wgpuSurfaceConfigure` reads `usage`, `format`, `width` and `height` from the caller's configuration again** |
| uncaptured error (`errorCallback`) | the tail of every entry point that validates: all `wgpuDeviceCreate*`, the command encoder's `Begin*`, `Copy*`, `ResolveQuerySet` and `Finish`, the pass encoders' `Set*`, `Draw*`, `Dispatch*` and `End`, `wgpuQueueWriteBuffer`, `wgpuQueueWriteTexture`, `wgpuBufferMapAsync`, `wgpuBufferUnmap`, `wgpuTextureCreateView`, `wgpu*PipelineGetBindGroupLayout` | the result (the new handle); **`wgpuDeviceCreateBuffer`, `wgpuDeviceCreateTexture` and `wgpuDeviceCreateQuerySet` read fields of the caller's descriptor again** (usage and size; usage, dimension, size, format, mip and sample counts; type and count) |
| log (`GFX_WGPU_LOG` only) | anywhere in any call, including before the callee has finished reading its arguments and before it writes an output parameter | everything the call was given: descriptors, the blocks they point to, output parameters, upload payloads |
| device lost | never: gfx does not register it | |

`wgpuDevicePoll`, `wgpuQueueSubmit`, `wgpuInstanceProcessEvents`,
`wgpuSurfaceGetCurrentTexture` and `wgpuSurfaceConfigure` do not report
through the error callback (wgpu-native panics on an error there); what
runs inside them is the map callbacks. Output parameters
(`wgpuSurfaceGetCurrentTexture`, `wgpuSurfaceGetCapabilities`,
`wgpuAdapterGetLimits`, `wgpuAdapterGetInfo`) are written at the end of
the call, with only a log callback possibly before. On top of all of
these, on the SysV platforms, sits the trampoline's own write of the
result, after every call.

The window layer has callbacks too: on Windows the window procedure and
the monitor enumeration (`app`), which run inside `PeekMessageW`,
`DispatchMessageW`, `CreateWindowExW` and the like. `app` reaches those
through `Lib.Bind` function values with typed pointer parameters, whose
arguments escape (an indirect call), and through `LazyProc.Call`, which
is `go:uintptrescapes`; so the message struct `PeekMessageW` fills in
after it has run the window procedure is on the heap. A pointer
converted for a `uintptr` parameter of a bound function gets neither
the escape nor the keep-alive, and between that conversion and the
native code lies purego's reflection path: the X11 layer's
`xChangeProperty` calls are written so (TODO.md; they register no Go
callback, but the first interval above needs none). `app` and `audio`
were read for this, not converted or put under a test as `gpu` is.

**The rule: nothing native code reads or writes is on a goroutine's
stack.** It holds by construction in four places:

- *The call's own block* (SysV): borrowed from a fixed array in
  `ffi`'s data (`ffi/call_sysv.go`: 16 groups of 4 blocks, one bit of
  an atomic mask each, the group picked from the caller's stack
  address so one goroutine keeps reusing a warm block and concurrent
  callers mostly use different cache lines; a nested call takes the
  next block; with all 64 lent, the call allocates one). On Windows the
  runtime's block is already off the stack.
- *Top-level pointer arguments*: `Call`, `CallStack` and `CallF` are
  `go:uintptrescapes` on every platform, so the compiler puts on the
  heap any object whose address is converted among their six word
  arguments, which is where the generated stubs convert their pointer
  parameters. This costs nothing at run time; it costs an allocation
  where the object would have been a local. (It does not cover an
  address inside `CallStack`'s or `CallF`'s slice; see above.)
- *Addresses stored inside a block* (the array a descriptor points to,
  a chained struct): written with `ffi.Ptr(unsafe.Pointer(&x))`, which
  makes `x` escape the way cgo's generated code does. `gpu` has no
  other conversion: `TestNativePointersGoThroughFFI` parses the
  package's sources, for every platform, and fails on a pointer turned
  into a `uintptr` anywhere but in an `ffi` call's arguments or through
  `ffi.Ptr`. It sees spelling, in every function body and literal (a
  conversion of `unsafe.Pointer(...)`, `unsafe.Add(...)`, or a name
  declared or assigned as one), not types or data flow; its comment
  lists what it misses (a pointer through a field or a call result, a
  punned word, a missing `KeepAlive`).
- *Paths that may not allocate* keep their blocks where they already
  are off the stack: in a long-lived object (`Surface` holds the struct
  `wgpuSurfaceGetCurrentTexture` fills in; a `Buffer` the callback info
  of its asynchronous map) or borrowed from an `ffi.Pool`, a fixed
  array of 16 values with a heap fallback (the render pass descriptor
  with its attachments, the compute pass descriptor, the command
  buffers of a submit, the three blocks of a texture write, the bytes
  of a `WriteBlock`). Every loan is returned with a `defer`, so a panic
  that unwinds through the call (out of a callback, or a nil view) does
  not leave it lent; `Call`'s own block likewise. A warm frame
  therefore allocates what it did: `render/allocs_test.go`'s budgets
  are unchanged and hold on Windows and on Linux.

There is no exception. Upload bytes are passed to wgpu where they are,
through the stubs like any other pointer, so they escape: a caller that
builds a block in a local and gives it to `WriteBuffer` gets it on the
heap, one allocation a write. The per-frame writers of such blocks
(`render`'s uniform and parameter writes) use `Queue.WriteBlock`, which
copies up to 1024 bytes into a borrowed block and hands wgpu that; the
caller's bytes are only ever read by Go.

What the rule does not reach: memory the native side keeps after the
call has returned (wgpu keeps none of a descriptor); and a setup call
now allocates its descriptor (one or two small objects per created
resource, pipeline or bind group; none in a warm frame), as does a
`WriteBuffer` or texture write of bytes that were a local. There is no
check at run time that a word handed to `Call` is not an address in the
caller's stack: that needs the goroutine's stack bounds, which only the
runtime has. The compiler (for arguments) and the source test (for
everything else in `gpu`) stand in for it.

**What a call costs now** (`BenchmarkCallCost`, libc/msvcrt `labs`, 0
allocations before and after, 2026-12-22, one 16-thread laptop):

| | before | after |
|---|---|---|
| linux/amd64 (WSL2), one core | 31.5 ns | 51.5 ns |
| linux/amd64, 16 goroutines at once, per call | 5.5 ns | 10.1 ns |
| windows/amd64 | 107 ns | 96 ns (no change beyond noise) |
| windows/amd64, 16 goroutines at once, per call | 7.9 ns | 8.8 ns |

The 20 ns on Linux is the two atomic operations that lend and return
the block; returning it with a `defer` (so a panic through the call
gives it back) costs about 3 ns more, measured the next day (39.7 ns
before any of this, 61.3 ns without the `defer`, 64.4 ns with it, in
one session). The way to have the block for nothing is cgo's: leave it on
the stack and have the trampoline find it again after the call from the
top of the stack, which means calling the runtime's `_cgo_topofstack`
from both trampolines; it was not done because it ties the assembly to
a runtime symbol and the arm64 half could not be run here.
`ffi.Callback` is still `purego.NewCallback` off Windows, three
allocations a callback (`render`'s `callbackAllocs`).

### ffigen

Hand-written code never spells `ffi.Call` out. `ffi/cmd/ffigen` reads a
package, finds every `lib.Bind(&name, "symbol")` whose variable is declared
as a func type, and for each signature it can express — up to six
integer-sized arguments, at most one integer-sized, pointer or bool
result — emits a Go function of the same name over `ffi.Call`. The
variable and the `Bind` line are removed from the hand-written files and a
generated `bindGenerated(lib)` resolves the addresses with `MustSym`.
Signatures it cannot express (floats, by-value structs, more than six
arguments, multiple results, a name declared in more than one build-tagged
file) are reported and left on `Bind`.

`gpu/wgpu_native.go` carries the directive:

```go
//go:generate go run ../ffi/cmd/ffigen -dir .
```

The workflow for a new wgpu symbol is: declare the func variable, bind it
with `lib.Bind` as usual, run `go generate` in `gpu`, and the binding moves
into `gpu/zffi_gen.go`. A rerun merges: stubs from the previous run are
recovered from the generated file, so the hand-written files never declare
them again. Flags: `-dir`, `-out` (default `zffi_gen.go`), `-tag` (build
constraint of the generated file, default `!js`) and `-dry`.

## The ecs package

`ecs` is the component store whose arrays the GPU can read. DESIGN.md §4
describes archetype tables; what is built is a **sparse set** — one
`Component[T]` pool per component type, a dense contiguous slice plus an
entity-to-row index, swap-remove on delete — which already gives the GPU
contract its property (each component is one dense slice bindable as a
storage buffer). Archetype grouping is a locality optimisation for
multi-component iteration that can replace the internals later without
changing this API. Systems and the parallel scheduler from the design do
not exist yet.

```go
type Entity struct{ ID, Gen uint32 }   // a handle, never a pointer; the zero Entity is invalid

world := ecs.NewWorld()
e := world.Spawn()
world.Alive(e)     // generation-checked
world.Despawn(e)   // removes e from every component; stale handles become invalid
```

`Component[T]` is created against a world and holds values per entity:

| Method | Meaning |
|--------|---------|
| `NewComponent[T](w)` | register the pool |
| `Add(e, v)` | set e's value (creates or overwrites) |
| `Get(e) *T` | pointer into the column, valid until the next Add/Remove (rows move) |
| `Has(e)`, `Remove(e)`, `Len()` | |
| `Column() []T` | the dense column: the fast path for systems and what the GPU binds |
| `EntityAt(i)` | which entity owns row i |
| `Each(fn func(Entity, *T))` | column-order iteration |
| `ecs.Each2(ca, cb, fn)` | entities holding both components, walking the smaller column |
| `MarkDirty()`, `MarkDirtyRow(i)` | flag rows mutated through `Column`/`Get` for re-upload |

Dirty tracking is one merged row range per component; `Add` and
swap-removes mark it automatically.

### GPU-shared columns

`GPUColumn[T]` mirrors a component column into a storage buffer. `T` must
be POD with a WGSL-compatible layout — the codegen below enforces it.

```go
col := ecs.NewGPUColumn(device, parts, 0)  // usage = Storage|CopyDst|extra (pass gpu.BufferCopySrc to read back)
col.Sync(queue)                            // uploads the dirty range; grows (and re-uploads fully) when the column outgrew the buffer
col.Buffer()                               // *gpu.Buffer, valid after the first Sync
col.Stride()                               // sizeof(T)
col.Rows()                                 // rows the GPU currently holds
col.LastUpload()                           // (offset, bytes) of the last Sync, for tests and profiling
col.Release()
```

`Sync` reports whether an upload happened and uploads through
`queue.WriteBuffer`; the design's persistently mapped staging memory and
double-buffered readback are not built.

### gfx gen: WGSL structs from Go types

A GPU-shared component embeds the zero-sized marker `ecs.GPUShared`, and
`script/cmd/gfx` generates its WGSL declaration:

```go
//go:generate go run github.com/sushvibez/gfx/script/cmd/gfx gen

type Particle struct {
    ecs.GPUShared
    Pos core.Vec2
    Vel core.Vec2
}
```

`go generate` writes `gfx_gen.go` next to it:

```go
const ParticleWGSL = `struct Particle {
    pos : vec2f,
    vel : vec2f,
}`

const (
    _ = uint(unsafe.Offsetof(Particle{}.Pos) - 0)
    _ = uint(0 - unsafe.Offsetof(Particle{}.Pos))
    _ = uint(unsafe.Offsetof(Particle{}.Vel) - 8)
    _ = uint(8 - unsafe.Offsetof(Particle{}.Vel))
    _ = uint(unsafe.Sizeof(Particle{}) - 16)
    _ = uint(16 - unsafe.Sizeof(Particle{}))
)
```

The constants go negative — a compile error — if the Go layout ever drifts
from the WGSL layout, and the shader source is built by concatenation
(`ParticleWGSL + "..."`), so there is one declaration. The generator
itself computes both layouts and refuses a struct whose Go packing and WGSL
alignment disagree, with the fix in the message (insert N bytes of
explicit padding, e.g. `_ [2]float32`, before the field, or trailing
padding when the stride rounds up).

| Go field type | WGSL | size | WGSL align |
|---------------|------|------|------------|
| `float32`, `int32`, `uint32` | `f32`, `i32`, `u32` | 4 | 4 |
| `core.Vec2` | `vec2f` | 8 | 8 |
| `core.Vec4` | `vec4f` | 16 | 16 |
| `core.Mat4` | `mat4x4f` | 64 | 16 |

`core.Vec3` is rejected outright (WGSL aligns `vec3` to 16 bytes, Go packs
it to 12 — use a `Vec4` or a `Vec2` plus a `float32`), as are arrays,
pointers, nested structs and embedded fields other than the marker. Field
names are lower-camel-cased for WGSL. All marked types in one package land
in one `gfx_gen.go`; marked types spread across packages in one directory
are an error. Tests for the generator live in `script/gen`.

### One million particles

`examples/particles` is the ECS and compute path end to end: particles are
seeded through the ECS, the column uploads once, a compute shader
integrates them on the GPU every frame, and a render pipeline draws
instanced quads from the same storage buffer. The CPU touches no particle
data after the first `Sync`.

```go
world := ecs.NewWorld()
parts := ecs.NewComponent[Particle](world)
for range n {
    e := world.Spawn()
    parts.Add(e, Particle{Pos: core.V2(rng.Float32()*float32(w), rng.Float32()*float32(h)),
        Vel: core.V2((rng.Float32()-0.5)*60, (rng.Float32()-0.5)*60)})
}
col := ecs.NewGPUColumn(device, parts, 0)
defer col.Release()
col.Sync(queue)

cm, _ := device.CreateShaderModuleWGSL("particles-step", computeWGSL) // ParticleWGSL + the kernel
step, _ := device.CreateComputePipeline(cm, "step")
stepBind := device.CreateBindGroup(step.BindGroupLayout(0),
    gpu.BindGroupEntry{Binding: 0, Buffer: col.Buffer()},
    gpu.BindGroupEntry{Binding: 1, Buffer: pbuf})

// per frame
enc := device.CreateCommandEncoder()
cp := enc.BeginComputePass()
cp.SetPipeline(step)
cp.SetBindGroup(0, stepBind)
cp.Dispatch(gx, gy, 1)        // 2D grid: a dimension maxes out at 65535 workgroups
cp.End()
rp := enc.BeginRenderPass(view, gpu.Color{R: 0.02, G: 0.02, B: 0.04, A: 1})
rp.SetPipeline(draw)
rp.SetBindGroup(0, drawBind)
rp.Draw(6, n, 0, 0)           // six vertices per quad, one instance per particle
rp.End()
queue.Submit(enc.Finish())
```

The WGSL side declares `var<storage, read_write> parts : array<Particle>`
with the generated struct and reads `parts[instance_index]` in the vertex
shader. Run it with `go run ./particles` (`-n 2000000 -frames 600` for a
timed run); the mouse attracts, holding the button repels.

## The mem package

`mem` is a documentation-only stub. DESIGN.md §7 specifies chunked arenas
with `Frame`/`Scene`/`App` lifetimes, `mem.AllocSlice[T]`, typed pools and
generation-checked `mem.Handle[T]`; none of it is implemented, and the
0-allocs-per-op CI contract is not set up. What is real is the discipline
the design rests on: POD-only columns in `ecs`, `{index, generation}`
handles instead of pointers (`ecs.Entity`, `physics/p3.BodyID`), value
types in APIs, and explicit `Release` for GPU resources.
