# Godot and Unreal parity roadmap

Use Godot to judge the everyday engine workflow in 2D and 3D. Use Unreal to judge high-end visual quality in motion, frame-time and memory behavior at scale, and the ability to author, package, profile and update a game. Aim first for one playable 2D level and one short, single-player first-person 3D slice. The provisional high-end test target is Windows PC at 1080p/60 Hz. Name the minimum-spec machine before setting release budgets. Keep a WebGPU capability profile for browser and lower-tier devices. [UI roadmap](roadmap-gpui-qml.md)

## How to implement

- Take the highest-priority unblocked ticket. P0 makes behavior and cost observable. P1 delivers common content infrastructure and the playable 2D and 3D loops. P2 scales and hardens those loops. P3 covers advanced rendering and production capabilities with project-specific triggers. Ticket dependencies are explicit. Features beyond each slice can proceed independently after their prerequisites land.
- Add a focused Go test for each new contract, then exercise the feature through the reference game. Put pure tests with the owning package and GPU smoke tests in existing offscreen harnesses. Use generated or redistributable fixtures checked into the appropriate package. Keep GPU, platform and cross-engine results distinguishable from CPU unit results.
- Assert state and ordering with fixed simulation ticks and injected inputs. Use tolerant pixel probes for GPU rendering and recorded trajectories for temporal issues. Log named hardware, driver/backend, build ID, settings, internal resolution, output resolution, cold/warm state and repetitions. Use non-overlapping timestamps for CPU and GPU work. A skipped fixture or GPU test does not establish parity.
- Keep existing rendering and compile targets working through changes. Test invalid inputs, stale handles, retry and cancellation where applicable. Document resource ownership and cleanup with any async API. The test names and gates below are specifications for the tickets. Only the baseline commands refer to existing checks.

```sh
go test ./script/gml -run '^TestParitySceneRenderAndCollisionFollowSameBinding$'
go test ./scene ./physics/p3 ./ecs
go test ./render -run '^(TestRenderer3DOcclusion|TestTracedMeshShadow|TestPathTracer|TestView3DReadImage)$'
cd examples
go run ./fps -screenshot /tmp/gfx-fps.png
```

The current FPS example can render without its optional model and textures. Use `bash scripts/fetch-assets.sh` from the repository root for those assets.

Start at the [FPS demo](../examples/fps), [embedded viewport](../examples/viewport3d), [game shell](../ui/shell/game.go), [GML scene](../script/gml/scene3d.go), [scene tree](../scene/tree.go), [renderer](../render/renderer3d.go), [post stack](../render/post.go) and [physics plan](../physics/PLAN.md). The existing GML contract test checks that draw transforms and collision stay synchronized when a property changes. The existing 2D renderer, atlas and affine transforms are starting points for gameplay rendering.

## P0 · Shared game loop and evidence

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| G-01 | — | Add a pure fixed-step clock with explicit elapsed time, interpolation fraction and catch-up cap. Leave the current shell entry point usable. | Table tests cover zero time, overflow, pause/resume and an elapsed-time spike. Equal total time within cap produces equal tick counts under different frame groupings. |
| G-02 | — | Add an input action map over existing key, pointer and gamepad events. Define held, pressed and released states and axis dead zones. | Multiple bindings combine correctly, transitions emit once, and focus loss clears held inputs. Test rebinding and an axis exactly at its threshold. |
| G-03 | G-01, G-02 | Add versioned tick-indexed input replay with seed and fixture ID. Make the FPS example able to play it with a bounded run. | Apply the same replay in two frame groupings and get equal checkpoint state on the same build/profile. Invalid versions and out-of-order records fail clearly. |
| G-04 | G-03 | Capture per-frame CPU phases, Go GC events, draw counts, upload bytes and present intervals. Add optional GPU pass timestamps when supported. | Generate machine-readable traces from a fixed run. An unsupported GPU timing capability is explicit, and simulated timing tests prove units and missing-data handling. |
| G-05 | G-03 | Create a repository-contained FPS benchmark route. Use generated geometry, repeated props and explicit checkpoints for indoor/outdoor motion, lighting transitions and HUD. | A clean checkout can replay and render without optional downloads. Each checkpoint produces state telemetry and can capture a frame. |
| G-06 | G-04, G-05 | Record baseline on a named desktop PC and one portable profile. Report p50/p95/p99 CPU, GPU and present values, worst frames, peak resident bytes where measurable and quality settings. | A scripted command reproduces the test and generates a report. Set a 16.67 ms frame-budget target for the desktop profile and document hitch and residency gates using the baseline. |

