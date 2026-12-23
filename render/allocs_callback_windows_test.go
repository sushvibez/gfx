package render

// callbackAllocs is what it costs in allocations to have wgpu call back
// into Go once (a buffer map that has finished): nothing on Windows, where
// the callback is syscall.NewCallback's.
const callbackAllocs = 0
