# Headless rendering and CI

Headless mode is a standard backend, not a build variant: any program built
on the framework can render offscreen, take synthetic input and be stepped one
frame at a time, so CI and automated agents can drive it and look at the
pixels. It needs the wgpu-native library (`scripts/fetch-wgpu.sh`) but no
display server, window system or GPU: a software adapter (lavapipe on Linux,
the D3D12 software adapter on Windows) is enough. The null-GPU variant
DESIGN.md §8.1 describes, where the `gpu` package accepts every call and draws
nothing, does not exist yet.

There are two headless paths in the tree, used for different jobs.

## The headless host: `app.Headless`

`app/headless.go` implements `app.Host`, the interface every windowing backend
provides, with no display at all:

| Method | What it does |
|---|---|
| `app.NewHeadless(app.Options)` | Creates a host of `Width` x `Height` (800 x 600 when zero). `X`/`Y`/`Positioned`/`Fullscreen` are recorded so tests can assert on placement. |
| `Step(fn func() bool) bool` | Runs exactly one frame; `false` once `Close` was called. |
| `EachFrame(fn func() bool)` | Runs frames back to back with no pacing until `fn` returns `false` or the host closes. |
| `InjectMouse(events ...app.MouseEvent)`, `InjectKey(events ...app.KeyEvent)` | Queue synthetic events; the next `MouseEvents()` / `KeyEvents()` drain returns them, exactly the stream a real backend produces. |
| `Click(x, y float32)` | A primary-button press and release at a point. |
| `Type(s string)` | A key-down per rune. |
| `Resize(w, h int)`, `Close()`, `Destroy()` | Change the reported size; request shutdown. |
| `Monitors()`, `Position()`, `Fullscreen()`, `SetFullscreen`, `MonitorIndex()` | One virtual monitor the size of the host, so monitor-aware code runs without a display. |
| `Size()`, `Scale()` (always 1), `SetCursor` (no-op), `Poll()` | The rest of `app.Host`. |

Pixels come from pairing the host with offscreen GPU rendering: create an
instance with `gpu.NewInstance(plat.LibPaths()...)`, request an adapter with
`inst.RequestAdapter(nil)` (no surface), a device, then
`device.CreateRenderTexture(w, h, gpu.FormatRGBA8Unorm)` as the frame target
and `device.ReadTexture(queue, target, w, h)` to read the RGBA bytes back.
`ui/headless_test.go` (`TestHeadlessHostDrivesApp`) is the end-to-end
example: it builds a `ui.UI` over a headless host, clicks a button and types
into a field through `InjectMouse`/`InjectKey`, steps one frame at a time,
and asserts on both the view state and the pixels read back.
`app/monitor_test.go` uses the host without any GPU to check that placement
options survive the trip.

## The screenshot runners: `ui/shell`

The examples do not go through `app.Headless`; the shell harness renders the
view straight into an offscreen texture (`ui/shell/screenshot.go`):

| Function | Use |
|---|---|
| `shell.ScreenshotUI(o Options, view func() ui.Element, path string)` | A plain view, the headless counterpart of `shell.RunUI`. |
| `shell.Screenshot(o Options, hooks Hooks, path string)` | With hooks (`Init`, `FrameStart`, `Encode3D` for offscreen 3D viewports); two frames are rendered when `Encode3D` is set so viewports get laid out first. |
| `shell.ScreenshotScript(o, hooks, step func(i int, u *ui.UI) (path string, more bool))` | A sequence of PNGs with input injected between them through `ui.UI.Click` / `Drag` / `Fling` / `Key`. |
| `shell.RunScript(o, hooks, spec, base string)` | The same driven by a text script (`spec` is the text or `@file`); step N writes `<base>-NN-<step>.png`. |
| `shell.ScreenshotGame(o, steps int, dt float64, update func(*Frame) bool, prep func(step int, in *Input), path)` | The game-loop sibling (`shell.RunGame` apps): step `steps` times at a fixed `dt`, script held keys through `prep`, write the last frame. |

How a capture is taken: the core clock is switched to a virtual clock
(`core.SetVirtualClock`) so animation time advances only in the settle loop,
never with wall time; pure-2D captures render with 4x MSAA
(`render.New2DMSAA`), 3D captures without. The frame is then advanced in
60 fps steps until no property revision or animation moves, up to a budget of
2.5 s of animation time (`GFX_SETTLE_MS`), so a page that is still tweening is
sampled at a known moment and a static page exits after a couple of frames.
The target is read back with `Device.ReadTexture` and written as PNG. Fonts
resolve exactly as in a window (`GFX_FONT` and friends apply).

Interaction scripts (`ui/shell/script.go`), one step per line, `#` comments:

```
click 120,60          press and release at a point
press 120,60          press and hold
move 200,60           move the pointer (hover states, drag tracking)
release 200,60        let go
drag 40,80 200,80     press-drag-release
fling 40,80 40,-60    flick with velocity (list momentum)
wheel 200,300 -120    scroll; a delta of 120 is one notch
key Enter             a named key, optionally ctrl+/shift+/alt+ prefixed
type hello            each rune as a key event
wait                  no input, just settle and capture
```

Each step advances a fixed 700 ms of animation time (`shell.ScriptStepSettle`)
before its capture, so an animation a step starts is sampled at the same
moment on every run. The runner is built for `linux || windows`.

Readback is native-only. On js the same functions exist but return an error
(`ui/shell/screenshot_js.go`, `ui/shell/game_screenshot_js.go`), so a
`-screenshot` run must be a native build.

## `-screenshot` in the examples

By convention an example registers `-screenshot out.png` and `-frames N`
and, when it needs anything beyond `ScreenshotUI`, keeps its screenshot code
in a `screenshot_native.go` / `screenshot_js.go` pair so the js build stays
green (`examples/kitchensink`, `settings`, `cubes`, `model`, `materials`).
`examples/cubes/screenshot_native.go` shows the fully manual version for a 3D
scene: instance, adapter, device, a colour and a depth texture, one
`render.Renderer3D` frame, `ReadTexture`, `png.Encode`. The `qml` example adds
`-script` (a text script or `@file`) for a scripted pass and `-w`/`-h` for
the size.

```bash
cd examples
go run ./settings -screenshot out.png
go run ./qml -file qml/gpui/hello_world.gml -w 600 -h 400 -screenshot out.png
go run ./qml -file qml/gpui/popover.gml -screenshot shots.png -script @steps.txt
go run ./cubes -screenshot out.png
go run ./kitchensink -frames 120      # windowed, but exits deterministically
```

