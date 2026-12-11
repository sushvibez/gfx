# Baseline reports

`fps-<date>.json` is the report of the FPS example's benchmark route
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

- **GPU pass timings**: none. The `gpu` package has no timestamp
  queries, so `gpuTiming` is `"unsupported"`. `gpuWait` is the CPU's
  wait for the GPU after the submit; it includes the driver's queueing
  and whatever else the GPU was doing.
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
