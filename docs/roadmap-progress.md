# Roadmap progress

The ledger of the implement → review → fix loop over
[roadmap-godot-unreal.md](roadmap-godot-unreal.md) (`G-*`, `G2-*`, `G3-*`)
and [roadmap-gpui-qml.md](roadmap-gpui-qml.md) (`UI-*`). The work runs in batches. The
implementer lands tickets one after another and sets each to `review` as
soon as it is committed. Several rows can be in `review` at once, and the
reviewer takes them in ledger order. A ticket may build on a dependency
that is still in review; a change requested there is fixed first and
carried into the tickets built on it. Fixes to a ticket in `changes`
come before new work. Two agents take part:

- **Implementer** (Claude Code) takes the next ticket in the queue, lands it
  as one commit with its acceptance tests, runs the checks, and sets the
  row to `review` with the commit hash.
- **Reviewer** (SOL) reviews that commit on its own and writes
  `.loop/review-<ID>-r<N>.md`, which is gitignored. It also writes Go
  tests that pin the ticket's acceptance and the defects it finds. It then
  sets the row to `approved` or `changes`. The reviewer writes only test
  files. It never edits production code, never commits and never
  pushes.

### Reviewer tests

- Each test goes in the package it tests, in a file named
  `review_<id>_test.go` (for example `core/review_g01_test.go` and
  `script/gml/review_ui07_test.go`). Each test function is named
  `TestReview<ID>...` (for example `TestReviewG01SpikeAfterPause`).
  `go test -run TestReview ./...` runs them all.
- A test must compile against the reviewed commit. It uses only the public
  API, or the package's internal API when it lives in the same package.
  It must be deterministic and GPU-free unless the ticket is about GPU
  behavior, and it should need no network or fetched assets.
- A failing reviewer test is a finding. The review names it beside the
  severity, for example `[major] TestReviewG01SpikeAfterPause`. A passing
  test is evidence for an acceptance sentence.
- Existing reviewer test files can be extended in later rounds. Tests
  written for earlier tickets are never deleted or loosened by the
  reviewer.

The implementer runs `go test -run TestReview` over the touched
packages and fixes production code until the tests pass. It may change
a reviewer test only to fix a mistake in the test itself, and it
explains that change in `.loop/reply-<ID>-r<N>.md`. It commits the
reviewer's test files with the fix or with the next ledger commit, so
they join the regression suite.

On `changes` the implementer fixes the findings in a new commit, adds
that hash to the row, bumps the round, and sets `review` again. On
`approved` it takes the next ticket. A finding the implementer disagrees
with gets an answer in `.loop/reply-<ID>-r<N>.md` instead of a fix, and the
reviewer decides in the next round.

Statuses are `queued`, `implementing`, `review`, `changes`, `approved`
and `blocked`. A blocked ticket names its reason in Notes, and the loop
moves to the next unblocked ticket.

## Review file format

```markdown
# Review <ID> round <N>, commit <hash>
Verdict: APPROVE | CHANGES

## Findings
1. [blocker|major|minor|nit] path/file.go:123 (TestReview<ID>... if a test shows it): what is wrong, the scenario that shows it, what would satisfy it.

## Reviewer tests
path/review_<id>_test.go: each TestReview function, whether it passes or fails at this commit, and what it pins.

## Acceptance check
For each acceptance sentence of the ticket: met / not met / not evidenced, and why.
```

`blocker` and `major` findings must be fixed before approval. `minor` and
`nit` findings are fixed or answered in a reply.

## Queue

The engine track's P0 and the UI track's P0 run interleaved. After that
the order is P1 shared, 2D, UI P1 and 3D, with each ticket's dependencies
respected. The queue is reordered only here, with a line in Notes.