The catalogue in [getting-started.md](getting-started.md) lists which flags
each example takes. `counter`, `triangle`, `particles` and `devcheck` only
have `-frames`.

## Tests

Tests that need a GPU find wgpu-native the same way the examples do: a
`wgpuLib(t)` helper (`ui/ui_test.go`, `ecs/gpu_test.go`, the render tests)
returns `GFX_WGPU_LIB` or `../build/wgpu/<name>` and calls `t.Skip` when
neither exists, so `go test ./...` passes on a machine without the library
and simply covers less. With the library present the suite renders for real:
`ui/headless_test.go` drives an app through the headless host,
`ecs/gpu_test.go` round-trips a column through a compute shader,
`render/renderer2d_test.go` and `render/gpuskin_test.go` draw and read back.
Tests needing optional assets (`GFX_FBX_ASSETS`, `GFX_QML_CORPUS`, the glTF
samples from `scripts/fetch-assets.sh`) skip the same way.

```bash
go test ./ui/...                       # one package tree
go test -run TestHeadlessHostDrivesApp ./ui/
cd examples && go test ./...           # the examples module
```

## Test buckets

The checks are run in four buckets, by when each is due (decided
2026-12-23). The first three are run on a developer's machine, which has a
GPU; the fourth is CI's.

| Bucket | When it is run | Limit | What it is |
|---|---|---|---|
| Point | every round of a ticket | 1 to 5 s a test, longer only where the feature needs it | the ticket's own tests, by name (`go test -run`) |
| Smoke | when the reviewer has passed the ticket | 5 minutes in all | `scripts/check.sh smoke`: gofmt, build and vet for linux, windows and js in both modules, the layering test, gml diagnostics, the screenshot smoke; no test suite |
| Regression | when the reviewer has passed the ticket | 5 minutes in all | `scripts/check.sh regression`: every test that is not marked long, both modules, on a real GPU (`go test -short`) |
| Full | on CI: every push, every pull request, and once a day on `main`; one run may cover several tickets | 1 hour | `scripts/check.sh` (the same as `scripts/check.sh full`): everything, the long tests too |

The commands are the same on Windows (in Git Bash) and on Linux, from the
repository root:

```bash
# point: the ticket's tests by name, in the package that holds them
go test -count=1 -run '^(TestPostWarmDefaultLook|TestPostTAAConverges)$' ./render

# smoke and regression: once the reviewer has passed the ticket
bash scripts/check.sh smoke
bash scripts/check.sh regression

# full: CI runs it; by hand it is the script with no argument
bash scripts/check.sh
```

- **The GPU library.** The tests and the smoke look for wgpu-native in
  `build/wgpu/` (`scripts/fetch-wgpu.sh`: `wgpu_native.dll` on Windows,
  `libwgpu_native.so` on Linux) or at `GFX_WGPU_LIB`. A worktree or a
  copy without its own `build/` names another's: `GFX_WGPU_LIB=C:/path/to/build/wgpu/wgpu_native.dll bash scripts/check.sh regression`.
  **Without the library `smoke` and `regression` do not start**: each ends
  at once with status 3 and the reason, because a run in which the
  screenshots and every GPU test skipped would be read as one that
  rendered. `GFX_ALLOW_NO_GPU=1` is for a machine that has no GPU and
  wants the rest: the bucket then runs, and says first and last that the
  GPU tests and the screenshots were skipped and that it was not the
  bucket. A `GFX_WGPU_LIB` that names no file is refused in both, whatever
  else is set. `full` is not changed by any of this: it runs without the
  library and covers less, which is what CI's Windows job does.
- **A GPU to itself.** The limits, and the times below, are for a machine
  whose GPU no other program is using. A regression run beside a program
  that draws (an editor left open, a game, a second test run) can be red
  for no fault of the tree: `gpu`'s `TestTimestampPasses`, which counts
  the frames a timing query returns, failed in 16 of 38 runs while an
  editor was drawing on the same GPU, and in 2 of 20 starts of a
  regression run with that editor at about a tenth of the GPU; it passes
  on a free one. So look before
  blaming the tree. On Windows, Task Manager's GPU column, or the 3D
  engine's use over all processes in percent (a few percent is the
  desktop):
  `powershell -NoProfile -Command "((Get-Counter '\GPU Engine(*engtype_3D)\Utilization Percentage').CounterSamples | Measure-Object CookedValue -Sum).Sum"`.
  On Linux, `intel_gpu_top`, `radeontop` or `nvidia-smi`. Then run the
  failing test again by name.
- **Windows.** Where the application-control policy blocks test binaries
  in `%TEMP%`, build the point bucket's binary elsewhere: `go test -c -o build/render.test.exe ./render && (cd render && ../build/render.test.exe -test.run '^TestName$')`;
  for the script, `GFX_TEST_FLAGS=-ldflags=-s`.
- **Linux.** The limits are for a GPU with its own Vulkan driver. On
  software Vulkan (lavapipe, which is what WSL and CI have) the same
  commands work and take several times as long: `render` alone needs 35
  minutes there for the full bucket, so `GFX_TEST_TIMEOUT` has to be set.

Measured on a laptop with an integrated Intel GPU and 16 logical cores
(Windows 11, 2026-12-23, build cache warm): smoke 1 min 14 s to 2 min
15 s over four runs, the slower two with another program on the GPU or
the GPU not looked at; regression 2 min 27 s to 3 min 15 s over eight, of
which `render` takes about two minutes (107 to 122 s: 487 tests pass, 38
skip). The full `render` suite took 358 s and 390 s there the same day,
and 546 s and 591 s in earlier runs. With another program drawing on the
GPU the same `render -short` took 371 s, and tests of 3 to 4 s took 10 to
33.
`check.sh` prints how long a bucket took as its last line but one, with a
word when smoke or regression is past its five minutes; it does not fail
for it, because a busy machine or a cold build cache is slower through no
fault of the tree.

