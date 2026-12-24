# Graphics Framework — Design

A Go framework for 2D user interfaces (QML as the reference) and 3D (Godot as the
reference), rendered through WebGPU, targeting **Windows, Linux, Web and Android**
with no C toolchain required to build.

Status (2026-07-03): living design document, no longer a draft — phases 0–3 of
the roadmap (§12) are implemented and verified by `scripts/check.sh` (gofmt,
build+vet for linux/windows/js, the layering test, all tests, headless
screenshot smoke; since 2026-12-23 also by bucket, `scripts/check.sh smoke`
and `scripts/check.sh regression`, the second without the tests marked
long: docs/headless-and-ci.md),
and the QML interlude (`script/gml`) is delivered well beyond its original
scope. Sections below carry *Status* notes where the implementation deviates
from or hasn't reached the design. The notable gaps: the `mem` module is still
a doc-only stub (§7), `PropertyRef` isn't built (§3), ECS storage is sparse-set
rather than archetypes and has no system scheduler (§4), scene has no typed
nodes/lifecycle/Tasks yet (§4.1, §6.3), the null-GPU headless variant is
missing (§8.1), Wayland and multi-window-beyond-X11 are missing (§8), and XGo
hasn't started (§6.2, Phase 4).

---

## 1. Vision & goals

- One framework, two profiles: an app profile (declarative 2D UI, low idle cost)
  and a game profile (frame loop, ECS, 3D). Both share the same core, gpu and
  platform layers, so a game can embed real UI and an app can embed a 3D viewport.
- `go build` is the whole build. No cgo, no NDK toolchain wrangling beyond
  packaging, no shader toolchain at runtime.
- WebGPU is the only graphics API we target. It is already a portable HAL
  (D3D12/Vulkan/Metal underneath natively, native WebGPU in browsers), so we do
  not build another abstraction beneath it.
- Predictable performance: the GC must be a non-issue in the frame loop by
  construction (see §7), not by tuning after the fact.
- **Web is a first-class citizen.** Like QML/Qt-for-WebAssembly and Godot web
  exports: every phase ships and is demoed as a wasm build alongside native —
  web parity is part of each phase's exit criterion, never a port done later.

Wishlist (not targeted yet, but kept cheap by the architecture): macOS/iOS —
wgpu-native's Metal backend already covers rendering there, so only the `app`
layer (window/input via purego + objc_msgSend, as Ebitengine proves) is extra
work.

Non-goals (for now): AAA-class rendering, a visual editor before the runtime
is solid.

## 2. Architecture & module map

Layered, strictly downward dependencies:

```
                ┌──────────── examples ────────────┐
   script (XGo / DSL / codegen)                    │
   ui (widgets, layout)      scene (node tree)     │
        └──────────┬──────────────┘                │
                render (render graph, 2D/3D)       │
        ecs ───────┤                               │
                  gpu (WebGPU)                     │
        app (window, input, lifecycle)             │
                  ffi (purego/syscall)             │
        core (math, properties, signals, loop)     │
        mem (arenas, pools, handles)               │
```

| Module   | Responsibility                                            |
|----------|-----------------------------------------------------------|
| `core`   | math, Property/Signal system, event loop                  |
| `mem`    | arenas, pools, generation handles                         |
| `ffi`    | shared-library loading without cgo                        |
| `gpu`    | WebGPU: wgpu-native (native) / browser (web)              |
| `app`    | windowing, input, lifecycle per platform                  |
| `ecs`    | archetype ECS with GPU-sharable component pools           |
| `scene`  | typed node tree (authoring layer) backed by ecs           |
| `render` | render graph, 2D batcher, 3D renderer                     |
| `ui`     | QML-like widget/layout/styling toolkit                    |
| `script` | XGo integration, codegen tool, future DSL                 |

One Go module (`github.com/sushvibez/gfx`) with one package directory per
layer; `examples/` is a second module so the framework carries no demo-only
dependencies. Dependency direction is enforced by `internal/layering`, a
test that fails on any import of an equal or higher layer. *(Until
2026-10-31 each layer was its own module in a `go.work` workspace and the
module graph was the fence.)*

*Status (2026-12-11):* the diagram and the table are the original plan;
the ranks in `internal/layering` are what holds. Four layers have joined
that neither shows, and none of them has a section below:

- `md` (above `ui`, below `script`): the Markdown parser, layout and ui
  element.
- `content` (beside `gpu`, importing only `core`): content IDs in `.meta`
  sidecars, cook manifests with dependency hashes, the image, glTF, data
  and blob cookers (a cooker that needs `render`'s types is `render`'s:
  `LODCooker`, `EmitterCooker`), packs and packages; `content/stream` loads by ID
  through bounded read, decode and upload stages. `script/cmd/cook` and
  `script/cmd/package` are its tools.
- `physics` (beside `app`, importing only `core`): `physics/p3` is 3D
  (queries, a character controller, rigid bodies of spheres and boxes, a
  ball joint), `physics/p2` 2D (circles, axis-aligned boxes and slopes;
  queries, a character controller, areas, dynamic bodies that do not
  rotate, distance joints), `physics/nav` a navigation mesh baked from
  level boxes with A* and funnel paths. [physics/PLAN.md](physics/PLAN.md)
  is its plan and status.
- `audio` (beside `app`, over `ffi`): a software mixer running ahead of
  the device (voices, buses with ducking, a master limiter, volume and
  pan from a listener, streamed WAV/Ogg Vorbis/MP3) over WASAPI (waveOut
  as the fallback), ALSA, AAudio and Web Audio; the package comment of
  `audio/audio.go` is its design text.

`scene` has also grown `scene/scenefile` (§4.1), `scene/scene2d` (the 2D
gameplay tree and camera) and `scene/replicate` (a prototype of
authoritative multiplayer).

## 3. Properties & signals — QML's machinery in Go

Qt implements properties/signals with moc, a meta-object compiler, because C++
has no reflection. Go doesn't need a moc: **generics + a tiny amount of runtime
bookkeeping** give us typed properties, typed signals, and automatic dependency
tracking (the same trick as QML bindings, Solid.js or MobX).

```go
// core
type Property[T comparable] struct { ... }

func (p *Property[T]) Get() T      // records a dependency if a binding is evaluating
func (p *Property[T]) Set(v T)     // no-op if equal; else marks dependents dirty + emits Changed
func (p *Property[T]) Changed() *Signal[T]

// width: height * 2   — re-evaluated automatically when Height changes
core.Bind(&rect.Width, func() float32 { return rect.Height.Get() * 2 })

type Signal[T any] struct { ... }
func (s *Signal[T]) Connect(fn func(T)) Connection   // slot = any func/method value
func (s *Signal[T]) Emit(v T)
```

Decisions:

- **Automatic dependency tracking.** While a binding closure runs, every
  `Property.Get` it touches registers itself as a dependency. No codegen, no
  reflection, no string names. Dependencies are re-captured on every evaluation,
  so conditional bindings (`if a.Get() { return b.Get() } ...`) track correctly.
- **Lazy, batched re-evaluation.** `Set` only marks dependents dirty; bindings
  re-evaluate once per frame in topological order before layout/paint. This
  avoids the diamond-glitch problem and redundant recomputation that eager
  propagation has.
- **Single-owner threading model**, like Qt: all properties/UI objects belong to
  the goroutine running the event loop, so `Get`/`Set` take no locks. Other
  goroutines communicate via `loop.Post(func)` — the equivalent of Qt's queued
  connections — and `Signal.EmitAsync` sugar on top of it.
- **No virtual dispatch tax**: `Property[T]` is a plain struct embedded in
  widgets; memory layout stays flat and pool-friendly.

Cost to watch: each live binding is a closure plus a dependency list. Fine for
UI-scale object counts (thousands); the ECS (§4), not the property system, is
the tool for entity-scale data (millions).

Two storage tiers share one property API:

- **Owning properties** (`Property[T]`): the value lives inside the struct.
  Used by `ui` widgets and anything not GPU-shared.
- **Column-backed properties** (`PropertyRef[T]`): the value lives in an ECS
  component column (§4); the node exposes a view with the same
  `Get`/`Set`/`Bind`/`Changed` surface. `Set` writes into the column row and
  marks the GPU dirty range. Bindings and signals work identically, so QML-style
  binding works on 3D scene nodes too — but bulk data stays contiguous and
  GPU-sharable.

*Status (2026-07-03):* the owning tier is implemented in `core` (35 tests):
automatic dependency tracking with per-evaluation recapture, lazy once-per-frame
flush (pull-based dependency order rather than a literal topological sort, which
still evaluates diamonds exactly once), binding-loop detection with QML-style
keep-previous-value, `Set`-breaks-binding semantics, and a process-wide
`Revision()` change counter that lets consumers skip idle frames. `Bind` is a
method on the property rather than the free function sketched above, and
`EmitAsync` sugar doesn't exist — use `Loop.Post`. `core` also grew a
tween/spring animation engine (`core/anim.go`) that §10's Behavior support and
the gml animation types build on. **`PropertyRef` is not built yet** — scene
nodes don't expose property views so far.

## 4. ECS — arrays of structs the GPU can read

Goal stated up front: component storage that can be bound directly as a WebGPU
storage buffer and processed by compute shaders using stride/offset, with the
CPU and GPU agreeing on layout.

- **Archetype storage.** Entities with the same component set live in the same
  table; each component is a contiguous typed slice (column). Iteration is
  linear memory. Entity = `{index uint32, generation uint32}` handle — never a
  pointer (GC-friendly, GPU-friendly, trivially serializable).
- **AoS vs SoA, per component.** A component struct stored in a column is
  AoS *within itself* (stride = sizeof(struct), field ops use offset+stride —
  exactly the access pattern you described). Hot fields that compute shaders
  hammer independently can be split into their own single-field components,
  which is SoA. The framework doesn't force either; splitting a component is a
  data-modeling decision.
- **GPU-shared pools.** A component type can be declared GPU-shared:
  - its Go struct must be POD (no pointers, no slices) and match WGSL
    std430-compatible layout — a codegen tool (§6) emits the WGSL struct and
    Go-side `unsafe.Sizeof/Offsetof` static assertions so drift is a compile
    error (the classic trap: `vec3` aligns to 16 bytes in WGSL);
  - the pool allocates from persistently-mapped staging memory with dirty-range
    tracking, so a frame uploads only the spans that changed;
  - readback (GPU→CPU) is explicit and double-buffered to avoid stalls.
- **Systems** are plain functions over typed queries. Each system declares its
  read/write component sets; the scheduler runs non-conflicting systems in
  parallel across worker goroutines, and falls back to serial on js/wasm
  (no threads there, §8).

Reference points: Bevy (archetypes, system scheduling), Flecs (queries),
our addition is the GPU-shared pool contract.

