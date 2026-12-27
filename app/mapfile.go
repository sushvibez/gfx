package app

import "os"

// MapFile returns the contents of a file without reading it into memory: the
// system fetches the pages that are looked at, shares them with other
// programs and drops them when memory is short. It is for large files that
// are read here and there, such as fonts. The bytes must not be written to,
// and stay valid until the program ends; until then Windows does not let the
// file be replaced. Where a file cannot be mapped it is read.
func MapFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if n := fi.Size(); fi.Mode().IsRegular() && n > 0 && n == int64(int(n)) {
		if b := mapFile(f, int(n)); b != nil {
			return b, nil
		}
	}
	return os.ReadFile(path)
}