The regression bucket tests four packages at a time (`go test -p 4`), not
one a core as `go test` does by itself: with sixteen test binaries linking
and running at once, tests that depend on the clock or open a GPU device
failed on the laptop for no fault of their own (`audio`'s
`TestReviewCI334LateJudgedByLongWrites`, `gpu`'s
`TestWriteTextureBandsChunks`). Four costs no time, since `render` alone
takes most of the run, and it is what CI's four cores give the full
bucket. `GFX_TEST_FLAGS=-p=N` changes it. Both tests have been changed
since: the audio test is judged beside a control device, as `TestStats`
is, and passed 20 times of 20 at the start of such a run; `gpu`'s helpers
now say why a device did not open, which that one failure did not.
`audio`'s `TestWinmmRecoversFromAStall` is the one test still known to
fail beside other packages (board issue #338); it is long as well, so the
regression bucket does not run it.

### Long tests: the 5 second rule

**A test that takes 5 seconds or more is long**, and its first statement
is `long(t)`, its package's own helper, in `long_test.go`:

```go
func long(t *testing.T) {
	t.Helper()
	if testing.Short() {
		t.Skip("long: runs in the full bucket")
	}
}
```

So `-short` is the regression bucket and no `-short` is the full one, in
`check.sh` and in any `go test` run by hand.

**How the time is taken**, so that two people get the same answer:

1. *The figure* is the one `go test -v` prints for the test
   (`--- PASS: TestName (4.21s)`) in a run of its whole package, tested
   alone, as the regression bucket runs it:
   `go test -short -count=1 -v ./render`. That is what the test costs the
   bucket, after the tests before it have opened the device and compiled
   what they share. A test that is marked already is timed by the same
   command without `-short`, or with its mark taken off in your tree.
2. *Three runs that count.* A run counts when the machine was quiet:
   - No other program is using the GPU: sample it before each run (the
     command under "A GPU to itself"; under a tenth).
   - The package took what it takes. On the reference machine, the laptop
     these times are from (integrated Intel GPU, 16 logical cores),
     `render` with `-short` takes 110 to 130 s. The sample before a run
     does not see what happens in it: on 2026-12-23 three runs took 141 to
     146 s with the GPU at 1 to 8 % before and after each, every test a
     fifth slower, and half an hour later the same tests took 122 s. Such
     a run does not count. On another machine, three runs that agree
     within a tenth.
   - Not the first run of a test binary under a new name. After
     `go test -c -o build/other.test.exe`, `render -short` took 297 s the
     first time and 203 s the next two, and a test of 3 s took 19: every
     shader was compiled afresh, as if the driver kept its compiled
     shaders by program name (seen twice, not looked into).
3. *The median of the three decides.* 5.0 s or more: long. Under 4.0 s:
   not long. From 4 to 5 the test keeps what it has: a marked test stays
   marked, an unmarked or a new one unmarked. Times vary by a fifth from
   run to run on a quiet machine, and a mark that comes and goes is worse
   than either answer.
4. *A shortcut for a new test:* run by name, alone
   (`go test -count=1 -v -run '^TestName$' ./render`), and under 4 s, it
   is not long, and the three runs are not needed. By name a test also
   pays for the device and the first use of what it draws with (2 to 6 s
   in `render`), so that figure is too high, never too low. Its second
   figure with `-count=2` leaves that out and is the one to watch in the
   point bucket; it is not the rule's, because a second pass in one
   process is not always the same test (one that uses no GPU took 4.6 s
   and then 7.0).
5. *The first test of a binary to open the GPU* pays for the device and
   the first renderer, 2 to 6 s in `render` (`TestAllocsFrame3D`: 0.06 to
   0.11 s on a second pass). That is not its own time, and marking it
   would hand the cost to the next test, so it is not marked for it.

`grep -rn 'long(t)' --include='*_test.go' .` lists the long tests: today
(2026-12-24) 25 in `render` (the long temporal anti-aliasing runs,
`Post.Warm` on four devices, the exact shader-module counts, the path
cache and tessellation corpora, the effect toggles), `audio`'s
`TestWinmmRecoversFromAStall`, seven of `examples/slice`, three of
`examples/fps` and one of `examples/sceneeditor`. A few older tests skip
under `-short` with words of their own, for the same reason, and stay as
they are: `TestSliceDesignerWorkflow`, `TestPackagedRouteRuns` and the
three tests of `script/cmd/package` cook, build and launch a program, and
`TestBudgetDefault` and some light-cluster tests leave out their slowest
part.

The rule as applied on 2026-12-23. Nine of `render`'s marked tests are
near the line (3.8 to 7.2 s in the morning's runs of the whole package on
a quiet machine, 3.7 to 5.5 s when the reviewer ran them by name); none
was under 4 s in every run, so all nine keep their marks. Three tests of `examples` that
were not marked took 4.1 to 8.0 s in eight runs of their packages, with
medians of 5.1 to 5.4 s, and are marked now (`TestSliceRouteNod`,
`TestSliceCullRoute`, `TestReviewG05CheckpointCapturesAreDecodable`). Two
tests stay in the regression bucket in the band or over it, because each
is the bucket's last test of what it holds and nothing shorter can stand
in for it: `examples/fps`'s `TestBenchRendered` (3.5 to 5.6 s, median 4.7:
the rendered bench) and `render`'s
`TestReviewG315R2PlainDrawBandWithVectorsBound` (4.1 to 4.5 s on the quiet
machine, 4.8 to 5.6 on the slow one: the band behind other movers).

For a new test:

- Write it to take well under 5 seconds: a few frames, a small target, one
  device. It is run in every round of its ticket and in every regression
  run after it. A device of its own with nothing in its caches costs 2 s
  on the laptop before the test has done anything (`freshPostRig`): share
  one where the test does not count what is built.
- If the feature needs longer (a history that has to settle over 48
  frames, a device of its own for every case), mark the test long, and
  then see that the regression bucket still touches the feature. If every
  test of it is long, add a short one beside the long one, with assertions
  that can fail; do not shorten the long one or loosen its bounds to make
  it fit. Where nothing shorter can be written (a route that has to be
  walked whole), either keep the test in the bucket and say so at its
  head, or mark it and add the feature to the list below.
- A test of 1 to 5 seconds stays in the regression bucket. If the bucket
  goes past its five minutes, the slowest of those are the next to be
  marked, a feature's last short test excepted.

### What the regression bucket keeps of a long test

A short test beside a long one holds less than the long one, and the
difference is written here so that nobody reads the short one as cover
for the long one's ground.