| ID | Status | Round | Commits | Notes |
| --- | --- | --- | --- | --- |
| G-01 | approved | 2 | a0153e5, c7b6462 | `core.FixedStep`: integer-nanosecond fixed-step clock, alpha, catch-up cap, pause, Dropped |
| G-02 | approved | 8 | 5ce5b99, 349eec0, a7566d7, 89f1570, d7ec5a7, 23db881, c9d5739, 6f90da5 | `app/action`: input action map; rounds 2-5 also change app key releases and focus loss (see the replies) |
| UI-01 | approved | 2 | 3f35bff, 4563ba4 | `script/gml/testdata/parity`: five fixtures, corpus.json, recorded results |
| G-03 | approved | 2 | 4aecd47, b801746 | `app/replay` + `fps -replay`; built on G-02 (in review). Live `-record` waits for G3-01's fixed-tick loop |
| UI-02 | review | 5 | e2a3a01, 7237a45, 31a7690, 75765ff, eaee18f | `shell.SemanticReplay`, objectName, fixture semantic.json goldens; built on UI-01 (in review) |
| G-07 | approved | 3 | a476c2e, 0877dfa, fa412a8 | `content`: IDs in .meta sidecars, manifest, dependency hashes, image/glTF/blob cookers; new top-level package at layering rank 2 |
| G2-01 | approved | 3 | ca1f4b2, 5484dfb, c769ce9 | `scene/scene2d`: Tree (ecs nodes, Affine2 world transforms), Camera with documented units, y axis and DPI mapping |
| G2-07 | review | 4 | 1ba47e3, ff86401, 6baf659, 48bd2d2 | `physics/p2`: circles, AABBs, handles, masks, overlap and ray queries |
| UI-06 | review | 2 | 2e2a213, bf4e940 | `testdata/parity/matrix.tsv` + TestParitySupportMatrix + how to add a case; built on UI-01/UI-02 (in review) |
| G-04 | review | 2 | 4563fac, 1860de7 | `render/frametrace` + `gpu.ReadCounters` + `fps -replay -trace`; GPU pass timing explicitly unsupported where the device has no `timestamp-query`; since 2026-12-14 (branch `task/297-gputime`, 8bb77ef, 320ab7b, e99493f, 35ea451) `gpu.TimestampRing` + `render.PassTimer` put per-pass GPU times on the frames they belong to (`Recorder.GPUPass`, `"gpuTiming": "timestamp-query"`); built on G-03 (in review) |
| UI-07 | review | 2 | 936e7c6, 22b9db2 | focus by identity across rebuilds, disabled skipped and dropped, Slider is a Tab stop with keys; settings_form now matches Qt; built on UI-01/02/06 (in review) |
| G-05 | approved | 1 | a016762 | `fps -bench`: generated level, route replay + named checkpoints, telemetry and frames; also fixes the sim not re-posing colliders without rendering (G-03) |
| G-10 | review | 2 | e33c077, 5113db9 | `scene/scenefile`: IDs, parents, typed components, validation before publish, v1→v2 migration fixture; built on G-07 (in review) |
| G2-02 | review | 2 | 4978550, 43852e8 | `render.Atlas`/`Sprite`: pivot, rotation, tint, flips, call-order blending; pixel tests |
| UI-04 | review | 2 | 2b21c8e, e4fd34f | `ui.Work`, `shell.IdleFrame` + `Driver`, stress fixture, BenchmarkParityListScroll; built on UI-02 (in review) |
| G2-03 | review | 2 | 8e26412, a397eab | `render.Clip`/`ClipPlayer`: exact boundaries, ordered events, non-looping end; built on G2-02 (in review) |
| G2-04 | review | 2 | 0a034bc, 6accf8b | `scene2d.SpriteQueue`: layers, y-sort, total order with ID tie-break, parallax; pixel probes; built on G2-01/G2-02 (in review) |
| UI-08 | review | 2 | aaf1085, 6530cdd | blocking modals hold and return focus, nested Escape, outside click consumed, menu selection once; built on UI-07 (in review) |
| G2-10 | review | 2 | f5feb3f, 22e7248 | `p2.AddArea`/`Areas`: enter once, quiet stay, Gone exits on removal, mask exits, stable order; built on G2-07 (in review) |
| G-08 | review | 2 | 26421ae, fa412a8 | `content.CookReport` incremental + all-or-nothing, image decode; `script/cmd/cook` CLI with render/gltf validation; built on G-07 (in review) |
| G2-05 | review | 2 | 3ae4df3, 38ea9bc | `scene2d.Tileset`/`Tilemap`: floor-division chunks, per-chunk versions, coordinates in errors, sparse save; built on G2-01/G2-02 (in review) |
| G2-08 | review | 2 | ee5dad5, 3d91279 | `p2.Character`: swept MoveAndSlide, ground/wall, depenetration, platformer Step; built on G2-07 (in review) |
| UI-05 | review | 2 | 1a08498, ed29581 | Go settings/outliner fixture, GML fixture in check.sh smoke, $GFX_ARTIFACTS + CI upload on failure; built on UI-02 (in review) |

