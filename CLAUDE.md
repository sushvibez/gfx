# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What this is

A Go framework for 2D UIs (QML as the reference) and 3D (Godot as the reference), rendered through WebGPU, targeting Windows, Linux, Web (wasm, first-class) and Android — with **no cgo** (the only exception is Android's `NativeActivity` glue). `go build` is the whole build.

**DESIGN.md is the authoritative architecture document** — read the relevant section before working on a layer. Phases 0–3 of its roadmap plus the QML interlude are done; DESIGN.md carries per-section *Status (date)* notes marking where implementation deviates from the design (e.g. sparse-set ECS instead of archetypes, no `mem` arenas yet, no null-GPU backend). Trust those notes over the surrounding design prose, and update them when you close a gap. **TODO.md** is the open list; when something changes state, change the file in the same commit.

## Commands

One Go module (`github.com/sushvibez/gfx`) at the repo root, plus `examples/`, a second module that replaces the framework with `../` — run example commands from inside `examples`.

```bash
scripts/check.sh                      # the full CI sweep: gofmt, build+vet for
                                      # GOOS=linux/windows/js, layering test, all tests,
                                      # headless screenshot smoke (Git Bash on Windows)
scripts/check.sh smoke                # that sweep without the test suites (about 2 min); needs wgpu-native, as the next does
scripts/check.sh regression           # go test -short, both modules, on a GPU nothing else uses: every test not marked long(t) (about 3 min)
go test -run 'TestA|TestB' ./render   # a ticket's own tests each round; the four buckets: docs/headless-and-ci.md

go test ./...                         # every framework test
go test ./ui/...                      # one layer
go test -run TestName ./core/...      # single test
go test ./internal/layering/          # the downward-only import rule
cd examples && go test ./...          # the examples module
```

`check.sh` fails on unformatted files and requires both modules to build and vet on **linux, windows, and js/wasm** — keep platform-specific code behind build-tagged files so all three stay green. Recurring traps: `app.Window` methods must exist on every backend (x11_linux, win32_windows, web_js, android — add error-returning stubs or no-ops where a backend lacks a feature, as `NewChild` does on web and Android and `Hide`/`Show` on Android); GPU readback (`ReadTexture`/`ReadBuffer`) exists on js too (`gpu/readback_js.go`, awaiting `mapAsync`) but blocks, so it must not run inside a `js.FuncOf` callback, and the `shell` screenshot paths are still native-only with js stub files; a `main` package tagged `linux || windows` must tag *all* its files, or the js build sees a main package without `main`. Note `gofmt` import ordering: `github.com/sushvibez/...` sorts after `github.com/chewxy/...` and `golang.org/...` within a group.

CI (`.github/workflows/check.yml`) runs on every push to `main`, `board/**` and `task/**`, on pull requests, by hand, and once a day on `main`. Its `linux` jobs are `scripts/check.sh` whole, on Mesa lavapipe (software Vulkan), as seven jobs side by side (one matrix), because the `render` suite alone reached `go test`'s 50 minutes there in one job (1,395 to 2,758 s by the runner in 38 runs, 14 of them 2,527 s or more, and timed out at 3,000 s on `main` in run 52063691727, 2026-12-27; TODO.md has the measurements) against about 10 on a GPU (591 s on an idle laptop with an integrated GPU, 2026-12-23): `linux rest` is the sweep without `render`'s tests (`GFX_TEST_SHARD=rest/6`), and `linux render-1` to `render-6` are `render`'s tests, a share each (`GFX_TEST_SHARD=1/6` … `6/6`; a test's share is the FNV-1a hash of its name modulo 6, `internal/testshard`, so a new test moves no other; every job checks that the workflow's matrix is one split, `rest/6` and `1/6` to `6/6` each once (`GFX_TEST_SHARD_MATRIX`), and that the shares hold each test once, and each share that it ran what it was given). A run takes as long as its slowest share: 13 min 41 s measured (run 52068521663, 2026-12-27: the shares' jobs 5 min 36 s to 13 min 38 s, `go test` for `render` 291 to 767 s and 2,653 s in all; `rest` 7 min 31 s), where one test (`TestReviewG315R2BandBehindOtherMovers`, 407 s) is more than half of the slowest share. Locally the variable does the same (`GFX_TEST_SHARD=3/6 bash scripts/check.sh regression` is that share under `-short`, `rest/6` everything but `render`'s tests), and unset, as on a developer's machine, `check.sh` runs `render` once, whole. `go test`'s timeout is one package's and `check.sh` takes it from `GFX_TEST_TIMEOUT` for the framework (900s by default, for a GPU) and `GFX_TEST_TIMEOUT_EXAMPLES` for the examples (300s); the workflow sets 40m for a share (the slowest is to stay under half of it), 5m for the other packages and 15m for the examples, and ends a share's job at 50 minutes and `rest`'s at 35, so that a hung package is ended by `go test`, which names it, before the job is (the arithmetic is in the workflow's comments). Its `windows` job runs both modules' tests with no wgpu-native library. A failing run's summary page lists each failing package and test with the lines it printed (`internal/testreport`, which `check.sh` pipes `go test` through), or the stage of `check.sh` that failed; the whole output is the job's artifact (`check-linux-rest`, `check-linux-render-1` …, `check-windows`), also when the job was cancelled or ran out of time (the log is written as the output comes). A `linux` job's summary, of a passing run too, ends with the slowest tests (package, test, seconds), and the same times are printed into the job's log between `== test times (…)` and `== end of test times`, since the summary page is not read from a terminal: `check.sh` runs `go test -v` whenever a log or a summary is kept, and the report keeps `-v`'s other lines off the terminal. `gh run list --workflow check --branch <branch>`, `gh run view <id>` (the jobs and their ids), `gh run download <id>` read a run from a terminal, and a job's test times are `gh run view <id> --log --job <job-id> | cut -f3- | cut -d' ' -f2- | sed -n '/== test times (/,/== end of test times/p'`; `GFX_TEST_LOG` and `GFX_TEST_SUMMARY` make the same record of a local run (docs/headless-and-ci.md). A test that depends on the clock or on what a platform's FFI allocates has to hold on those runners too: Linux there is 4 cores of software rendering, and sleeps and timers on both run later than on a desk.

On Windows some machines' application-control policy blocks test binaries in `%TEMP%`; build them elsewhere: `go test -c -o build/x.test.exe ./render/fbx && (cd render/fbx && ../../build/x.test.exe)`.

### Running examples (native / headless)

Native runs need wgpu-native: `scripts/fetch-wgpu.sh` puts it at `build/wgpu/libwgpu_native.so` (`wgpu_native.dll` on Windows; override with `GFX_WGPU_LIB`). Some examples need `scripts/fetch-fonts.sh` / `scripts/fetch-assets.sh` (fonts, sample images, glTF samples, textures → `build/`); `GFX_FONT` / `GFX_CJK_FONT` override font paths, `GFX_TEXTURES` the material sets, `GFX_FBX_ASSETS` the rigged-character fixtures the FBX tests and `actor`/`actorblend` use (they skip without it).

Headless mode is first-class — every example can render offscreen and screenshot without a display:

```bash
cd examples
go run ./settings -screenshot /tmp/out.png
go run ./qml -file qml/gpui/hello_world.gml -w 600 -h 400 -screenshot /tmp/out.png  # run any .gml file
```

Other builds: `scripts/build-web.sh` (wasm), `scripts/build-apk.sh` (signed APK, no Gradle; needs `scripts/build-wgpu-android.sh` first; `GFX_APK_MODULE=. GFX_APK_PKG=./md/cmd/mdview` for a program outside `examples/`).

## Architecture

Strictly layered, downward dependencies only — enforced by `internal/layering` (a test over `go list`):

```
script (gml/.gml engine, gfx codegen)   examples
md (markdown parser, layout, ui element)
ui (widgets, ui/shell)      scene (node tree)
        render (render graph, 2D batcher, 3D, text, paths, gltf/fbx, pdf)
ecs ────┤
        gpu (WebGPU: wgpu-native via ffi natively, syscall/js on web; gpu/plat surfaces)      content (asset IDs, manifests, cooking, packages; content/stream)
app (window, input, lifecycle, headless backend)      physics (p3, p2, nav)     audio
ffi (purego / syscall / asm trampolines — the cgo replacement)
core (math, Property/Signal, event loop, animation; core/settings: saved settings; core/textbuf: a text while it is edited; core/folder: a folder's files; core/search: find and replace in them; core/dates: days as people write them)    mem (arenas, pools, handles — stub)
```

`content` has `gpu`'s rank in the test: it may import only the rows below that one (today it imports `core` alone), and `gpu` and `content` may not import each other.

Cross-cutting rules that shape most code here:

- **Properties & signals (`core`)**: `Property[T]` with automatic dependency tracking — `Get()` inside a binding closure records a dependency; `Set()` marks dependents dirty; bindings re-evaluate lazily once per frame in topological order. Single-owner threading (Qt-style): all properties/UI objects belong to the event-loop goroutine, no locks; other goroutines use `loop.Post`.
- **UI model (GPUI-style hybrid)**: state lives in retained view objects holding Properties; a `Render()` function rebuilds a lightweight element tree every frame using a fluent builder API (`ui.Div().Row().Gap(8)...`). 2D drawing is SDF-styled instanced quads.
- **`script/gml`**: the QML-compatible `.gml` markup engine — lexer/parser/JS-expression evaluator (`lex.go`/`parse.go`/`eval.go`/`js.go`) that builds ui element trees (`build.go`). The goal is running real QML files; `script/TODO.md` tracks the page-by-page parity review and `script/gml/check/QML-EXAMPLES.md` the findings log. Bindings re-evaluate per frame, mitigated by whole-document frame memoization: `Document.View()` returns the cached tree when `core.Revision()` and the geometry/scroll signatures are unchanged.
- **ECS + node tree**: the node tree is the public API; ECS columns are its storage. Entities/nodes are `{index, generation}` handles, never pointers. GPU-shared component types must be POD and match WGSL std430 layout — `script/cmd/gfx` (`go generate`) emits the WGSL structs plus compile-time offset/stride assertions.
- **GPU**: WebGPU is the only graphics API, WGSL the only shader language. The `gpu` package is a thin faithful mirror (explicit `Release`); convenience belongs in `render`. On web, batch work per JS-boundary crossing. `ffi/cmd/ffigen` (`go generate` in `gpu`) writes the typed wgpu stubs over the assembly trampoline.
- **Memory discipline**: arena memory (`mem`) is POD-only — no Go pointers inside; cross-references use `mem.Handle[T]`. Hot paths target 0 allocs/op. APIs take value types (`Vec3`, not `*Vec3`).
- **js/wasm has no threads**: anything parallel (ECS scheduler, renderer) must degrade to single-threaded as a scheduling policy, not a build variant.

`examples/internal/orbit` is the shared orbit camera; `ui/shell` is the window+renderer harness (`RunUI` for apps, `RunGame` for frame loops) and `gpu/plat` the per-platform surface glue. Per-area lists: `script/TODO.md` (the .gml engine), `md/TODO.md`, `physics/PLAN.md`, `docs/notes/sdf-ideas.md`.