## P1 · Shared assets, scenes and authoring

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| G-07 | — | Define stable content IDs, versioned manifests, dependency hashes and a deterministic path ordering. Start with one mesh and one image. | Two clean cooks match byte-for-byte within the same tool/profile. Renaming or editing obeys the documented ID and invalidation rules. |
| G-08 | G-07 | Add a cooker CLI with validation and an incremental dependency check. Reuse glTF loading and image decoders. | A texture edit rebuilds affected outputs only. A malformed source reports its path and leaves the last good artifacts intact. |
| G-09 | G-08 | Add runtime resource resolution from the cooked manifest with missing-resource diagnostics and release ownership. | A packaged fixture loads from an isolated directory. Missing optional data falls back, while a missing required dependency fails with its ID. |
| G-10 | G-07 | Add versioned scene data with stable node IDs, parent links and typed component payloads. Keep GML live scenes as an authoring path. | Serialize/load preserves node IDs and transforms. Reject cycles and duplicate IDs before publication. Verify a version migration fixture. |
| G-11 | G-10 | Add scene instancing and one explicit override mechanism. Define the order for instantiation, activation and destruction. | Two instances remain independent. An override survives reload, and child teardown happens exactly once after removal. |
| G-12 | G-09, G-10 | Build an inspector/outliner that selects objects by stable ID and edits one transform through the existing 3D viewport. | An editor test selects an object, edits its position and verifies the preview and saved data use the same value. |
| G-13 | G-12 | Add command-based undo/redo for transforms and one reimport action. Batch a drag as one transaction. | A drag undoes in one operation, redo restores it, and reimport preserves object references and local overrides. |
| G-14 | G-09 | Add a package command for code and cooked outputs, with a build ID and a content manifest. | Launch the package from a clean directory with only declared runtime dependencies. A missing artifact is diagnosed pre-launch. |

## P1 · Playable 2D level

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| G2-01 | — | Define 2D local/world transforms and an orthographic camera using existing affine math. Define world units, y axis and pixel mapping. | Parent rotation and scale propagate. World-to-screen-to-world round-trips under translation, zoom and a noninteger DPI scale. |
| G2-02 | G2-01 | Render an atlas-backed sprite with pivot, tint and flips through the 2D batcher. Preserve alpha ordering. | Offscreen pixel tests observe expected color, quadrants after flipping, pivot alignment and transparent overlap. |
| G2-03 | G2-02 | Add a sprite clip with per-frame durations, looping, play/pause and frame events driven by simulation time. | Exact boundaries choose the expected frame. A large step emits passed events once in order and respects nonlooping end behavior. |
| G2-04 | G2-02 | Add stable layers and optional y-sort within a layer, with a documented tie-break and camera-relative parallax. | A scene with equal sort keys is stable across input order changes. Occlusion and camera shifts match expected probes. |
| G2-05 | G2-02, G-07 | Add reusable tileset resources and sparse tilemap chunks with an orthogonal layout first. | Negative coordinates and chunk boundaries round-trip. Editing one cell changes only its chunk. Invalid tile IDs report coordinates. |
| G2-06 | G2-05, G2-04 | Draw visible chunks and rebuild dirty ones. Expose visible, rebuilt and drawn counts in the benchmark. | Panning over a large map draws a bounded number of chunks. One cell edit rebuilds one chunk. Check seams and tile ordering with pixel probes. |
| G2-07 | — | Implement or integrate `physics/p2` shape queries for circles and AABBs, stable handles and layer masks. Keep query APIs independent of render data. | Table tests cover overlap, ray, touching edges, starting inside, mask exclusions and stale handles. |
| G2-08 | G2-07, G-01, G-02 | Add swept character movement and slide, grounded state and a jump using fixed steps. | A character cannot pass through a thin solid wall at supported speeds. Landing, wall slide and jump replay reach expected states. |
| G2-09 | G2-05, G2-07 | Bake collision from tile metadata. Update affected colliders when a chunk changes and separate collision layers from draw layers. | Removing a solid tile clears its collider. Neighboring chunks retain their collision state. |
| G2-10 | G2-07 | Add overlap areas and enter/exit events with stable ordering. Cover removed bodies and disabled masks. | Enter fires once, unchanged overlap is quiet, and removing the target yields the documented exit behavior. |
| G2-11 | G2-03, G2-06, G2-08, G2-09, G2-10, G-03 | Ship a side-scrolling example with a camera, running/jumping, collectibles, checkpoints and a HUD overlay. | Replaying reaches the finish with expected score and position. Render a checkpoint with synthetic assets and no downloads. |
| G2-12 | G2-11, G-14 | Cook and package the 2D level. Record visible tiles, collision work and frame timings on the baseline profile. | A clean package runs the same replay. A deliberate wall or trigger change is caught by state assertions. |