Queue note (2026-11-28): the first batch was exhausted with SOL's reviews still pending; the next batch above was added in priority order, each ticket after its dependencies.
| G2-06 | review | 2 | 38784f3, 8f8a62b | `scene2d.TilemapView`: visible chunks only, per-chunk rebuild on Version, Stats, seam probes; built on G2-05 (in review) |
| G2-09 | review | 2 | b2a8264, f253cca | `scene2d.TileCollision`: merged row runs per chunk, re-bake on Version, per-tile collision layer; built on G2-05/G2-07/G2-08 (in review) |
| G-09 | review | 2 | 1a2bd81, 644565c | `content.OpenPack`: verified outputs by ID, transitive Require, optional fallback, ref-counted handles; built on G-07/G-08 (in review) |
| UI-03 | review | 2 | 374c54f, 2cd69d7 | `scripts/parity-qt.sh`: Qt summaries read back per step, readable per-step diff, pass and deliberate-fail demo; built on UI-01 (in review) |
| G-11 | review | 2 | e2343d7, f5e47a5 | `scenefile.Instance`/`Live`: stable instanced IDs, overrides by inner ID, create/ready/destroy order; built on G-10 (in review) |
| UI-13 | review | 2 | 8b5dc21, a88397a | `ListState.AnchorScroll` (opt-in, Qt-like), key-held selection test, build bound; gml ListView not switched yet |
| G2-13 | review | 2 | ec666e3, 1f72f62 | `p2.AddOneWay`, `Character.DropThrough`/`Ground`; built on G2-08 (in review) |

Queue note (2026-11-29): the second batch was done with no reviews back; the third batch above follows, again in dependency order.
| G2-11 | review | 1 | abfb140 | `examples/platformer`: the 2D slice end to end, replay to the finish, checkpoint respawn, generated art; built on G2-01..G2-13, G-01..G-03 (in review) |
| UI-09 | review | 1 | 55de672 | `DivEl.Action` + `Keymap`: innermost scope first, decline bubbles once, text fields keep text commands, rebinding; built on UI-07 (in review) |
| UI-10 | review | 1 | a1a10a6 | `UI.Navigate`/`Gamepad`: spatial D-pad focus, disabled skipped, confirm = click path, cancel = Escape; built on UI-07/UI-08 (in review) |
| UI-11 | review | 1 | 085c0fb | `DivEl.Key` + `OnPointerCancel`: capture by identity, reordered row still clicked, removed row cancels once, drag out of a viewport; built on UI-02 (in review) |
| G-14 | review | 1 | 6aebbde | `script/cmd/package` + `content.VerifyPackage`/`CheckLaunch`: hashed file list and build ID, clean-directory launch, missing artifacts named pre-launch; built on G-07..G-09 (in review) |
| G2-12 | review | 1 | bc8316a | platformer level and route as content, state assertions, per-tick tile/collision work and frame trace, packaged replay from a clean directory; built on G2-11, G-14 (in review) |
| UI-12 | review | 1 | d38de08, 00b8888 | `ui.Outline` + `Outliner`: ID-keyed selection/expansion, drag onto a row moves before it, cancel is a no-op, Alt+Up/Down gives the same order; built on UI-11 (in review) |
| UI-14 | review | 1 | 63160d5 | character-boundary caret/selection (marks, ZWJ, flags, modifiers), `ReplaceSelection`, password copy/cut policy, the Ctrl+X clipboard fix; built on UI-02 (in review) |
| UI-15 | review | 1 | 5cabbf9, c698de9 | InputState history: grouped typing/deleting, explicit paste/cut/replace/composition steps, selection restored, redo cleared by new edits, handlers only when the text changes; built on UI-14 (in review) |
| UI-16 | review | 1 | b80952f | `gml.Live`: trial-built revisions, last usable view kept on parse or build errors, `SourceError` with line and column, the fix mounts once (Mounts, onCompleted), host settings re-applied; built on UI-02 (in review) |

Queue note (2026-11-29): fourth batch, again with no reviews back; it starts with the 2D slice that ties G2-01..G2-13 together.

Queue note (2026-11-29): fifth batch, with 34 rows still unreviewed; it packages the 2D slice and continues P1's editor and text rows.
| UI-17 | review | 1 | ea40406 | `gml.Validate`/`LoadChecked`: opt-in diagnostics (unknown-type, unknown-member, bad-handler, parse) with file, line, column through inline, file and module components; lenient loaders unchanged |
| UI-18 | review | 1 | 657351e | binding lifetimes: delegate instances keyed by ListModel row identity (removed rows destroyed, re-added rows new), `Qt.binding`, conditional dependencies pinned by an evaluation-counting replay |
| G-12 | review | 1 | db6a666 | `examples/sceneeditor`: outliner + inspector over a scenefile document, selection by content ID (outliner or viewport pick), position edits shared by preview tree and saved file; built on G-09/G-10 (in review) |
| G-13 | review | 1 | b9010de | sceneeditor commands: undo/redo for positions, a drag as one transaction, instanced-node moves as overrides, Reimport keeping IDs and overrides (refused when an override would orphan); built on G-11/G-12 (in review) |
| G3-01 | review | 1 | 4324acb | fps at fixed ticks through a shared ticker, interpolated drawing that never perturbs the sim, plate/checkpoint/hazard triggers once per crossing, respawn route replay; built on G-03/G-05 |
| UI-19 | review | 1 | 72657aa | `examples/refapp`: Go view + refapp.gml over one model, one controller-driven replay with identical checkpoints; labelled Switch focus/name fixes, pad steps a slider, script `pad` step; built on UI-02/08/10/13 (in review) |

