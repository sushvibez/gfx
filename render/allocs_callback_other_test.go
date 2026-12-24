//go:build !js && !windows

package render

// callbackAllocs is what it costs in allocations to have wgpu call back
// into Go once (a buffer map that has finished). Off Windows the callback
// is purego.NewCallback's, and purego delivers it through reflection:
// callbackWrap makes a []reflect.Value for the arguments and
// reflect.Value.Call allocates its result slice and, when its pool is
// empty, the argument frame. Three, measured on linux/amd64 with purego
// v0.11.3 (2026-12-22); they are purego's, not the frame's, and go when
// ffi.Callback has a trampoline of its own as ffi.Call does (TODO.md).
const callbackAllocs = 3