## P1 · Playable 3D slice

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| G3-01 | G-03, G-05 | Drive the FPS character and collisions at fixed simulation ticks, with interpolated rendering. Include doors, triggers and respawn checkpoints. | Different render cadences reach the same replay checkpoints. Focus loss clears controls and a trigger fires once per crossing. |
| G3-02 | G-08 | Check in original/generated glTF and binary FBX fixtures, covering one textured material, a skinned joint chain and one clip. Add a binary FBX fixture only with traceable redistribution rights. | CI runs import, retarget and animation verification without external paths. Corrupt variants fail without partial output. |
| G3-03 | G3-02 | Use a unified material path for new slice draws, including a distinct alpha-mask case. Preserve public legacy draw entry points. | Offscreen tests cover opaque, cutout and HDR output; imported alpha cutoff affects the rendered result. |
| G3-04 | G3-02, G-01 | Add a small idle/walk animation state machine and clip event dispatch on the existing player. | A replay reproduces crossfade weights and event order, including an interruption mid-transition. |
| G3-05 | G-09, G-10 | Load two coarse scene cells asynchronously through bounded request, decode and upload queues. Include cancellation, fallback and resource release. | A fake scheduler verifies cancellation and byte limits; a real traversal crosses both cells, returns and releases unused resources without duplicating work. |
| G3-06 | G3-03, G-09 | Warm the slice's material pipelines from the cooked manifest before play. Record pipeline creations during replay. | The first appearance of each declared material after loading needs no synchronous creation on the render path. Missing variants produce actionable trace events. |
| G3-07 | G3-01, G3-04, G3-05, G3-06, G-13, G-14 | Integrate the cooked FPS slice and run the full artist-to-package workflow. Include an exterior, interior, skinned character, player settings and streaming boundaries. | A designer changes one prop, reimports, previews and packages it. Fixed-route checks pass from the installed package and record cold/warm frametimes. |

P1 exits with two runnable packages, replayable game state, and the first measured scene and residency budgets.

## P2 · 2D engine depth and authoring

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| G2-13 | G2-08 | Add one-way platforms to character movement. | Upward motion passes through, downward motion lands, and a deliberate drop-through ignores only the intended platform. |
| G2-14 | G2-07 | Add dynamic 2D bodies with impulses, friction and restitution, then measure simple stack stability. | Tests assert velocity response and resting tolerances over a fixed interval. Shape/mask changes avoid stale contacts. |
| G2-15 | G2-14 | Add stable joint handles and one distance or hinge joint with debug visualization. | A suspended body respects its distance/error tolerance and deleting an endpoint releases the joint. |
| G2-16 | G2-05, G-13 | Add tile paint, erase and rectangle fill to an editor surface. Persist tile metadata and batch strokes as edit transactions. | A stroke crosses chunk boundaries, undoes once, and round-trips through save/reopen. |
| G2-17 | G2-16 | Add terrain-neighbor rules and rebuild affected neighbors after painting. | A changed tile updates variants deterministically across a chunk boundary. |
| G2-18 | G2-04 | Add 2D particles with seeded timers and an explicit draw layer. | A fixed seed reproduces spawn/death events, and draw probes verify layer precedence. |
| G2-19 | G2-11, G-14 | Add a second test level or scene transition that loads a different tileset. Validate respawn, per-level state and save/load. | Two round trips keep resource counts bounded; stale objects and events from the unloaded level cannot affect the new level. |
| G2-20 | G2-13 | Add moving platforms with explicit passenger ownership. | A grounded character follows translation, detaches when jumping and remains valid when the platform despawns. |
| G2-21 | G2-08 | Add slope collision as an extension to existing queries and movement. | Ascend a supported slope, reject an over-limit slope and leave a ledge without spurious grounding. |
| G2-22 | G2-05, G2-09 | Add navigation on an authored tile grid with deterministic tie-breaking. | The shortest fixture path avoids blocked cells, updates after a tile edit and reports an unreachable goal. |
| G2-23 | G2-04 | Add pixel-art sampling, optional pixel snapping and integer-scale viewport presentation. | Pixel probes at two output sizes retain sharp edges and predictable camera motion. UI DPI scaling is tested independently. |
| G2-24 | G2-04, G2-09 | Add one bounded 2D light and occluder path if the level needs it. | Pixel probes verify front/back occlusion and isolation from HUD rendering. Light count and render cost are visible. |