*Status (2026-07-03):* the GPU-shared pool contract is real and test-proven
(91.7% coverage): `Entity{ID, Gen}` handles with generation validation,
contiguous POD columns, `GPUColumn[T]` syncing dirty data to a storage buffer,
and `gfx gen` emitting WGSL structs + layout assertions (§6.2). Deviations:
storage is **sparse-set** (one pool per component type, dense slice +
swap-remove, `Each`/`Each2` queries), not archetype tables — the internals can
be swapped later without changing the API; dirty tracking merges to a single
span per frame and uploads via `queue.WriteBuffer` (no persistently-mapped
staging, no double-buffered readback); **systems and the parallel scheduler
don't exist yet**.

*Status (2026-11-16):* three contracts of the pool are now written down where
they are used and tested (`ecs/contract_test.go`). **Dirty ranges belong to
the mirror, not the component**: each `GPUColumn` keeps its own merged span, so
any number of mirrors of one component each upload every change once (a single
shared span was cleared by the first mirror to sync; the second never saw the
change). **Capacity**: a `GPUColumn`'s buffer is exactly the column the first
time, then at least doubles when outgrown (up to the device's buffer and
storage-binding limits) and is replaced by one twice the column after `GPUColumnKeepSyncs` (120)
syncs under a quarter full, so `Rows()` and not `Buffer().Size()` or WGSL
`arrayLength` is the live count, and `Generation()` says when the buffer
changed and bind groups over it must be rebuilt. **Iteration**: `Component.Each`
states what a callback may do (write through the pointer; add, with new rows
left for the next pass; remove or despawn, which no longer runs off the
shrunken column but skips the row swapped into the current or an earlier
slot); a world and its components belong to one goroutine. `GPUColumn.Release`
is repeatable, safe before the first sync, and a released column may be synced
again.

### 4.1 The node tree on top — decided

**Decision: the node tree is the public API; ECS columns are its storage.**
Users never deal with entities/archetypes directly — those are the
implementation. The two requirements this must satisfy, and how:

1. *Get/set on an individual object.* A node value is a thin handle
   `{id, generation}`. `node.Position().Set(v)` resolves the handle through the
   indirection table to `(table, row)` and writes `Transform` column\[row\],
   marking the row's span dirty. O(1), no tree walk, no allocation. The handle
   stays valid when rows move (archetype change, compaction) because only the
   indirection table updates — same trick as Godot's RID and our `mem.Handle`.
2. *Pass the struct array to GPU for render and compute passes.* A column is
   already `[]Transform` — one contiguous POD slice per table. Render/compute
   passes bind it as a storage buffer directly; per-frame work is just
   uploading dirty ranges. Instanced draws read instance data straight from
   the column; a compute pass (culling, particles, skinning) reads/writes the
   same buffer with stride/offset.

What the tree itself stores is only *structure*: parent/children, name, order
— in its own columns (parent index, depth). Parent→child transform propagation
is a per-frame topological pass over dirty subtrees (Godot 4 does the same),
not a recursive tree walk. Group-by-archetype means siblings of the same type
are adjacent in memory regardless of where they sit in the tree — tree shape
costs nothing at iteration/render time.

*Status (2026-07-03):* the minimal version that Phase 3 needed exists
(`scene.Tree`, 92.7% coverage): `Node = ecs.Entity` handles, Transform +
parent/depth columns, per-frame world-matrix propagation. The propagation pass
rescans the full column per depth level rather than walking dirty subtrees, and
typed node kinds, names/child order, lifecycle callbacks, and signals are still
missing (Phase 4 scope along with the §6.3 Task API).

*Status (2026-12-11):* `Tree.Update` is one pass over the rows in depth
order (the order rebuilt each call by a counting sort, linear in the node
count; since 2026-11-15). It still recomputes every node, not dirty
subtrees only. `scene/scenefile` is the saved form of a scene: a versioned
JSON document (older versions migrated on `Decode`) of nodes with stable
IDs (`content.ID`), names, parents by ID, local transforms and typed
components (`mesh`, `light`, `collider`, or one an application registers),
with instances of other scenes and per-node overrides; `Doc.Instantiate`
loads one into a `scene.Tree`, and `Live` adds and removes documents with
`Create`/`Ready`/`Destroy` hooks. `examples/sceneeditor` is its one user:
nothing in the framework yet draws a `mesh` component or makes a body of
a `collider`. (Since 2026-12-24 the editor registers an `emitter`
component of its own, a node that runs an emitter file: §9's status
note.) The tree's own nodes are still untyped, unnamed and without
signals.

## 5. GPU layer — WebGPU and nothing else

- **Native**: [wgpu-native] (the C API of Rust wgpu, the same implementation
  Firefox ships) as a prebuilt shared library per platform, loaded via `ffi`
  (§6). Bindings are generated from `webgpu.h`. Windows→D3D12/Vulkan,
  Linux→Vulkan, Android→Vulkan.
- **Web**: the browser's WebGPU through `syscall/js`. Every JS call has boundary
  cost, so the Go-side API is designed for *recording then submitting*: command
  encoding batches into as few JS crossings as possible.
- **WGSL is the only shader language.** One source of truth; a build-time
  reflection step parses WGSL and generates Go bind-group-layout code, so
  pipeline layout mismatches are compile errors, not validation errors at
  runtime.
- The `gpu` package stays a faithful, thin, Go-idiomatic mirror of WebGPU
  (descriptors as structs, errors as errors, resources with explicit `Release`).
  Convenience belongs in `render`, not here.

*Status (2026-07-03):* both backends are real — native (currently pinned to the
wgpu-native **v29.x** ABI, upgraded from the original v0.19.4.1 pin) covers
render + compute pipelines, depth/shadow, MSAA resolve, and offscreen
texture/buffer readback; the browser backend mirrors the API surface except
`DualSrcBlend` (readback joined it 2026-12-02,
`gpu/readback_js.go`; MSAA textures are there too, `CreateMSAATexture`
and `BeginRenderPassResolve` in `gpu/api_js.go`, noted 2026-12-11). Two design points are not yet
reality: WGSL-reflection codegen for bind group layouts (pipelines use
auto-derived layouts instead; `gfx gen` covers the inverse Go→WGSL direction),
and batched command recording on web (each encoder call is one JS call today).

*Status (2026-11-16):* the lifetime contract is in the package comment
(`gpu/doc.go`, "Lifetime"): `Release` is exactly-once and not nil-safe, objects
are released dependents first and the device last, and the strict order is
what the web backend needs (native wgpu counts references and forgives the
other order). The registry with reference counts and debug leak detection that
§7 describes is still not built; repeatable `Release` lives in the owners above
`gpu` (`ecs.GPUColumn`, `render.Graph`, `audio.Device.Close`).

*Status (2026-11-23):* `Device.AllocatedBytes` is the device's own count of the
memory its live buffers and textures hold (each buffer's size; each texture's
texels over every mip, layer and sample), kept atomically by the `Create*`
calls and their `Release`s on both backends, always on, for a performance
overlay's VRAM line. It is the application's count, not the driver's:
alignment, padding and the swapchain are not in it. `GFX_SIM_VRAM_MB` keeps its
own budget (buffers only, readback staging excluded).

*Status (2026-11-24):* a persistent pipeline cache is not reachable: wgpu
has one (`PipelineCache`, Vulkan), but wgpu-native's C API does not export
it (only a registry count). The drivers' own on-disk shader caches (Mesa's,
NVIDIA's) already make a second launch fast (Drone Defend's delhi: 27.5 s of
start-up on a cold cache against 8.5 s warm); what the first launch costs is
covered instead by `shell.Options.Splash`/`SplashImage`, which `Run` presents
before `Hooks.Init` (`TestDrawSplash`).

## 6. FFI (the cgo replacement) and scripting

### 6.1 Replacing cgo

cgo breaks the promise of trivial cross-compilation, so:

| Platform | Mechanism |
|----------|-----------|
| Linux (and later macOS) | **ebitengine/purego** — `dlopen`/`dlsym` + assembly trampolines, no C compiler involved |
| Windows | stdlib `syscall.LoadLibrary` — Go never needed cgo to call DLLs |
| Android | purego, but **with cgo enabled** — purego's bionic `dlopen` path requires CGO (verified: `GOOS=android CGO_ENABLED=0` fails to build purego v0.10). Accepted: Android builds need the NDK toolchain for APK packaging anyway, so this costs nothing extra in practice. Upstreaming a no-cgo bionic path to purego is a wishlist item. |
| Web | not applicable — no native libraries exist; `syscall/js` is the bridge |

`ffi` wraps these behind one `Lib`/`Proc` API. Known constraints we accept:
purego callbacks (C→Go) are limited and slightly costly — WebGPU's API shape
(descriptor structs, few callbacks, and wgpu-native callbacks are mostly
one-shot async completions) fits this fine. Passing large structs *by value*
through purego is the painful case; `webgpu.h` passes descriptors by pointer.

Considered and rejected: wazero (compile C to wasm, run sandboxed inside Go —
the ncruces/go-sqlite3 trick). Fully portable, but a sandboxed wasm module
cannot talk to the GPU driver. Wrong tool for this job.

Distribution: prebuilt `wgpu-native` libs are embedded per-GOOS/GOARCH via
`go:embed` and extracted to the app cache dir on first run (with a
"system-provided path" override for packagers).

*Status (2026-07-03):* the `ffi` module is implemented as designed and tested
against real libc (`Lib.Open/Sym/Bind`, package-level `Callback`; purego on
unix/android, `syscall` on Windows, compile-only stub on js). The `go:embed`
distribution story is not built — development uses `scripts/fetch-wgpu.sh`
into `build/wgpu/` with a `GFX_WGPU_LIB` override, and the Android APK packer
bundles the library itself.

