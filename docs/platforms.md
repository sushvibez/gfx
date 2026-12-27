# Platforms

gfx targets Linux, Windows, the web (WebAssembly) and Android from one
`go build`, with no C toolchain except for Android packaging. The `app`
package owns windows, input and lifecycle per platform; `gpu/plat` makes a
WebGPU surface from an `app.Window`; everything above those two layers is
platform-independent. This page says what each backend is made of, what it
has been verified on, and which `app.Window` methods are stubs where.

| Platform | Window and input | GPU | Source files | Status |
|---|---|---|---|---|
| Linux | X11 via `ffi` (purego) | wgpu-native, Vulkan | `app/x11_linux.go`, `app/monitor_x11_linux.go`, `app/clipboard_x11_linux.go`, `app/gamepad_linux.go`, `gpu/plat/plat_linux.go` | Development platform; everything is exercised here |
| Windows | Win32 via stdlib `syscall` + purego | wgpu-native, D3D12 by default | `app/win32_windows.go`, `app/monitor_windows.go`, `app/gamepad_windows.go`, `gpu/plat/plat_windows.go`, `gpu/wgpu_abi_windows.go` | Headless rendering verified on Windows 11; windowed use less exercised (below) |
| Web | `<canvas>` + DOM events via `syscall/js` | the browser's `navigator.gpu` | `app/web_js.go`, `app/monitor_js.go`, `app/gamepad_js.go`, `gpu/api_js.go`, `gpu/plat/plat_js.go` | Builds and vets on every `check.sh` run; on-screen checks are manual |
| Android | `NativeActivity` + a small cgo glue | wgpu-native cross-compiled from source, Vulkan | `app/android.go`, `app/android_glue.c`, `app/android_glue.h`, `app/asset_android.go`, `app/sensor_android.go`, `gpu/plat/plat_android.go` | Verified on an Adreno 740 phone (Android 16) and the API 36 x86_64 emulator |
| Headless | virtual window, synthetic input | offscreen wgpu-native | `app/headless.go` | See [headless-and-ci.md](headless-and-ci.md) |
| macOS / iOS | none | (wgpu-native's Metal backend would cover rendering) | | Not supported; `fetch-wgpu.sh` can download the dylib but there is no `app` backend |

`app.Host` (`app/headless.go`) is the interface every backend provides:
`Poll`, `Size`, `Scale`, `MouseEvents`, `KeyEvents`, `EachFrame`,
`SetCursor`, `Destroy`. `*app.Window` implements it on all four platforms and
`*app.Headless` implements it with no display.

## What every backend has, and where the stubs are

`app.Window` carries the same method set on every platform, so code above
`app` compiles everywhere; where a feature does not exist the method is a
no-op or returns an error.

| Feature | X11 | Win32 | Web | Android |
|---|---|---|---|---|
| `NewChild` (second window) | Shares the parent's display connection; only the primary may be polled, and `NewChild` on a non-primary window returns an error | Owned top-level window (dialog semantics); `Positioned`/`Fullscreen` children are independent top-levels | Error: `multi-window is not implemented on web` | Error: `multi-window is not implemented on android` |
| `Hide` / `Show` | Withdraw / map the window | `SW_HIDE` / `SW_SHOW` | Sets the canvas `display` style | No-ops |
| `SetTitle` | Yes | Yes | Yes | No-op (the activity owns the title) |
| `Monitors()`, `SetFullscreen`, `MonitorIndex` | XRandR | `EnumDisplayMonitors` | `window.screen`; `requestFullscreen` is only granted from a user-gesture handler, so a call from frame code is silently rejected | The activity surface; `SetFullscreen` is a no-op and `MonitorIndex` is 0 |
| `RetainDisplay` | Keeps the X connection open after `Destroy` (the Vulkan ICD hooks it) | No-op | No-op | No-op |
| `Options.Transparent` (per-pixel alpha) | ARGB visual; needs a compositor | Accepted, not implemented | Accepted, not implemented | Accepted, not implemented |
| `Options.EmbedsWindows` (children of other programs) | Not needed; accepted | Keeps the redirection bitmap and clips children, without which such a child cannot be seen | Accepted | Accepted |
| `Options.Hidden` | Created unmapped, mapped by `Show` | Created without `WS_VISIBLE` | Canvas starts `visibility: hidden` | Accepted (the system shows the window) |
| `Unmovable`, `Unresizable`, `Unminimizable` | Motif and `WM_NORMAL_HINTS` hints, which a window manager may ignore | Implemented | Accepted (the browser owns the canvas) | Accepted |
| `Scale()` (DPI) | `Xft.dpi` at creation | Per-monitor DPI | `devicePixelRatio` at creation | The display's density / 160, at least 1 |
| `ClipboardText` / `SetClipboardText` | X11 selections with INCR | Win32 clipboard | `navigator.clipboard` plus the `paste` event (compile-checked, not verified in a browser) | `ClipboardManager` over JNI (verified on a phone) |
| Files from other programs (`Window.AcceptFiles`, `ClipboardFiles`) | None yet | `WM_DROPFILES`, `CF_HDROP` | None yet | None |
| Gamepad | joydev (`/dev/input/jsN`) | XInput, with a WinMM fallback for DirectInput-only sticks | `navigator.getGamepads()` | None yet |
| Touch (`TouchEvents`, `app.Gestures`) | None | Multi-touch (`WM_TOUCH`; the primary contact is also mirrored onto the mouse stream) | Multi-touch | Multi-touch |
| `app.Accelerometer` / `app.Orientation` | Stub (`ok=false`) | Stub | Stub | Real |
| `app.Asset` / `app.DataDir` | Error / `""` | Error / `""` | Error / `""` | APK assets copied into the data directory on demand / the activity's data path |
| Audio (`audio/`) | ALSA via dlopen | WASAPI (shared mode, event driven; 64-bit), winmm waveOut where it cannot be opened | Web Audio (compile-checked only) | AAudio (verified on a phone) |

GPU readback (`Device.ReadTexture`, `Device.ReadBuffer`) exists on both
sides: `gpu/resources_native.go` and `gpu/compute_native.go` natively,
`gpu/readback_js.go` on the web, where it blocks the calling goroutine on
`mapAsync`. The headless `shell` screenshot paths stay native-only
(`ui/shell/screenshot_js.go`, `ui/shell/game_screenshot_js.go`); a running
web build is captured with `gfx.captureFrame()` instead (see the web
section).

## Linux

The window is X11 through purego (`app/x11_linux.go`): it works on every
Linux desktop including Wayland sessions through XWayland. Native Wayland is
not implemented; the `gpu` package only has the surface type constant for it,
and DESIGN.md lists Wayland under later work. The build tag is `!android`
rather than `linux` because `GOOS=android` also sets the `linux` tag.

Each `app.NewWindow` opens its own display connection with its own event
queue, so two top-level windows never cross-route; `NewChild` shares the
primary's connection instead and is routed by `XAnyEvent.window`. `Monitors()`
uses XRandR; `Options.X`/`Y` plus `Positioned` and `Fullscreen` place a
borderless window on a chosen head (what a multi-projector installation needs,
`examples/monitors -open N`). Transparent (ARGB) windows need a running
compositor. DPI comes from `Xft.dpi`; `GFX_SCALE` overrides it.

wgpu-native uses Vulkan here; a machine without a GPU can render headlessly
through lavapipe (Mesa's software Vulkan). `scripts/check.sh`,
`scripts/bounded.sh` and the QML comparison scripts are written for this
platform.

## Windows

Win32 windowing goes through stdlib `syscall` DLL loading and purego
function binding (`app/win32_windows.go`); the layout-sensitive structs
(`WNDCLASSEXW`, `MSG`) are kept field-for-field with the headers. Because
`PeekMessageW` only returns messages for windows created by the calling
thread, the package locks the main goroutine to its OS thread in `init`.
Messages are per thread, so two windows on the same goroutine share one pump:
polling either window services both.

GPU defaults differ from Linux: `GFX_WGPU_BACKEND` defaults to `dx12` (the
Vulkan swapchain path was observed blocking ~500 ms per frame on hybrid
laptops, and DX12 presents through DWM like every browser), and the DX12
swapchain is a DirectComposition visual (`GFX_WGPU_DX12_SWAPCHAIN=visual`)
so interactive resizes do not show the previous frame stretched. Set
`GFX_WGPU_BACKEND=vulkan` or `GFX_WGPU_DX12_SWAPCHAIN=hwnd` to experiment.

The ABI note: purego cannot pass struct arguments by value on Windows. The
three wgpu request functions (`RequestAdapter`, `RequestDevice`,
`BufferMapAsync`) take a 40-byte callback-info struct by value, and the Win64
convention passes any by-value struct larger than 8 bytes as a pointer to a
caller-made copy, so `gpu/wgpu_abi_windows.go` binds them as pointer-argument
functions and passes `&callbackInfo`. The SysV platforms use their own
trampoline instead (`gpu/wgpu_abi_other.go`, per-architecture files). The
`SetViewport` float signature stays on `purego.RegisterFunc` on Windows.

Status: the Win32 backend was developed on Linux. While writing this
page the headless path (`settings`, `kitchensink`, `cubes`, `qml` with
`-screenshot`, and `probe`) was run on Windows 11 with Go 1.27 and
wgpu-native 29.0.0.0 on D3D12 and produced correct PNGs, which also exercises
the by-pointer request calls. Windowed runs, input, DPI scaling (the only
backend whose scale follows the window from monitor to monitor), the DirectComposition swapchain and
XInput/WinMM gamepads were not exercised for this page. Windows-only
`Options`: `Hidden` (create unshown, `Show` after the first present),
`Unmovable`, `Unresizable`, `Unminimizable`. `scripts/check.sh` runs from Git
Bash.

## Web (WebAssembly)

The web target is `GOOS=js GOARCH=wasm`. `app/web_js.go` wraps a `<canvas>`:
if the host page has an element with id `gfx-canvas` it is used, otherwise a
canvas is appended to `<body>`. `gpu/api_js.go` calls `navigator.gpu`
directly; there is no wgpu-native on the web (`plat.LibPaths()` returns nil).

The canvas never resizes (2026-12-11): `NewWindow` sets its backing store
to `Options.Width` × `Height` times `devicePixelRatio` and its CSS box to
the logical size, once. `app/web_js.go` listens for no resize, so `Size()`
and `Scale()` keep those values when the browser window, the page zoom or
the screen changes, and in fullscreen.

`scripts/build-web.sh [example]` (default `triangle`) builds one example into
`examples/<name>/web/`:

1. copies `wasm_exec.js` from `$(go env GOROOT)/lib/wasm/`,
2. runs `GOOS=js GOARCH=wasm go build -ldflags="-s -w" -o examples/<name>/web/main.wasm ./<name>` from `examples/`,
3. lists the directory.

`counter`, `cubes`, `kitchensink`, `settings` and `triangle` ship an
`index.html`; for the others the script writes a copy of
`examples/counter/web/index.html`, the template: a `<canvas id="gfx-canvas">`,
a WebGPU availability check, `wasm_exec.js` and `gfxfs.js`, then
`gfxfs.ready()`, `new Go()` and
`WebAssembly.instantiateStreaming(fetch("main.wasm"), …)`. Serve the directory over HTTP, not
`file://`, because `instantiateStreaming` fetches the module:

```bash
scripts/build-web.sh settings
cd examples/settings/web && python3 -m http.server 8000
# open http://localhost:8000/ in a browser with WebGPU enabled
```

Examples build for the web when their `main.go` build tag includes `js`
(`animation`, `counter`, `cubes`, `devcheck`, `frost`, `interact`,
`kitchensink`, `materials`, `model`, `msdftext`, `overlays`, `paint`,
`particles`, `pong`, `settings`, `sink2d`, `triangle`, `workbench`, and `qmlgo/*`).

**Files on the web** (`scripts/web/gfxfs.js`, 2026-12-02). Go's js/wasm
runtime sends `os.Open`, `os.ReadFile`, `os.Stat` and `os.ReadDir` to
`globalThis.fs`; the stub `wasm_exec.js` installs answers ENOSYS, so every
loader that reads a file failed in a browser. `gfxfs.js` replaces it with a
read-only file system served over HTTP, so the same paths load on both
sides without changes to Go code. The working directory is `/`, so
`../build/x.glb` and `build/x.glb` both read `<base>build/x.glb`, with base
`fs/` next to the page by default. `GFX_WEB_FS` makes `build-web.sh` symlink
directories into `web/fs/` and write `web/fs/manifest.json` (path to size),
which `Stat` and `ReadDir` on directories need:

```bash
GFX_WEB_FS="build/assets build/textures build/models" scripts/build-web.sh materials
```

Writes fail with `EROFS`; files are fetched whole on first open and cached.
Verified in Chrome (SwiftShader) with `materials`, `model` and `fps`, which
load their textures and glTF this way.

**Readback and frame capture on the web** (`gpu/readback_js.go`,
2026-12-02). `Device.ReadTexture` and `Device.ReadBuffer` work on js: they
copy into a staging buffer and wait on `mapAsync`. That wait must not happen
inside a `js.FuncOf` callback, where the promise can never settle; `main` and
frame code under `app.Window.EachFrame` are fine. The canvas is configured
with `COPY_SRC`, and `globalThis.gfx.captureFrame()` returns a promise of
the next presented frame as `{width, height, data}`, with `data` an RGBA
`Uint8ClampedArray` ready for `ImageData`. `Surface.Present` takes the copy,
so a program that redraws only on input captures on its next redraw.
`ReadTexture` and `ReadBuffer` were verified in headless Chrome against an
offscreen target. Headless Chrome with SwiftShader cannot check
`captureFrame` itself: once a canvas frame is presented, every later
`mapAsync` on that device fails ("A valid external Instance reference no
longer exists"), the canvas stays blank in screenshots, and the GPU process
crashes on teardown. This happens even in a plain-JS page.

What is different or stubbed on js:

- **Headless screenshots are native-only**: `shell.Screenshot`,
  `shell.ScreenshotUI` and `shell.ScreenshotGame` return errors and
  `-screenshot` is native-only. Examples keep their screenshot code in
  `screenshot_native.go` / `screenshot_js.go` pairs. Use
  `gfx.captureFrame()` for a running web build.
- **No threads**: goroutines multiplex on one thread. Anything parallel in
  the framework must degrade to single-threaded as a scheduling policy, not a
  build variant; `shell` disables present-on-damage skipping on js.
- Dual-source blending (subpixel text) is not available on WebGPU, so text
  uses the grayscale path.
- `NewChild` returns an error; `SetFullscreen` only works from a user
  gesture; clipboard access goes through `navigator.clipboard` and the
  `paste` event and is compile-checked only.
- Touch is a full multi-touch stream; gamepads come from
  `navigator.getGamepads()`.
- Binary size: plain Go wasm starts at a few MB compressed; the script
  strips symbols (`-s -w`). TinyGo is kept as an option, not used.

`scripts/check.sh` builds and vets both modules for js/wasm on every run, so
the web target cannot silently rot; what it cannot do is look at the result,
so on-screen behaviour (and the 3D path in particular) is verified by hand in
a browser, not by CI.

## Android

Android is the one place the project uses cgo: `app/android_glue.c`
implements `ANativeActivity_onCreate`, owns the input and sensor loopers, and
runs the program's render loop on its own thread by calling the `//export
gfxAndroidMain` the program defines (see `examples/triangle/android.go`).
purego also needs cgo enabled on bionic. The window comes from the system,
so `app.Options` size and title are ignored; `app.NewWindow` blocks until the
activity hands over a surface, and Android 16 destroys and recreates the
first window during initial layout, so the backend waits for a live one.

Requirements (both scripts assume a Linux host: the NDK's
`prebuilt/linux-x86_64` toolchain path is hard-coded):

| Need | For |
|---|---|
| `ANDROID_HOME` (or `~/Android/Sdk`) with an NDK, build-tools and a platform | `aapt2`, `zipalign`, `apksigner`, `android.jar`, the NDK clang |
| rustup with the `aarch64-linux-android` and `x86_64-linux-android` targets, git | `scripts/build-wgpu-android.sh` compiles wgpu-native from source: upstream ships no Android prebuilt |
| `keytool` (a JDK) and `zip` | The debug keystore (`build/debug.keystore`, generated once) and adding native libraries to the APK |
| No Gradle, no Java sources | The manifest declares `android:hasCode="false"` and `android.app.NativeActivity` |

Build:

```bash
ABIS="arm64-v8a x86_64" scripts/build-wgpu-android.sh   # once; -> build/wgpu/android/<abi>/libwgpu_native.so
scripts/build-apk.sh triangle arm64-v8a                  # a phone (abi x86_64 = the emulator, the default)
adb install build/apk/triangle/triangle.apk
adb logcat -s gfx                                        # stdout/stderr of the program
```

`build-wgpu-android.sh` clones the pinned tag (`v29.0.0.0`, the same the
desktop fetches) into `/tmp/wgpu-native-v29.0.0.0` (`WGPU_SRC` overrides),
adds the Rust targets to the toolchain the checkout pins, and builds release
libraries for each ABI in `ABIS` (default both). `build-apk.sh <name> [abi]`
then compiles the Go program with `CGO_ENABLED=1 GOOS=android` and the NDK
clang in `-buildmode=c-shared`, writes an `AndroidManifest.xml`, links with
`aapt2`, adds `lib/<abi>/lib<name>.so` and `libwgpu_native.so`, zipaligns and
signs with the debug key. Output: `build/apk/<name>/<name>.apk`, package
`io.github.sushvibez.gfx.<name>` (the package id is hard-coded in the
script and does not follow the Go module path). Minimum SDK 29 (Vulkan on
every device, the one decided floor), target SDK 34.

| Variable | Meaning | Default |
|---|---|---|
| `GFX_APK_MODULE` | Directory of the module containing the program, relative to the repository root. | `examples` |
| `GFX_APK_PKG` | Package path to build inside that module. | `./<name>` |
| `GFX_APK_ORIENTATION` | `android:screenOrientation` of the activity (`landscape` for a game). | `unspecified` |
| `GFX_APK_ASSETS` | A directory packed into the APK's `assets/`; `app.Asset(name)` copies one out into the data directory on first use. | none |
| `GFX_LDFLAGS` | Linker flags for the Go build. | `-s -w` |

Examples with an Android entry point (`android.go`): `triangle`, `cubes`,
`devcheck`. `materials` also carries the `android` build tag. `devcheck` is
the on-device smoke test: it draws the triangle and prints PASS/FAIL lines for
the adapter limits, a clipboard round trip and an audio tone to logcat.

Verified (2026-10-15, per DESIGN.md §6 and §8): on a OnePlus phone (Adreno
740, Android 16) `devcheck` passes every line (window, surface, device, JNI
clipboard, AAudio, 600 frames without device errors), and the `ffi` tests run
on the device itself. On the API 36 x86_64 emulator with `-gpu host`, device,
clipboard and audio pass but the first queue submit dies inside the emulator's
gfxstream Vulkan driver, and the SwiftShader image fails at `vkCreateDevice`;
both are emulator-side. Known limitations: there is no gamepad backend; a
locked screen destroys the activity's window and nothing recreates the GPU
surface, so the backend exits the process on window destruction rather than
show a black activity (the launcher restarts it); the soft keyboard is not
wired; touch is delivered both as `TouchEvents` and folded into the mouse
stream.