## P2 · 3D throughput, images in motion and shipping

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| G3-08 | G-04, G3-07 | Add per-view frustum culling for static draws, with a switch to compare output and cost. | Offscreen test verifies clipped objects disappear from draw lists and boundary objects remain. Same route has comparable images and measured draw reduction. |
| G3-09 | G3-08, G-08 | Cook and select mesh LODs by projected size with hysteresis. Expose LOD through a debug view. | Threshold tests verify hysteresis; a distance sweep has bounded state changes and documented visual transitions. |
| G3-10 | G3-09 | Add GPU visibility and indirect submission if CPU submission still dominates. Keep a capability-gated fallback. | Compare visible IDs or rendered probes across both paths. Stress the maximum candidate count and report timings and overflow behavior. |
| G3-11 | G-04, G3-07 | Add HDR/depth/buffer resources and lifetimes to the render graph. Move one real post chain onto it incrementally. | Graph tests cover missing producer, illegal usage, release order and preserved history. Pixel checks compare the migrated pass to its baseline. |
| G3-12 | G3-11 | Add tiled or clustered punctual lighting with configurable capacity and diagnostics. | A deterministic CPU assignment oracle agrees with GPU output on small scenes. Dense-scene overflow has a defined fallback and bounded cost. |
| G3-13 | G3-12 | Implement budgeted cached shadow updates for the slice. Include character shadows and track invalidation on caster/light changes. | A static frame reuses work, moving the caster updates only affected lights, and update limits are visible in telemetry. |
| G3-14 | G3-11, G3-04 | Render previous/current object and skinned transforms into motion vectors. Reset history on discontinuities. | Pixel probes verify direction and magnitude on a moving mesh and actor. Camera cut and teleport history are invalidated. |
| G3-15 | G3-14 | Add disocclusion rejection and temporal reconstruction with explicit internal/output sizes. Test reactive masks separately if translucency needs them. | Compare camera pans, wire detail, foliage and moving actors frame by frame. Dynamic resolution changes preserve output bounds and reset/resample history as designed. |
| G3-16 | G3-11, G3-07 | Add environment lighting and a small probe or baked-light workflow for the slice. Compare against the existing reference tracer where its material model applies. | Reference scenes include indirect contribution indoors and a smooth transition outdoors. Record probe budget, GPU time and limitations. |
| G3-17 | G3-05, G-04 | Add residency accounting, mesh/texture budgets, priorities and upload time or byte limits across cells. | Repeat rapid travel and revisits with a deliberately small budget. Live resources stay within the configured bound and fallback behavior is observable. |
| G3-18 | G3-07 | Add a navmesh bake/query path and one agent that navigates a door transition. | Path obeys walkable boundaries, reroutes or fails clearly on closure, and produces a reproducible checkpoint. |
| G3-19 | G3-07 | Validate rigid-body requirements with a small gameplay fixture. Add CCD and one joint type only if needed, or evaluate integration against the same fixture. | A fast object respects the declared collision contract, the joint remains within tolerance, and removing bodies cleans up constraints. |
| G3-20 | G3-07 | Add 3D spatial audio and streamed music over the existing software mixer. | Offline mixer checks characterize pan and distance response. Seek, loop and stop release resources across backend changes. |
| G3-21 | G-14, G3-07 | Add packaged-build replays, GPU fault diagnostics and device/surface recovery drills. Support crash artifacts with build and resource identities. | Injected recovery tests verify resource recreation. Run a real platform suspend/resume and a bounded package soak with repeatable evidence. |
| G3-22 | G3-15, G3-17, G3-21 | Compare matched routes on GFX, Godot and Unreal. Record quality modes, asset settings, CPU/GPU tails and loading traces. | Repeat the run with the same assets, camera and output resolution. Record raster and shipping-quality configurations separately and link the largest gaps to tickets. |

## P3 · Work justified by target-game requirements

