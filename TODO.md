# TODO — the engine

The framework's own list: `core`, `mem`, `ffi`, `gpu`, `app`, `ecs`,
`scene`, `render`, `ui`, `physics`, `audio`, `content`, `md`, `script`. Kept
current by hand — when something here changes state, this file changes
in the same commit.

**One or two lines an item.** Detail lives where the work is; this page
says what is open, what it is waiting on, and where to look. Dates are
when the item was last touched.

Layers big enough to have their own story keep their own list:

| list | what it covers |
| --- | --- |
| [`script/TODO.md`](script/TODO.md) | the .gml engine: the QML parity review (all 65 pages listed) and frame cost |
| [`md/TODO.md`](md/TODO.md) | Markdown: parser done, what the renderer and ui element still lack |
| [`physics/PLAN.md`](physics/PLAN.md) | P0–P2 implemented (2026-08-14); of P3 a ball joint and a sweep for fast bodies, of P4 `physics/p2` (2026-12-11); the rest planned |
| [`docs/notes/sdf-ideas.md`](docs/notes/sdf-ideas.md) | signed distance fields: the MSDF glyph atlas is done, the rest is an idea list |
| [`docs/notes/outside-projects.md`](docs/notes/outside-projects.md) | outside projects judged for gfx (meshoptimizer, RTX NTC, foliage, Gaussian splats, NetWasm.UI, Cloud Lab, Radiance Cascades, noalloc): what to take, what to leave |
| [GPUI and QML parity](docs/roadmap-gpui-qml.md) | prioritized UI tickets with dependencies and acceptance checks |
| [Godot and Unreal parity](docs/roadmap-godot-unreal.md) | prioritized game-engine tickets for shared systems, 2D and 3D |
| [Roadmap progress](docs/roadmap-progress.md) | the ticket queue and review status of both roadmaps |

## Now — 3D vertical slice (2026-11-28)

The first milestone toward Unreal-class production is a playable,
single-player desktop slice. Windows PC and 1080p at 60 Hz are the
initial planning targets. Agree on a minimum-spec machine and record
the baseline before setting content and memory limits.

1. **Baseline.** Extend the [FPS example](examples/fps) with bounded,
   repeatable input and camera replay across an indoor/outdoor route.
   Include moving skinned geometry, local lighting, repeated props and
   the HUD. Capture CPU phase and Go GC timings, GPU pass timings where
   available, present intervals, draws, uploads and resident bytes.
   Report cold and warm runs, p95/p99 intervals and the worst hitches.
   *Status (2026-12-11):* `go run ./fps -replay fps/replay/bench.json -frames N -report out.json` exists (offscreen, fixed tick, cold and warm passes, CPU phases, GC, draws, uploads, working set, per-frame counts deterministic) and one report is in [docs/baseline](docs/baseline/README.md). *(2026-12-14):* GPU pass timings are in: `gpu` has timestamp queries (`TimestampRing`, where the adapter offers `timestamp-query`; "unsupported" is still what a device without it reports), `render.PassTimer` labels the passes of `Renderer3D` and `Post`, and the report has median, p95 and worst per pass ([fps-2026-12-14-gpu.json](docs/baseline/fps-2026-12-14-gpu.json)). Still missing: present intervals (the replay is offscreen only), a run with the textures and the skinned figure fetched, and the run on the agreed minimum-spec machine.
2. **Cook and ship the slice.** Give assets stable IDs and versioned
   cooked manifests with dependency hashes. Stream scene cells with
   bounded read, decode and upload queues, a residency budget, and
   pipeline warmup. Use the existing embedded viewport for selection,
   transform editing, undo and reimport. Verify that a designer can go
   from source assets to an installable build without editing Go.
