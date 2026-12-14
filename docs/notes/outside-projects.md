# Outside projects — what to take and what to leave

Five outside projects looked at on 2026-12-08, each judged for gfx: what is
worth taking, and what to ignore. The items to take have rows in
[`TODO.md`](../../TODO.md): mesh cooking and foliage under "Missing
features" and the deferred ones under "Later". This note holds the
reasons; the meshoptimizer list below was brought up to date on
2026-12-14.

How each was read: RTX NTC, deformable Gaussian splats and meshoptimizer are
written from memory of their documentation, not rechecked against current
releases. The two GitHub repositories were read on the day (README and a few
source files), not built or run. Statements about gfx come from a grep of
this tree on the same day.

## Summary

| project | verdict | take | ignore |
| --- | --- | --- | --- |
| [meshoptimizer](https://github.com/zeux/meshoptimizer) | **use** | `gltfpack` in the asset cook; ports of the simplifier, vertex-cache order and shadow index buffer; later a Go decoder for its glTF compression | linking the library (cgo); meshlets until cluster streaming is on the table |
| RTX NTC SDK | **later, one mode only** | decode-at-load to cut download size, if texture size becomes the problem | per-sample decoding in the shader; anything needing Cooperative Vectors |
| [foliage-mass-prototype](https://github.com/koerye/foliage-mass-prototype) | **ideas and assets only** | the leaf-card facing blend, the stylised leaf shading terms, height-masked wind; its exported GLBs | the code (non-commercial licence, GLSL on Three.js) |
| Deformable Gaussian splats | **ignore for now** | the cage-binding idea, if a splat renderer is ever built | all of it until then: gfx has no splat renderer |
| [NetWasm.UI](https://github.com/matengo/NetWasm.UI) | **ignore, two ideas noted** | build-once components patched by signals, as a direction for `script/gml` | the framework: it is C# driving the browser DOM |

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