| Long | In the regression bucket | Held by the long test only |
|---|---|---|
| `TestPostWarmLeavesNothingToBuild` (four devices, both looks) | `TestPostWarmDefaultLook`: the default look on one device, whose frames after `Warm` build nothing | Seven of `Warm`'s nine branches and all of `WarmTraced`'s: the default look turns on the bloom chain, the eye and ambient occlusion only, and the rig's frame has no traced term. With the motion pass taken out of `Warm`, or the sheen out of `WarmTraced`, the short test passes |
| `TestShaderModulesCompileOnce` | `modulesSharedOnDevice`, at the end of `TestPostWarmDefaultLook`: a second renderer of a device compiles no module, `Warm` compiles fewer modules than it builds pipelines, a second `Post` builds nothing. With the cache made to miss, the `-short` run fails there | The exact counts (7 pipelines from 2 new modules for the skinned variants), `PipelineCounts`, `WarmAll` |
| `TestPostTogglesEffects` (sixteen cases, one effect each) | `TestPostTogglesEverything`: every effect turned on and off together draws, to the bit, what a `Post` with every target made up front draws (lazy against eager) | That a toggled effect gives the picture of one that was always on, effect by effect. The short test compares with "always on" by a mean of 8 levels, which only auto exposure of the fifteen effects would move by leaving it out |
| `TestTAAFramesMovers`, `TestTAAFramesCutout`, `TestPostTAAMovers`, `TestPostTAAVelocity` | `TestTAAFramesFirstFrames`: the skinned figure and the cut-out cards, sixteen frames, held to the long runs' bounds; `TestPostTAAVelocityStaticScene`, the `TestVelocity*` tests, `TestMoverCoversSkinnedModel` | The box, frames 16 to 47, what builds up late |
| `TestTAAFramesPan`, `TestTAAFramesWirePan` | `TestPostTAAPan`, `TestTAAFramesWire` (a still camera) | Wires in a pan |
| `TestTAAFramesTranslucent` | nothing | Glass and smoke under temporal anti-aliasing |
| `TestPathCacheIdentical`, `TestTessellationIdentical` | `TestPathRenderIdentical` (four frames against the old tessellation, byte for byte), `TestPathCacheRefreshesOnMutation`, `Settles`, `Bounded` | The wide corpus |
| `TestReviewG312R2ScratchDoesNotGrow` | the other `TestReviewG312*` | That the light clusters' scratch memory does not grow |
| six `TestReviewG315*` | `TestReviewG315R2PlainDrawBandWithVectorsBound`, `TestPostTAATeleport`, `TestVelocityTeleported`, `TestPostTAADisocclusion`, `TestPostTAADisocclusionStill`, `TestPostTAAConverges` | The reviewer's own scenes of each |
| `audio`'s `TestWinmmRecoversFromAStall` | nothing | That the Windows sound device comes back from a stall (below) |
| `examples/fps`'s `TestFPSReportDeterministic`, `TestFPSReportGPUTimingOff` | `TestFPSReportFile`, `TestFPSTraceReplay`; `gpu`'s `TestTimestampPasses` one layer down | The report's determinism |
| `examples/fps`'s `TestReviewG05CheckpointCapturesAreDecodable` | `TestBenchRendered`: the same rendered bench, seven frames and a trace written | That the captures decode at 1024 by 640 under their checkpoints' names, with draw telemetry in the trace |
| `examples/slice`'s `TestSliceRouteNod`, `TestSliceCullRoute` | `TestSliceRoute`; `render`'s own tests of animation layers and of frustum culling | The nod on the slice's route; the route's picture with culling and without |
| `examples/slice`'s `TestSliceShadowBudget` (the route to tick 300 three times: no limit on the shadow maps redrawn a frame, a limit of 1, of 2; a device for each walk; 7.8 to 8.2 s on 2026-12-24 with an editor at 12 to 13 % of the GPU, 11.1 to 11.5 s in the review of G3-13) and the reviewer's `TestReviewG313SliceMidRoute` | `TestSliceShadowBudgetStart` (2.7 to 2.9 s in the same runs): the first 60 ticks at a limit of 1 and without one, both walks on one device. The slice's `-shadow-budget` reaches the renderer, no frame draws more than the limit or puts a pass off past the bound, the walker's two passes take turns (30 frames each of 60), the depth draws are about half the unlimited walk's, and once the walker stands the picture is the unlimited one's. With the flag not passed on, with a limit that puts nothing off, or with a deferred pass never drawn again, it fails. `render`'s `TestShadowBudget*`, `TestShadowCasterElsewhere` and the short `TestReviewG313*` hold the renderer's side | The checkpoints at the doorway and in the yard under a limit; cells streaming in and out with lamps over them (the other three lamps' maps drawn 3, 2 and 2 times); a limit of 2; a walk on a device of its own under a limit; the reviewer's pictures in mid-route with a pass deferred |
| `script/cmd/package`'s three tests, `TestSliceDesignerWorkflow`, `TestPackagedRouteRuns` (older `-short` skips) | nothing of packaging | Cooking, building and launching a packaged program |
| `examples/sceneeditor`'s `TestEmitterEditedSavedCookedPackagedReplayed` (the editor's edit and save, two cooks, `script/cmd/package`, the installed slice's route twice; 11.3 s on 2026-12-24) | `TestEditorEmitterEditSaveUndo` (the edit and the saved source), `render`'s `TestEmitterCooker` (the cook, incremental, into a package's file list and out of its pack), `examples/slice`'s `TestSliceEmitter` (the slice runs the emitter its cooked content holds) | The links between them: that the file the editor saves is the one the cook takes and the installed program runs |
| `examples/slice`'s reviewer tests `TestReviewG330TwoSlicesOneRenderer` (three slices on two devices, 6.3 s) and `TestReviewG330EmitterTickIsTheRoutes` (four walks to tick 300, a device each, 12.1 s; both on 2026-12-24) | `TestSliceOwnsItsEmitter` (3.1 s: two slices on one renderer, a release gives the slots back and leaves the other running); `TestSliceEmitter` (the emitter at route tick 150 against the CPU rule, a frame drawn every tick) | A slice on a new renderer after the first renderer was released; the emitter's tick and slots when frames are drawn every third tick, every twentieth, or never |

### Where the long tests run

Only in the full bucket, which is CI: on the Linux runner, on software
Vulkan. The Windows runner has no GPU, so every GPU test skips there, long
or not. **The long tests therefore do not run on Windows with a real GPU
unless someone runs the full bucket there**: `bash scripts/check.sh` on a
Windows machine with a GPU, or the long tests of the area by name, without
`-short` (`go test -count=1 -run 'TAA' ./render`). Windows with a real GPU
is otherwise covered by the regression bucket on a developer's machine and
by nothing else. A ticket that changes what the long tests hold (temporal
anti-aliasing, motion vectors, `Post.Warm`, the path cache, the fps
report) should have them in its point bucket on such a machine.

**One long test runs nowhere on CI.** `audio`'s
`TestWinmmRecoversFromAStall` is Windows-only (`winmm_windows_test.go`)
and plays to the real sound device, skipping where there is none. So it
does not run in CI's Linux job, and nobody has shown that it runs in the
Windows job, whose runner is not known to have a sound device: it runs
only where someone runs the full bucket, or the test by name, on a Windows
machine with sound. It is also the one test still known to fail when other
packages are tested beside it (board issue #338), which is the second
reason it is not in the regression bucket.

## `scripts/check.sh`

One script runs the smoke, regression and full buckets (above): `scripts/check.sh smoke`,
`scripts/check.sh regression`, and `scripts/check.sh full` or no argument
for the full sweep, which is what CI runs (as seven jobs: `GFX_TEST_SHARD`,
below). Any other argument, an empty
one or a second one is an error: the usage line and status 2, before
anything runs. `smoke` and `regression` end with status 3, before
anything runs, on a machine without the wgpu-native library (Test
buckets, above; `GFX_ALLOW_NO_GPU`). It runs from the repository root in
bash (Git Bash on Windows) and stops at the first failing stage, with
status 1. The stages, in the order the full bucket runs them; smoke is all
of them but `tests`, regression is `tests` alone, with `-p 4 -short`:

| Stage | What it does | Fails when |
|---|---|---|
| `gofmt` | `gofmt -l .` minus `build/` | Any file is unformatted |
| build+vet | `go build ./... && go vet ./...` for the root module and `examples/`, for `GOOS=linux`, `GOOS=windows` and `GOOS=js GOARCH=wasm` | Any platform does not build or vet: platform code must live behind build tags, `app.Window` methods must exist on every backend, and js needs stubs for readback |
| layering | `go test ./internal/layering/...` | A package imports a layer of equal or higher rank (`core`/`mem`/`ffi` 0, `app`/`physics`/`audio` 1, `gpu` 2, `ecs`/`render` 3, `scene`/`ui` 4, `md` 5, `script`/`markdown` 6), or a top-level directory is missing from the rank table |
| tests | `go test -short=false -count=1 -timeout … ./...` in both modules (the timeout is one package's: `$GFX_TEST_TIMEOUT` for the framework, `$GFX_TEST_TIMEOUT_EXAMPLES` for the examples), the output passed through `internal/testreport`, which drops the `no test files` lines. Both modules are tested whatever the first one's result. `-short=false` is `go test`'s default, said aloud so that a `-short` in `GOFLAGS` or `GFX_TEST_FLAGS` cannot make the full bucket the regression bucket without a word; regression says `-p 4 -short` in its place. A run that keeps a record (`GFX_TEST_LOG`, `GFX_TEST_SUMMARY`, below) says `-v` too, for the tests' times | Any package fails: `go test`'s own exit status and the report's both count |
| screenshot smoke | `go run ./settings`, `./kitchensink`, `./frost` and `./controls -screenshot` into a temp dir (`frost` covers the offscreen-layer path, a second render pass), then the two parity fixtures. Each program is ended after `$GFX_SMOKE_TIMEOUT` | A program fails or does not end, or a PNG is missing or empty. Skipped with a message when neither this platform's library in `build/wgpu/` (`libwgpu_native.so`, `wgpu_native.dll` or `libwgpu_native.dylib`; another platform's file does not count) nor `GFX_WGPU_LIB` exists: in `full`, and in `smoke` when `GFX_ALLOW_NO_GPU` let it start |

Three variables bound the run, in every bucket that has the stage. A
bound that is too short fails a run that would have passed, so they do
change the result:

| Variable | What it does |
|---|---|
| `GFX_TEST_TIMEOUT` | `go test`'s `-timeout` for the framework module, which is one package's time, not the run's. 900s by default, for a real GPU: `render`, the slowest package by far, takes about ten minutes there (591 s on an idle laptop with an integrated GPU, 2026-12-23) and about 44 on software Vulkan (2,626 s, 2026-12-25), where the workflow splits it (`GFX_TEST_SHARD`, below) and sets 40m for a share and 5m for the other packages. |
| `GFX_TEST_TIMEOUT_EXAMPLES` | The same for the examples module. Unset, it is `GFX_TEST_TIMEOUT` when that is set, else 300s (the slowest examples packages took 300 s each on software Vulkan on 2026-12-25). The workflow sets 15m. |
| `GFX_SMOKE_TIMEOUT` | The time one program of the screenshot smoke gets (a number with `s` or `m`; 300s by default; they take seconds). `timeout` ends the program together with its `go run`, and the stage fails naming it. Where coreutils' `timeout` is not on the path (macOS without coreutils, a Windows shell that finds `timeout.exe` first) the programs run unbounded. |

One lets `smoke` and `regression` run on a machine without a GPU:

| Variable | What it does |
|---|---|
| `GFX_ALLOW_NO_GPU` | Set to anything, it lets `smoke` and `regression` start with no wgpu-native library. The screenshots and the GPU tests are then skipped, and the run says so in its first line and again before its last two. It does not excuse a `GFX_WGPU_LIB` that names a missing file, and `full` does not read it. |

Two more make a record of the run. A run passes or fails as it would
without them, with one exception: a log or a summary that cannot be
written fails the run (`smoke`, which writes to the summary only when a
stage fails, tries it before its first stage).

| Variable | What it does |
|---|---|
| `GFX_TEST_LOG` | A file (absolute path) that every stage's whole output is appended to as it comes, so a run that is killed leaves what it had printed. Of the tests it has every test's lines, those that passed too. |
| `GFX_TEST_SUMMARY` | A Markdown file that gets what failed: for the tests, each failing package and test with the lines it printed, a timeout with the tests that were running, a package that did not build with the compiler's lines; for any other stage its name and last 40 lines. For the tests it also gets, when they pass as when they fail, where the time went (below). `$GITHUB_STEP_SUMMARY` when unset, which is how a run on GitHub gets its summary page. |

With either set the tests run under `go test -v`, which is the one way
`go test` prints each test's time (`-json` turns `-v` on too). The
report holds back what `-v` adds (`-quiet`), so a package that passes is
its `ok` line, as before; a package that fails prints everything, its
passing tests too, where without a record it prints the failing tests
alone. After each module's packages the report prints the tests' times
(`-times`, below). Under `-v`
`testing.Verbose()` is true; nothing in the tree does more for that than
log a line. (Five tests of `render` wrote the picture they had judged to
the temporary directory under `-v` until 2026-12-25. They do it under
`GFX_TEST_PICS=1` now, with or without `-v`.) With neither variable set
nothing is different from before: no `-v`, and the output is `go test`'s
own.

The summary of the tests then ends, for each module, with the tests'
count and the slowest of them:

```
Tests: 633 ran and 50 were skipped, in 2m52s by their own times. The 25 slowest took 1m23s of it:

| Seconds | Package | Test |
|---:|---|---|
| 6.38 | `github.com/sushvibez/gfx/render` | `TestReviewG315R2PlainDrawBandWithVectorsBound` |
| 5.48 | `github.com/sushvibez/gfx/render` | `TestReviewG312R2BuildAtCorners` |
…
```

(`render` under `-short` on the laptop, 2026-12-25, with other programs
on its GPU.) Under the table, folded, is every test of 1 s or more as
`seconds package test` lines, 1,000 of them at most: enough to add up any
set of tests from the page, which is what a split of a package over
several jobs is worked out from.
The times are `go test`'s own, of tests and not of their subtests (a
subtest's time is inside its test's); a test that failed or was skipped is
marked. What this costs, measured on the laptop the same day: `render`'s
`-short` run prints 2,585 lines (206 KB) under `-v` where it printed one,
so the log of a full run of both modules (about 2,100 tests) is estimated
at 1 to 2 MB, not yet measured; a module's part of the summary grows by
3 KB for the table and, with the list, by 137 KB at most (measured: a
module of 1,200 tests of a second or more with names as long as the
tree's longest, of which the list holds 1,000), against the 1 MiB GitHub
allows a step's summary.

Past 1 MiB GitHub shows nothing of a step's summary, and what fails every
test of every package would pass it (50 packages of 60 failing tests with
12 lines each are 5.1 MB written whole). So the report keeps the file
under 900 KB, counting what is already in it (both modules and a failing
stage write to the one file): a part that would not fit shows less of
each failure, in steps, until it does. Each failing test first has 8 of
its lines, then 3, then 1, then its name alone; then a failing package
has its first 10 failing tests named and the folded list of the tests'
times is left out; and at last a failing package has its name and the
number of its failing tests. A part that was shortened says so under its
heading, with what was cut, and a part always has 8 KB, whatever the file
already holds. The log, which is the job's artifact, has every line.

The same times are printed, as plain text, after each module's packages,
because GitHub keeps a step's summary on the run's web page and nowhere a
terminal reads (the check-run API returns none for an Actions job, and a
passing job uploads no log), while what is printed is in the job's log:

```
== test times (tests -short (render, shard 2 of 4))
Tests: 153 ran and 10 were skipped, in 55.0s by their own times. The 25 slowest took 47.5s of it (seconds, package, test):
6.87 github.com/sushvibez/gfx/render TestNilMaterialDrawsShareOne
4.31 github.com/sushvibez/gfx/render TestReviewG330ValidExtremesFrameWork
…
== end of test times
```

One list, slowest first: the 25 slowest, and after them every other test
of 1 s or more (the first line then says how many those are and what the
rest took), 1,000 lines at most. On GitHub the lines stand in a
`::group::`, which the job's page folds. To read them from a terminal
(`gh run view <id>` lists the jobs with their ids):

```bash
gh run view <id> --log --job <job-id> | cut -f3- | cut -d' ' -f2- |
  sed -n '/== test times (/,/== end of test times/p'
```

One splits the tests over several runs. It is for CI, where `render`
alone is too slow for one job (On GitHub, below); unset, which is how a
developer's machine runs the script, nothing is split, and `render` is
tested once, whole, with every other package:

| Variable | What it does |
|---|---|
| `GFX_TEST_SHARD=i/n` | In `full` and `regression`: this run is shard `i` of `n` (1 to `n`) of `render`'s tests and nothing else of the bucket. Three stages: `render`'s tests are listed (`go test -list '.*' ./render`) and the `n` shards checked to hold each of them exactly once; the shard's tests run, chosen by a `-run` pattern of their names (`^(TestA|TestB|…)$`), under `-v` whatever else is set; and the tests whose verdicts the report read are checked to be the shard's, each once and no other (a test that skips itself has a verdict; one the pattern failed to choose has none). |
| `GFX_TEST_SHARD=rest/n` | The bucket as it is, but for `render`'s tests, which it leaves to the `n` shards and says so in its first line, before the tests and in its last lines. Before the tests it makes the same check that the `n` shards hold every listed test once. `go test` is given the framework's packages by name, all but `render` (its subpackages, `render/gltf` and the others, are tested here). |
| `GFX_TEST_SHARD_MATRIX=file` | With either: the file that says which runs there are (the workflow), which the first stage then checks to be one split in `n`: a `shard:` line for `rest/n` and for each of `1/n` to `n/n`, once each. The workflow sets it; unset, as by hand, the runs are whichever are typed, and nothing checks that they are all there. |

`rest/n` and `1/n` to `n/n`, run side by side, are the bucket: every test
once. Which shard a test is in is a function of its name and `n` alone,
the 32-bit FNV-1a hash of the name modulo `n` (`internal/testshard`), so
the runs agree without talking to each other, and a test that is added or
removed moves no other. Examples and fuzz targets are shared out like
tests, by name (`render` has neither today); benchmarks are in no shard,
since `go test` does not run them without `-bench`; subtests stay with
their test, since the pattern has no `/`. Anything else in the variable
(`2`, `0/4`, `5/4`, `rest`, `01/4`, a space) ends the script with status 2
before anything runs, and so does the variable with `smoke`, which runs no
test. A list with no test in it, a shard that would have none, and a
`render` that `go list ./...` does not name each fail the first stage:
nothing runs on a guess. So does a list with a line that is neither a
name, nor `go test`'s `ok` line, nor empty: something printed to standard
output before the names were listed (an `init`, a `TestMain`), and if it
printed with no newline the first name stands at the end of that line,
where it would be in no shard. The stage quotes the line. A name that is
listed twice (a test of the same name in the package and in its external
test package) stops the run too, since tests are chosen and counted by
name: rename one.

The runs being one split is not something any of them can see from its
own variable: with the `6/6` run missing, or one run counting in fives,
every run would be green and some tests would have run nowhere. Where a
file says which runs there are, `GFX_TEST_SHARD_MATRIX` names it, and the
first stage of every run then also checks that the file's `shard:` lines
are `rest/n` and `1/n` to `n/n`, each once, for the run's own `n`
(`internal/testshard -check n -matrix file`; a line that is a comment is
not read). The workflow sets it to its own path, so each of its jobs
fails on a matrix that is not whole, and says which line is missing,
there twice, or of another count; `internal/testshard`'s tests check the
same of the workflow in the tree. It is an error without `GFX_TEST_SHARD`.

Two things the split leaves to other checks. A passing share's log has
the times of its tests of 1 s or more, not every name: that a green run
ran every test rests on each share's line `shard i of n ran the k tests
it was given and no other` and on the first stage's count, not on names
that can be read back. And no job on CI runs `render`'s tests in one
process any more, so a test that fails only after a test of another share
ran is seen only by a run of `render` whole: the regression bucket on a
developer's machine, for the short tests. On the laptop (2026-12-27, `-short`, `n` = 6)
the six shards ran 114, 113, 121, 132, 110 and 93 tests in 45, 38, 39,
32, 36 and 30 s, and what they ran was, name for name and verdict for
verdict, what one run of `render` ran (683 tests, 50 of them skipping
themselves, 150 s). The six together took 220 s, since each opens its own
device and builds its own pipelines; on CI, where the tests are long,
that cost is not seen: four shares took 2,703 s together, which is what
`render` takes whole on a slow runner there (On GitHub, below).

`internal/testreport` is the command behind the summary. It reads `go
test`'s plain output on its standard input, with `-v` or without, and
passes it on, so it works on any run: `go test ./... 2>&1 | go run
./internal/testreport -summary out.md -log out.log`, or `go test -v ./...
2>&1 | go run ./internal/testreport -quiet -summary out.md -log out.log`
for the tests' times with the terminal left as it is without `-v`. Under
`-v` a failing test's lines are the ones printed under its name before its
verdict, so each failing test and subtest is listed with its own lines. It
does not read `-json`: that is a second format, with the same times, and
a log that is read back is plain text. `-tests file` writes every test's
verdict that was read, a line each (`PASS 1.30 package TestName`), which
is what a shard's run is held to (`internal/testshard -ran`, above).
A verdict is read from the line `go test -v` prints it on. A test whose
last print had no newline has its verdict at the end of that print's line,
and it is read there; when the print started with white space the line
looks like a line of a log that quotes a verdict, and it is the test's
only if it names the test whose lines these are (the last `=== RUN`,
`CONT` or `NAME` line), a real verdict of the same test after it taking
its place. What is not read: a verdict after a print that also swallowed
the test's own `===` line. The shard's check then says that the test has
no verdict, and that the log has the line. A line that reads as a
package's `ok` line but comes while a test of a package with a failed
test is running is a test's print, and does not end the package.
`go test` can fail with no package's
`FAIL` line (a `go.mod` it cannot read, a kill between two packages); the
summary then says that a result line is missing and shows the last lines of
the output, and with `-gostatus file` (`go test`'s exit status, written by
the caller when `go test` returns, as `check.sh` and the workflow do) it
never sums a failed `go test` up as packages that passed. Its exit status
is 0 when nothing it read failed, 1 when something did, 2 when the log or
the summary could not be written. A run that was cut off is summed up from
its log: `go run ./internal/testreport -name "cut off" -summary out.md <
out.log`.

### On GitHub

`.github/workflows/check.yml` runs on every push to `main`, `board/**` and
`task/**`, on every pull request, by hand (Actions, check, Run workflow,
on any branch), and once a day on `main` (21:17 UTC, 02:47 in India).
Every run is the full bucket. A newer push to a `task/**` branch or a pull
request cancels the run before it; on `main` and `board/**` every push
keeps its run, so each merge has a verdict. The daily run is in a
concurrency group of its own: it is never cancelled, never waits behind a
push's run and cancels nothing. (GitHub starts scheduled runs late when
many are due, runs them on the default branch only, and stops scheduling
them in a repository with no activity for 60 days.) A pull request from a
`board/**` or `task/**` branch is checked twice, by its push and as a
pull request (on its merge with the base). The jobs:

| Job | What it runs |
|---|---|
| `linux rest` | `scripts/check.sh` on `ubuntu-24.04` under `GFX_TEST_SHARD=rest/6`: the whole sweep but for `render`'s tests, GPU tests and the screenshot smoke on Mesa lavapipe with the pinned wgpu-native. 7 min 31 s (measured, run 52068521663, 2026-12-27: 6 min 53 s of it `check.sh`). |
| `linux render-1` to `linux render-6` | The same job (one matrix) under `GFX_TEST_SHARD=1/6` to `6/6`: `render`'s tests, a share each, on the same software Vulkan. Measured in that run: 13 min 38 s for the slowest (`render-3`) and 5 min 36 s to 8 min 55 s for the others. |
| `windows` | `go test ./...` in both modules on `windows-2022` with no wgpu-native library, so GPU tests skip and the Windows-only code runs: Windows with a GPU is not covered here (Test buckets, above). The examples are tested even when the framework's tests failed. About 2 minutes. |

`render` is split because one job could no longer hold it: `go test`
ends a package there after 50 minutes. Of the 39 runs in one job from
2026-12-23 to 27, 38 finished `render`'s tests, in 1,395 to 2,758 s (the
hosted runners differ that much: one commit, `c8136bf`, took 1,395 s in
one run and 2,527 s in another), 14 of the 38 in 2,527 s or more, which
are 13 of the 17 since 2026-12-24 11:10 UTC; `check.sh` took 27 to 54
minutes in them. The thirty-ninth, run 52063691727 on `main` at `dfae8bc`
(2026-12-27 05:36 UTC), did not finish them: `panic: test timed out after
50m0s`, and the run failed, on a commit whose tests all pass (in the run
below, an hour later).
So `render`'s tests run as six jobs side by side, each a share that is a
hash of the tests' names (`GFX_TEST_SHARD`, above), and everything else
as a seventh. Every one of the seven checks that the matrix is one split
in six (`GFX_TEST_SHARD_MATRIX`, above) and that the six shares hold each
of `render`'s tests exactly once, and each share checks that the tests it
ran are the ones it was given, so a green run has run every test once. A
part that fails does not stop the others.

Measured (run 52068521663, 2026-12-27 06:24 UTC, on `f433d3a`, which has
`dfae8bc` in it; green, 13 min 41 s):

| Job | The job | `check.sh` | `go test`'s time for `render` | Foretold | Tests (of them skipped) |
|---|---:|---:|---:|---:|---:|
| `linux rest` | 7 min 31 s | 6 min 53 s | | | 1,359 (30) of the framework in 1 min 4 s by their own times, 87 of the examples in 6 min 55 s |
| `linux render-1` | 8 min 55 s | 8 min 21 s | 485 s | 461 s | 114 (4) |
| `linux render-2` | 5 min 36 s | 5 min 5 s | 291 s | 357 s | 113 (3) |
| `linux render-3` | 13 min 38 s | 12 min 58 s | 767 s | 852 s | 121 (6) |
| `linux render-4` | 7 min 38 s | 7 min 1 s | 410 s | 385 s | 132 (3) |
| `linux render-5` | 7 min 46 s | 6 min 55 s | 404 s | 388 s | 110 (4) |
| `linux render-6` | 5 min 44 s | 5 min 11 s | 296 s | 235 s | 93 (3) |
| `windows` | 3 min 7 s | | | | |

The six shares are 683 tests and 2,653 s of `go test` together, which is
at the slow end of what `render` took whole, so they are read as slow
runners' times. `linux rest` is the examples for the most part:
`examples/slice` took 194 s and `examples/fps` 168 s, and the slowest
package of the framework, `script/cmd/package`, 12.7 s.

The number of shares was worked out from the run before it, the first
that was split, in four (run 51730278244, 2026-12-25, on `caa71ac`: 21.5
minutes, where the run before it, in one job, took 53; `linux rest` 6
minutes, the shares 8.5, 8.3, 21.5 and 9.8, `go test` 466, 458, 1,250 and
529 s). One test, `TestReviewG315R2BandBehindOtherMovers`, took 481 s of
the 2,678 s that the 302 tests of 1 s or more took between them, and
whichever share it is in is the slowest. By the tests' times the shares
came to 460, 454, 1,241 and 524 s in four; 521, 417, 256, 1,202 and 282 s
in five; and 461, 357, 852, 385, 388 and 235 s in six, which is why there
are six: it is the first number that does better than four. That is the
column "foretold" above; in the run in six the one test took 407 s of its
share's 767.

The full run is to take an hour at most, a share is to end in under half
its timeout on a slow runner, and whatever hangs is to be ended by the
bound that can say what it was. `go test` ends a share after 40 minutes,
of which the slowest share's 767 s (852 s foretold) is under half with
348 s to grow by, and the share's job ends at 50. `linux rest` ends a
framework package after 5 minutes (its slowest took 12.7 s), an examples
package after 15, a smoke program after 5, and the job after 35. The
examples' 15 minutes are for something not explained: their slowest
package took 194 s in that run and 131 to 161 s in the runs before it,
but `examples/fps` and `examples/slice` took 300 s each, to the second,
in four runs that started within an hour on 2026-12-25 (TODO.md). The
arithmetic is in the workflow's comments, and the number of shares and
the bounds are to be read again from a run's logs (the tests' times,
above) when `render` grows: `go run ./internal/testshard -shard i/n
-names`, given `go test -list '.*' ./render`, prints a share's tests,
whose times are then added up.

When a job fails, open the run: the summary page lists what failed, by job,
as above. The whole output is the job's artifact (`check-linux-rest`,
which also holds what failing parity checks wrote, `check-linux-render-1`
to `check-linux-render-6`, and `check-windows`). A job that was cancelled
or ran out of time uploads it too, and gets a summary of what its log
holds, headed "cut off before the end"; a share's log has its tests as
they ran, since `go test` passes one package's output on as it comes. From
a terminal: `gh run list --workflow check --branch <branch>`, `gh run view
<id>` for the jobs, `gh run view <id> --log-failed` for the failing step's
log, `gh run download <id>` for the artifacts. A passing job's summary has
one line a module and the slowest packages, and on the `linux` jobs (whose
tests run through `check.sh`, and so under `-v`) the slowest tests under
them, which is where to look when the tests near their timeout. A passing
job keeps no log file: its times are on the summary page and, printed, in
the job's log (`gh run view <id> --log --job <job-id>`, as above).

The layering test asks `go list` for every package's imports, so it covers
test imports too; a new top-level directory has to be added to the `ranks`
table in `internal/layering/layering_test.go` or the test fails.

## The call counter: `GFX_CALLS=1`

`gpu/stats.go` keeps atomic counters of what a frame hands to wgpu: draws,
bind-group sets, pipeline sets, scissor sets, vertex-buffer sets, command
encoders and render passes (`gpu.CallStats`), and buffer/texture upload calls
and bytes (`gpu.UploadStats`, cleared with `gpu.ResetUploadStats`). They are
always on; two atomic adds per call. With `GFX_CALLS=1` the counts are
printed to stderr once a second from `Queue.Submit`, averaged per submit:

```
gpu: per submit: 14.0 draws, 9.0 bind groups, 5.0 pipelines, 3.0 scissors, 6.0 vertex bufs, 1.0 encoders, 2.0 passes | 7.0 buffer uploads (120 KB), 0.0 texture uploads (0 KB) | 60 submits in 1s
```

A run shorter than that second still reports: `Device.Release` and the
shell's screenshot paths flush the partial window (`gpu.FlushCallTrace`,
which a program that exits without releasing its device can call itself).
The first submit starts the window and is not counted. For apps running through
`ui/shell`, `GFX_FPS=1` prints a richer per-second line (presented frames,
loop passes, damage culling, measure/layout counts and the same upload
figures) and, with `MaxFrames` set, the process CPU time at exit.
`GFX_UPLOAD_TIMING=1` adds upload durations (`gpu.UploadNanos`) and
`GFX_UPLOAD_TRACE=1` logs individual slow buffer writes.

## Bounded runs: `scripts/bounded.sh`

A runaway build, test or render can take a desktop down (a full `check.sh`
is a dozen parallel compiles and test binaries plus a GPU smoke).
`scripts/bounded.sh <command...>` runs the command inside a memory- and
CPU-fenced cgroup:

```bash
scripts/bounded.sh scripts/check.sh
BOUND_MEM=3G BOUND_CPU=400% scripts/bounded.sh go test ./...
BOUND_TIMES=1 scripts/bounded.sh go run ./settings -frames 600   # prints user/sys CPU time at exit
```

| Knob | Meaning | Default |
|---|---|---|
| `BOUND_MEM` | `MemoryMax` of the whole process tree; `MemorySwapMax=0`, so the cap is hit by an OOM-kill of this tree, never by paging the desktop out | `6G` |
| `BOUND_CPU` | `CPUQuota` (600% = six cores) | `600%` |
| `GOFLAGS`, `GOMAXPROCS` | Exported to cap parallel compiles and test processes | `-p=4`, `6` |
| `BOUND_TIMES` | Any value: print the command's CPU time on exit | unset |

It needs a user systemd (`systemd-run --user --scope`) and so only fences on
Linux; elsewhere it prints a notice and falls back to `nice -n 10` plus the
Go knobs. Whatever the platform, keep automated runs bounded: give every
windowed run a `-frames N`, prefer `-screenshot` where a picture is the goal,
and keep `go test` under its timeout (`check.sh` gives a package 900 s in
the framework and 300 s in the examples, `GFX_TEST_TIMEOUT` and
`GFX_TEST_TIMEOUT_EXAMPLES`).