Queue note (2026-11-30): sixth batch, queued at the user's request with 39 rows still unreviewed: the rest of UI P1 and the editor and 3D rows that follow it. G-06 is left out: it needs a named desktop PC and a portable profile to record on, which this loop does not have.
| G3-02 | review | 1 | 9a4594f | generated `render/fbx/testdata/chain.fbx` + `chain.glb` (rights: written by fixture_test.go), `fbx.Doc.Encode`, import validation (corrupt files fail whole); import/retarget/animation tests with no external paths |
| G3-03 | review | 1 | 697500b | `Material.AlphaCutoff`, glTF MASK cutoff through Model, `SceneFrame.DrawMaterials` for the FPS slice; opaque/cutout/HDR offscreen tests; built on G3-02 (in review) |
| G3-04 | review | 1 | 9a1c625 | `render.AnimStates` over AnimationPlayer, clip events in passing order, Weights, frozen-pose fade on interruption; tick replay test; built on G3-02 (in review) |
| G3-05 | review | 1 | cecf3ec, 3b579c8 | `content/stream`: Streamer (ref-counted, bounded read/decode, byte-budget upload, cancel, fallback, free) + Cells with hysteresis; fake-scheduler and real two-cell traversal tests |
| G3-06 | review | 1 | de03ac5 | `Renderer3D.WarmFromManifest`/`WarmMaterials`, `OnPipeline` events naming undeclared variants, frametrace events (v3) in FPS traces; built on G3-02/G3-03 (in review) |
| G3-07 | review | 1 | d510fd7 | `examples/slice`: interior/exterior cells streamed, skinned walker state machine, settings, warmed pipelines, material path; route checks with cold/warm frame times; designer workflow test edit→reimport→preview→package→run installed; built on G3-01..G3-06, G-13/G-14 (in review) |
| UI-20 | review | 1 | b7175a7 | `AccessNode.ID` (key/focus ID/objectName/path), `UI.OnAccessEvent` diff per Layout (removed, added, name/value/state, reordered, focus), `AccessByID`; fake-bridge tests; built on UI-07/UI-13 (in review) |
| G2-14 | review | 1 | d540968 | `p2.AddDynamic`/`Step`: sequential impulses with friction and restitution, contacts rebuilt each step (no stale contacts), stack stability measured (sag without warm starting: ~2 cm at 4 boxes, ~10 cm at 10); built on G2-07 (in review) |

Queue note (2026-11-30): seventh batch at the user's request — the 3D slice (G3-02..G3-07) in order, then UI-20 and G2-14. G-06 stays out (it needs named hardware).