*Status (2026-10-10):* **the hot path no longer goes through reflection.**
`purego.RegisterFunc` builds every binding on `reflect.MakeFunc`, which
measured 620–900 ns and 4–13 allocations per call (purego's own benchmark,
and ~700 ns for a real `wgpuDeviceGetQueue`+`Release` pair). `ffi.Call` is
a 20-line assembly trampoline per ABI (SysV amd64, AAPCS64 arm64; Windows
uses the stdlib's `syscall.SyscallN`, other arches fall back to
`purego.SyscallN`) entered through `runtime.cgocall` with a `go:noescape`
prototype, so the argument block stays on the Go stack: **39 ns, 0 allocs**
on libc `labs`, 54 ns per real wgpu call. `ffi/cmd/ffigen` generates typed
stubs over it from the package's `lib.Bind` declarations (`gpu/zffi_gen.go`).
`CallStack` (the seventh integer argument onwards: stack on amd64, X6/X7
then stack on arm64) and `CallF` (floats in the vector registers) cover
the rest, so on linux/android nothing in `gpu` goes through `RegisterFunc`
any more; Windows keeps `SetViewport` there. A by-value struct differs per
architecture — amd64 copies it onto the stack, arm64 passes a pointer —
which `gpu` handles per arch. Verified on an Adreno 740 phone and the
x86_64 emulator (2026-10-15).
*Status (2026-12-22, the exception for upload bytes removed
2026-12-23):* nothing native code reads or writes is on a goroutine's
stack any more. The runtime moves a stack at any Go function's prologue,
by growth or by a collector's shrink, and a pointer that has become a
`uintptr` does not follow. That happens on the way into a native call
(`Call` is an ordinary function) and, inside one, while a Go callback
runs (wgpu's error, log and buffer-map callbacks are ordinary Go code on
the calling goroutine); the native side kept the old
addresses, and on SysV the trampoline wrote the call's result into the
stack the goroutine had left (`Call` returned 0 on linux/amd64 in the
experiment that is now `ffi/callback_stack_test.go`). So the argument
block is no longer "on the Go stack" as the paragraph above says: it is
borrowed from a fixed array in `ffi` for the call (still 0 allocs; about
20 ns more per call on linux/amd64, 31 to 52 ns for `labs`; Windows,
where the runtime keeps its block in the thread's structure, is
unchanged). `Call`, `CallStack` and `CallF` are `go:uintptrescapes` on
every platform, Windows included, so a pointer argument's object is on
the heap by construction; addresses nested in a descriptor go through
`ffi.Ptr`, and `gpu` keeps the blocks of its per-frame calls in
long-lived objects or an `ffi.Pool` (a small upload built in a local
goes through `Queue.WriteBlock`, which copies it there), so the frame
guards in
`render/allocs_test.go` hold with one set of budgets on Windows and
Linux (0 allocations in a warm 3D frame, 2 through Post). That
supersedes the note of the same day that removed the directive on SysV
to get those budgets: the budgets now come from where the blocks live.
docs/gpu.md ("Stacks, callbacks and what a call may be given") has the
runtime evidence, the wgpu entry points that call back, and what is
left (TODO.md). arm64 is built and vetted, not run.
This is the same shape as Rust's FFI — a static stub per symbol with the
calling convention fixed at compile time — minus what Go's runtime must
still do on every crossing (stack switch to g0, scheduler hand-off), which
is the remaining ~40 ns and is not removable without cgo-free runtime
changes.

### 6.2 Scripting — XGo

XGo (formerly Go+/goplus) is the candidate because it **compiles to Go** —
scripts become normal compiled code in release builds (zero interpreter tax),
and the project also has interpreter tooling for development.

- **Operator overloading**: XGo already supports user-defined operators
  (`func (a Vec2) + (b Vec2) Vec2`), which covers the C++-style math ergonomics
  you want for vectors/matrices without forking anything. Plain-Go consumers
  still get the method forms (`Add`, `Mul`).
- **Annotations — standard Go machinery only, nothing invented.** The codegen
  tool is driven by stock `go generate`, and the markers are the constructs Go
  already has: **embedding** marks what a type *is*, **struct tags** carry
  field metadata:

  ```go
  //go:generate gfx gen

  type Velocity struct {
      ecs.GPUShared              // embedding marks the type: GPU-sharable component
      X, Y, Z float32
  }

  type Spaceship struct {
      scene.Node3D               // embedding marks the type: a scene node
      Thrust core.PropertyRef[float32] `gfx:"animatable,min=0"`
  }
  ```

  `go generate ./...` runs `gfx gen`, which walks the AST (embedding + tags are
  visible without executing anything), and emits registration code, WGSL
  structs with layout assertions (§4), and editor/scene-format metadata. This
  is exactly the ecosystem-standard pattern (stringer, ent, mockgen) — no new
  comment dialect to teach tooling about. Forking XGo for `@Annotation` syntax
  is off the table unless tags+embedding provably fall short.

  *Status: v0 shipped (2026-06-12)* — `script/cmd/gfx` emits WGSL structs plus
  compile-time offset/stride assertions from `ecs.GPUShared` embeds, fails
  generation on Go↔WGSL misalignment with concrete padding fixes, and rejects
  vec3 with the aligns-to-16 explanation. Registration/meta codegen arrives
  with the scene format.