3. **Scale and stabilize.** Begin with frustum culling, mesh LODs,
   clustered lights and cached shadows. Add per-object and skinned
   motion vectors and temporal history rejection Use the replay to
   check image stability and headroom before tackling cluster-based
   geometry streaming or a wider GI solution.
   *Status (2026-12-14), mesh LODs:* `render.Model` holds levels per primitive (`SetLODs` for the caller's geometry, `GenerateLODs` by vertex clustering, `SetCookedLODs` from `lods.bin`) and `Draw` chooses one per draw by projected size (pixels of the bounding sphere, perspective or orthographic) with hysteresis, `Renderer3D.LODBias` (a tier's `QualityBudget.LODBias`), a model bias and `ForceLOD`; shadows are cast from the drawn level (the shadow cache redraws once at a change and not otherwise; `ShadowLODBias` 1 casts from the next coarser), skinned levels share the skeleton on the GPU and CPU skinning paths, picking tests the level drawn ([docs/3d.md](docs/3d.md#levels-of-detail)). Open: hierarchical proxies; a cross-fade or dither between levels (a change is a swap in one frame); levels for instanced draws (`DrawInstanced` callers choose from `ModelPrimitive.LODs` themselves); a real consumer (no example and no model of the FPS slice has levels); a simplifier with an error per level (the cook and `GenerateLODs` cluster vertices, and the cook writes one merged mesh without materials, joints or tangents, so cooked levels serve single-primitive unskinned models only).
   *Status (2026-12-14), motion vectors:* the main pass writes them for material draws while TAA is on (`Post.UseVelocity`, `render/velocity.go`: rigid, instanced and GPU-skinned draws matched to the frame before by the renderer; RG16Float) and the resolve reprojects by them and never holds what moved; the walking figure's stray pixels are at or under the mover rectangles' with the rectangles left out ([DESIGN.md §9](DESIGN.md), [docs/3d.md](docs/3d.md#motion-vectors)). Open: the plain `Draw*` path and CPU skinning (camera-only, rectangles), motion blur from the same target, history rejection by motion beyond the neighbourhood clip, and the main pass's GPU cost while writing them (+40 to 50% measured).
   *Status (2026-12-22), clustered lights:* done for material draws (roadmap G3-12). Point and spot lights are assigned on the CPU in `Begin` to 16×9×24 clusters (tiles × log slices of eye distance; `render/lightcluster.go`) and the material shader reads its cluster's list from one storage buffer; 256 lights a frame by default (`SetLightClusters`, up to 4096; 32 a cluster), overflow by the caller's order and counted in `LightStats`, `Heat` and `Plain` views for diagnosis. The picture is identical to the old 16-light loop on the test scenes; on an integrated GPU 16 lights are about 20% faster and 256 cost 2.3 to 3.1 ms against 8.6 to 11.7 ms unculled. Open: particles, rain and the haze's lamps still read only the first 16 lights; no depth-bounds tightening (there is no pre-pass); point-light shadows and more than 4 spot shadow maps; the assignment's scratch memory never shrinks (about 39 MB after the finest grid); not yet run in a browser.
   *Status (2026-12-22), cached shadows:* done (roadmap G3-13). A depth pass (the sun's, each spot slot's, the sky map's) is drawn only when its light or a caster in its volume changed (`render/shadowcache.go`), a GPU-skinned figure by its joint matrices and posed bounds (`render/shadowskin.go`; the spots' maps now hold skinned material casters); `SetShadowBudget(n)` redraws at most n dirty passes a `Render`, longest-waiting first, none put off more than ceil(P/n) − 1 Renders in a row, with maps that hold nothing and spot slots whose light changed drawn at once outside the limit, and `ShadowStats` reports each Render ([docs/3d.md](docs/3d.md#shadow-maps-what-is-redrawn-and-a-budget)). `examples/slice -check -lamps -shadow-budget 1` runs the route under it. Open: a static and a moving layer per map; a limit by cost; point-light shadows; lamps that move every frame are outside the limit (a slot is a place in the frame's list, not a lamp); a skinned caster's posed bounds are worked out per draw per frame (measured in docs/3d.md, not cached with the palette's hash); `Post` keeps the sun map's view `UseShadow` gave it across `SetShadowMapSize` until `UseShadow` is called again.
   *Status (2026-12-22), temporal history and reconstruction:* done (roadmap G3-15 and the rest of G3-14). `Post.ResetHistory` and `Renderer3D.Teleported` invalidate history on a cut or a jump. The TAA resolve drops history by depth where a thing left or a solid thing arrived, and blended draws keep the motion of what is behind them (`gpu.RenderPipelineDesc.ExtraKeep`). `Post.SetOutputSize` / `View3D.Reconstruct` reconstruct an output size from a smaller jittered scene (half size: error 13.5 against 23.8 stretched; the history survives a change of scene size). Resolve at 1080p on the integrated GPU: 1.84 ms at one size, 2.34 ms reconstructing from half; the whole frame 5.0 ms reconstructed against 6.3 ms at full size. Open: where no motion says a thing moved (no `UseVelocity`, or a plain `Draw*` thing not named with `Mover`) a band of one to three scene pixels behind a mover is left to the colour clip, worse under reconstruction (a far-side history test fixed it but made still fences flicker, and was taken out); no reactive mask, so particles drawn into the main pass lag on a patterned wall (1.3×); sub-pixel wires still flash between still frames; an output size smaller than the scene is accepted and is worse than none; not run in a browser.
4. **Harden the shipping profile.** Add packaged-build replay, crash
   and GPU diagnostics, device recovery, and soak tests on named
   hardware. Scope multiplayer and console support when the target
   game requires them.

## Release maintenance (2026-10-31)

### Continuous integration
`.github/workflows/check.yml` (2026-11-06; branches, the failure record
and the baseline 2026-12-22; the timeouts, the record of a run that is
cut off, the buckets and the daily run 2026-12-23; the tests' times and
`render` split over four jobs 2026-12-25, over six 2026-12-27): on pushes to `main`,
`board/**` and `task/**`, on pull requests, by hand and once a day on
`main` (21:17 UTC), ubuntu runs `scripts/check.sh` whole (gofmt,
build+vet for linux/windows/js, layering, every test, the screenshot
smoke) on Mesa lavapipe with the pinned wgpu-native, as seven jobs side
by side: `render`'s tests in six shares (`GFX_TEST_SHARD=1/6` … `6/6`,
`internal/testshard`) and everything else in a seventh (`rest/6`); windows
runs both modules' tests. A failing run's summary names the failing packages and
tests with their messages (`internal/testreport`) and its artifact holds
the whole output. It is green on GitHub: run 51109333460 on `f94471e` and
run 51227984700 on `21d7481`. The three things that had failed every run
on `main` are dealt with (the render suite's timeout, the frame allocation
guards on Linux, the audio stats test on the Windows runner).
Measured on the hosted runners (run 51227984700; the other within three
minutes of it): the Linux job 40 minutes, of which `render` 2,111 s
(2,117 s in the other run), the examples 101 s, `check.sh` before its
tests 104 s and the smoke 13 s; the Windows job 2 minutes. On a GPU
`render` takes about ten minutes (591 s on an idle laptop with an
integrated GPU, 2026-12-23, 504 tests), which is why `check.sh`'s default
timeout for a framework package is 900 s and no longer 300. Since then
`render` has grown (522 test functions on 2026-12-23, 683 on 12-25) and
most runners have been slower: of the 39 runs in one job from 2026-12-23
to 27, 38 finished it, in 1,395 to 2,758 s (1,395 and 2,527 s for one
commit, `c8136bf`, in two runs; fourteen runs between 2,527 and 2,758 s,
thirteen of them among the seventeen since 2026-12-24 11:10 UTC), with
`check.sh` at 27 to 54 minutes, and in the last, 52063691727 on `main` at
`dfae8bc` (2026-12-27 05:36 UTC), `go test` ended it at its 3,000 s
(`panic: test timed out after 50m0s`) and the run failed, on a commit
whose tests all pass (run 52068521663, below). In run 51720599723 on
`441287f` (2026-12-25, 52 min 41 s of `check.sh`): `render` 2,626 s, the
examples 318 s, `check.sh` before its tests 164 s and the smoke 24 s.
The full run is to take an hour at most, which one job no longer could
with room: hence the split (#342). Measured split in four (run
51730278244 on `caa71ac`, 2026-12-25): the run 21.5 minutes; `linux rest`
6 (5 min 10 s of `check.sh`: 1,276 framework tests in 42.5 s by their own
times, the slowest package `audio` at 10 s; 87 examples tests in 5 min
15 s, `examples/fps` 124 s, `examples/slice` 151 s); the shares 8.5, 8.3,
21.5 and 9.8 minutes, `go test` 466, 458, 1,250 and 529 s. By the tests'
times (302 of 1 s or more, 2,678 s) the hash gives 460, 454, 1,241, 524 s
in four shares, 521, 417, 256, 1,202, 282 in five and 461, 357, 852, 385,
388, 235 in six (832, 965 and 608 s the slowest in seven, eight and
nine), so the workflow has six. Measured in six (run 52068521663 on
`f433d3a`, which has `dfae8bc` in it, 2026-12-27 06:24 UTC): the run
13 min 41 s; the shares' jobs 8 min 55 s, 5 min 36 s, 13 min 38 s,
7 min 38 s, 7 min 46 s and 5 min 44 s, `go test` 485, 291, 767, 410, 404
and 296 s (2,653 s and 683 tests together; the one slow test 407 s of the
767); `linux rest` 7 min 31 s (6 min 53 s of `check.sh`: 1,359 framework
tests in 1 min 4 s by their own times, the slowest package
`script/cmd/package` at 12.7 s; 87 examples tests in 6 min 55 s,
`examples/slice` 194 s, `examples/fps` 168 s); `windows` 3 min 7 s. The
bounds (the arithmetic is in the workflow): `go test` ends a share after
40 minutes (the slowest share's 767 s, and the 852 s foretold for it, are
under half, with 348 s to grow by), another
framework package after 5 and an examples package after 15; each program
of the smoke is ended after 5, a share's job after 50 and the rest's
after 35.
The checks are in four buckets (2026-12-23; docs/headless-and-ci.md, "Test
buckets"): point, a ticket's own tests by name, every round; smoke and
regression, `scripts/check.sh smoke` and `scripts/check.sh regression`, on
a developer's GPU when the reviewer has passed the ticket, five minutes
each at most; full, `scripts/check.sh`, which is what CI runs. A test of
5 s or more (the median of three runs of its package on a quiet machine;
under 4 s it is not long, and between the two it keeps what it has)
starts with its package's `long(t)` and is skipped under `-short`, which
is how the regression bucket runs: 19 of `render`'s, one of `audio`'s,
three of `examples/fps`'s, two of `examples/slice`'s. Smoke and
regression do not start without the wgpu-native library
(`GFX_ALLOW_NO_GPU=1` where there is no GPU). Measured on the laptop (integrated
GPU, 16 logical cores): smoke 1 min 14 s to 2 min 15 s, regression
2 min 27 s to 3 min 15 s (`render -short` alone 107 to 122 s, against
358 to 390 s whole).
Open (2026-12-23):
- The long tests run on CI's Linux only, on software Vulkan: the Windows
  runner has no GPU. On Windows with a real GPU they run when someone runs
  the full bucket, or the long tests by name, on such a machine, and not
  otherwise.
- Nothing fails when a test that is not marked long grows past 5 s, or
  when the regression bucket grows past its five minutes: `check.sh`
  prints the bucket's time and says when it is over, and that is all.
  A guard for it, proposed and not built (#339):
  - What it would measure: each test's own time in the regression
    bucket's run, the figure `go test -v` prints, for the tests that ran
    under `-short`; and each package's time, which the report has.
  - First part, on the developer's machine, a report that cannot fail
    the run: `internal/testreport` gets `-slow 4s` and `check.sh
    regression` runs `go test -v` through it. The report prints what it
    prints today (the `=== RUN` and `--- PASS` lines and a passing test's
    own lines left out) and, after the packages, the tests of 4 s or
    more: "render TestX 5.6 s, not marked long: time it by the rule".
    It names candidates; the rule's three runs decide. It must not fail
    the run: one test is 4.6 s in one run and 6 in the next, and beside
    another program on the GPU anything is slow. What it needs is there
    since 2026-12-25 (#342): `render`'s debug images are
    `GFX_TEST_PICS`'s and no longer `testing.Verbose()`'s, `check.sh`
    passes `-v` whenever a log or a summary is kept, and the report reads
    every test's time, lists the slowest in the summary and keeps `-v`'s
    lines off the terminal (`-quiet`). `-slow` and its sentence are what
    is left to build.
  - Second part, in the daily run on `main` only, the one place where
    nothing else uses the machine: after the full bucket, the regression
    bucket's own command with `-v` (its cost on lavapipe has to be
    measured first: `render -short` is estimated at ten minutes there,
    and the job has 80), the times kept as an artifact (package, test,
    seconds) and compared with the last daily run's. The scheduled run,
    which no merge waits for, fails when a test that is not marked took
    half as long again and 5 s more than the day before, or a package's
    `-short` time grew by a quarter. Lavapipe's times are not a GPU's
    (`render` is five times as slow there, and unevenly), so this holds
    growth and not the 5 s line; the hosted runner varies by a fifth
    from run to run (`render` 28 to 35 minutes), hence a half and a
    quarter.
  - Set aside: counting work in place of time (frames times pixels a
    test renders, from the test rigs, with a budget for an unmarked
    test). It could not flake, but it sees only what the rigs count and
    nothing of shader compiles, which are most of a short test's time.
- Held by long tests only (the table is in docs/headless-and-ci.md,
  "What the regression bucket keeps of a long test"): packaging
  (`script/cmd/package`'s three tests build and launch a program and have
  always skipped under `-short`); translucent things under temporal
  anti-aliasing (glass, smoke); the fps report's determinism, and that
  the bench's captures decode; the nod and the culled picture on the
  slice's route; seven of `Post.Warm`'s nine branches and all of
  `WarmTraced`'s (`TestPostWarmDefaultLook` warms the default look
  only); that a toggled effect gives the picture of one that was always
  on, effect by effect (`TestPostTogglesEverything` holds lazy against
  eager, and its comparison with "always on" sees auto exposure alone).
- `audio`'s `TestWinmmRecoversFromAStall` runs nowhere on CI as far as
  anyone has shown: it is Windows-only and needs a sound device, so not
  on the Linux job, and the Windows runner is not known to have one. It
  is long, and fails beside other packages (board issue #338): it runs
  where someone runs the full bucket, or it by name, on a Windows machine
  with sound.
- The regression bucket tests four packages at a time because sixteen at
  once failed tests on the laptop that pass alone (`audio`'s
  `TestReviewCI334LateJudgedByLongWrites`, since judged beside a control
  device as `TestStats` is, 20 of 20 at the start of such a run; `gpu`'s
  `TestWriteTextureBandsChunks`, whose helpers now say why a device did
  not open, which is still not known). The full bucket run by hand on
  such a machine still tests one package a core (`GFX_TEST_FLAGS=-p=4`
  there).
- The bucket's times and its verdict assume a GPU nothing else is using.
  Beside a program that draws, `gpu`'s `TestTimestampPasses` fails (16 of
  38 runs for the reviewer, 2 of 20 starts of a regression run here) and
  every time is longer (`render -short` 371 s against 122). Nothing in
  `check.sh` looks at the GPU's use.
- `render` on lavapipe is split over six jobs (#342), and the slowest
  share is held up by one test: `TestReviewG315R2BandBehindOtherMovers`
  took 481 s in run 51730278244 (2026-12-25), 18% of the package and more
  than half of its share's 852 s (42 s on the laptop's GPU), and 407 s of
  its share's 767 in the first run in six (52068521663, 2026-12-27). **It is the
  first to shorten** (it, or what it draws on a software adapter): without
  it the six shares are 235 to 461 s and four would be 454 to 760. After
  it, in that run: `TestPostTogglesEffects` 108 s, `TestPostTAAVelocity`
  92, `TestInstanceLightCull` 86, `TestReviewG316OffVariants` 63,
  `TestTAAFramesTranslucent` 60; then `TestShadowCacheIdentity` 56,
  `TestReviewG315R2StillThingsWithoutVectors` 55, `TestPostTAAMovers` 54,
  `TestReviewG315R2PlainDrawBandWithVectorsBound` 54,
  `TestReviewG315UncoverAndCover` 52, `TestPostSkipsIdlePasses` 43,
  `TestPostTargetBytes` 41, `TestReviewG315R2SlowPanWithoutVectors` 41,
  `TestMaterialARMGateNeutral` 34, `TestReviewG316PathTracerMean` 29,
  `TestReviewB339FirstFramesSeeTheFaults` 27, `TestTAAFramesPan` 26,
  `TestTAAFramesMovers` 26, `TestPostTAAVelocityStaticScene` 25,
  `TestMaterialIdentity` 22, `TestEmitter3DUnderReconstruction` 19,
  `TestMaterialUVTransformNeutral` 19, `TestFootIKCameraCut` 18,
  `TestTAAFramesFirstFrames` 17: the 25 slowest took 1,549 s of the
  2,678. When `render` grows, read the shares again from a run's logs
  (`== test times`; docs/headless-and-ci.md): the rule is that the slowest
  share ends in under half its timeout on a slow runner, by the plain hash
  of the names first, and a salt only if no number of shares does it.
- **Not explained:** `examples/fps` and `examples/slice` took 300 s each,
  to the second, in four runs in one job that started between 03:27 and
  04:21 UTC on 2026-12-25 (51716983054: 300.8 and 300.4 s; 51720599723:
  300.2 and 300.4; 51723741576: 300.7 and 302.9; 51723734098: 300.6 and
  301.2; `examples/sceneeditor` 73 to 75 s in all four), and
  `TestReviewG330FirstEmitterFrame` of `examples/slice` failed in the last
  two (since changed, `dfae8bc`). In the other runs they take 120 to 135 s
  and 131 to 161 s, and `sceneeditor` 31 to 35: in the run before those
  four (51709553306), in the split run's `linux rest` (124 and 151 s,
  51730278244), and in five later runs in one job, two of them of the
  same commit, `2a97ee7` (51875776369, 52033983032). So it is neither
  the code nor the split, nor the 44 minutes of `render` before the
  examples in the same job, which the later runs had too: it was something
  about those runners in that hour, in which `render` itself took no
  longer than usual (2,587 to 2,635 s). What is not explained is the
  number: the two packages usually differ by a fifth and both stopped at
  300 s, as if held to five minutes, and nothing in either package's tests
  or in the framework waits 300 s. (One earlier run, 51700964178 at 01:21
  UTC, had 288 and 268 s; and in the first run in six, 52068521663 on
  2026-12-27, `linux rest` had 168 and 194 s, and `sceneeditor` 43.) The
  examples' timeout on CI is 15 minutes for
  this, where 10 would do for 194 s; a `linux rest` log now lists the
  examples' tests by time (`== test times (tests (examples))`), which is
  where to look the next time it happens.
- Not yet seen on GitHub, because no run of the workflow as it now is has
  failed or been cut off: the summary page of a failing run and the
  `check-linux-rest`, `check-linux-render-1` to `-6` and `check-windows`
  artifacts; a job that is cancelled or
  runs out of time (that its upload and its "cut off" summary then run,
  under `cancelled()`); and any pull request at all (one from a
  `board/**` or `task/**` branch runs twice, by its push and as a pull
  request: skipping the second left a branch cut before this workflow
  with no run, so it is not skipped). The actions at their current major
  versions (checkout, setup-go and upload-artifact v7, on Node 24) ran
  clean in run 51255773219.
- The report's summary, not its status, is still wrong in two cases a
  review found on real output: a parent's message printed after its
  subtests is listed under the last subtest (without `-v` only: under
  `-v`, which a run that keeps a record now is, each has its own lines),
  and an example's `got:` and `want:` lines are missing. On Windows the gofmt
  stage of `scripts/check.sh` does not leave out `build/` (`gofmt -l`
  prints `build\…` there). `TestStats` in `audio` with `GOMAXPROCS=1`
  cannot tell a mixer that spins before a block from a late machine.
- The build cache goes stale. `setup-go` keys it on the two `go.sum` files
  and saves it once a key, so it holds what the first run with that
  `go.sum` built until `go.sum` changes (the builds took 57 s, 61 s and
  39 s in a green run). Correct, and less useful with time.
The scripts are committed without the executable bit, so the workflow
calls them through `bash`. The one timing test that flaked in a loaded
sweep (`gpu` upload cliff) now takes the best of three measurements.

### Licence audit (2026-11-06)
GPUI (Apache-2.0), Microsoft Terminal (MIT), Evan Wallace's shadow
technique and the GFM spec text (CC-BY-SA, test data only) are attributed
in `NOTICE`; `examples/images/assets/logo.png` is ours (generated for the
image examples, commit b847dc2). The QML-Examples-Collection corpus is
**GPL-3.0**: the corpus pages are not in the repository, but the Go ports
in `examples/qmlgo` and the screenshots in `script/gml/check/qml-examples`
derive from it, so both directories now carry the GPL-3.0 text and say so
(README, NOTICE); v0.1.0 had published them as Apache-2.0. The corpus
author's README says he is considering relicensing to MIT: asking him for
an MIT/Apache grant would let those two directories rejoin the rest.

### Versioning
`v0.1.0` is tagged and public (2026-11-06, github.com/sushvibez/gfx),
before CI and the licence audit above: both still apply to the next tag.
The framework is one module; `examples/` replaces it with `../`, so a
tag needs nothing more. The Markdown editor (`markdown/`, the
Obsidian-class editor app) moved out to its own project on gfx
(2026-11-08); gfx keeps `md`, the parser, layout and ui element. The projects in the umbrella keep `replace … => ../gfx` until
gfx settles and a project is released.

### Sign-off enforcement
CONTRIBUTING requires a DCO sign-off; nothing checks it yet. Install the
DCO app and add the ruleset as the README's "Maintainers" section says
(deferred, 2026-11-06).

### Sample assets
`scripts/fetch-fonts.sh` downloads the images the `.gml` gallery pages
reference (`build/images/img1..6.jpg`, `anim.gif`); the pages reach them
by a relative path from `examples/qml/gpui/`. A fetched sample set for
the FBX pipeline is missing: `render/fbx`'s real-asset tests, the `render` skinning
benchmarks, `examples/actor` and `examples/actorblend` want a rigged
Mixamo-style character under `GFX_FBX_ASSETS` and skip without one. Find
a CC0/CC-BY rigged FBX and add it to `scripts/fetch-assets.sh`.

## Next

### ffi: what is left of "a Go callback moves the stack inside a native call" (2026-12-22)
Closed on 2026-12-22, and without an exception since 2026-12-23: nothing
native code reads or writes is on a goroutine's stack (docs/gpu.md,
"Stacks, callbacks and what a call may be given", has the evidence, the
wgpu entry points that call back and the rule; `ffi/callback_stack_test.go`,
`ffi/escape_test.go`, `gpu/writeblock_test.go` and `gpu`'s
`TestNativePointersGoThroughFFI` hold it). A stack moves at any Go
function's prologue, by growth and by a collector's shrink: inside a
callback, and also on the way into a call, before the native function
has run. So no amount of room left on it was ever a fix, and neither is
knowing that the native function is done with some memory early (the
first version left upload bytes on the caller's stack on that ground;
they now escape, and small per-frame blocks go through
`gpu.Queue.WriteBlock`, which copies them). Left open:
- **arm64 has not been run.** The block pool is one Go file for amd64
  and arm64 and the arm64 trampoline is untouched, but the tests that
  move the stack under a call have only run on linux/amd64 and
  windows/amd64. Run `go test ./ffi` on an Android or other arm64
  device (the tests need only libc).
- **A call costs about 20 to 25 ns more on the SysV platforms** (31 to
  52 ns for libc `labs` on linux/amd64, and about 3 ns more since the
  block is returned with a `defer`; Windows is unchanged): two atomic
  operations to borrow and return the block the trampoline writes the
  result into. cgo's way has no such cost: the block stays on the stack
  and the trampoline finds it again after the call from the top of the
  stack (`_cgo_topofstack`). That ties both trampolines to a runtime
  symbol and needs an arm64 device to verify.
- **`ffi.Callback` is still purego's off Windows**: three allocations a
  callback (`render`'s `callbackAllocs`: a frame that collects GPU pass
  times allocates three times on Linux and never on Windows). A
  trampoline of its own removes them.
- **Setup calls allocate their descriptors**, as the price of the
  compiler keeping them off the stack: one or two small objects for
  each resource, pipeline, view with a descriptor or bind group
  created. Nothing in a warm frame (`render/allocs_test.go`); a renderer
  that makes bind groups every frame pays two more allocations for
  each. `gpu.Device.CreateBindGroup` could borrow its entries from an
  `ffi.Pool` if that shows up.
- **`WriteBuffer` of a local allocates it.** The framework's own
  per-frame writers of small blocks use `Queue.WriteBlock`; code outside
  this repository that builds a uniform block in a local and calls
  `WriteBuffer` every frame now pays one allocation a write until it
  does the same. The setup-time writes in `render` that still do so
  (the clip mask's identity block, the cloud noise bake, placeholder
  images) were left as they are.
- **`app` and `audio` were read, not converted.** On Windows the calls
  that run the window procedure inside them are given their pointers
  either as typed pointer parameters of `Lib.Bind` function values (an
  indirect call: the argument escapes, and purego keeps it alive) or in
  `LazyProc.Call`'s argument list (`go:uintptrescapes`), and no nested
  address of a stack object was found. That does not hold for a
  `uintptr` parameter of a bound function: a pointer converted for one
  neither escapes nor is kept alive, and purego's reflection path lies
  between the conversion and the native code. The X11 layer's
  `xChangeProperty` calls are written that way, with stack locals
  (`app/x11_linux.go`, `app/clipboard_x11_linux.go`,
  `app/icon_x11_linux.go`): open, a ticket of its own. Xlib is given no
  Go callback there, but none is needed for a stack to move before the
  call. The two packages have 34 plain `uintptr(unsafe.Pointer(...))`
  conversions and no test like `gpu`'s.
- **The source test sees spelling**, not types: `gpu`'s
  `TestNativePointersGoThroughFFI` lists what it misses in its comment
  (a pointer reaching the conversion through a field or a call result,
  a punned word, the elements of `CallStack`'s and `CallF`'s slices,
  a missing `KeepAlive`). A check on types (`go/types`, per platform)
  would close the first; nor is a block a native library keeps after
  the call returns covered (wgpu keeps none).

### Android: recreate the surface when the window comes back (2026-10-15)
A locked screen destroys the activity's window; the GPU surface belongs
to it and nothing recreates one, so the backend exits the process on
`GFX_EV_WINDOW_DESTROYED` rather than leave a black activity. The fix is
a surface-lost signal from `app.Window` and `plat.NewSurface` again in
every frame loop (`ui/shell.RunGame`, the examples), with the program's
state kept.

### gml frame cost (2026-10-10)
509 → 147 µs on the buttons page; pages built out of delegate rows moved
much further. What still rebuilds is animating content; the next
measured step is skipping a cached row's scope declaration, and buttons
needs a layered scope to go further. → [`script/TODO.md`](script/TODO.md).

### QML parity review (2026-11-28)

The GML column of the [review ledger](script/gml/check/REVIEW-STATUS.tsv)
has nine pages under review and 56 pending. Use
`scripts/qml-trio.sh <page>` to compare Qt, GML and the Go port.
Record visual and interaction results in the ledger, starting with
controls, focus, overlays, lists and editable text used by the slice.
Keep page-specific issues in [the GML TODO](script/TODO.md).

### Verify on devices and in a browser
Android touch, Android audio and clipboard, and web audio and clipboard
are compile-checked (NDK clang, js vet) and the Android pieces ran on
one phone (2026-10-15); the web pieces have not been exercised in a
real browser. In headless Chrome (SwiftShader, 2026-12-02), `triangle`,
`cubes`, `materials`, `model`, `particles`, `viewport3d`, `partviewer`
and `fps` load and run their frame loops, and file loading and readback
pass; headless Chrome blanks a presented WebGPU canvas. In desktop Chrome
on an NVIDIA GPU (2026-12-02) `cubes`, `materials` and `fps` hold about
60 fps without errors and `gfx.captureFrame()` works (`materials`, `fps`).
Textures decode on the main thread, so the page freezes about 0.25 s per
1K JPEG while a scene loads. Win32 handles `WM_TOUCH`
(`app/win32_windows.go`: `TouchEvents` in logical pixels, the primary
contact mirrored onto the mouse stream); no run on a touch screen is
recorded here (2026-12-11).

## Missing features (DESIGN.md Phase 4 and the status notes)

- **`mem`** (§7): still a doc-only stub. Arena allocators with Frame /
  Scene / App scopes, typed pools, `Handle[T]`, and the 0 allocs/op
  benchmarks that guard hot paths — none of it exists yet.
- **`core`** (§3): `PropertyRef[T]` (the Property API over an ECS column
  row) is not built.
- **`ecs`** (§4): sparse-set columns rather than archetype tables; no
  system scheduler (and the js/wasm single-thread policy it must carry);
  no change detection beyond the GPU-shared pools.
- **`scene`** (§4.1, §6.3): `gml.SceneView` already builds draw data
  and mirrors colliders. `scene/scenefile` (2026-12-11) has the saved
  form: a versioned document with migration, stable node IDs, typed
  components (`mesh`, `light`, `collider`, or registered), instances with
  overrides, and `Live` with `Create`/`Ready`/`Destroy` hooks. The gap is
  the runtime: only `examples/sceneeditor` uses it, nothing turns its
  components into draws, lights or physics bodies, and `scene.Tree` itself
  has no typed nodes, names or signals.
- **`render` post and lighting** (§9): HDR post, camera-reprojected TAA,
  spot shadow maps, quality tiers and optional software-traced lighting
  are implemented, and TAA follows per-object motion vectors for material
  draws (rigid, instanced, GPU-skinned; `render/velocity.go`). Open there:
  motion for the plain `Draw*` path and CPU skinning, motion blur from the
  same target, and the main pass's cost while it writes them (+40 to 50%
  on the development machine: only what moved could be drawn into the
  second target). Add
  a specular environment (diffuse indirect light is baked into probes,
  see the next row). Shadow updates are cached and budgeted (roadmap
  G3-13: a map whose light and casters are unchanged is left alone,
  GPU-skinned casters included; `SetShadowBudget` limits the passes
  redrawn a frame and `ShadowStats` reports them; the spots' maps hold
  skinned material casters). Open there: static and moving casters
  still share one map, so one moving caster redraws all of the maps it
  is in; the limit counts passes, not their cost; no quality tier sets
  one; a lamp that moves every frame is drawn outside the limit every
  frame; views that share a renderer under a limit, a `Begin` each, are
  not promised a turn at the sun's map or the sky map (with every pass
  dirty the order of the turns can fall on one view every time:
  `TestReviewG313R3ViewsInTurn`), which wants the renderer to know its
  views. Evaluate temporal
  filtering for raster AO and volumetrics, planar reflections
  against the slice (GPU particle simulation is in, see the GPU
  particles row below). Lens flare is in
  (`PostSettings.LensFlare`, `LensStreak`, `LensDirt`; `TestPostLens`).
  [Traced lighting status and measurements](docs/notes/raytracing.md)
- **`render` baked indirect light** (2026-12-22, roadmap G3-16): probe
  volumes of ambient cubes, baked on the CPU by a path tracer over the
  trace scene, saved as content, blended by the material shader in place
  of the ambient term and faded into it at a volume's faces
  (`render/probes.go`, `probebake.go`, `probefile.go`, `probegpu.go`;
  `examples/slice` carries a bake of its room; docs/3d.md "Baked indirect
  light" has the budget, the GPU time and the limitations). Open:
  - no specular environment (reflection probes or a prefiltered sky);
  - nothing between a probe and the surface it lights, so thin walls
    leak (per-probe depth or a validity mask);
  - the bake is one goroutine on the CPU, about 1.2 to 2.4 M rays a
    second (a GPU bake on `traceWGSL`, or one goroutine a volume; it can
    be watched and stopped through `ProbeBake.Progress`, 2026-12-24),
    and it holds the sun and the sky only, not the local lights or
    emission;
  - `GlowSkyLight` is added inside a volume as outside (a bake's sky has
    no glow, so it is not counted twice, but a room's walls do not keep
    it out unless `SkySheenTrace` finds them); the traced bounce is not
    added where the light is baked (2026-12-24: it was, and counted the
    first bounce twice), so inside a volume nothing follows the sun or a
    moved crate. A bake with the glow in its sky, or a volume that marks
    itself an interior and shuts the glow out, would close the first;
  - an ambient cube is as much as 42% of the arriving light off for a
    small bright source between the axes (docs/3d.md, "What a probe
    is"): spherical harmonics of order 2 hold such light better, at 27
    floats a probe for 18;
  - the probe file has no checksum (damage that leaves finite values
    reads as light), and a fade is a face's own, so the light past an
    open face ends sideways over the side faces' short fades
    (`examples/slice`: 0.0238 a metre against 0.0036 along the walk);
  - nothing has run where `int` is 32 bits (the counts are guarded by
    reading);
  - a pixel inside the box that holds every volume asks each volume in
    turn: two vectors read for a volume it is outside of, about 3.5% of
    a cheap main pass a volume on the integrated GPU, so +30% between
    eight volumes for pixels that take no baked light (docs/3d.md, "GPU
    time"). The set's head has three free words: a coarse grid of bits
    over that box (4×4×4, "a volume reaches this cell") would answer
    most of a yard in one test;
  - a frame with both probes and `TracedBounce` loops over the volumes
    twice (`probe_light`, then `probe_share` for the bounce): ×1.63
    between eight volumes where the probes alone are ×1.33, ×1.86 inside
    one of eight for ×1.53 (review r2's measurement, docs/3d.md). One
    loop that returns the light and the share when the bounce is on
    would take the second away;
  - nothing ties `MaxProbes` to the volume record's 16-bit packing of
    its counts and first probe: raising it past 65,535 would wrap
    without an error; and `Check` has no upper bound on a probe's value
    (two overlapping volumes of 3e38 sum to infinite pixels);
  - only the material pipelines read probes: not particles, emitters,
    rain, haze or the plain `Draw*` family, and not a model on the plain
    path (one without maps under an LDR camera, unless
    `Renderer3D.ModelMaterials` is set, which a level with a bake should
    do and `examples/slice` does; a CPU-skinned model never), and moving
    objects give the probes nothing;
  - the material fragment stage is at WebGPU's default limits: 8 of 8
    storage buffers and 16 of 16 sampled textures
    (`TestProbeBindingBudget`). The next thing it reads has to share a
    buffer: the trace scene's three could be one, or the frame block a
    uniform;
  - `PathTracer` keeps its running mean in RGBA16Float and loses light as
    frames add up: the reference room's floor in shade reads 0.0087 at
    32 frames, 0.0082 at 256 and 0.0064 at 2048, and a sunlit floor
    falls to its direct light alone. `TestProbeAgainstPathTracer` stops
    at 48 frames for that reason. It wants a 32-bit float target (the
    `gpu` package has no such format yet) or a sum kept beside a count.
- **`render` clouds** (2026-12-09): volumetric clouds are in `Post`
  (`Atmosphere.Clouds`), with shadows on the ground, the sea, particles
  and in the light shafts. Left, in order: a measurement on an RTX 3050 laptop (the tiers' budgets
  are estimates); a look at the history in motion; flying through the
  layer; PTG's renderer marching the shared `wgsl.CloudVolume`; mips for
  the noise; clouds in the sky's reflection.
  [Status and measurements](docs/notes/clouds.md)
- **`render` animation layers** (2026-12-22, roadmap G3-26):
  `AnimationPlayer.Layers()` holds ordered layers above the base pose,
  each with a player of its own (a clip, a crossfade or an `AnimStates`
  machine), a weight and a `JointMask`, blending by override or
  additively; weights fade on ticks and `PlayAction` plays a clip once
  with a fade in and out (`render/animlayers.go`, `docs/3d.md`;
  `examples/slice -nod`). Joints outside a mask keep the base's value bit
  for bit, and IK solves after the layers. Open: an additive layer's
  reference is one fixed pose (the rest pose, or a clip at a time through
  `SetReference`), not a second clip sampled in step;
  `AnimLayer.Name` must not change after
  `Add`; an action started from another layer's callback starts a tick
  later; no blend tree (roadmap G3-27) and no run on a real rigged
  character yet (`GFX_FBX_ASSETS`).
- **`render` GPU particles** (2026-12-22, roadmap G3-29):
  `Renderer3D.NewEmitter` makes an emitter stepped by a compute pass on
  fixed ticks, seeded so a run replays exactly, with a fixed capacity
  (65,536 by default) where a spawn over it replaces the oldest; the CPU
  rule in `render/particles` (`Emitter.Step`) is the oracle the GPU state
  is compared with, and the fallback where compute pipelines are missing
  (`render/emitter3d.go`, `docs/3d.md`; `examples/fps -sparks`). On the
  Intel integrated GPU the simulation costs under 0.2 ms at 65,536
  slots; the draw is what costs (about 2 ms of glows, 6 ms of lit puffs
  at that size). Open: spawns come from a box with a velocity cone (no
  mesh shapes), the ground plane is the only collision (not the depth
  buffer), blended particles are drawn in slot order, not back to front,
  the forces are gravity, drag and wind, the tick counter wraps after
  2^32 ticks, at most 64 pending steps are kept, and it has not been run
  in a browser or on a discrete GPU.
- **Emitter resources** (2026-12-24, roadmap G3-30): an emitter's
  description is a file (`<name>.emitter.json`, `render.DecodeEmitter`,
  `EncodeEmitter`, `ValidateEmitter`), cooked by `render.EmitterCooker`
  into the package; `examples/sceneeditor` edits its rate and bounds in
  the inspector with undo and runs it in the viewport, and
  `examples/slice` ships one and runs it from the installed package
  (`docs/3d.md`, "Emitter files"). After the review (round 1): any finite
  description runs in a time that follows its capacity (the CPU step
  writes a slot once, the spawn count stops at 2^64), so the validator
  bounds no number from above; an emitter's draw pipelines are built by
  `NewEmitter` and counted by `PipelineCounts`; the editor's save is
  whole files, applies a typed field first and keeps the built-in
  sparks' file. Open: the inspector has the rate and
  the bounds only (the other 21 fields are edited in the file, and the
  capacity cannot change in a running editor); one emitter a level in the
  slice and no library of effects; no curves over a particle's life
  beyond the two ends the type has; the emitter is not picked in the
  viewport and its bounds are not drawn there; nothing checks that the
  particles stay inside the bounds a designer types (the slice's test
  does for its own file); the `emitter` scene component is the editor's
  own (`scenefile.Register`), not one of scenefile's, and nothing but the
  editor reads a scene with one; an emitter on a node an instanced scene
  brings is not opened; `content.DefaultCookers()` cannot hold the cooker
  (layering), so every cook that has emitters must name it first and one
  that forgets cooks the file as plain data (the slice refuses that); no
  hot reload of a changed source in a running game; not run in a
  browser. From the review, left open: `-emitter file` gives its one
  file to every emitter node of a scene (two resources would save to
  it); the preview runs on the wall clock and the slice a tick a route
  tick, so a `tick` other than 1/60 plays at another speed in the game;
  the editor says nothing when a typed rate is more than the capacity
  holds (every slot is then replaced each tick) and draws no bounds;
  a failed rename's status has two full paths before the reason, and a
  kept sparks' file is announced "as an earlier run saved it" also when
  it never was;
  `fps -sparks` makes its emitter in a frame, which now carries the
  pipelines' build (about 0.4 s once; the events say "warmed", since no
  draw was waiting, though a frame was); `particles.LiveAt` walks back a tick at
  a time (at most the ticks of the longest life, arithmetic only);
  `Emitter3D.Flush` after `StepTime` with a tick of microseconds submits
  a dispatch for every eight pending ticks, however many; the atomic
  save is by construction (a temporary file and a rename), with no test
  that interrupts a write; `script/cmd/cook` has no data cooker, so it
  cannot cook the slice's content whole.
- **`render` inverse kinematics** (2026-12-11): `Model.IK()` has
  two-bone, FABRIK and aim goals with weights, model- or world-space
  targets, solved in hierarchy order on the world matrices after the
  clip is sampled (`render/ik.go`, `docs/3d.md`). Open: per-joint angle
  limits and hinge axes (FABRIK and the pole are unconstrained), twist
  spread over twist bones, an example. Tested on synthetic rigs and the
  chain fixture only: no run on a real rigged character yet
  (`GFX_FBX_ASSETS`).
- **`render` foot placement** (2026-12-22, roadmap G3-28): `FootIK`
  puts a character's feet on the ground a caller's `GroundQuery`
  reports, lowers the pelvis for the lowest foot and turns the feet to
  the ground's normal, at bounded per-tick rates, inside the rig's one
  hierarchy pass; contact is the animated foot's height and speed; a
  contact foot is within `FootTolerance` (0.02) of the ground
  (`render/footik.go`, `docs/3d.md`). The legged fixture is
  `render/testdata/biped.glb` (idle and walk, generated by
  `render/biped_fixture_test.go`). A pelvis has one placer, and a
  leg with a pole is solved at every pose. Open: a planted foot is not
  locked (a crossfade slides it, and a foot that lands on a riser's
  edge is out by up to the rise for its ramp or, within `GroundHold`
  of the edge, for as long as it stands there); contact is one-sided
  (a sole the clip holds under its own plane counts as planted, and
  stands that far under the ground); a pole or `Soft` on a leg is
  switched on at once, not eased in, and is not blended by `Weight`; a
  `Soft` on a leg pulls the foot short of the clip's own wherever the
  clip holds the leg near straight, on level ground too (the tolerance's
  fifth exception; a soft zone measured from the clip's own reach would
  not);
  placers on two pelvises of one model, one below the other, are not
  tested; a foot is a point under its joint (no toe or heel, and a
  swinging foot is not steered around a step's nose); the rate limit is
  linear, not a spring; the character's transform is taken as upright
  and must move smoothly in height; the ground is asked again at every
  pose of a tick (twice where a transition starts); `examples/slice`'s
  walker has no legs and stands in place, so foot placement is not in an
  example yet; no run on a real rigged character (`GFX_FBX_ASSETS`).
- **`app`** (§8): native Wayland, macOS/iOS windowing and input, and a
  GPU-free headless backend. Native child windows already work on X11
  and Win32. [Platform support matrix](docs/platforms.md)
- **`gpu` and `render` performance**: measure pass timing, command
  encoding, uploads and pipeline creation on the replay. Add render
  bundles, indirect draws, GPU culling or shared compute skinning
  when the measurements justify them. Explore persistent pipeline
  caching separately from manifest-driven warmup.
- **Mesh cooking and LODs** (2026-12-14): the load-time pieces exist and
  the cook does not use them yet. Done: depth and shadow passes draw from
  a position-only index buffer (`render/shadowindex.go`);
  `OptimizeVertexCache` and `OptimizeVertexFetch` (`render/meshopt.go`)
  order a model's triangles and vertices behind
  `Renderer3D.OptimizeModels`, off by default because triangle order
  matters to blended and dissolving surfaces; quantised glTF
  (`KHR_mesh_quantization`, `gltfpack`'s default output) loads, checked on
  hand-built files, not on a real `gltfpack` output; `Model` picks a LOD
  by projected size (step 3 above). Open: `gltfpack` or the ordering
  passes in the cook, so shipped meshes arrive ordered; a simplifier with
  an error bound and attribute awareness (the levels come from vertex
  clustering today); `EXT_meshopt_compression`. Ports, not the library
  (no cgo). Meshlets wait for cluster streaming.
  [What to take](docs/notes/outside-projects.md#meshoptimizer--use)
- **Foliage material** (2026-12-08): no leaf shading or wind. A foliage
  variant of the material shader (backlit translucency, shadow tint, rim,
  crown warmth), camera-facing leaf cards and height-masked vertex wind
  weighted by UV1; reimplemented from the idea, not from the
  non-commercial source. Near trees only; far ones are the impostors
  below.
  [What to take](docs/notes/outside-projects.md#foliage-mass-prototype--ideas-and-assets-only)
- **`render` APIs**: define a user-facing shader API and choose adaptive
  flattening defaults for pixel-space paths. The render graph has HDR
  and depth transients, buffers, imports and history pairs (roadmap
  G3-11); what uses it is `Post`'s bloom chain behind `Post.UseGraph`.
  Left: `Renderer3D`, the rest of `Post` and the 2D UI path on it, and
  per-pass instrumentation (2026-12-11).
- **`render` impostors** (2026-12-09): nothing draws a far tree or prop
  as an impostor yet. Build a rasterised octahedral impostor: a bake
  that renders a model from a hemi-octahedral grid of views (start at
  8×8) into albedo, normal and depth+coverage atlases, frames cropped
  to the model, mips weighted by coverage; and an instanced billboard
  pass whose fragment shader marches the baked depth in the chosen
  view's orthographic space (fixed step bound, front crossings only,
  a thin shell behind the surface, coverage decided once per crossing)
  and writes depth. Pick one of the three nearest views at random per
  pixel and let `PostSettings.Temporal` average it, with a three-view
  blend when the filter is off. Store the length of the averaged
  normal per texel so a crown lights like many leaves, and dissolve
  mesh against impostor with one shared random number so one copy
  draws at each pixel. Both renderers need it (`Renderer3D` and the
  games' `ptg/draw`), so the WGSL goes in `render/wgsl`. Open: atlas
  memory without BC compression (optional in WebGPU, mostly absent on
  phones), overdraw in dense stands on integrated graphics, shadows
  cast by impostors. Start with a few species and measure. Reference
  for the techniques (hardware ray traced, so not portable as it is):
  github.com/SamG-Coder/SmartImposter, `shaders/impostor.rint` and its
  README §2–§6.
- **`ui`**: light, dark and scoped themes and a draggable `TextArea`
  scrollbar are implemented, and so is text undo and redo (`ui/undo.go`,
  one history per `InputState`). `ui.Rich` is read-only coloured spans.
  Track rich-text editing, complex-script
  shaping, bidirectional text and platform IME behavior. Keep
  QML-specific behavior gaps in [the GML TODO](script/TODO.md).
- **`script`** (§6.2, Phase 4): XGo integration, hot reload of Go-level
  code, editor seeds. The `.gml` engine is the DSL that shipped instead;
  full QML compatibility is staged in `script/TODO.md`.
- **`audio`** (2026-12-11): the software mixer has voices, stereo pan,
  buses with ducking and a limiter on the master; `Voice.Place` sets
  volume and pan from a listener and a distance model (no HRTF, Doppler
  or reverb); `Device.Stream` decodes WAV, Ogg Vorbis and MP3 a chunk at
  a time; Windows plays through WASAPI, with waveOut where it cannot be
  opened. Exercise stalled-device close
  on real ALSA, WASAPI, WinMM, Web Audio and AAudio backends.
- **`physics`** (2026-12-11): of P3+ of `physics/PLAN.md`, `p3` has a
  ball joint (`AddBallJoint`) and a sweep that stops fast spheres and
  boxes at the first surface (`sweepFast`), and `physics/p2` is the 2D
  variant (circles, boxes and slopes, queries, a character controller,
  areas, dynamic bodies without rotation, distance joints; no broad
  phase). Left: the other joint types, limits and motors, ragdolls,
  GJK/EPA with dynamic capsules and hulls, and in 2D polygons, rotation
  and a broad phase.
- **Accessibility bridges** (2026-11-08): `ui.AccessTree` and the kit's
  roles exist (`ui/access.go`, gml's `Accessible.*`); nothing presents
  them yet. In order of effort: the web (mirror the tree into hidden DOM
  nodes with ARIA roles, focus and live updates), Windows (UI Automation
  providers over COM, no cgo), Linux (AT-SPI over D-Bus). Also: announce
  focus and value changes, and keyboard access for the controls that
  still lack it.
- **Showcase demos**: geometric algebra, an anime.js-style landing page
  clone, a procedural-generation demo once such a library lands.

## Missing tests

- `mem` has nothing to test yet; `gpu/plat`,
  `ffi/cmd/ffigen`, `script/cmd/gfx` (a golden test over the generated
  WGSL would do) have no tests.
- `scripts/check.sh` captures settings, kitchensink, frost and controls.
  Extend headless coverage with the GML and 3D slice replays.
- The standard sweep builds and vets js/wasm. Add runtime tests. A wasm
  test runner (`go test` with `GOOS=js` and a Node exec wrapper) over
  `core`, `ui` and `md` would cover the platform-independent layers.
- The FBX real-asset tests and skinning benchmarks need `GFX_FBX_ASSETS`
  and skip without it; see "Sample assets" above.
- Alloc-count guards (2026-12-11) hold the warm 3D frame
  (`render/allocs_test.go`), the bloom chain through the graph
  (`TestAllocsPostGraph`), `p3` queries (`TestQueryAllocs`) and a few
  others; add `testing.AllocsPerRun` checks for the 2D batcher, property
  re-evaluation and the UI frame loop.
- Android and device checks (`examples/devcheck`) are manual.
- `render/fbx` has a generated fixture (2026-12-11):
  `testdata/chain.fbx` and `chain.glb`, on which `Parse`, `ToGLTF`,
  `Retarget` and the weld run without assets (`TestSliceFBXImport`,
  `TestSliceRetarget`, `TestWeldChain`, `TestSliceCorruptVariantsFail`).
  Still skipped without `GFX_FBX_ASSETS` (Mixamo characters and
  clips): `TestHostileMeshSkin`, `TestHostileMaterials`,
  `TestExternalTextures`, `TestIdleClip` and `TestRetargetPairs` in
  `render/fbx`, and in `render` the benchmarks `BenchmarkSquad`,
  `BenchmarkSkinCQBSoldier`, `BenchmarkJointPaletteCQB` and
  `BenchmarkSkinScene18`; the tests of `gpuskin_test.go` and
  `skin_test.go` need no assets.

## Found while writing the docs (2026-10-31)

Small inconsistencies the documentation pass turned up, each one or two
lines of work; fix them as they are touched.

- **`app` on Android**: mouse and touch events are now logical pixels
  (physical / `Scale()`), as on every other backend, and the games'
  Android special cases are gone; not yet run on a device.
- **`gpu`**: No WGSL-reflection codegen for bind-group layouts; the web
  backend issues one JS call per encoder call. Web supports MSAA
  attachments and has no dual-source blending in the wrapper. `ffi.CallF` has no Windows implementation;
  the `go:embed` distribution of wgpu-native (DESIGN §6.1) is not built.
- **`ecs` / `gfx gen`**: one merged dirty span per frame uploaded via
  `WriteBuffer` (no persistently mapped staging, no double-buffered
  readback); `gfx gen` supports only `float32/int32/uint32/Vec2/Vec4/
  Mat4` (no arrays, nested structs, `Vec3` padding helpers), writes
  `gfx_gen.go` only, and is used by exactly one package.
- **`render` 3D**: the render graph has HDR, depth and RGBA8 transients
  with aliasing, buffers and history pairs (2026-12-11; it was RGBA8
  colour-only passes), and `Renderer3D` and the
  normal 2D UI path bypass it. Legacy draws use single instances and
  LDR shading. The material path supports instancing, HDR and local
  lights with a 16-light budget and up to four opted-in spot shadow maps.
- **glTF / FBX**: `AlphaMode == "MASK"` and `AlphaCutoff` are honoured
  on the material path, which `Model.Draw` takes for a masked primitive
  (2026-12-11); the base path, which a CPU-skinned item keeps, cuts
  texture alpha at a fixed 0.5; of the extensions
  `KHR_materials_pbrSpecularGlossiness` (diffuse only),
  `KHR_materials_emissive_strength` and `KHR_texture_transform` are
  handled (no Draco). A material has one UV transform and one UV set:
  slots with different transforms take the base colour's and a
  `texCoord` other than 0 reads set 0, each with a warning; a
  CPU-skinned item (the base path) ignores the transform. The emissive
  factor is a scalar (its largest channel) and needs an emissive
  texture. Morph targets,
  cameras and lights are not loaded. ASCII FBX is unsupported; FBX
  materials are diffuse + shininess only.
- **`scene`**: `Tree.Update` recomputes every node in one depth-ordered
  pass (2026-11-15; it rescanned the column once per depth level) rather
  than dirty subtrees only.
- **`physics/p3`**: dynamic bodies are spheres and boxes only (no GJK/EPA,
  dynamic capsules or hulls); the BVH rebuilds on every mutation instead
  of refitting. Contacts are cached for warm-starting. Measure stack
  stability before choosing solver changes.
- **Examples and scripts**: the web builds of `fps`, `partviewer` and
  `viewport3d` run in headless Chrome, and `fps` in desktop Chrome on a
  real GPU (2026-12-02); `partviewer`, `viewport3d` and Pointer Lock have
  not been checked on screen. `fps`'s level reads
  `../../build/textures/<name>_1k/<name>_diff_1k.jpg`, the layout
  `fetch-assets.sh` writes; the path is relative to `examples/fps`, so it
  is the repo's own `build/` from the repo root, `examples/` or
  `examples/fps`, and `/build/textures` on the web
  (`GFX_WEB_FS=build/textures`). `fps` does not read `GFX_TEXTURES`, and
  its web build with the textures served has not been run. The macOS and
  Windows paths of
  `build-apk.sh`/`build-wgpu-android.sh` are untested (no SDK on the
  machine that wrote them), and `build-apk.sh` still needs `zip`, which
  Git Bash lacks. `devcheck` keeps `-frames` only: it is the on-device
  check, and its pictures are the device's.
- **`script/gml`** (found while verifying `docs/gml.md`): regex values
  use Go's RE2: lookaround and backreferences do not compile.

## Later (deliberately deferred — build when asked)

### HVM2-style parallel reduction of the scene graph (2026-10-10)
Can the per-frame evaluation — property bindings, the element tree
rebuild, measure/layout over the scene graph — be expressed as
interaction-net reduction the way HVM2 (Bend's runtime) does it, so it
parallelises by construction? The dependency graph `core` already
tracks is the natural net; the question is whether the rewrite rules
stay local enough that independent subtrees reduce on different cores
without locks, and what that does to the single-owner threading rule.
Must degrade to one thread on js/wasm. Open: read the HVM2 paper,
prototype on the `core` dependency graph first.

### From the outside-projects note (2026-12-08)
Each waits on a measurement or a request; reasons and what to skip are in
[`docs/notes/outside-projects.md`](docs/notes/outside-projects.md).

- **Neural texture compression, decode at load only**: a WGSL port of
  RTX NTC's fallback decoder as a compute pass, transcoding to ordinary
  textures. Waits on texture download size being a measured problem.
- **`EXT_meshopt_compression` decoder in Go**: waits on mesh download
  size mattering (a web build), after the cook uses `gltfpack`.
- **Gaussian splats**: no splat renderer exists; deformation by an XPBD
  cage in `physics/p3` is the route if one is ever asked for.
- **gml, build once and patch by signal**: bind a `Property` straight to
  the element field it feeds instead of rebuilding rows. Waits on the
  memoisation in [`script/TODO.md`](script/TODO.md) running out.
- **Clouds, from Cloud Lab** (2026-12-20): the fade for a camera inside
  cloud (with "flying through the layer") and inspection passes with a
  split screen can go in whenever the clouds are next worked on; a cached
  light volume waits on the RTX 3050 measurement showing the light march
  as the cost; single authored clouds (anvil, wall cloud, lens) wait on a
  game asking.
  [What to take](docs/notes/outside-projects.md#cloud-lab--ideas-the-code-may-be-ported)
- **Radiance cascades** (2026-12-20): the 2D form is the way to build
  roadmap ticket G2-24 (2D lights and occluders) when a level needs it,
  with jump flooding first; the screen-space form through the trace scene
  is one candidate in G3-25 (the GI prototype), for the discrete GPU tier.
  [What to take](docs/notes/outside-projects.md#radiance-cascades--later-in-two-places)
- **noalloc: try its allocation checker** (2026-12-22): `//noalloc:root`
  checks a function's whole call tree for heap allocations, which is the
  "0 allocs in hot paths" check DESIGN.md §7 says is not set up. Trial on
  `AnimationPlayer.Advance`, `p3`'s queries and `scene.Tree.Update` with
  its baseline mode; add it to `scripts/check.sh` only if the findings are
  mostly real. Not installed or run yet, and unverified on Windows.
  [What to take](docs/notes/outside-projects.md#noalloc--try-the-checker-ideas-for-mem)
- **Ashen Engine: look at it once released** (2026-12-20): "Ashen Core"
  (AI-assisted 3D films on Windows, Python and OpenGL 3.3) is planned for
  GitHub on 2026-12-22. Read its licence, renderer and scene format then,
  and give it a verdict in the note or drop this row.
  [What to check](docs/notes/outside-projects.md#ashen-engine--to-look-at-once-it-is-released)

## Recently closed

Kept as one line each so the next person does not reopen them.

- **`render/camera`** (2026-12-14). The public camera package: a
  `Camera` value with `View`/`Proj`/`Ray`/`Project`, the Orbit,
  FirstPerson, Follow and FreeFly models (`Update(dt, input)`, no clock,
  no allocations), `Shake`, `Lerp`/`Blend`, and `appinput` for app mouse
  events. `examples/internal/orbit` is a wrapper over `camera.Orbit` and
  gives the same matrices bit for bit. No example uses the other models
  yet.
- **`ui/shell` options** (2026-11-06). One mapping (`Options.window`,
  `withDefaults`, `clearColor`, `resizeBand`) serves every runner, so
  `Run` now honours `Unmovable`/`Positioned`/`Fullscreen` and `MaxFPS`
  (it read neither), the game runners honour `Transparent`,
  `Undecorated` (border resize, `Frame.DragRegion` move), `FontPaths`
  and the hints, open hidden and show after the first present, and
  `RunGame2` gained per-window clears, `MaxFPS` and `MaxFrames`. The
  `Options` comment says which runner reads what; `app`'s package doc
  has a per-backend support table (child windows are X11 *and* Windows).
- **`MouseArea` gestures** (2026-11-06). `onDoubleClicked`,
  `onPressAndHold`, `onWheel` (Qt's angleDelta/pixelDelta, `accepted`)
  and `onPositionChanged` run with their `mouse`/`wheel` objects, and
  `mouseX`/`mouseY` are live, on the ui layer's new DivEl gesture
  handlers (`OnDoubleClick`, `OnPressAndHold`, `OnWheel`,
  `OnHoverMove`).
- **`script/gml` doc gaps** (2026-11-06). Spread in call arguments;
  `sort(compare)`; mutators on a temporary (`xs.slice().sort()`);
  `qsTr`/`qsTranslate`/`qsTrId` and the `QT_*_NOOP` markers; `o?.f()`
  on null short-circuits (it errored). Regex literals are RegExp values
  (`test`, `exec`, `source`/`flags`, `RegExp(src, flags)`) and
  `replace`/`replaceAll`/`match`/`search`/`split` take them; the
  validator already matched. `Connections` accepts the Qt 5
  `onX: …` form and reaches signals declared in markup with their
  arguments, and a declared signal is callable as `id.signal(…)`. `Keys`
  events carry `modifiers` (with `Qt.*Modifier`), letters, digits,
  F-keys, paging and punctuation codes, honour `event.accepted` (an
  unaccepted key falls through, Qt's rule; ui gained
  `DivEl.OnKeyAccept`), and `Keys.onLeftPressed` and the other
  key-specific handlers exist. `ListView.Horizontal` (now Qt's value, 1)
  lays out sideways, and `header`/`footer` build. `LoadStringAt` and
  `Document.SetLenient`; a `Loader` source resolves against the
  directory of the file it is written in (it used the document's).
  `Qt.locale(name)` knows common locales. Tests now cover the statement
  forms, `Qt.callLater` order and use-site anchors (which were already
  right). Timers were already deterministic under `-screenshot` (the
  virtual clock).
- **Examples and scripts** (2026-11-06). `counter`, `triangle` and
  `particles` have `-screenshot` (the raw-GPU two through
  `examples/internal/shot`). `fps` (level embedded), `partviewer` and
  `viewport3d` build for the web, helped by a js `Device.ReadTexture`
  that returns an error and web `SetPointerCapture`/`PointerCaptured`
  (Pointer Lock); `skinned`, `actor` and `actorblend` get a web main
  that says they need files from disk. `build-web.sh` writes an
  `index.html` when an example has none. The Android scripts find the
  NDK's host toolchain and the SDK's default place on Linux, macOS and
  Windows. `GFX_CALLS` flushes on `Device.Release` and at the end of the
  shell's screenshot paths (`gpu.FlushCallTrace`), and averages to a
  tenth (one draw a frame used to print 0). `fps -screenshot` walks by
  keys injected into an `app.Headless` host.
- **`gpu` readback and format names** (2026-11-06). `ReadTexture`
  packs rows by the texture's own texel size (R8, RGBA8, RGBA16Float
  all read back; `BytesPerTexel` knows RGBA16Float), and
  `FormatName`/`FormatByName` convert a format to and from its WebGPU
  name the same way on every build.
- **`ui` small gaps** (2026-11-06). `List.Heights` takes a slice of any
  length (rows past it fall back to the uniform or measured height);
  `GridEl.P` pads a grid; `ScrollEl.Bg`/`Rounded` paint its background;
  `icons.Names` lists the glyphs and `icons.Parse` caches the parsed,
  tinted glyph (the gml `icon:` source uses it). A focused `Input`
  scrolls long text to keep the caret in view and clips at its padding;
  `TextArea` keeps its scroll in `InputState`, scrolls by the wheel,
  follows the caret only while focused and draws a draggable scrollbar.
  A `UI` frees layer targets unpainted for 300 frames
  (`LayerState.Release` is optional now, and also clears `ready`, which
  used to leave a released layer blank), and a closed child window
  frees its own (`UI.ReleaseLayers`).
- **`core` animation, math and tests** (2026-11-06). `Tween` stops a
  live spring too; `Tween` and `TweenLoop` both set at once for
  `d <= 0`; integer tweens round; `Loop.Step` ticks animations. Added
  `Vec2.Neg`, `Vec4` `Mul`/`Neg`/`Length`/`Lerp`/`Normalize`,
  `Mat4.MulDir` and `Mat4TRS`. `core/coverage_test.go` covers them,
  `geom.go` and `TrackReads`/`ReadSet`.
- **Open-source split** (2026-10-31). The framework moved to its own
  repository and one Go module (`github.com/sushvibez/gfx`); the
  applications built on it live in their own repositories. The layering
  rule moved from the module graph to `internal/layering`. Two
  Windows-only test failures fixed on the way: a `.gml` string literal
  swallowed the backslashes of a temp path (`script/gml/pdf_test.go`),
  and the FBX test binary needs building outside `%TEMP%` on machines
  with an application-control policy.
- **X11 teardown crash** (2026-10-15). Every example that returned from
  its frame loop died in the deferred `win.Destroy`: the Vulkan ICD hooks
  the X connection a surface is made from, releasing the wgpu instance
  unloads the ICD, and `XCloseDisplay` then jumped into unmapped code.
  `plat.NewSurface` now marks the window (`RetainDisplay`) so Destroy
  leaves that connection to the process.
- **Nothing left on reflection (SysV)** (2026-10-15). `ffi.CallF` passes
  floats in the vector registers, so `SetViewport` joins the trampoline
  on linux/android amd64+arm64; Windows and other architectures keep it
  on `purego.RegisterFunc`. With `CallStack` for the by-value request
  structs, every wgpu call on a SysV platform is a generated or
  hand-written stub over the trampoline.
- **Android verified on a phone** (2026-10-15, Adreno 740, Android 16).
  `devcheck` passes every line: window, surface, device, JNI clipboard,
  AAudio, 600 frames with zero device errors. AAPCS64's eight integer
  argument registers and by-reference structs over 16 bytes are handled
  per arch in `ffi`; Android 16 recreates the activity's first window
  during its initial layout, so `AndroidWindow` waits for a live one.
  The emulator's gfxstream Vulkan driver dies on the first queue submit
  and SwiftShader fails at `vkCreateDevice` — both emulator-side.
- **Clipboard on Android and the web** (2026-10-10). Android reads and
  writes the ClipboardManager over JNI from the render thread; the web
  takes the `paste` event's text synchronously and writes through
  `writeText`.
- **2D batches merge across disjoint draws** (2026-10-15). A HUD
  alternating panels and labels made 32 draws and 30 pipeline switches a
  frame; `mergeBatches` joins a batch back into the nearest earlier
  compatible one when everything between is bounded and disjoint (2 px
  AA margin): 12 draws, 6 switches, frame time unchanged.
- **Device buffer limits follow the adapter** (2026-10-15).
  `RequestDevice` asks for the adapter's own `maxBufferSize` and
  `maxStorageBufferBindingSize` on both backends and `Device.Limits()`
  reports them.
- **FFI without reflection** (2026-10-10). `ffi.Call` is an assembly
  trampoline (amd64, arm64; `syscall.SyscallN` on Windows): 39 ns /
  0 allocs against 300–900 ns / 4–13 allocs for `purego.RegisterFunc`.
  `ffi/cmd/ffigen` writes typed stubs for 63 of the 67 wgpu symbols.
- **Markdown, the `md` package, and `ui.NewCanvasFlow`** (2026-10-07). A
  CommonMark + GitHub-extensions parser, layout/drawing on Renderer2D, a
  ui element and a headless viewer; `.gml` `Text.MarkdownText` renders
  real Markdown.
- **`ui.TextArea`, multi-line editing** (2026-10-05). Word wrap, Enter =
  new line, Ctrl+Enter submits, caret movement by wrapped line, click and
  drag, scroll to caret; `.gml` `TextArea`/`TextEdit` build it.
- **Frame loop floor and damage-driven rendering** (2026-09-25). A static
  `RunUI` window builds no swapchain image, no command buffer and no
  present, and measures 0 CPU ticks over 12 seconds; `RunGame` gets the
  same skip through `Frame.Unchanged()`, plus `Options.MaxFPS`.
- **The 2D path against Zed's "We rebuilt the UI like a videogame"**
  (2026-09-23). Three gaps, all in text, all closed — a shaped-run cache,
  alpha-only glyph sheets and instanced glyph draws took a sixty-line
  page from 707 to 195 µs. →
  [`docs/notes/2d-text-and-batching.md`](docs/notes/2d-text-and-batching.md).
- **The MSDF glyph atlas** (2026-09-25), including small text, the
  ui/gml wiring, and the field chosen per draw for transformed text.
- **gml dirty tracking**: per-subtree read-sets, 2 rebuilds a frame
  against 201. AST→closure compilation was dropped — evaluation is ~3 %
  of a frame.

## Rules that apply to everything here
- Bounded runs only: `scripts/bounded.sh`, `scripts/qml-perf.sh`,
  foreground, short `-frames`. Two unfenced runs took a desktop down.
- Gates: every round of a ticket, its own tests by name; when the
  reviewer has passed it and before its merge, `scripts/check.sh smoke`
  (linux/windows/js build+vet, the layering test, the screenshot smoke)
  and `scripts/check.sh regression` (the tests not marked long; the whole
  sweep, `scripts/check.sh`, is CI's), the warning sweep prints 0, and
  the corpus renders unchanged.