| ID | Depends on | Implementation | Acceptance |
| --- | --- | --- | --- |
| G-15 | G-14, G3-21 | Add patch manifests, content chunk updates and rollback support. | Apply an update, interrupt it, and verify the prior install remains runnable. Report the exact transferred bytes. |
| G-16 | G3-07 | Add save versioning, migration and automated packaged save/load. Reuse the format in the 2D level where feasible. | A prior save fixture loads into a known checkpoint. Interrupted writes preserve the previous valid save. |
| G-17 | G-03, G-10 | For multiplayer, prototype an authoritative GPU-free server and a small replication snapshot with stable IDs. Add prediction and reconciliation as follow-up work. | Simulated latency, loss and reordering converge on server state. The server starts with no window or GPU. |
| G-18 | G3-21 | If a console launch is committed, confirm platform access, graphics integration and packaging before promising support. | An authorized devkit builds, installs and runs the replay. Record platform budgets and required release validation. |
| G3-23 | G3-09, G3-17, G3-22 | Prototype clustered/virtual geometry on one dense asset family if conventional LOD and streaming miss budget. Split offline cluster building from GPU selection. | Compare against conventional LOD on identical views. Report cracks, resident bytes, visible clusters and GPU cost at the targeted density. |
| G3-24 | G3-13, G3-22 | Prototype virtual shadow pages when the measured shadow budget warrants it. Define missing-page fallback before general rollout. | Static reuse and moving-caster invalidation are observable. Residency and update bounds hold on the stress route without visible missing regions. |
| G3-25 | G3-15, G3-16, G3-22 | Prototype broader dynamic GI and denoising with representative textured/skinned assets. Compare probe, software-trace and any authorized native hardware path. | Measure update cadence, off-screen coverage, temporal lag and cost. Retain a portable path and capture failures in motion. |
| G3-26 | G3-04, G3-07 | Add weighted animation layers with explicit joint masks. | An upper-body action preserves the expected lower-body locomotion and blends out at the intended tick. |
| G3-27 | G-11, G-13, G3-17 | Add multi-user authoring support as world size grows. Start with object/cell files and conflict diagnostics. | Independent edits merge without changing stable IDs. A same-object conflict has actionable diagnostics and a recoverable workflow. |
| G3-28 | G3-26 | Add ground-aligned foot IK to the locomotion fixture. | Contact foot stays within a documented tolerance over steps and transitions without discontinuity at a camera cut. |
| G3-29 | G3-11 | Add a GPU particle emitter with bounded capacity and seed-controlled parameters. | Exercise overflow and reset, verify blending and depth, and record cost at the agreed capacity. |
| G3-30 | G3-29, G-12 | Add inspector editing and cooking for one particle emitter resource. | A designer edits rate and bounds, previews the effect and the packaged replay uses the saved values. |
| G3-31 | G3-20 | Play video on any surface: a frame source that fills a texture, used by a UI image, a sprite and a material alike. Decode with what the system has (Media Foundation, VA-API or GStreamer, the browser), so that no codec is shipped. Sound goes through `audio.Device.Stream` and sets the clock. | One H.264 file with sound plays in a UI pane and on a turning cube at the same time, stays within 40 ms of its sound for a minute, seeks, loops and pauses. Where no decoder is found the caller gets an error that says so. |

## References

[Godot scenes](https://docs.godotengine.org/en/stable/getting_started/step_by_step/nodes_and_scenes.html) · [Godot TileMap layers](https://docs.godotengine.org/en/stable/tutorials/2d/using_tilemaps.html) · [Godot sprite animation](https://docs.godotengine.org/en/stable/tutorials/2d/2d_sprite_animation.html) · [Godot physics](https://docs.godotengine.org/en/stable/tutorials/physics/physics_introduction.html) · [Unreal Insights](https://dev.epicgames.com/documentation/en-us/unreal-engine/unreal-insights-in-unreal-engine) · [Unreal content cooking and release](https://dev.epicgames.com/documentation/en-us/unreal-engine/sharing-and-releasing-projects-for-unreal-engine) · [Unreal World Partition](https://dev.epicgames.com/documentation/en-us/unreal-engine/world-partition-in-unreal-engine) · [Unreal Nanite](https://dev.epicgames.com/documentation/en-us/unreal-engine/nanite-virtualized-geometry-in-unreal-engine) · [Unreal Lumen](https://dev.epicgames.com/documentation/en-us/unreal-engine/lumen-technical-details-in-unreal-engine)