Queue note (2026-11-30): eighth batch at the user's request, with every round-1/2 fix back in review: the next 2D rows that need no display or device (joints, tile painting and terrain rules, particles, slopes, grid navigation), grapheme editing, and frustum culling for the 3D slice. Platform bridges (UI-21..UI-23), IME, G-06 and the console/patch rows stay out: they need hardware or OS tools this loop does not have.
| G2-15 | review | 1 | bebdbd7 | `p2.AddDistanceJoint`: JointID handles with generations, Baumgarte velocity + positional solve with the contacts, released with either endpoint; `JointLines` + `scene2d.DrawJoints` debug view; built on G2-14 (in review) |
| G2-21 | review | 1 | 6687c82 | `p2.Slope`: triangle in every query, areas, contacts, character sweep/depenetration; `MaxSlope`, floor-following slide, steep = wall, end-of-move grounding, `SnapDown` (not on a jump); built on G2-08 (in review) |
| G2-22 | review | 1 | 549556f | `scene2d.NavGrid`: A* over tile cells, integer costs, fixed tie order, diagonals without corner cutting, reads edits live, ErrBlocked/ErrUnreachable/ErrSearchLimit; built on G2-05/G2-09 (in review) |
| G2-18 | review | 1 | c1540c5 | `scene2d.ParticleEmitter`: SplitMix64-seeded timers and lifetimes, deaths-then-spawns events, capped with counted drops, Restart replays; Submit onto an explicit SpriteQueue layer; layer probe; built on G2-04 (in review) |
| G2-16 | review | 1 | 4e4397b | `scene2d.TileEditor`: paint/erase gestures with line fill, rect on release, one transaction per gesture (exact undo/redo), `SetTileMeta` + `TileDef.Props`, `EncodeLevel`/`DecodeLevel` with metadata; model only, no windowed surface; built on G2-05/G-13 (in review) |
| G2-17 | review | 1 | edad46c | `scene2d.Autotiler`: 4-neighbour 16-variant terrain masks, order- and chunk-independent; `TileEditor.Terrain` re-tiles neighbours in the same transaction; `Retile`; built on G2-16 (in review) |
| UI-24 | review | 1 | a004a37 | UAX #29 grapheme clusters pinned to Unicode 15.0.0 (generated table + 602-case conformance file); caret/delete/selection, `hitBoundary` for field and area hit tests, wrap and Up/Down on boundaries; built on UI-14 (in review) |
| G3-08 | review | 1 | 2f1a2a0 | `Renderer3D.Cull` + `CullStats`: conservative AABB-vs-frustum per Begin, main pass only (shadows/picking keep every draw), static only; slice `-cull`: identical checkpoint frames, 41% of route draws culled; built on G-04/G3-07 (in review) |

Queue note (2026-11-30): ninth batch at the user's request, with no verdicts outstanding: the next rows that run headless here — moving platforms, pixel-art presentation, a second 2D level, save versioning, a GPU-free multiplayer server, mesh LODs, streaming budgets and the GML diagnostics CLI. Rows needing named hardware, OS bridges, IME or Godot/Unreal comparisons stay out.
| G2-20 | review | 1 | 4344ac6 | `p2.AddPlatform` + `Character.Carrier`: follow swept before own motion, attach when ending on one, detach on jump/walk-off/stale handle; no rider list; built on G2-13 (in review) |
| G2-23 | review | 1 | d5ce7a8 | `NewImageNearest`/`ImageFromViewNearest` (no UV inset), `SpriteQueue.PixelSnap`, `Camera.Snapped`, `PixelViewport` Fit/Present/OutputToGame; exact-texel probes at ×3 and ×6, HUD at DPI 1/2; built on G2-04 (in review) |
| G2-19 | review | 1 | eeef6df | platformer campaign: level2 on the ice tileset via `Next`, fresh world per level (old levels freed), per-level coins/checkpoint, campaign save/load; built on G2-11/G-14 (in review) |
| G-16 | review | 1 | 2de9ba9 | `core/savegame`: checksummed envelope, migrations, bare legacy docs, temp+sync+.prev+rename writes with fallback reads; platformer campaign v2 with v1 fixture migrated, packaged -load/-save; built on G3-07 (in review) |
| G-17 | review | 1 | a221b21 | `scene/replicate`: authoritative server (no app/gpu/render deps), acked delta snapshots with stable IDs as bytes, lead-stamped redundant inputs, seeded lossy/reordering `Net`; converges exactly; `examples/netsim`; prediction/reconciliation follow-up; built on G-03/G-10 (in review) |
| G3-09 | review | 1 | da347f0 | `render.LODCooker` (.glb → lods.bin, vertex clustering), `LODSet` Select by projected px with hysteresis band, `LODDebugColor`; sweep: one change per boundary each way; built on G3-08/G-08 (in review) |
| G3-17 | review | 1 | 09c8896 | `stream.Limits.Budgets`/`Cache`, `Classifier`, cached-LRU then worse-priority eviction, deferred fallbacks, oversize fails, `Residency`, `SetPriority` + Cells priority refresh; built on G3-05/G-04 (in review) |
| UI-28 | review | 1 | 1f9ba18 | `script/cmd/gmlcheck`: text/-json findings with locations, exit 0/1/2, deduped, valid/invalid fixtures, check.sh step; quoted dir imports unsupported (noted); built on UI-17 (in review) |