- **Hot reload** (dev only): run script-level code under an interpreter
  (XGo's interpreter or yaegi for plain Go) while engine modules stay compiled;
  release builds AOT-compile everything. Go plugins are not an option
  (Linux-only, fragile).
- **QML replacement**: phase 1 is a fluent Go/XGo builder API for `ui`. The
  declarative document format (a `.gml` that maps 1:1 onto that API, the way
  QML maps onto Qt properties) comes after the widget set exists, so the DSL
  serializes a proven API instead of driving its design.

*Status (2026-07-03):* XGo integration and hot reload of Go-level code have not
started (Phase 4). The scripting need is currently served by `script/gml`
instead: the `.gml` engine shipped with its own JS-subset interpreter and
dev-time hot reload, far beyond the "serialize the builder API" scope — see the
Interlude entry in §12. `gfx gen` v0 status is described above; registration/
meta codegen still arrives with the scene format.

### 6.3 Blueprint, code-first

We copy Blueprint's *programming model*, not its visual editor — you write
code with the same shape a Blueprint graph has:

- **Event-driven lifecycle**: nodes implement `Ready`, `Process(dt)`,
  `PhysicsProcess(dt)`, input handlers; everything else reacts to signals
  (collision, timer, animation-finished) connected in code.
- **Latent actions** — the thing that makes Blueprints pleasant (`Delay`,
  `Move To`, `Play And Wait`) — map naturally onto goroutines synchronized to
  the frame loop. A node script can run a coroutine that *reads* like a
  Blueprint execution wire:

  ```go
  s.Go(func(t *scene.Task) {        // frame-synced coroutine, auto-cancelled on node exit
      t.Wait(2 * time.Second)       // Delay
      t.Tween(&s.Glow, 1.0, 300*time.Millisecond) // Timeline
      s.Explode.Emit(s.Position().Get())
  })
  ```

  `Task` methods yield to the main loop (no real blocking, works on
  single-threaded wasm) and are cancelled when the node leaves the tree —
  Blueprint's latent-action semantics without a graph editor.
- **Exposed properties** via struct tags (§6.2) give the same
  "EditAnywhere/BlueprintReadWrite" metadata Unreal gets from UPROPERTY —
  consumed later by the scene format and any future editor/inspector.
- Because the model is plain code + metadata, a visual front-end could be
  *generated from and serialized to* this code later — the door stays open
  without us building a graph editor now.

*Status (2026-07-03):* not started (Phase 4). `core/anim.go` provides the
tween/spring primitives a `Task.Tween` would sit on, but the frame-synced
coroutine API, lifecycle callbacks, and node signals all wait on scene's typed
nodes (§4.1).

## 7. Memory — keeping the GC out of the loop

Honest assessment of the ideas on the table:

| Idea | Verdict |
|------|---------|
| Compile-time escape analysis | Go already does it, but it's conservative and **not contractual**. We make it contractual with CI: hot-path benchmarks assert `0 allocs/op`, and `-gcflags=-m` output is diffed on PRs so a new escape is a visible regression. |
| Context/scope-based alloc (per frame / per request) | **Yes — build it.** §7.1. This is the centerpiece. |
| Reference counting | Only where destruction must be deterministic: GPU resources (buffers, textures, pipelines). Explicit `Release()`, refcount inside the resource registry, leak detection in debug builds. General-purpose RC fights the GC and Go has no destructors to hang it on. |
| Modifying Go itself (custom GC, real arenas) | **Feasible but defer.** The runtime is Go + asm and the official arena experiment (`GOEXPERIMENT=arenas`) still exists in-tree, frozen — a fork could resurrect it. But a fork is a forever tax on every Go release, and js/wasm + Android make a patched toolchain painful to ship. Decision: build the same capability in userland (§7.1); only revisit forking if profiling proves a wall we cannot cross. TinyGo (pluggable GC) is the cheaper escape hatch for web binary size/GC issues. |

### 7.1 Userland arenas + handles

```go
arena := mem.NewArena(mem.Frame)        // lifetimes: Frame, Scene, App
verts := mem.AllocSlice[Vertex](arena, n) // carved from large []byte chunks, no per-object GC cost
...
arena.Reset()                            // end of frame/request: everything freed at once, O(1)
```

The rule that makes this safe without runtime support: **arena memory is
POD-only** — no Go pointers stored inside (the GC cannot see pointers written
through unsafe into byte-backed memory, so we simply forbid them). Cross-references
use `mem.Handle[T]` (index + generation, validated on deref). The ECS needs
exactly the same discipline, so the constraint costs nothing extra. This is also
your "free all memory allocated in one web request or game loop" model: a server
framework on top can hand each request a `mem.Arena` in its `Context`.

Plus the boring-but-decisive measures: pools for recycled objects, value types
in APIs (no `*Vec3`), pre-sized reused slices, `GOMEMLIMIT` + high `GOGC`, and
optionally triggering GC during the vsync slack when a frame finishes early.

*Status (2026-07-03):* **the `mem` module is still a doc-only stub** — no
Arena, no `Handle[T]`, no pools exist yet, and the 0-allocs-in-hot-paths CI
contract isn't set up. The ECS's POD-column discipline (§4) is the one piece
of this section that's real. Value-type APIs are followed throughout.

## 8. Platforms & WebAssembly

| Platform | Window/input | GPU | Notes |
|----------|--------------|-----|-------|
| Windows  | Win32 via `syscall` | wgpu-native (D3D12) | *implemented; verified on Windows 11 (D3D12), headless and windowed, 2026-10* |
| Linux    | X11 via purego today; native Wayland follows later | wgpu-native (Vulkan) | dev platform; multi-window (`NewChild`) works here and on Win32 |
| Android  | `NativeActivity` + a small cgo glue (`app/android_glue.c`) | wgpu-native (Vulkan) | **min API 29**; *WORKING (2026-06-13)* — `scripts/build-apk.sh` packages a signed APK with no Gradle/Java, verified on the API-36 x86_64 emulator (the triangle renders through Vulkan). wgpu-native is cross-compiled from source for Android by `scripts/build-wgpu-android.sh` (upstream ships no Android prebuilt). |
| Web      | canvas + DOM events via `syscall/js` | browser WebGPU | **first-class target** — see below |
| Headless | virtual window + synthetic input | offscreen wgpu, or null GPU | no display server needed — see §8.1 |
| macOS/iOS (wishlist) | purego + objc_msgSend | wgpu-native (Metal) | rendering is already covered by WebGPU; only `app` glue is new work |

*Status (2026-11-24):* a window's floor comes from its content. `ui.UI.MinSize`
is the laid-out tree's min-content by the rule Qt-style layouts already used
(`requiredSize`: fixed boxes and one-line labels at their size, stretching
boxes at what their content cannot do without, spacers, wrapping paragraphs
and unsized scroll views at nothing; `layoutMin` now counts the box's own
padding). `shell.Run` takes it as the floor when `Hooks.MinSize` gives none
(at least 160×120) and publishes the floor to the system (never above the
window's present size): `Window.SetMinSize` is `WM_NORMAL_HINTS` `PMinSize`
on X11 and `WM_GETMINMAXINFO` on Windows. On X11 with a window manager
running (`Window.HasWM`, EWMH `_NET_SUPPORTING_WM_CHECK`) an undecorated
window's border and titlebar presses go to the WM (`BeginResize`,
`BeginMove`), which mutter under XWayland follows where it did not follow
the client moving its own window; the client-side drag stays for no WM,
for Windows, and under `GFX_CLIENT_RESIZE=1`. The WM path is not verified
under mutter by a test (it needs a live window).

WASM specifics — web is first-class, so these are design constraints, not
porting notes:
- The deliverable is the same as QML-for-WebAssembly / Godot web export: any
  app built on the framework produces a runnable web build with
  `gfx pack -target web` (wasm + loader JS + canvas host page). Every phase's
  demo ships as a web build (§12).
- Target `GOOS=js GOARCH=wasm` first. WASI has no GPU/window story yet.
  TinyGo is **an option we keep open, not a requirement**: we avoid
  reflection and finalizers anyway (codegen philosophy), which is most of
  what TinyGo compatibility demands — so if binary size or GC pauses become
  a problem on web, switching the web build to TinyGo stays a realistic move.
- **No threads** on js/wasm — goroutines multiplex on one thread. The ECS
  scheduler and renderer must degrade to single-threaded cleanly (a scheduling
  policy, not an `#ifdef`).
- **Binary size**: plain Go wasm starts ~2–5 MB compressed. Mitigations in
  order: avoid `reflect`-heavy deps (also required for codegen-not-reflection
  philosophy), `-ldflags=-s -w`, wasm-opt, and keep the code TinyGo-compatible
  where cheap so TinyGo (with its smaller binaries and pluggable GC) stays an
  option.
- JS boundary cost shapes the `gpu` API (§5): record native-side, cross the
  boundary in batches.

*Status (2026-12-11):* `gfx pack` does not exist: the `gfx` tool
(`script/cmd/gfx`) has one subcommand, `gen`. A web build is
`scripts/build-web.sh <example>` (the wasm, `wasm_exec.js` and a host
page in `examples/<name>/web/`) and an APK is `scripts/build-apk.sh`.

### 8.1 Headless mode (Godot-style)

Headless is a real `app` backend selected at startup (`gfx run --headless` /
`app.Run(app.Headless())`), not a build variant — every app built on the
framework gets it for free. Two levels:

- **Headless + offscreen GPU**: no window or display server; wgpu renders to
  an offscreen texture (wgpu needs no surface for that). Frames can be read
  back and saved (`--screenshot out.png`, or programmatically), so CI and AI
  agents can *see* the app pixel-for-pixel as it would render on screen.
  Works on a bare Linux server with a GPU, or via lavapipe/SwiftShader
  software Vulkan where there is none.
- **Headless + null GPU**: the gpu module's null backend accepts all calls and
  renders nothing. Logic, layout, scene tree, ECS and signals all still run —
  for game servers, fast unit/integration tests, and logic-only automation.

The same backend carries **synthetic input**: an `app.Inject(events...)` API
feeds the identical event stream real platforms produce, so a test or an AI
agent can click/type/scroll a headless app and screenshot the result. Combined
with the deterministic frame loop (`app.Step()` advances exactly one frame),
this makes "drive the app, assert on pixels/state" a first-class workflow —
which is also exactly what the framework's own integration tests will use.

*Status (2026-07-03):* the offscreen-GPU level is implemented and test-proven:
`app.Headless` is a real Host with `Step`, `InjectMouse`/`InjectKey` +
`Click`/`Type` conveniences (instead of one `Inject(events...)` signature),
and offscreen render + `ReadTexture` readback; `ui/headless_test.go` drives a
real app headlessly and asserts on pixels, and `scripts/check.sh` screenshots
two example apps as its smoke test. Deviations: screenshots are per-example
`-screenshot` flags rather than a framework-level `gfx run --headless` CLI,
the headless screenshot paths are native-only (js has readback since
2026-12-02, and `gfx.captureFrame()` for a running page), and **the null-GPU level doesn't exist yet**
— headless still requires the wgpu-native library.

## 9. Rendering

- **Render graph** (Unreal RDG / Godot 4 inspired): passes declare resource
  reads/writes; the graph orders passes, allocates and aliases transient
  attachments, and culls dead passes. WebGPU does most synchronization for us,
  so this is primarily about *structure* — making "insert a bloom pass" a
  10-line change.
- **2D**: retained draw lists from the `ui`/`scene` layer; batcher sorts by
  pipeline / atlas page / clip rect into instanced quads. Text starts as a
  glyph atlas (HarfBuzz-quality shaping deferred; start with simple shaping),
  with SDF or compute rasterization (Vello-style) as a later upgrade. Vector
  paths via CPU tessellation first.
- **3D**: clustered forward+ with PBR materials, mesh instancing from day one
  (it falls out of ECS storage), then shadow maps, then a post stack (tonemap,
  bloom, TAA).
- **Scene format**: text-based like `.tscn`/QML, loading into the `scene` node
  tree; binary-packed variant for release. UUID-stable resource references with
  an import pipeline (source asset → imported artifact cache), Godot-style.

*Status (2026-11-16):* the WGSL every 3D renderer shares is one library,
`render/wgsl`: Go string constants of pure functions (`Hash`, `Noise`,
`Depth`, `Light`, `Shadow`, `Wet`, `Sky`) that a renderer prepends to its
own module (constant concatenation is the include; `wgsl.Join` for a
module built at run time). They read no bindings: a renderer passes in
how it gets a position, a normal and a view distance (world or
camera-relative, perspective or log depth) and its own constants. PCSS
(`pcss_plane`, `pcss_blockers`, `pcss_filter`), the GGX and Smith terms,
the windowed light falloff, the phase function, log depth and soft
fades, value noise and fbm, the wet tone, puddles, rain rings and mirror
alpha, the deck's shell and the lightning bolt live there once; the
material pass, the rain, Post's depth and atmosphere passes and PTG's
planet renderer (`games/ptg/draw`) all include them
(`TestWGSLLibraryCompiles`).

*Status (2026-11-16):* the particle system is `render/particles`: a
bounded `Pool` of puffs and chips simulated on the CPU in float64 in a
`Flat` (y up) or `Round` (ECEF) space (buoyancy, drag toward the wind,
gravity, kept above the ground, growing and fading over a life), its
`Sprites` as the draw list, the billowed smoke sprite sheet baked once
(`SmokeAtlas`), `Lights` (the strongest few short-lived point lights as
the eye sees them, `Flicker`), and the WGSL: `Shade` (camera-facing
atlas quads, eroding with age, wrapped sun, light through thin parts,
sky and ground, point lights at the centre, flame lobes; hard or soft
against stored depth) and `Precip` (stateless drops and flakes wrapped
into a box round the eye). A renderer supplies five hooks (`pt_eye`,
`pt_clip`, `pt_light`, `pt_view_dist`, `pt_display`). `Renderer3D` has
`SetParticles` (soft over the finished picture under a View3D with Post,
hard in the main pass otherwise; `TestRenderer3DParticles`) and its rain
uses `Precip`; PTG's planet renderer uses the same pass through its
camera-relative, log-depth hooks.

*Status (2026-12-22):* particles can also be simulated on the GPU
(`Renderer3D.NewEmitter`, `render/emitter3d.go`, roadmap G3-29): the
state is a storage buffer of fixed capacity stepped by a compute pass on
fixed ticks, every particle decided by a seed and its spawn index, so
the CPU rule in `render/particles` (`Emitter`) is both the oracle the
tests read the buffer back against and the fallback on a device without
compute pipelines. The `Pool` above stays the path for the few lit puffs
a game places by hand.

*Status (2026-12-24):* an emitter's description has a saved form (roadmap
G3-30, `render/emitterfile.go`): a JSON source a designer edits
(`<name>.emitter.json`: a version and `particles.EmitterParams`' own
fields), read whole or refused by `DecodeEmitter`, written one way by
`EncodeEmitter`, and cooked by `EmitterCooker`, a `content.Cooker` that
lives in `render` as `LODCooker` does, since `content` imports `core`
alone and the type and its limits are `render`'s. `examples/sceneeditor`
edits the rate and the bounds of one and previews it; `examples/slice`
ships one and runs it from its package. There is no effect graph, no
curve and no library: one emitter, one file. A file can hold any finite
number, so the rules in `render/particles` hold for any (a step writes a
slot once on the CPU as in the compute pass, the spawn count stops at
2^64, a file is at most 64 KiB), and the validator bounds nothing from
above; and what an emitter's draw needs (the particle pass, its blend's
two pipelines) is built by `NewEmitter`, at load, and counted with the
material pipelines by `PipelineCounts` (`WarmParticles` for sprites),
after the slice's first frame was found to wait 400 ms for it.

