# Baseline reports

`fps-<date>.json` (and `fps-<date>-gpu.json`, with GPU pass times) is the report of the FPS example's benchmark route
(TODO.md "Now", step 1), written by

```bash
cd examples && go build -o ../build/fps.exe ./fps
cd fps && ../../build/fps.exe -replay replay/bench.json -size 1920x1080 -report out.json
```

(`go run ./fps -replay fps/replay/bench.json -frames N -report out.json`
is the same, bounded to N frames a pass; built with `go build`, the
binary carries the commit, which `go run` does not stamp.)

The route is `examples/fps/replay/bench.json`, an `app/replay` input
recording of 760 ticks at 60 Hz: the roofed corridor, the pressure plate
and the door, out into the yard of 48 repeated props, a 90 degree turn
and a jump (`bench.checkpoints.json` names the moments). The report
renders it offscreen at one fixed tick per frame, twice in one process:

- **cold**: a new device and renderers (`setupNs`), then the route;
- **warm**: the route again on the same device and renderers, the level
  rebuilt. Pipelines, shaders, unit meshes and the glyph atlas are warm;
  nothing the level owns is carried over.

## fps-2026-12-11.json

| | |
| --- | --- |
| machine | Intel Core Ultra 7 356H (16 logical CPUs), Intel(R) Graphics through D3D12 (integrated), Windows 11 Pro build 26300, Go 1.27.4 |
| commit | 122f988 (clean tree) |
| target | offscreen 1920x1080 RGBA8, no window |
| textures | **not present** (`build/textures` was never fetched): every surface is flat colour, no texture is sampled or uploaded |
| animated model | **not present** (`build/models/CesiumMan.glb`): the route has no skinned or moving figure |
| font | the built-in Go Regular (the example looks for system fonts only at Linux paths; `build/fonts` is not used by it) |
| load | the machine was shared with other running jobs (several builds and test runs) |

Headline numbers of the committed run (ms):

| pass | frame p50 | p95 | p99 | worst | CPU p50 | GPU wait p50 |
| --- | --- | --- | --- | --- | --- | --- |
| cold | 2.72 | 5.11 | 6.09 | 11.85 (frame 0) | 0.39 | 2.07 |
| warm | 3.27 | 5.74 | 6.41 | 7.29 (frame 73) | 1.08 | 2.06 |

Each pass: 760 frames, 86 draws on every frame (65 360 in all), 5 buffer
uploads of 21 184 bytes on a typical frame (16.1 MB over the pass), one
submit a frame; the cold pass adds 9 texture uploads (436 KB) and
uploads 247 KB on frame 0. Cold setup
(device, renderers, level) took 0.93 s. About 12 Go collections a pass,
about 0.5 ms of stop-the-world pause recorded in all, 25 MB allocated a
pass (about 475 objects a frame), Go heap in use 3 to 4 MB, working set
355 MB.

Three runs were made one after another; the committed one is the second.
Across the three, frame p50 was 2.1 to 7.7 ms cold and 3.3 to 4.5 ms
warm, p99 4.8 to 15 ms cold and 6.4 to 23 ms warm, the worst frame 7 to
47 ms, and the working set 355 to 461 MB. The counts were identical in
all three.

## fps-2026-12-14-gpu.json: GPU time per pass

The same route with each pass timed on the GPU (report version 2:
`gpuTiming` is `"timestamp-query"`, and each pass of the report has
`gpuPassesNs`, `gpuFrameNs`, `gpuPassOrder`, `gpuFramesTimed`).

| | |
| --- | --- |
| machine | the same: Intel Core Ultra 7 356H, Intel(R) Graphics through D3D12 (**integrated**), Windows 11 Pro build 26300, Go 1.27.4 |
| commit | 35ea451 (clean tree) |
| target | offscreen 1920x1080 RGBA8, no window |
| textures | **not fetched** (`build/textures`): every surface is flat colour, nothing is sampled |
| animated model | **not fetched** (`build/models/CesiumMan.glb`): no skinned figure on the route |
| load | the machine was shared with other jobs |

GPU time of the committed run, ms (760 frames a pass, every frame timed,
none dropped):

