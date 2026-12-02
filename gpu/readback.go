package gpu

// readSize is how many bytes ReadBuffer copies and maps to return size
// bytes of a bufSize-byte buffer: WebGPU copies and maps whole 4-byte
// words, so size rounds up to a multiple of 4 — capped at the buffer,
// whose own size the copy cannot pass.
func readSize(size, bufSize int) int {
	return min((size+3)&^3, bufSize)
}
