# Outside projects — what to take and what to leave

Outside projects judged for gfx: what is worth taking, and what to ignore.
Five were looked at on 2026-12-08 and two more (Cloud Lab, Radiance
Cascades) on 2026-12-20 and noalloc on 2026-12-22; one (Ashen Engine)
waits on its release, at the end. The items to take have rows in
[`TODO.md`](../../TODO.md): mesh cooking and foliage under "Missing
features" and the deferred ones under "Later". This note holds the
reasons; the meshoptimizer list below was brought up to date on
2026-12-14.

How each was read: RTX NTC, deformable Gaussian splats and meshoptimizer are
written from memory of their documentation, not rechecked against current
releases. The two GitHub repositories were read on the day (README and a few
source files), not built or run. Statements about gfx come from a grep of
this tree on the same day.

The two of 2026-12-20: Cloud Lab's repository was read (the engine's
README, its three GLSL files and the form recipes), not run, and it
publishes no frame times. Radiance Cascades was read from the site's index
and four of the pages it links (Jason McGhee's article, Yaazarai's two for
GM Shaders, tmpvar's playground) plus the abstract of the holographic
paper; Sannikov's own paper and the holographic paper's body could not be
fetched, so nothing here rests on them.

noalloc (2026-12-22) was read from its README, file list, `go.mod` and
allowlist. It was not installed or run, so how it behaves on gfx, and
whether it works on Windows at all, is not known.

## Summary

| project | verdict | take | ignore |
| --- | --- | --- | --- |
| [meshoptimizer](https://github.com/zeux/meshoptimizer) | **use** | `gltfpack` in the asset cook; ports of the simplifier, vertex-cache order and shadow index buffer; later a Go decoder for its glTF compression | linking the library (cgo); meshlets until cluster streaming is on the table |
| RTX NTC SDK | **later, one mode only** | decode-at-load to cut download size, if texture size becomes the problem | per-sample decoding in the shader; anything needing Cooperative Vectors |
| [foliage-mass-prototype](https://github.com/koerye/foliage-mass-prototype) | **ideas and assets only** | the leaf-card facing blend, the stylised leaf shading terms, height-masked wind; its exported GLBs | the code (non-commercial licence, GLSL on Three.js) |
| Deformable Gaussian splats | **ignore for now** | the cage-binding idea, if a splat renderer is ever built | all of it until then: gfx has no splat renderer |
| [NetWasm.UI](https://github.com/matengo/NetWasm.UI) | **ignore, two ideas noted** | build-once components patched by signals, as a direction for `script/gml` | the framework: it is C# driving the browser DOM |
| [Cloud Lab](https://github.com/lovisdotio/cloud-lab) | **ideas; the code may be ported (MIT)** | the fade for a camera inside cloud, the inspection passes, a cached light volume once the light march is measured as the cost, single authored clouds later | the engine itself: WebGL 2, one cloud in a box, a tone-mapped picture with its own sky and no depth |
| [Radiance Cascades](https://radiance-cascades.com/) | **later, in two places** | the 2D form as the way to do roadmap ticket G2-24 (2D lights), with jump flooding built first; the screen-space form as one candidate in G3-25 (the GI prototype) | world-space probe grids in 3D, the holographic variant and the artefact fixes until the plain form is in |
| [noalloc](https://github.com/theconsensuslabs/noalloc) | **try the checker; ideas for `mem`; not a dependency** | a trial of `//noalloc:root` on three pure-Go hot paths, as the missing "0 allocs in hot paths" check; fixed capacity with a full flag as the rule for `mem`'s pools | importing its containers, JSON, `fmt` and HTML packages |
| [Ashen Engine](https://ashenengine.com/) | **not judged: look once it is out (planned 2026-12-22)** | to be seen | to be seen |

## meshoptimizer — use

A C/C++ library (MIT, no dependencies) for index and vertex reordering,
simplification, meshlets and mesh compression, plus `gltfpack`, a
command-line glTF optimiser.

It lines up with two steps already in `TODO.md`: step 2 (cook and ship) and
step 3 (mesh LODs, later cluster-based geometry streaming).

Take, cheapest first:

1. **`gltfpack` as an offline cook step.** Without `-c` it reorders,
   quantises and simplifies, and writes plain glTF. Not in the cook yet.
   Its quantised output (`KHR_mesh_quantization`, the default) loads since
   2026-12-10: `render/gltf` reads normalised 8- and 16-bit integer
   accessors. That was checked on hand-built files, not on a real
   `gltfpack` output.
2. **Shadow index buffer** (`generateShadowIndexBuffer`): a position-only
   index buffer for depth and shadow passes. Done 2026-12-10
   (`render/shadowindex.go`).
3. **Vertex-cache and vertex-fetch ordering**: done 2026-12-10 as
   `OptimizeVertexCache` and `OptimizeVertexFetch` in `render/meshopt.go`,
   applied at load behind `Renderer3D.OptimizeModels` (off by default:
   triangle order matters to blended and dissolving surfaces). Not yet a
   cook-time pass.
4. **Simplifier** (`simplify`, `simplifyWithAttributes`): still to port.
   `Model` picks a LOD by projected size since 2026-12-14, with levels
   from the existing vertex-clustering simplifier, which has no error
   bound and ignores attributes.
5. **`EXT_meshopt_compression` decoder in Go**: a few hundred lines of
   integer code; lets compressed GLBs load on every target including wasm.
   Worth it once download size matters (Harbor's web build).

Ignore:

- Linking the library. The no-cgo rule rules it out, and the wasm build of
  it would have to be called through JS.
- Meshlets and `clusterlod.h` for now. They belong to cluster-based geometry
  streaming, which `TODO.md` puts after culling, LODs and the replay
  baseline.
- Triangle strips and the overdraw optimiser: little gain on current GPUs.

## RTX NTC SDK — later, one mode only

NVIDIA's Neural Texture Compression: a material's whole texture set becomes
low-resolution latent grids plus a small per-material network, several times
smaller than BC7 at similar quality. Compression needs an NVIDIA GPU (CUDA);
decoding is shader code (HLSL/GLSL) for any vendor.

Take:

- **Decode at load, transcode to ordinary textures.** Saves disk and
  download only; the renderer and every material stay as they are. It needs
  the fallback decoder ported to WGSL (latent fetches and a small MLP) as a
  compute pass, and a compression step in the cook on an NVIDIA machine.
  Only worth doing when texture download size is a measured problem, most
  likely on web.

Ignore:

- **Decode per sample in the pixel shader.** It saves VRAM but gives up
  hardware filtering, so every material lookup becomes stochastic and leans
  on TAA to resolve; that touches the whole material shader and the cost is
  paid per pixel.
- **Cooperative Vectors.** The fast inference path is DX12 and a Vulkan NV
  extension; WebGPU has no equivalent.
- The decode-on-sampler-feedback mode: WebGPU has no sampler feedback.

Check the SDK's licence before shipping anything derived from its shader
code.

## foliage-mass-prototype — ideas and assets only

A browser tool (TypeScript, Three.js, WebGL 2) that generates stylised
trees, shrubs, grass and rocks and exports GLB/FBX with LOD levels.

Take:

- **The leaf shading recipe**, which ports to WGSL as a foliage variant of
  the material shader: a backlit translucency term, a cool tint in shadow, a
  sunlit rim on the silhouette, and a vertical warmth gradient over the
  crown.
- **Leaf cards that turn toward the camera**: each card carries its centre
  and corner offset as vertex attributes, and one uniform blends between the
  authored orientation and camera-facing.
- **Wind**: sine sway over world position in the vertex shader, masked by
  height so the crown moves more than the trunk, with the per-vertex weight
  carried in the second UV set.
- **Its output as assets.** The licence allows any use, commercial included,
  of what the tool exports, so its GLBs can go straight into Harbor or rds.

Ignore:

- **The source.** The licence is custom and non-commercial for the code, so
  nothing may be copied or translated line by line; reimplement from the
  ideas above.
- Its rock, clay, sketch and scene studios, the Electron shell and the MCP
  server: unrelated to the framework.

## Deformable Gaussian splats — ignore for now

Physics-driven deformation of 3D Gaussian splat scenes (PhysGaussian, VR-GS,
Gaussian Splashing and similar): Gaussians ride on simulation particles or a
tetrahedral cage, and each one's covariance is transformed by the local
deformation gradient.

gfx has no Gaussian splat renderer. (`Material.Splat` in `render` is the
slope-blended second texture layer, an unrelated thing with a similar name.)
A splat renderer with per-frame sorting would have to come first, and
nothing built on gfx asks for captured scenes today.

Keep one idea for the day it does: bind Gaussians to an XPBD tetrahedral
cage in `physics/p3` by barycentric weights and rewrite positions and
covariances in a compute pass before the sort. That is the cheapest of the
published routes and the only real-time one.

## NetWasm.UI — ignore, two ideas noted

A C# browser UI framework compiled ahead of time to WebAssembly. Components
build their DOM once; signals then patch single nodes. All DOM changes for a
tick cross to JS as one byte buffer.

Ignore the framework: it renders through the browser DOM and CSS, and gfx
draws its own UI on the GPU in Go.

Two ideas are relevant:

- **Build once, patch by signal.** gfx rebuilds the element tree every frame
  and `script/gml` softens that with whole-document memoisation. If the
  memoisation stops being enough (large documents where one binding changes
  per frame), binding a `Property` directly to the element field it feeds is
  the known alternative, and `core`'s dependency tracking already has the
  graph for it.
- **One batch per tick across the JS boundary.** Already gfx's rule for the
  web backend; NetWasm.UI's op-buffer encoding is a worked example if the
  `gpu` js path ever needs the same treatment.

## Cloud Lab — ideas; the code may be ported

A browser studio for one volumetric cloud at a time (JavaScript and GLSL on
WebGL 2, MIT, no dependencies): eight authored kinds (cumulus,
cumulonimbus, cirrus, lenticular, mammatus, stratocumulus, supercell, a
cloud sea), each grown from a seed.

How it differs from [`Atmosphere.Clouds`](clouds.md): gfx marches an
endless layer whose shape comes from a weather map and two noise volumes,
and asks for the sun at every step with a short march of its own. Cloud Lab
builds one cloud in a box and bakes its light into a second volume, so the
camera's march reads the light instead of marching for it.

1. The CPU splats ellipsoids (tens for a cirrus, about 300 for a
   cumulonimbus) into a 112×80×112 distance field (`forms.mjs`: a recipe per kind, such as a shelf, updrafts
   of unequal age, an anvil).
2. A GPU pass carves that into a 160×112×160 density volume with noise
   that bends its own coordinates (`volume.glsl`).
3. A second pass fills a 96×72×96 light volume with mips (`bake.glsl`).
   Each texel holds four things: how much sun arrives (15 steps toward the
   sun, each 1.3 times the last, read from coarser mips as they lengthen),
   how open the sky is above (four samples up a widening cone), how open
   the side and underside are, and how much lit cloud stands there.
4. The camera's march (`trace.glsl`) takes two near samples toward the sun
   for the close shadow and one read of the light volume for the rest. It
   reads the lit-cloud channel at two coarse mips as light arriving from
   neighbouring cloud.

Take, cheapest first:

1. **The fade for a camera inside cloud.** Within 1.4 km of the eye the
   density is cut to between 2 and 16% by a slow noise and restored with
   distance, and the light is varied by the same noise, so the view from
   inside a dense cloud shows drifting structure and not a flat grey. It is
   a dozen lines in the march and answers the open row "Flying through the
   layer" in `clouds.md`.
2. **Inspection passes with a split screen.** One uniform picks what the
   cloud pass shows (a section through the density, the sun's visibility,
   the direct light alone without the scattered and fill terms) and a
   second sets how much of the screen shows it beside the finished picture.
   `CLOUD_DUMP` writes whole skies today; this shows which term is wrong.
   It serves the open row on looking at the history in motion.
3. **A cached light volume.** The ground shadow map is already this in two
   dimensions (512², 16 km round the eye, redrawn every fourth frame).
   Giving it a few slices of height and the two openness channels would
   replace the light march at each view step (4 to 8 samples by tier) with
   about two near samples and one read. It would also bring two things the
   layer lacks: crevices that are darker than crowns, and a longer reach
   toward a low sun (Cloud Lab's cone runs about 11 km; today's march
   reaches 1.3 km). It waits on the RTX 3050 measurement in `clouds.md`: build it if
   the light march is where the time goes.
4. **Single authored clouds.** The weather-map layer cannot make an anvil,
   a wall cloud or a lens. The ellipsoid recipes are small and seeded, and
   such a cloud could be marched as a placed volume beside the layer. Build
   when a game asks for a storm to fly round (PTG, Drone Pilot).

Ignore:

- **The engine as it stands.** It owns its canvas and returns a
  tone-mapped, opaque picture with its own sky, haze and lens, so nothing
  can stand in front of its cloud and nothing behind it shows through.
- **The march's budget.** Base steps of 23 to 62 m by quality with a bound
  of 1024 a ray, and a whole-frame blend with the last picture that starts
  again when the camera moves. gfx marches as little as a sixteenth of the
  pixels with 64 to 160 steps
  and carries its history with the camera, which is the better trade for a
  game.
- **Its scattering sum and phase function.** Three falling exponentials,
  and a constant with three lobes; gfx's five octaves and two lobes do the
  same work.
- **The box.** Wide layers are made by mirroring tiles into haze. gfx's
  shell round the planet is the right model for a sky.

The licence is MIT, so shader code may be ported to WGSL with its notice
kept; add it to the licence audit in `TODO.md` if any is.

## Radiance Cascades — later, in two places

Alexander Sannikov's method for global illumination (he is a graphics
programmer at Grinding Gear Games), collected with its papers, articles
and demos at radiance-cascades.com.

The idea: near a light, shadows need many probe positions but few
directions; far from it, few positions but many directions. So the light
field is kept in a stack of grids. In 2D each level has half the probes
along each axis and four times the directions of the one below, and its
rays cover only a band of distance that starts where the level below
stopped and is four times as long. Every level therefore costs the same
number of rays. The levels are merged from the top down, each ray that
met nothing taking what the level above saw in its direction, and the
bottom level then holds the light arriving at every pixel. The cost does
not depend on how many lights there are, any lit surface is a light, and
there is no noise to filter over frames.

What a 2D frame needs, as the articles build it: the scene drawn to a
texture as emitters and occluders, a distance field of it by jump
flooding, then one fragment pass per level (ray march and merge together),
five to seven levels for a 1080p picture by how far the first level
reaches. Memory is the thing to watch: Yaazarai puts a 1024² picture with
four rays a probe at a 4K texture when every ray has its own texel, and
averaging each four rays before storing cuts that by 75%. The one
measurement read is from the holographic paper's abstract: 1.85 ms for 512² and 7.67 ms for
1024² on an RTX 3080 laptop.

Where gfx stands: no 2D lighting and no jump flooding (the latter is an
idea in [`sdf-ideas.md`](sdf-ideas.md)). In 3D, light that bounces is one
traced ray a pixel at a quarter of the resolution, steadied over frames
([`raytracing.md`](raytracing.md), step 5), and lamps are capped at 16.

Take:

1. **The 2D form, as the way to build ticket G2-24** (one bounded 2D light
   and occluder path, in `docs/roadmap-godot-unreal.md`). It gives lights,
   soft shadows and glowing shapes in one pass with a fixed cost, where
   per-light shadow geometry costs more with every light. It is fragment
   passes over half-float targets, so it runs on the web as it stands. Jump
   flooding comes first, and that also serves two entries in
   `sdf-ideas.md` (glows for any path, the selection outline).
2. **The screen-space form, as one candidate in ticket G3-25** (the wider
   GI prototype, which already asks for probes and software tracing to be
   compared). Probes sit on the depth buffer and their rays run through the
   trace scene; `trace_nearest` already takes a start and an end distance,
   which is the band a level needs. It would give bounce light without
   grain, and lamps beyond the 16 (`maxLights`) and glowing surfaces would
   light the scene. It will cost more rays
   than today's bounce pass. A rough count, not a measurement: probes
   every 4 pixels at 1334×750 with 16 rays each is a million rays a level,
   five levels, against the 150 to 330 million rays a second measured on
   the Intel machine. So it is for the discrete GPU tier, after G3-25's
   other candidates are on the table.

Ignore:

- **World-space probe grids in 3D.** Memory grows with the cube of the
  grid (tmpvar's page gives the formula and no shipped numbers), and
  nothing read shows it working at a game's scale.
- **The holographic variant** until the plain 2D form is in and its
  artefacts have been seen. Its body was not read.
- **The artefact fixes in advance** (ringing round a small light, leaks
  between probes). One article puts some of them at twice the frame time.
  Add one when the artefact shows.
- **The demos' code as a base.** They are GameMaker, Shadertoy and Unity
  shaders, and Yaazarai's repository carries no licence. Jason McGhee's
  page (MIT) and Sannikov's paper repository (MIT) are safe to read
  closely.

## noalloc — try the checker; ideas for `mem`

A Go tool and library set (MIT, Go 1.27 or later, 17 commits since
October 2026) for code that must not allocate on the heap. Its README
says the repository is written entirely by AI under a human's direction,
is used in production by its authors' web service, and "is experimental
and may change vastly".

It has three parts:

- **A checker.** Mark a function `//noalloc:root` and the `noalloc`
  command reports every line in its whole call tree that can allocate,
  with the chain of calls that leads there. It reads the compiler's escape
  analysis (`go build -gcflags=-m`), follows calls with type analysis, and
  compares the result with the allocating runtime calls in the compiled
  code. A baseline file lets code that already allocates be adopted
  without fixing everything first, and exemptions carry a reason.
- **`bounded`.** Containers of fixed capacity (byte buffer, list, map,
  free list) over chunks lent by a pool within a budget. A write that does
  not fit does nothing and marks the container full.
- **Allocation-free replacements** for JSON (by code generation), `fmt`
  formatting and HTML and URL escaping.

Where gfx stands: the rule is "hot paths target 0 allocs/op", `mem` is
still a doc-only stub, and DESIGN.md §7 notes that the check for the rule
"isn't set up". What exists is 20 `testing.AllocsPerRun` guards in 19 test
files. Those count allocations only for the inputs a test happens to run.

Take:

1. **A trial of the checker**, as the missing check. It proves a property
   of every path from a root, where a guard measures one run. Try it on
   three paths that are pure Go and already guarded, so its findings can be
   compared with what is known: `AnimationPlayer.Advance`, `p3`'s queries,
   `scene.Tree.Update`. Use the baseline mode. Decide from the noise: if
   the findings are real allocations or few exemptions, add the roots and
   a step in `scripts/check.sh`; if they are mostly calls it cannot
   follow, stop. It is a tool run beside the build, and its directives are
   comments, so the module gains no dependency.
2. **Its rule for a container that is full**, for when `mem` is built: a
   fixed capacity, a write that does not fit is dropped, and one flag or
   count says so. gfx already does this by hand where it caps things (the
   2D particle emitter drops and counts what is over its cap); `mem`'s
   pools should make it the default shape. Its fixed-capacity map is the
   piece gfx has no equivalent of: a Go map allocates when it grows.
3. **`alloctest.Zero`**, as a pattern for gfx's own guards: it wraps
   `AllocsPerRun`, fails on anything but zero and skips under `-race`
   (which allocates for its own bookkeeping). A dozen lines in a gfx
   internal package, not an import.

Expect these limits in the trial:

- **Calls it cannot follow count as allocating.** A call through a
  function value, an interface with implementations outside the module,
  and assembly that calls through a register are all reported. gfx's GPU
  calls go through `ffi`'s assembly trampolines, which call through a
  register by design, and the UI is callbacks and interfaces throughout.
  The render and UI paths will need many `measured` allowlist lines backed
  by tests before they say anything useful. That is why the trial starts
  on pure-Go paths.
- **One build only.** It checks the platform and inlining of the build it
  ran on. gfx ships three, and the web backend's `syscall/js` calls
  allocate where the native ones do not.
- **It parses compiler output**, which changes between Go releases, so it
  has to be pinned with the toolchain.
- **Windows is unverified.** Its numbers are from an Apple M4 and its
  check of compiled code reads assembly and symbol names.

Ignore:

- **Importing `bounded` as `mem`'s base.** gfx's design is arenas of
  plain data with `Handle[T]` and a reset per frame; `bounded` is a chunk
  lender built for server requests, with a lock on every borrow, and its
  own README lists the ways to read freed memory through it. A core layer
  should not rest on a two-month-old library that says it may change
  vastly.
- **The JSON, `fmt` and HTML packages.** gfx's JSON (scene files, saves,
  the cook) runs at load time, not per frame. Per-frame text such as an
  FPS counter can use `strconv.Append*` directly.

## Ashen Engine — to look at once it is released

Not judged yet: there is nothing to read but the site. Its author plans to
put "Ashen Core" on GitHub on 22 December 2026, free; the site gives no
time zone, no licence and no repository address yet, and says the link
will appear at https://ashenengine.com/#start.

What the site says (read 2026-12-20): a Windows x64 tool for making 3D
films by having an AI coding assistant write and edit the scene's code in
a local folder, rendered offline on the PC. The build uses 64-bit Python
3.14 and desktop OpenGL 3.3 with depth textures and four samples, and one
of the films was rendered on Intel integrated graphics. It claims nearly
three minutes of film rendered in 14 minutes. The sets and effects of the
films are not part of the release.

When it is out, check, in this order:

1. The licence, before reading any code closely.
2. What the renderer is: its passes and shaders, and how it lights a
   scene at that speed on integrated graphics. That is the same class of
   machine as gfx's development laptop, so its cost per frame is a fair
   comparison for `render.Post`.
3. How a scene is described for the assistant to edit (files, a scene
   language, the commands it runs to render a take at a lower quality
   first). gfx's headless `-screenshot` paths and `.gml` documents serve
   the same loop; a better shape for it would be worth taking.

Then give it a verdict and rows like the others, or delete this section.