| pass | cold p50 | p95 | worst | warm p50 | p95 | worst |
| --- | --- | --- | --- | --- | --- | --- |
| `shadow.sun` (the sun's depth pass) | 0.163 | 0.327 | 0.492 | 0.152 | 0.205 | 0.256 |
| `main` (the lit scene) | 1.106 | 5.332 | 7.891 | 1.029 | 2.187 | 7.086 |
| `hud` (the 2D pass over it) | 0.023 | 0.044 | 0.059 | 0.021 | 0.031 | 0.134 |
| all three (`gpuFrameNs`) | 1.313 | 5.701 | 8.427 | 1.229 | 2.366 | 7.263 |

Beside them, in the same run: frame p50 4.28 ms cold and 3.22 ms warm,
GPU wait p50 3.15 and 2.32 ms.

What a GPU time is:

- **One pass's own time on the GPU**, from the timestamp written at its
  beginning to the one at its end (WebGPU timestamp queries; D3D12 counts
  ticks of 52.08 ns here, and the report is in nanoseconds). `p50` is the
  median over the frames the pass ran in, `max` the worst.
- **Per pass, not per frame.** `gpuFrameNs` is the sum of a frame's
  passes: it leaves out what the GPU does between them and after them.
  There is **no present** in it: the run is offscreen, and a present
  would not be inside any pass anyway. The scene has one sun and no spot
  or sky shadows, and does not go through `render.Post`, so there are
  three labels; a game's report has `shadow.spotN`, `shadow.sky` and the
  `post.*` passes as well.
- **Not the wait.** `gpuWait` is how long the CPU waited after the submit
  for the GPU to be done: queueing, the driver, the other things the GPU
  was doing, and then the passes. Here the passes are about half of it or
  less at the median, and the frames that took 10 to 30 ms are waits, not passes:
  no frame's passes took more than 8.5 ms.
- **An integrated GPU's.** It shares power and memory with the CPU and
  changes its clock with load: across the six timed runs made for this
  report the main pass's median was either about 1.0 to 1.1 ms or about
  2.0 to 3.1 ms for identical work, whole passes of the report at a time,
  and its p95 2.2 to 8.3 ms. Compare GPU times only between runs made together, like every
  other time here.
- **Of a flat-coloured scene.** With the textures and the skinned figure
  fetched, the main pass samples and skins and these numbers go up.

Timing changes none of the counts: the digests
(`fnv64a:db051891a987c628` cold, `fnv64a:353ed1a9b0a8faca` warm at this
commit) are the same with `-gpu-time=false` and on a device made without
the feature (`TestFPSReportGPUTimingOff`); the timestamps' resolve and
their copy are commands in the frame's own encoder, not draws, uploads
or submits. (The digests differ from the 2026-12-11 report's because the
renderer's uploads changed in between, not because of the timing.) Its
cost was below what this machine can show: in three interleaved pairs of
runs with and without it, twice over, the cold frame p50 was 5.3 to
5.8 ms with and 4.2 to 5.6 ms without in one session and 2.8 to 5.5 ms
with and 2.7 to 4.1 ms without in the other, which is the spread between
runs of the same kind; the encode phase's p50 was 0.13 to 0.14 ms either
way and the submit phase's 0.44 to 0.51 ms with and 0.42 to 0.55 ms
without. It does add 64 MB to the working set (416 MB against 352 MB),
whatever the ring's size: probably one block of wgpu's allocator for
buffers that are read back, which was not looked into.

## What the numbers show

- **The counts are exact and repeatable.** Draws, submits, upload calls
  and bytes are the same on every frame of every run of the same build,
  route and assets; `countsDigest` is their fingerprint per pass
  (`fnv64a:8b905effeb5d89fa` cold, `fnv64a:6c19afe698767905` warm here,
  at any `-size`). `TestFPSReportDeterministic` holds that frame by
  frame. A change to the renderer that changes them shows up as a
  different digest.
- **86 draws on every frame**, indoors and outdoors alike: the draw
  count does not follow what is in view anywhere on the route.
- **Where the time goes**: the CPU phases sum to well under 2 ms; the
  frame is the wait for the GPU.
- `frameNs` is a frame from the start of its tick until the GPU has
  finished its commands (`Device.WaitIdle`), with no vsync: an upper
  bound on unthrottled frame time, not a display interval.

## What they do not show

- **GPU pass timings in the 2026-12-11 report**: none; it predates
  timestamp queries and says `"gpuTiming": "unsupported"`, as a report
  still does on a device without the feature or with `-gpu-time=false`.
  The 2026-12-14 report has them (above). `gpuWait` is the CPU's wait
  for the GPU after the submit; it includes the driver's queueing and
  whatever else the GPU was doing.
- **Present intervals**: `presentIntervalNs` is null. An offscreen run
  has no swapchain, no vsync and no compositor; `submitIntervalNs` is
  its cadence. A windowed replay is not measured yet.
- **Times on a quiet machine.** The run-to-run spread above is larger
  than the difference between cold and warm, and the CPU phases fell
  into two bands (about 0.4 ms and about 1.05 ms a frame for identical
  work) from pass to pass, which is the machine (other jobs, or which
  cores the process ran on), not the program. Compare counts across
  commits; compare times only between runs made together.
- **Texture and skinning cost**: neither was on screen (see the table).
  With `scripts/fetch-assets.sh` run, uploads, memory and GPU time all
  go up; `run.assets` in the report says which files were found.
- **VRAM**: `memory.residentBytes` is the process's working set (the
  driver's and wgpu's in-process memory included), not GPU memory.
- **GC pauses below half a millisecond**: the pause figures are the Go
  runtime's own, on a clock that steps about every 0.5 ms on Windows
  (the frame and phase times use the performance counter).
- **A minimum-spec machine**: this is a development laptop's integrated
  GPU, not a chosen target.