Queue note (2026-11-30): tenth batch at the user's request, nothing in changes: the remaining rows that run headless here — a bounded 2D light, a 3D navmesh agent, rigid-body validation, spatial audio, frame tracing and the optimisation it measures, render-graph resources, and the next QML behaviour family. UI-25/26/27/34 (shaping, IME, locales, rich text) wait on shaping; hardware, OS-bridge and engine-comparison rows stay out.
| G2-24 | review | 1 | 02a647e | `scene2d.Lighting`: radius-bounded visibility polygons, multiply group (HUD after is unlit), `LightStats`, `TileOccluders`; lights do not add; built on G2-04/G2-09 (in review) |
| G3-18 | review | 1 | 1333b75 | `physics/nav`: grid bake → rectangle regions + portals, door regions toggled by name, A* + funnel, Agent replans on door change (reroute / ErrNoPath in place); fixture-level, not wired into the slice yet; built on G3-07 (in review) |
| G3-19 | review | 1 | 09914d5 | p3 swept fast spheres/boxes (CCD), `AddBallJoint` (velocity + position passes), RemoveBody drops joints and cached contacts; tunnelling control test; built on G3-07 (in review) |
| G3-20 | review | 1 | 0128ca3 | `audio.Spatialize`/`Voice.Place` (clamped inverse distance, listener-right pan), `Device.Stream` chunked WAV/Ogg/MP3 with Seek/Loop/Stop, decoders released on end/stop/device close (`OpenStreams`), `OpenOffline` + `Mix`; built on G3-07 (in review) |
| UI-29 | review | 1 | 0f351e7 | `ui.Trace` (binding sites via `core.SetBindingTrace`, build cause, layout, paint damage, present from shell), JSONL; off-path allocation baseline; built on UI-04 (in review) |
| UI-31 | review | 1 | e6ed94e | list scroll: DivEl 968→576 B (rare fields lazily allocated); p50 −11%, bytes/frame −31%, same work counts; replays green; built on UI-29 (in review) |
| G3-12 | review | 2 | 2f8a211 | lights clustered for material draws: CPU assignment in `Begin` to 16×9×24 tiles × log slices, storage buffer at binding 19, `SetLightClusters`/`LightStats`, 256 lights default (4096 max), overflow by caller's order, `Heat`/`Plain` views; picture identical to the 16-light loop; 256 lights 2.3–3.1 ms vs 8.6–11.7 unculled on Intel; independent review r1 CHANGES (CPU cost unbounded in dense frames), fill rewritten, r2 approved; `review_g312_test.go` (23 tests) green |
| G3-15 | review | 3 | 026828f | `Post.ResetHistory`, `Renderer3D.Teleported` (also closes the history half of G3-14); resolve drops history by depth where a thing left or a solid thing arrived; blended draws keep the motion behind them (`gpu` `ExtraKeep`); `Post.SetOutputSize`/`View3D.Reconstruct`: half size error 13.5 vs 23.8 stretched, history survives a scene resize; resolve 1.84 ms / 2.34 ms reconstructing at 1080p on Intel; independent review r1 CHANGES (particles under Reconstruct), r2 CHANGES (a depth-only fix made still fences flicker: removed, the band documented), r3 approved; `review_g315_test.go` (17 tests) green; emitters wired at the merge |
| G3-14 | review | 1 | 2104265, 026828f | no new code: the motion target (`render/velocity.go`, 2104265) and the history resets of G3-15 (026828f) already meet it. Proof: `TestVelocityTarget` (a moved box shows its offset's screen motion), `TestVelocityModel`, `TestVelocitySkinned` (the tip a turning joint carries), `TestPostTAACuts` (camera cut), `TestVelocityTeleported`, `TestPostTAATeleport`; all pass on 68b1476. Limits: plain `Draw*` and CPU-skinned draws write no motion |
| G3-13 | approved | 4 | 3c2d6c0, 094d371, 9380077, 24b7bd2, 07a3e42, bde2119, bd5b87b, 2711338 | `Renderer3D.SetShadowBudget` and `ShadowStats`: at most n dirty depth passes a `Render` (sun, spot slots, sky map), longest wait first and bounded by ceil(P/n) − 1, a deferred sun's or sky map read with the matrix it was drawn with for the whole `Begin` and by `Post`; GPU-skinned casters in the signatures by joint matrices and posed bounds; signatures independent of a draw's place, so a caster elsewhere redraws nothing; `examples/slice -lamps -shadow-budget N -check`; independent review r1 returned CHANGES with 2 major findings (`Post.Render` overwrote `UseSunShadow`'s matrix; a held frame allocated twice) and 6 minor, all taken up in the four commits after it (the last two taken over by the coordinator from an agent that stopped answering, verified by rerun); review r2 held all of that under 23 more mutations and found one major defect older than the fix round (under a limit, of two views with a `Begin` each, the one the sun's map was stale for was never drawn: a clean Render cleared the wait), answered by counting a wait from the map's last drawing; review r3 found that fix sound and the sentence beside it false (with every pass dirty the turns can fall on one view every time, as before it), answered by withdrawing the promise of a turn for views in the docs (2711338), which review r4 approved; `review_g313_test.go` (24 tests) green; open: views sharing a renderer under a limit are not promised their own sun's map, static and moving casters share one map, the limit counts passes not their cost, no quality tier sets one, a lamp that moves every frame is outside the limit, no measurement on a discrete GPU |
| G3-16 | approved | 2 | db71b13, ad366d4, 847caa3, 0f1046d, 4cb00c2, e5ec6aa, 437a1e3, 5347468 | baked indirect light: `ProbeVolume`/`ProbeSet` of ambient-cube probes (8 volumes, 4096 probes; 393,904 B on the GPU at most), `BakeProbes` (CPU path tracer over the trace scene, deterministic, stoppable through `ProbeBake.Progress`), `ProbeSet.Encode`/`DecodeProbeSet`, `Renderer3D.SetProbes`/`ProbeStats`, `probe_light` in the material shader in place of the ambient term with a smoothstep fade past each face; `examples/slice` carries a bake of its room (`-bake`, 48 probes) and sends its models down the material pipelines so the crate and walker take it; against the reference tracer 9.0% mean and 19.9% worst in shade; main pass on Intel ×1.22 to ×1.23 inside a volume alone, ×1.08 between two, ×1.28 to ×1.30 between eight, ×1.44 to ×1.47 inside one of eight; independent review r1 returned CHANGES with 3 major findings (the slice's models did not take the bake; the recorded GPU time was one volume's and pixels between volumes paid for every volume; probe values were never checked), all answered in the fix round with the 7 minor ones (three documented bounds corrected and three reviewer tests reworded to hold them, the traced bounce no longer counted twice inside a volume); review r2 APPROVE with 2 minor findings and 7 nits (a frame with both probes and `TracedBounce` loops over the volumes twice, ×1.63 between eight volumes, now recorded in docs/3d.md; two mutants only the reviewer's tests kill), 23 mutants in all, off is off to the byte against the tree without the ticket; `review_g316_test.go`, `review_g316_off_test.go` and the slice's (19 tests) green; not done: no specular environment, only the material pipelines read probes (not plain `Draw*`, CPU-skinned models, particles or emitters), static, sun and sky only, leaks through thin walls, `GlowSkyLight` is still added indoors, eight volumes cost 30% of a cheap main pass for pixels in none, nothing measured in a browser, on Vulkan or on a discrete GPU, and the full suite has not run on this branch since the fix round (CI does that) |
| G3-26 | review | 1 | b240a7b | `AnimationPlayer.Layers()`: ordered layers with `JointMask`, override or additive, own player or `AnimStates` per layer, tick-exact `FadeTo` and `PlayAction`; outside the mask the base bit for bit, IK after layers, 0 allocs steady; slice `-nod`; independent review r1 approved, 4 minor findings fixed in the same commit, `review_g326_test.go` (19 tests) green |
| G3-28 | review | 2 | d0d609a, b2281ac, 4459b08, 3feedb8, aee5e78, 9b12637, e4db8a8 | `render.FootIK`: feet on the ground a `GroundQuery` reports, pelvis by the lowest foot within `PelvisDrop`, feet turned to the normal, every correction rate-bounded and exact on arrival, a goal on the IK rig inside the one hierarchy pass, tick-exact and replayable; contact from the clip's foot height and speed; `FootTolerance` 0.02 with five stated exceptions (a jump's ramp, a held ground at an edge, an unreachable drop, a sole the clip holds under its plane, a leg with a `Soft` near straight); legged fixture `render/testdata/biped.glb`; about 2 µs per character per tick, 0 allocs; independent review r1 approved with 8 findings (4 minor, 4 nits), all taken up in the six commits after it: a leg with a pole is solved at every pose (the knee jumped when a correction began), no field reaches the pose or `Contact` as NaN, one placer a pelvis, a removed placer refuses `AddLeg`, `IKRig.Remove` of a placer's goal takes the placer or that leg with it, the tolerance's exceptions and `PelvisDrop` documented as the code has them; `review_g328_test.go` (11 tests) green without a change, 6 tests added (`TestFootIKResetForgetsTheOldPlace` pins the cut that moves the character); review r2 of the fix round approved it with one minor finding (a leg with a `Soft` ends short of the clip's foot on level ground, which the docs denied), answered by naming it the fifth exception with its bound and adapting the reviewer's test to hold that bound (13 more reviewer tests, 34 mutants); the cost was not measured again; open: contact is one-sided, a pole or `Soft` is not eased in, a `Soft` misses the clip's own foot, no run on a real rigged character |
| G3-29 | review | 1 | 21cdea4 | `Renderer3D.NewEmitter`: compute-stepped emitter on fixed ticks, seeded and capped (65,536 default), CPU rule in `render/particles` as oracle and fallback; blended and glow kinds, no motion vectors; `gpu`: embedded compute pass, `CommandEncoder.NoteSubmit`; fps `-sparks`; simulate <0.2 ms at 65k on Intel; independent review r1 approved, 4 minor findings fixed in the same commit, `review_g329_test.go` (25 tests) green |
| G3-30 | approved | 2 | 23e334e, 0dbf2ed, e3a60c0, 55b5703; fix round 39406ae, fc64be5, 2c877cc, 173bf7a, 56ca880, cac2f51, 4078b0d | an emitter's description as a file: `render.DecodeEmitter`/`EncodeEmitter`/`ValidateEmitter` over `<name>.emitter.json` (a version and `particles.EmitterParams`' 24 fields, refused whole by field name) and `render.EmitterCooker` (canonical `emitter.json`, kind `emitter`; named before `content.DataCooker`; in `script/cmd/cook`); `examples/sceneeditor` selects a node with an `emitter` component, edits rate and bounds in the inspector through the history position edits use, runs it in the viewport (`Emitter3D.SetParams`) and saves with Ctrl+S, now a keymap action; `examples/slice` ships `content/fx/sparks.emitter.json`, runs it a tick a route tick from the pack and prints what ran in `-check`; `TestEmitterEditedSavedCookedPackagedReplayed` (long, 11 s) does edit → save → cook → package → installed replay and holds the replay's buffer to the CPU rule for the saved description; not done: the inspector has rate and bounds only (the other 21 fields are edited in the file, the capacity not at all in a running editor), one emitter a level, no curves or effect library, no picking or bounds outline in the viewport, nothing checks that particles stay inside typed bounds, the scene component is the editor's own and not scenefile's, not run in a browser; built on G3-29 and G-12 (in review); the reviewer's `TestReviewG316R2WorkflowLevels` changed in one line (its cook names the emitter cooker); independent review r1: CHANGES, two major findings (`ValidateEmitter` passed numbers that hung `Emitter3D.Live` and the CPU step; the slice's first frame went from 4 ms to 400 ms unsaid), seven minor, `review_g330_test.go` in three packages (24 tests, 7 failing) at `0b5968c`; the fix round: any finite description runs in a time that follows its capacity (`particles.Emitter.Step` writes a slot once, `SpawnTotal` stops at 2^64, the speed range's width is finite) so the validator still bounds no number from above, which is what the reviewer's tests ask of it and not the bound in the validator the review suggested; `NewEmitter` builds its emitter's draw pipelines and the particle pass, `WarmParticles` for sprites, both counted by `PipelineCounts` (slice cold max 5.3 to 5.7 ms against 4.4 on `main`, load +0.25 to 0.5 s); a `null` in a vector and a file over 64 KiB are refused; the editor's Ctrl+S applies a typed field first, writes each file whole and goes on past one that fails, and the built-in sparks' file is kept between runs; the slice owns its emitter (`slice.release`; `sliceEmitters` is gone, and the reviewer's `TestReviewG330TwoSlicesOneRenderer`, which read that map, changed in three lines stated in its comment); all 24 reviewer tests pass; review r2 APPROVE, no major finding, three test gaps closed by its 15 new tests (the atomic save, `StepTime`'s clamp, the 2^32 − 1 candidates of a tick against the compute pass), the emitter rule unchanged to the bit for 150 realistic descriptions, 20 mutants; left open after the round: `-emitter` gives one file to every emitter node, the preview's wall clock against the route's ticks for a `tick` other than 1/60, no word in the editor for a rate over the capacity, no test that interrupts a save |
| G3-11 | review | 1 | a77e579 | graph: TextureOf (HDR/depth), Buffer, Import, History pairs, AddPass with depth/reads/writes, pre-GPU validation, last-use release + aliasing (`Lifetimes`), `ExecuteInto`; Post bloom chain via `UseGraph`, byte-identical; built on G-04/G3-07 (in review) |
| UI-33 | review | 1 | 50cbc7e | family: view/text-area readback — ListView Flickable members, TextArea.lineCount, Paragraph objectName; editable_text matches Qt; virtual_list builds, differs on delegate `list.width` (next family); matrix updated; built on UI-06/UI-18 (in review) |