*Status (2026-11-13):* `Post.LogDepth` lets the ambient occlusion read a
logarithmic depth buffer (d = log2(1 + z) · LogDepth), so a planet-scale
renderer that is not a `Renderer3D` (Drone Defend over PTG's terrain) gets
contact shadows through the same post stack; the renderer must store its
depth (`BeginRenderPassDepthStore`) and keep its triangles small, since
per-vertex log depth bows across a long one (`TestPostAOLogDepth`). The
atmosphere passes read it too (light shafts, their blur and upsample,
rain, reflections: `TestPostShaftsLogDepth`), and `Post.UseSunShadow`
takes a sun shadow map and matrix from such a renderer for the shafts
(`TestPostUseSunShadow`), and `Post.UseReflection` traces screen-space
reflections for one (`render.Reflection`: its materials leave 1 − mirror
strength in the HDR alpha, it may hand over the sky they already
reflected as an equirectangular map to be swapped for what a ray meets,
level mirrors take world up for their normal, a ray that meets nothing
can read the sky drawn in the scene, weak mirrors blur down the screen:
`TestPostUseReflection`); `Atmosphere.NoFarHaze` stops the haze at the
march for a renderer with its own aerial perspective.
`PostSettings.MotionBlur` is camera motion blur (`render/post_motion.go`):
each pixel's point, rebuilt from perspective or log depth, is projected
with the previous frame's camera (the `View`/`Projection` of the last
`Render`, or `Post.UsePreviousView` for a camera-relative renderer), and
the HDR image is averaged along that motion in nine jittered taps, after
the atmosphere and before the bloom. The shutter is 1/190 s at strength 1
(`Post.DeltaTime` gives the frame time; never more than half the frame),
the streak at most 1.8% of the screen; the sky, sub-pixel motion and a
still camera cost nothing, and cuts (`ResetMotion`, the first frame, a
turn over 30° or a zoom in one frame, points jumping a quarter of the
screen) are left sharp. Only the camera's motion is seen. About 0.05–0.09
ms at 1600×900 on an RTX 5060 Ti (`TestPostMotionBlur*`; `GFX_POST_BENCH=1`
for the timing).
`PostSettings.TAA` is temporal anti-aliasing (`render/post_taa.go`): the
scene renderer offsets its projection each frame by `Post.Jitter()` (a
Halton (2, 3) cycle of eight, within half a pixel, in NDC;
`JitterProjection` applies it to a matrix; `View3D` calls
`Renderer3D.Jitter` itself) while `Post.Projection` stays unjittered, and
every depth pass takes the jitter back out (AO, the atmosphere's rays and
reflection lookups, the motion blur's velocity). The resolve runs on the
HDR image after the atmosphere and before motion blur and the bloom: each
pixel's history is found by reprojecting the nearest depth in its 3×3
through the previous camera (the motion blur's, so `UsePreviousView` and
`ResetMotion` serve both; perspective or log depth), read through a
five-tap Catmull-Rom, clipped in YCoCg to the neighbourhood's min/max
tightened to mean ± 1.25σ, and blended at 0.1 (up to 0.2 in fast motion)
in exposed, tone-compressed colour. The history's alpha keeps the nearest
distance (log2) and a small flicker count: a disocclusion (distance
mismatch, only where the eye's travel moves things by a pixel's
fraction) starts afresh, and a pixel whose nearest surface keeps coming
and going (a sub-pixel needle under the jitter) keeps its history
unclipped unless something nearer arrives or the motion is fast, so
sparse needles converge instead of crawling while a drone that leaves a
pixel is still clipped away. FXAA is skipped and the final sharpen gets
+0.1 while it is on. Against 8×8 supersampling of third-of-a-pixel wires
a still camera's error falls from 2.34 to 0.93; over a checkered floor
in a pan (1 px and more a frame) from 6.45 to 4.2–5.4; a fast pan leaves
no ghost but does not help such thin wires (the history's resampling
spreads them, and clipping wipes what the neighbourhood misses), so
sparse sub-pixel detail in fast motion still wants geometry that is not
sub-pixel. Things moving by themselves have no motion vectors: they are
handled by the clip alone. About 0.1–0.3 ms at 1600×900 on an RTX 5060 Ti
(`TestPostTAA*`, `TestPostJitter`; `GFX_POST_BENCH=1` for the timing).

*Status (2026-11-23):* the composite upsamples the half-resolution AO by
depth: of the four texels round a pixel, those whose depth (the depth texel
the AO pass estimated at) lies within the blur's tolerance of the pixel's own
count, by their bilinear weights, else the nearest in depth. The filtered
lookup it replaces mixed a crease's occlusion into the edge of whatever
stood in front of it (a band down a door jamb in the CQB port;
`TestPostAOSilhouette`). TAA's history clamp at moving silhouettes is not
checked headlessly.

*Status (2026-12-10):* it is now, and it failed: the outline of a walking,
skinned figure changes pixels' nearest surface again and again, which the
flicker count took for a sub-pixel needle, so those pixels held their
history unclipped — the figure where it had left (a dotted trail behind
it) and the wall where it had arrived (light dots on its body), the dots
being the count's random decay. `Renderer3D` now keeps the screen
rectangles of what moves by itself each frame (`render/movers.go`: every
skinned model drawn, bounded by each joint's vertices' box under that
joint, and whatever `Renderer3D.Mover(lo, hi)` names; eight kept apart,
the rest merged), `Post.UseShadow` names the renderer, and the resolve
holds nothing inside this frame's and the last frame's rectangles (3 px
wider). Needles elsewhere in the picture keep their hold;
`PostSettings.TAAMovers` still clips everywhere. Unskinned things that
move (a door, a carried weapon outside its bearer's rectangle) are not
known unless named. There are still no per-object motion vectors: a mover
is clipped to its neighbourhood, not reprojected, so it is the new frame's
aliasing at its edges, not a converged one (`TestPostTAAMovers`,
`TestMoverCoversSkinnedModel`).

*Status (2026-12-14):* there are now (`render/velocity.go`). While TAA is
on, `View3D` asks (`Post.UseVelocity`) and the main pass writes a second
colour target, RG16Float, beside the picture: for every material draw
(rigid, instanced, GPU-skinned) each pixel's place on the screen now less
its place a frame ago, both without the jitter, so the camera's motion and
the thing's own together. The frame before is the renderer's own record:
last frame's instance rows and joint palettes are kept, and a draw is
matched to itself by name — a model's primitive by the model (so
`Model.Draw` and `Model.Instance` need no change, and a change of level of
detail keeps its motion), any other draw by its mesh and material and its
turn among the draws of that name; a name drawn a different number of
times, an instanced draw whose count changed and a mesh whose vertices
were rewritten are marked "not known" rather than guessed. The resolve
reads the motion of the nearest surface in the 3×3 round each pixel, looks
the history up there where it differs from the camera's (within a
twentieth of a pixel the camera's is kept: a still scene resolves bit for
bit as before, under a pan too), and never holds a pixel whose surface
moved by itself or is not known, whose flicker count starts again. With
every rectangle left out the walking figure leaves 0.3 / 0.0 / 0.8 stray
pixels a frame (dark, bright, dark at 0.7 scale) against 0.6 / 0.1 / 5.7
with the rectangles and 211 / 115 / 128 with neither
(`TestPostTAAVelocity`); the rectangle of a model drawn wholly through
the material pipelines is left out when the frame has motion vectors. The
plain `Draw*` path writes none (it is drawn in a pass of its own first, so
its pixels say so) and neither do CPU-skinned models (`GFX_CPU_SKIN=1`),
particles or the sky: those keep the camera's motion and the rectangles,
and `TAAMovers` remains. With TAA off nothing is made, compiled or
uploaded and the pictures are byte for byte what they were
(`TestMaterialIdentity`). Cost with it on: one more pipeline per material
variant drawn (a second module, compiled on first use or by
`WarmMaterials(WithVelocity(…)…)`), 4 bytes a pixel (7.9 MB at 1080p), 48
bytes uploaded per instance whose previous transform changed and a
palette's bytes again per pose that changed, no draw call more; on the GPU
(pass timer, a 506-draw scene with the figure, Intel integrated graphics
on D3D12) the main pass takes 2.51 ms for 1.72 ms at 1920×1080 (+0.79 ms,
+46%) and 1.35 ms for 0.90 ms at 0.7 scale (+0.45 ms, +50%), the resolve
the same within 2%, the frame's passes together +13.5% and +14%, `Render`
on the CPU 0.55 ms for 0.54 (`GFX_VELOCITY_MEASURE=1`; a constant written
to the second target instead cost +4%, so it is what is written, not the
attachment, and it is not understood). Open: that cost;
motion for the plain path and for CPU skinning; motion blur still follows
the camera alone; a sea's waves and other vertex animation are not in the
motion; a transparent surface writes its own motion over what shows
through it.

*Status (2026-12-22):* the resolve now uses its history with more care
and can make a larger picture than the scene (roadmap G3-15, G3-14).
`Post.ResetHistory` drops the history on a camera cut and
`Renderer3D.Teleported` marks a thing that jumped; the resolve drops
history by depth where a thing left or a solid thing arrived, so the
paths without vectors are covered too, apart from a band of one to three
scene pixels behind a mover. A blended draw no longer writes its motion
over what shows through it (`gpu.RenderPipelineDesc.ExtraKeep`).
`Post.SetOutputSize` (`View3D.Reconstruct`) keeps the scene, depth and
motion at the scene's size and the history and every later pass at the
output size (`render/post_output.go`); the history is in output pixels,
so it survives a change of the scene's size.

*Status (2026-12-09):* volumetric clouds (`render/clouds.go`,
`Atmosphere.Clouds`): a layer between two altitudes marched through noise
volumes built on the GPU, lit by the atmosphere's sun and sky, a quarter
of a half-resolution target marched each frame and the rest carried from
the frames before, laid over the sky and whatever stands beyond the
layer in the combine. The model is in the WGSL library (`wgsl.CloudVolume`)
for `games/ptg/draw` to take up. `gpu` gained volume textures for it. The
clouds shade the ground through a map `Renderer3D`'s materials read
(`Post.CloudShadow`, `SetCloudShadow`), and the light shafts and the sea
with it, particles and the plain pipeline. Not done: a measurement on a discrete GPU, a look at it in
motion. [Status and measurements](docs/notes/clouds.md)

*Status (2026-11-13):* quality tiers and dynamic resolution
(`render/quality.go`): `QualityTier` (low, medium, high, ultra) with a
`QualityBudget` per tier (starting render scale and floor, a pixel cap of
1.0/1.5/2.3/3.7 Mpx, shadow map size, AO, volumetric air, bloom, lens,
motion blur, TAA, reflections, rain share; `Apply`/`ApplyAtmosphere`
switch off in `PostSettings`/`Atmosphere` what the tier does not allow);
`QualityForAdapter` picks one from the adapter's name (`shell.App.GPU`
carries it; phones and
software renderers low, integrated and mobile-class GPUs medium, else
high; ultra is only chosen). `DynamicResolution` steers the render scale
from frame times: a mean over 21.5 ms per half second lowers it a tenth (a
fifth past 1.5×), under 17.4 ms raises it a tenth after a wait that
doubles whenever a raise had to be taken back, frames over 0.25 s are
hitches and not counted; twice at the floor and still slow asks for a
tier drop, which `Quality.Frame` takes (never under `Quality.Lowest`).
Pure Go, no GPU (`TestDynRes*`, `TestQuality*`); `View3D.RenderScale`
(or a renderer drawing into `Post.SceneView` at the scaled size, which
`Post`'s last pass stretches to the display) is where the scale lands.
*Status (2026-11-16):* checked in a real window: `TestDynamicResolutionWindow`
(`ui/shell`, `GFX_WINDOW_TESTS=1`) runs the shell's own loop in a window
that never shows (`shell.Options.Hidden`), a `Renderer3D` scene through
`Post` at the steered scale, 30 ms of artificial load a frame for 2.5 s:
the scale went 1 → 0.9 → 0.7 → 0.6 at means of 32–34 ms, the tier dropped
to medium at the floor, and with the load gone (17 ms) it climbed back a
tenth every 2 s to 1.0. `Post.RideRadius` (the same day) lets what travels
with the eye (a cockpit, a chased aircraft) be reprojected by the turn
alone in motion blur and TAA.

*Status (2026-12-10):* `Post.Render` leaves out the passes whose effect is
off (`TestPostSkipsIdlePasses` holds the picture to the bit): the bloom
upsamples without bloom or lens, the downsamples and the eye too without
auto exposure (the eye then adapts at once when it comes back on), and the
air's combine when it would only copy the scene (the camera's passes read
the scene target, and `AfterLight` draws on it). The last pass always runs:
it is what stretches a scaled picture to the display, and `Post` is not
told the display's size.

