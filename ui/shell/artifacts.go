//go:build linux || windows

package shell

import (
	"os"
	"path/filepath"
)

// WriteArtifact saves a file under $GFX_ARTIFACTS/<dir>/<name> when that
// variable is set (CI sets it and uploads the directory when a job
// fails), and reports where; with it unset it does nothing. Failing
// replay and parity checks use it to leave the actual result and the
// diff, named by fixture and checkpoint.
func WriteArtifact(dir, name string, data []byte) string {
	root := os.Getenv("GFX_ARTIFACTS")
	if root == "" {
		return ""
	}
	p := filepath.Join(root, dir, name)
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil || os.WriteFile(p, data, 0o644) != nil {
		return ""
	}
	return p
}
