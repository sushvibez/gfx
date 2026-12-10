//go:build !(amd64 || arm64)

package audio

// 32-bit Windows plays through waveOut (wasapi_windows.go is 64-bit only).
func openWASAPI() (backend, error) { return nil, errUnsupported }