*Status (2026-12-10):* `Post` makes its targets on first use. `Resize`
allocates the scene, its depth and the display-space picture; the bloom
chain (downsamples for bloom, lens or the eye, upsamples for bloom or
lens), ambient occlusion's pair, the lit picture (only when the air, TAA,
motion blur or the temporal filter write one), the shafts' pair, the two
temporal histories and the traced reflection, bounce and sheen targets are
made by the first frame that uses them at that size, as the TAA, motion
blur and cloud targets already were. A bind group that names a target not
yet made binds a 1×1 stand-in, which the shader does not read or multiplies
by zero, and is built again when the target is made. Turning an effect off
frees nothing; the next `Resize` (a dynamic-resolution step) does, and
makes again only what is then in use. By `Device.AllocatedBytes` at
1920×1080 (`TestPostTargetBytes`): 108.4 MiB before whatever was on; now
31.6 MiB with everything off, 46.1 with the default look, 166.8 with every
effect on (as before). `TestPostTogglesEffects` holds every frame of each
effect switched on and off, over a `Resize`, to the bit of a `Post` that
allocates everything up front. `Post.BounceView` makes the bounce target
when asked, so `View3D` asks only with `TracedBounce` on. Formats are
unchanged: the occlusion and sheen targets (RGBA8, one channel read) and
the eye's 1×1 pair (RGBA16F, red only) would do with one channel.

*Status (2026-12-10):* `Post` builds its passes on first use too.
`NewPost` builds the two every frame runs (the tone curve and the last
pass) and fails if it cannot; the pass of an effect is built by the first
frame that uses the effect, the traced passes only in the form the trace
scene needs (boxes alone, or with meshes). Measured on a device of its own
each time (`TestPostWarmLeavesNothingToBuild`; Windows, a warm driver
cache, a machine busy with other work, so the times are rough): `NewPost`
built 23 pipelines from 23 shader modules in 0.7–0.9 s whatever the look,
two thirds of it the atmosphere's combine and the five traced passes; now 2
in about 50 ms. The default look's first frame builds 7 more (bloom chain,
eye, occlusion; about 80 ms), every effect at once 22 over its first two
frames (1.5 s and more, the clouds' noise included, where it was 0.3 s
after the 0.9 s start). `Post.Warm(settings, atmosphere)` builds before
play what frames with that look would (with clouds: their passes, their
noise and the renderer's shadow copy), `Post.WarmTraced(frameSettings)` the
passes run for a `Renderer3D`'s traced terms, `Post.WarmAll` everything as
`NewPost` did; after them the first frame builds nothing (the same test). A
pass that cannot be built no longer fails `NewPost`: its effect is left out
and `Post.Err` says why (`CloudsError` as before). One WGSL source is one
shader module on a device (`shaderModule` in `render/post_cache.go`, kept
until the device is released): the passes with two entry points share
theirs, and so do the material shader's static and skinned variants and the
base shader's (`TestShaderModulesCompileOnce`; `WarmMaterials` with skinned
variants then compiles only the two skinned shadow sources). Compiling a
module is about 1 ms of the 10–100 ms a pipeline costs here, so this saves
little; the pipelines are the cost. `TestPostLazyPipelinesSamePicture` holds
every frame to the bit of a `Post` with every pass built first. On the web
`postPipeline` is where `createRenderPipelineAsync` would go; it is still
synchronous there.

*Status (2026-11-11):* the post stack has started: `render.Post` takes an
HDR scene (a `Renderer3D` built for `FormatRGBA16Float` with
`FrameSettings.Tonemap = TonemapHDR`; `View3D.Post` wires it into a
viewport) through a 13-tap bloom chain, eye adaptation, an ACES/AgX tone
curve, a grade, vignette, chromatic aberration, FXAA, sharpening and grain,
as fullscreen WGSL passes that run the same on wgpu-native and the web. It
owns its targets rather than using the render graph (whose transients are
RGBA8 only). TODO.md lists what follows (soft shadows, AO, volumetrics, IBL).

