# gfx

A Go framework for 2D user interfaces and 3D games, rendered through
WebGPU. Desktop and browser builds use `go build` without cgo. Native
desktop rendering loads wgpu-native at runtime. Android uses a small
NativeActivity glue layer and the Android NDK.

- **2D UI** with reactive properties, signals, animation, flexbox,
  QML-style anchors, keyboard focus, overlays, virtualized lists, text
  editing, SDF drawing and MSDF text. The `.gml` runtime supports a subset
  of QML and JavaScript with live bindings, hot reload and translation hooks.
- **Godot-inspired 3D.** Live `.gml` scenes describe renderable objects
  and colliders, with an ECS-backed transform tree available to Go
  code. The runtime includes instanced forward PBR, HDR post-processing,
  dynamic resolution, glTF and binary FBX loading, GPU skinning, clip
  blending, kinematic and basic rigid-body physics, and embedded 3D
  viewports. Experimental WGSL-traced lighting and a reference path
  tracer complement the raster path.
- **Platforms** include Windows, Linux (X11), Web (WebAssembly), and
  Android (API 29+). On desktop, the headless host supports synthetic
  input and screenshots without a display.

## Quick start

```bash
git clone https://github.com/sushvibez/gfx && cd gfx
bash scripts/fetch-wgpu.sh   # wgpu-native into build/wgpu (Linux, Windows via Git Bash)
bash scripts/fetch-fonts.sh  # fonts and sample images into build/
cd examples
go run ./kitchensink                        # a window
go run ./kitchensink -screenshot out.png    # the same, headless
go run ./qml -file qml/gpui/hello_world.gml  # a .gml example with hot reload
go run ./viewport3d                        # a 3D scene embedded in a 2D UI
go run ./fps                               # walk a .gml level with collision
```

Run `bash scripts/fetch-assets.sh` from the repository root to get the
optional model and textures used by the FPS example.

[docs/getting-started.md](docs/getting-started.md) has the full walk
through, the environment variables, and a catalogue of every example.

## Use it in your project

```bash
go get github.com/sushvibez/gfx
```

```go
import (
    "github.com/sushvibez/gfx/core"
    "github.com/sushvibez/gfx/ui"
    "github.com/sushvibez/gfx/ui/shell"
)
```

The framework is one Go module. The examples are a second module
(`examples/`) so the framework's `go.mod` carries no demo-only
dependencies.

## Layout

Strictly layered; every package depends only on the layers below it, and
`internal/layering` is the test that enforces it.

| Package | Responsibility |
|---------|----------------|
| [`core`](core) | math, `Property[T]` with dependency tracking, signals, event loop, animation |
| [`mem`](mem) | arenas, pools, generation handles (design only so far) |
| [`ffi`](ffi) | shared-library loading and calling without cgo |
| [`app`](app) | windowing, input, lifecycle, the headless backend |
| [`gpu`](gpu) | WebGPU: wgpu-native natively, the browser's WebGPU on the web |
| [`ecs`](ecs) | sparse-set ECS with GPU-sharable columns |
| [`render`](render) | render graph, 2D batcher, 3D renderer, glTF/FBX, text, paths, SVG, PDF |
| [`scene`](scene) | node tree over `ecs` |
| [`ui`](ui) | the widget toolkit; `ui/shell`, the window and frame-loop helpers; `ui/workbench`, a window of dockable panes for tools |
| [`physics`](physics) | `physics/p3`: shapes, queries, a kinematic character, rigid dynamics |
| [`audio`](audio) | decoding and software mixing over ALSA, WinMM, AAudio, and Web Audio |
| [`md`](md) | CommonMark + GFM parser, layout and a `ui` element |
| [`script`](script) | `script/gml`, the `.gml` engine; `script/cmd/gfx`, the WGSL layout codegen |
| [`examples`](examples) | runnable samples, one directory each |

## Documentation

- [docs/getting-started.md](docs/getting-started.md): install, run, first program, examples.
- [docs/core.md](docs/core.md): properties, signals, the event loop, animation, math.
- [docs/ui.md](docs/ui.md): the widget toolkit and the element builder.
- [docs/gml.md](docs/gml.md): the `.gml` language reference.
- [docs/3d.md](docs/3d.md): the 3D renderer, assets, animation, physics.
- Experimental lighting paths and their measurements are in the [traced lighting notes](docs/notes/raytracing.md).
- [docs/gpu.md](docs/gpu.md): the WebGPU layer, `ffi`, `ecs` and codegen.
- [docs/platforms.md](docs/platforms.md): Linux, Windows, Web, Android.
- [docs/headless-and-ci.md](docs/headless-and-ci.md): driving programs without a display.
- [DESIGN.md](DESIGN.md): the architecture and roadmap, with status notes.
- [TODO.md](TODO.md): what is open, and [CONTRIBUTING.md](CONTRIBUTING.md).

## Status

`scripts/check.sh` checks formatting, builds and vets the framework and
examples for Linux, Windows and js/wasm, runs the layering and Go tests,
and captures headless screenshots when wgpu-native is available.
Device and browser runtime coverage is tracked separately.
[Platform support and verification](docs/platforms.md)

The next 3D milestone is a playable, profiled vertical slice on a
defined desktop hardware target. It will exercise cooked assets,
streaming, stable frame times and a small authoring workflow from editor
to packaged build. Unreal-class production capabilities are a
long-term goal. The 2D track continues to validate the supported QML
subset and improve text input and accessibility.
[Engine roadmap and open work](TODO.md)

## License

[Apache-2.0](LICENSE). Third-party attributions are in [NOTICE](NOTICE).
Two directories are GPL-3.0 instead, because they derive from the GPL
QML-Examples-Collection corpus used for the parity review:
[`examples/qmlgo`](examples/qmlgo) and
[`script/gml/check/qml-examples`](script/gml/check/qml-examples); the
framework does not import either.
Contributions are accepted under the terms in
[CONTRIBUTING.md](CONTRIBUTING.md#licence): Apache-2.0, a grant that lets
the project move to another open-source licence later, and a signed-off
commit (`git commit -s`).

### Maintainers: enforcing the sign-off

GitHub does not check sign-offs itself; the free DCO app does:

1. Open <https://github.com/apps/dco>, choose **Install** (or
   **Configure** if it is already on the account), pick the account that
   owns the repository and select only this repository.
2. The app now adds a **DCO** check to every pull request. It fails when a
   commit has no `Signed-off-by:` line matching the commit's author, and
   its details page tells the contributor how to fix it
   (`git commit --amend -s` for the last commit,
   `git rebase --signoff main` for several).
3. Make the check required so an unsigned pull request cannot be merged:
   **Settings → Rules → Rulesets → New branch ruleset**, target the
   default branch, enable **Require status checks to pass** and add
   **DCO**. (The check appears in that list once the app has run on a
   first pull request; open a test one if the list is empty.)

Pushes made straight to the default branch by maintainers are not pull
requests, so the check does not run on them. Optionally, a
`.github/dco.yml` file configures the app, for example to let a
contributor sign off past commits with one remediation commit instead of
rewriting history:

```yaml
allowRemediationCommits:
  individual: true
```