*Status (2026-07-03):* render graph v0 exists (pass read/write declarations,
dead-pass culling, transient-texture pooling; RGBA8 transients and render
passes only so far). The 2D batcher is past its phase-1 scope: instanced SDF
quads, Gaussian shadows, clip stack, **linear/radial gradients** (originally
deferred), glyph-atlas text with LCD subpixel rendering, CPU path tessellation,
and SVG. 3D matches the Phase 3 exit: Cook-Torrance PBR, one directional light,
2048px PCF shadow map, glTF (GLB + .gltf, base-color/metallic-roughness).
*(2026-12-22)* Foot placement: `render.FootIK` keeps a character's
feet on the ground a caller's query reports (pelvis offset, foot tilt,
bounded per-tick rates, contact from the animated foot's height and
speed) as a goal on the model's IK rig, so `render` still knows nothing
of `physics` (`render/footik.go`, roadmap G3-28). A pelvis has one
placer, and the placer's goals on the rig stay its own: removing one by
hand removes the placer or that leg with it.
*(2026-12-22)* Animation layers: `AnimationPlayer.Layers()` blends
ordered layers with joint masks over the base pose, by override or
additively (`render/animlayers.go`, roadmap G3-26).
*(2026-07-29)* Skinned animation landed: `render.AnimationPlayer` samples
clips into the retained node hierarchy, a CPU skinner re-poses vertices
(`examples/skinned`). Binary FBX loads too (`render/fbx`: pure-Go parser →
`gltf.Document`, Mixamo-style rigs; `fbx.Retarget` rebases clips shipped in
separate files onto the character's skeleton — `examples/actor` plays the
Mixamo soldier). FBX materials extract as a Phong→PBR subset: per-polygon
material splitting into primitives, PNG/JPEG diffuse textures (embedded
Content, else a gltf.Parse-style resolve callback for external files),
shininess→roughness; the PBR shader alpha-cutouts transparent texels (hair
cards). ASCII FBX remains unsupported. The 3D sampler wraps (repeat) —
glTF's default — and Scene3D solids take `texture:`/`uvScale:` (gml
`scenetex.go`: world-metric tiled UVs via per-extent cube meshes, lazy GPU
upload, soft color fallback while assets are unfetched) — the fps level's
walls/floor/stairs are textured this way.
Per-draw data lives in an instance-indexed storage buffer
but each item still draws with instance count 1 — true instanced batching,
clustered forward+, culling, and the scene format remain future work.
*(2026-09-15)* **Skinning moved to the GPU** (`render/gpuskin.go`): the
bind-pose vertex buffer is uploaded once, per-vertex joints (uint16x4) and
weights (float32x4) live in a second vertex slot, and the only per-frame
traffic is the joint palette (`array<mat4x4f>` in its own bind group, 64 B
per joint, written when the pose actually moves). Both shader families
(legacy `Draw*` and the material pass) and the shadow pass have skinned
pipeline variants, built lazily and cached. Measured on 18 Mixamo soldiers
re-posed every frame: 40.3 ms and 46.5 MB/frame of `WriteBuffer` traffic on
the CPU path against 1.40 ms and 69 KB/frame on the GPU path. The CPU
skinner stays as the fallback (`render.GPUSkinning = false`, or
`GFX_CPU_SKIN=1`) and both paths render the same pixels. With real alpha now
reachable, `Model.DrawFaded` routes through the material pipeline's blended
variant instead of the CPU triangle dissolve (which remains the fallback).
*(2026-12-11)* **One palette buffer a frame**: every skinned draw's
matrices lie back to back in one storage buffer the renderer owns
(`framePalettes`), written once at `Render` and bound once per pipeline
family; a draw carries the index of its first matrix (a material draw in
its instance record, `MInst.palette`; a legacy draw, whose record is full,
in an `array<u32>` beside the palette). A model drawn again in one pose, and models in the same pose,
store one copy, and a frame whose palettes all lie where the buffer holds
them writes none. 200 animated instances: 200 palette writes and 400
palette bind-group sets a frame became 1 and 2 (`TestSkinPaletteCost`).
*(2026-12-11)* **Material draws: instance records apart from material
constants** (issue 148, stage B). A material draw wrote 224 bytes an
instance, 160 of them the material's constants; now an instance is a
64-byte `MInst` (the three rows of its affine model matrix, the index of its
material, a skinned draw's palette base as a `u32`, two reserved words) and
a material's 160-byte `MMat` is written once per material and frame, found
by content (`Renderer3D.matIndex`: a `Material` changed between two draws of
one frame takes a second record). The vertex stages rebuild the `mat4x4f`
from the rows, so the pictures are byte for byte what they were (2972 of the
render suite's 2974 readbacks, the other two unstable before; and
`TestMaterialIdentity`, whose scene list is the tool for the next such
change). Storage buffers a stage, of the default 8: main pass vertex 3,
fragment 6; depth 2; masked depth 2 and 1; skinned depth 3 (the depth
passes leave a sea out on the CPU instead of reading its flag). 10,000
instances upload 642 KB a frame where they uploaded 2.24 MB, and `Render`
takes about 110 µs where it took 200 to 235. A model matrix that is not
affine is drawn as its affine part and reported once; the legacy `Draw*`
path and its 96-byte record are as they were.
*(2026-08-29)* **Offscreen 2D layers** (`render.Layer2D`): part of a UI
renders into its own texture and the frame samples the result — QML's
`layer.enabled`, and the prerequisite for any effect that reads pixels back.
The layer pass submits its own command buffer, because the renderer refills
one set of vertex buffers per flush; separating the submissions is what lets
the same renderer (and its font atlases) draw both. On top of it,
`ui.Layer(state, child).Blur(px)` is a real gaussian: the layer renders
downscaled, is blurred once in its own texture and once while compositing,
from a 13-tap kernel whose taps are drawn over each other at their share of
the weight so far (so the result is their weighted average). It blurs the
layer's OWN content (its child subtree) — what
`layer.effect: MultiEffect { blurEnabled }` maps to in gml. It does not
sample what lies behind the layer, so it is not backdrop blur (CSS
`backdrop-filter`): a frosted panel over other content needs that content
inside the layer; a backdrop pass does not exist yet.
*(2026-11-11)* **HiDPI 3D views and scroll culling**: `ui.Viewport3D` sizes
its `render.View3D` target in physical pixels (`View3D.ResizeScaled` with
the 2D renderer's DPI scale, which the shells now set before layout) and
draws it back into its logical box; `View3D.Size` stays logical (camera
aspect, `ScreenRay` with mouse coordinates) and `View3D.PixelSize` is the
texture. A `Scroll` no longer records content scrolled out of its viewport:
`DivEl.paint` skips a child whose whole subtree's paint bounds miss the
innermost scroll view (nothing under a transform is culled; layout, hit
testing, focus and overlays are unaffected). `List` remains the choice for
very long content, since layout still visits every row.
*(2026-08-31)* **Fill rules**: a path that overlaps itself now fills by
even-odd or non-zero (`render.FillRule`, SVG's fill-rule, QML's
ShapePath.fillRule, canvas `fill("evenodd")`). A simple outline still takes
the exact ear clipper; one that nests or crosses itself takes the scanline,
whose slabs are split at every Y where two edges cross — without those
boundaries the crossings swap order within a slab and neither rule comes
out right. **Dashed strokes** land the same way — on the geometry, not in a
shader: `render.DashPath` cuts a path into its on-runs and those are stroked
normally, so caps, joins and widths keep working and the dashes are measured
along the outline (they stay put when the shape animates). That covers
canvas `setLineDash`, `ShapePath.strokeStyle`/`dashPattern` (pen-width
units) and SVG `stroke-dasharray`.
*(2026-12-11)* **Path fill cache.** A `Path` is flattened when it is built,
in its own units, so its triangles depend only on its points and the fill
rule; scale, camera and transforms are applied to them afterwards. The
renderer keeps the triangulations of the paths it is asked to fill again
(`render/pathcache.go`): keyed by a hash of the points, checked against a
copy of them, kept from the second frame a path is seen, 32 MiB at most
(`SetPathCacheBudget`), least recently drawn out first, and dropped after
600 undrawn frames. It is the renderer's and not the `Path`'s because
callers rebuild their paths every frame (a Shape fills a `Translated` copy,
a canvas repaints). The scanline keeps its edges as a sweep instead of
testing each against every slab, and the tessellator's buffers are the
renderer's, so a warm path fill allocates nothing.
*(2026-09-14)* **3D material and light model.** `Renderer3D` grew a second
pipeline family beside the original PBR one (`render/material.go`,
`lights.go`, `matshader.go`); the legacy `Draw*` entry points are untouched
and still take the old shader, so existing scenes render exactly as before,
while `DrawMaterial(mesh, model, *Material)` and
`DrawInstanced(mesh, []Mat4, *Material)` take the new one. A `Material`
carries the texture set a Poly Haven / glTF asset actually ships — base
colour, tangent-space normal map, packed ARM (AO/roughness/metalness) or a
standalone grayscale roughness with a channel selector, and emission — plus
scalar factors, `Unlit`, `DoubleSided` and `Alpha` (a translucent material
takes a blended pipeline variant and is drawn after the opaques, sorted back
to front). Two projection modes ride along: **triplanar** world-space
projection blended by |n|^4, which needs no UVs and does not stretch on
cliffs, and **stochastic hex tiling** (Heitz & Neyret / Mikkelsen) —
three hex-lattice samples with a per-cell random offset and rotation,
combined by sharpened barycentric weights through a variance-preserving
blend against the texture mean, which is read free from the top of the mip
chain. That is the cure for the repeating-grid look of tiled level geometry;
`AntiTileRotation` scales the rotation, because an oriented texture (a brick
bond) scrambles under the full random turn that rock and sand want.
Textures upload through `NewImage3DMipmapped` (CPU box-filtered chain, so
native and wasm behave identically) and sample trilinearly at 8x anisotropy
(`gpu.CreateSamplerMip`, `CreateTexture2DMips`, `WriteTextureMip`).
`Vertex3D` gained a `Tan vec4` and `NewMesh` derives a MikkTSpace-lite
tangent frame from the UV parametrisation when a mesh source leaves it zero
(the shader falls back to a screen-space cotangent frame when even that is
degenerate). Lighting: the directional light and its shadow map stay, joined
by up to 16 shadowless point and spot lights per frame
(`SetPointLights`/`SetSpotLights`) in one storage block, with Godot-style
windowed range attenuation and a smoothstep cone. `SetFrameSettings` carries
the frame-wide look — ambient, exposure, tone map (none / filmic / ACES),
exponential height fog with aerial perspective toward a sky gradient — all
applied in the material fragment stage. Every material sample uses explicit
derivatives (`textureSampleGrad`/`SampleLevel`), because hex tiling and
triplanar run in non-uniform control flow where implicit LOD is invalid.
`examples/materials` is the diptych: the same brick wall and stone floor
tiled plainly on the left and hex-tiled on the right, under three coloured
point lights and fog, with an instanced row of triplanar blocks. Still
open: the pass is LDR (tone mapping happens at the end of the fragment
shader, not on an HDR target), local lights cast no shadows, there is no
IBL/reflection probe, and the legacy `Draw*` path sees none of the new
environment settings. (Clustered light culling came on 2026-12-22, see
below.)

*Status (2026-12-11):* several things the notes above call open have
since been built. The render graph (`render/graph.go`) has transient
textures of any format (HDR, depth, RGBA8), taken from its pool before
their first pass and returned after their last so that later passes reuse
them, transient buffers, imported textures and history pairs, and it
validates a frame before recording it. `Post`'s bloom chain runs through
it when `Post.UseGraph` is set (off by default); `Renderer3D`, the rest
of `Post` and the 2D path still record their own passes. The material
path draws instanced (`DrawInstanced`); a legacy `Draw*` item still draws
one instance. `Renderer3D.Cull` (off by default) leaves static draws
outside the camera's frustum out of the main pass, and the depth passes
leave out what lies outside their light's volume (`render/cull.go`). A
`SpotLight` with `Shadow` set casts shadows: the first `MaxSpotShadows`
(4) such lights of a frame get a map each, for material draws and
unskinned casters. Point lights cast none. *Status (2026-12-22):* the
lights are clustered for material draws (`render/lightcluster.go`,
roadmap G3-12): assigned on the CPU in `Begin` to screen tiles by
logarithmic slices of eye distance, 256 a frame by default
(`SetLightClusters`), read by the material shader from one storage
buffer, with overflow by the caller's order counted in `LightStats`;
particles, rain and the haze still read the first 16. The material pass writes HDR
for `render.Post` (`TonemapHDR`). The scene format is `scene/scenefile`
(§4.1).

*Status (2026-12-22):* indirect light can be baked (`render/probes.go`,
roadmap G3-16): `BakeProbes` path-traces the trace scene on the CPU into
volumes of ambient-cube probes (six colours a probe, 8 volumes and 4096
probes a set), `ProbeSet.Encode`/`DecodeProbeSet` carry them as content, and
`Renderer3D.SetProbes` gives them to the material shader, which blends
the eight round a pixel in place of the ambient term and fades a volume
into that term past its faces. Only the material pipelines read them: a
model without maps under an LDR camera does when
`Renderer3D.ModelMaterials` is set (2026-12-24: `examples/slice` sets it
for its baked room). Where the light is baked the traced bounce
(`FrameSettings.TracedBounce`), which a bake holds, is not added again
(2026-12-24). It is diffuse, static and leaks through thin
walls; there is still no specular environment (no IBL or reflection
probe). The probes took the last storage buffer the material fragment
stage may read under WebGPU's default limits (8 of 8, and 16 of 16
sampled textures): see docs/3d.md, "Baked indirect light".

*Status (2026-12-06)*: `Vertex3D` also carries `Color`, a per-vertex tint
the material pipelines multiply into the base colour (`render.Tint`; zero
is untinted; stored as square roots in four bytes, location 6 so the
skinned pipelines keep 4 and 5). The shadow pass culls single-instance
meshes outside the light's volume by their bounds.

*Status (2026-12-08)*: masked materials (an alpha cutoff over a base colour
with holes, `Image3D` notes at upload whether any texel is below opaque)
cast their shadows through the holes: such draws go through a second depth
pipeline whose fragment stage reads the base colour's alpha as `fs` does and
discards (at the map's finest level, since mips average small holes
away); every other draw stays depth-only.

*Status (2026-12-11)*: a depth map that cannot have changed is not drawn
again (`render/shadowcache.go`). The renderer stays immediate, so this is
found out per pass (the sun, each spot slot, the sky): a 64-bit signature
of the light's view-projection as the pass reads it, the map's size, and
for every draw inside the light's volume its mesh (a number, and a count of
vertex rewrites: CPU skinning, a dissolve), its range in the draw buffer,
its model matrices and sea flag, and for a masked caster its whole record
and base colour map. Equal to what the map holds: the pass is not begun,
so the map is not cleared. The signature belongs to the map, so a renderer
serving several views redraws where the last view left something else.
The sun's pass is drawn whenever its texel-snapped volume moves with the
camera. Measured (400 cubes, sun, two
lamps, sky map): 966 depth-pass draws a frame become 0 when nothing moves,
and one lamp's pass is saved when a caster moves under the other.
`Renderer3D.InvalidateShadows` is for a caller that discards an encoder
after `Render`. (2026-12-24: a draw's range in the draw buffer is no
longer in its hash, only its length, and a pass's material draws are
added up instead of folded in order; see the next note.)

*Status (2026-12-22), shadow budget and character shadows (roadmap
G3-13)*: a caster skinned on the GPU is in the signatures by the joint
matrices the frame holds for it (`render/shadowskin.go`), so a figure
that stands as it stood costs no depth pass, and one that moves redraws
the passes its posed bounds (each joint's vertices' box carried by the
joint) lie in and no other. The spot lights' passes now draw the skinned
material casters (the sun's alone did); the sky map's pass and the plain
`Draw*` path's skinned draws are as before, and `Renderer3D.ModelMaterials`
sends models without maps down the material path so that lamps light them
and they cast in the lamps' maps. `SetShadowBudget(n)` limits the dirty
passes one `Render` redraws to n (`render/shadowbudget.go`; 0, the
default, is no limit): the longest-waiting first, among equals the sun's,
then the spots' in slot order, then the sky map's, so with P passes in
the frame none waits more than ceil(P/n) − 1 Renders in a row, five at
most. A map that holds nothing, a spot slot whose light changed (a slot
is a place in the frame's list, so a lamp that moved cannot be told from
another lamp taking the slot), a pass the Render before did not have and
a pass at that bound when the frame's passes have become fewer are drawn
at once, outside the limit. A deferred sun's or sky map is read
with the matrix it was drawn with: `Render` writes that over the frame
block's light matrix and shadow texel and the lights block's sky matrix
for the frame, and `Post` takes the same for its shafts and rain, so
deferred shadows stay where they belong and only the covered area lags.
(`Post` records whose the sun's map is, `Post.sunFrom`: the renderer
`UseShadow` named until `UseSunShadow` gives another map, whose matrix is
then the caller's and is left alone by `Post.Render`.) The frame block is
one buffer for every `Render` of a `Begin`, so a held matrix lasts for
the frame: a later `Render` of the same `Begin` keeps a pass an earlier
one holds put off and reads the same map, and only a map declared lost
in between (`InvalidateShadows`) is drawn, with the frame's own matrix
written back.
`ShadowStats` reports each Render: passes, reused, redrawn, deferred,
forced, the limit, the longest wait and its bound, the depth draws
recorded and left, and which passes. Nothing of it allocates, the write
of a held matrix included (`Queue.WriteBlock`). A signature holds what
is drawn into a map and nothing of where the frame keeps it (2026-12-24):
a material draw's hash has its mesh, instance count, matrices, palette
and mask material but not its base in the instance buffer, and a pass
sums the hashes of the draws in its volume, since a depth map is the
same for any order of the same draws. A caster that appears or leaves
therefore redraws the passes whose volume holds it and no other (it
redrew every pass, by moving the later draws' places). Open: the
limit counts passes, not their cost; maps are not split into a static and
a moving layer, so one moving caster still redraws the rest of its maps
(in the slice the walker never stands still, so the sun's pass and its
lamp's are dirty every tick, and a limit of 1 makes them take turns); no
quality tier sets a limit; point lights cast no shadows; a lamp that
moves every frame is outside the limit every frame (its slot's matrix
changed), so lamps would need an identity beyond their place in the
frame's list for a budget to reach them; a skinned caster's posed bounds
are worked out per draw per frame (3.3 to 3.5 µs a draw of a 64-joint
figure, docs/3d.md).

*Status (2026-11-23):* `Material.Splat` (a `SplatLayer`) blends a second
texture set — albedo, normal, ARM and their factors — over the material by the
surface's slope, for terrain that reads as grass on the flats and rock on the
steeps: `t = smoothstep(th − Softness, th + Softness, n.y)` with
`th = cos(SlopeDegrees) + (j − 0.5)·Jitter` (defaults 35°, 0.12, 0.12) and
every channel `mix(splat, material, t)`. The layer samples with the material's
own projection (UVs or triplanar, hex tiling alike); the jitter `j` is a
two-octave value noise over world XZ (`JitterFrequency`, 0.5 cells per metre)
in place of the blue-noise texture the CQB reference reads, so no texture is
added. Three more views in the material bind group (fallbacks when unset) and
two more vec4s per draw; a material without a layer skips the branch.

*Status (2026-11-23):* `Material.Macro` breaks up what stochastic tiling
leaves of a texture's repeat (its distinctive features recurring every tile):
the albedo, and lightly the roughness, vary by 1 ± Macro over a two-octave 3D
value noise at `MacroScale` metres (zero = 6; 3D, so walls and ceilings vary
as floors do, with no projection to pick), and a second sample of the albedo
at 0.213 of the scale is mixed in at Macro strength (Godot's dual-scale blend).
One more vec4 per draw; zero is off and draws exactly what it did
(`TestMaterialMacro`).

## 10. What else to steal from Qt / Godot / Unreal

| Source | Idea | Position |
|--------|------|----------|
| Godot | Node tree as the *authoring* model, even though storage is ECS | **Adopted (decided)** — see §4.1. Nodes are handles; data lives in GPU-sharable columns; users get per-object get/set, the GPU gets contiguous struct arrays. |
| Godot | Servers architecture (render thread owns its world; game thread sends commands) | Adopt at render module boundary: scene/ui produce command lists, render consumes — also exactly what wasm's single thread and WebGPU's recording model want. |
| Godot | Editor built with the framework itself | Adopt as a north star; it forces the UI toolkit to be real. Not before phase 4. |
| Godot | Import pipeline + `.import` cache, text scene files | Adopt (§9). |
| Godot | Headless mode | **Adopt early (decided)** — §8.1: offscreen-GPU and null-GPU backends + synthetic input + single-frame stepping. CI and AI agents drive and screenshot apps without a display. |
| Unreal | UHT codegen for reflection/metadata | Adopt — it's our `gfx gen` (§6.2). |
| Unreal | Render graph (RDG) | Adopt (§9). |
| Unreal | Hot reload of gameplay code | Adopt in dev via interpreter (§6.2). |
| Unreal | Blueprints | **Adopt the programming model, code-first (decided)** — see §6.3: event lifecycle, frame-synced latent actions, exposed-property metadata. The visual editor itself stays deferred; the code model keeps that door open. |
| Qt | Queued connections / single UI thread | Adopt (§3). |
| GPUI (Zed) | Hybrid immediate/retained: state lives in retained entities, the UI is a lightweight element tree rebuilt per frame by a render function | **Adopted (decided 2026-06-12)** for the ui module: state in Property-holding view objects, `Render() ui.Element` builds the tree each frame. Pairs with §3 — property reads during render can drive damage tracking later. |
| GPUI (Zed) | Tailwind-style fluent element API (`div().flex().gap_2().bg(...)`) | Adopt: `ui.Div().Row().Gap(8).Bg(...)` — Go method chaining maps 1:1. |
| GPUI (Zed) | Everything is a GPU quad: rounded corners, borders, shadows via SDF in one shader | Adopt for the 2D batcher's next iteration (the white-texture quad pipeline grows SDF params). |
| Qt | QML file hot-reload during development | **Done** — `gml.Watch` re-parses on save; build errors render as a banner instead of crashing. |
| Qt/QML | Anchors + declarative animation (`Behavior on x`) | **Done** — full anchor layout in `ui` (fill/centerIn/edge links, fixpoint iteration) and in gml markup; `Behavior`, `NumberAnimation` & friends, states/transitions over `core` tweens/springs. |

## 11. Main risks

1. **wgpu-native API churn** — the C header has historically moved; pin a
   release, wrap it once in `gpu`, regenerate bindings per upgrade.
2. **purego callback/struct-by-value edges** — prototype the wgpu adapter
   request + device callbacks *first* (phase 0 exit criterion).
   *Status: PASSED on Linux (2026-06-11)* — `gpu.Probe` loads wgpu-native
   v0.19.4.1 through purego, C→Go request callbacks fire, adapter/device/queue
   acquired headlessly with CGO_ENABLED=0.
3. **Android without cgo is the least-trodden path** — NativeActivity glue via
   purego should work (dlopen is there) but budget real time; gomobile fallback.
4. **Two profiles, one team** — UI toolkit and 3D renderer are each big. The
   layering keeps them independent so they can progress unevenly.
5. **XGo dependency health** — if it stalls, plain Go + codegen remains fully
   viable; XGo is additive, not load-bearing.

## 12. Roadmap

Web is first-class: **every phase's exit demo must also run in the browser**,
not only phase 0's.

- **Phase 0 — proof of skeleton** *(DONE 2026-06-12; Windows runtime check
  pending a real machine)*: core math + properties/signals + event loop;
  ffi; window on Linux & Windows; wgpu triangle on both; wasm triangle in
  browser. *Exit: same example runs on 3 platforms from one `go build`.*
- **Phase 1 — 2D** *(DONE 2026-06-12)*: render graph v0, 2D batcher (GPUI
  SDF quads + Gaussian shadows), text, ui widgets + layout + input + scroll
  + clip, the property system driving real UI; app.Headless host with
  Step/Inject (§8.1). *Exit met: examples/settings runs native + web and is
  driven + screenshotted headlessly (scripts/check.sh).* Deferred into later
  phases: gradients/per-corner radii (with theming), animation framework
  (with the QML slice), multi-flush renderer sub-allocation. *(Gradients and
  the animation framework have since landed — §9, §10.)*
- **Interlude — QML** *(DONE 2026-06-12, expanded through 2026-06-24+)*: the
  `.gml` declarative document format mapping onto the ui builders, with
  property bindings in markup and dev-time hot reload. *Delivered far beyond
  scope*: ~60 QML element types including Controls (buttons, inputs, ComboBox,
  SpinBox, Dial, ...), ListModel/Repeater/ListView/GridView, Loader + inline
  Component, a Canvas with an HTML5-style 2d context, States/Transitions,
  the QML animation types, Timer, Keys/focus, a floating overlay layer
  (Popup/Dialog/Menu/Drawer/ToolTip), StackView/SwipeView/TabBar navigation,
  and a JS-subset interpreter (arrow functions, template literals, `?.`/`??`,
  spread, `for...of`, object literals, user functions/closures). Proven by
  recreating 29 of the 30 feasible Zed GPUI examples in pure `.gml`
  (script/gml/check/QML-EXAMPLES.md). Known gaps: runtime ListModel mutation, `when`-based
  states, `textFormat: RichText`, Grid `rows`, two-axis Flickable.
- **Phase 2 — node tree + compute** *(DONE 2026-06-12, with deviations)*:
  node handles (§4.1), `gfx gen` v0 (`go generate`-driven WGSL layout
  codegen), GPU-shared pools. *Exit met: examples/particles integrates 1M
  particles in a compute shader from an ECS-seeded GPU column, native + web
  build.* Deviations: sparse-set columns instead of archetype tables, and no
  system scheduler yet (§4 status).
- **Phase 3 — 3D + Android** *(DONE 2026-06-13)*: forward PBR (Cook-Torrance)
  with shadow mapping, glTF loading, scene-tree-on-ECS, orbit camera, Android
  APK packaging. *Exit met: the cubes scene (PBR + shadows + hierarchy)
  renders on the API-36 Android emulator via Vulkan, the Duck renders on
  desktop, and the 3D path builds for web (on-screen web verify pending a
  non-headless browser).* Deferred: clustered forward+, GI, skinning, a
  native `.tscn`-style scene format.
- **Phase 4 — scripting & tooling** *(next)*: XGo integration, Blueprint-style
  task API (§6.3), hot reload of Go-level code, editor seeds. (The ui DSL
  originally slotted here shipped early as the QML interlude.) Also owed from
  earlier phases: the `mem` module (§7), systems/scheduler and archetype
  internals (§4), typed scene nodes (§4.1), the null-GPU headless backend
  (§8.1), and Wayland (§8).
- **Wishlist**: macOS/iOS `app` glue (rendering already works via Metal
  backend), TinyGo web builds, visual front-end over the §6.3 code model.

## 13. Decisions & open questions

Decided (2026-06-10):

1. **Authoring model**: node tree as the public API over GPU-sharable ECS
   columns (§4.1) — per-object get/set *and* struct arrays for render/compute.
2. **Annotations/codegen**: standard `go generate` + embedding markers +
   struct tags (§6.2); no invented comment dialect, no XGo fork.
3. **Blueprint**: adopt the programming model code-first (§6.3); no visual
   editor for now.
4. **Android**: minimum API 29; raise later if support improves.
5. **Web**: first-class citizen — wasm export for any app, demoed every phase;
   TinyGo kept as an option, not a requirement.
6. **macOS/iOS**: on the wishlist; WebGPU's Metal backend means only `app`
   glue is missing.
7. **Headless mode** (Godot-style): a standard `app` backend from phase 1 —
   offscreen/null GPU, synthetic input, frame stepping, screenshots — so CI
   and AI agents can drive any app without a display (§8.1).
8. **Import path**: `github.com/sushvibez/gfx/<layer>`, one module
   (2026-10-31; the per-layer modules under the original organisation path
   were collapsed for the open-source release so a single `go get` works).
9. **Open source from day one**, licensed Apache-2.0 (permissive with an
   explicit patent grant).
